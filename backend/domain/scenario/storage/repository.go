package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"syscall"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// descriptorRel is a scenario's descriptor path within its directory.
const descriptorRel = "src/scenario.yaml"

// nodesRel is the directory under src/ holding a scenario's own node types;
// localNodesRel is its scenario-relative path, searched before the library.
const (
	nodesRel      = "nodes"
	localNodesRel = srcRel + "/" + nodesRel
)

// Repository owns the on-disk scenarios root and node-type library: it maps
// ids to directories, loads and writes descriptors, and resolves `type:`
// references local-first against the shared library.
type Repository struct {
	root               string
	nodeTypesDir       string
	customNodeTypesDir string
	// keys names the protocol binding config keys that are secrets.
	keys func(context.Context) (schema.SecretConfigKeys, error)
}

// NewRepository returns a Repository over the scenarios root, the read-only
// built-in node-type catalog (one level of category subfolders) and the flat,
// writable directory of user-authored types, configured by opts.
func NewRepository(root, nodeTypesDir, customNodeTypesDir string, opts ...Option) *Repository {
	r := &Repository{root: root, nodeTypesDir: nodeTypesDir, customNodeTypesDir: customNodeTypesDir}
	for _, opt := range opts {
		opt(r)
	}
	return r
}

// IDs returns the identifiers of every scenario under the root, each immediate
// subdirectory that holds a descriptor, other than a Create or Import staging
// directory, sorted for a stable listing.
func (r *Repository) IDs(ctx context.Context) ([]string, error) {
	logging.Trace(ctx, nil, "list scenario ids", "root", r.root)
	entries, err := os.ReadDir(r.root)
	if err != nil {
		return nil, fmt.Errorf("read scenarios root %q: %w", r.root, err)
	}
	var ids []string
	for _, e := range entries {
		// Skip files and Create/Import staging directories.
		if !e.IsDir() || r.isOwnedStaging(e.Name()) {
			continue
		}
		if _, err := os.Stat(filepath.Join(r.root, e.Name(), descriptorRel)); err == nil {
			ids = append(ids, e.Name())
		}
	}
	sort.Strings(ids)
	return ids, nil
}

// ErrInvalidID is returned when a scenario id fails scenario.ValidID.
var ErrInvalidID = errors.New("invalid scenario id")

// Dir returns scenario id's absolute directory, or an error for an invalid id.
func (r *Repository) Dir(id string) (string, error) {
	if !scenario.ValidID(id) {
		return "", fmt.Errorf("%w %q", ErrInvalidID, id)
	}
	return filepath.Abs(filepath.Join(r.root, id))
}

// SrcDir returns scenario id's live source directory, the src/ edits land in
// (a deploy reads a snapshot of it instead).
func (r *Repository) SrcDir(id string) (string, error) {
	dir, err := r.Dir(id)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, srcRel), nil
}

