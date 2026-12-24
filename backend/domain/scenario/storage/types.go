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

// typeIDs lists the types the source under root/src holds a descriptor of; a
// file whose name is no type id is refused.
func typeIDs(root string) ([]string, error) {
	entries, err := os.ReadDir(filepath.Join(root, typesRel))
	if err != nil && !errors.Is(err, os.ErrNotExist) {
		return nil, fmt.Errorf("read %s: %w", typesRel, err)
	}
	ids := make([]string, len(entries))
	for i, e := range entries {
		id, ok := strings.CutSuffix(e.Name(), ".yaml")
		if !ok || !e.Type().IsRegular() || !scenario.ValidID(id) {
			return nil, fmt.Errorf("%s/%s is not a node type descriptor", typesRel, e.Name())
		}
		ids[i] = id
	}
	return ids, nil
}

// readTypes reads the node type descriptors of the source under root/src.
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
	return scenario.DecodeTypes(files)
}

// addTypes writes the descriptors of types the scenario rooted at dir does
// not hold yet; one it holds stays as its author left it.
func addTypes(dir string, types map[string][]byte) error {
	for id, data := range types {
		if !scenario.ValidID(id) {
			return fmt.Errorf("invalid node type id %q", id)
		}
		path := typePath(dir, id)
		if _, err := os.Lstat(path); !errors.Is(err, os.ErrNotExist) {
			if err != nil {
				return fmt.Errorf("stat node type %q: %w", id, err)
			}
			continue
		}
		if err := writeSourceFile(dir, path, data); err != nil {
			return err
		}
	}
	return nil
}

// dropTypes removes, from the scenario rooted at dir, the descriptors of
// types no node names any more: all but those of types.
func dropTypes(dir string, types map[string][]byte) error {
	ids, err := typeIDs(dir)
	if err != nil {
		return err
	}
	for _, id := range ids {
		if _, ok := types[id]; ok {
			continue
		}
		if err := os.Remove(typePath(dir, id)); err != nil {
			return fmt.Errorf("remove node type %q: %w", id, err)
		}
	}
	return nil
}
