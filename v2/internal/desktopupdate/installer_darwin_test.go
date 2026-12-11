//go:build darwin && cgo

package desktopupdate

import (
	"bytes"
	"context"
	"encoding/json"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/application"
	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/domain"
	"github.com/Ele-W/oryumo/v2/internal/engine"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
	"github.com/Ele-W/oryumo/v2/internal/reconcile"
	storeapi "github.com/Ele-W/oryumo/v2/internal/repository"
)

func TestInstalledMacUpdate(t *testing.T) {
	oldArchive, nextArchive, brokenArchive := os.Getenv("ORYUMO_UPDATE_FROM"), os.Getenv("ORYUMO_UPDATE_TO"), os.Getenv("ORYUMO_UPDATE_BROKEN")
	if oldArchive == "" || nextArchive == "" || brokenArchive == "" {
		t.Skip("set the three desktop package paths to test bundle and Keychain updates")
	}
	previous := Version
	Version = "0.1.1"
	defer func() { Version = previous }()
	for _, scenario := range []struct {
		name    string
		archive string
		success bool
		paused  bool
	}{
		{"upgrade", nextArchive, true, false},
		{"paused", nextArchive, true, true},
		{"rollback", brokenArchive, false, false},
	} {
		t.Run(scenario.name, func(t *testing.T) {
			testMacUpdate(t, oldArchive, scenario.archive, scenario.success, scenario.paused)
		})
	}
}

