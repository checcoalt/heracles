package docker

import (
	"bufio"
	"context"
	"encoding/binary"
	"io"
	"net"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/system"
	"github.com/moby/moby/client"
)

// fakeAPI is a scripted daemon: each field answers one SDK call, and the
// embedded interface panics on any call a test did not script.
type fakeAPI struct {
	client.APIClient

	mu    sync.Mutex
	calls []string
	// execOptions are the options each exec was created with, in order.
	execOptions []client.ExecCreateOptions

	imageInspect     func(ref string) error
	imagePull        func(ref string) (io.ReadCloser, error)
	containerCreate  func(opts client.ContainerCreateOptions) (string, error)
	copyTo           func(id string) error
	containerStart   func(id string) error
	containerRemove  func(id string) error
	containerList    func(opts client.ContainerListOptions) ([]container.Summary, error)
	containerInspect func(id string) (container.InspectResponse, error)
	containerLogs    func(id string) (io.ReadCloser, error)
	containerPrune   func() (client.ContainerPruneResult, error)
	imagePrune       func() (client.ImagePruneResult, error)
	cachePrune       func() (client.BuildCachePruneResult, error)
	volumePrune      func() (client.VolumePruneResult, error)
	networkPrune     func() (client.NetworkPruneResult, error)
	diskUsage        func() (client.DiskUsageResult, error)
	// pruneFilters is the last prune's filters; volumePruneAll whether the
	// last volume prune reached named volumes.
	pruneFilters   client.Filters
	volumePruneAll bool
	// removedVolumes is whether the last ContainerRemove took the container's
	// anonymous volumes along.
	removedVolumes bool
	// imageTags are the tags ImageInspect reports, imageRemoved the last
	// ImageRemove's options.
	imageTags      []string
	imageRemoved   client.ImageRemoveOptions
	networkInspect func(name string) (client.NetworkInspectResult, error)
	networkCreate  func(name string) (string, error)
	// networkLabels and networkOptions are what the last NetworkCreate was given.
	networkLabels, networkOptions map[string]string
	networkList                   func(opts client.NetworkListOptions) (client.NetworkListResult, error)
	networkRemove                 func(id string) error
	execAttach                    func() (net.Conn, error)
	execInspect                   func() (client.ExecInspectResult, error)
	// fail makes every call answered by the simple methods below fail.
	fail error
	// waitCode is the exit status ContainerWait reports, waitError the
	// daemon's wait error message, if any.
	waitCode  int64
	waitError string
	// images are the ImageList answer.
	images []image.Summary
	// buildStream is the ImageBuild progress stream.
	buildStream string
	// buildOptions are the last ImageBuild call's options.
	buildOptions client.ImageBuildOptions
	// statsBody is the ContainerStats JSON body.
	statsBody string
}

// record notes a call by name.
func (f *fakeAPI) record(name string) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls = append(f.calls, name)
}

// called reports the recorded call names joined by spaces.
func (f *fakeAPI) called() string {
	f.mu.Lock()
	defer f.mu.Unlock()
	return strings.Join(f.calls, " ")
}

// newFakeClient wraps f in a Client.
func newFakeClient(f *fakeAPI) *Client {
	return newClient(f, time.Second)
}

// ImageInspect answers through imageInspect.
func (f *fakeAPI) ImageInspect(_ context.Context, ref string, _ ...client.ImageInspectOption) (client.ImageInspectResult, error) {
	f.record("inspect-image")
	return client.ImageInspectResult{InspectResponse: image.InspectResponse{ID: "sha256:" + ref, RepoTags: f.imageTags}}, f.imageInspect(ref)
}

// ImagePull answers through imagePull.
func (f *fakeAPI) ImagePull(_ context.Context, ref string, _ client.ImagePullOptions) (client.ImagePullResponse, error) {
	f.record("pull")
	rc, err := f.imagePull(ref)
	if err != nil {
		return nil, err
	}
	return fakePull{ReadCloser: rc}, nil
}

