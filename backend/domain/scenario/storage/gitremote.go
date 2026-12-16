package storage

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"time"

	"heracles/backend/logging"
)

// remoteStateFormat is the remote.json format.
const remoteStateFormat = 1

// incomingPackName is the file a downloaded packfile is written to, in an
// import or link staging and in an Incoming directory alike.
const incomingPackName = "incoming.pack"

// RemoteState is a scenario instance's metadata about its remote, stored in
// .heracles/git/remote.json: the last verification, its outcome, and any
// push or pull request whose outcome is not known yet.
type RemoteState struct {
	Format   int    `json:"format"`
	Instance string `json:"instance_id"`
	// BaseID and PublicationID are the remote identity this state was
	// observed for; a state recorded for another identity is stale and read
	// as empty.
	BaseID        int64 `json:"base_id"`
	PublicationID int64 `json:"publication_id"`
	// VerifiedAt is when the last fetch succeeded.
	VerifiedAt time.Time `json:"verified_at,omitzero"`
	// AttemptedAt is when the last fetch was attempted; Failure names why it
	// failed, empty when it succeeded.
	AttemptedAt time.Time `json:"attempted_at,omitzero"`
	Failure     string    `json:"failure,omitempty"`
	// Pending is a push that was set out to send and whose outcome is not
	// recorded yet: in flight, or uncertain after a failure or a crash.
	Pending *PendingPush `json:"pending_push,omitempty"`
	// PendingPullRequest is a pull request creation set out the same way.
	PendingPullRequest *PendingPullRequest `json:"pending_pull_request,omitempty"`
}

// PendingPullRequest is a pull request creation whose outcome is not known
// yet, written before the request leaves and cleared once it is settled.
type PendingPullRequest struct {
	HeadRepositoryID int64     `json:"head_repository_id"`
	HeadBranch       string    `json:"head_branch"`
	HeadSHA          string    `json:"head_sha"`
	BaseRepositoryID int64     `json:"base_repository_id"`
	BaseBranch       string    `json:"base_branch"`
	BaseSHA          string    `json:"base_sha"`
	Title            string    `json:"title"`
	StartedAt        time.Time `json:"started_at"`
	// Uncertain is set once the creation ended without a certain outcome.
	Uncertain bool   `json:"uncertain,omitempty"`
	Failure   string `json:"failure,omitempty"`
}

// PendingPush is a push whose outcome is not known yet, written before the
// request leaves and cleared once the outcome is certain.
type PendingPush struct {
	// Branch is the branch on the publication repository; Old the commit it
	// had to point at, "" for a new branch; New the commit pushed.
	Branch    string    `json:"branch"`
	Old       string    `json:"old,omitempty"`
	New       string    `json:"new"`
	StartedAt time.Time `json:"started_at"`
	// Uncertain is set once the push ended without a certain outcome; while
	// it is false the push is (or was, before a crash) in flight.
	Uncertain bool `json:"uncertain,omitempty"`
	// Failure names how the uncertain attempt ended.
	Failure string `json:"failure,omitempty"`
}

// ReadRemoteState returns scenario id's remote state for instance and
// remote, or the zero state when none was recorded for exactly them.
func (r *Repository) ReadRemoteState(ctx context.Context, id, instance string, remote Remote) (RemoteState, error) {
	logging.Trace(ctx, nil, "read remote state", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return RemoteState{}, err
	}
	// #nosec G304 -- a fixed name under a validated scenario directory.
	data, err := os.ReadFile(filepath.Join(dir, gitRemoteStateRel))
	if errors.Is(err, fs.ErrNotExist) {
		return RemoteState{}, nil
	}
	if err != nil {
		return RemoteState{}, fmt.Errorf("read remote state of scenario %q: %w", id, err)
	}
	var st RemoteState
	if err := json.Unmarshal(data, &st); err != nil || st.Format != remoteStateFormat {
		return RemoteState{}, fmt.Errorf("scenario %q: malformed remote state: %w", id, ErrRecoveryNeeded)
	}
	if st.Instance != instance || st.BaseID != remote.Base.ID || st.PublicationID != remote.Publication.ID {
		return RemoteState{}, nil
	}
	return st, nil
}

// WriteRemoteState atomically replaces scenario id's remote state with st,
// stamped with instance and remote. The git/ area must exist.
func (r *Repository) WriteRemoteState(ctx context.Context, id, instance string, remote Remote, st RemoteState) error {
	logging.Trace(ctx, nil, "write remote state", "scenario_id", id)
	gitDir, err := r.gitDir(id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(gitDir); err != nil {
		return fmt.Errorf("scenario %q: %w", id, ErrNotLinked)
	}
	return writeRemoteStateTo(gitDir, instance, remote, st)
}

// writeRemoteStateTo writes st, stamped, as gitDir's remote.json.
func writeRemoteStateTo(gitDir, instance string, remote Remote, st RemoteState) error {
	st.Format, st.Instance = remoteStateFormat, instance
	st.BaseID, st.PublicationID = remote.Base.ID, remote.Publication.ID
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode remote state: %w", err)
	}
	if err := writeFileAtomic(gitDir, filepath.Join(gitDir, filepath.Base(gitRemoteStateRel)), data); err != nil {
		return fmt.Errorf("write remote state: %w", err)
	}
	return nil
}

// Incoming is a marked directory under .heracles/git/incoming/ where one
// download from a remote lands before it is installed.
type Incoming struct {
	path string
}

// NewIncoming creates a download directory for linked scenario id.
func (r *Repository) NewIncoming(ctx context.Context, id string) (*Incoming, error) {
	logging.Trace(ctx, nil, "create incoming download", "scenario_id", id)
	gitDir, err := r.gitDir(id)
	if err != nil {
		return nil, err
	}
	if _, err := os.Stat(gitDir); err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, ErrNotLinked)
	}
	parent := filepath.Join(gitDir, filepath.Base(gitIncomingRel))
	if err := os.MkdirAll(parent, dirPerm); err != nil {
		return nil, fmt.Errorf("prepare download: %w", err)
	}
	path, err := os.MkdirTemp(parent, "fetch-")
	if err != nil {
		return nil, fmt.Errorf("prepare download: %w", err)
	}
	// #nosec G306 -- the marker holds only the directory's own name.
	if err := os.WriteFile(filepath.Join(path, stagingMarker), []byte(filepath.Base(path)), 0o600); err != nil {
		_ = os.RemoveAll(path)
		return nil, fmt.Errorf("prepare download: %w", err)
	}
	return &Incoming{path: path}, nil
}

// PackPath is where the downloaded packfile goes.
func (in *Incoming) PackPath() string { return filepath.Join(in.path, incomingPackName) }

// Discard removes the download directory.
func (in *Incoming) Discard() { _ = os.RemoveAll(in.path) }

// removeMarkedChildren removes every child of parent that carries a marker
// naming itself; anything else is left alone. A missing parent is fine.
func removeMarkedChildren(parent string) error {
	entries, err := os.ReadDir(parent)
	if errors.Is(err, fs.ErrNotExist) {
		return nil
	}
	if err != nil {
		return fmt.Errorf("read %s: %w", parent, err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		// #nosec G304 -- a fixed marker name under the scenario's own directory.
		marker, err := os.ReadFile(filepath.Join(parent, e.Name(), stagingMarker))
		if err == nil && string(marker) == e.Name() {
			if err := os.RemoveAll(filepath.Join(parent, e.Name())); err != nil {
				return fmt.Errorf("remove %s: %w", e.Name(), err)
			}
		}
	}
	return nil
}
