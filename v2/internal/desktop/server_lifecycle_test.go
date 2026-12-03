//go:build windows || (darwin && cgo) || linux

package desktop

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

func lifecycleApp(t *testing.T) *App {
	t.Helper()
	dir := filepath.Join(t.TempDir(), "OryumoConnect-lifecycle")
	if err := localagent.PrepareDirectory(dir); err != nil {
		t.Fatal(err)
	}
	return New(dir, nil)
}

func lifecycleProfile(port string) desktopnet.Profile {
	return desktopnet.Profile{Server: "http://127.0.0.1:" + port, Bridge: "127.0.0.1:8025", InsecureLoopback: true}
}

func TestUpdateStopsUnboundRootAgent(t *testing.T) {
	app := lifecycleApp(t)
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	exited := false
	go func() { done <- localagent.RunWithStartMode(ctx, app.dir, false) }()
	t.Cleanup(func() {
		cancel()
		if !exited {
			select {
			case <-done:
			case <-time.After(5 * time.Second):
				t.Error("test background did not exit")
			}
		}
	})

	for deadline := time.Now().Add(5 * time.Second); ; {
		probe, stop := context.WithTimeout(ctx, 150*time.Millisecond)
		response, err := localagent.Call(probe, app.dir, localagent.Request{Operation: "presence"})
		stop()
		if err == nil && !response.Status.Bound {
			break
		}
		if !time.Now().Before(deadline) {
			t.Fatal("unbound background not ready", err)
		}
		time.Sleep(40 * time.Millisecond)
	}

	if restart, paused, err := app.stopForUpdate(); err != nil || restart || paused {
		t.Fatalf("an unbound background should stop without an account and stay stopped: %v, %v, %v", restart, paused, err)
	}
	select {
	case err := <-done:
		exited = true
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("update preparation returned before the background exited")
	}
}

func TestSavedUnboundServerDoesNotLaunchOnRefresh(t *testing.T) {
	app := lifecycleApp(t)
	if _, err := app.CreateServer("仅保存", lifecycleProfile("18090")); err != nil {
		t.Fatal(err)
	}
	spawned := false
	ConfigureServerLauncher(app, func(string) error {
		spawned = true
		return errors.New("status must not launch an agent")
	})
	servers, err := app.ListServers()
	if err != nil || len(servers) != 1 || spawned || servers[0].Status.Bound {
		t.Fatalf("refresh should report the saved server without launching an agent: %v, %v, %v", servers, spawned, err)
	}
}

func TestCorruptServerRecordDoesNotHideOtherServers(t *testing.T) {
	app := lifecycleApp(t)
	healthy, err := app.CreateServer("完好的配置", lifecycleProfile("18090"))
	if err != nil {
		t.Fatal(err)
	}
	damaged, err := app.CreateServer("损坏的配置", lifecycleProfile("18091"))
	if err != nil {
		t.Fatal(err)
	}
	dir, err := app.serverDirectory(damaged.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, "server.json"), []byte("{"), 0600); err != nil {
		t.Fatal(err)
	}

	servers, err := app.ListServers()
	if err != nil || len(servers) != 2 || servers[0].ID != healthy.ID || servers[0].Error != "" ||
		servers[1].ID != damaged.ID || servers[1].Error == "" {
		t.Fatalf("expected one healthy record and one isolated error: %v, %v", servers, err)
	}
	if _, err = app.findServer(damaged.ID); err == nil {
		t.Fatal("damaged record must not supply connection parameters")
	}
	if _, _, err = app.stopForUpdate(); err != nil {
		t.Fatal("damaged public configuration should not block the update", err)
	}
}
