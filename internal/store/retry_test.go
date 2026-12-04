package store

import (
	"context"
	"errors"
	"fmt"
	"testing"

	"github.com/jackc/pgx/v5/pgconn"

	"github.com/BonfireTrunk/lorvik/internal/domain"
)

func TestRetryingRunsAtMostThreeTimesForEachRetryableCause(t *testing.T) {
	t.Parallel()
	causes := map[string]error{
		"deadlock":   fmt.Errorf("lock card: %w", &pgconn.PgError{Code: pgDeadlock}),
		"rows moved": fmt.Errorf("load: %w", domain.ErrRowsMoved),
	}
	for name, cause := range causes {
		t.Run(name, func(t *testing.T) {
			t.Parallel()
			calls := 0
			err := retrying(t.Context(), func() error {
				calls++
				if calls < 3 {
					return cause
				}
				return nil
			})
			if err != nil || calls != 3 {
				t.Errorf("success on the third attempt: err %v after %d calls, want nil after 3", err, calls)
			}

			calls = 0
			err = retrying(t.Context(), func() error { calls++; return cause })
			if calls != 3 || !errors.Is(err, domain.ErrVersionConflict) {
				t.Errorf("three failures: %d calls, err %v; want 3 calls and a version conflict", calls, err)
			}
			if _, ok := errors.AsType[*pgconn.PgError](err); ok {
				t.Errorf("err = %v, want no raw database error after the last attempt", err)
			}
		})
	}
}

func TestRetryingDoesNotRepeatOtherErrors(t *testing.T) {
	t.Parallel()
	calls := 0
	boom := errors.New("boom")
	if err := retrying(t.Context(), func() error { calls++; return boom }); !errors.Is(err, boom) || calls != 1 {
		t.Errorf("err %v after %d calls, want boom after 1", err, calls)
	}
	calls = 0
	if err := retrying(t.Context(), func() error { calls++; return domain.ErrVersionConflict }); !errors.Is(err, domain.ErrVersionConflict) || calls != 1 {
		t.Errorf("a plain version conflict ran %d times, want once", calls)
	}
}

func TestRetryingReturnsTheContextErrorWhenItEndsBetweenAttempts(t *testing.T) {
	t.Parallel()
	ctx, cancel := context.WithCancel(t.Context())
	calls := 0
	err := retrying(ctx, func() error {
		calls++
		cancel()
		return &pgconn.PgError{Code: pgDeadlock}
	})
	if !errors.Is(err, context.Canceled) || calls != 1 {
		t.Errorf("err %v after %d calls, want context.Canceled after 1", err, calls)
	}
}
