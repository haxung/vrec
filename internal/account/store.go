package account

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"errors"
	"regexp"
	"time"

	"github.com/mattn/go-sqlite3"
	"golang.org/x/crypto/bcrypt"
)

const Lifetime = 24 * time.Hour

var (
	ErrInvalidLogin  = errors.New("invalid username or password")
	ErrNoAccount     = errors.New("account not found")
	ErrAccountExists = errors.New("account already exists")
	usernameFormat   = regexp.MustCompile(`^[A-Za-z0-9_.-]{1,64}$`)
)

type User struct {
	ID       int64  `json:"-"`
	Username string `json:"username"`
}

type Store struct{ db *sql.DB }

func NewStore(db *sql.DB) *Store { return &Store{db: db} }

func passwordHash(username string, password []byte) ([]byte, error) {
	if !usernameFormat.MatchString(username) {
		return nil, errors.New("用户名须为 1–64 个英文字母、数字、点、下划线或连字符")
	}
	if len(password) < 12 || len(password) > 72 {
		return nil, errors.New("密码须为 12–72 字节")
	}
	return bcrypt.GenerateFromPassword(password, 12)
}

func (s *Store) Create(ctx context.Context, username string, password []byte) error {
	hash, err := passwordHash(username, password)
	if err != nil {
		return err
	}
	_, err = s.db.ExecContext(ctx, "INSERT INTO accounts(username, password_hash) VALUES (?, ?)", username, hash)
	var sqliteErr sqlite3.Error
	if errors.As(err, &sqliteErr) && sqliteErr.ExtendedCode == sqlite3.ErrConstraintUnique {
		return ErrAccountExists
	}
	return err
}

func (s *Store) ResetPassword(ctx context.Context, username string, password []byte) error {
	hash, err := passwordHash(username, password)
	if err != nil {
		return err
	}
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return err
	}
	defer tx.Rollback()
	var id int64
	err = tx.QueryRowContext(ctx, "UPDATE accounts SET password_hash = ? WHERE username = ? RETURNING id", hash, username).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return ErrNoAccount
	}
	if err != nil {
		return err
	}
	if _, err = tx.ExecContext(ctx, "DELETE FROM account_sessions WHERE account_id = ?", id); err != nil {
		return err
	}
	return tx.Commit()
}

func (s *Store) Login(ctx context.Context, username, password string) (string, error) {
	if !usernameFormat.MatchString(username) || len(password) > 72 || len(password) < 12 {
		return "", ErrInvalidLogin
	}
	var id int64
	var hash []byte
	err := s.db.QueryRowContext(ctx, "SELECT id, password_hash FROM accounts WHERE username = ?", username).Scan(&id, &hash)
	if errors.Is(err, sql.ErrNoRows) {
		// Keep bcrypt work comparable for an unknown username.
		hash = []byte("$2a$12$R9h/cIPz0gi.URNNX3kh2OPST9/PgBkqquzi.Ss7KIUgO2t0jWMUW")
	} else if err != nil {
		return "", err
	}
	if bcrypt.CompareHashAndPassword(hash, []byte(password)) != nil || id == 0 {
		return "", ErrInvalidLogin
	}

	var random [32]byte
	rand.Read(random[:])
	token := base64.RawURLEncoding.EncodeToString(random[:])
	digest := sha256.Sum256([]byte(token))
	now := time.Now()
	tx, err := s.db.BeginTx(ctx, nil)
	if err != nil {
		return "", err
	}
	defer tx.Rollback()
	if _, err = tx.ExecContext(ctx, "DELETE FROM account_sessions WHERE expires_at <= ?", now.Unix()); err != nil {
		return "", err
	}
	result, err := tx.ExecContext(ctx, `INSERT INTO account_sessions(token_hash, account_id, expires_at)
		SELECT ?, id, ? FROM accounts WHERE id = ? AND password_hash = ?`, digest[:], now.Add(Lifetime).Unix(), id, hash)
	if err != nil {
		return "", err
	}
	count, err := result.RowsAffected()
	if err != nil {
		return "", err
	}
	if count == 0 {
		return "", ErrInvalidLogin
	}
	if err = tx.Commit(); err != nil {
		return "", err
	}
	return token, nil
}

func (s *Store) Session(ctx context.Context, token string) (User, error) {
	var user User
	if len(token) != 43 {
		return user, ErrInvalidLogin
	}
	digest := sha256.Sum256([]byte(token))
	err := s.db.QueryRowContext(ctx, `SELECT a.id, a.username FROM accounts a
		JOIN account_sessions s ON s.account_id = a.id WHERE s.token_hash = ? AND s.expires_at > ?`,
		digest[:], time.Now().Unix()).Scan(&user.ID, &user.Username)
	if errors.Is(err, sql.ErrNoRows) {
		return user, ErrInvalidLogin
	}
	return user, err
}

func (s *Store) Logout(ctx context.Context, token string) error {
	digest := sha256.Sum256([]byte(token))
	_, err := s.db.ExecContext(ctx, "DELETE FROM account_sessions WHERE token_hash = ?", digest[:])
	return err
}
