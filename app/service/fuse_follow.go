package service

import (
	"context"
	"errors"
	"fmt"

	"flowpan/app/core"
	"flowpan/app/p115"
)

// The existing incremental fetch calls this seam once and hands the result to
// local consumers before committing its checkpoint. No consumer fetches again.
func (f *Flowpan) fetchAndFollowEvents(ctx context.Context, checkpoint core.CloudIndexEventState,
	fetch func(context.Context, int64, int64) ([]p115.LifeEvent, int64, int64, error),
) ([]p115.LifeEvent, int64, int64, error) {
	events, id, at, err := fetch(ctx, checkpoint.LastEventID, checkpoint.LastEventTime)
	if err == nil {
		if len(events) > 0 {
			f.fileBrowserRevision.Add(1)
		}
		err = errors.Join(f.followFuseEvents(ctx, events), f.followAudiobookEvents(events))
	}
	return events, id, at, err
}

// FollowFuseVolume attaches a local index consumer to the existing event
// incremental pipeline. No ticker, fetcher, new feed or request cursor exists.
// The volume's checkpoint only acknowledges its own durable local work.
func (f *Flowpan) FollowFuseVolume(v *FuseVolume) func() {
	f.fuseFollowersMu.Lock()
	if f.fuseFollowers == nil {
		f.fuseFollowers = make(map[*FuseVolume]struct{})
	}
	f.fuseFollowers[v] = struct{}{}
	f.fuseFollowersMu.Unlock()
	return func() {
		f.fuseFollowersMu.Lock()
		delete(f.fuseFollowers, v)
		f.fuseFollowersMu.Unlock()
	}
}

func (f *Flowpan) followFuseEvents(ctx context.Context, events []p115.LifeEvent) error {
	f.fuseFollowersMu.Lock()
	volumes := make([]*FuseVolume, 0, len(f.fuseFollowers))
	for v := range f.fuseFollowers {
		volumes = append(volumes, v)
	}
	f.fuseFollowersMu.Unlock()
	var handoffErrors []error
	for _, v := range volumes {
		if v.accountChanged() {
			continue
		}
		if err := v.Sync(ctx, events); err != nil {
			var apply *fuseApplyError
			if errors.As(err, &apply) {
				f.log("[FUSE] durable events retained; apply deferred: %v", err)
				continue
			}
			// Do not advance the shared source checkpoint after a failed handoff.
			handoffErrors = append(handoffErrors, fmt.Errorf("FUSE 跟随事件增量失败: %w", err))
		}
	}
	return errors.Join(handoffErrors...)
}

// Durable receipt succeeded; only local/cloud application remains pending.
type fuseApplyError struct{ error }

func (e *fuseApplyError) Unwrap() error { return e.error }
