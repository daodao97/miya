//go:build darwin && !ios

package icloudsync

import (
	"fmt"
	"runtime"
	"sync"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	cfStringEncodingUTF8     = 0x08000100
	errSecSuccess            = 0
	errSecItemNotFound       = -25300
	errSecDuplicateItem      = -25299
	errSecMissingEntitlement = -34018
	errSecInteractionNotAll  = -25308
)

type darwinKeychain struct{}

func defaultBackend() Backend { return darwinKeychain{} }

type cfSecAPI struct {
	err error

	// CoreFoundation functions
	dictCreate   uintptr
	dictSetValue uintptr
	strCreate    uintptr
	dataCreate   uintptr
	dataGetPtr   uintptr
	dataGetLen   uintptr
	cfRelease    uintptr

	// CoreFoundation globals
	allocatorDefault   uintptr
	dictKeyCallbacks   uintptr
	dictValueCallbacks uintptr
	cfTrue             uintptr

	// Security functions
	secCopy   uintptr
	secAdd    uintptr
	secUpdate uintptr

	// Security string constants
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

func (a *cfSecAPI) baseQuery(service, account, accessGroup string) uintptr {
	q := a.newDict()
	a.set(q, a.kSecClass, a.kSecClassGenericPassword)
	svc := a.cfString(service)
	defer a.release(svc)
	a.set(q, a.kSecAttrService, svc)
	acc := a.cfString(account)
	defer a.release(acc)
	a.set(q, a.kSecAttrAccount, acc)
	if accessGroup != "" {
		grp := a.cfString(accessGroup)
		defer a.release(grp)
		a.set(q, a.kSecAttrAccessGroup, grp)
	}
	a.set(q, a.kSecAttrSynchronizable, a.cfTrue)
	a.set(q, a.kSecUseDataProtectionKeychain, a.cfTrue)
	return q
}

func osStatus(r uintptr) int32 { return int32(uint32(r)) }

func mapSecError(op string, status int32) error {
	switch status {
	case errSecSuccess:
		return nil
	case errSecItemNotFound:
		return ErrNotFound
	case errSecMissingEntitlement, errSecInteractionNotAll:
		return ErrUnavailable
	default:
		return fmt.Errorf("icloudsync: %s failed (OSStatus %d)", op, status)
	}
}

func (darwinKeychain) Read(service, account, accessGroup string) ([]byte, error) {
	a := loadAPI()
	if a.err != nil {
		return nil, ErrUnavailable
	}
	q := a.baseQuery(service, account, accessGroup)
	defer a.release(q)
	a.set(q, a.kSecReturnData, a.cfTrue)
	a.set(q, a.kSecMatchLimit, a.kSecMatchLimitOne)
	var out uintptr
	r, _, _ := purego.SyscallN(a.secCopy, q, uintptr(unsafe.Pointer(&out)))
	if err := mapSecError("read", osStatus(r)); err != nil {
		return nil, err
	}
	if out == 0 {
		return nil, ErrNotFound
	}
	defer a.release(out)
	return a.goBytes(out), nil
}

func (darwinKeychain) Write(service, account, accessGroup string, data []byte) error {
	a := loadAPI()
	if a.err != nil {
		return ErrUnavailable
	}
	cfVal := a.cfData(data)
	defer a.release(cfVal)

	q := a.baseQuery(service, account, accessGroup)
	defer a.release(q)
	upd := a.newDict()
	defer a.release(upd)
	a.set(upd, a.kSecValueData, cfVal)

	r, _, _ := purego.SyscallN(a.secUpdate, q, upd)
	status := osStatus(r)
	if status != errSecItemNotFound {
		return mapSecError("update", status)
	}

	add := a.baseQuery(service, account, accessGroup)
	defer a.release(add)
	a.set(add, a.kSecValueData, cfVal)
	a.set(add, a.kSecAttrAccessible, a.kSecAttrAccessibleAfterFirstUnlck)
	r, _, _ = purego.SyscallN(a.secAdd, add, 0)
	status = osStatus(r)
	if status == errSecDuplicateItem {
		r, _, _ = purego.SyscallN(a.secUpdate, q, upd)
		return mapSecError("update", osStatus(r))
	}
	return mapSecError("add", status)
}
