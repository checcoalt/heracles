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
	"slices"
	"strings"
)

// ignoreFile is the exclude list read from the root of the build context.
const ignoreFile = ".dockerignore"

// BuildSpec describes one image build: either an on-disk context directory
// (holding its own Dockerfile) or an inline Dockerfile plus extra files.
type BuildSpec struct {
	// Tag is the image reference to build.
	Tag string
	// ContextDir is a build context directory; empty means an inline build.
	ContextDir string
	// Dockerfile is the inline Dockerfile text of an inline build.
	Dockerfile string
	// DockerfilePath is the Dockerfile inside ContextDir; empty means its own.
	DockerfilePath string
	// Files are extra files of an inline build, by relative path.
	Files map[string]string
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
	case s.ContextDir != "" && len(s.Files) > 0:
		return fmt.Errorf("build %q: extra files need an inline build", s.Tag)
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

// materializeContext writes an inline Dockerfile and files into a fresh
// temporary directory and returns its path; the caller removes it. A files
// entry named "Dockerfile" overrides dockerfile.
func materializeContext(dockerfile string, files map[string]string) (string, error) {
	dir, err := os.MkdirTemp("", "heracles-build-*")
	if err != nil {
		return "", fmt.Errorf("create build context: %w", err)
	}

	all := map[string]string{"Dockerfile": dockerfile}
	for name, content := range files {
		all[name] = content
	}

	for name, content := range all {
		if err := writeContextFile(dir, name, content); err != nil {
			_ = os.RemoveAll(dir)
			return "", err
		}
	}
	return dir, nil
}

// writeContextFile writes one file under a build context root; rel must stay
// under dir, so an absolute path or a ".." segment is refused.
func writeContextFile(dir, rel, content string) error {
	clean := filepath.Clean(filepath.FromSlash(rel))
	if filepath.IsAbs(clean) || clean == ".." || strings.HasPrefix(clean, ".."+string(os.PathSeparator)) {
		return fmt.Errorf("unsafe build context file path %q", rel)
	}

	path := filepath.Join(dir, clean)
	if err := os.MkdirAll(filepath.Dir(path), 0o750); err != nil {
		return fmt.Errorf("prepare build context dir: %w", err)
	}

	// #nosec G306 -- build-context files are non-secret scenario build inputs.
	if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
		return fmt.Errorf("write build context file %q: %w", rel, err)
	}
	return nil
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

// drainBuild reads the daemon's image build stream to completion, passing
// each output line to onLine. The daemon reports a failed step inside the
// stream rather than as an HTTP error, so that is returned with the last lines.
func drainBuild(stream io.Reader, onLine func(string)) error {
	dec := json.NewDecoder(stream)
	var tail []string
	for {
		var msg struct {
			Stream string `json:"stream"`
			Error  string `json:"error"`
		}
		if err := dec.Decode(&msg); err != nil {
			if errors.Is(err, io.EOF) {
				return nil
			}
			return fmt.Errorf("read build progress: %w", err)
		}
		for _, l := range buildLines(msg.Stream) {
			onLine(l)
			tail = append(tail, l)
			if len(tail) > buildTailLines {
				tail = tail[1:]
			}
		}
		if msg.Error != "" {
			if len(tail) > 0 {
				return fmt.Errorf("build failed: %s\n%s", msg.Error, strings.Join(tail, "\n"))
			}
			return fmt.Errorf("build failed: %s", msg.Error)
		}
	}
}

// buildLines splits one stream chunk into its non-blank, trimmed lines.
func buildLines(chunk string) []string {
	var lines []string
	for _, l := range strings.Split(chunk, "\n") {
		if l = strings.TrimSpace(l); l != "" {
			lines = append(lines, l)
		}
	}
	return lines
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
