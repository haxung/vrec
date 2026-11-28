package repository

import (
	"context"
	"database/sql"
	"fmt"
	"os"
	"time"

	"vrec/internal/model"
)

type BatchFile struct {
	ID        int64
	AudioPath string
	S3Key     string
	TaskID    string
	Status    model.OrderStatus
	Failure   string
	UpdatedAt time.Time
}

type BatchStore struct {
	*sql.DB
}

func OpenBatchStore(ctx context.Context, filename string, readOnly bool) (*BatchStore, error) {
	if !readOnly {
		file, err := os.OpenFile(filename, os.O_CREATE|os.O_WRONLY, 0600)
		if err != nil {
			return nil, err
		}
		if err := file.Close(); err != nil {
			return nil, err
		}
	}
	db, err := OpenSQLite(filename, readOnly)
	if err != nil {
		return nil, err
	}
	store := &BatchStore{DB: db}
	if !readOnly {
		_, err = db.ExecContext(ctx, `CREATE TABLE IF NOT EXISTS batch_files (
			id INTEGER PRIMARY KEY, audio_path TEXT NOT NULL UNIQUE,
			audio_s3_key TEXT NOT NULL, asr_task_id TEXT NOT NULL,
			status TEXT NOT NULL, failure TEXT NOT NULL, updated_at TIMESTAMP NOT NULL
		)`)
	} else {
		_, err = db.ExecContext(ctx, "SELECT id FROM batch_files LIMIT 0")
	}
	if err != nil {
		db.Close()
		return nil, fmt.Errorf("open batch state: %w", err)
	}
	return store, nil
}

func (s *BatchStore) Save(ctx context.Context, file BatchFile) error {
	_, err := s.ExecContext(ctx, `INSERT INTO batch_files
		(audio_path, audio_s3_key, asr_task_id, status, failure, updated_at)
		VALUES (?, ?, ?, ?, ?, ?)
		ON CONFLICT(audio_path) DO UPDATE SET audio_s3_key=excluded.audio_s3_key,
		asr_task_id=excluded.asr_task_id, status=excluded.status,
		failure=excluded.failure, updated_at=excluded.updated_at`,
		file.AudioPath, file.S3Key, file.TaskID, file.Status, file.Failure, time.Now().UTC())
	return err
}

func (s *BatchStore) Load(ctx context.Context) (map[string]BatchFile, error) {
	rows, err := s.QueryContext(ctx, `SELECT id, audio_path, audio_s3_key, asr_task_id, status, failure, updated_at FROM batch_files`)
	if err != nil {
		return nil, err
	}
	files, err := scanBatchFiles(rows)
	if err != nil {
		return nil, err
	}
	state := make(map[string]BatchFile, len(files))
	for _, file := range files {
		state[file.AudioPath] = file
	}
	return state, nil
}

type BatchPage struct {
	Files      []BatchFile
	Number     int
	TotalPages int
	Total      int
}

func (s *BatchStore) Page(ctx context.Context, status string, number, size int) (BatchPage, error) {
	tx, err := s.BeginTx(ctx, &sql.TxOptions{ReadOnly: true})
	if err != nil {
		return BatchPage{}, err
	}
	defer tx.Rollback()

	const filter = " FROM batch_files WHERE (? = '' OR status = ?)"
	var page BatchPage
	if err := tx.QueryRowContext(ctx, "SELECT count(*)"+filter, status, status).Scan(&page.Total); err != nil {
		return BatchPage{}, err
	}
	page.TotalPages = max(1, (page.Total+size-1)/size)
	page.Number = min(max(number, 1), page.TotalPages)
	rows, err := tx.QueryContext(ctx, `SELECT id, audio_path, audio_s3_key, asr_task_id, status, failure, updated_at`+
		filter+" ORDER BY id DESC LIMIT ? OFFSET ?", status, status, size, (page.Number-1)*size)
	if err != nil {
		return BatchPage{}, err
	}
	page.Files, err = scanBatchFiles(rows)
	if err != nil {
		return BatchPage{}, err
	}
	return page, tx.Commit()
}

func scanBatchFiles(rows *sql.Rows) ([]BatchFile, error) {
	defer rows.Close()
	var files []BatchFile
	for rows.Next() {
		var f BatchFile
		if err := rows.Scan(&f.ID, &f.AudioPath, &f.S3Key, &f.TaskID, &f.Status, &f.Failure, &f.UpdatedAt); err != nil {
			return nil, err
		}
		files = append(files, f)
	}
	return files, rows.Err()
}

func (s *BatchStore) AudioPath(ctx context.Context, id int64) (string, error) {
	var path string
	err := s.QueryRowContext(ctx, "SELECT audio_path FROM batch_files WHERE id = ?", id).Scan(&path)
	return path, err
}

func (s *BatchStore) Get(ctx context.Context, id int64) (BatchFile, error) {
	var f BatchFile
	err := s.QueryRowContext(ctx, `SELECT id, audio_path, audio_s3_key, asr_task_id, status, failure, updated_at
		FROM batch_files WHERE id = ?`, id).Scan(&f.ID, &f.AudioPath, &f.S3Key, &f.TaskID, &f.Status, &f.Failure, &f.UpdatedAt)
	return f, err
}