// fakePull is a pull progress stream.
type fakePull struct {
	client.ImagePullResponse
	io.ReadCloser
}

// Read reads the progress stream.
func (p fakePull) Read(b []byte) (int, error) { return p.ReadCloser.Read(b) }

// Close closes the progress stream.
func (p fakePull) Close() error { return p.ReadCloser.Close() }

// Wait drains the progress stream.
func (p fakePull) Wait(context.Context) error {
	_, err := io.Copy(io.Discard, p)
	return err
}

// ContainerCreate answers through containerCreate.
func (f *fakeAPI) ContainerCreate(_ context.Context, opts client.ContainerCreateOptions) (client.ContainerCreateResult, error) {
	f.record("create")
	id, err := f.containerCreate(opts)
	return client.ContainerCreateResult{ID: id}, err
}

// CopyToContainer answers through copyTo.
func (f *fakeAPI) CopyToContainer(_ context.Context, id string, _ client.CopyToContainerOptions) (client.CopyToContainerResult, error) {
	f.record("copy")
	return client.CopyToContainerResult{}, f.copyTo(id)
}

// ContainerStart answers through containerStart.
func (f *fakeAPI) ContainerStart(_ context.Context, id string, _ client.ContainerStartOptions) (client.ContainerStartResult, error) {
	f.record("start")
	return client.ContainerStartResult{}, f.containerStart(id)
}

// ContainerRemove answers through containerRemove, keeping whether the
// anonymous volumes went too.
func (f *fakeAPI) ContainerRemove(_ context.Context, id string, opts client.ContainerRemoveOptions) (client.ContainerRemoveResult, error) {
	f.record("remove:" + id)
	f.mu.Lock()
	f.removedVolumes = opts.RemoveVolumes
	f.mu.Unlock()
	return client.ContainerRemoveResult{}, f.containerRemove(id)
}

// ContainerList answers through containerList.
func (f *fakeAPI) ContainerList(_ context.Context, opts client.ContainerListOptions) (client.ContainerListResult, error) {
	f.record("list")
	items, err := f.containerList(opts)
	return client.ContainerListResult{Items: items}, err
}

// ContainerInspect answers through containerInspect.
func (f *fakeAPI) ContainerInspect(_ context.Context, id string, _ client.ContainerInspectOptions) (client.ContainerInspectResult, error) {
	f.record("inspect")
	info, err := f.containerInspect(id)
	return client.ContainerInspectResult{Container: info}, err
}

// ContainerLogs answers through containerLogs.
func (f *fakeAPI) ContainerLogs(_ context.Context, id string, _ client.ContainerLogsOptions) (client.ContainerLogsResult, error) {
	f.record("logs")
	return f.containerLogs(id)
}

// ContainerPrune answers through containerPrune, keeping its filters.
func (f *fakeAPI) ContainerPrune(_ context.Context, opts client.ContainerPruneOptions) (client.ContainerPruneResult, error) {
	f.record("prune-containers")
	f.pruneFilters = opts.Filters
	return f.containerPrune()
}

// ImagePrune answers through imagePrune, keeping its filters.
func (f *fakeAPI) ImagePrune(_ context.Context, opts client.ImagePruneOptions) (client.ImagePruneResult, error) {
	f.record("prune-images")
	f.pruneFilters = opts.Filters
	return f.imagePrune()
}

// BuildCachePrune answers through cachePrune.
func (f *fakeAPI) BuildCachePrune(context.Context, client.BuildCachePruneOptions) (client.BuildCachePruneResult, error) {
	f.record("prune-cache")
	return f.cachePrune()
}

// VolumePrune answers through volumePrune, keeping its filters and All.
func (f *fakeAPI) VolumePrune(_ context.Context, opts client.VolumePruneOptions) (client.VolumePruneResult, error) {
	f.record("prune-volumes")
	f.pruneFilters, f.volumePruneAll = opts.Filters, opts.All
	return f.volumePrune()
}

