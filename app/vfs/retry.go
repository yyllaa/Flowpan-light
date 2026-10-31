package vfs

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net"
	"syscall"
	"time"
)

const NetworkRetries = 8
const NetworkRetryInterval = 2 * time.Second

// RetryNetwork is only for idempotent reads. It never replays cloud mutations.
// The first attempt is followed by at most eight retries, not eight attempts.
func RetryNetwork(ctx context.Context, operation func() error) error {
	return retryNetwork(ctx, operation, waitNetworkRetry)
}

func waitNetworkRetry(ctx context.Context, delay time.Duration) error {
	timer := time.NewTimer(delay)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-timer.C:
		return nil
	}
}

func retryNetwork(ctx context.Context, operation func() error, wait func(context.Context, time.Duration) error) error {
	for attempt := 0; ; attempt++ {
		if err := ctx.Err(); err != nil {
			return err
		}
		err := operation()
		if err == nil || attempt == NetworkRetries || !transientNetworkError(err) {
			return err
		}
		if err := wait(ctx, NetworkRetryInterval); err != nil {
			return err
		}
	}
}

type networkHTTPError int

func (e networkHTTPError) Error() string   { return fmt.Sprintf("FUSE HTTP %d", e) }
func (e networkHTTPError) HTTPStatus() int { return int(e) }

func transientNetworkError(err error) bool {
	if err == nil || errors.Is(err, context.Canceled) {
		return false
	}
	var status interface{ HTTPStatus() int }
	if errors.As(err, &status) {
		switch status.HTTPStatus() {
		case 408, 500, 502, 503, 504:
			return true
		default:
			return false // In particular: auth, missing files and rate limits.
		}
	}
	if errors.Is(err, io.EOF) || errors.Is(err, io.ErrUnexpectedEOF) || errors.Is(err, context.DeadlineExceeded) {
		return true
	}
	var network net.Error
	if errors.As(err, &network) && (network.Timeout() || network.Temporary()) {
		return true
	}
	for _, code := range []error{syscall.ECONNRESET, syscall.ECONNABORTED, syscall.ECONNREFUSED, syscall.EPIPE, syscall.ETIMEDOUT, syscall.ENETUNREACH, syscall.EHOSTUNREACH} {
		if errors.Is(err, code) {
			return true
		}
	}
	return false
}
