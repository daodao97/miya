//go:build !darwin || ios

package chromecookiesync

func readChromeSafeStoragePassword() ([]byte, error) {
	return nil, ErrUnsupported
}
