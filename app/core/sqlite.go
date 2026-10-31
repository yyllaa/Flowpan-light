package core

import (
	"database/sql"
	"fmt"

	_ "github.com/mattn/go-sqlite3"
)

const (
	SQLiteBusyFastMS   = 3000
	SQLiteBusyNormalMS = 5000
	SQLiteBusyLongMS   = 30000
)

func OpenSQLiteDB(filename string, busyTimeoutMS int) (*sql.DB, error) {
	if busyTimeoutMS <= 0 {
		busyTimeoutMS = SQLiteBusyNormalMS
	}
	db, err := sql.Open("sqlite3", fmt.Sprintf("%s?_busy_timeout=%d&_journal_mode=WAL&_synchronous=NORMAL", filename, busyTimeoutMS))
	if err != nil {
		return nil, err
	}
	db.SetMaxOpenConns(1)
	db.SetMaxIdleConns(1)
	if _, err := db.Exec(fmt.Sprintf(`
		PRAGMA busy_timeout = %d;
		PRAGMA journal_mode = WAL;
		PRAGMA synchronous = NORMAL;
		PRAGMA temp_store = MEMORY;
		PRAGMA cache_size = -16384;
		PRAGMA mmap_size = 134217728;
		PRAGMA wal_autocheckpoint = 1000;
		PRAGMA journal_size_limit = 67108864;
		PRAGMA analysis_limit = 1000;
		PRAGMA optimize;
	`, busyTimeoutMS)); err != nil {
		_ = db.Close()
		return nil, err
	}
	return db, nil
}

func EnsureSQLiteColumn(db *sql.DB, table string, name string, definition string) error {
	if !validSQLiteIdentifier(table) {
		return fmt.Errorf("invalid sqlite table name %q", table)
	}
	if !validSQLiteIdentifier(name) {
		return fmt.Errorf("invalid sqlite column name %q", name)
	}
	rows, err := db.Query(fmt.Sprintf(`PRAGMA table_info(%s)`, table))
	if err != nil {
		return err
	}
	defer func() { _ = rows.Close() }()
	for rows.Next() {
		var cid int
		var columnName, columnType string
		var notNull int
		var defaultValue any
		var pk int
		if err := rows.Scan(&cid, &columnName, &columnType, &notNull, &defaultValue, &pk); err != nil {
			return err
		}
		if columnName == name {
			return rows.Err()
		}
	}
	if err := rows.Err(); err != nil {
		return err
	}
	_, err = db.Exec(fmt.Sprintf(`ALTER TABLE %s ADD COLUMN %s %s`, table, name, definition))
	return err
}

func validSQLiteIdentifier(value string) bool {
	if value == "" {
		return false
	}
	for i := 0; i < len(value); i++ {
		c := value[i]
		if c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || i > 0 && c >= '0' && c <= '9' {
			continue
		}
		return false
	}
	return true
}