func testMacUpdate(t *testing.T, oldArchive, nextArchive string, success, paused bool) {
	t.Helper()
	root := t.TempDir()
	root, err := filepath.EvalSymlinks(root)
	if err != nil {
		t.Fatal(err)
	}
	dst, err := unpack(oldArchive, root)
	if err != nil {
		t.Fatal(err)
	}
	state := filepath.Join(root, "OryumoConnect-update-test")
	if err := localagent.PrepareDirectory(state); err != nil {
		t.Fatal(err)
	}
	install := Install{Dir: dst, State: state}
	ctx := context.Background()
	store, err := storeapi.Open(filepath.Join(root, "store.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	account, err := store.CreateUser(ctx, "update-test", "Integration-Only-123")
	if err != nil {
		t.Fatal(err)
	}
	device, code, err := store.CreateDevice(ctx, account.ID, "update-test", "macos", 10)
	if err != nil {
		t.Fatal(err)
	}
	_, token, err := store.Enroll(ctx, code)
	if err != nil {
		t.Fatal(err)
	}
	// 更新回归保留实际转发验证，显式授权测试来源，避免依赖旧版默认公开行为。
	if err = store.SetDeviceAccess(ctx, account.ID, device.ID, domain.DeviceAccess{Version: 1, Rules: []domain.AccessRule{{Kind: "ip", Value: "127.0.0.1"}}}, nil); err != nil {
		t.Fatal(err)
	}
	backend, err := engine.Start(engine.Config{AgentListen: "127.0.0.1:0", PublicIP: "127.0.0.1", Authenticate: store.DeviceIdentity, AuthorizePublic: store.AuthorizePublic})
	if err != nil {
		t.Fatal(err)
	}
	defer backend.Close()
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	target := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Write([]byte("live update target"))
	}))
	defer target.Close()
	probe, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	port := probe.Addr().(*net.TCPAddr).Port
	probe.Close()
	service, err := application.New(store, domain.Policy{
		PublicHost: "127.0.0.1", PortMin: port, PortMax: port, DeviceLimit: 10, TunnelLimit: 10,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.CreateTunnel(ctx, account.ID, domain.TunnelInput{
		DeviceID: device.ID, Name: "update test", Target: strings.TrimPrefix(target.URL, "http://"),
		Protocol: "tcp", PublicPort: port, Enabled: true,
	}); err != nil {
		t.Fatal(err)
	}
	worker, err := reconcile.Start(ctx, store, backend)
	if err != nil {
		t.Fatal(err)
	}
	defer worker.Close()
	secret, err := json.Marshal(map[string]any{
		"owner": account.ID, "device_id": device.ID, "token": token,
		"profile": desktopnet.Profile{Server: server.URL, Bridge: backend.AgentAddress(), InsecureLoopback: true},
	})
	if err != nil {
		t.Fatal(err)
	}

	importBinding := exec.Command(install.agent(dst), "-desktop-binding-handoff", "adopt", "-state-dir", state)
	importBinding.Stdin = bytes.NewReader(secret)
	if out, err := importBinding.CombinedOutput(); err != nil {
		t.Fatalf("seed temporary Keychain binding: %v %s", err, out)
	}
	t.Cleanup(func() {
		defer clear(secret)
		cleanup, cancel := context.WithTimeout(context.Background(), 500*time.Millisecond)
		defer cancel()
		localagent.Call(cleanup, state, localagent.Request{Operation: "reset", ConfirmReset: true})
		for _, exe := range []string{install.agent(dst), install.client(dst)} {
			stopTestProcess(exe, state)
		}
		// Remove the test record if the helper failed before restarting a service.
		cmd := exec.Command(install.agent(dst), "-desktop-binding-handoff", "discard", "-state-dir", state)
		cmd.Stdin = bytes.NewReader(secret)
		cmd.Run()
	})
	stage, err := install.prepare("0.1.2", func(target string) error {
		return copyFile(nextArchive, target, 0600)
	})
	if err != nil {
		t.Fatal(err)
	}
	stage.plan.Window, stage.plan.Bridge = 2147483647, 2147483646 // no such process IDs on macOS
	stage.plan.Restart, stage.plan.Paused = true, paused
	path := filepath.Join(stage.dir, "plan.json")
	if err = writeJSON(path, stage.plan); err != nil {
		t.Fatal(err)
	}
	runCtx, cancel := context.WithTimeout(ctx, 45*time.Second)
	defer cancel()
	result, installErr := exec.CommandContext(runCtx, filepath.Join(stage.dir, agentName()), "-desktop-apply-update", path).CombinedOutput()
	if success != (installErr == nil) {
		t.Fatalf("installer result: %v %s", installErr, result)
	}
	want := "0.1.2"
	if !success {
		want = "0.1.1"
	}
	if !validManifest(dst, want) {
		t.Fatalf("installed bundle was not %s", want)
	}
	if !waitFor(8*time.Second, func() bool { return agentPresent(state) }) {
		t.Fatal("Agent did not restart")
	}
	if !paused && !waitFor(8*time.Second, func() bool { return backend.Online(device.ID) }) {
		t.Fatal("Agent did not reconnect with the existing device identity")
	}
	if paused && backend.Online(device.ID) {
		t.Fatal("update started a paused Agent")
	}
	if !paused && !waitFor(6*time.Second, func() bool {
		res, err := (&http.Client{Timeout: 250 * time.Millisecond}).Get("http://127.0.0.1:" + strconv.Itoa(port))
		if err != nil {
			return false
		}
		defer res.Body.Close()
		return res.StatusCode == http.StatusOK
	}) {
		t.Fatal("TCP endpoint did not recover with the existing device")
	}
	var live domain.Device
	for _, entry := range mustDevices(t, store, account.ID) {
		if entry.ID == device.ID {
			live = entry
		}
	}
	if live.Status != "registered" {
		t.Fatal("device registration changed during update")
	}
}

func mustDevices(t *testing.T, store *storeapi.Store, owner string) []domain.Device {
	t.Helper()
	devices, err := store.Devices(context.Background(), owner)
	if err != nil {
		t.Fatal(err)
	}
	return devices
}

func stopTestProcess(path, state string) {
	output, err := exec.Command("ps", "-axo", "pid=,command=").Output()
	if err != nil {
		return
	}
	for _, line := range strings.Split(string(output), "\n") {
		fields := strings.Fields(line)
		if len(fields) < 2 {
			continue
		}
		command := strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(line), fields[0]))
		if !strings.HasPrefix(command, path+" ") || !strings.Contains(command, state) {
			continue
		}
		pid, _ := strconv.Atoi(fields[0])
		if pid > 1 {
			process, _ := os.FindProcess(pid)
			process.Kill()
		}
	}
}
