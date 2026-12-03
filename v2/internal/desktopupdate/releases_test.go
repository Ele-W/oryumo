package desktopupdate

import (
	"archive/zip"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestSelectDesktopRelease(t *testing.T) {
	const name = "OryumoConnect-windows-x86_64.zip"
	const payload = `[
		{"tag_name":"desktop-v9.0.0","draft":true,"assets":[ASSET]},
		{"tag_name":"v9.1.0","assets":[ASSET]},
		{"tag_name":"desktop-v1.1.2","assets":[ASSET]},
		{"tag_name":"desktop-v1.1.11","assets":[ASSET]},
		{"tag_name":"desktop-v1.2.0","assets":[{"name":"OryumoConnect-macos-aarch64.zip","size":100}]}]`
	asset := `{"name":"` + name + `","state":"uploaded","size":100,"digest":"sha256:` +
		strings.Repeat("a", 64) + `","browser_download_url":"https://github.com/Ele-W/oryumo/releases/download/TAG/` + name + `"}`
	var list []githubRelease
	if err := json.Unmarshal([]byte(strings.ReplaceAll(payload, "ASSET", asset)), &list); err != nil {
		t.Fatal(err)
	}
	for i := range list {
		for j := range list[i].Assets {
			list[i].Assets[j].URL = strings.ReplaceAll(list[i].Assets[j].URL, "TAG", list[i].Tag)
		}
	}
	release := selectRelease(list, "1.1.1", name)
	if release == nil || release.Version != "1.1.11" {
		t.Fatalf("unexpected release: %+v", release)
	}
	list[3].Assets[0].URL = "https://updates.example/desktop.zip"
	release = selectRelease(list, "1.1.1", name)
	if release == nil || release.Version != "1.1.2" {
		t.Fatalf("unexpected release after invalid URL: %+v", release)
	}
	if selectRelease(list, "1.1.2", name) != nil {
		t.Fatal("offered an untrusted URL or a downgrade")
	}
}

func TestDownloadIntegrity(t *testing.T) {
	const content = "valid compressed bytes"
	sum := sha256.Sum256([]byte(content))
	release := Release{Size: int64(len(content)), SHA256: hex.EncodeToString(sum[:])}
	checked := filepath.Join(t.TempDir(), "checked.zip")
	if err := release.save(strings.NewReader(content), checked); err != nil {
		t.Fatal(err)
	}
	bad := filepath.Join(t.TempDir(), "bad.zip")
	if err := release.save(strings.NewReader("wrong compressed bytes"), bad); err == nil {
		t.Fatal("accepted the wrong payload")
	}
	if _, err := os.Stat(bad); !os.IsNotExist(err) {
		t.Fatal("partial download remained after failure")
	}
}

func TestRejectArchiveOutsidePackage(t *testing.T) {
	root := t.TempDir()
	path := filepath.Join(root, "archive.zip")
	file, err := os.Create(path)
	if err != nil {
		t.Fatal(err)
	}
	w := zip.NewWriter(file)
	if _, err := w.Create("../oryumo-connect.exe"); err != nil {
		t.Fatal(err)
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	file.Close()
	if _, err := unpack(path, filepath.Join(root, "stage")); err == nil {
		t.Fatal("extracted file outside package")
	}
}
