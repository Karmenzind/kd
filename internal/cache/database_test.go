package cache

import (
	"database/sql"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"sync"
	"testing"
	"time"

	"github.com/Karmenzind/kd/internal/model"
)

func useTestDB(t *testing.T) string {
	t.Helper()

	dbPath := filepath.Join(t.TempDir(), "cache.db")
	db, err := initDBAtPath(dbPath)
	if err != nil {
		t.Fatalf("initDBAtPath() error = %v", err)
	}

	originalDB := LiteDB
	LiteDB = db
	// SanitizeLegacyRows also edits the not-found list and the long-text
	// cache; keep them away from the user's cache directory.
	originalRoot, originalLongText := CACHE_ROOT_PATH, LONG_TEXT_CACHE_FILE
	CACHE_ROOT_PATH = t.TempDir()
	LONG_TEXT_CACHE_FILE = filepath.Join(CACHE_ROOT_PATH, "long_text_results.json")
	t.Cleanup(func() {
		db.Close()
		LiteDB = originalDB
		CACHE_ROOT_PATH, LONG_TEXT_CACHE_FILE = originalRoot, originalLongText
	})
	return dbPath
}

func TestInitDBAtPathCreatesSchema(t *testing.T) {
	useTestDB(t)

	for _, table := range []string{"en", "ch"} {
		var definition string
		err := LiteDB.QueryRow(
			"SELECT sql FROM sqlite_master WHERE type = 'table' AND name = ?",
			table,
		).Scan(&definition)
		if err != nil {
			t.Fatalf("query schema for %q error = %v", table, err)
		}
		if definition == "" {
			t.Fatalf("schema for %q is empty", table)
		}
	}
}

func TestInitDBAtPathRejectsDirectory(t *testing.T) {
	db, err := initDBAtPath(t.TempDir())
	if err == nil {
		db.Close()
		t.Fatal("initDBAtPath() with a directory path returned nil error")
	}
}

func TestInitDBOpensDatabaseUnderCacheRoot(t *testing.T) {
	originalRoot, originalDB := CACHE_ROOT_PATH, LiteDB
	CACHE_ROOT_PATH = t.TempDir()
	t.Cleanup(func() {
		if LiteDB != nil && LiteDB != originalDB {
			LiteDB.Close()
		}
		CACHE_ROOT_PATH, LiteDB = originalRoot, originalDB
	})

	if err := InitDB(); err != nil {
		t.Fatalf("InitDB() error = %v", err)
	}
	wantPath := filepath.Join(CACHE_ROOT_PATH, DB_FILENAME)
	if _, err := os.Stat(wantPath); err != nil {
		t.Fatalf("InitDB() did not create %q: %v", wantPath, err)
	}
}

// The daemon closes and reopens the database while its handlers query it
// (applyTempDB on Windows, after a failed replacement). The race detector
// fails this test when the swap of LiteDB is not guarded.
func TestInitDBWhileQuerying(t *testing.T) {
	originalRoot, originalDB := CACHE_ROOT_PATH, LiteDB
	CACHE_ROOT_PATH = t.TempDir()
	t.Cleanup(func() {
		CloseDB()
		CACHE_ROOT_PATH, LiteDB = originalRoot, originalDB
	})
	if err := InitDB(); err != nil {
		t.Fatal(err)
	}
	if err := setMetaValue("key", "value"); err != nil {
		t.Fatal(err)
	}

	stop := make(chan struct{})
	var wg sync.WaitGroup
	wg.Go(func() {
		for {
			select {
			case <-stop:
				return
			default:
				getMetaValue("key") // fails while the database is closed
			}
		}
	})
	for range 20 {
		if err := CloseDB(); err != nil {
			t.Error(err)
		}
		if err := InitDB(); err != nil {
			t.Error(err)
		}
	}
	close(stop)
	wg.Wait()
	if got, err := getMetaValue("key"); err != nil || got != "value" {
		t.Fatalf("getMetaValue() after reopening = %q, %v", got, err)
	}
}

