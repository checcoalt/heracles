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

// incomingPackName is the file a downloaded packfile is written to.
const incomingPackName = "incoming.pack"

// RemoteState is when a scenario's branches were last compared with GitHub's,
// stored in .heracles/git/remote.json.
type RemoteState struct {
	Format int `json:"format"`
	// VerifiedAt is when the last fetch succeeded.
	VerifiedAt time.Time `json:"verified_at,omitzero"`
	// FailedAt is when a later one failed, zero when none did.
	FailedAt time.Time `json:"failed_at,omitzero"`
}

// ReadRemoteState returns scenario id's remote state, or the zero state when
// none was recorded.
func (r *Repository) ReadRemoteState(ctx context.Context, id string) (RemoteState, error) {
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
	return st, nil
}

// WriteRemoteState atomically replaces scenario id's remote state with st. The
// git/ area must exist.
func (r *Repository) WriteRemoteState(ctx context.Context, id string, st RemoteState) error {
	logging.Trace(ctx, nil, "write remote state", "scenario_id", id)
	gitDir, err := r.gitDir(id)
	if err != nil {
		return err
	}
	return writeRemoteStateTo(gitDir, st)
}

// writeRemoteStateTo writes st as gitDir's remote.json.
func writeRemoteStateTo(gitDir string, st RemoteState) error {
	st.Format = remoteStateFormat
	data, err := json.MarshalIndent(st, "", "  ")
	if err != nil {
		return fmt.Errorf("encode remote state: %w", err)
	}
	if err := writeFileAtomic(gitDir, filepath.Join(gitDir, filepath.Base(gitRemoteStateRel)), data, filePerm); err != nil {
		return fmt.Errorf("write remote state: %w", err)
	}
	return nil
}

// NewFetchPack creates a directory in scenario id's local temporary area for the
// download of one fetch, and returns the path of its packfile and what removes
// both; recovery removes one left behind.
func (r *Repository) NewFetchPack(ctx context.Context, id string) (pack string, remove func(), err error) {
	logging.Trace(ctx, nil, "create fetch directory", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return "", nil, err
	}
	tmp, err := newLocalTmpDir(dir, "fetch-")
	if err != nil {
		return "", nil, err
	}
	return filepath.Join(tmp, incomingPackName), func() { _ = os.RemoveAll(tmp) }, nil
}
