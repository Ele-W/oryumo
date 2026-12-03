package localagent

import (
	"testing"
	"time"
)

func TestUpdateShutdownDoesNotResetLegacyBinding(t *testing.T) {
	identity := &binding{Owner: "existing-account", DeviceID: "existing-device"}
	exited := make(chan struct{})
	manager := &Manager{bound: identity, running: true, shutdown: func() { close(exited) }}

	if response := manager.Handle(Request{Operation: "key-shutdown"}); !response.Status.DifferentAccount {
		t.Fatal("device-key actions should still reject a legacy account binding")
	}
	if response := manager.Handle(Request{Operation: "upgrade-shutdown"}); response.Error == "" || !manager.running {
		t.Fatal("an unconfirmed update request stopped the background")
	}
	response := manager.Handle(Request{Operation: "upgrade-shutdown", ConfirmUpdate: true})
	if response.Error != "" || !response.Status.Bound || !response.Status.Running ||
		response.Status.DeviceID != "" || manager.bound != identity || manager.running {
		t.Fatalf("update shutdown should report only prior lifecycle state and preserve identity: %+v", response)
	}
	select {
	case <-exited:
	case <-time.After(time.Second):
		t.Fatal("confirmed upgrade did not request background exit")
	}
}
