package deployment

import (
	"archive/tar"
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"io"
	"slices"
	"strconv"
	"strings"
	"sync"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/domain/openplc"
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

// OpenPLCCompiler compiles an OpenPLC Editor project into the program the
// OpenPLC runtime runs, with the Editor the openplc-runner image carries: each
// compile runs in a one-shot container of that image, with no network and no
// capability, and is removed once its program has been read back. It remembers
// its last results, so a project compiles again only when it, or the image,
// changed. Compiles run one at a time; safe for concurrent use.
type OpenPLCCompiler struct {
	dep             Deployer
	home            string
	image           FrameworkImage
	timeout         time.Duration
	maxProjectBytes int64
	pidsLimit       int64
	logLines        int

	// compiling holds the one compile that may run.
	compiling chan struct{}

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

// NewOpenPLCCompiler builds the compiler of the instance home (HomeID), which
// owns its containers: it runs image through dep, bounding each compile by timeout, the project it unpacks by maxProjectBytes and its
// container by pidsLimit, and quoting the last logLines lines of a failed
// compile.
func NewOpenPLCCompiler(dep Deployer, home string, image FrameworkImage, timeout time.Duration, maxProjectBytes, pidsLimit int64, logLines int) *OpenPLCCompiler {
	return &OpenPLCCompiler{dep: dep, home: home, image: image, timeout: timeout, maxProjectBytes: maxProjectBytes, pidsLimit: pidsLimit, logLines: logLines, compiling: make(chan struct{}, 1)}
}

// Program returns the program the OpenPLC runtime runs out of archive, an
// openplc node's program file: archive itself when the Editor compiled it, or
// the result of compiling it when it is an Editor project. The caller must not
// change it. It fails with openplc.ErrNotProgram or openplc.ErrCompile when the
// archive is at fault; any other error is the host's.
func (c *OpenPLCCompiler) Program(ctx context.Context, archive []byte) ([]byte, error) {
	kind, err := openplc.ClassifyArchive(archive)
	if err != nil {
		return nil, err
	}
	if kind == openplc.Compiled {
		return archive, nil
	}
	program, err := c.compile(ctx, archive)
	if err != nil && !errors.Is(err, openplc.ErrCompile) {
		return nil, fmt.Errorf("compile openplc project: %w", err)
	}
	return program, err
}

// compile returns the remembered result of project under the image this host
// has, or compiles it. The image is then built first when it has a context, so
// a compile never runs an image older than the framework's sources.
func (c *OpenPLCCompiler) compile(ctx context.Context, project []byte) ([]byte, error) {
	key := sha256.Sum256(project)
	if r, ok := c.remembered(ctx, key); ok {
		return r.program, r.err
	}
	select {
	case c.compiling <- struct{}{}:
		defer func() { <-c.compiling }()
	case <-ctx.Done():
		return nil, ctx.Err()
	}
	// The compile this one waited for may have been of the same project
	if r, ok := c.remembered(ctx, key); ok {
		return r.program, r.err
	}
	if c.image.ContextDir != "" {
		spec, err := c.image.buildSpec()
		if err != nil {
			return nil, err
		}
		if err := c.dep.Build(ctx, spec); err != nil {
			return nil, err
		}
	}
	image, err := c.dep.ImageID(ctx, c.image.Ref)
	if err != nil {
		return nil, err
	}
	program, err := c.run(ctx, project)
	if err != nil && !errors.Is(err, openplc.ErrCompile) {
		return nil, err
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	c.last = append(c.last, openplcCompile{project: key, image: image, program: program, err: err})
	c.last = c.last[max(0, len(c.last)-openplcCompilesKept):]
	return program, err
}

// remembered returns the result of the project whose hash is key under the image
// this host has; ok is false when there is none. A failure to ask Docker which
// image that is comes back as the result.
func (c *OpenPLCCompiler) remembered(ctx context.Context, key [sha256.Size]byte) (r openplcCompile, ok bool) {
	image, err := c.dep.ImageID(ctx, c.image.Ref)
	if err != nil {
		return openplcCompile{err: err}, true
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	i := slices.IndexFunc(c.last, func(r openplcCompile) bool { return r.project == key && r.image == image })
	if i < 0 {
		return openplcCompile{}, false
	}
	return c.last[i], true
}

// run compiles project in a one-shot container of the image.
func (c *OpenPLCCompiler) run(ctx context.Context, project []byte) ([]byte, error) {
	id, err := c.dep.Deploy(ctx, docker.ContainerSpec{
		Name:        docker.NamePrefix + "-" + c.home + "-openplc-compile-" + strings.ToLower(rand.Text()),
		Labels:      map[string]string{docker.HomeLabel: c.home},
		Image:       c.image.Ref,
		Entrypoint:  []string{openplcCompilePython, "-m", "runner.openplc_compile", openplcCompileProject, openplcCompileProgram, strconv.FormatInt(c.maxProjectBytes, 10)},
		Files:       []docker.ContainerFile{{Path: openplcCompileProject, Content: project, Mode: openplcCompileFileMode}},
		NetworkName: "none",
		CapDrop:     []string{"ALL"},
		SecurityOpt: []string{noNewPrivileges},
		PidsLimit:   c.pidsLimit,
	})
	if err != nil {
		return nil, err
	}
	defer removeOneShot(ctx, c.dep, id, c.timeout)

	waitCtx, cancel := context.WithTimeout(ctx, c.timeout)
	defer cancel()
	code, err := c.dep.Wait(waitCtx, id)
	if err != nil && waitCtx.Err() != nil && ctx.Err() == nil {
		// The project's own fault as far as anyone can tell, so remembered like a refusal
		return nil, fmt.Errorf("%w: no result within %s; if it only needs longer, raise deployment.openplc_compile_timeout and restart Heracles", openplc.ErrCompile, c.timeout)
	}
	if err != nil {
		return nil, fmt.Errorf("wait for the compile: %w", err)
	}
	if code != 0 {
		return nil, fmt.Errorf("%w:\n%s", openplc.ErrCompile, c.tail(ctx, id))
	}
	rc, err := c.dep.CopyFrom(ctx, id, openplcCompileProgram)
	if err != nil {
		return nil, fmt.Errorf("read the program: %w", err)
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

// singleTarFile returns the content of the one regular file a copy of a
// single path out of a container streams.
func singleTarFile(r io.Reader) ([]byte, error) {
	tr := tar.NewReader(r)
	for {
		h, err := tr.Next()
		if err != nil {
			return nil, fmt.Errorf("the program is missing from the container: %w", err)
		}
		if h.Typeflag != tar.TypeReg {
			continue
		}
		var buf bytes.Buffer
		// #nosec G110 -- the archive is the compile container's own program, bounded by its sources.
		if _, err := io.Copy(&buf, tr); err != nil {
			return nil, fmt.Errorf("read the program: %w", err)
		}
		return buf.Bytes(), nil
	}
}
