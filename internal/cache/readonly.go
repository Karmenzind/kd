package cache

import (
	"database/sql"
	"encoding/json"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"
)

// Definitions returns the first paraphrase cached for each of the English
// words, keyed by word, for shell completion to show beside its candidates.
// Words the database at dbPath does not hold are left out.
//
// The shell runs kd on every Tab, so it opens the database read-only without
// creating it or its tables, logs nothing, and waits only briefly for a lock
// the daemon holds. Any failure gives fewer definitions, never an error:
// completion works without them.
func Definitions(dbPath string, words []string) map[string]string {
	defs := map[string]string{}
	if len(words) == 0 {
		return defs
	}
	db := openReadOnly(dbPath)
	if db == nil {
		return defs
	}
	defer db.Close()
	stmt, err := db.Prepare("SELECT detail FROM en WHERE query = ?")
	if err != nil {
		return defs
	}
	defer stmt.Close()

	for _, w := range words {
		var detail []byte
		if stmt.QueryRow(w).Scan(&detail) != nil {
			continue
		}
		body, err := decompressDetail(detail)
		if err != nil {
			continue
		}
		var r struct {
			Paraphrase []string `json:"para"`
		}
		if json.Unmarshal(body, &r) != nil || len(r.Paraphrase) == 0 {
			continue
		}
		if p := strings.TrimSpace(r.Paraphrase[0]); p != "" {
			defs[w] = p
		}
	}
	return defs
}

// Words returns the English words cached in the database at dbPath that start
// with prefix, in byte order, for shell completion. It reads only the rows of
// that prefix, through the primary key, and like Definitions it never creates
// the database and returns fewer words, never an error, when it fails.
func Words(dbPath, prefix string) []string {
	if prefix == "" {
		return nil
	}
	db := openReadOnly(dbPath)
	if db == nil {
		return nil
	}
	defer db.Close()
	// Every key that starts with prefix sorts at or after it and before
	// prefix followed by the highest byte.
	rows, err := db.Query("SELECT query FROM en WHERE query >= ? AND query < ? ORDER BY query", prefix, prefix+"\xff")
	if err != nil {
		return nil
	}
	defer rows.Close()
	var words []string
	for rows.Next() {
		var w string
		if rows.Scan(&w) == nil && strings.HasPrefix(w, prefix) {
			words = append(words, w)
		}
	}
	return words
}

// openReadOnly opens the database at dbPath for reading, or returns nil when
// it is missing or cannot be opened.
func openReadOnly(dbPath string) *sql.DB {
	if _, err := os.Stat(dbPath); err != nil {
		return nil
	}
	db, err := sql.Open(sqliteDriverName, readOnlyDSN(dbPath))
	if err != nil {
		return nil
	}
	return db
}

// readOnlyDSN opens path as an SQLite URI in read-only mode, so a missing file
// is not created. Characters that URIs reserve are escaped.
func readOnlyDSN(path string) string {
	escaped := strings.NewReplacer("%", "%25", "?", "%3f", "#", "%23", " ", "%20").
		Replace(filepath.ToSlash(path))
	if !strings.HasPrefix(escaped, "/") {
		// A Windows drive path (C:/...) needs a leading slash in a URI.
		escaped = "/" + escaped
	}
	return "file://" + escaped + "?mode=ro&_pragma=busy_timeout(100)&_pragma=query_only(1)"
}

// sqliteHeader starts every SQLite database file.
const sqliteHeader = "SQLite format 3\x00"

// ValidateDB checks that the file at path is an intact kd database before it
// replaces the current one: an SQLite file that passes quick_check and holds
// the en table. It opens the file read-only and never changes it.
func ValidateDB(path string) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	header := make([]byte, len(sqliteHeader))
	_, err = io.ReadFull(f, header)
	f.Close()
	if err != nil || string(header) != sqliteHeader {
		return fmt.Errorf("%s is not an SQLite database", path)
	}
	db := openReadOnly(path)
	if db == nil {
		return fmt.Errorf("failed to open %s", path)
	}
	defer db.Close()
	var result string
	if err := db.QueryRow("PRAGMA quick_check").Scan(&result); err != nil {
		return fmt.Errorf("quick_check of %s: %w", path, err)
	}
	if result != "ok" {
		return fmt.Errorf("quick_check of %s: %s", path, result)
	}
	var n int
	if err := db.QueryRow("SELECT count(*) FROM sqlite_master WHERE type = 'table' AND name = 'en'").Scan(&n); err != nil || n != 1 {
		return fmt.Errorf("%s has no en table", path)
	}
	return nil
}
