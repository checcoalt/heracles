package docker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"strconv"
	"time"

	"heracles/backend/logging"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/pkg/stdcopy"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// Client is the handle to the Docker daemon; every method maps to one daemon
// call or a short sequence of them.
type Client struct {
	// api is the daemon's SDK client; tests substitute a fake.
	api client.APIClient
	// stopSecs is the SIGTERM grace period, in seconds, of Stop and Restart.
	stopSecs int
}

// New builds a client from the standard environment (DOCKER_HOST, ...)
// without contacting the daemon; stopTimeout is the Stop/Restart grace period.
// Every method logs on the logger its ctx carries.
func New(stopTimeout time.Duration) (*Client, error) {
	api, err := client.New(client.FromEnv)
	if err != nil {
		return nil, fmt.Errorf("connect to docker: %w", err)
	}
	return newClient(api, stopTimeout), nil
}

// newClient wraps an SDK client.
func newClient(api client.APIClient, stopTimeout time.Duration) *Client {
	return &Client{api: api, stopSecs: stopSeconds(stopTimeout)}
}

// Close releases the SDK's HTTP transport.
func (c *Client) Close() error {
	return c.api.Close()
}

// Ping checks the daemon is reachable.
func (c *Client) Ping(ctx context.Context) error {
	if _, err := c.api.Ping(ctx, client.PingOptions{}); err != nil {
		return fmt.Errorf("docker daemon unreachable: %w", err)
	}
	logging.Trace(ctx, nil, "pinged docker daemon")
	return nil
}

// ServerInfo returns the daemon's engine version and its security options
// ("name=rootless", "name=userns", "name=seccomp,profile=builtin", ...).
func (c *Client) ServerInfo(ctx context.Context) (version string, securityOptions []string, err error) {
	res, err := c.api.Info(ctx, client.InfoOptions{})
	if err != nil {
		return "", nil, fmt.Errorf("docker server info: %w", err)
	}
	logging.Trace(ctx, nil, "read docker server info", "version", res.Info.ServerVersion, "security_options", res.Info.SecurityOptions)
	return res.Info.ServerVersion, res.Info.SecurityOptions, nil
}

// SelfMounts maps each mount destination of the container this process runs
// in to its source path on the daemon's host; inContainer is false, with no
// daemon call, outside a container.
func (c *Client) SelfMounts(ctx context.Context) (mounts map[string]string, inContainer bool, err error) {
	f, err := os.Open(mountinfoPath)
	if err != nil {
		return nil, false, fmt.Errorf("read %s: %w", mountinfoPath, err)
	}
	defer func() { _ = f.Close() }()
	return c.selfMounts(ctx, f)
}

// selfMounts is SelfMounts over the mount table read from mountinfo.
func (c *Client) selfMounts(ctx context.Context, mountinfo io.Reader) (map[string]string, bool, error) {
	id, ok := containerIDFromMountinfo(mountinfo)
	if !ok {
		logging.Trace(ctx, nil, "not running in a container")
		return nil, false, nil
	}
	info, err := c.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return nil, true, fmt.Errorf("inspect own container %s: %w", id, err)
	}
	mounts := make(map[string]string, len(info.Container.Mounts))
	for _, m := range info.Container.Mounts {
		mounts[m.Destination] = m.Source
	}
	logging.Trace(ctx, nil, "inspected own container mounts", "container_id", id, "mounts", len(mounts))
	return mounts, true, nil
}

// Deploy validates spec, ensures its image (pulling only one the daemon
// lacks), creates, seeds and starts the container and returns its id; a
// container that fails to seed or start is removed.
func (c *Client) Deploy(ctx context.Context, spec ContainerSpec) (string, error) {
	if err := spec.Validate(); err != nil {
		return "", err
	}
	if err := c.EnsureImage(ctx, spec.Image, false); err != nil {
		return "", err
	}

	cfg, host := toCreateConfig(spec)
	created, err := c.api.ContainerCreate(ctx, client.ContainerCreateOptions{
		Config:     cfg,
		HostConfig: host,
		Name:       spec.Name,
	})
	if err != nil {
		return "", fmt.Errorf("create container %q: %w", spec.Name, err)
	}
	if err := c.seedAndStart(ctx, created.ID, spec.Files); err != nil {
		// A container left behind holds the name the next deploy needs
		if rerr := c.rollback(ctx, created.ID); rerr != nil {
			err = errors.Join(err, fmt.Errorf("roll back: %w", rerr))
		}
		return "", fmt.Errorf("container %q: %w", spec.Name, err)
	}
	logging.Trace(ctx, nil, "container started", "container", spec.Name, "container_id", created.ID)
	return created.ID, nil
}

