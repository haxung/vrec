package repository

import (
	"database/sql"
	_ "embed"
	"fmt"
	"net/url"
	"path/filepath"

	_ "github.com/mattn/go-sqlite3"
	"vrec/internal/config"
)

//go:embed schema.sql
var schema string

func NewDB(cfg *config.DBConfig) (*sql.DB, error) {
	path, err := filepath.Abs(cfg.Path)
	if err != nil {
		return nil, fmt.Errorf("resolve SQLite path: %w", err)
	}
	dsn := url.URL{Scheme: "file", Path: filepath.ToSlash(path), RawQuery: "_foreign_keys=on&_busy_timeout=5000"}
	db, err := sql.Open("sqlite3", dsn.String())
	if err != nil {
		return nil, fmt.Errorf("open SQLite: %w", err)
	}
	db.SetMaxOpenConns(1)

	if err := initializeSchema(db); err != nil {
		db.Close()
		return nil, fmt.Errorf("initialize SQLite schema: %w", err)
	}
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
	if _, err := tx.Exec("CREATE INDEX IF NOT EXISTS idx_orders_owner ON orders(owner_id, created_at, order_no)"); err != nil {
		return err
	}
	return tx.Commit()
}
