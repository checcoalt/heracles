// Package gitstoretest is test support: an in-process Git smart HTTP server
// that behaves like GitHub where Heracles depends on it (Basic authentication
// with an access token, a receive-pack advertisement only for a writer, a
// compare-and-set of every pushed command), plus the failures tests inject.
// Repositories are bare gitstore stores under the test's temporary
// directory, addressed as owner/name.
package gitstoretest

import (
	"bytes"
	"compress/zlib"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/go-git/go-git/v5"
	"github.com/go-git/go-git/v5/config"
	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	"github.com/go-git/go-git/v5/plumbing/format/packfile"
	"github.com/go-git/go-git/v5/plumbing/format/pktline"
	"github.com/go-git/go-git/v5/plumbing/object"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/capability"
	"github.com/go-git/go-git/v5/plumbing/protocol/packp/sideband"
	"github.com/go-git/go-git/v5/plumbing/revlist"

	"heracles/backend/adapters/gitstore"
)

// AccessValue is the access token the server accepts. It has no token
// shape on purpose: no secret scanner should mistake it for one.
const AccessValue = "test-credential-value"

// tokenUser is the Basic user name GitHub expects with an access token.
const tokenUser = "x-access-token"

// Server is the fake GitHub Git endpoint.
type Server struct {
	// t receives the server's own failures; srv serves it; dir holds the
	// repositories.
	t   testing.TB
	srv *httptest.Server
	dir string

	// mu guards the fields below it, which the setters change and serve reads.
	mu sync.Mutex
	// repos maps owner/name to the repository's path.
	repos map[string]string
	// The injected behaviors, each described on its setter.
	readOnly        bool
	sideband        bool
	redirect        bool
	rejectWith      string
	beforeApply     func()
	afterApply      func()
	hangAfterApply  bool
	hangBeforeApply bool
	endless         bool
	silentReport    bool
	failRequests    int
	// paths and auths record every request's path and Authorization header.
	paths []string
	auths []string

	// endlessWritten counts the endless pack's bytes; endlessDone receives
	// how its writer ended.
	endlessWritten atomic.Int64
	endlessDone    chan error
	// Pushes counts the receive-pack requests that reached the server.
	Pushes atomic.Int32
	// PushedBytes counts the packfile bytes those requests carried.
	PushedBytes atomic.Int64
}

// New starts a server, stopped when t ends.
func New(t testing.TB) *Server {
	t.Helper()
	s := &Server{t: t, dir: t.TempDir(), repos: map[string]string{}, endlessDone: make(chan error, 1)}
	s.srv = httptest.NewServer(http.HandlerFunc(s.serve))
	t.Cleanup(s.srv.Close)
	return s
}

// Client is the HTTP client that reaches the server.
func (s *Server) Client() *http.Client { return s.srv.Client() }

// BaseURL is the server's root, which stands for https://github.com.
func (s *Server) BaseURL() string { return s.srv.URL }

// URL is repository owner/name's Git URL on the server.
func (s *Server) URL(owner, name string) string { return s.srv.URL + "/" + owner + "/" + name + ".git" }

// Repo creates (once) and opens the bare repository owner/name; the caller
// closes the store.
func (s *Server) Repo(owner, name string) *gitstore.Store {
	s.t.Helper()
	s.mu.Lock()
	path, ok := s.repos[owner+"/"+name]
	if !ok {
		path = filepath.Join(s.dir, owner, name+".git")
		s.repos[owner+"/"+name] = path
	}
	s.mu.Unlock()
	var (
		st  *gitstore.Store
		err error
	)
	if ok {
		st, err = gitstore.Open(s.t.Context(), path)
	} else {
		st, err = gitstore.Init(s.t.Context(), path)
	}
	if err != nil {
		s.t.Fatalf("gitstoretest repository %s/%s: %v", owner, name, err)
	}
	return st
}

// Branch reads branch of owner/name afresh; "" when absent.
func (s *Server) Branch(owner, name, branch string) string {
	s.t.Helper()
	st := s.Repo(owner, name)
	defer func() { _ = st.Close() }()
	h, err := st.Branch(branch)
	if errors.Is(err, gitstore.ErrRefNotFound) {
		return ""
	}
	if err != nil {
		s.t.Fatal(err)
	}
	return h
}

