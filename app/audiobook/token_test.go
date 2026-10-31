package audiobook

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func TestRegisterRefreshTokenStoresHashAndCleansExpired(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, time.January, 15, 8, 0, 0, 0, time.UTC)
	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	_, err = store.db.Exec(`
		INSERT INTO tokens (id, token_hash, user_id, name, expires_at, revoked_at, last_used_at, created_at)
		VALUES ('expired', ?, 'user', ?, ?, '', '', ?)
	`, refreshTokenHash("expired-token"), refreshTokenName, refreshTokenTimestamp(now.Add(-time.Minute)), refreshTokenTimestamp(now.Add(-time.Hour)))
	if err != nil {
		_ = store.Close()
		t.Fatal(err)
	}
	if err := store.Close(); err != nil {
		t.Fatal(err)
	}

	token := "plaintext-refresh-token"
	if err := RegisterRefreshToken(context.Background(), dir, token, "user", now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	store, err = Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var count int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM tokens").Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("token count=%d want 1", count)
	}

	expected := sha256.Sum256([]byte(token))
	var id, tokenHash, userID, name, expiresAt, revokedAt, lastUsedAt, createdAt string
	err = store.db.QueryRow(`
		SELECT id, token_hash, user_id, name, expires_at, revoked_at, last_used_at, created_at
		FROM tokens
	`).Scan(&id, &tokenHash, &userID, &name, &expiresAt, &revokedAt, &lastUsedAt, &createdAt)
	if err != nil {
		t.Fatal(err)
	}
	if tokenHash != hex.EncodeToString(expected[:]) {
		t.Fatalf("token hash=%q", tokenHash)
	}
	for column, value := range map[string]string{
		"id": id, "token_hash": tokenHash, "user_id": userID, "name": name,
		"expires_at": expiresAt, "revoked_at": revokedAt, "last_used_at": lastUsedAt, "created_at": createdAt,
	} {
		if value == token {
			t.Fatalf("%s stored the plaintext token", column)
		}
	}
}

func TestRotateRefreshTokenIsAtomic(t *testing.T) {
	dir := t.TempDir()
	now := time.Date(2027, time.January, 15, 8, 0, 0, 0, time.UTC)
	oldToken := "old-refresh-token"
	if err := RegisterRefreshToken(context.Background(), dir, oldToken, "user", now, now.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}

	type rotationResult struct {
		token string
		ok    bool
		err   error
	}
	start := make(chan struct{})
	results := make(chan rotationResult, 2)
	for _, token := range []string{"rotated-refresh-token-a", "rotated-refresh-token-b"} {
		go func(token string) {
			<-start
			ok, err := RotateRefreshToken(context.Background(), dir, oldToken, token, "user", now, now.Add(2*time.Hour))
			results <- rotationResult{token: token, ok: ok, err: err}
		}(token)
	}
	close(start)

	successes := 0
	successToken := ""
	for range 2 {
		result := <-results
		if result.err != nil {
			t.Fatal(result.err)
		}
		if result.ok {
			successes++
			successToken = result.token
		}
	}
	if successes != 1 {
		t.Fatalf("successful rotations=%d want 1", successes)
	}

	store, err := Open(dir)
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var activeCount int
	if err := store.db.QueryRow("SELECT COUNT(*) FROM tokens WHERE revoked_at = ''").Scan(&activeCount); err != nil {
		t.Fatal(err)
	}
	if activeCount != 1 {
		t.Fatalf("active token count=%d want 1", activeCount)
	}
	var activeHash, revokedAt string
	if err := store.db.QueryRow("SELECT token_hash FROM tokens WHERE revoked_at = ''").Scan(&activeHash); err != nil {
		t.Fatal(err)
	}
	if activeHash != refreshTokenHash(successToken) {
		t.Fatalf("active token hash=%q want successful rotation", activeHash)
	}
	if err := store.db.QueryRow("SELECT revoked_at FROM tokens WHERE token_hash = ?", refreshTokenHash(oldToken)).Scan(&revokedAt); err != nil {
		t.Fatal(err)
	}
	if revokedAt == "" {
		t.Fatal("old refresh token was not revoked")
	}
}
