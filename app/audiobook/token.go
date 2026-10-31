package audiobook

import (
	"context"
	"crypto/sha256"
	"database/sql"
	"encoding/hex"
	"fmt"
	"strings"
	"time"
)

const refreshTokenName = "audiobookshelf-refresh"

// RegisterRefreshToken stores a refresh token in audiobook.db without retaining
// the plaintext or an open database handle.
func RegisterRefreshToken(ctx context.Context, configDir, token, userID string, now, expiresAt time.Time) error {
	token = strings.TrimSpace(token)
	userID = strings.TrimSpace(userID)
	if token == "" || userID == "" {
		return fmt.Errorf("refresh token and user ID are required")
	}
	if expiresAt.Unix() <= now.Unix() {
		return fmt.Errorf("refresh token expiry must be in the future")
	}

	id, err := newID("token")
	if err != nil {
		return err
	}
	store, err := Open(configDir)
	if err != nil {
		return fmt.Errorf("open refresh token store: %w", err)
	}
	defer func() { _ = store.Close() }()

	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return fmt.Errorf("begin refresh token registration: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	nowText := refreshTokenTimestamp(now)
	if err := deleteExpiredRefreshTokens(ctx, tx, nowText); err != nil {
		return err
	}
	_, err = tx.ExecContext(ctx, `
		INSERT INTO tokens (id, token_hash, user_id, name, expires_at, revoked_at, last_used_at, created_at)
		VALUES (?, ?, ?, ?, ?, '', '', ?)
	`, id, refreshTokenHash(token), userID, refreshTokenName, refreshTokenTimestamp(expiresAt), nowText)
	if err != nil {
		return fmt.Errorf("register refresh token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return fmt.Errorf("commit refresh token registration: %w", err)
	}
	return nil
}

// RotateRefreshToken atomically consumes oldToken and stores newToken. A false
// result means oldToken is expired, revoked, unknown, or belongs to another user.
func RotateRefreshToken(ctx context.Context, configDir, oldToken, newToken, userID string, now, expiresAt time.Time) (bool, error) {
	oldToken = strings.TrimSpace(oldToken)
	newToken = strings.TrimSpace(newToken)
	userID = strings.TrimSpace(userID)
	if oldToken == "" || newToken == "" || userID == "" {
		return false, fmt.Errorf("old token, new token, and user ID are required")
	}
	if oldToken == newToken {
		return false, fmt.Errorf("new refresh token must differ from old token")
	}
	if expiresAt.Unix() <= now.Unix() {
		return false, fmt.Errorf("refresh token expiry must be in the future")
	}

	id, err := newID("token")
	if err != nil {
		return false, err
	}
	store, err := Open(configDir)
	if err != nil {
		return false, fmt.Errorf("open refresh token store: %w", err)
	}
	defer func() { _ = store.Close() }()

	tx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		return false, fmt.Errorf("begin refresh token rotation: %w", err)
	}
	defer func() { _ = tx.Rollback() }()

	nowText := refreshTokenTimestamp(now)
	if err := deleteExpiredRefreshTokens(ctx, tx, nowText); err != nil {
		return false, err
	}
	result, err := tx.ExecContext(ctx, `
		UPDATE tokens
		SET revoked_at = ?, last_used_at = ?
		WHERE token_hash = ? AND user_id = ? AND revoked_at = '' AND expires_at > ?
	`, nowText, nowText, refreshTokenHash(oldToken), userID, nowText)
	if err != nil {
		return false, fmt.Errorf("consume refresh token: %w", err)
	}
	updated, err := result.RowsAffected()
	if err != nil {
		return false, fmt.Errorf("read refresh token rotation result: %w", err)
	}
	if updated == 0 {
		if err := tx.Commit(); err != nil {
			return false, fmt.Errorf("commit refresh token cleanup: %w", err)
		}
		return false, nil
	}
	if updated != 1 {
		return false, fmt.Errorf("unexpected refresh token match count: %d", updated)
	}

	_, err = tx.ExecContext(ctx, `
		INSERT INTO tokens (id, token_hash, user_id, name, expires_at, revoked_at, last_used_at, created_at)
		VALUES (?, ?, ?, ?, ?, '', '', ?)
	`, id, refreshTokenHash(newToken), userID, refreshTokenName, refreshTokenTimestamp(expiresAt), nowText)
	if err != nil {
		return false, fmt.Errorf("store rotated refresh token: %w", err)
	}
	if err := tx.Commit(); err != nil {
		return false, fmt.Errorf("commit refresh token rotation: %w", err)
	}
	return true, nil
}

func deleteExpiredRefreshTokens(ctx context.Context, tx *sql.Tx, now string) error {
	if _, err := tx.ExecContext(ctx, "DELETE FROM tokens WHERE expires_at <> '' AND expires_at <= ?", now); err != nil {
		return fmt.Errorf("delete expired refresh tokens: %w", err)
	}
	return nil
}

func refreshTokenHash(token string) string {
	hash := sha256.Sum256([]byte(token))
	return hex.EncodeToString(hash[:])
}

func refreshTokenTimestamp(value time.Time) string {
	return time.Unix(value.Unix(), 0).UTC().Format(time.RFC3339)
}
