package database

// Unit tests for the resilience decorator. Internal package on purpose:
// the classification and retry loop are unexported. The suite stays under
// the shared TestMain APP_ENV gate like the rest of the package.

import (
	"context"
	"errors"
	"fmt"
	"net"
	"net/http"
	"net/url"
	"os"
	"testing"
	"time"

	"github.com/go-kivik/kivik/v3"
)

// TestIsRetryable pins the classification contract: transport failures and
// 5xx server responses retry; application-level 4xx and non-HTTP errors do
// not. The 502 case is the couchdb driver's signature for "the request
// never completed" (its transport layer rewrites dial/timeout failures to
// 502), so it must classify retryable even though 502 is a gateway status.
func TestIsRetryable(t *testing.T) {
	dialRefused := &url.Error{
		Op:  "Get",
		URL: "http://127.0.0.1:59999/",
		Err: &net.OpError{Op: "dial", Err: errors.New("connection refused")},
	}
	deadlineExceeded := &url.Error{
		Op:  "Get",
		URL: "http://127.0.0.1:59999/",
		Err: os.ErrDeadlineExceeded,
	}
	kivikErr := func(status int, msg string) error {
		return &kivik.Error{HTTPStatus: status, Message: msg}
	}

	tests := []struct {
		name string
		err  error
		want bool
	}{
		{"nil", nil, false},
		{"plain application error", errors.New("scan failed"), false},
		{"wrapped plain error", fmt.Errorf("query books: %w", errors.New("no such doc")), false},
		{"dial refused", dialRefused, true},
		{"deadline exceeded", deadlineExceeded, true},
		{"wrapped dial refused", fmt.Errorf("list books: %w", dialRefused), true},
		{"kivik 404", kivikErr(http.StatusNotFound, "not found"), false},
		{"kivik 409", kivikErr(http.StatusConflict, "conflict"), false},
		{"kivik 400", kivikErr(http.StatusBadRequest, "bad request"), false},
		{"wrapped 404", fmt.Errorf("get book: %w", kivikErr(http.StatusNotFound, "not found")), false},
		{"kivik 500", kivikErr(http.StatusInternalServerError, "internal server error"), true},
		{"kivik 502 (driver transport signature)", kivikErr(http.StatusBadGateway, "bad gateway"), true},
		{"kivik 503", kivikErr(http.StatusServiceUnavailable, "service unavailable"), true},
		{"wrapped 503", fmt.Errorf("query config: %w", kivikErr(http.StatusServiceUnavailable, "unavailable")), true},
		// A kivik error with no status reports 500 through StatusCode();
		// treat it as server-side rather than retrying blindly forever.
		{"kivik without status", &kivik.Error{Err: errors.New("decode failed")}, true},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			if got := isRetryable(tc.err); got != tc.want {
				t.Fatalf("isRetryable(%v) = %v, want %v", tc.err, got, tc.want)
			}
		})
	}
}

// fastPolicy keeps the retry-loop tests in single-millisecond territory.
var fastPolicy = RetryPolicy{
	Attempts:  3,
	BaseDelay: time.Millisecond,
	MaxDelay:  2 * time.Millisecond,
}

func TestRetryRun(t *testing.T) {
	t.Run("SucceedsAfterTransientFailures", func(t *testing.T) {
		st := &ResilientStore{policy: fastPolicy}
		calls := 0
		err := st.run(context.Background(), "TestOp", func() error {
			calls++
			if calls < 3 {
				return &kivik.Error{HTTPStatus: http.StatusServiceUnavailable, Message: "unavailable"}
			}
			return nil
		})
		if err != nil {
			t.Fatalf("expected success on third attempt, got %v", err)
		}
		if calls != 3 {
			t.Fatalf("expected 3 attempts, got %d", calls)
		}
	})

	t.Run("ExhaustsAttemptsOnPersistentFailure", func(t *testing.T) {
		st := &ResilientStore{policy: fastPolicy}
		sentinel := &kivik.Error{HTTPStatus: http.StatusServiceUnavailable, Message: "unavailable"}
		calls := 0
		err := st.run(context.Background(), "TestOp", func() error {
			calls++
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected the last failure to be returned, got %v", err)
		}
		if calls != 3 {
			t.Fatalf("expected 3 attempts, got %d", calls)
		}
	})

	t.Run("NonRetryableFailsFast", func(t *testing.T) {
		st := &ResilientStore{policy: fastPolicy}
		plain := errors.New("document not found")
		calls := 0
		err := st.run(context.Background(), "TestOp", func() error {
			calls++
			return plain
		})
		if !errors.Is(err, plain) {
			t.Fatalf("expected the plain error back, got %v", err)
		}
		if calls != 1 {
			t.Fatalf("expected a single attempt for a non-retryable error, got %d", calls)
		}
	})

	t.Run("CancelledContextAbortsBackoff", func(t *testing.T) {
		st := &ResilientStore{policy: fastPolicy}
		ctx, cancel := context.WithCancel(context.Background())
		sentinel := &kivik.Error{HTTPStatus: http.StatusBadGateway, Message: "connection refused"}
		calls := 0
		err := st.run(ctx, "TestOp", func() error {
			calls++
			cancel()
			return sentinel
		})
		if !errors.Is(err, sentinel) {
			t.Fatalf("expected the in-flight failure back after cancel, got %v", err)
		}
		if calls != 1 {
			t.Fatalf("expected no retry after the context cancelled, got %d attempts", calls)
		}
	})

	t.Run("PreCancelledContextNeverCalls", func(t *testing.T) {
		st := &ResilientStore{policy: fastPolicy}
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		calls := 0
		err := st.run(ctx, "TestOp", func() error {
			calls++
			return nil
		})
		if calls != 0 {
			t.Fatalf("expected zero attempts with a pre-cancelled context, got %d", calls)
		}
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	})
}

// TestNewResilientStore guards the exported constructor: it must hand back
// a Store that is a ResilientStore carrying the background policy.
func TestNewResilientStore(t *testing.T) {
	got, ok := NewResilientStore(nil).(*ResilientStore)
	if !ok {
		t.Fatal("NewResilientStore did not return a *ResilientStore")
	}
	if got.policy != BackgroundRetry {
		t.Fatalf("policy = %+v, want %+v", got.policy, BackgroundRetry)
	}
}
