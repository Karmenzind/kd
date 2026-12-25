package cache

import (
	"database/sql"
	"errors"
	"fmt"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"go.uber.org/zap"
	_ "modernc.org/sqlite"
)

var DB_FILENAME = "kd_data.db"

// LiteDB is the open cache database. Code that may run while the daemon
// reopens it (see InitDB) reads it through currentDB.
var LiteDB *sql.DB

// liteDBMu guards the LiteDB variable itself, not the database: the daemon
// closes and reopens the database on Windows while its handlers query it.
var liteDBMu sync.RWMutex

func currentDB() *sql.DB {
	liteDBMu.RLock()
	defer liteDBMu.RUnlock()
	return LiteDB
}

// CloseDB closes the database InitDB opened. Queries fail until InitDB runs
// again.
func CloseDB() error {
	if db := currentDB(); db != nil {
		return db.Close()
	}
	return nil
}

const sqliteDriverName = "sqlite"

const schema = `
CREATE TABLE IF NOT EXISTS en (
    query text NOT NULL UNIQUE PRIMARY KEY,
    detail text NOT NULL,
    update_time datetime NOT NULL) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS ch (
    query text NOT NULL UNIQUE PRIMARY KEY,
    detail text NOT NULL,
    update_time datetime NOT NULL) WITHOUT ROWID;

CREATE TABLE IF NOT EXISTS meta (
    key text NOT NULL UNIQUE PRIMARY KEY,
    value text NOT NULL,
    update_time datetime NOT NULL) WITHOUT ROWID;
`

// busyTimeoutDSN makes every pooled connection wait up to 5 seconds for a lock
// held by another process (usually the daemon saving a result) instead of
// failing at once with SQLITE_BUSY.
const busyTimeoutDSN = "?_pragma=busy_timeout(5000)"

func initDBAtPath(dbPath string) (*sql.DB, error) {
	db, err := sql.Open(sqliteDriverName, dbPath+busyTimeoutDSN)
	if err != nil {
		zap.S().Errorf("Failed to open litedb: %s", err)
		return nil, err
	}

	_, err = db.Exec(schema)
	if err != nil {
		db.Close()
		zap.S().Errorf("Failed to create tables: %s", err)
		return nil, err
	}
	return db, nil
}

func InitDB() error {
	dbPath := filepath.Join(CACHE_ROOT_PATH, DB_FILENAME)
	db, err := initDBAtPath(dbPath)
	if err != nil {
		return err
	}
	liteDBMu.Lock()
	LiteDB = db
	liteDBMu.Unlock()
	return nil
}

func getCachedRow(query string, isEN bool) ([]byte, error) {
	var err error
	var sql string
	if isEN {
		sql = "SELECT detail, update_time FROM en WHERE query = ?"
	} else {
		sql = "SELECT detail, update_time FROM ch WHERE query = ?"
	}
	row := currentDB().QueryRow(sql, query)
	if row.Err() != nil {
		zap.S().Warnf("Failed to query %s: %s", query, row.Err())
		return []byte{}, row.Err()
	}
	var updateValue any
	var detail []byte

	err = row.Scan(&detail, &updateValue)
	if err != nil {
		return []byte{}, err
	}
	if updateTime, timeErr := parseDatabaseTime(updateValue); timeErr == nil {
		zap.S().Debugf("Got %s with detail length %d update time: %s", query, len(detail), updateTime)
	} else {
		zap.S().Debugf("Got %s with detail length %d and unrecognized update time %q", query, len(detail), updateValue)
	}
	return detail, nil
}

func parseDatabaseTime(value any) (time.Time, error) {
	if value == nil {
		return time.Time{}, errors.New("database time is nil")
	}
	if parsed, ok := value.(time.Time); ok {
		return parsed, nil
	}

	var text string
	switch value := value.(type) {
	case string:
		text = value
	case []byte:
		text = string(value)
	default:
		return time.Time{}, fmt.Errorf("unsupported database time type %T", value)
	}
	text = strings.TrimSpace(text)
	fields := strings.Fields(text)
	if len(fields) == 4 {
		if parsed, err := time.Parse("2006-01-02 15:04:05.999999999 -0700", strings.Join(fields[:3], " ")); err == nil {
			return parsed, nil
		}
	}
	for _, layout := range []string{
		time.RFC3339Nano,
		"2006-01-02 15:04:05.999999999-07:00",
		"2006-01-02 15:04:05.999999999 -0700 MST",
		"2006-01-02 15:04:05.999999999",
		"2006-01-02 15:04:05",
	} {
		if parsed, err := time.Parse(layout, text); err == nil {
			return parsed, nil
		}
	}
	return time.Time{}, fmt.Errorf("unsupported database time %q", text)
}

func saveCachedRow(query string, isEN bool, detail []byte) error {
	var table string
	var err error
	if isEN {
		table = "en"
	} else {
		table = "ch"
	}
	tx, err := currentDB().Begin()
	if err != nil {
		zap.S().Warnf("Failed to open transaction for %s: %s", query, err)
		return err
	}
	defer tx.Rollback()
	sql := fmt.Sprintf("INSERT OR REPLACE INTO %s (query, detail, update_time) VALUES(?, ?, ?)", table)
	_, err = tx.Exec(sql, query, detail, time.Now())
	if err != nil {
		zap.S().Warnf("Failed to insert %s: %s", query, err)
		return err
	}
	err = tx.Commit()
	if err != nil {
		zap.S().Warnf("Failed to commit transaction for %s: %s", query, err)
	}
	return err
}

// getMetaValue 读取meta表中的配置项，不存在时返回空字符串。
func getMetaValue(key string) (string, error) {
	var value string
	err := currentDB().QueryRow("SELECT value FROM meta WHERE key = ?", key).Scan(&value)
	if errors.Is(err, sql.ErrNoRows) {
		return "", nil
	}
	if err != nil {
		zap.S().Warnf("Failed to read meta %q: %s", key, err)
		return "", err
	}
	return value, nil
}

func setMetaValue(key string, value string) error {
	_, err := currentDB().Exec(
		"INSERT OR REPLACE INTO meta (key, value, update_time) VALUES (?, ?, ?)",
		key, value, time.Now(),
	)
	if err != nil {
		zap.S().Warnf("Failed to write meta %q: %s", key, err)
	}
	return err
}