func TestCachedRowRoundTripAndReplace(t *testing.T) {
	useTestDB(t)

	tests := []struct {
		name  string
		query string
		isEN  bool
	}{
		{name: "English table", query: "abandon", isEN: true},
		{name: "Chinese table", query: "放弃", isEN: false},
	}

	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if err := saveCachedRow(tt.query, tt.isEN, []byte("first")); err != nil {
				t.Fatalf("saveCachedRow(first) error = %v", err)
			}
			if err := saveCachedRow(tt.query, tt.isEN, []byte("replacement")); err != nil {
				t.Fatalf("saveCachedRow(replacement) error = %v", err)
			}

			got, err := getCachedRow(tt.query, tt.isEN)
			if err != nil {
				t.Fatalf("getCachedRow() error = %v", err)
			}
			if want := "replacement"; string(got) != want {
				t.Fatalf("getCachedRow() = %q, want %q", got, want)
			}
		})
	}

	if _, err := getCachedRow("not-present", true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("getCachedRow(missing) error = %v, want sql.ErrNoRows", err)
	}
}

func TestCachedRowFailedWriteRollsBack(t *testing.T) {
	useTestDB(t)

	if err := saveCachedRow("invalid", true, nil); err == nil {
		t.Fatal("saveCachedRow() with nil detail returned nil error")
	}
	if _, err := getCachedRow("invalid", true); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("getCachedRow() after failed write error = %v, want sql.ErrNoRows", err)
	}

	if err := saveCachedRow("valid", true, []byte("value")); err != nil {
		t.Fatalf("saveCachedRow() after rollback error = %v", err)
	}
}

func TestDatabaseTimeRoundTrip(t *testing.T) {
	useTestDB(t)

	want := time.Date(2024, time.November, 5, 13, 14, 15, 123456789, time.FixedZone("UTC+8", 8*60*60))
	if _, err := LiteDB.Exec(
		"INSERT INTO en (query, detail, update_time) VALUES (?, ?, ?)",
		"timestamp", []byte("value"), want,
	); err != nil {
		t.Fatalf("insert timestamp error = %v", err)
	}

	var raw any
	if err := LiteDB.QueryRow("SELECT update_time FROM en WHERE query = ?", "timestamp").Scan(&raw); err != nil {
		t.Fatalf("scan timestamp error = %v", err)
	}
	got, err := parseDatabaseTime(raw)
	if err != nil {
		t.Fatalf("parseDatabaseTime(%T(%v)) error = %v", raw, raw, err)
	}
	if !got.Equal(want) || got.Format("-07:00") != want.Format("-07:00") {
		t.Fatalf("timestamp = %s (%s), want %s (%s)", got, got.Location(), want, want.Location())
	}
}

func TestParseDatabaseTimeCompatibility(t *testing.T) {
	want := time.Date(2024, time.November, 5, 13, 14, 15, 123456789, time.FixedZone("UTC+8", 8*60*60))
	for _, tt := range []struct {
		name  string
		value any
	}{
		{name: "time value", value: want},
		{name: "RFC3339 text", value: "2024-11-05T13:14:15.123456789+08:00"},
		{name: "SQLite text with offset", value: "2024-11-05 13:14:15.123456789+08:00"},
		{name: "Go time string bytes", value: []byte("2024-11-05 13:14:15.123456789 +0800 UTC+8")},
	} {
		t.Run(tt.name, func(t *testing.T) {
			got, err := parseDatabaseTime(tt.value)
			if err != nil {
				t.Fatalf("parseDatabaseTime(%T(%v)) error = %v", tt.value, tt.value, err)
			}
			if !got.Equal(want) {
				t.Fatalf("parseDatabaseTime(%v) = %s, want %s", tt.value, got, want)
			}
		})
	}
}

