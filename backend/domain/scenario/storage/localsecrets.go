package storage

import (
	"bytes"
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
	// #nosec G304 -- dir is a validated scenario directory.
	data, err := os.ReadFile(filepath.Join(dir, secretsRel))
	if errors.Is(err, fs.ErrNotExist) {
		return secretStore{}, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", secretsRel, err)
	}
	var held secretStore
	if err := json.Unmarshal(data, &held); err != nil {
		return nil, fmt.Errorf("decode %s: %w", secretsRel, err)
	}
	// A file holding null is one without secrets.
	store := secretStore{}
	maps.Copy(store, held)
	return store, nil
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
	data, err := json.Marshal(store)
	if err != nil {
		return fmt.Errorf("encode %s: %w", secretsRel, err)
	}
	tmpDir, err := ensureLocalTmp(dir)
	if err != nil {
		return err
	}
	return writeFileAtomic(tmpDir, filepath.Join(dir, secretsRel), data, secretPerm)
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
// the new values of the shared paths.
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
	if len(both) == len(store) {
		return nil
	}
	return writeSecretStore(dir, store)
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
