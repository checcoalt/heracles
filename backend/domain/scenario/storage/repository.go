package storage

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strings"

	"heracles/backend/domain/scenario"
	"heracles/backend/logging"
	"heracles/backend/schema"
)

// descriptorRel is a scenario's descriptor path within its directory.
const descriptorRel = srcRel + "/" + DescriptorFile

// Repository owns the on-disk scenarios root and node-type library: it maps
// ids to directories, loads and writes descriptors, and lists and writes node
// types.
type Repository struct {
	root               string
	nodeTypesDir       string
	customNodeTypesDir string
	// protocols is the protocol library, whose descriptors say what a
	// binding may hold and which settings are secrets.
	protocols []schema.ProtocolType
}

// NewRepository returns a Repository over the scenarios root, an absolute path,
// the read-only built-in node-type catalog (one level of category subfolders),
// the flat, writable directory of user-authored types and the protocol library
// (ReadProtocols).
func NewRepository(root, nodeTypesDir, customNodeTypesDir string, protocols []schema.ProtocolType) *Repository {
	return &Repository{root: root, nodeTypesDir: nodeTypesDir, customNodeTypesDir: customNodeTypesDir, protocols: protocols}
}

// IDs returns the identifiers of every scenario under the root, each immediate
// subdirectory with a valid id for a name that holds a descriptor, sorted for a
// stable listing. One that cannot be looked into is among them: reading it says
// why.
func (r *Repository) IDs(ctx context.Context) ([]string, error) {
	logging.Trace(ctx, nil, "list scenario ids", "root", r.root)
	entries, err := os.ReadDir(r.root)
	if err != nil {
		return nil, fmt.Errorf("read scenarios root %q: %w", r.root, err)
	}
	var ids []string
	for _, e := range entries {
		if !e.IsDir() || !scenario.ValidID(e.Name()) {
			continue
		}
		if _, err := os.Stat(filepath.Join(r.root, e.Name(), descriptorRel)); !errors.Is(err, fs.ErrNotExist) {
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
	return filepath.Join(r.root, id), nil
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

// CheckFree returns an error unless id is valid and names no scenario
// (ErrInvalidID, ErrExists).
func (r *Repository) CheckFree(ctx context.Context, id string) error {
	logging.Trace(ctx, nil, "check scenario id", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	switch _, err := os.Lstat(dir); {
	case err == nil:
		return fmt.Errorf("scenario %q: %w", id, ErrExists)
	case !errors.Is(err, fs.ErrNotExist):
		return fmt.Errorf("stat scenario %q: %w", id, err)
	}
	return nil
}

// Create makes the new scenario id (assemble), named name. With template empty
// it is an empty scenario with the given description and icon; otherwise it is
// a copy of the scenario directory template (a tutorial template), which keeps
// the template's description and icon.
func (r *Repository) Create(ctx context.Context, id, name, description, icon, template string) error {
	logging.Trace(ctx, nil, "create scenario", "scenario_id", id, "template", template)
	return r.assemble(ctx, id, func(dir string) error {
		if template != "" {
			src := filepath.Join(template, srcRel)
			entries, err := scanTree(src)
			if err == nil {
				err = SourceState{Entries: entries}.Check()
			}
			if err != nil {
				return fmt.Errorf("from template: %w", err)
			}
			return copyRenamed(ctx, src, dir, name, entries)
		}
		d := scenario.NewDescriptor(name)
		if err := d.SetMetadata(description, icon); err != nil {
			return err
		}
		if err := os.Mkdir(filepath.Join(dir, srcRel), dirPerm); err != nil {
			return err
		}
		return writeDescriptor(dir, d)
	})
}

// assemble makes the new scenario id out of what fill writes into its
// directory, src/ and, when it has them, stored secrets. The scenario appears
// whole or not at all: it is validated, sealed and given a fresh instance
// identity in a staging directory. A taken id is ErrExists. The caller holds
// id's lock.
func (r *Repository) assemble(ctx context.Context, id string, fill func(dir string) error) error {
	if err := r.CheckFree(ctx, id); err != nil {
		return err
	}
	st, err := r.newStaging(id)
	if err != nil {
		return fmt.Errorf("prepare scenario %q: %w", id, err)
	}
	defer st.discard()
	if err := fill(st.path); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	if err := r.sealDir(st.path, id); err != nil {
		return err
	}
	if _, err := writeInstance(st.path); err != nil {
		return fmt.Errorf("scenario %q: %w", id, err)
	}
	return st.publish(r, id)
}

// copyRenamed copies entries of the source tree src as the source of the
// scenario rooted at dir, and names it name.
func copyRenamed(ctx context.Context, src, dir, name string, entries []SourceEntry) error {
	if err := copyTree(ctx, src, filepath.Join(dir, srcRel), entries); err != nil {
		return err
	}
	d, err := readDescriptor(dir, name)
	if err != nil {
		return err
	}
	d.Rename(name)
	return writeDescriptor(dir, d)
}

// copyTree copies entries of the source tree src, directories first, into dst,
// which must not exist. A file keeps its permissions, and must still have its
// fingerprint (ErrSourceUnstable). An entry no source may hold, which only an
// unlink copies, is linked as it is.
func copyTree(ctx context.Context, src, dst string, entries []SourceEntry) error {
	if err := os.Mkdir(dst, dirPerm); err != nil {
		return err
	}
	for _, e := range entries {
		if err := ctx.Err(); err != nil {
			return err
		}
		rel := filepath.FromSlash(e.Path)
		from, to := filepath.Join(src, rel), filepath.Join(dst, rel)
		var err error
		switch mode := e.Stamp.Mode; {
		case mode.IsDir():
			err = os.Mkdir(to, dirPerm)
		case mode.IsRegular():
			_, err = copyVerified(from, to, e.Stamp)
		default:
			err = os.Link(from, to)
		}
		if err != nil {
			return wrapPath(e.Path, err)
		}
	}
	return nil
}

// wrapPath prefixes a non-nil err with the source path it concerns.
func wrapPath(key string, err error) error {
	if err != nil {
		return fmt.Errorf("%s: %w", key, err)
	}
	return nil
}

// SaveTopology replaces scenario id's topology, keeping its id, name,
// description and icon, or refuses it with scenario.ErrInvalidContent and
// writes nothing: a topology that does not validate, or a node that loses a
// value (scenario.CheckDefaults). Layout entries of absent nodes are dropped. Every
// secret but a provider key marked export_key goes to the scenario's local
// metadata, the descriptor holding schema.RedactedSecret in its place. Deploy
// readiness is not required. Each file is replaced whole, in an order that a
// failure leaves readable: the types, then the secrets and the descriptor
// (writeSealed), then the removal of the types no node names.
func (r *Repository) SaveTopology(ctx context.Context, id string, t schema.Topology) error {
	logging.Trace(ctx, nil, "save topology", "scenario_id", id, "nodes", len(t.Nodes))
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	d, err := readDescriptor(dir, id)
	if err != nil {
		return err
	}
	// Validated with the real values, written without them.
	d.SetTopology(t)
	sc, err := d.Scenario()
	if err == nil {
		err = scenario.CheckDefaults(t.Nodes, sc.Types)
	}
	if err != nil {
		return fmt.Errorf("topology for scenario %q: %w: %w", id, scenario.ErrInvalidContent, err)
	}
	secrets := d.ExtractSecrets(schema.SecretConfigKeysOf(r.protocols))
	out, err := d.Marshal()
	if err != nil {
		return err
	}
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

// SaveMetadata writes scenario id's description and icon into its descriptor,
// which must decode, and nothing else. A description too long is
// scenario.ErrInvalidContent.
func (r *Repository) SaveMetadata(ctx context.Context, id, description, icon string) error {
	logging.Trace(ctx, nil, "save metadata", "scenario_id", id)
	dir, err := r.Dir(id)
	if err != nil {
		return err
	}
	d, err := readDescriptor(dir, id)
	if err != nil {
		return err
	}
	if err := d.SetMetadata(description, icon); err != nil {
		return err
	}
	return writeDescriptor(dir, d)
}

// writeDescriptor writes d as the descriptor of the scenario rooted at dir.
func writeDescriptor(dir string, d *scenario.Descriptor) error {
	out, err := d.Marshal()
	if err != nil {
		return err
	}
	return writeSourceFile(dir, DescriptorFile, out)
}

// writeSourceFile atomically writes data to path, relative to scenarioDir's
// src/, staging it in the local metadata area and creating missing parents, all
// resolved inside src/.
func writeSourceFile(scenarioDir, path string, data []byte) error {
	root, err := openSrcRoot(scenarioDir)
	if err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	defer func() { _ = root.Close() }()
	tmpDir, err := ensureLocalTmp(scenarioDir)
	if err != nil {
		return err
	}
	tmpName, err := stageFile(tmpDir, data, filePerm)
	if err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := publishStaged(root, tmpName, path); err != nil {
		// #nosec G703 -- tmpName is os.CreateTemp's, in the scenario's own staging directory.
		_ = os.Remove(tmpName)
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

// writeIfChanged is writeSourceFile for a file that may hold data already, which
// is then left alone.
func writeIfChanged(scenarioDir, path string, data []byte) error {
	// #nosec G304 -- path is a fixed name, or a validated type id's, under a scenario's src/.
	if held, err := os.ReadFile(filepath.Join(scenarioDir, srcRel, path)); err == nil && bytes.Equal(held, data) {
		return nil
	}
	return writeSourceFile(scenarioDir, path, data)
}

// writeFileAtomic stages data in a new file of mode perm under tmpDir, on
// path's filesystem, and renames it onto path, whose directory must exist.
func writeFileAtomic(tmpDir, path string, data []byte, perm os.FileMode) error {
	tmpName, err := stageFile(tmpDir, data, perm)
	if err != nil {
		return fmt.Errorf("write %q: %w", path, err)
	}
	if err := os.Rename(tmpName, path); err != nil {
		_ = os.Remove(tmpName)
		return fmt.Errorf("write %q: %w", path, err)
	}
	return nil
}

// stageFile writes data to a new temporary file of mode perm in dir and returns
// its path; until it is whole its owner alone reads it. The file's name owes
// nothing to its target's, which may be as long as the file system allows.
func stageFile(dir string, data []byte, perm os.FileMode) (string, error) {
	tmp, err := os.CreateTemp(dir, ".tmp-")
	if err != nil {
		return "", err
	}
	name := tmp.Name()
	_, err = tmp.Write(data)
	if closeErr := tmp.Close(); err == nil {
		err = closeErr
	}
	if err == nil {
		err = os.Chmod(name, perm)
	}
	if err != nil {
		_ = os.Remove(name)
		return "", err
	}
	return name, nil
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
	return loadWithSecrets(dir, id)
}

// loadWithSecrets loads the scenario rooted at dir with the secrets it stores.
func loadWithSecrets(dir, id string) (*schema.Scenario, error) {
	store, err := readSecretStore(dir)
	if err != nil {
		return nil, err
	}
	return loadDir(dir, id, store)
}

// LoadScenarioDir loads and validates the scenario rooted at dir outside
// the scenarios root -- a staging directory or a tutorial template --
// as Load does, but for the secrets, which it does not look for; id attributes
// errors only.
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

// typeFile is one file of the node type library.
type typeFile struct {
	id, path string
	// category is the catalog folder of a built-in type; a user's type has
	// none.
	category string
}

// typeFiles returns the files of the node type library: the built-in types,
// <category>/<id>.yaml in the catalog, then the user's, <id>.yaml in the
// custom directory, which may not exist.
func (r *Repository) typeFiles() ([]typeFile, error) {
	categories, err := os.ReadDir(r.nodeTypesDir)
	if err != nil {
		// Not wrapped: a missing catalog is not a missing scenario or type
		return nil, errors.New("read the node type catalog: " + err.Error())
	}
	var files []typeFile
	for _, e := range categories {
		if !e.IsDir() {
			continue
		}
		builtIn, err := typeFilesIn(filepath.Join(r.nodeTypesDir, e.Name()), e.Name())
		if err != nil {
			return nil, err
		}
		files = append(files, builtIn...)
	}
	custom, err := typeFilesIn(r.customNodeTypesDir, "")
	if err != nil && !errors.Is(err, fs.ErrNotExist) {
		return nil, err
	}
	return append(files, custom...), nil
}

// typeFilesIn returns the type files directly under dir, of category.
func typeFilesIn(dir, category string) ([]typeFile, error) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read node types dir %q: %w", dir, err)
	}
	var files []typeFile
	for _, e := range entries {
		if id, ok := strings.CutSuffix(e.Name(), ".yaml"); ok && !e.IsDir() {
			files = append(files, typeFile{id: id, path: filepath.Join(dir, e.Name()), category: category})
		}
	}
	return files, nil
}

// ListTypes returns every node type of the library, sorted by id. One that
// cannot be used has a LoadError: its file is not a valid type, or it is a
// user's with the id of a built-in one.
func (r *Repository) ListTypes(ctx context.Context) ([]schema.NodeType, error) {
	logging.Trace(ctx, nil, "list node types")
	files, err := r.typeFiles()
	if err != nil {
		return nil, err
	}
	types := make([]schema.NodeType, 0, len(files))
	builtIn := map[string]bool{}
	for _, f := range files {
		nt, err := readType(f)
		if errors.Is(err, fs.ErrNotExist) {
			// Deleted since its folder was read
			continue
		}
		if builtIn[f.id] {
			nt.Node, err = schema.Node{}, errors.New("the id is taken by a built-in type")
		}
		if err != nil {
			nt.LoadError = err.Error()
		}
		if !nt.Custom {
			builtIn[f.id] = true
		}
		types = append(types, nt)
	}
	slices.SortStableFunc(types, func(a, b schema.NodeType) int { return strings.Compare(a.ID, b.ID) })
	return types, nil
}

// readType reads the type in f. The type of a file that does not decode
// still has its revision, which deleting it takes.
func readType(f typeFile) (schema.NodeType, error) {
	nt := schema.NodeType{ID: f.id, Custom: f.category == ""}
	if err := scenario.CheckTypeID(f.id); err != nil {
		return nt, err
	}
	data, err := readTypeFile(f.path, f.id)
	if err != nil {
		return nt, err
	}
	nt.Revision = typeRevision(data)
	nt.Node, err = scenario.DecodeType(data, f.id, f.category)
	return nt, err
}

// ErrTypeExists is returned by CreateType when the id already names a type
// anywhere in the shared library, by UpdateType when it names a built-in one.
var ErrTypeExists = errors.New("node type already exists")

// ErrTypeNotFound is returned by TypeFile, UpdateType and DeleteType when the id
// does not name a user-authored type, framework types included.
var ErrTypeNotFound = errors.New("node type not found")

// ErrTypeStale is returned by UpdateType and DeleteType when the expected
// revision is not the type's current one.
var ErrTypeStale = errors.New("node type changed since the given revision")

// typeRevision is the revision of a type file holding data: a digest of its
// content, so any change to the file, through the API or on disk, moves it.
func typeRevision(data []byte) string {
	sum := sha256.Sum256(data)
	return hex.EncodeToString(sum[:])[:revisionHexLen]
}

// CreateType validates body as a node-type definition and writes it verbatim
// and atomically as <customNodeTypesDir>/<id>.yaml, returning its revision. It
// returns ErrTypeExists when any library type already has the id,
// scenario.ErrInvalidContent for a body or an id that is not valid.
func (r *Repository) CreateType(ctx context.Context, id string, body []byte) (string, error) {
	logging.Trace(ctx, nil, "create node type", "type_id", id)
	if err := scenario.ValidateTypeBody(id, body); err != nil {
		return "", err
	}
	files, err := r.typeFiles()
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(files, func(f typeFile) bool { return f.id == id }) {
		return "", fmt.Errorf("node type %q: %w", id, ErrTypeExists)
	}
	if err := os.MkdirAll(r.customNodeTypesDir, dirPerm); err != nil {
		return "", fmt.Errorf("prepare node types dir %q: %w", r.customNodeTypesDir, err)
	}
	if err := writeFileAtomic(r.customNodeTypesDir, filepath.Join(r.customNodeTypesDir, id+".yaml"), body, filePerm); err != nil {
		return "", err
	}
	return typeRevision(body), nil
}

// TypeFile returns the path and the text of the user-authored type id's file as
// it is on disk, valid or not; ErrTypeNotFound when there is none,
// scenario.ErrInvalidContent for an id that is not valid.
func (r *Repository) TypeFile(ctx context.Context, id string) (path string, text []byte, err error) {
	logging.Trace(ctx, nil, "read node type file", "type_id", id)
	if err := scenario.CheckTypeID(id); err != nil {
		return "", nil, fmt.Errorf("%w: %w", scenario.ErrInvalidContent, err)
	}
	path = filepath.Join(r.customNodeTypesDir, id+".yaml")
	text, err = readTypeFile(path, id)
	if errors.Is(err, fs.ErrNotExist) {
		return "", nil, fmt.Errorf("node type %q: %w", id, ErrTypeNotFound)
	}
	return path, text, err
}

// UpdateType validates body and atomically replaces the user-authored type
// id when expectedRevision is current (ErrTypeStale otherwise), returning the
// new revision. An id a built-in type has is ErrTypeExists. The caller
// serializes writes.
func (r *Repository) UpdateType(ctx context.Context, id, expectedRevision string, body []byte) (string, error) {
	logging.Trace(ctx, nil, "update node type", "type_id", id)
	if err := scenario.ValidateTypeBody(id, body); err != nil {
		return "", err
	}
	path, err := r.currentCustomType(ctx, id, expectedRevision)
	if err != nil {
		return "", err
	}
	files, err := r.typeFiles()
	if err != nil {
		return "", err
	}
	if slices.ContainsFunc(files, func(f typeFile) bool { return f.id == id && f.category != "" }) {
		return "", fmt.Errorf("node type %q: %w", id, ErrTypeExists)
	}
	if err := writeFileAtomic(filepath.Dir(path), path, body, filePerm); err != nil {
		return "", err
	}
	return typeRevision(body), nil
}

// DeleteType removes the user-authored type id from customNodeTypesDir when
// expectedRevision is current (ErrTypeStale otherwise). The caller serializes
// writes.
func (r *Repository) DeleteType(ctx context.Context, id, expectedRevision string) error {
	logging.Trace(ctx, nil, "delete node type", "type_id", id)
	path, err := r.currentCustomType(ctx, id, expectedRevision)
	if err != nil {
		return err
	}
	if err := os.Remove(path); err != nil {
		return fmt.Errorf("delete node type %q: %w", id, err)
	}
	return nil
}

// currentCustomType returns the path of the user-authored type id, with
// TypeFile's errors, or ErrTypeStale when expectedRevision is not that of its
// content.
func (r *Repository) currentCustomType(ctx context.Context, id, expectedRevision string) (string, error) {
	path, current, err := r.TypeFile(ctx, id)
	if err != nil {
		return "", err
	}
	if typeRevision(current) != expectedRevision {
		return "", fmt.Errorf("node type %q: %w", id, ErrTypeStale)
	}
	return path, nil
}
