//go:build linux || darwin

package desktopupdate

import (
	"os"
	"path/filepath"
	"testing"
)

// TestPortableReleaseRoundTrip 使用实际发布包验证可安装和可回退，覆盖架构与执行权限检查。
func TestPortableReleaseRoundTrip(t *testing.T) {
	archive, version := os.Getenv("ORYUMO_TEST_PACKAGE"), os.Getenv("ORYUMO_TEST_VERSION")
	if archive == "" {
		t.Skip("需要本机完整发行 ZIP")
	}
	base := t.TempDir()
	current, err := unpack(archive, filepath.Join(base, "current"))
	if err != nil {
		t.Fatal(err)
	}
	candidate, err := unpack(archive, filepath.Join(base, "candidate"))
	if err != nil {
		t.Fatal(err)
	}
	stage := &Staged{dir: base, plan: plan{Install: Install{Dir: current}, Next: version}}
	if err = stage.validate(candidate); err != nil {
		t.Fatal(err)
	}
	if err = stage.validate(current); err != nil {
		t.Fatal(err)
	}
	restore, err := swapInstall(current, candidate, base)
	if err != nil {
		t.Fatal(err)
	}
	if err = stage.validate(current); err != nil {
		t.Fatal(err)
	}
	if err = restore(); err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{stage.client(current), stage.agent(current)} {
		info, err := os.Stat(path)
		if err != nil || info.Mode().Perm()&0100 == 0 {
			t.Fatalf("回退时丢失可执行文件：%s", path)
		}
	}
	if err = stage.validate(current); err != nil {
		t.Fatal(err)
	}
}
