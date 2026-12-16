package vcs

import (
	"context"
	"os"
	"strings"
	"testing"

	domainvcs "heracles/backend/domain/vcs"
)

func TestDiffFileShowsOneFileAgainstTheHead(t *testing.T) {
	f := newFixture(t)
	path, _ := f.bareSource("lab.git", repoFiles)
	f.importPlant("plant", path)
	ctx := context.Background()
	writeFile(t, f.src("plant", "files/run.py"), "print('v2')\n")
	writeFile(t, f.src("plant", "files/new.txt"), "hello\n")
	writeFile(t, f.src("plant", "files/data.bin"), "\x00\x09")
	if err := os.Remove(f.src("plant", "files/tool.sh")); err != nil {
		t.Fatal(err)
	}

	d, err := f.svc.DiffFile(ctx, "plant", "files/run.py")
	if err != nil || d.Change == nil || d.Revision == "" {
		t.Fatalf("DiffFile(run.py) = %+v, %v", d, err)
	}
	if c := d.Change; c.Kind != domainvcs.ChangeModified || !c.Textual ||
		!strings.Contains(c.Patch, "-print('v1')") || !strings.Contains(c.Patch, "+print('v2')") {
		t.Fatalf("run.py = %+v", c)
	}
	if d, _ := f.svc.DiffFile(ctx, "plant", "files/new.txt"); d.Change == nil || d.Change.Kind != domainvcs.ChangeAdded || !strings.Contains(d.Change.Patch, "+hello") {
		t.Fatalf("new.txt = %+v", d.Change)
	}
	if d, _ := f.svc.DiffFile(ctx, "plant", "files/tool.sh"); d.Change == nil || d.Change.Kind != domainvcs.ChangeDeleted || !strings.Contains(d.Change.Patch, "-#!/bin/sh") {
		t.Fatalf("tool.sh = %+v", d.Change)
	}
	// Binary content has a change but no text.
	if d, _ := f.svc.DiffFile(ctx, "plant", "files/data.bin"); d.Change == nil || d.Change.Textual {
		t.Fatalf("data.bin = %+v", d.Change)
	}
	// The descriptor is compared as a commit records it: unchanged here.
	for _, p := range []string{"scenario.yaml", "files/none.txt"} {
		if d, err := f.svc.DiffFile(ctx, "plant", p); err != nil || d.Change != nil {
			t.Fatalf("DiffFile(%s) = %+v, %v", p, d.Change, err)
		}
	}
	// Nothing was written: the new file's blob is not in the store.
	store := f.openStore("plant")
	defer func() { _ = store.Close() }()
	hash, _ := domainvcs.HashBlob(strings.NewReader("hello\n"), 6)
	if has, _ := store.HasObject(hash); has {
		t.Fatal("DiffFile wrote the working file as an object")
	}
	// An unlinked scenario has no history to compare with.
	if _, err := f.svc.DiffFile(ctx, "ghost", "x"); err == nil {
		t.Fatal("DiffFile of an unknown scenario succeeded")
	}
}
