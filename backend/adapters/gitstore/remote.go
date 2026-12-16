package gitstore

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/http/httptrace"
	"regexp"
	"slices"
	"sort"
	"strings"
	"sync/atomic"

	"heracles/backend/logging"

	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"
	"github.com/go-git/go-git/v5/plumbing/revlist"
	"github.com/go-git/go-git/v5/plumbing/storer"
	"github.com/go-git/go-git/v5/plumbing/transport"
	githttp "github.com/go-git/go-git/v5/plumbing/transport/http"
)

// Errors of a remote operation. Each says what is certain about it: every
// one but ErrOutcomeUnknown means the remote was left as it was.
var (
	// ErrRemoteUnauthorized is an HTTP 401: the credential was rejected.
	ErrRemoteUnauthorized = errors.New("the remote rejected the credential")
	// ErrRemoteForbidden is an HTTP 403: the credential is valid but may
	// not do this (no write permission for the GitHub App's user token, or
	// no access at all).
	ErrRemoteForbidden = errors.New("the remote refused access to the repository")
	// ErrRemoteNotFound is an HTTP 404: the repository does not exist or is
	// not visible to the credential.
	ErrRemoteNotFound = errors.New("the remote repository was not found or is not accessible")
	// ErrRemoteMoved is a redirect, which is never followed: the repository
	// was renamed or transferred.
	ErrRemoteMoved = errors.New("the remote answered with a redirect, which is never followed")
	// ErrRemoteUnavailable is a network failure, a timeout, or a server
	// error before anything was written.
	ErrRemoteUnavailable = errors.New("the remote is unreachable or failing")
	// ErrRemoteProtocol is an answer outside the Git protocol.
	ErrRemoteProtocol = errors.New("the remote answered outside the Git protocol")
	// ErrRemoteChanged is returned when the remote branch no longer points
	// where the caller expected; nothing was sent.
	ErrRemoteChanged = errors.New("the remote branch moved since it was read")
	// ErrNotFastForward is returned when the commit to publish does not
	// descend from the remote branch's head; nothing was sent.
	ErrNotFastForward = errors.New("the commit does not descend from the remote branch")
	// ErrOutcomeUnknown is returned when a push failed after its request was
	// written in full: the remote may have applied it.
	ErrOutcomeUnknown = errors.New("the push may have reached the remote; its outcome is unknown")
)

// PushRejectedError is a push the remote received and refused: certain, the
// remote branch did not move. Reason is the remote's own short explanation,
// stripped to printable text.
type PushRejectedError struct {
	// Reason is the remote's printable refusal text.
	Reason string
}

// Error implements error.
func (e *PushRejectedError) Error() string { return "the remote refused the push: " + e.Reason }

// accessTokenUser is the user name GitHub expects with an access token used
// as an HTTP password for Git.
const accessTokenUser = "x-access-token"

// FetchReport is what Fetch downloaded.
type FetchReport struct {
	// Heads maps each requested branch the remote has to its commit; a
	// branch the remote lacks is absent.
	Heads map[string]string
	// Pack reports that a packfile was written to the destination; false
	// when the local store already held every requested commit.
	Pack bool
	// Objects and Bytes count what was received.
	Objects int64
	Bytes   int64
}

// RefUpdate is the one branch update a push sends.
type RefUpdate struct {
	// Branch is the remote branch's short name.
	Branch string
	// Old is the commit the remote branch must still point at, "" for a
	// branch the remote must not have yet.
	Old string
	// New is the local commit to publish; it must descend from Old.
	New string
}

// Remote is one remote repository reached over Git's smart HTTP protocol
// with one credential, entirely in-process. It never follows a redirect and
// sends the token only as the HTTP Basic password of requests to url.
type Remote struct {
	// client is the caller's HTTP client; its transport decides where requests go.
	client *http.Client
	// url is the repository's https URL.
	url string
	// token is the credential; never logged.
	token string
}

// NewRemote returns a Remote for the repository at url (https://host/owner/
// name.git) authenticated with token.
func NewRemote(client *http.Client, url, token string) *Remote {
	return &Remote{client: client, url: url, token: token}
}

