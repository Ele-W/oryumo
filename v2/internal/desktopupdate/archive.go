package desktopupdate

import (
	"archive/zip"
	"encoding/json"
	"errors"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const manifestName = "desktop-release.json"
const macBundleName = "Oryumo Connect.app"

type manifest struct {
	Version  string `json:"version"`
	Platform string `json:"platform"`
	Format   int    `json:"format"`
}

func manifestPath(install string) string {
	if isMac {
		return filepath.Join(install, "Contents", "Resources", manifestName)
	}
	return filepath.Join(install, manifestName)
}

func validManifest(root, version string) bool {
	file, err := os.Open(manifestPath(root))
	if err != nil {
		return false
	}
	defer file.Close()
	var meta manifest
	return json.NewDecoder(io.LimitReader(file, 4096)).Decode(&meta) == nil &&
		meta.Format == 1 && meta.Platform == assetName() && meta.Version == version
}

func unpack(archive, stage string) (string, error) {
	z, err := zip.OpenReader(archive)
	if err != nil {
		return "", err
	}
	defer z.Close()
	if len(z.File) == 0 || len(z.File) > 512 {
		return "", errors.New("更新包文件数量无效")
	}
	seen := make(map[string]bool)
	var total uint64
	for _, entry := range z.File {
		name := strings.TrimSuffix(entry.Name, "/")
		mode := entry.Mode()
		key := strings.ToLower(name)
		if !fs.ValidPath(name) || name == "." || strings.ContainsAny(name, `\:`) ||
			!filepath.IsLocal(filepath.FromSlash(name)) || !allowedEntry(name) ||
			seen[key] || (!mode.IsRegular() && !mode.IsDir()) {
			return "", errors.New("更新包含无效路径或文件类型")
		}
		seen[key] = true
		if entry.UncompressedSize64 > maxArchive || total+entry.UncompressedSize64 > 2*maxArchive {
			return "", errors.New("解压后的更新包过大")
		}
		total += entry.UncompressedSize64
		target := filepath.Join(stage, filepath.FromSlash(name))
		if mode.IsDir() {
			err = os.MkdirAll(target, 0700)
		} else {
			err = writeEntry(entry, target)
		}
		if err != nil {
			return "", err
		}
	}
	if isMac {
		return filepath.Join(stage, macBundleName), nil
	}
	return stage, nil
}

func allowedEntry(name string) bool {
	if isMac {
		return name == macBundleName || name == macBundleName+"/Contents" || strings.HasPrefix(name, macBundleName+"/Contents/")
	}
	switch name {
	case "oryumo-connect.exe", "oryumo-agent.exe", "COPYING", manifestName:
		return true
	default:
		return false
	}
}

func writeEntry(entry *zip.File, path string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0700); err != nil {
		return err
	}
	body, err := entry.Open()
	if err != nil {
		return err
	}
	defer body.Close()
	mode := os.FileMode(0644)
	if entry.Mode().Perm()&0111 != 0 {
		mode = 0755
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, mode)
	if err != nil {
		return err
	}
	n, err := io.Copy(file, io.LimitReader(body, int64(entry.UncompressedSize64)+1))
	closeErr := file.Close()
	if err != nil || n != int64(entry.UncompressedSize64) {
		return errors.New("更新包文件读取失败")
	}
	return closeErr
}
