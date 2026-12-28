package docker

import (
	"archive/tar"
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"os"
	"path"
	"path/filepath"
	"regexp"
	"slices"
	"strings"
)

// ignoreFile is the exclude list read from the root of the build context.
const ignoreFile = ".dockerignore"

// BuildSpec describes one image build: either an on-disk context directory
// (holding its own Dockerfile) or an inline Dockerfile alone.
type BuildSpec struct {
	// Tag is the image reference to build.
	Tag string
	// ContextDir is a build context directory; empty means an inline build.
	ContextDir string
	// Dockerfile is the inline Dockerfile text of an inline build.
	Dockerfile string
	// DockerfilePath is the Dockerfile inside ContextDir; empty means its own.
	DockerfilePath string
	// Args are the build arguments, by ARG name; they override the
	// Dockerfile's defaults.
	Args map[string]string
	// Output receives each line of the daemon's build output as it streams;
	// nil discards them.
	Output func(line string)
}

// Validate reports a missing tag or a spec mixing the on-disk and inline forms.
func (s BuildSpec) Validate() error {
	switch {
	case s.Tag == "":
		return errors.New("build spec: tag is required")
	case (s.ContextDir == "") == (s.Dockerfile == ""):
		return fmt.Errorf("build %q: set exactly one of a context directory and an inline Dockerfile", s.Tag)
	case s.ContextDir == "" && s.DockerfilePath != "":
		return fmt.Errorf("build %q: a Dockerfile path needs a context directory", s.Tag)
	}
	return nil
}

// dockerfile is the Dockerfile the daemon builds, relative to the context.
func (s BuildSpec) dockerfile() string {
	if s.DockerfilePath != "" {
		return s.DockerfilePath
	}
	return "Dockerfile"
}

// inlineContext returns the build context of an inline build, a tar archive
// holding the Dockerfile alone.
func inlineContext(dockerfile string) *bytes.Buffer {
	buf := &bytes.Buffer{}
	tw := tar.NewWriter(buf)
	// Writing to memory does not fail
	_ = tw.WriteHeader(&tar.Header{Name: "Dockerfile", Mode: 0o644, Size: int64(len(dockerfile))})
	_, _ = tw.Write([]byte(dockerfile))
	_ = tw.Close()
	return buf
}

// tarDir packs a build-context directory into an in-memory tar archive,
// skipping what its .dockerignore excludes and every non-regular file. The
// ignore file and dockerfile, the Dockerfile's path in dir, are always sent.
func tarDir(dir, dockerfile string) (*bytes.Buffer, error) {
	patterns, err := loadIgnore(dir)
	if err != nil {
		return nil, err
	}
	for _, sent := range []string{ignoreFile, dockerfile} {
		patterns = append(patterns, ignorePattern{keep: true, segments: strings.Split(path.Clean(sent), "/")})
	}
	buf := &bytes.Buffer{}
	tw := tar.NewWriter(buf)
	walkErr := filepath.WalkDir(dir, func(p string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		// p is always under dir
		rel, _ := filepath.Rel(dir, p)
		if rel == "." {
			return nil
		}
		rel = filepath.ToSlash(rel)
		ignored := isIgnored(rel, patterns)
		if d.IsDir() && ignored && !keepsUnder(rel, patterns) {
			return filepath.SkipDir
		}
		if ignored || !d.Type().IsRegular() {
			return nil
		}
		return writeTarFile(tw, p, rel, d)
	})
	if walkErr != nil {
		return nil, fmt.Errorf("pack build context %q: %w", dir, walkErr)
	}
	// Every entry was written whole, so closing only adds the trailer
	_ = tw.Close()
	return buf, nil
}

// writeTarFile streams one file into the archive under its context-relative name.
func writeTarFile(tw *tar.Writer, fullPath, rel string, d fs.DirEntry) error {
	info, err := d.Info()
	if err != nil {
		return err
	}
	header, err := tar.FileInfoHeader(info, "")
	if err != nil {
		return err
	}
	header.Name = rel
	if err := tw.WriteHeader(header); err != nil {
		return err
	}
	// #nosec G304 -- fullPath comes from walking a backend-controlled context dir.
	f, err := os.Open(fullPath)
	if err != nil {
		return err
	}
	defer func() { _ = f.Close() }()
	_, err = io.Copy(tw, f)
	return err
}

// buildTailLines is how many trailing build lines a build error carries, since
// the daemon's own error is often only a non-zero exit code.
const buildTailLines = 15

// maxBuildLine bounds the output held while waiting for the end of its line: a step that
// prints dots without one is told in parts.
const maxBuildLine = 16 << 10