func TestDatabaseSupportsMultipleOpenHandles(t *testing.T) {
	dbPath := useTestDB(t)
	second, err := initDBAtPath(dbPath)
	if err != nil {
		t.Fatalf("second initDBAtPath() error = %v", err)
	}
	t.Cleanup(func() { second.Close() })

	if err := saveCachedRow("shared", true, []byte("visible")); err != nil {
		t.Fatalf("saveCachedRow() error = %v", err)
	}
	var got []byte
	if err := second.QueryRow("SELECT detail FROM en WHERE query = ?", "shared").Scan(&got); err != nil {
		t.Fatalf("query through second handle error = %v", err)
	}
	if string(got) != "visible" {
		t.Fatalf("second handle detail = %q, want visible", got)
	}
}

// The daemon writes query results while CLI processes open the same file; a
// connection without a busy timeout fails at once with SQLITE_BUSY instead of
// waiting for that short write to finish.
func TestDatabaseConnectionsWaitForLocks(t *testing.T) {
	useTestDB(t)
	ctx := t.Context()

	// Hold two connections at once so the pool cannot hand back the same one.
	var conns []*sql.Conn
	for range 2 {
		conn, err := LiteDB.Conn(ctx)
		if err != nil {
			t.Fatalf("Conn() error = %v", err)
		}
		t.Cleanup(func() { conn.Close() })
		conns = append(conns, conn)
	}
	for i, conn := range conns {
		var timeout int
		if err := conn.QueryRowContext(ctx, "PRAGMA busy_timeout").Scan(&timeout); err != nil {
			t.Fatalf("connection %d: PRAGMA busy_timeout error = %v", i, err)
		}
		if timeout != 5000 {
			t.Fatalf("connection %d: busy_timeout = %d, want 5000", i, timeout)
		}
	}
}

func TestDatabaseSupportsConcurrentReads(t *testing.T) {
	useTestDB(t)

	const workers = 8
	for worker := range workers {
		query := fmt.Sprintf("concurrent-%d", worker)
		value := []byte(fmt.Sprintf("value-%d", worker))
		if err := saveCachedRow(query, true, value); err != nil {
			t.Fatalf("seed %q: %v", query, err)
		}
	}

	start := make(chan struct{})
	errorsByWorker := make(chan error, workers)
	var wg sync.WaitGroup
	for worker := range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			query := fmt.Sprintf("concurrent-%d", worker)
			want := []byte(fmt.Sprintf("value-%d", worker))
			got, err := getCachedRow(query, true)
			if err != nil {
				errorsByWorker <- fmt.Errorf("read %q: %w", query, err)
				return
			}
			if !reflect.DeepEqual(got, want) {
				errorsByWorker <- fmt.Errorf("read %q = %q, want %q", query, got, want)
			}
		}()
	}
	close(start)
	wg.Wait()
	close(errorsByWorker)
	for err := range errorsByWorker {
		t.Error(err)
	}
}

func TestDatabasePersistsAcrossReopen(t *testing.T) {
	dbPath := useTestDB(t)
	if err := saveCachedRow("persistent", true, []byte("value")); err != nil {
		t.Fatalf("saveCachedRow() error = %v", err)
	}
	if err := LiteDB.Close(); err != nil {
		t.Fatalf("Close() error = %v", err)
	}

	reopened, err := initDBAtPath(dbPath)
	if err != nil {
		t.Fatalf("reopen database error = %v", err)
	}
	LiteDB = reopened
	t.Cleanup(func() { reopened.Close() })

	got, err := getCachedRow("persistent", true)
	if err != nil {
		t.Fatalf("getCachedRow() after reopen error = %v", err)
	}
	if want := "value"; string(got) != want {
		t.Fatalf("getCachedRow() after reopen = %q, want %q", got, want)
	}
}