// operation is one remote operation's transport: the HTTP client wrapped so
// every response byte counts against one budget, and a trace that reports
// whether a request was written in full.
type operation struct {
	// transport is go-git's HTTP transport over the counting client.
	transport transport.Transport
	// endpoint is the parsed repository URL.
	endpoint *transport.Endpoint
	// auth carries the token as the Basic password.
	auth *githttp.BasicAuth
	// budget counts the response bytes read.
	budget *byteBudget
}

// open prepares one operation within limits.
func (r *Remote) open(limits TransferLimits) (*operation, error) {
	if r.client == nil || r.client.Transport == nil {
		return nil, errors.New("a remote needs an HTTP client with its own transport")
	}
	ep, err := transport.NewEndpoint(r.url)
	if err != nil {
		return nil, fmt.Errorf("remote URL: %w", err)
	}
	budget := &byteBudget{max: limits.MaxBytes}
	client := &http.Client{
		Transport: &countingTransport{base: r.client.Transport, budget: budget},
		// Refuse every redirect so the credential never follows one; go-git's
		// FollowRedirects policy defers to this check, so ErrRemoteMoved surfaces
		CheckRedirect: func(*http.Request, []*http.Request) error { return ErrRemoteMoved },
		Timeout:       r.client.Timeout,
	}
	return &operation{
		transport: githttp.NewClientWithOptions(client, &githttp.ClientOptions{RedirectPolicy: githttp.FollowRedirects}),
		endpoint:  ep,
		auth:      &githttp.BasicAuth{Username: accessTokenUser, Password: r.token},
		budget:    budget,
	}, nil
}

// Branches lists the remote's branches from its upload-pack advertisement:
// what a fetch would see, read access only.
func (r *Remote) Branches(ctx context.Context, limits TransferLimits) ([]Ref, error) {
	return r.advertisedBranches(ctx, limits, false)
}

// PushBranches lists the remote's branches from its receive-pack
// advertisement. GitHub answers it only to a credential that may write, so
// it is the check of the effective write permission.
func (r *Remote) PushBranches(ctx context.Context, limits TransferLimits) ([]Ref, error) {
	return r.advertisedBranches(ctx, limits, true)
}

// advertisedBranches lists the branches of the upload-pack, or with receive
// the receive-pack, advertisement.
func (r *Remote) advertisedBranches(ctx context.Context, limits TransferLimits, receive bool) ([]Ref, error) {
	op, err := r.open(limits)
	if err != nil {
		return nil, err
	}
	var sess transport.Session
	if receive {
		sess, err = op.transport.NewReceivePackSession(op.endpoint, op.auth)
	} else {
		sess, err = op.transport.NewUploadPackSession(op.endpoint, op.auth)
	}
	if err != nil {
		return nil, op.fail(ctx, err)
	}
	defer func() { _ = sess.Close() }()
	adv, err := sess.AdvertisedReferencesContext(ctx)
	if err != nil {
		return nil, op.fail(ctx, err)
	}
	refs, err := branchesOf(adv)
	if err != nil {
		return nil, err
	}
	logging.Trace(ctx, nil, "listed remote branches", "url", r.url, "receive", receive, "count", len(refs), "bytes", op.budget.used())
	return refs, nil
}

