package docker

import (
	"context"
	"fmt"
	"io"
	"os"

	"heracles/backend/logging"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/client"
)

// ImageID returns the id of the local image ref, empty when there is none; only
// a daemon failure is an error.
func (c *Client) ImageID(ctx context.Context, ref string) (string, error) {
	image, err := c.api.ImageInspect(ctx, ref)
	if cerrdefs.IsNotFound(err) {
		logging.Trace(ctx, nil, "image not found", "image", ref)
		return "", nil
	}
	if err != nil {
		return "", fmt.Errorf("inspect image %q: %w", ref, err)
	}
	logging.Trace(ctx, nil, "image exists", "image", ref, "id", image.ID)
	return image.ID, nil
}

// ImageExists reports whether the image ref exists locally.
func (c *Client) ImageExists(ctx context.Context, ref string) (bool, error) {
	id, err := c.ImageID(ctx, ref)
	return id != "", err
}

// Build builds the image spec.Tag from spec's on-disk context or from its
// inline Dockerfile and files, handing each output line to spec.Output; the
// daemon's layer cache makes an unchanged rebuild a cache hit.
func (c *Client) Build(ctx context.Context, spec BuildSpec) error {
	if err := spec.Validate(); err != nil {
		return err
	}
	contextDir := spec.ContextDir
	if contextDir == "" {
		dir, err := materializeContext(spec.Dockerfile, spec.Files)
		if err != nil {
			return err
		}
		defer func() { _ = os.RemoveAll(dir) }()
		contextDir = dir
	}
	buildContext, err := tarDir(contextDir)
	if err != nil {
		return err
	}

	res, err := c.api.ImageBuild(ctx, buildContext, client.ImageBuildOptions{
		Tags:       []string{spec.Tag},
		Dockerfile: spec.dockerfile(),
		Remove:     true,
		Labels:     map[string]string{ImageLabel: "true"},
		BuildArgs:  buildArgs(spec.Args),
	})
	if err != nil {
		return fmt.Errorf("build image %q: %w", spec.Tag, err)
	}
	defer func() { _ = res.Body.Close() }()
	// Each output line reaches the caller's Output as it streams
	if err := drainBuild(res.Body, func(line string) {
		logging.Trace(ctx, nil, "build output", "image", spec.Tag, "line", line)
		if spec.Output != nil {
			spec.Output(line)
		}
	}); err != nil {
		return fmt.Errorf("build image %q: %w", spec.Tag, err)
	}
	logging.Trace(ctx, nil, "image built", "image", spec.Tag)
	return nil
}

// buildArgs converts args to the daemon's form; nil for none.
func buildArgs(args map[string]string) map[string]*string {
	if len(args) == 0 {
		return nil
	}
	out := make(map[string]*string, len(args))
	for name, value := range args {
		out[name] = &value
	}
	return out
}

// EnsureImage makes ref available to the daemon: a local copy is used as is
// unless always is set, otherwise the image is pulled. A failed forced pull
// falls back to a local copy.
func (c *Client) EnsureImage(ctx context.Context, ref string, always bool) error {
	exists, err := c.ImageExists(ctx, ref)
	if err != nil {
		return err
	}
	if exists && !always {
		return nil
	}
	pullErr := c.pull(ctx, ref)
	if pullErr == nil {
		return nil
	}
	if !exists {
		return pullErr
	}
	logging.FromContext(ctx, nil).Debug("pull failed, using local image", "image", ref, "error", pullErr)
	return nil
}

// pull fetches an image, draining the daemon's progress stream until the
// transfer completes.
func (c *Client) pull(ctx context.Context, ref string) error {
	r, err := c.api.ImagePull(ctx, ref, client.ImagePullOptions{})
	if err != nil {
		return fmt.Errorf("pull image %q: %w", ref, err)
	}
	defer func() { _ = r.Close() }()
	if _, err := io.Copy(io.Discard, r); err != nil {
		return fmt.Errorf("pull image %q: %w", ref, err)
	}
	logging.Trace(ctx, nil, "pulled image", "image", ref)
	return nil
}
