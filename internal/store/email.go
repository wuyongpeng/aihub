package store

import (
	"context"
	"errors"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// EmailAccount 是按邮箱查到的控制台账号。
type EmailAccount struct {
	ID       int64
	Username string
	Role     string
	Status   string
}

// EmailCode 是一条尚未使用的验证码记录。
type EmailCode struct {
	ID             int64
	CodeHash       string
	VerifyAttempts int
}

func (s *PG) AccountByEmail(ctx context.Context, email string) (EmailAccount, error) {
	var acc EmailAccount
	err := s.pool.QueryRow(ctx, `
		SELECT id, username, COALESCE(role, 'admin'), COALESCE(status, 'active')
		FROM admin_users
		WHERE lower(email) = lower($1)
	`, email).Scan(&acc.ID, &acc.Username, &acc.Role, &acc.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return EmailAccount{}, ErrNotFound
	}
	if acc.Role != "user" {
		acc.Role = "admin"
	}
	return acc, err
}

func (s *PG) UsernameTaken(ctx context.Context, username string) (bool, error) {
	var taken bool
	err := s.pool.QueryRow(ctx, `SELECT EXISTS(SELECT 1 FROM admin_users WHERE username=$1)`, username).Scan(&taken)
	return taken, err
}

func (s *PG) CreateEmailUser(ctx context.Context, username, email, hash string) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO admin_users (username, password_hash, role, status, email)
		VALUES ($1, $2, 'user', 'active', lower($3))
		RETURNING id
	`, username, hash, email).Scan(&id)
	if err != nil {
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "23505" {
			return 0, ErrConflict
		}
		return 0, err
	}
	return id, nil
}

func (s *PG) UpdatePasswordByEmail(ctx context.Context, email, hash string) error {
	tag, err := s.pool.Exec(ctx, `
		UPDATE admin_users SET password_hash=$2 WHERE lower(email)=lower($1)
	`, email, hash)
	if err != nil {
		return err
	}
	if tag.RowsAffected() == 0 {
		return ErrNotFound
	}
	return nil
}

func (s *PG) InsertEmailCode(ctx context.Context, email, codeHash, scene string, expiresAt time.Time) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `
		INSERT INTO email_verification_codes (email, code_hash, scene, expires_at)
		VALUES (lower($1), $2, $3, $4)
		RETURNING id
	`, email, codeHash, scene, expiresAt).Scan(&id)
	return id, err
}

func (s *PG) LatestEmailCode(ctx context.Context, email, scene string) (EmailCode, error) {
	var code EmailCode
	err := s.pool.QueryRow(ctx, `
		SELECT id, code_hash, verify_attempts
		FROM email_verification_codes
		WHERE lower(email)=lower($1) AND scene=$2 AND used_at IS NULL AND expires_at > now()
		ORDER BY created_at DESC, id DESC
		LIMIT 1
	`, email, scene).Scan(&code.ID, &code.CodeHash, &code.VerifyAttempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return EmailCode{}, ErrNotFound
	}
	return code, err
}

func (s *PG) IncrementEmailCodeAttempts(ctx context.Context, id int64) (int, error) {
	var attempts int
	err := s.pool.QueryRow(ctx, `
		UPDATE email_verification_codes
		SET verify_attempts = verify_attempts + 1
		WHERE id=$1
		RETURNING verify_attempts
	`, id).Scan(&attempts)
	if errors.Is(err, pgx.ErrNoRows) {
		return 0, ErrNotFound
	}
	return attempts, err
}

func (s *PG) MarkEmailCodeUsed(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `
		UPDATE email_verification_codes SET used_at=now() WHERE id=$1 AND used_at IS NULL
	`, id)
	return err
}

func (s *PG) DeleteEmailCode(ctx context.Context, id int64) error {
	_, err := s.pool.Exec(ctx, `DELETE FROM email_verification_codes WHERE id=$1`, id)
	return err
}
