package gitstore

import (
	"bytes"
	"fmt"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	fdiff "github.com/go-git/go-git/v5/plumbing/format/diff"
	"github.com/go-git/go-git/v5/utils/binary"
	"github.com/go-git/go-git/v5/utils/diff"
	dmp "github.com/sergi/go-diff/diffmatchpatch"
)

// FilePatch fills c's Textual and Patch from the two sides' contents (nil
// for the side the path is absent from), as DiffTrees does for a tree diff:
// the same unified format, the same limits. It reads no store, so a file of
// the working copy can be compared with its committed blob without writing
// it as an object.
func FilePatch(c Change, from, to []byte, maxFileBytes int64) (Change, error) {
	c.Textual, c.Patch = false, ""
	if !textCandidate(c, maxFileBytes) || isBinary(from) || isBinary(to) {
		return c, nil
	}
	fromFile, err := patchFile(c.FromPath, c.Path, c.FromMode, c.FromHash, from != nil)
	if err != nil {
		return c, err
	}
	toFile, err := patchFile(c.Path, c.Path, c.ToMode, c.ToHash, to != nil)
	if err != nil {
		return c, err
	}
	var chunks []fdiff.Chunk
	for _, d := range diff.Do(string(from), string(to)) {
		chunks = append(chunks, memChunk{content: d.Text, op: chunkOp(d.Type)})
	}
	var buf bytes.Buffer
	p := memPatch{file: memFilePatch{from: fromFile, to: toFile, chunks: chunks}}
	if err := fdiff.NewUnifiedEncoder(&buf, fdiff.DefaultContextLines).Encode(p); err != nil {
		return c, fmt.Errorf("render diff of %q: %w", c.Path, err)
	}
	c.Textual, c.Patch = true, patchText(buf)
	return c, nil
}

// isBinary applies Git's rule, as go-git does: a NUL byte near the start.
func isBinary(content []byte) bool {
	if content == nil {
		return false
	}
	bin, err := binary.IsBinary(bytes.NewReader(content))
	return err == nil && bin
}

// patchFile is one side of a file patch, or nil (as an interface) when the
// path is absent from that side. A rename's old side keeps its own path.
func patchFile(oldPath, path string, m Mode, hash string, present bool) (fdiff.File, error) {
	if !present {
		return nil, nil //nolint:nilnil // an absent side is a nil File for the encoder
	}
	if oldPath == "" {
		oldPath = path
	}
	if m == 0 {
		m = ModeRegular
	}
	mode, err := fromMode(m)
	if err != nil {
		return nil, err
	}
	return memFile{path: oldPath, mode: mode, hash: plumbing.NewHash(hash)}, nil
}

// chunkOp maps a text diff operation to the patch encoder's.
func chunkOp(t dmp.Operation) fdiff.Operation {
	switch t {
	case dmp.DiffInsert:
		return fdiff.Add
	case dmp.DiffDelete:
		return fdiff.Delete
	default:
		return fdiff.Equal
	}
}

// memPatch is a one-file patch held in memory, for the unified encoder.
type memPatch struct{ file memFilePatch }

// FilePatches returns the one file's patch.
func (p memPatch) FilePatches() []fdiff.FilePatch { return []fdiff.FilePatch{p.file} }

// Message is empty: a file patch has no commit message.
func (memPatch) Message() string { return "" }

// memFilePatch is one file's sides and text chunks.
type memFilePatch struct {
	from, to fdiff.File
	chunks   []fdiff.Chunk
}

// IsBinary is false: binary content never reaches the encoder.
func (memFilePatch) IsBinary() bool { return false }

// Files returns the two sides, nil where the path is absent.
func (p memFilePatch) Files() (fdiff.File, fdiff.File) { return p.from, p.to }

// Chunks returns the text chunks in order.
func (p memFilePatch) Chunks() []fdiff.Chunk { return p.chunks }

// memFile is one side's path, mode and blob id.
type memFile struct {
	path string
	mode filemode.FileMode
	hash plumbing.Hash
}

// Hash returns the side's blob id.
func (f memFile) Hash() plumbing.Hash { return f.hash }

// Mode returns the side's Git mode.
func (f memFile) Mode() filemode.FileMode { return f.mode }

// Path returns the side's path.
func (f memFile) Path() string { return f.path }

// memChunk is a run of equal, added or deleted text.
type memChunk struct {
	content string
	op      fdiff.Operation
}

// Content returns the chunk's text.
func (c memChunk) Content() string { return c.content }

// Type returns what the chunk does.
func (c memChunk) Type() fdiff.Operation { return c.op }