func TestExistingSchemaCompatibility(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "existing.db")
	db, err := sql.Open(sqliteDriverName, dbPath)
	if err != nil {
		t.Fatalf("sql.Open() error = %v", err)
	}
	if _, err = db.Exec(schema); err != nil {
		t.Fatalf("create existing schema error = %v", err)
	}
	if _, err = db.Exec(
		"INSERT INTO en (query, detail, update_time) VALUES (?, ?, ?)",
		"existing", []byte("unchanged"), time.Now(),
	); err != nil {
		t.Fatalf("insert existing row error = %v", err)
	}
	if err = db.Close(); err != nil {
		t.Fatalf("close existing database error = %v", err)
	}

	db, err = initDBAtPath(dbPath)
	if err != nil {
		t.Fatalf("initDBAtPath(existing database) error = %v", err)
	}
	originalDB := LiteDB
	LiteDB = db
	t.Cleanup(func() {
		db.Close()
		LiteDB = originalDB
	})

	got, err := getCachedRow("existing", true)
	if err != nil {
		t.Fatalf("getCachedRow(existing) error = %v", err)
	}
	if want := "unchanged"; string(got) != want {
		t.Fatalf("existing row = %q, want %q", got, want)
	}
}

func TestQueryCacheRoundTrip(t *testing.T) {
	useTestDB(t)

	source := &model.Result{
		BaseResult: &model.BaseResult{Query: "abandon", IsEN: true, Found: true},
		Keyword:    "abandon",
		Pronounce:  map[string]string{"uk": "əˈbændən"},
		Paraphrase: []string{"v. 放弃"},
		Examples:   map[string][][]string{"sentences": {{"Never abandon hope.", "永远不要放弃希望。"}}},
	}
	if err := UpdateQueryCache(source); err != nil {
		t.Fatalf("UpdateQueryCache() error = %v", err)
	}

	got := &model.Result{BaseResult: &model.BaseResult{Query: source.Query, IsEN: source.IsEN}}
	if err := GetCachedQuery(got); err != nil {
		t.Fatalf("GetCachedQuery() error = %v", err)
	}

	if got.Keyword != source.Keyword ||
		!reflect.DeepEqual(got.Pronounce, source.Pronounce) ||
		!reflect.DeepEqual(got.Paraphrase, source.Paraphrase) ||
		!reflect.DeepEqual(got.Examples, source.Examples) {
		t.Fatalf("cached result = %+v, want payload from %+v", got, source)
	}
}

func TestQueryCacheSkipsNotFoundResult(t *testing.T) {
	useTestDB(t)

	r := &model.Result{BaseResult: &model.BaseResult{Query: "missing", IsEN: true, Found: false}}
	if err := UpdateQueryCache(r); err != nil {
		t.Fatalf("UpdateQueryCache() error = %v", err)
	}
	if _, err := getCachedRow(r.Query, r.IsEN); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("getCachedRow() error = %v, want sql.ErrNoRows", err)
	}
}

func TestGetCachedQueryRejectsCorruptDetail(t *testing.T) {
	useTestDB(t)

	if err := saveCachedRow("broken", true, []byte("not-zlib")); err != nil {
		t.Fatalf("saveCachedRow() error = %v", err)
	}
	got := &model.Result{BaseResult: &model.BaseResult{Query: "broken", IsEN: true}}
	if err := GetCachedQuery(got); err == nil {
		t.Fatal("GetCachedQuery() with corrupt zlib returned nil error")
	}
}

func TestGetCachedQueryRejectsInvalidJSON(t *testing.T) {
	useTestDB(t)

	detail, err := compressDetail([]byte("not-json"))
	if err != nil {
		t.Fatalf("compressDetail() error = %v", err)
	}
	if err := saveCachedRow("bad-json", true, detail); err != nil {
		t.Fatalf("saveCachedRow() error = %v", err)
	}
	got := &model.Result{BaseResult: &model.BaseResult{Query: "bad-json", IsEN: true}}
	if err := GetCachedQuery(got); err == nil {
		t.Fatal("GetCachedQuery() with invalid JSON returned nil error")
	}
}