// ansiCode is a terminal's escape sequence, such as the red the daemon gives what a step
// writes to its standard error.
var ansiCode = regexp.MustCompile(`\x1b\[[0-9;?]*[ -/]*[@-~]`)

// drainBuild reads the daemon's image build stream to completion, passing
// each output line to onLine: whole, though the daemon sends it in pieces,
// trimmed, without colors, and never blank. The daemon reports a failed step
// inside the stream rather than as an HTTP error, so that is returned with the
// last lines.
func drainBuild(stream io.Reader, onLine func(string)) error {
	dec := json.NewDecoder(stream)
	var tail []string
	line := func(text string) {
		if text = strings.TrimSpace(ansiCode.ReplaceAllString(text, "")); text == "" {
			return
		}
		onLine(text)
		tail = append(tail, text)
		if len(tail) > buildTailLines {
			tail = tail[1:]
		}
	}
	var rest string // the line that has not ended yet
	for {
		var msg struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		err := dec.Decode(&msg)
		if err != nil && !errors.Is(err, io.EOF) {
			line(rest)
			return fmt.Errorf("read build progress: %w", err)
		}
		// A progress bar goes back to the start of its line: each state is a line
		lines := strings.Split(rest+strings.ReplaceAll(msg.Stream, "\r", "\n"), "\n")
		rest = lines[len(lines)-1]
		for _, l := range lines[:len(lines)-1] {
			line(l)
		}
		if len(rest) > maxBuildLine {
			line(rest)
			rest = ""
		}
		if err == nil && msg.Error == "" {
			continue
		}
		line(rest)
		switch {
		case msg.Error == "":
			return nil
		case len(tail) > 0:
			return fmt.Errorf("build failed: %s\n%s", msg.Error, strings.Join(tail, "\n"))
		default:
			return fmt.Errorf("build failed: %s", msg.Error)
		}
	}
}

// ignorePattern is one line of a .dockerignore: the segments of its path, and
// whether it lets back in ("!") what an earlier line excludes.
type ignorePattern struct {
	keep     bool
	segments []string
}

// loadIgnore reads the context's .dockerignore, or nil when the file is absent,
// by Docker's own rules: blank lines and lines starting with "#" are skipped,
// and every path is anchored at the context root.
func loadIgnore(dir string) ([]ignorePattern, error) {
	// #nosec G304 -- dir is a backend-controlled build-context path, not user input.
	data, err := os.ReadFile(filepath.Join(dir, ignoreFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s in %q: %w", ignoreFile, dir, err)
	}
	var patterns []ignorePattern
	for line := range strings.SplitSeq(string(data), "\n") {
		text := strings.TrimSpace(line)
		if text == "" || strings.HasPrefix(line, "#") {
			continue
		}
		text, keep := strings.CutPrefix(text, "!")
		text = strings.TrimPrefix(path.Clean(strings.TrimSpace(text)), "/")
		if _, err := path.Match(text, ""); err != nil {
			return nil, fmt.Errorf("%s in %q: invalid pattern %q: %w", ignoreFile, dir, line, err)
		}
		patterns = append(patterns, ignorePattern{keep: keep, segments: strings.Split(text, "/")})
	}
	return patterns, nil
}

// isIgnored reports whether a context-relative path is excluded: the last
// pattern that matches it, or a directory it is in, decides.
func isIgnored(rel string, patterns []ignorePattern) bool {
	name := strings.Split(rel, "/")
	for _, p := range slices.Backward(patterns) {
		if matchSegments(p.segments, name) {
			return !p.keep
		}
	}
	return false
}

// keepsUnder reports whether a pattern lets back in something under the
// excluded directory rel, so that it must still be walked. Like Docker, it
// looks for the directory's own path at the start of the pattern.
func keepsUnder(rel string, patterns []ignorePattern) bool {
	return slices.ContainsFunc(patterns, func(p ignorePattern) bool {
		return p.keep && strings.HasPrefix(strings.Join(p.segments, "/")+"/", rel+"/")
	})
}

// matchSegments reports whether pattern matches the path name or a directory it
// is in. "**" stands for any number of segments; every other segment follows
// path.Match.
func matchSegments(pattern, name []string) bool {
	switch {
	case len(pattern) == 0:
		return true
	case len(name) == 0:
		return false
	case pattern[0] == "**":
		return matchSegments(pattern[1:], name) || matchSegments(pattern, name[1:])
	}
	// Validated by loadIgnore
	ok, _ := path.Match(pattern[0], name[0])
	return ok && matchSegments(pattern[1:], name[1:])
}
