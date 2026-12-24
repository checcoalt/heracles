package api

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/session"

	"heracles/backend/config"
	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/githubauth"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// lockedBuffer is a log sink safe to read while a server goroutine writes.
type lockedBuffer struct {
	mu  sync.Mutex
	buf bytes.Buffer
}

// Write appends p under the lock.
func (b *lockedBuffer) Write(p []byte) (int, error) {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.Write(p)
}

// String returns everything written so far.
func (b *lockedBuffer) String() string {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.buf.String()
}

// newOptionsControlClient serves ctrl with HandlerOptions over the default
// management config, logging at DEBUG into logs.
func newOptionsControlClient(t *testing.T, ctrl orchestration.Control, logs *lockedBuffer) heraclesv1connect.ControlServiceClient {
	t.Helper()
	logger := slog.New(slog.NewTextHandler(logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
	mux := http.NewServeMux()
	mux.Handle(heraclesv1connect.NewControlServiceHandler(NewControlHandler(ctrl, 64, logger), HandlerOptions(config.Management{}, logger)...))
	srv := httptest.NewServer(mux)
	t.Cleanup(srv.Close)
	return heraclesv1connect.NewControlServiceClient(srv.Client(), srv.URL)
}

// TestReadMaxBytes checks the read limit covers the largest payload
// management accepts in one call, never below the fixed floor.
func TestReadMaxBytes(t *testing.T) {
	cases := []struct {
		name string
		m    config.Management
		want int
	}{
		{"floor", config.Management{UploadChunkBytes: 4 << 20, MaxFileBytes: 1 << 20}, minReadMaxBytes + envelopeBytes},
		{"upload chunk", config.Management{UploadChunkBytes: 32 << 20, MaxFileBytes: 1 << 20}, 32<<20 + envelopeBytes},
		{"scenario file", config.Management{UploadChunkBytes: 4 << 20, MaxFileBytes: 40 << 20}, 40<<20 + envelopeBytes},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			if got := readMaxBytes(c.m); got != c.want {
				t.Fatalf("readMaxBytes = %d, want %d", got, c.want)
			}
		})
	}
}

// TestOversizedRequestIsResourceExhausted checks a request past the read
// limit is refused before any handler runs.
func TestOversizedRequestIsResourceExhausted(t *testing.T) {
	called := false
	ctrl := &fakeControl{listFn: func(context.Context) ([]session.Summary, error) { called = true; return nil, nil }}
	var logs lockedBuffer
	client := newOptionsControlClient(t, ctrl, &logs)
	updates := map[string]string{"big": strings.Repeat("x", minReadMaxBytes+envelopeBytes)}

	_, err := client.PutConfig(context.Background(), connect.NewRequest(&heraclesv1.PutConfigRequest{Updates: updates}))
	if connect.CodeOf(err) != connect.CodeResourceExhausted {
		t.Fatalf("PutConfig(oversized) = %v, want ResourceExhausted", err)
	}
	if _, err := client.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{})); err != nil || !called {
		t.Fatalf("List after a refused request = %v (called %v), want served", err, called)
	}
}

// TestRequestLoggerReachesTheLayersBelow checks a service called by a
// handler logs through the request's logger: its procedure and request id.
func TestRequestLoggerReachesTheLayersBelow(t *testing.T) {
	ctrl := &fakeControl{listFn: func(ctx context.Context) ([]session.Summary, error) {
		logging.FromContext(ctx, nil).Info("service line")
		return nil, nil
	}}
	var logs lockedBuffer
	client := newOptionsControlClient(t, ctrl, &logs)
	for range 2 {
		if _, err := client.List(context.Background(), connect.NewRequest(&heraclesv1.ListRequest{})); err != nil {
			t.Fatalf("List: %v", err)
		}
	}
	text := logs.String()
	for _, want := range []string{"msg=\"service line\" component=api request_id=1 procedure=/heracles.v1.ControlService/List", "request_id=2"} {
		if !strings.Contains(text, want) {
			t.Errorf("log lacks %q:\n%s", want, text)
		}
	}
}

