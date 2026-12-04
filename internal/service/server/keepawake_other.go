//go:build !darwin || ios

package server

func startKeepAwake() (func(), error) { return nil, nil }