// Delete removes scenario id's directory entirely, refusing an id that does
// not name an existing scenario.
func (r *Repository) Delete(ctx context.Context, id string) error {
	logging.Trace(ctx, nil, "delete scenario", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	if _, err := os.Stat(filepath.Join(dir, descriptorRel)); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	if err := os.RemoveAll(dir); err != nil {
		return fmt.Errorf("delete scenario %q: %w", id, err)
	}
	return nil
}

// Create makes a new scenario id with the given name, description and icon
// and a fresh instance identity, atomically through a staging directory.
// With template empty the scenario is empty; otherwise it starts as a copy
// of the source of the scenario directory template (a tutorial template),
// which it no longer depends on afterwards. It returns ErrExists when id is
// taken.
func (r *Repository) Create(ctx context.Context, id, name, description, icon, template string) error {
	logging.Trace(ctx, nil, "create scenario", "scenario_id", id, "template", template)
	if err := r.CheckImportTarget(ctx, id); err != nil {
		return err
	}
	st, err := r.newStaging(createStagingPrefix, id)
	if err != nil {
		return fmt.Errorf("prepare scenario %q: %w", id, err)
	}
	defer st.discard()
	tmp := st.path

	// Start from the template's source, or from an empty descriptor.
	d := scenario.NewDescriptor(id, name, description, icon)
	if template == "" {
		if err := os.Mkdir(filepath.Join(tmp, srcRel), dirPerm); err != nil {
			return fmt.Errorf("prepare scenario %q: %w", id, err)
		}
	} else {
		if err := copySource(filepath.Join(template, srcRel), filepath.Join(tmp, srcRel)); err != nil {
			return fmt.Errorf("scenario %q from template: %w", id, err)
		}
		if d, err = readDescriptor(tmp, id); err != nil {
			return fmt.Errorf("scenario %q from template: %w", id, err)
		}
		d.SetIdentity(id, name, description, icon)
	}

	// Validate as a load will read it back, then publish with an identity.
	if _, err := d.Resolve(r.typeLoader(tmp)); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	// #nosec G306 -- a scenario's source is non-secret and kept world-readable.
	if err := os.WriteFile(filepath.Join(tmp, descriptorRel), out, filePerm); err != nil {
		return fmt.Errorf("write scenario %q: %w", id, err)
	}
	if _, err := writeInstance(tmp, false); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	if err := r.sealDir(ctx, tmp, id); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	return st.publish(ctx, r, id)
}

// copySource copies the source tree src into dst, which must not exist. It
// reads through an os.Root, so nothing outside src is ever reached, and
// refuses anything but regular files and directories, so a template can
// never carry a symlink into a scenario.
func copySource(src, dst string) error {
	root, err := os.OpenRoot(src)
	if err != nil {
		return err
	}
	defer func() { _ = root.Close() }()
	return fs.WalkDir(root.FS(), ".", func(rel string, e fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		target := filepath.Join(dst, filepath.FromSlash(rel))
		switch {
		case e.IsDir():
			return os.Mkdir(target, dirPerm)
		case e.Type().IsRegular():
			data, err := root.ReadFile(rel)
			if err != nil {
				return err
			}
			// #nosec G306 G703 -- target is a path inside src rebased under the staging directory, and a scenario's source is non-secret and kept world-readable.
			return os.WriteFile(target, data, filePerm)
		default:
			return fmt.Errorf("%q is not a regular file or directory", rel)
		}
	})
}

// SaveTopology replaces scenario id's topology, keeping its id, name,
// description and icon, and writes the descriptor atomically once it
// validates through type resolution. Nodes from a library type are written
// as their reference plus the fields they override; layout entries of absent
// nodes are dropped. Every secret but a provider key marked export_key goes
// to the scenario's local metadata, the descriptor holding
// schema.RedactedSecret in its place, unless the node takes it unchanged
// from its type. Deploy readiness is not required.
func (r *Repository) SaveTopology(ctx context.Context, id string, t schema.Topology) error {
	logging.Trace(ctx, nil, "save topology", "scenario_id", id, "nodes", len(t.Nodes))
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return err
	}
	d, load, store, err := r.mergedTopology(dir, id, t)
	if err != nil {
		return err
	}
	// Validated with the real values, written without them.
	sealed, secrets, err := sealTopology(t, load, keys)
	if err != nil {
		return err
	}
	store[descriptorFile] = secrets
	d.SetTopology(sealed, load)
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	return writeSealed(dir, map[string][]byte{descriptorFile: out}, store)
}

// mergedTopology overlays t on the descriptor of scenario id, rooted at
// dir, and validates the result as a load will read it back. It returns the
// descriptor, the type loader with the stored secrets, and the store.
func (r *Repository) mergedTopology(dir, id string, t schema.Topology) (*scenario.Descriptor, scenario.TypeLoader, secretStore, error) {
	src, err := readSecretSource(filepath.Join(dir, srcRel))
	if err != nil {
		return nil, nil, nil, fmt.Errorf("read scenario %q: %w", id, err)
	}
	store, err := readSecretStore(dir)
	if err != nil {
		return nil, nil, nil, err
	}
	d, err := scenario.DecodeDescriptor(src.files[descriptorFile])
	if err != nil {
		return nil, nil, nil, err
	}
	load := r.loader(src, store)
	d.SetTopology(t, load)
	if _, err := d.Resolve(load); err != nil {
		return nil, nil, nil, fmt.Errorf("topology for scenario %q is invalid: %w", id, err)
	}
	return d, load, store, nil
}

