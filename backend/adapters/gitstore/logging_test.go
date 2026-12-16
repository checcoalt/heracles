package gitstore_test

import (
	"bytes"
	"context"
	"log/slog"
	"path/filepath"
	"strings"
	"testing"

	"heracles/backend/adapters/gitstore"
	"heracles/backend/adapters/gitstore/gitstoretest"
	"heracles/backend/logging"
)

// traceLogger returns a logger that writes every record, trace included, as
// JSON into the returned buffer.
func traceLogger() (*slog.Logger, *bytes.Buffer) {
	var buf bytes.Buffer
	return slog.New(slog.NewJSONHandler(&buf, &slog.HandlerOptions{Level: logging.LevelTrace})), &buf
}

// TestStoreTracesGoToTheOpeningContextLogger checks that Store operations,
// which take no context, trace on the logger of the context the store was
// opened with, for every way of opening one.
func TestStoreTracesGoToTheOpeningContextLogger(t *testing.T) {
	src := filepath.Join(t.TempDir(), "src.git")
	seed, err := gitstore.Init(t.Context(), src)
	if err != nil {
		t.Fatal(err)
	}
	head := gitstoretest.Commit(t, seed, "", "", map[string]string{"a.txt": "a"}, "root")
	if err := seed.CreateBranch("main", head); err != nil {
		t.Fatal(err)
	}
	_ = seed.Close()
	cases := map[string]func(ctx context.Context) (*gitstore.Store, error){
		"Open":       func(ctx context.Context) (*gitstore.Store, error) { return gitstore.Open(ctx, src) },
		"OpenSource": func(ctx context.Context) (*gitstore.Store, error) { return gitstore.OpenSource(ctx, src) },
	}
	for name, open := range cases {
		t.Run(name, func(t *testing.T) {
			logger, buf := traceLogger()
			st, err := open(logging.IntoContext(t.Context(), logger))
			if err != nil {
				t.Fatal(err)
			}
			defer func() { _ = st.Close() }()
			if _, err := st.Branch("main"); err != nil {
				t.Fatal(err)
			}
			out := buf.String()
			for _, want := range []string{`"msg":"read branch"`, `"commit":"` + head + `"`} {
				if !strings.Contains(out, want) {
					t.Errorf("trace output lacks %s:\n%s", want, out)
				}
			}
		})
	}
}

// TestRemoteTracesGoToTheContextLoggerWithoutTheToken checks that a push
// traces on the logger its context carries and never writes the token.
func TestRemoteTracesGoToTheContextLoggerWithoutTheToken(t *testing.T) {
	srv, local, base, next := pushSetup(t)
	logger, buf := traceLogger()
	ctx := logging.IntoContext(context.Background(), logger)
	if err := remote(srv, gitstoretest.AccessValue).Push(ctx, local, gitstore.RefUpdate{Branch: "main", Old: base, New: next}, generous); err != nil {
		t.Fatal(err)
	}
	out := buf.String()
	if !strings.Contains(out, `"msg":"pushed branch"`) || !strings.Contains(out, `"failed":false`) {
		t.Errorf("push trace missing:\n%s", out)
	}
	if strings.Contains(out, gitstoretest.AccessValue) {
		t.Errorf("trace output carries the token:\n%s", out)
	}
}
