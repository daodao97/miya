//go:build darwin && !ios

package chromecookiesync

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	cfStringEncodingUTF8        = 0x08000100
	errSecSuccess               = 0
	errSecUserCanceled          = -128
	errSecAuthFailed            = -25293
	errSecItemNotFound          = -25300
	errSecInteractionNotAllowed = -25308
)

type cfSecAPI struct {
	err error

	dictCreate   uintptr
	dictSetValue uintptr
	strCreate    uintptr
	dataGetPtr   uintptr
	dataGetLen   uintptr
	cfRelease    uintptr

	allocatorDefault   uintptr
	dictKeyCallbacks   uintptr
	dictValueCallbacks uintptr
	cfTrue             uintptr

	secCopy uintptr

	kSecClass                uintptr
	kSecClassGenericPassword uintptr
	kSecAttrService          uintptr
	kSecAttrAccount          uintptr
	kSecReturnData           uintptr
	kSecMatchLimit           uintptr
	kSecMatchLimitOne        uintptr
}

var loadSecAPI = sync.OnceValue(func() *cfSecAPI {
	cfLib, err := purego.Dlopen("/System/Library/Frameworks/CoreFoundation.framework/CoreFoundation", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		return &cfSecAPI{err: err}
	}
	secLib, err := purego.Dlopen("/System/Library/Frameworks/Security.framework/Security", purego.RTLD_GLOBAL|purego.RTLD_NOW)
	if err != nil {
		return &cfSecAPI{err: err}
	}
	sym := func(lib uintptr, name string) (uintptr, error) {
		return purego.Dlsym(lib, name)
	}
	deref := func(lib uintptr, name string) (uintptr, error) {
		p, err := purego.Dlsym(lib, name)
		if err != nil || p == 0 {
			return 0, fmt.Errorf("missing symbol %s", name)
		}
		return **(**uintptr)(unsafe.Pointer(&p)), nil
	}
	a := &cfSecAPI{}
	var firstErr error
	set := func(dst *uintptr, fn func(uintptr, string) (uintptr, error), lib uintptr, name string) {
		if firstErr != nil {
			return
		}
		v, err := fn(lib, name)
		if err != nil {
			firstErr = err
			return
		}
		*dst = v
	}
	set(&a.dictCreate, sym, cfLib, "CFDictionaryCreateMutable")
	set(&a.dictSetValue, sym, cfLib, "CFDictionarySetValue")
	set(&a.strCreate, sym, cfLib, "CFStringCreateWithBytes")
	set(&a.dataGetPtr, sym, cfLib, "CFDataGetBytePtr")
	set(&a.dataGetLen, sym, cfLib, "CFDataGetLength")
	set(&a.cfRelease, sym, cfLib, "CFRelease")

	set(&a.allocatorDefault, deref, cfLib, "kCFAllocatorDefault")
	set(&a.dictKeyCallbacks, sym, cfLib, "kCFTypeDictionaryKeyCallBacks")
	set(&a.dictValueCallbacks, sym, cfLib, "kCFTypeDictionaryValueCallBacks")
	set(&a.cfTrue, deref, cfLib, "kCFBooleanTrue")

	set(&a.secCopy, sym, secLib, "SecItemCopyMatching")

	set(&a.kSecClass, deref, secLib, "kSecClass")
	set(&a.kSecClassGenericPassword, deref, secLib, "kSecClassGenericPassword")
	set(&a.kSecAttrService, deref, secLib, "kSecAttrService")
	set(&a.kSecAttrAccount, deref, secLib, "kSecAttrAccount")
	set(&a.kSecReturnData, deref, secLib, "kSecReturnData")
	set(&a.kSecMatchLimit, deref, secLib, "kSecMatchLimit")
	set(&a.kSecMatchLimitOne, deref, secLib, "kSecMatchLimitOne")

	a.err = firstErr
	return a
})

func (a *cfSecAPI) release(ref uintptr) {
	if ref != 0 {
		_, _, _ = purego.SyscallN(a.cfRelease, ref)
	}
}

func (a *cfSecAPI) cfString(s string) uintptr {
	var ptr uintptr
	if len(s) > 0 {
		ptr = uintptr(unsafe.Pointer(unsafe.StringData(s)))
	}
	ref, _, _ := purego.SyscallN(a.strCreate, a.allocatorDefault, ptr, uintptr(len(s)), cfStringEncodingUTF8, 0)
	runtime.KeepAlive(s)
	return ref
}

func (a *cfSecAPI) goBytes(ref uintptr) []byte {
	if ref == 0 {
		return nil
	}
	n, _, _ := purego.SyscallN(a.dataGetLen, ref)
	if n == 0 {
		return []byte{}
	}
	p, _, _ := purego.SyscallN(a.dataGetPtr, ref)
	if p == 0 {
		return nil
	}
	return append([]byte(nil), unsafe.Slice(*(**byte)(unsafe.Pointer(&p)), int(n))...)
}

func (a *cfSecAPI) readGenericPassword(service, account string) ([]byte, error) {
	q, _, _ := purego.SyscallN(a.dictCreate, a.allocatorDefault, 0, a.dictKeyCallbacks, a.dictValueCallbacks)
	if q == 0 {
		return nil, ErrUnsupported
	}
	defer a.release(q)

	set := func(k, v uintptr) {
		_, _, _ = purego.SyscallN(a.dictSetValue, q, k, v)
	}
	set(a.kSecClass, a.kSecClassGenericPassword)
	svc := a.cfString(service)
	defer a.release(svc)
	set(a.kSecAttrService, svc)
	if account != "" {
		acc := a.cfString(account)
		defer a.release(acc)
		set(a.kSecAttrAccount, acc)
	}
	set(a.kSecReturnData, a.cfTrue)
	set(a.kSecMatchLimit, a.kSecMatchLimitOne)

	var out uintptr
	r, _, _ := purego.SyscallN(a.secCopy, q, uintptr(unsafe.Pointer(&out)))
	status := int32(uint32(r))
	switch status {
	case errSecSuccess:
		if out == 0 {
			return nil, ErrKeychainNotFound
		}
		defer a.release(out)
		return a.goBytes(out), nil
	case errSecItemNotFound:
		return nil, ErrKeychainNotFound
	case errSecUserCanceled, errSecAuthFailed, errSecInteractionNotAllowed:
		return nil, ErrKeychainDenied
	default:
		return nil, fmt.Errorf("chromecookiesync: keychain read failed (OSStatus %d)", status)
	}
}

func readChromeSafeStoragePassword() ([]byte, error) {
	a := loadSecAPI()
	if a.err != nil {
		return nil, ErrUnsupported
	}
	pw, err := a.readGenericPassword("Chrome Safe Storage", "Chrome")
	if err == ErrKeychainNotFound {
		pw, err = a.readGenericPassword("Chrome Safe Storage", "")
	}
	return pw, err
}
