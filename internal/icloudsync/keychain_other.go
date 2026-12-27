//go:build !darwin

package icloudsync

func defaultBackend() Backend { return nil }
