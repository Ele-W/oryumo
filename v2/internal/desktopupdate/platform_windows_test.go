package desktopupdate

import (
	"os"
	"path/filepath"
	"testing"
)

func TestWindowsSwapKeepsFilesAndRestoresPartialUpdate(t *testing.T) {
	root := t.TempDir()
	current, replacement := filepath.Join(root, "app"), filepath.Join(root, "next")
	for _, dir := range []string{current, replacement} {
		if err := os.Mkdir(dir, 0700); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"oryumo-connect.exe", "oryumo-agent.exe", "COPYING", manifestName, "user-file.txt"} {
		if err := os.WriteFile(filepath.Join(current, name), []byte("original "+name), 0600); err != nil {
			t.Fatal(err)
		}
	}
	for _, name := range []string{"oryumo-connect.exe", "oryumo-agent.exe"} {
		if err := os.WriteFile(filepath.Join(replacement, name), []byte("replacement"), 0600); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := swapInstall(current, replacement, root); err == nil {
		t.Fatal("partially missing package installed")
	}
	for _, name := range []string{"oryumo-connect.exe", "oryumo-agent.exe", "COPYING", manifestName, "user-file.txt"} {
		data, err := os.ReadFile(filepath.Join(current, name))
		if err != nil || string(data) != "original "+name {
			t.Fatalf("did not restore %s", name)
		}
	}
}