// seedAndStart copies the declared files into a created container, then starts it.
func (c *Client) seedAndStart(ctx context.Context, id string, files []ContainerFile) error {
	if err := c.copyFiles(ctx, id, files); err != nil {
		return fmt.Errorf("seed files: %w", err)
	}
	if _, err := c.api.ContainerStart(ctx, id, client.ContainerStartOptions{}); err != nil {
		return fmt.Errorf("start: %w", err)
	}
	return nil
}

// rollback removes a created container that never started, freeing its name;
// it runs even when ctx is already done.
func (c *Client) rollback(ctx context.Context, id string) error {
	return c.Remove(context.WithoutCancel(ctx), id)
}

// copyFiles extracts files into container id at its root, owned by the
// container's user; no files is a no-op.
func (c *Client) copyFiles(ctx context.Context, id string, files []ContainerFile) error {
	if len(files) == 0 {
		return nil
	}
	archive, err := filesArchive(files)
	if err != nil {
		return err
	}
	if _, err := c.api.CopyToContainer(ctx, id, client.CopyToContainerOptions{
		DestinationPath: "/",
		Content:         archive,
		CopyUIDGID:      true,
	}); err != nil {
		return err
	}
	logging.Trace(ctx, nil, "seeded container files", "container_id", id, "files", len(files))
	return nil
}

// CopyFrom returns path inside container id as a tar stream (a file is one
// entry named by its base name). The content is guest-controlled: extract it
// as untrusted. The caller closes the stream.
func (c *Client) CopyFrom(ctx context.Context, id, path string) (io.ReadCloser, error) {
	res, err := c.api.CopyFromContainer(ctx, id, client.CopyFromContainerOptions{SourcePath: path})
	if err != nil {
		return nil, fmt.Errorf("copy %s from container %s: %w", path, id, err)
	}
	logging.Trace(ctx, nil, "copying from container", "container_id", id, "path", path)
	return res.Content, nil
}