// Fetch downloads, into a new packfile at dest, the objects the given
// branches need that the haves (commits whose history the local store
// already holds) do not provide. The pack is complete -- no thin pack, no
// shallow history -- and limits are enforced while it arrives (see
// receivePack). Nothing is written but dest.
func (r *Remote) Fetch(ctx context.Context, branches, haves []string, dest string, limits TransferLimits) (FetchReport, error) {
	op, err := r.open(limits)
	if err != nil {
		return FetchReport{}, err
	}
	sess, err := op.transport.NewUploadPackSession(op.endpoint, op.auth)
	if err != nil {
		return FetchReport{}, op.fail(ctx, err)
	}
	defer func() { _ = sess.Close() }()
	adv, err := sess.AdvertisedReferencesContext(ctx)
	if err != nil {
		return FetchReport{}, op.fail(ctx, err)
	}
	req, heads, err := fetchRequest(adv, branches, haves)
	if err != nil {
		return FetchReport{}, err
	}
	report := FetchReport{Heads: heads}
	if len(req.Wants) == 0 {
		report.Bytes = op.budget.used()
		logging.FromContext(ctx, nil).Debug("fetch skipped: every wanted commit is local", "url", r.url, "branches", len(branches))
		return report, nil
	}
	resp, err := sess.UploadPack(ctx, req)
	if err != nil {
		return FetchReport{}, op.fail(ctx, err)
	}
	defer func() { _ = resp.Close() }()
	n, err := receivePack(demux(resp, req.Capabilities), dest, limits)
	if err != nil {
		return FetchReport{}, op.fail(ctx, err)
	}
	report.Pack, report.Objects, report.Bytes = true, n, op.budget.used()
	logging.Trace(ctx, nil, "fetched packfile", "url", r.url, "wants", len(req.Wants), "haves", len(req.Haves), "objects", report.Objects, "bytes", report.Bytes)
	return report, nil
}

// fetchRequest builds the upload request wanting the advertised heads of
// branches that haves do not hold, and maps each advertised branch to its head.
func fetchRequest(adv *packp.AdvRefs, branches, haves []string) (*packp.UploadPackRequest, map[string]string, error) {
	advertised, err := adv.AllReferences()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	req := newUploadRequest(adv.Capabilities)
	have := map[plumbing.Hash]bool{}
	for _, h := range haves {
		hh, err := parseHash(h)
		if err != nil {
			return nil, nil, err
		}
		have[hh] = true
		req.Haves = append(req.Haves, hh)
	}
	heads := map[string]string{}
	for _, b := range branches {
		ref, err := advertised.Reference(plumbing.NewBranchReferenceName(b))
		if errors.Is(err, plumbing.ErrReferenceNotFound) {
			continue
		}
		if err != nil {
			return nil, nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
		}
		heads[b] = ref.Hash().String()
		if !have[ref.Hash()] && !slices.Contains(req.Wants, ref.Hash()) {
			req.Wants = append(req.Wants, ref.Hash())
		}
	}
	return req, heads, nil
}

// demux strips the side band the request asked for, if any.
func demux(resp io.Reader, caps *capability.List) io.Reader {
	switch {
	case caps.Supports(capability.Sideband64k):
		return sideband.NewDemuxer(sideband.Sideband64k, resp)
	case caps.Supports(capability.Sideband):
		return sideband.NewDemuxer(sideband.Sideband, resp)
	}
	return resp
}

// newUploadRequest builds the want/have request with only the capabilities
// this client handles: negotiation, offset deltas, side band, no progress.
// thin-pack and shallow are never asked, so the pack is self-contained and
// the history complete.
func newUploadRequest(adv *capability.List) *packp.UploadPackRequest {
	req := packp.NewUploadPackRequest()
	set := func(c capability.Capability) {
		if adv.Supports(c) {
			_ = req.Capabilities.Set(c)
		}
	}
	if adv.Supports(capability.MultiACKDetailed) {
		set(capability.MultiACKDetailed)
	} else {
		set(capability.MultiACK)
	}
	if adv.Supports(capability.Sideband64k) {
		set(capability.Sideband64k)
	} else {
		set(capability.Sideband)
	}
	set(capability.OFSDelta)
	set(capability.NoProgress)
	if adv.Supports(capability.Agent) {
		_ = req.Capabilities.Set(capability.Agent, capability.DefaultAgent())
	}
	return req
}

