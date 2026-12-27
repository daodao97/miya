//go:build ios

package icloudsync

/*
#cgo CFLAGS: -x objective-c -fobjc-arc
#cgo LDFLAGS: -framework Foundation -framework Security

#include <stdlib.h>
#include <string.h>
#import <Foundation/Foundation.h>
#import <Security/Security.h>

static int miyaICloudRead(const char *service, const char *account, const char *accessGroup, void **outBuf, int *outLen) {
	@autoreleasepool {
		NSMutableDictionary *query = [NSMutableDictionary dictionary];
		query[(__bridge id)kSecClass] = (__bridge id)kSecClassGenericPassword;
		query[(__bridge id)kSecAttrService] = [NSString stringWithUTF8String:service];
		query[(__bridge id)kSecAttrAccount] = [NSString stringWithUTF8String:account];
		query[(__bridge id)kSecAttrSynchronizable] = (__bridge id)kCFBooleanTrue;
		query[(__bridge id)kSecReturnData] = @YES;
		query[(__bridge id)kSecMatchLimit] = (__bridge id)kSecMatchLimitOne;
		if (accessGroup != NULL && accessGroup[0] != '\0') {
			query[(__bridge id)kSecAttrAccessGroup] = [NSString stringWithUTF8String:accessGroup];
		}
		CFTypeRef result = NULL;
		OSStatus status = SecItemCopyMatching((__bridge CFDictionaryRef)query, &result);
		if (status != errSecSuccess) {
			return (int)status;
		}
		NSData *data = (__bridge_transfer NSData *)result;
		int len = (int)[data length];
		if (len > 0) {
			void *buf = malloc((size_t)len);
			if (buf == NULL) {
				return (int)errSecAllocate;
			}
			memcpy(buf, [data bytes], (size_t)len);
			*outBuf = buf;
			*outLen = len;
		} else {
			*outBuf = NULL;
			*outLen = 0;
		}
		return (int)errSecSuccess;
	}
}

static int miyaICloudWrite(const char *service, const char *account, const char *accessGroup, const void *data, int dataLen) {
	@autoreleasepool {
		NSData *value = [NSData dataWithBytes:data length:(NSUInteger)dataLen];
		NSMutableDictionary *query = [NSMutableDictionary dictionary];
		query[(__bridge id)kSecClass] = (__bridge id)kSecClassGenericPassword;
		query[(__bridge id)kSecAttrService] = [NSString stringWithUTF8String:service];
		query[(__bridge id)kSecAttrAccount] = [NSString stringWithUTF8String:account];
		query[(__bridge id)kSecAttrSynchronizable] = (__bridge id)kCFBooleanTrue;
		if (accessGroup != NULL && accessGroup[0] != '\0') {
			query[(__bridge id)kSecAttrAccessGroup] = [NSString stringWithUTF8String:accessGroup];
		}
		NSDictionary *update = @{(__bridge id)kSecValueData: value};
		OSStatus status = SecItemUpdate((__bridge CFDictionaryRef)query, (__bridge CFDictionaryRef)update);
		if (status == errSecItemNotFound) {
			NSMutableDictionary *add = [query mutableCopy];
			add[(__bridge id)kSecValueData] = value;
			add[(__bridge id)kSecAttrAccessible] = (__bridge id)kSecAttrAccessibleAfterFirstUnlock;
			status = SecItemAdd((__bridge CFDictionaryRef)add, NULL);
		}
		return (int)status;
	}
}
*/
import "C"

import (
	"fmt"
	"unsafe"
)

const (
	iosErrSecSuccess              = 0
	iosErrSecItemNotFound         = -25300
	iosErrSecInteractionNotAllow  = -25308
	iosErrSecMissingEntitlement   = -34018
)

type iosKeychain struct{}

func defaultBackend() Backend { return iosKeychain{} }

func mapIOSSecError(op string, status int) error {
	switch status {
	case iosErrSecSuccess:
		return nil
	case iosErrSecItemNotFound:
		return ErrNotFound
	case iosErrSecMissingEntitlement, iosErrSecInteractionNotAllow:
		return ErrUnavailable
	default:
		return fmt.Errorf("icloudsync: %s failed (OSStatus %d)", op, status)
	}
}

func (iosKeychain) Read(service, account, accessGroup string) ([]byte, error) {
	cSvc := C.CString(service)
	defer C.free(unsafe.Pointer(cSvc))
	cAcc := C.CString(account)
	defer C.free(unsafe.Pointer(cAcc))
	var cGrp *C.char
	if accessGroup != "" {
		cGrp = C.CString(accessGroup)
		defer C.free(unsafe.Pointer(cGrp))
	}
	var outBuf unsafe.Pointer
	var outLen C.int
	status := int(C.miyaICloudRead(cSvc, cAcc, cGrp, &outBuf, &outLen))
	if err := mapIOSSecError("read", status); err != nil {
		return nil, err
	}
	if outBuf == nil || outLen == 0 {
		return nil, nil
	}
	defer C.free(outBuf)
	return C.GoBytes(outBuf, outLen), nil
}

func (iosKeychain) Write(service, account, accessGroup string, data []byte) error {
	cSvc := C.CString(service)
	defer C.free(unsafe.Pointer(cSvc))
	cAcc := C.CString(account)
	defer C.free(unsafe.Pointer(cAcc))
	var cGrp *C.char
	if accessGroup != "" {
		cGrp = C.CString(accessGroup)
		defer C.free(unsafe.Pointer(cGrp))
	}
	var ptr unsafe.Pointer
	if len(data) > 0 {
		ptr = unsafe.Pointer(&data[0])
	}
	status := int(C.miyaICloudWrite(cSvc, cAcc, cGrp, ptr, C.int(len(data))))
	return mapIOSSecError("write", status)
}
