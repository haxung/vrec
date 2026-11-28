package repository

import (
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"path/filepath"

	"github.com/mattn/go-sqlite3"
	"vrec/internal/config"
)

//go:embed schema.sql
var schema string

const sqliteDriver = "vrec-sqlite3"

func init() {
	sql.Register(sqliteDriver, &sqlite3.SQLiteDriver{ConnectHook: func(conn *sqlite3.SQLiteConn) error {
		return conn.RegisterFunc("vrec_order_name", orderName, true)
	}})
}

func NewDB(cfg *config.DBConfig) (*sql.DB, error) {
	db, err := OpenSQLite(cfg.Path, false)
	if err != nil {
		return nil, err
	}

	if err := initializeSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize SQLite schema: %w", err)
	}
	return db, nil
}

func OpenSQLite(filename string, readOnly bool) (*sql.DB, error) {
	path, err := filepath.Abs(filename)
	if err != nil {
		return nil, fmt.Errorf("resolve SQLite path: %w", err)
	}
	query := url.Values{"_foreign_keys": {"on"}, "_busy_timeout": {"5000"}}
	if readOnly {
		query.Set("mode", "ro")
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: query.Encode()}
	db, err := sql.Open(sqliteDriver, dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)

	return db, nil
}

func initializeSchema(db *sql.DB) error {
	tx, err := db.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(schema); err != nil {
		return err
	}
	var ownerColumn int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('orders') WHERE name = 'owner_id'").Scan(&ownerColumn); err != nil {
		return err
	}
	if ownerColumn == 0 {
		if _, err := tx.Exec("ALTER TABLE orders ADD COLUMN owner_id INTEGER REFERENCES accounts(id)"); err != nil {
			return err
		}
	}
	var deletedColumn int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('orders') WHERE name = 'deleted_at'").Scan(&deletedColumn); err != nil {
		return err
	}
	if deletedColumn == 0 {
		if _, err := tx.Exec("ALTER TABLE orders ADD COLUMN deleted_at TIMESTAMP"); err != nil {
			return err
		}
	}
	var subtitleColumn int
	if err := tx.QueryRow("SELECT count(*) FROM pragma_table_info('transcription_results') WHERE name = 'subtitle_text'").Scan(&subtitleColumn); err != nil {
		return err
	}
	if subtitleColumn == 0 {
		if _, err := tx.Exec("ALTER TABLE transcription_results ADD COLUMN subtitle_text TEXT"); err != nil {
			return err
		}
	}
	if _, err := tx.Exec("CREATE INDEX IF NOT EXISTS idx_orders_owner ON orders(owner_id, created_at, order_no)"); err != nil {
		return err
	}
	for _, legacy := range []struct{ table, column string }{
		{"transcription_results", "result_s3_key"},
		{"transcription_results", "subtitle_s3_key"},
		{"meeting_summaries", "summary_s3_key"},
	} {
		var present bool
		query := "SELECT EXISTS (SELECT 1 FROM pragma_table_info(?) WHERE name = ?)"
		if err := tx.QueryRow(query, legacy.table, legacy.column).Scan(&present); err != nil {
			return err
		}
		if present {
			if _, err := tx.Exec("ALTER TABLE " + legacy.table + " DROP COLUMN " + legacy.column); err != nil {
				return err
			}
		}
	}
	return tx.Commit()
}
