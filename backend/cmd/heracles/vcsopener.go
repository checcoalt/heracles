package main

import (
	"context"
	"errors"
	"net/http"

	"heracles/backend/adapters/gitstore"
	domainvcs "heracles/backend/domain/vcs"
)

// gitOpener adapts the gitstore adapter to the domain's vcs.Opener: the
// one place the adapter's *Store becomes the domain's Store, so
// neither layer names the other. A store logs on the logger its opening
// ctx carries. http is the client of Git requests to GitHub
// (github.NewGitHTTPClient); nil while the integration is not ready, when
// no remote is ever opened.
type gitOpener struct {
	http *http.Client
}

// Open opens a scenario's private bare storage.
func (o gitOpener) Open(ctx context.Context, path string) (domainvcs.Store, error) {
	s, err := gitstore.Open(ctx, path)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Inspect describes a local source repository.
func (o gitOpener) Inspect(ctx context.Context, path string) (domainvcs.SourceInfo, error) {
	return gitstore.Inspect(ctx, path)
}

// ListPaths lists the files committed on a branch of a local repository.
func (o gitOpener) ListPaths(ctx context.Context, path, branch string) ([]string, error) {
	return gitstore.ListPaths(ctx, path, branch)
}

// Replicate copies a branch of a local repository into a new bare store.
func (o gitOpener) Replicate(ctx context.Context, src, dest, branch string, limits domainvcs.ReplicationLimits) (string, error) {
	return gitstore.Replicate(ctx, src, dest, branch, limits)
}

// Init creates a new, empty private bare store.
func (o gitOpener) Init(ctx context.Context, path string) (domainvcs.Store, error) {
	s, err := gitstore.Init(ctx, path)
	if err != nil {
		return nil, err
	}
	return s, nil
}

// Remote reaches the GitHub repository at url with token.
func (o gitOpener) Remote(url, token string) domainvcs.Remote {
	return gitRemote{gitstore.NewRemote(o.http, url, token)}
}

// gitRemote adapts a gitstore Remote; only a push needs converting, since
// its store must be the adapter's own.
type gitRemote struct {
	*gitstore.Remote
}

// errForeignStore is a push from a store this opener did not open.
var errForeignStore = errors.New("push from a store the Git adapter did not open")

// Push publishes update from store.
func (g gitRemote) Push(ctx context.Context, store domainvcs.Store, update domainvcs.RefUpdate, limits domainvcs.TransferLimits) error {
	s, ok := store.(*gitstore.Store)
	if !ok {
		return errForeignStore
	}
	return g.Remote.Push(ctx, s, update, limits)
}
