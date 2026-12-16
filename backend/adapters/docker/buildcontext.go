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
	if s.ContextDir != "" && s.DockerfilePath != "" {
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
// skipping what its .dockerignore excludes and every non-regular file.
func tarDir(dir string) (*bytes.Buffer, error) {
	patterns, err := loadIgnore(dir)
	if err != nil {
		return nil, err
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
		if isIgnored(rel, patterns) {
			if d.IsDir() {
				return filepath.SkipDir
			}
			return nil
		}
		if !d.Type().IsRegular() {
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

// loadIgnore reads the context's .dockerignore into a list of patterns,
// or nil when the file is absent. Blank lines and comments are skipped.
func loadIgnore(dir string) ([]string, error) {
	// #nosec G304 -- dir is a backend-controlled build-context path, not user input.
	data, err := os.ReadFile(filepath.Join(dir, ignoreFile))
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil
		}
		return nil, fmt.Errorf("read %s in %q: %w", ignoreFile, dir, err)
	}

	var patterns []string
	for _, line := range strings.Split(string(data), "\n") {
		line = strings.TrimSpace(line)
		if line == "" || strings.HasPrefix(line, "#") {
			continue
		}
		if _, err := path.Match(strings.TrimSuffix(line, "/"), ""); err != nil {
			return nil, fmt.Errorf("%s in %q: invalid pattern %q: %w", ignoreFile, dir, line, err)
		}
		patterns = append(patterns, line)
	}
	return patterns, nil
}

// isIgnored reports whether a context-relative path is excluded by any
// pattern. A pattern with a slash is anchored to the context root; a bare one
// matches a path segment at any depth (unlike Docker, which anchors it too).
// Negation ("!") is not supported.
func isIgnored(rel string, patterns []string) bool {
	for _, p := range patterns {
		if strings.Contains(p, "/") {
			p = strings.Trim(p, "/")

			if ok, _ := path.Match(p, rel); ok {
				return true
			}

			// A directory pattern excludes everything inside it
			if strings.HasPrefix(rel, p+"/") {
				return true
			}
			continue
		}

		for _, seg := range strings.Split(rel, "/") {
			if ok, _ := path.Match(p, seg); ok {
				return true
			}
		}
	}
	return false
}
