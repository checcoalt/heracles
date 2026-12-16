package docker

import (
	"archive/tar"
	"errors"
	"io"
	"testing"
)

// TestFilesArchive checks every file becomes one regular entry, relative to
// the extraction root, with its content and permission bits, and that no
// directory entry is written.
func TestFilesArchive(t *testing.T) {
	files := []ContainerFile{
		{Path: "/home/agent/notebook.md", Content: []byte("# notes\n"), Mode: 0o644},
		{Path: "/opt/run.sh", Content: []byte("#!/bin/sh\n"), Mode: 0o755},
	}
	buf, err := filesArchive(files)
	if err != nil {
		t.Fatalf("filesArchive: %v", err)
	}

	tr := tar.NewReader(buf)
	for _, want := range files {
		hdr, err := tr.Next()
		if err != nil {
			t.Fatalf("next entry for %q: %v", want.Path, err)
		}
		if hdr.Typeflag != tar.TypeReg || "/"+hdr.Name != want.Path || hdr.Mode != int64(want.Mode) {
			t.Fatalf("entry = %q type %c mode %o, want %q regular %o", hdr.Name, hdr.Typeflag, hdr.Mode, want.Path, want.Mode)
		}
		content, err := io.ReadAll(tr)
		if err != nil || string(content) != string(want.Content) {
			t.Fatalf("content of %q = %q, %v", want.Path, content, err)
		}
	}
	if _, err := tr.Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("extra entry after the files: %v", err)
	}
}

// TestFilesArchiveEmpty checks no files make a valid empty archive.
func TestFilesArchiveEmpty(t *testing.T) {
	buf, err := filesArchive(nil)
	if err != nil {
		t.Fatalf("filesArchive: %v", err)
	}
	if _, err := tar.NewReader(buf).Next(); !errors.Is(err, io.EOF) {
		t.Fatalf("Next = %v, want EOF", err)
	}
}
