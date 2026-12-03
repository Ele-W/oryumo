//go:build darwin && cgo

package localagent

import (
	"crypto/subtle"
	"encoding/json"
	"errors"
	"io"
	"os"

	"github.com/Ele-W/oryumo/v2/internal/desktopnet"
)

func ReadUpdateBinding(dir string) ([]byte, error) {
	disableKeychainPrompts()
	payload, err := readBinding(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	return payload, err
}

func ApplyUpdateBinding(dir, action string, input io.Reader) error {
	if err := secureDirectory(dir); err != nil {
		return err
	}
	disableKeychainPrompts()
	payload, err := io.ReadAll(io.LimitReader(input, (2<<20)+1))
	var saved binding
	if err != nil || len(payload) > 2<<20 || json.Unmarshal(payload, &saved) != nil ||
		(saved.Owner == "" && saved.Mode != "device_key") || len(saved.DeviceID) != 64 || len(saved.Token) != 64 {
		return errors.New("设备凭据交接数据无效")
	}
	if _, err = desktopnet.Normalize(saved.Profile); err != nil {
		return err
	}
	defer clear(payload)
	switch action {
	case "adopt":
		// A retry may reuse an identical import from a prior interrupted update.
		err = writeBinding(dir, payload)
		if err == nil {
			return nil
		}
		value, readErr := keychainBinding(dir, 0, nil, false)
		if readErr == nil {
			current := keychainData(value)
			defer clear(current)
			if subtle.ConstantTimeCompare(current, payload) == 1 {
				return nil
			}
		}
		return err
	case "discard":
		value, err := keychainBinding(dir, 0, nil, false)
		if errors.Is(err, os.ErrNotExist) {
			return nil
		}
		if err != nil {
			return err
		}
		current := keychainData(value)
		defer clear(current)
		if subtle.ConstantTimeCompare(current, payload) != 1 {
			return errors.New("设备凭据已变更")
		}
		_, err = keychainBinding(dir, 2, nil, false)
		return err
	default:
		return errors.New("设备凭据交接操作无效")
	}
}

func FinishUpdateBinding(dir string) error {
	disableKeychainPrompts()
	err := deleteBinding(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil
	}
	return err
}
