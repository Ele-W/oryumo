package desktop

import (
	"bufio"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"runtime"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
	"github.com/Ele-W/oryumo/v2/internal/desktopupdate"
	"github.com/Ele-W/oryumo/v2/internal/localagent"
)

type bridgeRequest struct {
	Operation string             `json:"operation"`
	Profile   desktopnet.Profile `json:"profile"`
	Username  string             `json:"username"`
	Password  string             `json:"password"`
	Argument  string             `json:"argument"`
	Method    string             `json:"method"`
	Path      string             `json:"path"`
	Body      json.RawMessage    `json:"body"`
	Confirm   bool               `json:"confirm"`
}

type bridgeResponse struct {
	Value any    `json:"value,omitempty"`
	Error string `json:"error,omitempty"`
}

// RunBridge serves one window over its inherited pipes. Session cookies remain
// in this process. The separate desktop service owns the device and data channel.
func RunBridge(input io.Reader, output io.Writer, dir string) error {
	if dir == "" {
		base, err := os.UserConfigDir()
		if runtime.GOOS == "windows" {
			base, err = os.UserCacheDir() // Reuse the Wails device binding and data directory.
		}
		if err != nil {
			return err
		}
		dir = filepath.Join(base, "OryumoConnect")
	}
	full, err := filepath.Abs(dir)
	if err != nil {
		return err
	}
	if err = localagent.PrepareDirectory(full); err != nil {
		return err
	}
	path, err := os.Executable()
	if err != nil {
		return err
	}
	app := New(full, func() error {
		process, err := SpawnAgent(path, full)
		if err == nil {
			go process.Wait()
		}
		return err
	})
	defer app.ShutdownWindow()
	updater := updateSession{executable: path}
	if install, err := desktopupdate.Locate(path, full); err == nil {
		install.CleanCompleted()
	}

	reader := bufio.NewScanner(input)
	reader.Buffer(make([]byte, 4096), 128<<10)
	encoder := json.NewEncoder(output)
	encoder.SetEscapeHTML(false)
	for reader.Scan() {
		var req bridgeRequest
		response := bridgeResponse{}
		if err = json.Unmarshal(reader.Bytes(), &req); err == nil {
			response.Value, err = dispatchBridge(app, &updater, req)
		} else {
			err = errors.New("桌面请求格式无效")
		}
		if err != nil {
			response.Value = nil
			response.Error = err.Error()
		}
		if err = encoder.Encode(response); err != nil {
			return err
		}
	}
	return reader.Err()
}

func dispatchBridge(app *App, updater *updateSession, req bridgeRequest) (any, error) {
	switch req.Operation {
	case "boot":
		return struct {
			BootInfo
			Version string               `json:"version"`
			Update  desktopupdate.Status `json:"update"`
		}{app.Boot(), desktopupdate.Version, desktopupdate.ReadStatus(app.dir)}, nil
	case "check_update":
		return updater.check()
	case "install_update":
		return nil, updater.install(app, req.Argument)
	case "login":
		return app.Login(req.Profile, req.Username, req.Password)
	case "request":
		return app.Request(req.Method, req.Path, string(req.Body))
	case "local":
		return app.Local(req.Argument)
	case "bind":
		return app.BindDevice(req.Argument)
	case "logout":
		return nil, app.Logout()
	case "reset":
		return nil, app.ResetLocal(req.Confirm)
	default:
		return nil, errors.New("桌面操作无效")
	}
}
