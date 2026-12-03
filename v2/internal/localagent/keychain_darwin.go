//go:build darwin && cgo

package localagent

/*
#cgo LDFLAGS: -framework Security -framework CoreFoundation
#cgo CFLAGS: -Wno-deprecated-declarations

#include <CoreFoundation/CoreFoundation.h>
#include <Security/Security.h>
#include <stdlib.h>

static OSStatus bindingItem(const char *account, int operation, const void *bytes, CFIndex length, CFTypeRef *result) {
	CFStringRef accountName = CFStringCreateWithCString(NULL, account, kCFStringEncodingASCII);
	if (accountName == NULL) return errSecParam;
	CFMutableDictionaryRef query = CFDictionaryCreateMutable(NULL, 0, &kCFTypeDictionaryKeyCallBacks, &kCFTypeDictionaryValueCallBacks);
	if (query == NULL) {
		CFRelease(accountName);
		return errSecAllocate;
	}
	CFDictionarySetValue(query, kSecClass, kSecClassGenericPassword);
	CFDictionarySetValue(query, kSecAttrService, CFSTR("com.oryumo.connect.device"));
	CFDictionarySetValue(query, kSecAttrAccount, accountName);
	CFRelease(accountName);
	OSStatus status;
	if (operation == 0) {
		CFDictionarySetValue(query, kSecReturnData, kCFBooleanTrue);
		status = SecItemCopyMatching(query, result);
	} else if (operation == 1) {
		CFDataRef data = CFDataCreate(NULL, bytes, length);
		if (data == NULL) {
			CFRelease(query);
			return errSecAllocate;
		}
		CFDictionarySetValue(query, kSecValueData, data);
		CFRelease(data);
		status = SecItemAdd(query, NULL);
	} else {
		status = SecItemDelete(query);
	}
	CFRelease(query);
	return status;
}
*/
import "C"

import (
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"sync"
	"unsafe"
)

func disableKeychainPrompts() {
	C.SecKeychainSetUserInteractionAllowed(0)
}

func readBinding(dir string) ([]byte, error) {
	// 桥接进程读取状态时也可能访问钥匙串，避免隐藏窗口等待交互解锁。
	disableKeychainPrompts()
	value, err := keychainBinding(dir, 0, nil, false)
	if errors.Is(err, os.ErrNotExist) {
		value, err = keychainBinding(dir, 0, nil, true)
	}
	if err != nil {
		return nil, err
	}
	payload := keychainData(value)
	if payload == nil {
		return nil, errors.New("Keychain 设备凭据内容无效")
	}
	return payload, nil
}

func keychainData(value C.CFTypeRef) []byte {
	defer C.CFRelease(value)
	data := C.CFDataRef(value)
	size := C.CFDataGetLength(data)
	if size <= 0 || size > 2<<20 {
		return nil
	}
	return C.GoBytes(unsafe.Pointer(C.CFDataGetBytePtr(data)), C.int(size))
}

func writeBinding(dir string, plain []byte) error {
	_, err := keychainBinding(dir, 1, plain, false)
	return err
}

func deleteBinding(dir string) error {
	_, err := keychainBinding(dir, 2, nil, false)
	if errors.Is(err, os.ErrNotExist) {
		_, err = keychainBinding(dir, 2, nil, true)
	}
	return err
}

// Each executable has its own Keychain item so ad-hoc signed releases can
// hand off the binding without overwriting the item needed by rollback.
var executableIdentity = sync.OnceValues(func() (string, error) {
	path, err := os.Executable()
	if err != nil {
		return "", err
	}
	file, err := os.Open(path)
	if err != nil {
		return "", err
	}
	defer file.Close()
	hash := sha256.New()
	if _, err = io.Copy(hash, file); err != nil {
		return "", err
	}
	return hex.EncodeToString(hash.Sum(nil)[:16]), nil
})

func keychainBinding(dir string, operation C.int, payload []byte, legacy bool) (C.CFTypeRef, error) {
	id, err := directoryID(dir)
	if err != nil {
		return 0, err
	}
	if !legacy {
		identity, err := executableIdentity()
		if err != nil {
			return 0, err
		}
		id += "-" + identity
	}
	account := C.CString(id)
	defer C.free(unsafe.Pointer(account))
	var value C.CFTypeRef
	status := C.bindingItem(account, operation, unsafe.Pointer(unsafe.SliceData(payload)), C.CFIndex(len(payload)), &value)
	switch status {
	case C.errSecSuccess:
		return value, nil
	case C.errSecItemNotFound:
		return 0, os.ErrNotExist
	default:
		return 0, fmt.Errorf("无法访问 macOS Keychain（%d）", int(status))
	}
}