// DeleteBranch removes branch from owner/name, as someone deleting it on
// GitHub would.
func (s *Server) DeleteBranch(owner, name, branch string) {
	s.t.Helper()
	_ = s.Repo(owner, name).Close()
	s.mu.Lock()
	path := s.repos[owner+"/"+name]
	s.mu.Unlock()
	repo, err := git.PlainOpen(path)
	if err != nil {
		s.t.Fatal(err)
	}
	if err := repo.Storer.RemoveReference(plumbing.NewBranchReferenceName(branch)); err != nil {
		s.t.Fatal(err)
	}
}

// SetReadOnly makes the token unable to write (403 on receive-pack).
func (s *Server) SetReadOnly(v bool) { s.set(func() { s.readOnly = v }) }

// SetSideband makes upload-pack use side-band-64k.
func (s *Server) SetSideband(v bool) { s.set(func() { s.sideband = v }) }

// SetRedirect answers every request with a redirect elsewhere.
func (s *Server) SetRedirect(v bool) { s.set(func() { s.redirect = v }) }

// RejectWith refuses every push command with reason ("" accepts).
func (s *Server) RejectWith(reason string) { s.set(func() { s.rejectWith = reason }) }

// BeforeApply runs f once a push request was read, before it is applied.
func (s *Server) BeforeApply(f func()) { s.set(func() { s.beforeApply = f }) }

// AfterApply runs f once a push was applied -- its objects stored and every
// reference moved -- and before the server answers or hangs. A test that
// must end something exactly between the remote taking the push and the
// client hearing of it does so here.
func (s *Server) AfterApply(f func()) { s.set(func() { s.afterApply = f }) }

// HangAfterApply applies pushes, then never answers until the client gives
// up.
func (s *Server) HangAfterApply(v bool) { s.set(func() { s.hangAfterApply = v }) }

// HangBeforeApply neither applies pushes nor answers until the client gives
// up.
func (s *Server) HangBeforeApply(v bool) { s.set(func() { s.hangBeforeApply = v }) }

// SetSilentReport applies pushes, then answers without the report the
// client asked for.
func (s *Server) SetSilentReport(v bool) { s.set(func() { s.silentReport = v }) }

// SetEndless answers upload-pack with a pack that never ends.
func (s *Server) SetEndless(v bool) { s.set(func() { s.endless = v }) }

// FailRequests answers the next n authenticated requests, of any kind,
// with a 503.
func (s *Server) FailRequests(n int) { s.set(func() { s.failRequests = n }) }

// EndlessWritten is how many bytes the endless pack managed to write.
func (s *Server) EndlessWritten() int64 { return s.endlessWritten.Load() }

// EndlessDone receives how the endless pack's writer ended.
func (s *Server) EndlessDone() <-chan error { return s.endlessDone }

// Paths returns every request path received.
func (s *Server) Paths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.paths...)
}

// Auths returns every Authorization header received.
func (s *Server) Auths() []string {
	s.mu.Lock()
	defer s.mu.Unlock()
	return append([]string(nil), s.auths...)
}

// set runs f under the server's lock.
func (s *Server) set(f func()) {
	s.mu.Lock()
	defer s.mu.Unlock()
	f()
}

