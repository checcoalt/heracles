package gitstore

import (
	"bytes"
	"fmt"
	"strings"
	"time"

	"github.com/go-git/go-git/v5/plumbing"
	"github.com/go-git/go-git/v5/plumbing/filemode"
	fdiff "github.com/go-git/go-git/v5/plumbing/format/diff"
	"github.com/go-git/go-git/v5/utils/binary"
	"github.com/go-git/go-git/v5/utils/diff"
	dmp "github.com/sergi/go-diff/diffmatchpatch"
)

// PatchLimits bound one file's patch.
type PatchLimits struct {
	// MaxFileBytes is the largest side that gets a patch.
	MaxFileBytes int64
	// MaxPatchBytes is the largest patch.
	MaxPatchBytes int64
	// Timeout bounds the search for common lines; the part not compared in
	// time is shown as removed and added whole.
	Timeout time.Duration
}

// FilePatch fills c's Patch, or NoPatch, from the two sides' contents, which
// it does not look at when c's sizes are over limits.
func FilePatch(c Change, from, to []byte, limits PatchLimits) (Change, error) {
	c.Patch, c.NoPatch = "", ""
	switch {
	case !textMode(c.FromMode), !textMode(c.ToMode):
		c.NoPatch = PatchBinary
	case c.FromSize > limits.MaxFileBytes, c.ToSize > limits.MaxFileBytes, limits.Timeout <= 0:
		c.NoPatch = PatchTooLarge
	case isBinary(from), isBinary(to):
		c.NoPatch = PatchBinary
	}
	if c.NoPatch != "" {
		return c, nil
	}
	fromFile, err := patchFile(c.Path, c.FromMode, c.FromHash)
	if err != nil {
		return c, err
	}
	toFile, err := patchFile(c.Path, c.ToMode, c.ToHash)
	if err != nil {
		return c, err
	}
	var chunks []fdiff.Chunk
	for _, d := range diff.DoWithTimeout(string(from), string(to), limits.Timeout) {
		chunks = append(chunks, memChunk{content: d.Text, op: chunkOp(d.Type)})
	}
	var buf bytes.Buffer
	p := memPatch{file: memFilePatch{from: fromFile, to: toFile, chunks: chunks}}
	if err := fdiff.NewUnifiedEncoder(&buf, fdiff.DefaultContextLines).Encode(p); err != nil {
		return c, fmt.Errorf("render diff of %q: %w", c.Path, err)
	}
	// Shown, never applied: bytes that are not UTF-8 are replaced
	patch := strings.ToValidUTF8(buf.String(), "\uFFFD")
	if int64(len(patch)) > limits.MaxPatchBytes {
		c.NoPatch = PatchTooLarge
		return c, nil
	}
	c.Patch = patch
	return c, nil
}

// textMode reports whether a side of mode m, zero when absent, may be text.
func textMode(m Mode) bool {
	return m == 0 || m == ModeRegular || m == ModeExecutable
}

// isBinary applies Git's rule, as go-git does: a NUL byte near the start.
func isBinary(content []byte) bool {
	bin, err := binary.IsBinary(bytes.NewReader(content))
	return err == nil && bin
}

// patchFile is one side of a file patch, or nil (as an interface) when the
// path is absent from that side and has no mode.
func patchFile(path string, m Mode, hash string) (fdiff.File, error) {
	if m == 0 {
		return nil, nil //nolint:nilnil // an absent side is a nil File for the encoder
	}
	mode, err := fromMode(m)
	if err != nil {
		return nil, err
	}
	return memFile{path: path, mode: mode, hash: plumbing.NewHash(hash)}, nil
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