// Push sends one non-forced command update.Old->update.New with the objects
// the remote lacks, within limits. Errors other than ErrOutcomeUnknown mean
// the remote branch did not move; branches are never deleted.
func (r *Remote) Push(ctx context.Context, store *Store, update RefUpdate, limits TransferLimits) error {
	if update.New == "" {
		return errors.New("a push needs the commit to publish: branches are never deleted")
	}
	newH, err := store.commitHash(update.New)
	if err != nil {
		return err
	}
	op, err := r.open(limits)
	if err != nil {
		return err
	}
	sess, err := op.transport.NewReceivePackSession(op.endpoint, op.auth)
	if err != nil {
		return op.fail(ctx, err)
	}
	defer func() { _ = sess.Close() }()
	adv, err := sess.AdvertisedReferencesContext(ctx)
	if err != nil {
		return op.fail(ctx, err)
	}
	cmd, haves, err := pushCommand(store, adv, update, newH)
	if err != nil {
		return err
	}
	pack, err := encodePack(store, newH, haves, adv, limits.MaxBytes)
	if err != nil {
		return err
	}
	req := packp.NewReferenceUpdateRequestFromCapabilities(adv.Capabilities)
	req.Commands = []*packp.Command{cmd}
	req.Packfile = io.NopCloser(bytes.NewReader(pack))
	status, wrote, err := sendTraced(ctx, sess, req)
	err = classifyPush(ctx, op, req, status, wrote, err, limits.MaxMessageBytes)
	logging.Trace(ctx, nil, "pushed branch", "url", r.url, "branch", update.Branch, "old", update.Old, "new", update.New, "pack_bytes", len(pack), "wrote", wrote, "failed", err != nil)
	return err
}

