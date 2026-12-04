//go:build ios

package icloudsync

import (
	"context"
	"errors"
	"time"

	"miya/internal/mobile/miyanative"
)

type iosKeychain struct{}

func defaultBackend() Backend { return iosKeychain{} }

func (iosKeychain) Read(service, account, accessGroup string) ([]byte, error) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	data, err := miyanative.ReadICloudSecret(ctx, service, account, accessGroup)
	if errors.Is(err, miyanative.ErrICloudNotFound) {
		return nil, ErrNotFound
	}
	if errors.Is(err, errors.ErrUnsupported) {
		return nil, ErrUnavailable
	}
	return data, err
}

func (iosKeychain) Write(service, account, accessGroup string, data []byte) error {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err := miyanative.WriteICloudSecret(ctx, service, account, accessGroup, data)
	if errors.Is(err, errors.ErrUnsupported) {
		return ErrUnavailable
	}
	return err
}
