//go:build darwin && !ios

package chromecookiesync

import (
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync"
	"time"
	"unsafe"

	"github.com/ebitengine/purego"
)

const (
	sqliteOK            = 0
	sqliteRow           = 100
	sqliteDone          = 101
	sqliteNull          = 5
	sqliteOpenReadOnly  = 0x00000001
	sqliteOpenReadWrite = 0x00000002
)

type sqliteAPI struct {
	err error

	openV2     func(filename string, ppDb *uintptr, flags int32, zVfs uintptr) int32
	closeV2    func(db uintptr) int32
	prepareV2  func(db uintptr, zSql string, nByte int32, ppStmt *uintptr, pzTail uintptr) int32
	step       func(stmt uintptr) int32
	finalize   func(stmt uintptr) int32
	columnInt  func(stmt uintptr, iCol int32) int64
	columnText func(stmt uintptr, iCol int32) uintptr
	columnBlob func(stmt uintptr, iCol int32) uintptr
	columnSize func(stmt uintptr, iCol int32) int32
	columnType func(stmt uintptr, iCol int32) int32
}

var loadSQLiteAPI = sync.OnceValue(func() *sqliteAPI {
	lib, err := purego.Dlopen("/usr/lib/libsqlite3.dylib", purego.RTLD_LAZY|purego.RTLD_GLOBAL)
	if err != nil {
		return &sqliteAPI{err: err}
	}
	a := &sqliteAPI{}
	for _, fn := range []struct {
		target any
		name   string
	}{
		{&a.openV2, "sqlite3_open_v2"},
		{&a.closeV2, "sqlite3_close_v2"},
		{&a.prepareV2, "sqlite3_prepare_v2"},
		{&a.step, "sqlite3_step"},
		{&a.finalize, "sqlite3_finalize"},
		{&a.columnInt, "sqlite3_column_int64"},
		{&a.columnText, "sqlite3_column_text"},
		{&a.columnBlob, "sqlite3_column_blob"},
		{&a.columnSize, "sqlite3_column_bytes"},
		{&a.columnType, "sqlite3_column_type"},
	} {
		sym, err := purego.Dlsym(lib, fn.name)
		if err != nil {
			a.err = err
			return a
		}
		purego.RegisterFunc(fn.target, sym)
	}
	return a
})

func readCookiesSQLite(dbPath string) (int, []RawCookie, error) {
	a := loadSQLiteAPI()
	if a.err != nil {
		return 0, nil, ErrUnsupported
	}
	// Retry once if Chrome was mid-checkpoint while we snapshotted the DB + WAL.
	metaVersion, rows, err := a.readSnapshot(dbPath)
	if err != nil {
		time.Sleep(150 * time.Millisecond)
		metaVersion, rows, err = a.readSnapshot(dbPath)
	}
	return metaVersion, rows, err
}

