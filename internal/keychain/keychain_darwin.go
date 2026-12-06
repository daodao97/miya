//go:build darwin && !ios

// Package keychain wraps macOS Security.framework generic password operations via purego.
package keychain

import (
	"errors"
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	cfStringEncodingUTF8 = 0x08000100

	ErrSecSuccess               int32 = 0
	ErrSecUserCanceled          int32 = -128
	ErrSecAuthFailed            int32 = -25293
	ErrSecDuplicateItem         int32 = -25299
	ErrSecItemNotFound          int32 = -25300
	ErrSecInteractionNotAllowed int32 = -25308
	ErrSecMissingEntitlement    int32 = -34018
)

// ErrUnavailable reports that CoreFoundation or Security frameworks could not be loaded.
var ErrUnavailable = errors.New("keychain unavailable")

// Query identifies a generic password item in the macOS Keychain.
type Query struct {
	Service        string
	Account        string
	AccessGroup    string
	Synchronizable bool
	DataProtection bool
}

type cfSecAPI struct {
	err error

	dictCreate   uintptr
	dictSetValue uintptr
	strCreate    uintptr
	dataCreate   uintptr
	dataGetPtr   uintptr
	dataGetLen   uintptr
	cfRelease    uintptr

	allocatorDefault   uintptr
	dictKeyCallbacks   uintptr
	dictValueCallbacks uintptr
	cfTrue             uintptr

	secCopy   uintptr
	secAdd    uintptr
	secUpdate uintptr

	kSecClass                         uintptr
	kSecClassGenericPassword          uintptr
	kSecAttrService                   uintptr
	kSecAttrAccount                   uintptr
	kSecAttrAccessGroup               uintptr
	kSecAttrSynchronizable            uintptr
	kSecUseDataProtectionKeychain     uintptr
	kSecAttrAccessible                uintptr
	kSecAttrAccessibleAfterFirstUnlck uintptr
	kSecValueData                     uintptr
	kSecReturnData                    uintptr
	kSecMatchLimit                    uintptr
	kSecMatchLimitOne                 uintptr
}