// pushCommand checks the remote head is still update.Old and update.New
// descends from it, and returns the command and the commits the remote has.
func pushCommand(store *Store, adv *packp.AdvRefs, update RefUpdate, newH plumbing.Hash) (*packp.Command, []plumbing.Hash, error) {
	advertised, err := adv.AllReferences()
	if err != nil {
		return nil, nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	name := plumbing.NewBranchReferenceName(update.Branch)
	current := ""
	if ref, err := advertised.Reference(name); err == nil {
		current = ref.Hash().String()
	} else if !errors.Is(err, plumbing.ErrReferenceNotFound) {
		return nil, nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	if current != update.Old {
		return nil, nil, fmt.Errorf("remote branch %q is at %q, expected %q: %w", update.Branch, current, update.Old, ErrRemoteChanged)
	}
	cmd := &packp.Command{Name: name, New: newH}
	// Advertised branches the store already holds are haves
	haves, err := sharedHeads(store, advertised)
	if err != nil {
		return nil, nil, err
	}
	if update.Old != "" {
		descends, err := store.Contains(update.New, update.Old)
		if err != nil {
			return nil, nil, err
		}
		if !descends {
			return nil, nil, fmt.Errorf("%s does not descend from %s: %w", update.New, update.Old, ErrNotFastForward)
		}
		cmd.Old = plumbing.NewHash(update.Old)
		haves = append(haves, cmd.Old)
	}
	return cmd, haves, nil
}

// sendTraced sends req and reports whether the request was written in full.
func sendTraced(ctx context.Context, sess transport.ReceivePackSession, req *packp.ReferenceUpdateRequest) (*packp.ReportStatus, bool, error) {
	var wrote atomic.Bool
	traced := httptrace.WithClientTrace(ctx, &httptrace.ClientTrace{
		WroteRequest: func(info httptrace.WroteRequestInfo) {
			if info.Err == nil {
				wrote.Store(true)
			}
		},
	})
	status, err := sess.ReceivePack(traced, req)
	return status, wrote.Load(), err
}

// classifyPush maps a push's answer: a refusal and a failure before the
// request was written are certain, anything after it is ErrOutcomeUnknown.
func classifyPush(ctx context.Context, op *operation, req *packp.ReferenceUpdateRequest, status *packp.ReportStatus, wrote bool, err error, maxMessage int64) error {
	if rejected := rejection(status, maxMessage); rejected != nil {
		return rejected
	}
	if err == nil {
		// A report was asked for: an answer without one says nothing about the branch
		if status == nil && req.Capabilities.Supports(capability.ReportStatus) {
			return fmt.Errorf("%w: the remote answered without a report", ErrOutcomeUnknown)
		}
		return nil
	}
	if wrote && !definiteRefusal(peel(err)) {
		return fmt.Errorf("%w: %w", ErrOutcomeUnknown, op.fail(ctx, err))
	}
	return op.fail(ctx, err)
}

// sharedHeads lists the commits of the advertised branches this store holds.
func sharedHeads(store *Store, advertised storer.ReferenceStorer) ([]plumbing.Hash, error) {
	iter, err := advertised.IterReferences()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	defer iter.Close()
	var out []plumbing.Hash
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() != plumbing.HashReference || !ref.Name().IsBranch() {
			return nil
		}
		if _, err := store.commitHash(ref.Hash().String()); err == nil {
			out = append(out, ref.Hash())
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	return out, nil
}

// encodePack builds the packfile of the objects reachable from tip and not
// from haves, stopping once it would exceed maxBytes.
func encodePack(store *Store, tip plumbing.Hash, haves []plumbing.Hash, adv *packp.AdvRefs, maxBytes int64) ([]byte, error) {
	hashes, err := revlist.Objects(store.repo.Storer, []plumbing.Hash{tip}, haves)
	if err != nil {
		return nil, fmt.Errorf("list objects to push: %w", err)
	}
	buf := &cappedBuffer{max: maxBytes}
	useRefDeltas := !adv.Capabilities.Supports(capability.OFSDelta)
	if _, err := packfile.NewEncoder(buf, store.repo.Storer, useRefDeltas).Encode(hashes, config.DefaultPackWindow); err != nil {
		if buf.exceeded {
			return nil, fmt.Errorf("the push packfile exceeds %d bytes: %w", maxBytes, ErrLimitExceeded)
		}
		return nil, fmt.Errorf("encode push packfile: %w", err)
	}
	return buf.Bytes(), nil
}

// rejection returns the certain refusal a report status carries -- an
// unpack failure or a refused command, its text cut at maxMessage bytes --
// or nil.
func rejection(status *packp.ReportStatus, maxMessage int64) error {
	if status == nil {
		return nil
	}
	if status.UnpackStatus != "" && status.UnpackStatus != "ok" {
		return &PushRejectedError{Reason: printable("unpack "+status.UnpackStatus, maxMessage)}
	}
	for _, c := range status.CommandStatuses {
		if c.Status != "ok" {
			return &PushRejectedError{Reason: printable(c.Status, maxMessage)}
		}
	}
	return nil
}

// definiteRefusal reports whether err is an HTTP answer that refuses the
// request outright (a 4xx): the remote answered without applying it.
func definiteRefusal(err error) bool {
	if errors.Is(err, transport.ErrAuthenticationRequired) || errors.Is(err, transport.ErrAuthorizationFailed) || errors.Is(err, transport.ErrRepositoryNotFound) {
		return true
	}
	var herr *githttp.Err
	if errors.As(err, &herr) {
		code := herr.StatusCode()
		return code >= http.StatusBadRequest && code < http.StatusInternalServerError
	}
	return false
}

// fail maps a failed step of op to its sentinel: the limit when the byte
// budget ran out, the caller's own cancellation, then the remote's answer.
// The raw text, which may quote a URL or a server body, is never kept.
func (op *operation) fail(ctx context.Context, err error) error {
	err = peel(err)
	switch {
	case op.budget.exceeded.Load() || errors.Is(err, ErrLimitExceeded):
		return fmt.Errorf("remote transfer exceeds the configured limits: %w", ErrLimitExceeded)
	case ctx.Err() != nil:
		return ctx.Err()
	case errors.Is(err, ErrRemoteMoved):
		return ErrRemoteMoved
	case errors.Is(err, transport.ErrAuthenticationRequired):
		return ErrRemoteUnauthorized
	case errors.Is(err, transport.ErrAuthorizationFailed):
		return ErrRemoteForbidden
	case errors.Is(err, transport.ErrRepositoryNotFound):
		return ErrRemoteNotFound
	case errors.Is(err, transport.ErrEmptyRemoteRepository):
		return fmt.Errorf("the remote repository is empty: %w", ErrRemoteNotFound)
	}
	var herr *githttp.Err
	if errors.As(err, &herr) {
		code := herr.StatusCode()
		switch {
		case code >= http.StatusMultipleChoices && code < http.StatusBadRequest:
			return ErrRemoteMoved
		case code == http.StatusTooManyRequests || code >= http.StatusInternalServerError:
			return fmt.Errorf("%w: HTTP %d", ErrRemoteUnavailable, code)
		default:
			return fmt.Errorf("%w: HTTP %d", ErrRemoteProtocol, code)
		}
	}
	if errors.Is(err, ErrIncompleteHistory) || errors.Is(err, ErrObjectNotFound) {
		return err
	}
	return fmt.Errorf("%w: %s", ErrRemoteUnavailable, failureKind(err))
}

// peel removes go-git's error wrappers, which do not implement Unwrap, so
// errors.Is and errors.As reach the cause.
func peel(err error) error {
	for {
		var u *plumbing.UnexpectedError
		var p *plumbing.PermanentError
		switch {
		case errors.As(err, &u) && u.Err != nil:
			err = u.Err
		case errors.As(err, &p) && p.Err != nil:
			err = p.Err
		default:
			return err
		}
	}
}

// failureKind names a transport failure without its text, which may quote a
// URL or a server body.
func failureKind(err error) string {
	var netErr interface{ Timeout() bool }
	if errors.As(err, &netErr) && netErr.Timeout() {
		return "request timed out"
	}
	return "connection failed"
}

// branchesOf lists the branches of an advertisement, sorted by name.
func branchesOf(adv *packp.AdvRefs) ([]Ref, error) {
	refs, err := adv.AllReferences()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	iter, err := refs.IterReferences()
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	defer iter.Close()
	var out []Ref
	err = iter.ForEach(func(ref *plumbing.Reference) error {
		if ref.Type() == plumbing.HashReference && ref.Name().IsBranch() {
			out = append(out, Ref{Name: ref.Name().Short(), Hash: ref.Hash().String()})
		}
		return nil
	})
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrRemoteProtocol, err)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Name < out[j].Name })
	return out, nil
}

