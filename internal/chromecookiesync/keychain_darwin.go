//go:build darwin && !ios

package chromecookiesync

import (
	"fmt"

	"miya/internal/keychain"
)

func readGenericPassword(service, account string) ([]byte, error) {
	data, status, err := keychain.ReadGenericPassword(keychain.Query{
		Service: service,
		Account: account,
	})
	if err != nil {
		return nil, ErrUnsupported
	}
	switch status {
	case keychain.ErrSecSuccess:
		return data, nil
	case keychain.ErrSecItemNotFound:
		return nil, ErrKeychainNotFound
	case keychain.ErrSecUserCanceled, keychain.ErrSecAuthFailed, keychain.ErrSecInteractionNotAllowed:
		return nil, ErrKeychainDenied
	default:
		return nil, fmt.Errorf("chromecookiesync: keychain read failed (OSStatus %d)", status)
	}
}

func readChromeSafeStoragePassword() ([]byte, error) {
	pw, err := readGenericPassword("Chrome Safe Storage", "Chrome")
	if err == ErrKeychainNotFound {
		pw, err = readGenericPassword("Chrome Safe Storage", "")
	}
	return pw, err
}
