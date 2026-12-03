// Package desktopupdate installs releases of the standalone desktop client.
package desktopupdate

import (
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"time"
)

const repository = "Ele-W/oryumo"
const releaseAPI = "https://api.github.com/repos/" + repository + "/releases?per_page=30"
const maxArchive = 150 << 20

// Version is assigned from Cargo.toml when packaging the desktop Agent.
var Version = ""

type Release struct {
	Version string `json:"version"`
	URL     string `json:"-"`
	Size    int64  `json:"-"`
	SHA256  string `json:"-"`
}

type githubRelease struct {
	Tag    string `json:"tag_name"`
	Draft  bool   `json:"draft"`
	Assets []struct {
		Name   string `json:"name"`
		State  string `json:"state"`
		URL    string `json:"browser_download_url"`
		Size   int64  `json:"size"`
		Digest string `json:"digest"`
	} `json:"assets"`
}

var versionPattern = regexp.MustCompile(`^(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})\.(0|[1-9][0-9]{0,5})$`)

func validVersion(value string) bool { return versionPattern.MatchString(value) }

func newer(a, b string) bool {
	right := strings.Split(b, ".")
	for i, left := range strings.Split(a, ".") {
		x, _ := strconv.Atoi(left)
		y, _ := strconv.Atoi(right[i])
		if x != y {
			return x > y
		}
	}
	return false
}

func assetName() string {
	system := runtime.GOOS
	if system == "darwin" {
		system = "macos"
	}
	arch := map[string]string{"arm64": "aarch64", "amd64": "x86_64"}[runtime.GOARCH]
	if arch == "" || (system != "macos" && system != "windows" && system != "linux") {
		return ""
	}
	return "OryumoConnect-" + system + "-" + arch + ".zip"
}

func safeURL(u *url.URL, hosts ...string) bool {
	if u.Scheme != "https" || u.User != nil || u.Port() != "" {
		return false
	}
	for _, host := range hosts {
		if u.Host == host {
			return true
		}
	}
	return false
}

func client(timeout time.Duration, hosts ...string) *http.Client {
	return &http.Client{Timeout: timeout, CheckRedirect: func(req *http.Request, old []*http.Request) error {
		if len(old) >= 4 || !safeURL(req.URL, hosts...) {
			return errors.New("更新来源重定向无效")
		}
		return nil
	}}
}

func Check() (*Release, error) {
	if !validVersion(Version) || assetName() == "" {
		return nil, errors.New("请使用已打包的桌面客户端检查更新")
	}
	req, err := http.NewRequest("GET", releaseAPI, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("Accept", "application/vnd.github+json")
	req.Header.Set("X-GitHub-Api-Version", "2022-11-28")
	res, err := client(12*time.Second, "api.github.com").Do(req)
	if err != nil {
		return nil, errors.New("无法访问 GitHub 更新服务，请稍后重试")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("GitHub 更新服务返回 HTTP %d", res.StatusCode)
	}
	payload, err := io.ReadAll(io.LimitReader(res.Body, (4<<20)+1))
	if err != nil || len(payload) > 4<<20 {
		return nil, errors.New("更新列表过大或无法读取")
	}
	var releases []githubRelease
	if err = json.Unmarshal(payload, &releases); err != nil {
		return nil, errors.New("更新列表格式无效")
	}
	return selectRelease(releases, Version, assetName()), nil
}

func selectRelease(releases []githubRelease, current, name string) *Release {
	var selected *Release
	for _, release := range releases {
		version, ok := strings.CutPrefix(release.Tag, "desktop-v")
		if release.Draft || !ok || !validVersion(version) || !newer(version, current) ||
			(selected != nil && !newer(version, selected.Version)) {
			continue
		}
		for _, asset := range release.Assets {
			expectedURL := "https://github.com/" + repository + "/releases/download/" + release.Tag + "/" + name
			digest, ok := strings.CutPrefix(asset.Digest, "sha256:")
			if asset.Name != name || asset.State != "uploaded" || asset.URL != expectedURL ||
				asset.Size < 1 || asset.Size > maxArchive || !ok || !validDigest(digest) {
				continue
			}
			selected = &Release{Version: version, URL: expectedURL, Size: asset.Size, SHA256: digest}
			break
		}
	}
	return selected
}

func validDigest(value string) bool {
	if len(value) != sha256.Size*2 {
		return false
	}
	_, err := hex.DecodeString(value)
	return err == nil
}

func (r Release) download(path string) error {
	source, err := url.Parse(r.URL)
	if err != nil || !safeURL(source, "github.com") {
		return errors.New("更新包地址无效")
	}
	res, err := client(3*time.Minute, "github.com", "release-assets.githubusercontent.com", "objects.githubusercontent.com").Get(source.String())
	if err != nil {
		return errors.New("更新包下载失败，请重试")
	}
	defer res.Body.Close()
	if res.StatusCode != http.StatusOK {
		return fmt.Errorf("更新包服务返回 HTTP %d", res.StatusCode)
	}
	return r.save(res.Body, path)
}

func (r Release) save(input io.Reader, path string) error {
	if r.Size < 1 || r.Size > maxArchive || !validDigest(r.SHA256) {
		return errors.New("更新包校验信息无效")
	}
	file, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0600)
	if err != nil {
		return err
	}
	hash := sha256.New()
	count, writeErr := io.Copy(io.MultiWriter(file, hash), io.LimitReader(input, r.Size+1))
	closeErr := file.Close()
	digest, _ := hex.DecodeString(r.SHA256)
	if writeErr != nil || closeErr != nil || count != r.Size ||
		subtle.ConstantTimeCompare(hash.Sum(nil), digest) != 1 {
		os.Remove(path)
		return errors.New("更新包完整性校验失败")
	}
	return nil
}
