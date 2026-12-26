package scenario

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"heracles/backend/schema"
)

// TestLibraryScriptsNameAnEmptyVariable checks each shipped type that runs a script
// stops at once, naming it, when a variable the type gives a value is empty: a node
// that sets one variable replaces them all. The script finds no program to run.
func TestLibraryScriptsNameAnEmptyVariable(t *testing.T) {
	for file, node := range shippedTypes(t) {
		if len(node.Cmd) != 3 || node.Cmd[1] != "-c" {
			continue
		}
		for i, entry := range node.Env {
			name, value, _ := strings.Cut(entry, "=")
			if value == "" {
				continue
			}
			t.Run(file+" "+name, func(t *testing.T) {
				ctx, cancel := context.WithTimeout(t.Context(), 5*time.Second)
				defer cancel()
				cmd := exec.CommandContext(ctx, "/bin/sh", "-c", node.Cmd[2])
				cmd.Env = append(slices.Delete(slices.Clone(node.Env), i, i+1), "PATH=")
				if out, err := cmd.CombinedOutput(); err == nil || !strings.Contains(string(out), name+": ") {
					t.Fatalf("the script ended with %v and said %.200q", err, out)
				}
			})
		}
	}
}

// TestLibraryImagesOfPackagesHaveACommand checks each shipped type that runs as an
// image made of packages says what it runs: the command of a distribution's image
// is a shell, which ends at once.
func TestLibraryImagesOfPackagesHaveACommand(t *testing.T) {
	for file, node := range shippedTypes(t) {
		if node.Runtime == schema.RuntimeImage && node.Image.Packages != nil && len(node.Cmd) == 0 {
			t.Errorf("%s runs the shell of its base image, which ends at once", file)
		}
	}
}

// shippedTypes returns the node of each type of the library by its file's name.
func shippedTypes(t *testing.T) map[string]schema.Node {
	t.Helper()
	files, err := filepath.Glob("../../../nodes/*/*.yaml")
	if err != nil || len(files) == 0 {
		t.Fatalf("shipped types = %v, %v", files, err)
	}
	out := map[string]schema.Node{}
	for _, file := range files {
		data, err := os.ReadFile(file)
		if err != nil {
			t.Fatal(err)
		}
		if out[filepath.Base(file)], err = DecodeType(data, strings.TrimSuffix(filepath.Base(file), ".yaml"), ""); err != nil {
			t.Fatal(err)
		}
	}
	return out
}