// NetworkPrune answers through networkPrune, keeping its filters.
func (f *fakeAPI) NetworkPrune(_ context.Context, opts client.NetworkPruneOptions) (client.NetworkPruneResult, error) {
	f.record("prune-networks")
	f.pruneFilters = opts.Filters
	return f.networkPrune()
}

// DiskUsage answers through diskUsage.
func (f *fakeAPI) DiskUsage(context.Context, client.DiskUsageOptions) (client.DiskUsageResult, error) {
	f.record("disk-usage")
	return f.diskUsage()
}

// VolumeRemove answers with fail.
func (f *fakeAPI) VolumeRemove(context.Context, string, client.VolumeRemoveOptions) (client.VolumeRemoveResult, error) {
	f.record("volume-remove")
	return client.VolumeRemoveResult{}, f.fail
}

// NetworkInspect answers through networkInspect.
func (f *fakeAPI) NetworkInspect(_ context.Context, name string, _ client.NetworkInspectOptions) (client.NetworkInspectResult, error) {
	f.record("inspect-network")
	return f.networkInspect(name)
}

// NetworkCreate answers through networkCreate.
func (f *fakeAPI) NetworkCreate(_ context.Context, name string, opts client.NetworkCreateOptions) (client.NetworkCreateResult, error) {
	f.record("create-network")
	f.networkLabels, f.networkOptions = opts.Labels, opts.Options
	id, err := f.networkCreate(name)
	return client.NetworkCreateResult{ID: id}, err
}

// NetworkList answers through networkList.
func (f *fakeAPI) NetworkList(_ context.Context, opts client.NetworkListOptions) (client.NetworkListResult, error) {
	f.record("list-networks")
	return f.networkList(opts)
}

// NetworkRemove answers through networkRemove.
func (f *fakeAPI) NetworkRemove(_ context.Context, id string, _ client.NetworkRemoveOptions) (client.NetworkRemoveResult, error) {
	f.record("remove-network")
	return client.NetworkRemoveResult{}, f.networkRemove(id)
}

// ExecCreate answers exec id "exec1", or fail.
func (f *fakeAPI) ExecCreate(_ context.Context, _ string, opts client.ExecCreateOptions) (client.ExecCreateResult, error) {
	f.record("exec-create")
	f.mu.Lock()
	f.execOptions = append(f.execOptions, opts)
	f.mu.Unlock()
	return client.ExecCreateResult{ID: "exec1"}, f.fail
}

// ExecAttach answers through execAttach.
func (f *fakeAPI) ExecAttach(context.Context, string, client.ExecAttachOptions) (client.ExecAttachResult, error) {
	f.record("exec-attach")
	conn, err := f.execAttach()
	if err != nil {
		return client.ExecAttachResult{}, err
	}
	return client.ExecAttachResult{HijackedResponse: client.HijackedResponse{Conn: conn, Reader: bufio.NewReader(conn)}}, nil
}

// ExecInspect answers through execInspect.
func (f *fakeAPI) ExecInspect(context.Context, string, client.ExecInspectOptions) (client.ExecInspectResult, error) {
	f.record("exec-inspect")
	return f.execInspect()
}

// frame encodes payload as one stdout frame of the daemon's multiplexed stream.
func frame(payload string) []byte {
	hdr := make([]byte, 8)
	hdr[0] = 1
	binary.BigEndian.PutUint32(hdr[4:], uint32(len(payload)))
	return append(hdr, payload...)
}

// Info answers version "29.0" with the rootless option, or fail.
func (f *fakeAPI) Info(context.Context, client.InfoOptions) (client.SystemInfoResult, error) {
	f.record("info")
	return client.SystemInfoResult{Info: system.Info{ServerVersion: "29.0", SecurityOptions: []string{"name=rootless"}}}, f.fail
}