// readDescriptor decodes the descriptor of the scenario rooted at dir; id
// names it in errors.
func readDescriptor(dir, id string) (*scenario.Descriptor, error) {
	// #nosec G304 -- dir is a validated scenario directory or a staging dir.
	data, err := os.ReadFile(filepath.Join(dir, descriptorRel))
	if err != nil {
		return nil, fmt.Errorf("read scenario %q: %w", id, err)
	}
	return scenario.DecodeDescriptor(data)
}

// SaveMetadata validates and writes scenario id's description and icon,
// leaving everything else untouched, atomically. A descriptor still holding
// clear secrets is sealed on the way.
func (r *Repository) SaveMetadata(ctx context.Context, id, description, icon string) error {
	logging.Trace(ctx, nil, "save metadata", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	keys, err := r.secretKeys(ctx)
	if err != nil {
		return err
	}
	src, err := readSecretSource(filepath.Join(dir, srcRel))
	if err != nil {
		return fmt.Errorf("read scenario %q: %w", id, err)
	}
	store, legacy, err := readSecrets(dir)
	if err != nil {
		return err
	}
	d, err := scenario.DecodeDescriptor(src.files[descriptorFile])
	if err != nil {
		return err
	}
	d.SetMetadata(description, icon)
	if src.files[descriptorFile], err = d.Marshal(); err != nil {
		return err
	}
	if err := r.sealDescriptor(id, src, store, legacy, keys); err != nil {
		return fmt.Errorf("metadata for scenario %q is invalid: %w", id, err)
	}
	return writeSealed(dir, map[string][]byte{descriptorFile: src.files[descriptorFile]}, store)
}

// writeSourceFile atomically writes data to path under scenarioDir's src/,
// staging it in the local metadata area and creating missing parents, all
// resolved inside src/.
func writeSourceFile(scenarioDir, path string, data []byte) error {
	rel, err := srcRelativeOf(filepath.Join(scenarioDir, srcRel), path)
	if err != nil {
		return err
	}
	root, err := openSrcRoot(scenarioDir)
	if err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	defer func() { _ = root.Close() }()
	tmpDir, err := ensureLocalTmp(scenarioDir)
	if err != nil {
		return err
	}
	tmpName, err := stageFile(tmpDir, filepath.Base(path), data)
	if err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := publishStaged(root, tmpName, rel); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

// writeFileAtomic stages data in a new file under tmpDir, on path's
// filesystem, and renames it onto path, whose directory must exist.
func writeFileAtomic(tmpDir, path string, data []byte) error {
	tmpName, err := stageFile(tmpDir, filepath.Base(path), data)
	if err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

// stageFile writes data to a new world-readable temporary file in dir,
// named after base, and returns its path.
func stageFile(dir, base string, data []byte) (string, error) {
	return stageReader(dir, base, bytes.NewReader(data), int64(len(data)))
}

// errTooLarge reports staged content over its limit.
var errTooLarge = errors.New("content exceeds its limit")

// stageReader copies at most maxBytes of src to a new world-readable
// temporary file in dir, named after base, and returns its path; more
// content is errTooLarge and leaves no file.
func stageReader(dir, base string, src io.Reader, maxBytes int64) (string, error) {
	tmp, err := os.CreateTemp(dir, ".tmp-"+base+"-")
	if err != nil {
		return "", err
	}
	// Copy one byte past the limit to detect oversize content.
	tmpName := tmp.Name()
	committed := false
	defer func() {
		if !committed {
			_ = os.Remove(tmpName)
		}
	}()
	n, err := io.Copy(tmp, io.LimitReader(src, maxBytes+1))
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	switch {
	case err != nil:
		return "", err
	case n > maxBytes:
		return "", errTooLarge
	}
	// #nosec G302 -- a scenario's source is non-secret and kept world-readable.
	if err := os.Chmod(tmpName, filePerm); err != nil {
		return "", err
	}
	committed = true
	return tmpName, nil
}

// Load reads scenario id's descriptor, resolves each node's `type:` reference
// (local-first: the scenario's own src/nodes/ before the shared library),
// validates the result and puts back the secrets kept out of the source. A
// secret this host does not hold stays schema.RedactedSecret.
func (r *Repository) Load(ctx context.Context, id string) (*schema.Scenario, error) {
	logging.Trace(ctx, nil, "load scenario", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	return r.loadWithSecrets(filepath.Join(dir, srcRel), dir, id)
}

// loadWithSecrets loads the source under srcDir with the secrets the
// scenario rooted at dir stores.
func (r *Repository) loadWithSecrets(srcDir, dir, id string) (*schema.Scenario, error) {
	src, err := readSecretSource(srcDir)
	if err != nil {
		return nil, fmt.Errorf("read scenario %q: %w", id, err)
	}
	store, legacy, err := readSecrets(dir)
	if err != nil {
		return nil, err
	}
	return r.loadRevealed(id, src, store, legacy)
}

// loadDir decodes, resolves types for, and validates the scenario rooted at
// dir; id attributes errors only.
func (r *Repository) loadDir(dir, id string) (*schema.Scenario, error) {
	d, err := readDescriptor(dir, id)
	if err != nil {
		return nil, err
	}
	return d.Resolve(r.typeLoader(dir))
}

// PendingTypeIDs returns, in reference order, the ids of the shared node
// types scenario id references that are not yet in its own src/nodes/.
func (r *Repository) PendingTypeIDs(ctx context.Context, id string) ([]string, error) {
	logging.Trace(ctx, nil, "list pending types", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	d, err := readDescriptor(dir, id)
	if err != nil {
		return nil, err
	}
	deps, err := r.sharedDependencies(filepath.Join(dir, localNodesRel), d.TypeRefs())
	if err != nil {
		return nil, err
	}
	ids := make([]string, len(deps))
	for i, d := range deps {
		ids[i] = d.TypeID
	}
	return ids, nil
}

// LoadScenarioDir loads and validates the scenario rooted at dir outside
// the scenarios root -- a staging directory or a tutorial template --
// exactly as Load would; id attributes errors only.
func (r *Repository) LoadScenarioDir(ctx context.Context, dir, id string) (*schema.Scenario, error) {
	logging.Trace(ctx, nil, "load scenario directory", "scenario_id", id, "dir", dir)
	return r.loadDir(dir, id)
}

// pendingTypes returns the shared node types among typeIDs not already in
// localDir, each with its library content; a type found nowhere is an error.
func (r *Repository) pendingTypes(localDir string, typeIDs []string) ([]pendingType, error) {
	deps, err := r.sharedDependencies(localDir, typeIDs)
	if err != nil {
		return nil, err
	}
	pending := make([]pendingType, 0, len(deps))
	for _, d := range deps {
		if d.Path == "" {
			return nil, fmt.Errorf("node type %q not found in the shared library", d.TypeID)
		}
		content, _, err := r.readSharedType(d.Path, d.TypeID)
		if err != nil {
			return nil, err
		}
		pending = append(pending, pendingType{name: d.TypeID + ".yaml", content: content})
	}
	return pending, nil
}

// typeLoader returns a loader that finds a node type by id in the scenario's
// own src/nodes/, then in the shared library; a missing type is not found,
// not an error.
func (r *Repository) typeLoader(scenarioDir string) scenario.TypeLoader {
	localDir := filepath.Join(scenarioDir, localNodesRel)
	return func(id string) ([]byte, bool, error) {
		data, found, err := readTypeFile(localDir, id, false)
		if err != nil || found {
			return data, found, err
		}
		return r.readSharedTypeFile(id)
	}
}

// readSharedTypeFile reads the shared-library file id resolves to
// (findSharedTypeFile). A missing type is reported as not found, not an
// error.
func (r *Repository) readSharedTypeFile(id string) ([]byte, bool, error) {
	path, found, err := r.findSharedTypeFile(id)
	if err != nil || !found {
		return nil, false, err
	}
	return r.readSharedType(path, id)
}

// readSharedType reads the shared type file at path, which findSharedTypeFile
// resolved for id, carrying the category its library folder gives it
// (scenario.WithCategory): what resolves a node and what a materialization
// copies into a scenario's src/nodes/ are the same bytes.
func (r *Repository) readSharedType(path, id string) ([]byte, bool, error) {
	data, found, err := readFoundTypeFile(path, id)
	if err != nil {
		return nil, false, err
	}
	return scenario.WithCategory(data, r.sharedCategory(path)), found, nil
}

// sharedCategory is the category of the shared type file at path, as
// ListTypes names it: "custom" in the custom directory, the subfolder's name
// one level under the catalog, none directly under the catalog root.
func (r *Repository) sharedCategory(path string) string {
	dir := filepath.Dir(path)
	switch {
	case dir == filepath.Clean(r.customNodeTypesDir):
		return customCategory
	case filepath.Dir(dir) == filepath.Clean(r.nodeTypesDir):
		return filepath.Base(dir)
	default:
		return ""
	}
}

// findSharedTypeFile resolves id against the built-in catalog, then the
// custom directory; a missing type is not found, not an error.
func (r *Repository) findSharedTypeFile(id string) (string, bool, error) {
	path, found, err := findTypeFile(r.nodeTypesDir, id, true)
	if err != nil || found {
		return path, found, err
	}
	return findTypeFile(r.customNodeTypesDir, id, false)
}

// readTypeFile reads id's type file directly under dir, and, when recursive,
// falls back to searching one level of subfolders (findTypeFile). A missing
// file is reported as not found, not an error.
func readTypeFile(dir, id string, recursive bool) ([]byte, bool, error) {
	path, found, err := findTypeFile(dir, id, recursive)
	if err != nil || !found {
		return nil, false, err
	}
	return readFoundTypeFile(path, id)
}

// readFoundTypeFile reads a type file findTypeFile located.
func readFoundTypeFile(path, id string) ([]byte, bool, error) {
	// #nosec G304 -- path was resolved by findTypeFile under backend config with a validated id.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, false, fmt.Errorf("read node type %q: %w", id, err)
	}
	return data, true, nil
}

// findTypeFile locates id's regular type file directly under dir and, when
// recursive, one level of subfolders deep; a missing file, or a dir that is
// not a directory, is not an error.
func findTypeFile(dir, id string, recursive bool) (string, bool, error) {
	path := filepath.Join(dir, id+".yaml")
	info, err := os.Stat(path)
	if err == nil && info.Mode().IsRegular() {
		return path, true, nil
	}
	if err != nil && !missingFile(err) {
		return "", false, fmt.Errorf("stat node type %q: %w", id, err)
	}
	if !recursive {
		return "", false, nil
	}
	// Search each category subfolder.
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", false, nil
		}
		return "", false, fmt.Errorf("read node types dir %q: %w", dir, err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		path := filepath.Join(dir, e.Name(), id+".yaml")
		info, err := os.Stat(path)
		if err == nil && info.Mode().IsRegular() {
			return path, true, nil
		}
		if err != nil && !errors.Is(err, os.ErrNotExist) {
			return "", false, fmt.Errorf("stat node type %q: %w", id, err)
		}
	}
	return "", false, nil
}

// missingFile reports whether err means a path names no file: it does not
// exist, or one of its parents is not a directory.
func missingFile(err error) bool {
	return errors.Is(err, fs.ErrNotExist) || errors.Is(err, syscall.ENOTDIR)
}

// ListTypes returns every node type of the built-in catalog (category = its
// subfolder) and the custom directory (category "custom"), sorted by
// category then id. A non-empty scenarioID makes each type resolve from that
// scenario's own src/nodes/ first, as its loads do.
func (r *Repository) ListTypes(ctx context.Context, scenarioID string) ([]schema.NodeType, error) {
	logging.Trace(ctx, nil, "list node types", "scenario_id", scenarioID)
	localDir, err := r.localTypesDir(scenarioID)
	if err != nil {
		return nil, err
	}

	entries, err := os.ReadDir(r.nodeTypesDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read node types dir %q: %w", r.nodeTypesDir, err)
	}

	// Walk the catalog root and its category subfolders; a "custom"
	// subfolder is skipped, the custom directory is listed below.
	var types []schema.NodeType
	for _, e := range entries {
		if e.IsDir() {
			if e.Name() == customCategory {
				continue
			}
			sub, err := r.listTypesIn(filepath.Join(r.nodeTypesDir, e.Name()), e.Name(), localDir)
			if err != nil {
				return nil, err
			}
			types = append(types, sub...)
			continue
		}
		nt, ok, err := r.decodeTypeFileLocalFirst(localDir, r.nodeTypesDir, e.Name(), "")
		if err != nil {
			return nil, err
		}
		if ok {
			types = append(types, nt)
		}
	}

	custom, err := r.listTypesIn(r.customNodeTypesDir, customCategory, localDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, err
	}
	types = append(types, custom...)

	sort.Slice(types, func(i, j int) bool {
		if types[i].Category != types[j].Category {
			return types[i].Category < types[j].Category
		}
		return types[i].ID < types[j].ID
	})
	return types, nil
}

// localTypesDir resolves scenarioID to its own src/nodes/ directory (the
// same path typeLoader checks first), or "" when scenarioID is empty.
func (r *Repository) localTypesDir(scenarioID string) (string, error) {
	if scenarioID == "" {
		return "", nil
	}
	dir, err := r.Dir(scenarioID)
	if err != nil {
		return "", err
	}
	return filepath.Join(dir, localNodesRel), nil
}

// listTypesIn returns every node type directly under dir, tagged with
// category, checking localDir first per id when set.
func (r *Repository) listTypesIn(dir, category, localDir string) ([]schema.NodeType, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read node types dir %q: %w", dir, err)
	}
	var types []schema.NodeType
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		nt, ok, err := r.decodeTypeFileLocalFirst(localDir, dir, e.Name(), category)
		if err != nil {
			return nil, err
		}
		if ok {
			types = append(types, nt)
		}
	}
	return types, nil
}

// customCategory labels the user-authored types of customNodeTypesDir.
const customCategory = "custom"

// ErrTypeExists is returned by CreateType when the id already names a type
// anywhere in the shared library.
var ErrTypeExists = errors.New("node type already exists")

// ErrTypeNotFound is returned by UpdateType and DeleteType when the id does
// not name a user-authored type, framework types included.
var ErrTypeNotFound = errors.New("node type not found")

// ErrTypeRevisionRequired is returned by UpdateType when the caller names no
// expected revision.
var ErrTypeRevisionRequired = errors.New("an expected node type revision is required")

// ErrTypeStale is returned by UpdateType when the type changed since the
// caller read the expected revision.
var ErrTypeStale = errors.New("node type changed since the given revision")

// typeRevision is the revision of a type file holding data: a digest of its
// content, so any change to the file, through the API or on disk, moves it.
func typeRevision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:revisionHexLen]
}

