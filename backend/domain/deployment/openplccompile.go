package deployment

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"sync"
	"time"

	"heracles/backend/adapters/docker"
)

// The openplc-runner image's layout the compiler runs against (mirrors
// runners/openplc-runner/Dockerfile and runner.openplc_compile).
const (
	// openplcCompilePython is the bridge venv's interpreter, which carries the
	// runner package and so runner.openplc_compile.
	openplcCompilePython = "/workdir/venvs/heracles_bridge/bin/python"
	// openplcCompileProject is where the project archive is seeded.
	openplcCompileProject = "/heracles/project.zip"
	// openplcCompileProgram is where the compiled program is written.
	openplcCompileProgram = "/tmp/heracles-program.zip"
	// openplcCompileFileMode is the seeded project's mode: readable by the
	// image's root user, who holds no CAP_DAC_OVERRIDE.
	openplcCompileFileMode = 0o644
)

// ErrOpenPLCCompile reports an OpenPLC Editor project that does not compile;
// the error carries the Editor's own messages.
var ErrOpenPLCCompile = errors.New("the OpenPLC project does not compile")

// OpenPLCCompiler compiles an OpenPLC Editor project into the program the
// OpenPLC runtime runs, with the Editor the openplc-runner image carries: each
// compile runs in a one-shot container of that image, with no network and no
// capability, and is removed once its program has been read back. It remembers
// its last results, so a project compiles again only when it, or the image,
// changed. Safe for concurrent use.
type OpenPLCCompiler struct {
	dep             Deployer
	image           FrameworkImage
	timeout         time.Duration
	maxProjectBytes int64
	pidsLimit       int64
	logLines        int

	mu   sync.Mutex
	last []openplcCompile // oldest first, at most openplcCompilesKept
}

// openplcCompilesKept bounds the results a compiler remembers.
const openplcCompilesKept = 16

// openplcCompile is one remembered result: the program, or the Editor's refusal.
type openplcCompile struct {
	project [sha256.Size]byte
	image   string
	program []byte
	err     error
}

// NewOpenPLCCompiler builds a compiler that runs image through dep, bounding
// each compile by timeout, the project it unpacks by maxProjectBytes and its
// container by pidsLimit, and quoting the last logLines lines of a failed
// compile.
func NewOpenPLCCompiler(dep Deployer, image FrameworkImage, timeout time.Duration, maxProjectBytes, pidsLimit int64, logLines int) *OpenPLCCompiler {
	return &OpenPLCCompiler{dep: dep, image: image, timeout: timeout, maxProjectBytes: maxProjectBytes, pidsLimit: pidsLimit, logLines: logLines}
}

// Compile compiles the Editor project archive project and returns the compiled
// program archive, which the caller must not change. The image is built first
// when it has a context, so a compile never runs an image older than the
// framework's sources.
func (c *OpenPLCCompiler) Compile(ctx context.Context, project []byte) ([]byte, error) {
	if c.image.ContextDir != "" {
		spec, err := c.image.buildSpec()
		if err != nil {
			return nil, fmt.Errorf("compile openplc project: %w", err)
		}
		if err := c.dep.Build(ctx, spec); err != nil {
			return nil, fmt.Errorf("compile openplc project: %w", err)
		}
	}
	image, err := c.dep.ImageID(ctx, c.image.Ref)
	if err != nil {
		return nil, fmt.Errorf("compile openplc project: %w", err)
	}
	key := sha256.Sum256(project)
	c.mu.Lock()
	i := slices.IndexFunc(c.last, func(r openplcCompile) bool { return r.project == key && r.image == image })
	if i >= 0 {
		defer c.mu.Unlock()
		return c.last[i].program, c.last[i].err
	}
	c.mu.Unlock()

	program, err := c.run(ctx, project)
	if err != nil && !errors.Is(err, ErrOpenPLCCompile) {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = append(c.last, openplcCompile{project: key, image: image, program: program, err: err})
	c.last = c.last[max(0, len(c.last)-openplcCompilesKept):]
	return program, err
}

// run compiles project in a one-shot container of the image.
func (c *OpenPLCCompiler) run(ctx context.Context, project []byte) ([]byte, error) {
	name, err := compileContainerName()
	if err != nil {
		return nil, err
	}
	id, err := c.dep.Deploy(ctx, docker.ContainerSpec{
		Name:        name,
		Image:       c.image.Ref,
		Entrypoint:  []string{openplcCompilePython, "-m", "runner.openplc_compile", openplcCompileProject, openplcCompileProgram, strconv.FormatInt(c.maxProjectBytes, 10)},
		Files:       []docker.ContainerFile{{Path: openplcCompileProject, Content: project, Mode: openplcCompileFileMode}},
		NetworkName: "none",
		CapDrop:     []string{"ALL"},
		SecurityOpt: []string{noNewPrivileges},
		PidsLimit:   c.pidsLimit,
	})
	if err != nil {
		return nil, fmt.Errorf("compile openplc project: %w", err)
	}
	defer removeOneShot(ctx, c.dep, id)

	waitCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	code, err := c.dep.Wait(waitCtx, id)
	if err != nil {
		return nil, fmt.Errorf("compile openplc project: no result within %s: %w", c.timeout, err)
	}
	if code != 0 {
		return nil, fmt.Errorf("%w:\n%s", ErrOpenPLCCompile, c.tail(ctx, id))
	}
	rc, err := c.dep.CopyFrom(ctx, id, openplcCompileProgram)
	if err != nil {
		return nil, fmt.Errorf("compile openplc project: read the program: %w", err)
	}
	defer func() { _ = rc.Close() }()
	return singleTarFile(rc)
}

// tail is the end of a failed compile's output: the Editor's error lines.
func (c *OpenPLCCompiler) tail(ctx context.Context, id string) string {
	out, err := readLogs(ctx, c.dep, id, c.logLines)
	if err != nil {
		return fmt.Sprintf("(no output: %v)", err)
	}
	return out
}

// compileContainerName is a fresh name for one compile's container.
func compileContainerName() (string, error) {
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("compile openplc project: name the container: %w", err)
	}
	return "heracles-openplc-compile-" + hex.EncodeToString(buf), nil
}

// singleTarFile returns the content of the one regular file a copy of a
// single path out of a container streams.
func singleTarFile(r io.Reader) ([]byte, error) {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("compile openplc project: the program is missing from the container: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		var buf bytes.Buffer
		// #nosec G110 -- the archive is the compile container's own program, bounded by its sources.
		if _, err := io.Copy(&buf, tr); err != nil {
			return nil, fmt.Errorf("compile openplc project: read the program: %w", err)
		}
		return buf.Bytes(), nil
	}
}