// CopyFromContainer answers an empty stream or fail.
func (f *fakeAPI) CopyFromContainer(context.Context, string, client.CopyFromContainerOptions) (client.CopyFromContainerResult, error) {
	f.record("copy-from")
	return client.CopyFromContainerResult{Content: io.NopCloser(strings.NewReader(""))}, f.fail
}

// ContainerStop answers with fail.
func (f *fakeAPI) ContainerStop(context.Context, string, client.ContainerStopOptions) (client.ContainerStopResult, error) {
	f.record("stop")
	return client.ContainerStopResult{}, f.fail
}

// ContainerPause answers with fail.
func (f *fakeAPI) ContainerPause(context.Context, string, client.ContainerPauseOptions) (client.ContainerPauseResult, error) {
	f.record("pause")
	return client.ContainerPauseResult{}, f.fail
}

// ContainerUnpause answers with fail.
func (f *fakeAPI) ContainerUnpause(context.Context, string, client.ContainerUnpauseOptions) (client.ContainerUnpauseResult, error) {
	f.record("unpause")
	return client.ContainerUnpauseResult{}, f.fail
}

// ContainerRestart answers with fail.
func (f *fakeAPI) ContainerRestart(context.Context, string, client.ContainerRestartOptions) (client.ContainerRestartResult, error) {
	f.record("restart")
	return client.ContainerRestartResult{}, f.fail
}

// ContainerWait reports waitCode and waitError, or fail on the error channel.
func (f *fakeAPI) ContainerWait(context.Context, string, client.ContainerWaitOptions) client.ContainerWaitResult {
	f.record("wait")
	results := make(chan container.WaitResponse, 1)
	errs := make(chan error, 1)
	if f.fail != nil {
		errs <- f.fail
	} else {
		resp := container.WaitResponse{StatusCode: f.waitCode}
		if f.waitError != "" {
			resp.Error = &container.WaitExitError{Message: f.waitError}
		}
		results <- resp
	}
	return client.ContainerWaitResult{Result: results, Error: errs}
}

// ImageList answers images or fail.
func (f *fakeAPI) ImageList(context.Context, client.ImageListOptions) (client.ImageListResult, error) {
	f.record("image-list")
	return client.ImageListResult{Items: slices.Clone(f.images)}, f.fail
}

// ImageRemove answers with fail, keeping its options.
func (f *fakeAPI) ImageRemove(_ context.Context, _ string, opts client.ImageRemoveOptions) (client.ImageRemoveResult, error) {
	f.record("image-remove")
	f.imageRemoved = opts
	return client.ImageRemoveResult{}, f.fail
}

// ImageBuild records its options, drains the context and answers
// buildStream, or fail.
func (f *fakeAPI) ImageBuild(_ context.Context, buildContext io.Reader, opts client.ImageBuildOptions) (client.ImageBuildResult, error) {
	f.record("build")
	f.mu.Lock()
	f.buildOptions = opts
	f.mu.Unlock()
	_, _ = io.Copy(io.Discard, buildContext)
	if f.fail != nil {
		return client.ImageBuildResult{}, f.fail
	}
	return client.ImageBuildResult{Body: io.NopCloser(strings.NewReader(f.buildStream))}, nil
}

// ExecResize answers with fail.
func (f *fakeAPI) ExecResize(context.Context, string, client.ExecResizeOptions) (client.ExecResizeResult, error) {
	f.record("resize")
	return client.ExecResizeResult{}, f.fail
}

// ContainerStats answers statsBody or fail.
func (f *fakeAPI) ContainerStats(context.Context, string, client.ContainerStatsOptions) (client.ContainerStatsResult, error) {
	f.record("stats")
	if f.fail != nil {
		return client.ContainerStatsResult{}, f.fail
	}
	return client.ContainerStatsResult{Body: io.NopCloser(strings.NewReader(f.statsBody))}, nil
}
