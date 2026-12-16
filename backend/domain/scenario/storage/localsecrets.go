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
	"path"
	"path/filepath"
	"slices"
	"strings"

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

// secretStore holds a scenario's secrets by the src-relative file that
// carries their placeholders, then by path within that file's model.
type secretStore map[string]map[string]string

// merge adds secrets to file's entries, replacing those with the same path.
func (s secretStore) merge(file string, secrets map[string]string) {
	if len(secrets) == 0 {
		return
	}
	if s[file] == nil {
		s[file] = map[string]string{}
	}
	maps.Copy(s[file], secrets)
}

// clone returns a copy of s that shares no map with it.
func (s secretStore) clone() secretStore {
	out := make(secretStore, len(s))
	for file, secrets := range s {
		out[file] = maps.Clone(secrets)
	}
	return out
}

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
	store := secretStore{}
	if err := json.Unmarshal(data, &store); err != nil {
		return nil, fmt.Errorf("decode %s: %w", secretsRel, err)
	}
	return store, nil
}

// writeSecretStore replaces the secrets stored for the scenario rooted at
// dir, atomically and readable by the owner alone, then drops the legacy
// model-key store they supersede; no secrets removes the file.
func writeSecretStore(dir string, store secretStore) error {
	maps.DeleteFunc(store, func(_ string, secrets map[string]string) bool { return len(secrets) == 0 })
	if len(store) == 0 {
		if err := removeLocal(dir, secretsRel); err != nil {
			return err
		}
		return removeLocal(dir, modelKeysRel)
	}
	data, err := json.Marshal(store)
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

// secretSource is the part of a scenario's source that can carry secrets:
// the descriptor and the scenario's own node types, by src-relative path.
type secretSource struct {
	files map[string][]byte
	// links are the type files that are symbolic links, which a seal cannot
	// rewrite.
	links map[string]bool
}

// typeFile is the src-relative path of the scenario's own node type id.
func typeFile(id string) string {
	return nodesRel + "/" + id + ".yaml"
}

// typeIDOf is the node type id of the src-relative type file f.
func typeIDOf(f string) string {
	return strings.TrimSuffix(path.Base(f), ".yaml")
}

// readSecretSource reads the descriptor and src/nodes/*.yaml under srcDir,
// following a symlinked type file as type resolution does.
func readSecretSource(srcDir string) (secretSource, error) {
	src := secretSource{files: map[string][]byte{}, links: map[string]bool{}}
	// #nosec G304 -- srcDir is a scenario's or a snapshot's src/.
	data, err := os.ReadFile(filepath.Join(srcDir, descriptorFile))
	if err != nil {
		return secretSource{}, fmt.Errorf("read %s: %w", descriptorFile, err)
	}
	src.files[descriptorFile] = data
	entries, err := os.ReadDir(filepath.Join(srcDir, nodesRel))
	if errors.Is(err, fs.ErrNotExist) {
		return src, nil
	}
	if err != nil {
		return secretSource{}, fmt.Errorf("read %s: %w", nodesRel, err)
	}
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || !scenario.ValidID(id) {
			continue
		}
		p := filepath.Join(srcDir, nodesRel, e.Name())
		if info, err := os.Stat(p); err != nil || !info.Mode().IsRegular() {
			continue
		}
		// #nosec G304 -- p is a type file directly under the source's nodes/.
		data, err := os.ReadFile(p)
		if err != nil {
			return secretSource{}, fmt.Errorf("read node type %q: %w", id, err)
		}
		src.files[typeFile(id)] = data
		src.links[typeFile(id)] = e.Type()&fs.ModeSymlink != 0
	}
	return src, nil
}

// clone returns a copy of src whose files it can change alone.
func (src secretSource) clone() secretSource {
	return secretSource{files: maps.Clone(src.files), links: src.links}
}

// typeFiles returns the paths of src's node type files, sorted.
func (src secretSource) typeFiles() []string {
	var files []string
	for f := range src.files {
		if f != descriptorFile {
			files = append(files, f)
		}
	}
	slices.Sort(files)
	return files
}

// changedFrom returns the files of src whose bytes differ from before's.
func (src secretSource) changedFrom(before secretSource) map[string][]byte {
	out := map[string][]byte{}
	for f, data := range src.files {
		if !bytes.Equal(data, before.files[f]) {
			out[f] = data
		}
	}
	return out
}

// loader resolves a node type from src's own types first, with store's
// values in place of their placeholders when store is set, then from the
// shared library.
func (r *Repository) loader(src secretSource, store secretStore) scenario.TypeLoader {
	return func(id string) ([]byte, bool, error) {
		f := typeFile(id)
		data, ok := src.files[f]
		if !ok {
			return r.readSharedTypeFile(id)
		}
		if store == nil {
			return data, true, nil
		}
		out, err := scenario.RevealType(data, id, store[f])
		return out, err == nil, err
	}
}

// seal takes every clear secret of src out into store, in place: the node
// types first, then the descriptor.
func (r *Repository) seal(id string, src secretSource, store secretStore, legacy modelKeys, keys schema.SecretConfigKeys) error {
	if err := sealTypes(src, store, keys); err != nil {
		return err
	}
	return r.sealDescriptor(id, src, store, legacy, keys)
}