// CreateType validates body as a node-type definition and writes it verbatim
// and atomically as <customNodeTypesDir>/<id>.yaml. It returns ErrTypeExists
// when any library type already has the id.
func (r *Repository) CreateType(ctx context.Context, id string, body []byte) error {
	logging.Trace(ctx, nil, "create node type", "type_id", id)
	if err := scenario.ValidateTypeBody(id, body); err != nil {
		return err
	}
	if _, found, err := r.readSharedTypeFile(id); err != nil {
		return err
	} else if found {
		return fmt.Errorf("node type %q: %w", id, ErrTypeExists)
	}
	if err := os.MkdirAll(r.customNodeTypesDir, dirPerm); err != nil {
		return fmt.Errorf("prepare node types dir %q: %w", r.customNodeTypesDir, err)
	}
	return writeFileAtomic(r.customNodeTypesDir, filepath.Join(r.customNodeTypesDir, id+".yaml"), body)
}

// UpdateType validates body and atomically replaces the user-authored type
// id when expectedRevision is current (ErrTypeRevisionRequired, ErrTypeStale
// otherwise), returning the new revision. The caller serializes writes.
func (r *Repository) UpdateType(ctx context.Context, id, expectedRevision string, body []byte) (string, error) {
	logging.Trace(ctx, nil, "update node type", "type_id", id)
	if err := scenario.ValidateTypeBody(id, body); err != nil {
		return "", err
	}
	path, current, err := r.currentCustomType(id, expectedRevision)
	if err != nil {
		return "", err
	}
	if body, err = scenario.KeepCatalog(current, body); err != nil {
		return "", err
	}
	if err := writeFileAtomic(filepath.Dir(path), path, body); err != nil {
		return "", err
	}
	return typeRevision(body), nil
}

