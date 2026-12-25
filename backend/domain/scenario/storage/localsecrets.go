package storage

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"maps"
	"os"
	"path/filepath"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// secretsRel holds the authored secrets kept out of the source: local
// metadata, never exported or versioned. The source carries
// schema.RedactedSecret in their place.
const secretsRel = localRel + "/secrets.json"

// branchSecretsRel holds the secrets of a linked scenario's other branches, by
// branch: secretsRel has those of the one checked out.
const branchSecretsRel = gitRel + "/branch-secrets.json"

// Protocols returns the descriptors of the protocol library.
func (r *Repository) Protocols() []schema.ProtocolType {
	return r.protocols
}

// secretPerm lets the owner alone read the secrets.
const secretPerm = 0o600

// secretStore holds a scenario's secrets by their path within its topology.
type secretStore map[string]string

// readSecretStore reads the secrets stored for the scenario rooted at dir;
// a scenario that never stored one has none.
func readSecretStore(dir string) (secretStore, error) {
	return readSecrets[secretStore](dir, secretsRel)
}

// readSecrets reads the file of secrets at rel of the scenario rooted at dir,
// an empty map when there is none.
func readSecrets[M ~map[string]V, V any](dir, rel string) (M, error) {
	held := M{}
	// #nosec G304 -- a fixed name under a validated scenario directory.
	data, err := os.ReadFile(filepath.Join(dir, rel))
	if errors.Is(err, fs.ErrNotExist) {
		return held, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", rel, err)
	}
	if err := json.Unmarshal(data, &held); err != nil {
		return nil, fmt.Errorf("decode %s: %w", rel, err)
	}
	// A file holding null is one without secrets.
	if held == nil {
		held = M{}
	}
	return held, nil
}

// writeSecretStore replaces the secrets stored for the scenario rooted at
// dir; no secrets removes the file.
func writeSecretStore(dir string, store secretStore) error {
	if len(store) == 0 {
		if err := os.Remove(filepath.Join(dir, secretsRel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", secretsRel, err)
		}
		return nil
	}
	return writeSecrets(dir, secretsRel, store)
}

// writeSecrets writes secrets as the file at rel of the scenario rooted at dir,
// atomically and readable by the owner alone.
func writeSecrets(dir, rel string, secrets any) error {
	data, err := json.Marshal(secrets)
	if err != nil {
		return fmt.Errorf("encode %s: %w", rel, err)
	}
	tmpDir, err := ensureLocalTmp(dir)
	if err != nil {
		return err
	}
	return writeFileAtomic(tmpDir, filepath.Join(dir, rel), data, secretPerm)
}

// KeepBranchSecrets puts a copy of scenario id's secrets aside for branch,
// which is about to be left with its sources in place. The caller holds the
// scenario lock.
func (r *Repository) KeepBranchSecrets(ctx context.Context, id, branch string) error {
	logging.Trace(ctx, nil, "keep branch secrets", "scenario_id", id, "branch", branch)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return err
	}
	_, others, err := leaveBranch(dir, branch)
	if err != nil {
		return err
	}
	return writeSecrets(dir, branchSecretsRel, others)
}

// leaveBranch returns the secrets of the scenario rooted at dir, and those of
// its branches once it leaves branch, which owns the first.
func leaveBranch(dir, branch string) (current secretStore, others map[string]secretStore, err error) {
	if current, err = readSecretStore(dir); err != nil {
		return nil, nil, err
	}
	if others, err = readSecrets[map[string]secretStore](dir, branchSecretsRel); err != nil {
		return nil, nil, err
	}
	others[branch] = current
	return current, others, nil
}

// source is a scenario's source as read: its descriptor file and the node
// types its nodes take their defaults from.
type source struct {
	data  []byte
	types scenario.Types
}

// readSource reads the source tree under root/src.
func readSource(root string) (source, error) {
	// #nosec G304 -- root is a scenario's or a snapshot's directory.
	data, err := os.ReadFile(filepath.Join(root, descriptorRel))
	if err != nil {
		return source{}, fmt.Errorf("read %s: %w", DescriptorFile, err)
	}
	types, err := readTypes(root)
	if err != nil {
		return source{}, err
	}
	return source{data: data, types: types}, nil
}

// decode decodes scenario id's descriptor; one that does not decode is
// ErrInvalidSource.
func (s source) decode(id string) (*scenario.Descriptor, error) {
	d, err := scenario.DecodeDescriptor(s.data, s.types)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w: %w", id, ErrInvalidSource, err)
	}
	return d, nil
}

// validate returns the scenario d, scenario id's descriptor, holds; one that
// does not validate is ErrInvalidSource.
func validate(id string, d *scenario.Descriptor) (*schema.Scenario, error) {
	sc, err := d.Scenario()
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w: %w", id, ErrInvalidSource, err)
	}
	return sc, nil
}

// seal returns the descriptor data of scenario id, which must be valid, with its
// clear secrets taken out into store; one that holds none is returned as it is.
func seal(id string, src source, store secretStore, keys schema.SecretConfigKeys) ([]byte, error) {
	d, err := src.decode(id)
	if err != nil {
		return nil, err
	}
	if _, err := validate(id, d); err != nil {
		return nil, err
	}
	secrets := d.ExtractSecrets(keys)
	if len(secrets) == 0 {
		return src.data, nil
	}
	maps.Copy(store, secrets)
	return d.Marshal()
}