func TestParseDatabaseTimeRejectsUnsupportedValues(t *testing.T) {
	if _, err := parseDatabaseTime(nil); err == nil {
		t.Fatal("parseDatabaseTime(nil) returned nil error")
	}
	if _, err := parseDatabaseTime(42); err == nil {
		t.Fatal("parseDatabaseTime(int) returned nil error")
	}
	if _, err := parseDatabaseTime("not-a-timestamp"); err == nil {
		t.Fatal("parseDatabaseTime(garbage) returned nil error")
	}
}

func TestDefinitions(t *testing.T) {
	dir := filepath.Join(t.TempDir(), "dir with # and %")
	if err := os.MkdirAll(dir, 0o755); err != nil {
		t.Fatal(err)
	}
	dbPath := filepath.Join(dir, "cache.db")
	db, err := initDBAtPath(dbPath)
	if err != nil {
		t.Fatal(err)
	}
	originalDB := LiteDB
	LiteDB = db
	t.Cleanup(func() { LiteDB = originalDB })
	save := func(query string, para []string) {
		t.Helper()
		r := &model.Result{BaseResult: &model.BaseResult{Query: query, Found: true, IsEN: true}, Paraphrase: para}
		if err := UpdateQueryCache(r); err != nil {
			t.Fatal(err)
		}
	}
	save("zone", []string{" n. 地带；区域 ", "vt. 划分"})
	save("blank", nil)
	if err := saveCachedRow("broken", true, []byte("not zlib")); err != nil {
		t.Fatal(err)
	}
	db.Close()
	LiteDB = originalDB

	got := Definitions(dbPath, []string{"zone", "blank", "broken", "missing"})
	if want := map[string]string{"zone": "n. 地带；区域"}; !reflect.DeepEqual(got, want) {
		t.Fatalf("Definitions() = %q, want %q", got, want)
	}

	missing := filepath.Join(t.TempDir(), "none.db")
	if got := Definitions(missing, []string{"zone"}); len(got) != 0 {
		t.Fatalf("Definitions() of a missing database = %q", got)
	}
	if _, err := os.Stat(missing); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("Definitions() created %s: %v", missing, err)
	}
}

func TestValidateDB(t *testing.T) {
	dir := t.TempDir()
	good := filepath.Join(dir, "good.db")
	db, err := initDBAtPath(good)
	if err != nil {
		t.Fatal(err)
	}
	db.Close()
	if err := ValidateDB(good); err != nil {
		t.Fatalf("ValidateDB(good) = %v", err)
	}

	noEN := filepath.Join(dir, "other.db")
	other, err := sql.Open(sqliteDriverName, noEN)
	if err != nil {
		t.Fatal(err)
	}
	_, execErr := other.Exec("CREATE TABLE other (value TEXT)")
	if err := errors.Join(execErr, other.Close()); err != nil {
		t.Fatal(err)
	}

	body, err := os.ReadFile(good)
	if err != nil {
		t.Fatal(err)
	}
	truncated := filepath.Join(dir, "truncated.db")
	html := filepath.Join(dir, "page.db")
	short := filepath.Join(dir, "short.db")
	for path, content := range map[string][]byte{
		truncated: body[:len(body)/2],
		html:      []byte("<html>404</html>"),
		short:     []byte("SQL"),
	} {
		if err := os.WriteFile(path, content, 0o600); err != nil {
			t.Fatal(err)
		}
	}
	for _, path := range []string{noEN, truncated, html, short, filepath.Join(dir, "missing.db")} {
		if err := ValidateDB(path); err == nil {
			t.Errorf("ValidateDB(%s) = nil, want an error", filepath.Base(path))
		}
	}
	if body2, _ := os.ReadFile(good); string(body2) != string(body) {
		t.Fatal("ValidateDB changed the database")
	}
}