// serve records the request, applies the injected failures and the token
// check, then dispatches to the smart HTTP endpoint it names.
func (s *Server) serve(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	s.paths = append(s.paths, r.URL.Path)
	s.auths = append(s.auths, r.Header.Get("Authorization"))
	redirect, readOnly := s.redirect, s.readOnly
	s.mu.Unlock()
	if redirect {
		http.Redirect(w, r, "https://elsewhere.invalid/moved.git", http.StatusMovedPermanently)
		return
	}
	if r.Header.Get("Authorization") != "Basic "+base64.StdEncoding.EncodeToString([]byte(tokenUser+":"+AccessValue)) {
		w.WriteHeader(http.StatusUnauthorized)
		return
	}
	key, endpoint, ok := s.route(r.URL.Path)
	if !ok {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	s.mu.Lock()
	path, exists := s.repos[key]
	fail := s.failRequests > 0
	if fail {
		s.failRequests--
	}
	s.mu.Unlock()
	if fail {
		w.WriteHeader(http.StatusServiceUnavailable)
		return
	}
	if !exists {
		w.WriteHeader(http.StatusNotFound)
		return
	}
	repo, err := git.PlainOpen(path)
	if err != nil {
		s.t.Errorf("gitstoretest: open %s: %v", key, err)
		w.WriteHeader(http.StatusInternalServerError)
		return
	}
	switch {
	case r.Method == http.MethodGet && endpoint == "info/refs":
		service := r.URL.Query().Get("service")
		if service == "git-receive-pack" && readOnly {
			http.Error(w, "Write access to repository not granted.", http.StatusForbidden)
			return
		}
		s.advertise(w, repo, service)
	case r.Method == http.MethodPost && endpoint == "git-upload-pack":
		s.uploadPack(w, r, repo)
	case r.Method == http.MethodPost && endpoint == "git-receive-pack":
		s.Pushes.Add(1)
		s.receivePack(w, r, repo)
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

// route splits "/owner/name.git/<endpoint>".
func (s *Server) route(p string) (string, string, bool) {
	parts := strings.SplitN(strings.TrimPrefix(p, "/"), "/", 3)
	if len(parts) != 3 || !strings.HasSuffix(parts[1], ".git") {
		return "", "", false
	}
	return parts[0] + "/" + strings.TrimSuffix(parts[1], ".git"), parts[2], true
}

// advertise writes the smart HTTP reference advertisement of service.
func (s *Server) advertise(w http.ResponseWriter, repo *git.Repository, service string) {
	ar := packp.NewAdvRefs()
	_ = ar.Capabilities.Set(capability.Agent, "gitstoretest/1")
	_ = ar.Capabilities.Set(capability.OFSDelta)
	if service == "git-receive-pack" {
		_ = ar.Capabilities.Set(capability.ReportStatus)
		_ = ar.Capabilities.Set(capability.DeleteRefs)
	} else {
		_ = ar.Capabilities.Set(capability.NoProgress)
		_ = ar.Capabilities.Set(capability.ThinPack)
		s.mu.Lock()
		if s.sideband {
			_ = ar.Capabilities.Set(capability.Sideband64k)
		}
		s.mu.Unlock()
	}
	iter, err := repo.Branches()
	if err != nil {
		s.t.Errorf("gitstoretest: branches: %v", err)
		return
	}
	_ = iter.ForEach(func(ref *plumbing.Reference) error {
		ar.References[ref.Name().String()] = ref.Hash()
		return nil
	})
	w.Header().Set("Content-Type", "application/x-"+service+"-advertisement")
	e := pktline.NewEncoder(w)
	_ = e.EncodeString("# service=" + service + "\n")
	_ = e.Flush()
	if err := ar.Encode(w); err != nil {
		s.t.Errorf("gitstoretest: encode advertisement: %v", err)
	}
}

// uploadPack answers a want/have request with a pack of the wanted history
// minus what the haves provide.
func (s *Server) uploadPack(w http.ResponseWriter, r *http.Request, repo *git.Repository) {
	s.mu.Lock()
	endless, useSideband := s.endless, s.sideband
	s.mu.Unlock()
	var wants, haves []plumbing.Hash
	var caps string
	sc := pktline.NewScanner(r.Body)
	for sc.Scan() {
		line := strings.TrimSpace(string(sc.Bytes()))
		switch {
		case strings.HasPrefix(line, "want "):
			fields := strings.SplitN(strings.TrimPrefix(line, "want "), " ", 2)
			wants = append(wants, plumbing.NewHash(fields[0]))
			if len(fields) == 2 {
				caps = fields[1]
			}
		case strings.HasPrefix(line, "have "):
			h := plumbing.NewHash(strings.TrimPrefix(line, "have "))
			if repo.Storer.HasEncodedObject(h) == nil {
				haves = append(haves, h)
			}
		}
	}
	if strings.Contains(caps, "thin-pack") || strings.Contains(caps, "shallow") {
		s.t.Errorf("gitstoretest: client asked for %q", caps)
	}
	w.Header().Set("Content-Type", "application/x-git-upload-pack-result")
	e := pktline.NewEncoder(w)
	_ = e.EncodeString("NAK\n")
	if endless {
		s.endlessDone <- s.writeEndlessPack(w)
		return
	}
	hashes, err := revlist.Objects(repo.Storer, wants, haves)
	if err != nil {
		s.t.Errorf("gitstoretest: revlist: %v", err)
		return
	}
	var pack bytes.Buffer
	if _, err := packfile.NewEncoder(&pack, repo.Storer, false).Encode(hashes, config.DefaultPackWindow); err != nil {
		s.t.Errorf("gitstoretest: encode pack: %v", err)
		return
	}
	if !useSideband {
		_, _ = w.Write(pack.Bytes())
		return
	}
	mux := sideband.NewMuxer(sideband.Sideband64k, w)
	_, _ = mux.WriteChannel(sideband.ProgressMessage, []byte("Counting objects\n"))
	_, _ = mux.Write(pack.Bytes())
	_ = e.Flush()
}

// endlessPackHeader is a version 2 pack header declaring one object,
// followed by that object's header: a blob of 64 MiB, the
// largest a client takes, so its byte limit is what stops it.
var endlessPackHeader = []byte("PACK\x00\x00\x00\x02\x00\x00\x00\x01\xb0\x80\x80\x80\x02")

// writeEndlessPack streams a pack declaring one blob and keeps
// sending its compressed random content until the client stops reading.
func (s *Server) writeEndlessPack(w http.ResponseWriter) error {
	flusher, _ := w.(http.Flusher)
	cw := &countWriter{w: w, n: &s.endlessWritten}
	if _, err := cw.Write(endlessPackHeader); err != nil {
		return err
	}
	zw := zlib.NewWriter(cw)
	chunk := make([]byte, 32<<10)
	for i := 0; i < 65536; i++ {
		_, _ = rand.Read(chunk)
		if _, err := zw.Write(chunk); err != nil {
			return err
		}
		if err := zw.Flush(); err != nil {
			return err
		}
		if flusher != nil {
			flusher.Flush()
		}
	}
	return errors.New("the endless pack was read to its end")
}

// countWriter counts the bytes written through it.
type countWriter struct {
	w io.Writer
	n *atomic.Int64
}

// Write implements io.Writer.
func (c *countWriter) Write(p []byte) (int, error) {
	n, err := c.w.Write(p)
	c.n.Add(int64(n))
	return n, err
}

// receivePack applies a push like git-receive-pack: the pack, then each
// command only if the branch still has the command's old value.
func (s *Server) receivePack(w http.ResponseWriter, r *http.Request, repo *git.Repository) {
	req := packp.NewReferenceUpdateRequest()
	if err := req.Decode(r.Body); err != nil {
		s.t.Errorf("gitstoretest: decode push: %v", err)
		w.WriteHeader(http.StatusBadRequest)
		return
	}
	s.mu.Lock()
	before, after, reject, hangAfter, hangBefore, silent := s.beforeApply, s.afterApply, s.rejectWith, s.hangAfterApply, s.hangBeforeApply, s.silentReport
	s.mu.Unlock()
	if req.Packfile != nil {
		counted := io.TeeReader(req.Packfile, &countWriter{w: io.Discard, n: &s.PushedBytes})
		if err := packfile.UpdateObjectStorage(repo.Storer, counted); err != nil && !errors.Is(err, packfile.ErrEmptyPackfile) {
			s.t.Errorf("gitstoretest: unpack: %v", err)
		}
	}
	if before != nil {
		before()
	}
	if hangBefore {
		<-r.Context().Done()
		return
	}
	rs := packp.NewReportStatus()
	rs.UnpackStatus = "ok"
	for _, cmd := range req.Commands {
		status := "ok"
		current := plumbing.ZeroHash
		if ref, err := repo.Storer.Reference(cmd.Name); err == nil {
			current = ref.Hash()
		}
		switch {
		case reject != "":
			status = reject
		case cmd.New == plumbing.ZeroHash:
			s.t.Errorf("gitstoretest: client sent a delete of %s", cmd.Name)
			status = "deletion refused"
		case current != cmd.Old:
			status = "failed to lock"
		default:
			if err := repo.Storer.SetReference(plumbing.NewHashReference(cmd.Name, cmd.New)); err != nil {
				status = err.Error()
			}
		}
		rs.CommandStatuses = append(rs.CommandStatuses, &packp.CommandStatus{ReferenceName: cmd.Name, Status: status})
	}
	if after != nil {
		after()
	}
	if hangAfter {
		<-r.Context().Done()
		return
	}
	w.Header().Set("Content-Type", "application/x-git-receive-pack-result")
	if silent {
		return
	}
	_ = rs.Encode(w)
}

// AddLinks commits on branch of owner/name a symbolic link "link" and a
// submodule gitlink "lib" in dir, "" for the repository root, beside what the
// branch holds -- content a scenario never carries but its repository may --
// and returns the new commit. The gitlink names a commit the repository does
// not hold, as a submodule's always does.
func (s *Server) AddLinks(owner, name, branch, dir string) string {
	s.t.Helper()
	s.mu.Lock()
	path := s.repos[owner+"/"+name]
	s.mu.Unlock()
	repo, err := git.PlainOpen(path)
	if err != nil {
		s.t.Fatal(err)
	}
	refName := plumbing.NewBranchReferenceName(branch)
	ref, err := repo.Reference(refName, true)
	if err != nil {
		s.t.Fatal(err)
	}
	parent, err := repo.CommitObject(ref.Hash())
	if err != nil {
		s.t.Fatal(err)
	}
	tree, err := parent.Tree()
	if err != nil {
		s.t.Fatal(err)
	}
	treeHash := s.withLinks(repo, tree, dir)
	sig := object.Signature{Name: "Remote", Email: "remote@example.org", When: time.Unix(1_650_000_100, 0)}
	commit := s.encode(repo, &object.Commit{Author: sig, Committer: sig, Message: "links\n", TreeHash: treeHash, ParentHashes: []plumbing.Hash{parent.Hash}})
	if err := repo.Storer.SetReference(plumbing.NewHashReference(refName, commit)); err != nil {
		s.t.Fatal(err)
	}
	return commit.String()
}

// withLinks stores tree with AddLinks's two entries in dir, relative to it, and
// returns its id.
func (s *Server) withLinks(repo *git.Repository, tree *object.Tree, dir string) plumbing.Hash {
	entries := append([]object.TreeEntry(nil), tree.Entries...)
	if dir != "" {
		first, rest, _ := strings.Cut(dir, "/")
		sub, err := tree.Tree(first)
		if err != nil {
			s.t.Fatal(err)
		}
		for i := range entries {
			if entries[i].Name == first {
				entries[i].Hash = s.withLinks(repo, sub, rest)
			}
		}
		return s.encode(repo, &object.Tree{Entries: entries})
	}
	target := s.store(repo, plumbing.BlobObject, func(w io.Writer) error {
		_, err := w.Write([]byte("README.md"))
		return err
	})
	entries = append(entries,
		object.TreeEntry{Name: "link", Mode: filemode.Symlink, Hash: target},
		object.TreeEntry{Name: "lib", Mode: filemode.Submodule, Hash: plumbing.NewHash("0123456789abcdef0123456789abcdef01234567")},
	)
	// Git orders a directory as if its name ended with a slash.
	key := func(e object.TreeEntry) string {
		if e.Mode == filemode.Dir {
			return e.Name + "/"
		}
		return e.Name
	}
	sort.Slice(entries, func(i, j int) bool { return key(entries[i]) < key(entries[j]) })
	return s.encode(repo, &object.Tree{Entries: entries})
}

// store writes one object of type t whose content write produces.
func (s *Server) store(repo *git.Repository, t plumbing.ObjectType, write func(io.Writer) error) plumbing.Hash {
	obj := repo.Storer.NewEncodedObject()
	obj.SetType(t)
	w, err := obj.Writer()
	if err == nil {
		err = write(w)
	}
	if cerr := w.Close(); err == nil {
		err = cerr
	}
	if err != nil {
		s.t.Fatal(err)
	}
	h, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		s.t.Fatal(err)
	}
	return h
}

// encode stores a tree or a commit.
func (s *Server) encode(repo *git.Repository, o interface {
	Encode(plumbing.EncodedObject) error
}) plumbing.Hash {
	obj := repo.Storer.NewEncodedObject()
	if err := o.Encode(obj); err != nil {
		s.t.Fatal(err)
	}
	h, err := repo.Storer.SetEncodedObject(obj)
	if err != nil {
		s.t.Fatal(err)
	}
	return h
}

// Commit records files (relative to prefix, "" for the whole tree) on top
// of parent ("" for a root commit) in st and returns the new commit.
func Commit(t testing.TB, st *gitstore.Store, parent, prefix string, files map[string]string, message string) string {
	t.Helper()
	specs := make([]gitstore.TreeEntry, 0, len(files))
	for p, content := range files {
		h, err := st.WriteBlob(strings.NewReader(content), int64(len(content)))
		if err != nil {
			t.Fatal(err)
		}
		mode := gitstore.ModeRegular
		if strings.HasSuffix(p, ".sh") {
			mode = gitstore.ModeExecutable
		}
		specs = append(specs, gitstore.TreeEntry{Path: p, Mode: mode, Hash: h})
	}
	base := ""
	var parents []string
	if parent != "" {
		var err error
		if base, err = st.TreeOf(parent); err != nil {
			t.Fatal(err)
		}
		parents = []string{parent}
	}
	tree, err := st.ReplaceSubtree(base, prefix, specs)
	if err != nil {
		t.Fatal(err)
	}
	c, err := st.WriteCommit(tree, parents, gitstore.Signature{Name: "Remote", Email: "remote@example.org", When: time.Unix(1_650_000_000, 0)}, message)
	if err != nil {
		t.Fatal(err)
	}
	return c
}