// Stop stops a container, giving it the grace period to exit on SIGTERM; one
// already gone counts as stopped.
func (c *Client) Stop(ctx context.Context, id string) error {
	if _, err := c.api.ContainerStop(ctx, id, client.ContainerStopOptions{Timeout: &c.stopSecs}); err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("stop container %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "stopped container", "container_id", id)
	return nil
}

// Wait blocks until the container stops and returns its exit status, or
// ctx's error once ctx is done.
func (c *Client) Wait(ctx context.Context, id string) (int, error) {
	res := c.api.ContainerWait(ctx, id, client.ContainerWaitOptions{Condition: container.WaitConditionNotRunning})
	select {
	case resp := <-res.Result:
		if resp.Error != nil && resp.Error.Message != "" {
			return 0, fmt.Errorf("wait container %s: %s", id, resp.Error.Message)
		}
		logging.Trace(ctx, nil, "container exited", "container_id", id, "exit_code", resp.StatusCode)
		return int(resp.StatusCode), nil
	case err := <-res.Error:
		// The caller ended the wait (a teardown cancels it): not a container failure
		if ctx.Err() != nil {
			return 0, fmt.Errorf("wait container %s: %w", id, context.Cause(ctx))
		}
		return 0, fmt.Errorf("wait container %s: %w", id, err)
	}
}

// Pause freezes every process of a container through its cgroup freezer.
// The container keeps its network namespace, its interfaces and its state,
// and it still counts as running: Wait does not return.
func (c *Client) Pause(ctx context.Context, id string) error {
	if _, err := c.api.ContainerPause(ctx, id, client.ContainerPauseOptions{}); err != nil {
		return fmt.Errorf("pause container %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "paused container", "container_id", id)
	return nil
}

// Unpause thaws a container that Pause froze.
func (c *Client) Unpause(ctx context.Context, id string) error {
	if _, err := c.api.ContainerUnpause(ctx, id, client.ContainerUnpauseOptions{}); err != nil {
		return fmt.Errorf("unpause container %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "unpaused container", "container_id", id)
	return nil
}

// Restart stops and starts a container with the grace period.
func (c *Client) Restart(ctx context.Context, id string) error {
	if _, err := c.api.ContainerRestart(ctx, id, client.ContainerRestartOptions{Timeout: &c.stopSecs}); err != nil {
		return fmt.Errorf("restart container %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "restarted container", "container_id", id)
	return nil
}

// Remove force-removes a container in any state; one already gone counts as
// removed.
func (c *Client) Remove(ctx context.Context, id string) error {
	if _, err := c.api.ContainerRemove(ctx, id, client.ContainerRemoveOptions{Force: true}); err != nil && !cerrdefs.IsNotFound(err) {
		return fmt.Errorf("remove container %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "removed container", "container_id", id)
	return nil
}

// RemoveByLabels force-removes every container carrying all of labels (a
// key with an empty value matches any value), continuing past failures, and
// returns how many went with the first error.
func (c *Client) RemoveByLabels(ctx context.Context, labels map[string]string) (int, error) {
	filters := labelFilters(labels)
	res, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: filters})
	if err != nil {
		return 0, fmt.Errorf("list containers by label %v: %w", labels, err)
	}
	ids := make([]string, len(res.Items))
	for i, summary := range res.Items {
		ids[i] = summary.ID
	}
	removed, firstErr := removeEach(ctx, ids, c.Remove)
	logging.Trace(ctx, nil, "swept containers by label", "labels", labels, "matched", len(res.Items), "removed", removed)
	return removed, firstErr
}

// RemoveNetworksByLabels removes every network carrying all of labels (a key
// with an empty value matches any value), continuing past failures, and
// returns how many went with the first error.
func (c *Client) RemoveNetworksByLabels(ctx context.Context, labels map[string]string) (int, error) {
	res, err := c.api.NetworkList(ctx, client.NetworkListOptions{Filters: labelFilters(labels)})
	if err != nil {
		return 0, fmt.Errorf("list networks by label %v: %w", labels, err)
	}
	ids := make([]string, len(res.Items))
	for i, summary := range res.Items {
		ids[i] = summary.ID
	}
	removed, firstErr := removeEach(ctx, ids, c.RemoveNetwork)
	logging.Trace(ctx, nil, "swept networks by label", "labels", labels, "matched", len(res.Items), "removed", removed)
	return removed, firstErr
}

// HomeCensus counts the Heracles containers and scenario networks on the
// daemon by the home id their HomeLabel carries; "" counts the legacy ones,
// which carry none.
func (c *Client) HomeCensus(ctx context.Context) (HomeCensus, error) {
	containers, err := c.api.ContainerList(ctx, client.ContainerListOptions{All: true, Filters: labelFilters(map[string]string{ScenarioLabel: ""})})
	if err != nil {
		return HomeCensus{}, fmt.Errorf("list Heracles containers: %w", err)
	}
	networks, err := c.api.NetworkList(ctx, client.NetworkListOptions{Filters: labelFilters(map[string]string{NetworkLabel: ""})})
	if err != nil {
		return HomeCensus{}, fmt.Errorf("list scenario networks: %w", err)
	}
	census := HomeCensus{Containers: map[string]int{}, Networks: map[string]int{}}
	for _, s := range containers.Items {
		census.Containers[s.Labels[HomeLabel]]++
	}
	for _, s := range networks.Items {
		census.Networks[s.Labels[HomeLabel]]++
	}
	logging.Trace(ctx, nil, "counted Heracles resources by home", "containers", len(containers.Items), "networks", len(networks.Items))
	return census, nil
}

// HomeCensus is how many Heracles containers and scenario networks each home
// id owns on the daemon; the "" key counts the legacy ones.
type HomeCensus struct {
	Containers map[string]int
	Networks   map[string]int
}

// Live reports whether home still owns a container or a network.
func (h HomeCensus) Live(home string) bool {
	return h.Containers[home] > 0 || h.Networks[home] > 0
}

// removeEach calls remove on every id, continuing past failures, and returns
// how many succeeded with the first error.
func removeEach(ctx context.Context, ids []string, remove func(context.Context, string) error) (int, error) {
	removed := 0
	var firstErr error
	for _, id := range ids {
		if err := remove(ctx, id); err != nil {
			if firstErr == nil {
				firstErr = err
			}
			continue
		}
		removed++
	}
	return removed, firstErr
}

// labelFilters is the daemon filter matching resources that carry every
// one of labels: "key" for an empty value, "key=value" otherwise. The daemon
// ANDs repeated label terms.
func labelFilters(labels map[string]string) client.Filters {
	filters := client.Filters{}
	for key, value := range labels {
		term := key
		if value != "" {
			term += "=" + value
		}
		filters = filters.Add("label", term)
	}
	return filters
}

// Netns returns the host path to a running container's network namespace
// (/proc/<pid>/ns/net); it fails when the container has no running process.
func (c *Client) Netns(ctx context.Context, id string) (string, error) {
	info, err := c.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return "", fmt.Errorf("inspect container %s: %w", id, err)
	}
	pid := 0
	if info.Container.State != nil {
		pid = info.Container.State.Pid
	}
	if pid <= 0 {
		return "", fmt.Errorf("container %s is not running (pid %d)", id, pid)
	}
	ns := netnsPath(pid)
	logging.Trace(ctx, nil, "resolved container netns", "container_id", id, "pid", pid, "netns", ns)
	return ns, nil
}

// Logs returns a container's combined stdout and stderr, staying open for new
// lines when follow is set; tail limits the backlog (0 means all). The caller
// closes the reader, which also closes the daemon stream.
func (c *Client) Logs(ctx context.Context, id string, follow bool, tail int) (io.ReadCloser, error) {
	tailOpt := "all"
	if tail > 0 {
		tailOpt = strconv.Itoa(tail)
	}
	raw, err := c.api.ContainerLogs(ctx, id, client.ContainerLogsOptions{
		ShowStdout: true,
		ShowStderr: true,
		Follow:     follow,
		Tail:       tailOpt,
	})
	if err != nil {
		return nil, fmt.Errorf("logs for container %s: %w", id, err)
	}
	logging.Trace(ctx, nil, "opened container log stream", "container_id", id, "follow", follow, "tail", tailOpt)
	return demux(ctx, raw), nil
}

// demux strips the daemon's stdout/stderr frame headers from raw into one
// plain stream, closing raw when ctx ends, the copy ends or the reader closes.
func demux(ctx context.Context, raw io.ReadCloser) io.ReadCloser {
	pr, pw := io.Pipe()
	stop := context.AfterFunc(ctx, func() { _ = raw.Close() })
	go func() {
		_, copyErr := stdcopy.StdCopy(pw, pw, raw)
		stop()
		_ = raw.Close()
		_ = pw.CloseWithError(copyErr)
	}()
	return &logReader{PipeReader: pr, raw: raw}
}

// logReader is the demultiplexed log stream; closing it also closes the
// daemon stream so an idle follow does not hold the connection.
type logReader struct {
	*io.PipeReader
	raw io.Closer
}

// Close closes the daemon stream and the pipe.
func (r *logReader) Close() error {
	_ = r.raw.Close()
	return r.PipeReader.Close()
}

// Inspect reports a container's lifecycle word, exit code and IP; a missing
// field is its zero value.
func (c *Client) Inspect(ctx context.Context, id string) (ContainerState, error) {
	info, err := c.api.ContainerInspect(ctx, id, client.ContainerInspectOptions{})
	if err != nil {
		return ContainerState{}, fmt.Errorf("inspect container %s: %w", id, err)
	}
	st := ContainerState{IP: firstIP(info.Container.NetworkSettings)}
	if info.Container.State != nil {
		st.State = ContainerStatus(info.Container.State.Status)
		if info.Container.State.Health != nil {
			st.Health = string(info.Container.State.Health.Status)
		}
		st.ExitCode = info.Container.State.ExitCode
	}
	logging.Trace(ctx, nil, "inspected container", "container_id", id, "state", string(st.State), "ip", st.IP)
	return st, nil
}
