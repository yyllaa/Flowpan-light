package service

import (
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"flowpan/app/p115"
)

// PlaybackDirectURLCacheScope returns an in-memory-only scope for temporary
// download URL caches. The credential itself is never exposed in the scope.
func (f *Flowpan) PlaybackDirectURLCacheScope(sub115PoolAccountID string, sub115PoolRuleMode bool) string {
	if f == nil {
		return "main115:unknown"
	}
	cfg := f.Config()
	sub115PoolAccountID = strings.TrimSpace(sub115PoolAccountID)
	if sub115PoolAccountID != "" {
		if account, ok := f.sub115PoolAccountByID(sub115PoolAccountID); ok {
			return playbackCredentialCacheScope(
				"sub115:pool:"+account.ID+":"+p115.CleanPath(account.ReceivePath),
				account.CookieString,
			)
		}
		return "sub115:" + sub115PoolAccountID
	}
	if cfg.Sub115Enabled && !sub115PoolRuleMode {
		return playbackCredentialCacheScope(
			"sub115:default:"+p115.CleanPath(cfg.Sub115ReceivePath),
			cfg.Sub115CookieString,
		)
	}
	if openAPIEnabled(cfg) {
		return playbackCredentialCacheScope("main115:openapi", cfg.OpenAccessToken)
	}
	return playbackCredentialCacheScope("main115:cookie", cfg.CookieString)
}

func playbackCredentialCacheScope(prefix string, credential string) string {
	credential = strings.TrimSpace(credential)
	if credential == "" {
		return prefix
	}
	sum := sha256.Sum256([]byte(credential))
	return prefix + ":" + hex.EncodeToString(sum[:])
}
