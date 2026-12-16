package github

import (
	"bufio"
	"context"
	"errors"
	"io"
	"net"
	"net/http"
	"strings"
	"testing"
	"time"
)

// newPipeClient builds a Client over a real HTTP transport whose every
// connection to GitHub comes from dial: no network is ever reached.
func newPipeClient(t *testing.T, dial func() (net.Conn, error)) *Client {
	t.Helper()
	tr := &http.Transport{DialTLSContext: func(context.Context, string, string) (net.Conn, error) { return dial() }}
	t.Cleanup(tr.CloseIdleConnections)
	c, err := New(Options{ClientID: testClientID, RequestTimeout: 5 * time.Second, MaxResponseBytes: 4096, Transport: tr})
	if err != nil {
		t.Fatal(err)
	}
	return c
}

// TestFailureBeforeAConnectionIsNotSent checks a request that never got a
// connection is reported as certainly not sent.
func TestFailureBeforeAConnectionIsNotSent(t *testing.T) {
	cl := newPipeClient(t, func() (net.Conn, error) { return nil, errors.New("dial tcp: connection refused") })
	_, err := cl.RefreshAccessToken(context.Background(), testRefreshToken)
	if !errors.Is(err, ErrUnavailable) || !errors.Is(err, ErrNotSent) || !strings.Contains(err.Error(), "connection failed") {
		t.Fatalf("dial failure = %v, want unavailable and not sent", err)
	}
	assertNoSecrets(t, err)
}

// TestFailureAfterTheRequestWasSentIsUncertain checks a connection lost
// after GitHub received the request leaves the outcome unknown: never
// reported as not sent.
func TestFailureAfterTheRequestWasSentIsUncertain(t *testing.T) {
	received := make(chan string, 1)
	cl := newPipeClient(t, func() (net.Conn, error) {
		client, server := net.Pipe()
		go func() {
			defer func() { _ = server.Close() }()
			req, err := http.ReadRequest(bufio.NewReader(server))
			if err != nil {
				received <- ""
				return
			}
			body, _ := io.ReadAll(req.Body)
			received <- string(body)
		}()
		return client, nil
	})
	_, err := cl.RefreshAccessToken(context.Background(), testRefreshToken)
	if !errors.Is(err, ErrUnavailable) || errors.Is(err, ErrNotSent) {
		t.Fatalf("connection lost after sending = %v, want unavailable with an unknown outcome", err)
	}
	if body := <-received; !strings.Contains(body, "grant_type=refresh_token") {
		t.Fatalf("GitHub received %q, want the refresh request", body)
	}
	assertNoSecrets(t, err)
}
