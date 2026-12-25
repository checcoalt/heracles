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
const typesRel = "src/nodes"

// typePath is the descriptor file of type id in the scenario rooted at dir.
func typePath(dir, id string) string {
	return filepath.Join(dir, typesRel, id+".yaml")
}

// typeIDs lists the types the source under root/src holds a descriptor of.
// A file that is no .yaml is not Heracles's and is left alone; one that is but
// cannot be a descriptor is ErrInvalidSource.
func typeIDs(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, typesRel))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", typesRel, err)
	}
	var ids []string
	for _, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok {
			continue
		}
		if !e.Type().IsRegular() || !scenario.ValidTypeID(id) {
			return nil, fmt.Errorf("%w: %s/%s is not a node type descriptor", ErrInvalidSource, typesRel, e.Name())
		}
		ids = append(ids, id)
	}
	return ids, nil
}

// readTypes reads the node type descriptors of the source under root/src; one
// that does not decode is ErrInvalidSource.
func readTypes(root string) (scenario.Types, error) {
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
	types, err := scenario.DecodeTypes(files)
	if err != nil {
		return nil, fmt.Errorf("%w: %w", ErrInvalidSource, err)
	}
	return types, nil
}

// writeTypes writes type descriptors in the scenario rooted at dir.
func writeTypes(dir string, types map[string][]byte) error {
	for id, data := range types {
		if !scenario.ValidTypeID(id) {
			return fmt.Errorf("%w: invalid node type id %q", scenario.ErrInvalidContent, id)
		}
		if err := writeSourceFile(dir, typePath(dir, id), data); err != nil {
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
