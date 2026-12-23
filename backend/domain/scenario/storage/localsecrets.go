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

// WithSecretKeys sets how the repository learns which protocol binding
// config keys are secrets; without it, binding configs hold none.
func WithSecretKeys(keys func(context.Context) (schema.SecretConfigKeys, error)) Option {
	return func(r *Repository) { r.keys = keys }
}

// secretKeys returns the protocol binding config keys that are secrets.
func (r *Repository) secretKeys(ctx context.Context) (schema.SecretConfigKeys, error) {
	if r.keys == nil {
		return nil, nil
	}
	keys, err := r.keys(ctx)
	if err != nil {
		return nil, fmt.Errorf("read the secret protocol config keys: %w", err)
	}
	return keys, nil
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
// dir, atomically and readable by the owner alone, then drops the legacy
// model-key store they supersede; no secrets removes the file.
func writeSecretStore(dir string, store secretStore) error {
	if len(store) == 0 {
		if err := removeLocal(dir, secretsRel); err != nil {
			return err
		}
		return removeLocal(dir, modelKeysRel)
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
	return removeLocal(dir, modelKeysRel)
}

// removeLocal removes the local metadata file rel of the scenario rooted at
// dir, if present.
func removeLocal(dir, rel string) error {
	if err := os.Remove(filepath.Join(dir, rel)); err != nil && !errors.Is(err, fs.ErrNotExist) {
		return fmt.Errorf("remove %s: %w", rel, err)
	}
	return nil
}

// readSource reads the descriptor of the source tree under root/src.
func readSource(root string) ([]byte, error) {
	// #nosec G304 -- root is a scenario's or a snapshot's directory.
	data, err := os.ReadFile(filepath.Join(root, descriptorRel))
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", descriptorFile, err)
	}
	return data, nil
}

// seal returns the descriptor data of scenario id with its clear secrets
// taken out into store, after legacy keys filled the providers they name;
// one that holds none is returned as it is. A value a node takes unchanged
// from its type is public and stays.
func seal(id string, data []byte, load scenario.TypeLoader, store secretStore, legacy modelKeys, keys schema.SecretConfigKeys) ([]byte, error) {
	d, err := scenario.DecodeDescriptor(data)
	if err != nil {
		return nil, err
	}
	sc, err := d.Resolve(load)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	t := sc.Topology()
	legacy.fill(t.Nodes)
	sealed, secrets, err := sealTopology(t, load, keys)
	if err != nil {
		return nil, err
	}
	if len(secrets) == 0 {
		return data, nil
	}
	maps.Copy(store, secrets)
	d.SetTopology(sealed, load)
	return d.Marshal()
}

// sealTopology returns t with its secrets replaced by the placeholder, and
// the values it replaced by path. A value equal to the one its node takes from
// its type through load is left in place: a type's values are public.
func sealTopology(t schema.Topology, load scenario.TypeLoader, keys schema.SecretConfigKeys) (schema.Topology, map[string]string, error) {
	sealed, secrets, err := schema.ExtractSecrets(t, keys)
	if err != nil {
		return t, nil, err
	}
	inherited, err := inheritedSecrets(t, load, keys)
	if err != nil {
		return t, nil, err
	}
	kept := map[string]string{}
	for p, value := range secrets {
		if from, ok := inherited[p]; ok && from == value {
			kept[p] = value
			delete(secrets, p)
		}
	}
	schema.FillSecrets(&sealed, kept)
	return sealed, secrets, nil
}

// inheritedSecrets returns, by topology path, the values the nodes of t take
// from their types as load resolves them. t has resolved through
// load, so a type that no longer loads changed in between and is an error.
func inheritedSecrets(t schema.Topology, load scenario.TypeLoader, keys schema.SecretConfigKeys) (map[string]string, error) {
	var base schema.Topology
	for _, n := range t.Nodes {
		data, found, err := load(n.Type)
		if err == nil && !found {
			err = fmt.Errorf("node %q references unknown type %q", n.Name, n.Type)
		}
		if err != nil {
			return nil, err
		}
		nt, err := scenario.DecodeType(data, n.Type, "")
		if err != nil {
			return nil, err
		}
		nt.Node.Name = n.Name
		base.Nodes = append(base.Nodes, nt.Node)
	}
	_, secrets, err := schema.ExtractSecrets(base, keys)
	return secrets, err
}

// reveal returns the descriptor data of scenario id with store's values in
// place of its placeholders.
func reveal(id string, data []byte, load scenario.TypeLoader, store secretStore) ([]byte, error) {
	d, err := scenario.DecodeDescriptor(data)
	if err != nil {
		return nil, err
	}
	sc, err := d.Resolve(load)
	if err != nil {
		return nil, fmt.Errorf("scenario %q: %w", id, err)
	}
	t := sc.Topology()
	if schema.FillSecrets(&t, store) == 0 {
		return data, nil
	}
	d.SetTopology(t, load)
	return d.Marshal()
}

// loadRevealed resolves and validates the scenario of descriptor data, with
// store's and the legacy keys' values in place of its placeholders. A
// topology that took any stored value is validated again, as a save
// validates it.
func loadRevealed(id string, data []byte, load scenario.TypeLoader, store secretStore, legacy modelKeys) (*schema.Scenario, error) {
	d, err := scenario.DecodeDescriptor(data)
	if err != nil {
		return nil, err
	}
	sc, err := d.Resolve(load)
	if err != nil {
		return nil, err
	}
	// The topology shares sc's nodes, so filling it fills sc.
	t := sc.Topology()
	if legacy.fill(t.Nodes)+schema.FillSecrets(&t, store) == 0 {
		return sc, nil
	}
	d.SetTopology(t, load)
	if _, err := d.Resolve(load); err != nil {
		return nil, fmt.Errorf("scenario %q with its stored secrets is invalid: %w", id, err)
	}
	return sc, nil
}

// readSecrets reads the secrets stored for the scenario rooted at dir, the
// legacy keys included.
func readSecrets(dir string) (secretStore, modelKeys, error) {
	store, err := readSecretStore(dir)
	if err != nil {
		return nil, nil, err
	}
	legacy, err := readModelKeys(dir)
	if err != nil {
		return nil, nil, err
	}
	return store, legacy, nil
}

// sealDir takes the clear secrets out of the descriptor of the scenario
// rooted at dir into its store, rewriting the descriptor only if it held some.
func (r *Repository) sealDir(ctx context.Context, dir, id string) error {
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return err
	}
	data, err := readSource(dir)
	if err != nil {
		return err
	}
	store, legacy, err := readSecrets(dir)
	if err != nil {
		return err
	}
	sealed, err := seal(id, data, r.typeLoader(dir), store, legacy, keys)
	if err != nil {
		return err
	}
	if bytes.Equal(sealed, data) {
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
	data, err := readSource(root)
	if err != nil {
		return nil, err
	}
	store, legacy, err := readSecrets(dir)
	if err != nil {
		return nil, err
	}
	// Sealed first, so a source written before its secrets were stored never
	// leaves in clear.
	load := r.typeLoader(root)
	published, err := seal(id, data, load, store, legacy, keys)
	if err == nil && includeSecrets {
		published, err = reveal(id, published, load, store)
	}
	if err != nil || bytes.Equal(published, data) {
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
