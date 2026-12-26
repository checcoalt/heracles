package storage

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"

	"heracles/backend/domain/scenario"
)

// typesRel is the directory, within a scenario's, of the descriptors of the
// node types its nodes name, one <type id>.yaml each.
const typesRel = srcRel + "/" + TypesDir

// typePath is the descriptor file of type id in the scenario rooted at dir.
func typePath(dir, id string) string {
	return filepath.Join(dir, typesRel, id+".yaml")
}

// typeIDs lists the types the source under root/src holds a descriptor of.
// A file that is no .yaml is not Heracles's and is left alone; one that is but
// cannot be a descriptor, and a src/nodes that is no directory, is
// ErrInvalidSource.
func typeIDs(root string) ([]string, error) {
	dir := filepath.Join(root, typesRel)
	info, err := os.Lstat(dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", typesRel, err)
	}
	if !info.IsDir() {
		return nil, fmt.Errorf("%w: %s is not a directory", ErrInvalidSource, typesRel)
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", typesRel, err)
	}
	var ids []string
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok {
			continue
		}
		if !e.Type().IsRegular() || scenario.CheckTypeID(id) != nil {
			return nil, fmt.Errorf("%w: %s/%s is not a node type descriptor", ErrInvalidSource, typesRel, e.Name())
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// readTypeFiles reads the files of the node types of the source under root/src,
// by type id.
func readTypeFiles(root string) (map[string][]byte, error) {
	ids, err := typeIDs(root)
	if err != nil {
		return nil, err
	}
	files := make(map[string][]byte, len(ids))
	for _, id := range ids {
		if files[id], err = readTypeFile(typePath(root, id), id); err != nil {
			return nil, err
		}
	}
	return files, nil
}

// readTypes reads the node type descriptors of the source under root/src; one
// that does not decode is ErrInvalidSource.
func readTypes(root string) (scenario.Types, error) {
	files, err := readTypeFiles(root)
	if err != nil {
		return nil, err
	}
	types, err := scenario.DecodeTypes(files)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSource, err)
	}
	return types, nil
}

// writeTypes writes the type descriptors that are not what the scenario rooted
// at dir holds.
func writeTypes(dir string, types map[string][]byte) error {
	for id, data := range types {
		if err := writeIfChanged(dir, filepath.Join(TypesDir, id+".yaml"), data); err != nil {
			return err
		}
	}
	return nil
}

// dropTypes removes, from the scenario rooted at dir, every descriptor but
// those of named, the types its nodes name.
func dropTypes(dir string, named scenario.Types) error {
	ids, err := typeIDs(dir)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, ok := named[id]; ok {
			continue
		}
		if err := os.Remove(typePath(dir, id)); err != nil {
			return fmt.Errorf("remove node type %q: %w", id, err)
		}
	}
	return nil
}