// RenderType returns the bytes CreateType or UpdateType would write for
// body as type id, and writes nothing: body validated as they validate it
// and, when id names a user-authored type, carrying that type's package
// catalog as UpdateType keeps it.
func (r *Repository) RenderType(ctx context.Context, id string, body []byte) ([]byte, error) {
	logging.Trace(ctx, nil, "render node type", "type_id", id)
	if err := scenario.ValidateTypeBody(id, body); err != nil {
		return nil, err
	}
	// #nosec G304 -- id passed the authored-type id rule, so the path stays in the custom directory.
	current, err := os.ReadFile(filepath.Join(r.customNodeTypesDir, id+".yaml"))
	if errors.Is(err, fs.ErrNotExist) {
		return body, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read node type %q: %w", id, err)
	}
	return scenario.KeepCatalog(current, body)
}

// DeleteType removes the user-authored type id from customNodeTypesDir when
// expectedRevision is current, without touching scenarios that reference it.
func (r *Repository) DeleteType(ctx context.Context, id, expectedRevision string) error {
	logging.Trace(ctx, nil, "delete node type", "type_id", id)
	if !scenario.ValidTypeID(id) {
		return fmt.Errorf("invalid node type id %q", id)
	}
	path, _, err := r.currentCustomType(id, expectedRevision)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("delete node type %q: %w", id, err)
	}
	return nil
}

