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
	"heracles/backend/schema"
)

// secretsRel holds the authored secrets kept out of the source: local
// metadata, never exported or versioned. The source carries
// schema.RedactedSecret in their place.
const secretsRel = localRel + "/secrets.json"

// descriptorFile is the descriptor's path within src/.
const descriptorFile = "scenario.yaml"

// Option configures a Repository.
type Option func(*Repository)

// WithProtocols sets how the repository reads the protocol library, whose
// descriptors say what a binding may hold and which settings are secrets;
// without it, bindings are not checked and hold none.
func WithProtocols(read func(context.Context) ([]schema.ProtocolType, error)) Option {
	return func(r *Repository) { r.protocols = read }
}

// Protocols returns the descriptors of the protocol library.
func (r *Repository) Protocols(ctx context.Context) ([]schema.ProtocolType, error) {
	if r.protocols == nil {
		return nil, nil
	}
	protocols, err := r.protocols(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the protocol library: %w", err)
	}
	return protocols, nil
}

// secretKeys returns the protocol binding config keys that are secrets.
func (r *Repository) secretKeys(ctx context.Context) (schema.SecretConfigKeys, error) {
	protocols, err := r.Protocols(ctx)
	if err != nil {
		return nil, err
	}
	return schema.SecretConfigKeysOf(protocols), nil
}

// secretStore holds a scenario's secrets by their path within its topology.
type secretStore map[string]string

// readSecretStore reads the secrets stored for the scenario rooted at dir;
// a scenario that never stored one has none.
func readSecretStore(dir string) (secretStore, error) {
	// #nosec G304 -- dir is a validated scenario directory.
	data, err := os.ReadFile(filepath.Join(dir, secretsRel))
	if errors.Is(err, fs.ErrNotExist) {
		return secretStore{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", secretsRel, err)
	}
	files := map[string]secretStore{}
	if err := json.Unmarshal(data, &files); err != nil {
		return nil, fmt.Errorf("decode %s: %w", secretsRel, err)
	}
	if store := files[descriptorFile]; store != nil {
		return store, nil
	}
	return secretStore{}, nil
}

// writeSecretStore replaces the secrets stored for the scenario rooted at
// dir, atomically and readable by the owner alone; no secrets removes the file.
func writeSecretStore(dir string, store secretStore) error {
	if len(store) == 0 {
		if err := os.Remove(filepath.Join(dir, secretsRel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
			return fmt.Errorf("remove %s: %w", secretsRel, err)
		}
		return nil
	}
	data, err := json.Marshal(map[string]secretStore{descriptorFile: store})
	if err != nil {
		return fmt.Errorf("encode %s: %w", secretsRel, err)
	}
	tmpDir, err := ensureLocalTmp(dir)
	if err != nil {
		return err
	}
	// CreateTemp opens the file 0600, so the secrets are never world-readable.
	tmp, err := os.CreateTemp(tmpDir, ".tmp-secrets-")
	if err != nil {
		return fmt.Errorf("write %s: %w", secretsRel, err)
	}
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Rename(tmp.Name(), filepath.Join(dir, secretsRel))
	}
	if err != nil {
		_ = os.Remove(tmp.Name())
		return fmt.Errorf("write %s: %w", secretsRel, err)
	}
	return nil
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
		return source{}, fmt.Errorf("read %s: %w", descriptorFile, err)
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

// seal returns the descriptor data of scenario id with its clear secrets
// taken out into store; one that holds none is returned as it is. A value a
// node takes from its type is public, so it is no secret of the node.
func seal(id string, src source, store secretStore, keys schema.SecretConfigKeys) ([]byte, error) {
	d, err := src.decode(id)
	if err != nil {
		return nil, err
	}
	sc, err := validate(id, d)
	if err != nil {
		return nil, err
	}
	t := sc.Topology
	t.Nodes = scenario.OwnFields(t.Nodes)
	sealed, secrets, err := schema.ExtractSecrets(t, keys)
	if err != nil || len(secrets) == 0 {
		return src.data, err
	}
	maps.Copy(store, secrets)
	d.SetTopology(sealed)
	return d.Marshal()
}

// reveal returns the descriptor data of scenario id with store's values in
// place of its placeholders, or as it is when store fills none.
func reveal(id string, src source, store secretStore) ([]byte, error) {
	d, err := src.decode(id)
	if err != nil || d.FillSecrets(store) == 0 {
		return src.data, err
	}
	return d.Marshal()
}

// sealDir takes the clear secrets out of the descriptor of the scenario
// rooted at dir into its store, rewriting the descriptor only if it held some.
func (r *Repository) sealDir(ctx context.Context, dir, id string) error {
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return err
	}
	src, err := readSource(dir)
	if err != nil {
		return err
	}
	store, err := readSecretStore(dir)
	if err != nil {
		return err
	}
	sealed, err := seal(id, src, store, keys)
	if err != nil {
		return err
	}
	if bytes.Equal(sealed, src.data) {
		return writeSecretStore(dir, store)
	}
	return writeSealed(dir, sealed, store)
}

// writeSealed writes store, then the sealed descriptor, so a placeholder
// never reaches the source before its value is stored.
func writeSealed(dir string, descriptor []byte, store secretStore) error {
	if err := writeSecretStore(dir, store); err != nil {
		return err
	}
	return writeSourceFile(dir, filepath.Join(dir, descriptorRel), descriptor)
}

// publishedFiles returns the files of the source under root/src, of the
// scenario rooted at dir, whose published bytes differ from the source's: the
// descriptor, sealed, or with every stored value in place when includeSecrets.
func (r *Repository) publishedFiles(ctx context.Context, root, dir, id string, includeSecrets bool) (map[string][]byte, error) {
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return nil, err
	}
	src, err := readSource(root)
	if err != nil {
		return nil, err
	}
	store, err := readSecretStore(dir)
	if err != nil {
		return nil, err
	}
	// Sealed first, so a source written before its secrets were stored never
	// leaves in clear.
	published, err := seal(id, src, store, keys)
	if err == nil && includeSecrets {
		published, err = reveal(id, source{data: published, types: src.types}, store)
	}
	if err != nil || bytes.Equal(published, src.data) {
		return nil, err
	}
	return map[string][]byte{descriptorFile: published}, nil
}

// PublishedFiles returns, by src-relative path, the files of scenario id's
// source that a commit records with other bytes than the working copy's:
// sealed, so no clear secret leaves, or, when includeSecrets, carrying every
// stored value. It writes nothing; the caller holds the scenario's lock.
func (r *Repository) PublishedFiles(ctx context.Context, id string, includeSecrets bool) (map[string][]byte, error) {
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	return r.publishedFiles(ctx, dir, dir, id, includeSecrets)
}