func (a *sqliteAPI) readSnapshot(dbPath string) (int, []RawCookie, error) {
	tmpDir, err := os.MkdirTemp("", "miya-chrome-cookies-*")
	if err != nil {
		return 0, nil, err
	}
	defer os.RemoveAll(tmpDir)
	_ = os.Chmod(tmpDir, 0700)

	dst := filepath.Join(tmpDir, "Cookies")
	if err := copyPrivateFile(dbPath, dst); err != nil {
		return 0, nil, err
	}
	for _, suffix := range []string{"-wal", "-shm"} {
		if _, statErr := os.Stat(dbPath + suffix); statErr == nil {
			_ = copyPrivateFile(dbPath+suffix, dst+suffix)
		}
	}

	var db uintptr
	rc := a.openV2(dst, &db, sqliteOpenReadWrite, 0)
	if rc != sqliteOK {
		if db != 0 {
			a.closeV2(db)
			db = 0
		}
		rc = a.openV2(dst, &db, sqliteOpenReadOnly, 0)
		if rc != sqliteOK {
			if db != 0 {
				a.closeV2(db)
			}
			return 0, nil, fmt.Errorf("open Chrome cookies database failed (sqlite rc=%d)", rc)
		}
	}
	defer a.closeV2(db)

	metaVersion := a.readMetaVersion(db)
	cols, err := a.readCookieColumns(db)
	if err != nil {
		return 0, nil, err
	}
	hasExpiresExpr := "1"
	if cols["has_expires"] {
		hasExpiresExpr = "has_expires"
	}
	partitionExpr := "''"
	if cols["top_frame_site_key"] {
		partitionExpr = "top_frame_site_key"
	}

	query := fmt.Sprintf(
		"SELECT host_key, name, value, encrypted_value, path, expires_utc, is_secure, is_httponly, samesite, %s, %s FROM cookies",
		hasExpiresExpr, partitionExpr,
	)
	var stmt uintptr
	if rc := a.prepareV2(db, query, -1, &stmt, 0); rc != sqliteOK {
		return 0, nil, fmt.Errorf("prepare cookies query failed (sqlite rc=%d)", rc)
	}
	defer a.finalize(stmt)

	var rows []RawCookie
	for {
		rc := a.step(stmt)
		if rc == sqliteDone {
			break
		}
		if rc != sqliteRow {
			return 0, nil, fmt.Errorf("step cookies query failed (sqlite rc=%d)", rc)
		}
		rows = append(rows, RawCookie{
			HostKey:        a.textCol(stmt, 0),
			Name:           a.textCol(stmt, 1),
			Value:          a.textCol(stmt, 2),
			EncryptedValue: a.blobCol(stmt, 3),
			Path:           a.textCol(stmt, 4),
			ExpiresUTC:     a.columnInt(stmt, 5),
			IsSecure:       a.columnInt(stmt, 6) != 0,
			IsHTTPOnly:     a.columnInt(stmt, 7) != 0,
			SameSite:       int(a.columnInt(stmt, 8)),
			HasExpires:     a.columnInt(stmt, 9) != 0,
			PartitionKey:   a.textCol(stmt, 10),
		})
	}
	return metaVersion, rows, nil
}

func (a *sqliteAPI) readMetaVersion(db uintptr) int {
	var stmt uintptr
	if a.prepareV2(db, "SELECT value FROM meta WHERE key = 'version'", -1, &stmt, 0) != sqliteOK {
		return 0
	}
	defer a.finalize(stmt)
	if a.step(stmt) != sqliteRow {
		return 0
	}
	v, err := strconv.Atoi(strings.TrimSpace(a.textCol(stmt, 0)))
	if err != nil {
		return 0
	}
	return v
}

func (a *sqliteAPI) readCookieColumns(db uintptr) (map[string]bool, error) {
	var stmt uintptr
	if rc := a.prepareV2(db, "PRAGMA table_info(cookies)", -1, &stmt, 0); rc != sqliteOK {
		return nil, fmt.Errorf("inspect cookies schema failed (sqlite rc=%d)", rc)
	}
	defer a.finalize(stmt)

	cols := make(map[string]bool)
	for {
		rc := a.step(stmt)
		if rc == sqliteDone {
			break
		}
		if rc != sqliteRow {
			return nil, fmt.Errorf("read cookies schema failed (sqlite rc=%d)", rc)
		}
		cols[a.textCol(stmt, 1)] = true
	}
	if len(cols) == 0 {
		return nil, errors.New("cookies table not found")
	}
	return cols, nil
}

func (a *sqliteAPI) textCol(stmt uintptr, col int32) string {
	if a.columnType(stmt, col) == sqliteNull {
		return ""
	}
	ptr := a.columnText(stmt, col)
	n := a.columnSize(stmt, col)
	if ptr == 0 || n <= 0 {
		return ""
	}
	return string(unsafe.Slice(*(**byte)(unsafe.Pointer(&ptr)), int(n)))
}

func (a *sqliteAPI) blobCol(stmt uintptr, col int32) []byte {
	if a.columnType(stmt, col) == sqliteNull {
		return nil
	}
	ptr := a.columnBlob(stmt, col)
	n := a.columnSize(stmt, col)
	if ptr == 0 || n <= 0 {
		return nil
	}
	return append([]byte(nil), unsafe.Slice(*(**byte)(unsafe.Pointer(&ptr)), int(n))...)
}

func copyPrivateFile(src, dst string) error {
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	out, err := os.OpenFile(dst, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0600)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(out, in)
	closeErr := out.Close()
	if copyErr != nil {
		return copyErr
	}
	return closeErr
}