// TestFailedRequestsAreLoggedOnceByOutcome checks each failure is one line
// whose level says who is at fault, and a GitHub refusal names its reason,
// never its message.
func TestFailedRequestsAreLoggedOnceByOutcome(t *testing.T) {
	cases := []struct {
		name string
		err  error
		want []string
		deny string
	}{
		{"backend fault", errors.New("disk on fire"), []string{"level=ERROR", `msg="request failed"`, "code=internal", "disk on fire"}, ""},
		{"refusal", fmt.Errorf("x: %w", session.ErrNodeNotFound), []string{"level=WARN", `msg="request refused"`, "code=not_found"}, "level=ERROR"},
		{"polled a stopped scenario", fmt.Errorf("x: %w", session.ErrNotRunning), []string{"level=DEBUG", `msg="request ended"`}, "level=WARN"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			ctrl := &fakeControl{metricsFn: func(context.Context, string, string) (session.NodeMetrics, error) {
				return session.NodeMetrics{}, c.err
			}}
			var logs lockedBuffer
			client := newOptionsControlClient(t, ctrl, &logs)
			if _, err := client.Metrics(context.Background(), connect.NewRequest(&heraclesv1.MetricsRequest{ScenarioId: "demo", Node: "n"})); err == nil {
				t.Fatal("Metrics succeeded")
			}
			text := logs.String()
			if strings.Count(text, "\n") != 1 {
				t.Fatalf("log has %d lines, want 1:\n%s", strings.Count(text, "\n"), text)
			}
			for _, want := range c.want {
				if !strings.Contains(text, want) {
					t.Errorf("log lacks %q:\n%s", want, text)
				}
			}
			if c.deny != "" && strings.Contains(text, c.deny) {
				t.Errorf("log carries %q:\n%s", c.deny, text)
			}
		})
	}
}

// TestGitHubRefusalIsLoggedByReason checks a failure carrying a GitHubError
// detail is logged by its reason, never by a message that may quote a
// request to GitHub.
func TestGitHubRefusalIsLoggedByReason(t *testing.T) {
	var logs lockedBuffer
	ctx := logging.IntoContext(context.Background(), slog.New(slog.NewTextHandler(&logs, nil)))
	logOutcome(ctx, githubError(fmt.Errorf("POST https://github.com/x quoted-request: %w", githubauth.ErrProviderUnavailable), "", http.Header{}))
	text := logs.String()
	if !strings.Contains(text, "level=ERROR") || !strings.Contains(text, "reason=GIT_HUB_ERROR_REASON_PROVIDER_UNAVAILABLE") || strings.Contains(text, "quoted-request") {
		t.Fatalf("log = %s, want an ERROR naming the reason and no message", text)
	}
	logs.buf.Reset()
	logOutcome(ctx, nil)
	if logs.String() != "" {
		t.Fatalf("a success logged %q", logs.String())
	}
}

// TestCancelledStreamIsLoggedAtDebug checks a client hanging up on a
// stream is no fault of the backend.
func TestCancelledStreamIsLoggedAtDebug(t *testing.T) {
	started := make(chan struct{})
	ctrl := &fakeControl{eventsFn: func(context.Context, string) (<-chan events.Event, error) {
		close(started)
		return make(chan events.Event), nil
	}}
	var logs lockedBuffer
	client := newOptionsControlClient(t, ctrl, &logs)
	ctx, cancel := context.WithCancel(context.Background())
	// The stream sends nothing, so hang up once the handler has it open.
	go func() {
		<-started
		cancel()
	}()
	if stream, err := client.Events(ctx, connect.NewRequest(&heraclesv1.EventsRequest{ScenarioId: "demo"})); err == nil {
		for stream.Receive() {
		}
	}
	for deadline := time.Now().Add(10 * time.Second); !strings.Contains(logs.String(), `msg="request ended"`); {
		if time.Now().After(deadline) {
			t.Fatalf("no outcome logged after the client went away:\n%s", logs.String())
		}
		time.Sleep(10 * time.Millisecond)
	}
	if text := logs.String(); !strings.Contains(text, "level=DEBUG") || strings.Contains(text, "level=ERROR") {
		t.Fatalf("log = %s, want one DEBUG line", text)
	}
}

// TestRequestLoggingLeavesClientStreamsAlone checks the interceptor hands
// a client stream function back unwrapped: the server only handles requests.
func TestRequestLoggingLeavesClientStreamsAlone(t *testing.T) {
	var calls int
	next := connect.StreamingClientFunc(func(context.Context, connect.Spec) connect.StreamingClientConn {
		calls++
		return nil
	})
	wrapped := newRequestLogging(slog.New(slog.DiscardHandler)).WrapStreamingClient(next)
	if conn := wrapped(context.Background(), connect.Spec{}); conn != nil || calls != 1 {
		t.Fatalf("wrapped call = %v after %d calls, want the original function called once", conn, calls)
	}
}
