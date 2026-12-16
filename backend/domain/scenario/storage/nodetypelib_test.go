package storage

import (
	"os"
	"testing"
)

// TestAllRepoNodeTypesParse checks every YAML file in the repo's nodes/
// library parses as a valid node type.
func TestAllRepoNodeTypesParse(t *testing.T) {
	categories, err := os.ReadDir("../../../../nodes")
	if err != nil {
		t.Fatalf("read nodes/: %v", err)
	}
	for _, c := range categories {
		if !c.IsDir() {
			continue
		}
		category := c.Name()
		dir := "../../../../nodes/" + category
		entries, err := os.ReadDir(dir)
		if err != nil {
			t.Fatalf("read %s: %v", dir, err)
		}
		for _, e := range entries {
			if _, _, err := decodeTypeFile(dir, e.Name(), category); err != nil {
				t.Errorf("%s/%s: %v", category, e.Name(), err)
			}
		}
	}
}