var loadAPI = sync.OnceValue(func() *cfSecAPI {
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
	set(&a.dataCreate, sym, cfLib, "CFDataCreate")
	set(&a.dataGetPtr, sym, cfLib, "CFDataGetBytePtr")
	set(&a.dataGetLen, sym, cfLib, "CFDataGetLength")
	set(&a.cfRelease, sym, cfLib, "CFRelease")

	set(&a.allocatorDefault, deref, cfLib, "kCFAllocatorDefault")
	set(&a.dictKeyCallbacks, sym, cfLib, "kCFTypeDictionaryKeyCallBacks")
	set(&a.dictValueCallbacks, sym, cfLib, "kCFTypeDictionaryValueCallBacks")
	set(&a.cfTrue, deref, cfLib, "kCFBooleanTrue")

	set(&a.secCopy, sym, secLib, "SecItemCopyMatching")
	set(&a.secAdd, sym, secLib, "SecItemAdd")
	set(&a.secUpdate, sym, secLib, "SecItemUpdate")

	set(&a.kSecClass, deref, secLib, "kSecClass")
	set(&a.kSecClassGenericPassword, deref, secLib, "kSecClassGenericPassword")
	set(&a.kSecAttrService, deref, secLib, "kSecAttrService")
	set(&a.kSecAttrAccount, deref, secLib, "kSecAttrAccount")
	set(&a.kSecAttrAccessGroup, deref, secLib, "kSecAttrAccessGroup")
	set(&a.kSecAttrSynchronizable, deref, secLib, "kSecAttrSynchronizable")
	set(&a.kSecUseDataProtectionKeychain, deref, secLib, "kSecUseDataProtectionKeychain")
	set(&a.kSecAttrAccessible, deref, secLib, "kSecAttrAccessible")
	set(&a.kSecAttrAccessibleAfterFirstUnlck, deref, secLib, "kSecAttrAccessibleAfterFirstUnlock")
	set(&a.kSecValueData, deref, secLib, "kSecValueData")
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

func (a *cfSecAPI) cfData(b []byte) uintptr {
	var ptr uintptr
	if len(b) > 0 {
		ptr = uintptr(unsafe.Pointer(&b[0]))
	}
	ref, _, _ := purego.SyscallN(a.dataCreate, a.allocatorDefault, ptr, uintptr(len(b)))
	runtime.KeepAlive(b)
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

func (a *cfSecAPI) newDict() uintptr {
	d, _, _ := purego.SyscallN(a.dictCreate, a.allocatorDefault, 0, a.dictKeyCallbacks, a.dictValueCallbacks)
	return d
}

func (a *cfSecAPI) set(dict, key, val uintptr) {
	_, _, _ = purego.SyscallN(a.dictSetValue, dict, key, val)
}

func (a *cfSecAPI) buildQuery(q Query) uintptr {
	dict := a.newDict()
	if dict == 0 {
		return 0
	}
	a.set(dict, a.kSecClass, a.kSecClassGenericPassword)
	svc := a.cfString(q.Service)
	defer a.release(svc)
	a.set(dict, a.kSecAttrService, svc)
	if q.Account != "" {
		acc := a.cfString(q.Account)
		defer a.release(acc)
		a.set(dict, a.kSecAttrAccount, acc)
	}
	if q.AccessGroup != "" {
		grp := a.cfString(q.AccessGroup)
		defer a.release(grp)
		a.set(dict, a.kSecAttrAccessGroup, grp)
	}
	if q.Synchronizable {
		a.set(dict, a.kSecAttrSynchronizable, a.cfTrue)
	}
	if q.DataProtection {
		a.set(dict, a.kSecUseDataProtectionKeychain, a.cfTrue)
	}
	return dict
}

func osStatus(r uintptr) int32 { return int32(uint32(r)) }

// ReadGenericPassword reads a generic password item. It returns ErrUnavailable
// if the frameworks cannot be loaded, or the raw OSStatus from SecItemCopyMatching.
func ReadGenericPassword(q Query) ([]byte, int32, error) {
	a := loadAPI()
	if a.err != nil {
		return nil, 0, ErrUnavailable
	}
	dict := a.buildQuery(q)
	if dict == 0 {
		return nil, 0, ErrUnavailable
	}
	defer a.release(dict)
	a.set(dict, a.kSecReturnData, a.cfTrue)
	a.set(dict, a.kSecMatchLimit, a.kSecMatchLimitOne)

	var out uintptr
	r, _, _ := purego.SyscallN(a.secCopy, dict, uintptr(unsafe.Pointer(&out)))
	status := osStatus(r)
	if status != ErrSecSuccess {
		return nil, status, nil
	}
	if out == 0 {
		return nil, ErrSecItemNotFound, nil
	}
	defer a.release(out)
	return a.goBytes(out), ErrSecSuccess, nil
}

// WriteGenericPassword updates or inserts a generic password item. It returns
// the operation ("update" or "add"), the raw OSStatus, or ErrUnavailable.
func WriteGenericPassword(q Query, data []byte) (string, int32, error) {
	a := loadAPI()
	if a.err != nil {
		return "", 0, ErrUnavailable
	}
	cfVal := a.cfData(data)
	defer a.release(cfVal)

	queryDict := a.buildQuery(q)
	if queryDict == 0 {
		return "", 0, ErrUnavailable
	}
	defer a.release(queryDict)

	upd := a.newDict()
	defer a.release(upd)
	a.set(upd, a.kSecValueData, cfVal)

	r, _, _ := purego.SyscallN(a.secUpdate, queryDict, upd)
	status := osStatus(r)
	if status != ErrSecItemNotFound {
		return "update", status, nil
	}

	add := a.buildQuery(q)
	defer a.release(add)
	a.set(add, a.kSecValueData, cfVal)
	a.set(add, a.kSecAttrAccessible, a.kSecAttrAccessibleAfterFirstUnlck)
	r, _, _ = purego.SyscallN(a.secAdd, add, 0)
	status = osStatus(r)
	if status == ErrSecDuplicateItem {
		r, _, _ = purego.SyscallN(a.secUpdate, queryDict, upd)
		return "update", osStatus(r), nil
	}
	return "add", status, nil
}
