//go:build darwin && !ios

package icloudsync

import (
	"fmt"

	"miya/internal/keychain"
)

type darwinKeychain struct{}

func defaultBackend() Backend { return darwinKeychain{} }

func mapSecError(op string, status int32) error {
	switch status {
	case keychain.ErrSecSuccess:
		return nil
	case keychain.ErrSecItemNotFound:
		return ErrNotFound
	case keychain.ErrSecMissingEntitlement, keychain.ErrSecInteractionNotAllowed:
		return ErrUnavailable
	default:
		return fmt.Errorf("icloudsync: %s failed (OSStatus %d)", op, status)
	}
}

func (darwinKeychain) Read(service, account, accessGroup string) ([]byte, error) {
	data, status, err := keychain.ReadGenericPassword(keychain.Query{
		Service:        service,
		Account:        account,
		AccessGroup:    accessGroup,
		Synchronizable: true,
		DataProtection: true,
	})
	if err != nil {
		return nil, ErrUnavailable
	}
	if err := mapSecError("read", status); err != nil {
		return nil, err
	}
	return data, nil
}

func (darwinKeychain) Write(service, account, accessGroup string, data []byte) error {
	op, status, err := keychain.WriteGenericPassword(keychain.Query{
		Service:        service,
		Account:        account,
		AccessGroup:    accessGroup,
		Synchronizable: true,
		DataProtection: true,
	}, data)
	if err != nil {
		return ErrUnavailable
	}
	return mapSecError(op, status)
}