// sealTypes takes the clear secrets of src's node types out into store, in
// place.
func sealTypes(src secretSource, store secretStore, keys schema.SecretConfigKeys) error {
	for _, f := range src.typeFiles() {
		sealed, secrets, err := scenario.SealType(src.files[f], typeIDOf(f), keys)
		if err != nil {
			return err
		}
		if len(secrets) > 0 && src.links[f] {
			return fmt.Errorf("node type %q holds secrets and is a symbolic link, which cannot be rewritten", typeIDOf(f))
		}
		src.files[f] = sealed
		store.merge(f, secrets)
	}
	return nil
}

// sealDescriptor takes the clear secrets of src's descriptor out into store,
// in place, after legacy keys filled the providers they name. A secret a
// node takes unchanged from its type stays with the type.
func (r *Repository) sealDescriptor(id string, src secretSource, store secretStore, legacy modelKeys, keys schema.SecretConfigKeys) error {
	d, err := scenario.DecodeDescriptor(src.files[descriptorFile])
	if err != nil {
		return err
	}
	load := r.loader(src, store)
	sc, err := d.Resolve(load)
	if err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	t := sc.Topology()
	legacy.fill(t.Nodes)
	sealed, secrets, err := sealTopology(t, load, keys)
	if err != nil || len(secrets) == 0 {
		return err
	}
	d.SetTopology(sealed, load)
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	src.files[descriptorFile] = out
	store.merge(descriptorFile, secrets)
	return nil
}

// sealTopology returns t with its secrets replaced by the placeholder, and
// the values it replaced by path. A secret equal to the one its node
// inherits from its type through load is left in place: the type carries it.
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

// inheritedSecrets returns, by topology path, the clear secrets the nodes
// of t carry from their types as load resolves them. t has resolved through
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

// reveal puts store's values in place of src's placeholders, in place.
func (r *Repository) reveal(id string, src secretSource, store secretStore) error {
	for _, f := range src.typeFiles() {
		out, err := scenario.RevealType(src.files[f], typeIDOf(f), store[f])
		if err != nil {
			return err
		}
		src.files[f] = out
	}
	d, err := scenario.DecodeDescriptor(src.files[descriptorFile])
	if err != nil {
		return err
	}
	load := r.loader(src, nil)
	sc, err := d.Resolve(load)
	if err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	t := sc.Topology()
	if schema.FillSecrets(&t, store[descriptorFile]) == 0 {
		return nil
	}
	d.SetTopology(t, load)
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	src.files[descriptorFile] = out
	return nil
}

// loadRevealed resolves and validates the scenario whose source is src,
// with store's and the legacy keys' values in place of their placeholders.
// A topology that took any stored value is validated again, as a save
// validates it.
func (r *Repository) loadRevealed(id string, src secretSource, store secretStore, legacy modelKeys) (*schema.Scenario, error) {
	d, err := scenario.DecodeDescriptor(src.files[descriptorFile])
	if err != nil {
		return nil, err
	}
	load := r.loader(src, store)
	sc, err := d.Resolve(load)
	if err != nil {
		return nil, err
	}
	// The topology shares sc's nodes, so filling it fills sc.
	t := sc.Topology()
	if legacy.fill(t.Nodes)+schema.FillSecrets(&t, store[descriptorFile]) == 0 {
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

// sealDir takes the clear secrets out of the source of the scenario rooted
// at dir into its store, rewriting only the files that held some.
func (r *Repository) sealDir(ctx context.Context, dir, id string) error {
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return err
	}
	src, err := readSecretSource(filepath.Join(dir, srcRel))
	if err != nil {
		return err
	}
	store, legacy, err := readSecrets(dir)
	if err != nil {
		return err
	}
	sealed := src.clone()
	if err := r.seal(id, sealed, store, legacy, keys); err != nil {
		return err
	}
	return writeSealed(dir, sealed.changedFrom(src), store)
}

// writeSealed writes store, then the source files sealing changed, so a
// placeholder never reaches the source before its value is stored.
func writeSealed(dir string, files map[string][]byte, store secretStore) error {
	if err := writeSecretStore(dir, store); err != nil {
		return err
	}
	for _, f := range slices.Sorted(maps.Keys(files)) {
		if err := writeSourceFile(dir, filepath.Join(dir, srcRel, filepath.FromSlash(f)), files[f]); err != nil {
			return err
		}
	}
	return nil
}

// publishedFiles returns the files of the source under srcDir, of the
// scenario rooted at dir, whose published bytes differ from the source's:
// sealed, or with every stored value in place when includeSecrets.
func (r *Repository) publishedFiles(ctx context.Context, srcDir, dir, id string, includeSecrets bool) (map[string][]byte, error) {
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return nil, err
	}
	src, err := readSecretSource(srcDir)
	if err != nil {
		return nil, err
	}
	store, legacy, err := readSecrets(dir)
	if err != nil {
		return nil, err
	}
	// Seal a copy first, so a source written before its secrets were
	// stored never leaves in clear.
	view := src.clone()
	if err := r.seal(id, view, store, legacy, keys); err != nil {
		return nil, err
	}
	if includeSecrets {
		if err := r.reveal(id, view, store); err != nil {
			return nil, err
		}
	}
	return view.changedFrom(src), nil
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
	return r.publishedFiles(ctx, filepath.Join(dir, srcRel), dir, id, includeSecrets)
}