// reveal returns the descriptor data of scenario id, which must be valid, with
// store's values in place of its placeholders, or as it is when store fills none.
func reveal(id string, src source, store secretStore) ([]byte, error) {
	d, err := src.decode(id)
	if err != nil {
		return nil, err
	}
	if _, err := validate(id, d); err != nil {
		return nil, err
	}
	if d.FillSecrets(store) == 0 {
		return src.data, nil
	}
	return d.Marshal()
}

// sealDir takes the clear secrets out of the descriptor of the scenario
// rooted at dir into its store, rewriting the descriptor only if it held some.
func (r *Repository) sealDir(dir, id string) error {
	src, err := readSource(dir)
	if err != nil {
		return err
	}
	store, err := readSecretStore(dir)
	if err != nil {
		return err
	}
	sealed, err := seal(id, src, store, schema.SecretConfigKeysOf(r.protocols))
	if err != nil {
		return err
	}
	if bytes.Equal(sealed, src.data) {
		return writeSecretStore(dir, store)
	}
	return writeSealed(dir, sealed, store)
}

// writeSealed writes the sealed descriptor of the scenario rooted at dir and
// store, its secrets. Until the new descriptor is in place the file holds the
// secrets of both, the new value where they share a path; a descriptor that
// cannot be written gets the file back as it was read. A process killed in
// between, or a file that cannot be put back, leaves the old descriptor with
// the new values of the shared paths. A linked scenario keeps the values the
// new descriptor does not use: the commit of its branch can still name them.
func writeSealed(dir string, descriptor []byte, store secretStore) error {
	old, err := readSecretStore(dir)
	if err != nil {
		return err
	}
	both := maps.Clone(old)
	maps.Copy(both, store)
	if err := writeSecretStore(dir, both); err != nil {
		return err
	}
	if err := writeSourceFile(dir, DescriptorFile, descriptor); err != nil {
		return errors.Join(err, writeSecretStore(dir, old))
	}
	if _, err := os.Lstat(filepath.Join(dir, gitRel)); err == nil || len(both) == len(store) {
		return nil
	}
	return writeSecretStore(dir, store)
}

// SealSource takes the clear secrets out of scenario id's descriptor, as a
// save does. The caller holds the scenario's lock.
func (r *Repository) SealSource(ctx context.Context, id string) error {
	logging.Trace(ctx, nil, "seal source", "scenario_id", id)
	dir, err := r.existingScenarioDir(id)
	if err != nil {
		return err
	}
	return r.sealDir(dir, id)
}

// publishedFiles returns the files of the scenario rooted at dir whose published
// bytes differ from the source's: the descriptor, sealed, so a secret written in
// it by hand does not leave, or with every stored value in place when
// includeSecrets.
func (r *Repository) publishedFiles(dir, id string, includeSecrets bool) (map[string][]byte, error) {
	src, err := readSource(dir)
	if err != nil {
		return nil, err
	}
	var published []byte
	if includeSecrets {
		var store secretStore
		if store, err = readSecretStore(dir); err == nil {
			published, err = reveal(id, src, store)
		}
	} else {
		published, err = seal(id, src, secretStore{}, schema.SecretConfigKeysOf(r.protocols))
	}
	if err != nil || bytes.Equal(published, src.data) {
		return nil, err
	}
	return map[string][]byte{DescriptorFile: published}, nil
}

// PublishedFiles returns, by src-relative path, the files of scenario id's
// source that a commit records with other bytes than the working copy's:
// sealed, so no clear secret leaves, or, when includeSecrets, carrying every
// stored value. It writes nothing; the caller holds the scenario's lock.
func (r *Repository) PublishedFiles(id string, includeSecrets bool) (map[string][]byte, error) {
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	return r.publishedFiles(dir, id, includeSecrets)
}

// RecordedDescriptor returns scenario id's descriptor as its branch, whose last
// commit holds committed, records it: committed itself when that is the same
// descriptor, its secrets kept out or in clear with the values stored, else the
// descriptor sealed. One that is not valid is returned as it is.
func (r *Repository) RecordedDescriptor(id string, committed []byte) ([]byte, error) {
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	src, err := readSource(dir)
	if err != nil || bytes.Equal(src.data, committed) {
		return src.data, err
	}
	store, err := readSecretStore(dir)
	if err != nil {
		return nil, err
	}
	keys := schema.SecretConfigKeysOf(r.protocols)
	sealed, err := seal(id, src, store, keys)
	if errors.Is(err, ErrInvalidSource) {
		return src.data, nil
	}
	if err != nil {
		return nil, err
	}
	// The same descriptor once sealed, and every value it holds the one stored
	held := secretStore{}
	theirs, err := seal(id, source{data: committed, types: src.types}, held, keys)
	if err != nil || !bytes.Equal(theirs, sealed) {
		return sealed, nil //nolint:nilerr // a commit that does not decode is another descriptor
	}
	for path, value := range held {
		if store[path] != value {
			return sealed, nil
		}
	}
	return committed, nil
}
