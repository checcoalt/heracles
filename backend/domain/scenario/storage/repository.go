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

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// descriptorRel is a scenario's descriptor path within its directory.
const descriptorRel = "src/scenario.yaml"

// Repository owns the on-disk scenarios root and node-type library: it maps
// ids to directories, loads and writes descriptors, and lists and writes node
// types.
type Repository struct {
	root               string
	nodeTypesDir       string
	customNodeTypesDir string
	// protocols reads the protocol library.
	protocols func(context.Context) ([]schema.ProtocolType, error)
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
// subdirectory with a valid id for a name that holds a descriptor, other than
// a Create or Import staging directory, sorted for a stable listing.
func (r *Repository) IDs(ctx context.Context) ([]string, error) {
	logging.Trace(ctx, nil, "list scenario ids", "root", r.root)
	entries, err := os.ReadDir(r.root)
	if err != nil {
		return nil, fmt.Errorf("read scenarios root %q: %w", r.root, err)
	}
	var ids []string
	for _, e := range entries {
		if !e.IsDir() || !scenario.ValidID(e.Name()) || r.isOwnedStaging(e.Name()) {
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

// ErrScenarioNotFound is returned when a scenario's directory or descriptor
// does not exist.
var ErrScenarioNotFound = errors.New("scenario not found")

// ErrInvalidSource is returned when a scenario's source, as it is on disk,
// does not decode or validate.
var ErrInvalidSource = errors.New("source is not valid")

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
	if _, err := validate(id, d); err != nil {
		return err
	}
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	// #nosec G306 -- a scenario's source is non-secret and kept world-readable.
	if err := os.WriteFile(filepath.Join(tmp, descriptorRel), out, filePerm); err != nil {
		return fmt.Errorf("write scenario %q: %w", id, err)
	}
	if _, err := writeInstance(tmp); err != nil {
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
// validates and its bindings fit their protocols (scenario.CheckBindings), or
// refuses it with scenario.ErrInvalidContent. Layout entries of absent nodes
// are dropped. Every secret but a provider key marked export_key goes to the
// scenario's local metadata, the descriptor holding schema.RedactedSecret in its
// place. Deploy readiness is not required.
func (r *Repository) SaveTopology(ctx context.Context, id string, t schema.Topology) error {
	logging.Trace(ctx, nil, "save topology", "scenario_id", id, "nodes", len(t.Nodes))
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	protocols, err := r.Protocols(ctx)
	if err != nil {
		return err
	}
	d, err := readDescriptor(dir, id)
	if err != nil {
		return err
	}
	// Validated with the real values, written without them.
	d.SetTopology(t)
	_, err = d.Scenario()
	if err == nil {
		err = scenario.CheckBindings(t.Nodes, protocols)
	}
	if err != nil {
		return fmt.Errorf("topology for scenario %q: %w: %w", id, scenario.ErrInvalidContent, err)
	}
	t.Nodes = scenario.OwnFields(t.Nodes)
	sealed, secrets, err := schema.ExtractSecrets(t, schema.SecretConfigKeysOf(protocols))
	if err != nil {
		return err
	}
	d.SetTopology(sealed)
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	// The descriptor never names a type the source does not hold.
	types, err := d.TypeFiles()
	if err != nil {
		return err
	}
	if err := writeTypes(dir, types); err != nil {
		return err
	}
	if err := writeSealed(dir, out, secrets); err != nil {
		return err
	}
	return dropTypes(dir, d.Types())
}

// readDescriptor decodes the descriptor of the scenario rooted at dir; id
// names it in errors.
func readDescriptor(dir, id string) (*scenario.Descriptor, error) {
	src, err := readSource(dir)
	if err != nil {
		return nil, fmt.Errorf("read scenario %q: %w", id, err)
	}
	return src.decode(id)
}

// SaveMetadata writes scenario id's description and icon, leaving everything
// else untouched, atomically, provided its source is valid. A descriptor still
// holding clear secrets is sealed on the way.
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
	store, err := readSecretStore(dir)
	if err != nil {
		return err
	}
	d, err := readDescriptor(dir, id)
	if err != nil {
		return err
	}
	d.SetMetadata(description, icon)
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	if out, err = seal(id, source{data: out, types: d.Types()}, store, keys); err != nil {
		return err
	}
	return writeSealed(dir, out, store)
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
	tmpName, err := stageFile(tmpDir, data)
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
	tmpName, err := stageFile(tmpDir, data)
	if err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

// stageFile writes data to a new world-readable temporary file in dir and
// returns its path.
func stageFile(dir string, data []byte) (string, error) {
	return stageReader(dir, bytes.NewReader(data), int64(len(data)))
}

// errTooLarge reports staged content over its limit.
var errTooLarge = errors.New("content exceeds its limit")

// stageReader copies at most maxBytes of src to a new world-readable
// temporary file in dir and returns its path; more content is errTooLarge and
// leaves no file. The file's name owes nothing to its target's, which may be as
// long as the file system allows.
func stageReader(dir string, src io.Reader, maxBytes int64) (string, error) {
	tmp, err := os.CreateTemp(dir, ".tmp-")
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

// Load reads and validates scenario id's descriptor and puts back the secrets
// kept out of the source. A secret this host does not hold stays
// schema.RedactedSecret. A source that does not decode, or does not validate
// with its secrets in place, is ErrInvalidSource.
func (r *Repository) Load(ctx context.Context, id string) (*schema.Scenario, error) {
	logging.Trace(ctx, nil, "load scenario", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return nil, err
	}
	return r.loadWithSecrets(dir, dir, id)
}

// loadWithSecrets loads the source under root/src with the secrets the
// scenario rooted at dir stores.
func (r *Repository) loadWithSecrets(root, dir, id string) (*schema.Scenario, error) {
	store, err := readSecretStore(dir)
	if err != nil {
		return nil, err
	}
	return loadDir(root, id, store)
}

// LoadScenarioDir loads and validates the scenario rooted at dir outside
// the scenarios root -- a staging directory or a tutorial template --
// exactly as Load would; id attributes errors only.
func (r *Repository) LoadScenarioDir(ctx context.Context, dir, id string) (*schema.Scenario, error) {
	logging.Trace(ctx, nil, "load scenario directory", "scenario_id", id, "dir", dir)
	return loadDir(dir, id, nil)
}

// loadDir decodes the scenario rooted at dir, puts store's values in place of
// its placeholders and validates it; id attributes errors only.
func loadDir(dir, id string, store secretStore) (*schema.Scenario, error) {
	d, err := readDescriptor(dir, id)
	if err != nil {
		return nil, err
	}
	filled := d.FillSecrets(store)
	sc, err := validate(id, d)
	if err != nil && filled > 0 {
		return nil, fmt.Errorf("with its stored secrets, %w", err)
	}
	return sc, err
}

// readTypeFile reads the type file at path, id's.
func readTypeFile(path, id string) ([]byte, error) {
	// #nosec G304 -- path is under a configured library, with a validated id.
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, fmt.Errorf("read node type %q: %w", id, err)
	}
	return data, nil
}

// typeExists reports whether id names a type anywhere in the library: the
// catalog's root and category subfolders, or the custom directory.
func (r *Repository) typeExists(id string) (bool, error) {
	for _, at := range []struct{ dir, pattern string }{
		{r.nodeTypesDir, id + ".yaml"}, {r.nodeTypesDir, "*/" + id + ".yaml"}, {r.customNodeTypesDir, id + ".yaml"},
	} {
		found, err := fs.Glob(os.DirFS(at.dir), at.pattern)
		if err != nil || len(found) > 0 {
			return len(found) > 0, err
		}
	}
	return false, nil
}

// ListTypes returns every node type of the built-in catalog (category = its
// subfolder) and the custom directory (category "custom"), sorted by
// category then id. One whose file cannot be read has a LoadError.
func (r *Repository) ListTypes(ctx context.Context) ([]schema.NodeType, error) {
	logging.Trace(ctx, nil, "list node types")
	types, err := listTypesIn(r.nodeTypesDir, "")
	if err != nil {
		return nil, err
	}
	// The catalog's category subfolders; a "custom" one is skipped, the
	// custom directory is listed below.
	entries, err := os.ReadDir(r.nodeTypesDir)
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read node types dir %q: %w", r.nodeTypesDir, err)
	}
	for _, e := range entries {
		if !e.IsDir() || e.Name() == customCategory {
			continue
		}
		sub, err := listTypesIn(filepath.Join(r.nodeTypesDir, e.Name()), e.Name())
		if err != nil {
			return nil, err
		}
		types = append(types, sub...)
	}
	custom, err := listTypesIn(r.customNodeTypesDir, customCategory)
	if err != nil {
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

// listTypesIn returns every node type directly under dir, tagged with
// category; a missing directory holds none, and a file that cannot be read
// gives its type a LoadError, so it does not hide the others.
func listTypesIn(dir, category string) ([]schema.NodeType, error) {
	entries, err := os.ReadDir(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read node types dir %q: %w", dir, err)
	}
	var types []schema.NodeType
	for _, e := range entries {
		if e.IsDir() {
			continue
		}
		nt, ok, err := decodeTypeFile(dir, e.Name(), category)
		if err != nil {
			nt, ok = schema.NodeType{ID: strings.TrimSuffix(e.Name(), ".yaml"), Category: category, Revision: nt.Revision, LoadError: err.Error()}, true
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
// when any library type already has the id, scenario.ErrInvalidContent for a
// body or an id that is not valid.
func (r *Repository) CreateType(ctx context.Context, id string, body []byte) error {
	logging.Trace(ctx, nil, "create node type", "type_id", id)
	if err := scenario.ValidateTypeBody(id, body); err != nil {
		return err
	}
	if found, err := r.typeExists(id); err != nil {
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
	path, err := r.currentCustomType(id, expectedRevision)
	if err != nil {
		return "", err
	}
	if err := writeFileAtomic(filepath.Dir(path), path, body); err != nil {
		return "", err
	}
	return typeRevision(body), nil
}

// DeleteType removes the user-authored type id from customNodeTypesDir when
// expectedRevision is current, without touching scenarios that reference it.
func (r *Repository) DeleteType(ctx context.Context, id, expectedRevision string) error {
	logging.Trace(ctx, nil, "delete node type", "type_id", id)
	if !scenario.ValidTypeID(id) {
		return fmt.Errorf("%w: invalid node type id %q", scenario.ErrInvalidContent, id)
	}
	path, err := r.currentCustomType(id, expectedRevision)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("delete node type %q: %w", id, err)
	}
	return nil
}

// currentCustomType returns the path of the user-authored type
// id, provided expectedRevision names its current content.
func (r *Repository) currentCustomType(id, expectedRevision string) (string, error) {
	if expectedRevision == "" {
		return "", ErrTypeRevisionRequired
	}
	path, err := r.customTypePath(id)
	if err != nil {
		return "", err
	}
	current, err := readTypeFile(path, id)
	if err != nil {
		return "", err
	}
	if typeRevision(current) != expectedRevision {
		return "", fmt.Errorf("node type %q: %w", id, ErrTypeStale)
	}
	return path, nil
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

// decodeTypeBytes decodes a type file as DecodeType does and stamps its
// revision.
func decodeTypeBytes(data []byte, id, category string) (schema.NodeType, error) {
	nt, err := scenario.DecodeType(data, id, category)
	nt.Revision = typeRevision(data)
	return nt, err
}
