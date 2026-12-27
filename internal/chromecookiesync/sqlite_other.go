//go:build !darwin || ios

package chromecookiesync

func readCookiesSQLite(dbPath string) (int, []RawCookie, error) {
	return 0, nil, ErrUnsupported
}