// currentCustomType returns the path and content of the user-authored type
// id, provided expectedRevision names its current content.
func (r *Repository) currentCustomType(id, expectedRevision string) (string, []byte, error) {
	if expectedRevision == "" {
		return "", nil, ErrTypeRevisionRequired
	}
	path, err := r.customTypePath(id)
	if err != nil {
		return "", nil, err
	}
	current, _, err := readFoundTypeFile(path, id)
	if err != nil {
		return "", nil, err
	}
	if typeRevision(current) != expectedRevision {
		return "", nil, fmt.Errorf("node type %q: %w", id, ErrTypeStale)
	}
	return path, current, nil
}

// customTypePath resolves id to its existing file under customNodeTypesDir,
// or ErrTypeNotFound.
func (r *Repository) customTypePath(id string) (string, error) {
	path := filepath.Join(r.customNodeTypesDir, id+".yaml")
	if _, err := os.Stat(path); err != nil {
		if errors.Is(err, os.ErrNotExist) {
			return "", fmt.Errorf("node type %q: %w", id, ErrTypeNotFound)
		}
		return "", fmt.Errorf("stat node type %q: %w", id, err)
	}
	return path, nil
}

// decodeTypeFile decodes dir/name as a node type whose id is the file name;
// a non-.yaml file is skipped (false).
func decodeTypeFile(dir, name, category string) (schema.NodeType, bool, error) {
	if filepath.Ext(name) != ".yaml" {
		return schema.NodeType{}, false, nil
	}
	id := strings.TrimSuffix(name, ".yaml")
	if !scenario.ValidID(id) {
		return schema.NodeType{}, false, fmt.Errorf("invalid node type id %q", id)
	}
	// #nosec G304 -- dir is backend config and name is a validated directory entry.
	data, err := os.ReadFile(filepath.Join(dir, name))
	if err != nil {
		return schema.NodeType{}, false, fmt.Errorf("read node type %q: %w", id, err)
	}
	nt, err := decodeTypeBytes(data, id, category)
	return nt, true, err
}

// decodeTypeFileLocalFirst decodes name's type from localDir when set and
// present there, else from dir, mirroring typeLoader's precedence.
func (r *Repository) decodeTypeFileLocalFirst(localDir, dir, name, category string) (schema.NodeType, bool, error) {
	if filepath.Ext(name) != ".yaml" {
		return schema.NodeType{}, false, nil
	}
	id := strings.TrimSuffix(name, ".yaml")
	if localDir != "" {
		if !scenario.ValidID(id) {
			return schema.NodeType{}, false, fmt.Errorf("invalid node type id %q", id)
		}
		data, found, err := readTypeFile(localDir, id, false)
		if err != nil {
			return schema.NodeType{}, false, err
		}
		if found {
			nt, err := decodeTypeBytes(data, id, category)
			return nt, true, err
		}
	}
	return decodeTypeFile(dir, name, category)
}

// decodeTypeBytes decodes a type file as DecodeType does and stamps its
// revision.
func decodeTypeBytes(data []byte, id, category string) (schema.NodeType, error) {
	nt, err := scenario.DecodeType(data, id, category)
	nt.Revision = typeRevision(data)
	return nt, err
}