// unprintable matches what a remote's refusal text may not carry into an
// error message.
var unprintable = regexp.MustCompile(`[^\x20-\x7e]`)

// printable keeps a remote's short refusal text readable and within limit
// bytes.
func printable(s string, limit int64) string {
	s = strings.TrimSpace(unprintable.ReplaceAllString(s, " "))
	if int64(len(s)) > limit {
		s = s[:limit]
	}
	return s
}

// byteBudget caps the bytes one operation may read.
type byteBudget struct {
	// max is the cap.
	max int64
	// total is what was read so far.
	total atomic.Int64
	// exceeded latches once total passes max.
	exceeded atomic.Bool
}

// used is how many response bytes the operation read.
func (b *byteBudget) used() int64 { return b.total.Load() }

// countingTransport charges every response body to its budget.
type countingTransport struct {
	base   http.RoundTripper
	budget *byteBudget
}

// RoundTrip implements http.RoundTripper.
func (t *countingTransport) RoundTrip(req *http.Request) (*http.Response, error) {
	resp, err := t.base.RoundTrip(req)
	if err != nil {
		return nil, err
	}
	resp.Body = &countingBody{ReadCloser: resp.Body, budget: t.budget}
	return resp, nil
}

// countingBody fails a read that takes the operation past its budget.
type countingBody struct {
	io.ReadCloser
	budget *byteBudget
}

// Read implements io.Reader.
func (b *countingBody) Read(p []byte) (int, error) {
	n, err := b.ReadCloser.Read(p)
	if total := b.budget.total.Add(int64(n)); total > b.budget.max {
		b.budget.exceeded.Store(true)
		return n, ErrLimitExceeded
	}
	return n, err
}

// cappedBuffer is a buffer that refuses writes past max.
type cappedBuffer struct {
	bytes.Buffer
	max      int64
	exceeded bool
}

// Write implements io.Writer.
func (b *cappedBuffer) Write(p []byte) (int, error) {
	if int64(b.Len()+len(p)) > b.max {
		b.exceeded = true
		return 0, ErrLimitExceeded
	}
	return b.Buffer.Write(p)
}
