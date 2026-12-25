package pluginstorage

import (
	"context"
	"errors"
	"time"

	"flowpan/app/accounts"
	"flowpan/app/pluginapi"
)

type refreshAuthIssue struct {
	revision string
	message  string
}

// RefreshDue checks local expiry only. Failed renewal is backed off for five
// minutes; concurrent timer checks cannot submit another renewal for that key.
// An unchanged authorization error is reported once per account revision.
func (h *Host) RefreshDue(ctx context.Context, now time.Time) []Issue {
	h.mu.Lock()
	drivers := make([]*driver, 0, len(h.bound))
	for _, d := range h.bound {
		drivers = append(drivers, d)
	}
	h.mu.Unlock()
	issues := []Issue{}
	for _, d := range drivers {
		if !d.definition.Has("refresh") {
			continue
		}
		list, err := d.List(ctx)
		if err != nil {
			continue
		}
		for _, v := range list {
			if !v.Enabled || !v.Configured {
				continue
			}
			a, err := d.load(ctx, v.ID)
			if err != nil || a.ExpiresAt.IsZero() || a.ExpiresAt.After(now.Add(10*time.Minute)) {
				continue
			}
			pluginID := d.fullDefinition().ID
			key := pluginID + ":" + a.ID
			h.refreshMu.Lock()
			if h.refreshAfter == nil {
				h.refreshAfter = map[string]time.Time{}
			}
			due := !h.refreshAfter[key].After(now)
			if due {
				h.refreshAfter[key] = now.Add(5 * time.Minute)
			}
			h.refreshMu.Unlock()
			if !due {
				continue
			}
			attempt, cancel := context.WithTimeout(ctx, 30*time.Second)
			var auth pluginapi.StorageAuth
			err = d.invoke(attempt, a, "refresh", pluginapi.StorageParams{Refresh: true}, nil, &auth)
			if err == nil && (auth.State != accounts.Confirmed || auth.Identity != a.Identity || auth.RootID != a.RootID) {
				err = accounts.ErrChanged
			}
			if err == nil {
				err = d.commit(attempt, a, a, auth)
			}
			cancel()
			if ctx.Err() != nil {
				return issues
			}
			h.refreshMu.Lock()
			report := err != nil
			var failure *pluginapi.StorageError
			if errors.As(err, &failure) && isRefreshAuthError(failure.Code) {
				issue := refreshAuthIssue{revision: a.Revision, message: failure.Message}
				report = h.refreshIssues[key] != issue
				if h.refreshIssues == nil {
					h.refreshIssues = make(map[string]refreshAuthIssue)
				}
				h.refreshIssues[key] = issue
			} else {
				delete(h.refreshIssues, key)
			}
			h.refreshMu.Unlock()
			if report {
				issues = append(issues, Issue{pluginID, err.Error()})
			}
		}
	}
	return issues
}

func isRefreshAuthError(code string) bool {
	switch code {
	case pluginapi.StorageErrorCodeTokenExpired, "invalid_grant", "invalid_token":
		return true
	default:
		return false
	}
}
