package docker

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"maps"
	"net"
	"net/http"
	"net/http/httptest"
	"net/netip"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"syscall"
	"testing"
	"time"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/build"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/api/types/image"
	"github.com/moby/moby/api/types/network"
	"github.com/moby/moby/api/types/volume"
	"github.com/moby/moby/client"
)

var errDaemon = errors.New("daemon failure")

// deployFake is a daemon whose image exists locally and whose create, copy
// and start all succeed unless a test overrides them.
func deployFake() *fakeAPI {
	return &fakeAPI{
		imageInspect:    func(string) error { return nil },
		containerCreate: func(client.ContainerCreateOptions) (string, error) { return "c1", nil },
		copyTo:          func(string) error { return nil },
		containerStart:  func(string) error { return nil },
		containerRemove: func(string) error { return nil },
	}
}

// TestDeployStartsAndUsesLocalImage checks a deploy with a local image never
// pulls it.
func TestDeployStartsAndUsesLocalImage(t *testing.T) {
	f := deployFake()
	id, err := newFakeClient(f).Deploy(context.Background(), ContainerSpec{Name: "n", Image: "heracles/n:1"})
	if err != nil || id != "c1" {
		t.Fatalf("Deploy = %q, %v", id, err)
	}
	if got := f.called(); got != "inspect-image create start" {
		t.Fatalf("calls = %q, want no pull", got)
	}
}

// TestDeployRollsBackOnCopyOrStartFailure checks a container that fails to
// have its files copied or start is removed.
func TestDeployRollsBackOnCopyOrStartFailure(t *testing.T) {
	for name, set := range map[string]func(*fakeAPI){
		"copy":  func(f *fakeAPI) { f.copyTo = func(string) error { return errDaemon } },
		"start": func(f *fakeAPI) { f.containerStart = func(string) error { return errDaemon } },
	} {
		t.Run(name, func(t *testing.T) {
			f := deployFake()
			set(f)
			spec := ContainerSpec{Name: "n", Image: "img", Files: []ContainerFile{{Path: "/a", Content: []byte("x")}}}
			if _, err := newFakeClient(f).Deploy(context.Background(), spec); !errors.Is(err, errDaemon) {
				t.Fatalf("Deploy = %v, want the daemon failure", err)
			}
			if !strings.HasSuffix(f.called(), "remove:c1") {
				t.Fatalf("calls = %q, want a rollback remove", f.called())
			}
		})
	}
}

// TestDeployReportsAFailedRollback checks a container the rollback could not
// remove is reported with the start failure, not dropped.
func TestDeployReportsAFailedRollback(t *testing.T) {
	errRemove := errors.New("remove refused")
	f := deployFake()
	f.containerStart = func(string) error { return errDaemon }
	f.containerRemove = func(string) error { return errRemove }
	_, err := newFakeClient(f).Deploy(context.Background(), ContainerSpec{Name: "n", Image: "img"})
	if !errors.Is(err, errDaemon) || !errors.Is(err, errRemove) {
		t.Fatalf("Deploy = %v, want both the start and the rollback failure", err)
	}
}

// TestDeployRollbackHasALimit checks a deploy whose deadline passed on a daemon
// that hangs returns within the stop grace period: the removal of the created
// container outlives the request, but not for ever.
func TestDeployRollbackHasALimit(t *testing.T) {
	release := make(chan struct{})
	removals := make(chan struct{}, 1)
	daemon := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		switch {
		case r.URL.Path == "/_ping":
			w.Header().Set("Api-Version", "1.47")
			return
		case strings.HasSuffix(r.URL.Path, "/containers/create"):
			w.WriteHeader(http.StatusCreated)
			_, _ = io.WriteString(w, `{"Id":"c1"}`)
			return
		case strings.HasSuffix(r.URL.Path, "/json"):
			_, _ = io.WriteString(w, `{"Id":"sha256:i1"}`)
			return
		case r.Method == http.MethodDelete:
			removals <- struct{}{}
		}
		select {
		case <-release:
		case <-r.Context().Done():
		}
	}))
	defer daemon.Close()
	defer close(release)
	ctx, cancel := context.WithTimeout(t.Context(), 100*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, err := clientAt(t, "tcp://"+strings.TrimPrefix(daemon.URL, "http://")).Deploy(ctx, ContainerSpec{Name: "x", Image: "img"})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) || len(removals) != 1 {
			t.Fatalf("Deploy = %v after %d removals, want the deadline and one removal tried", err, len(removals))
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Deploy is still blocked long after its deadline")
	}
}

// TestDeployRefusesInvalidSpec checks nothing reaches the daemon for an invalid spec.
func TestDeployRefusesInvalidSpec(t *testing.T) {
	f := deployFake()
	if _, err := newFakeClient(f).Deploy(context.Background(), ContainerSpec{Name: "n"}); err == nil {
		t.Fatal("Deploy(no image) = nil error")
	}
	if f.called() != "" {
		t.Fatalf("calls = %q, want none", f.called())
	}
}

// TestEnsureImage covers the pull policy: a local image is used unless
// always is set, a missing one is pulled, and a failed forced pull falls back
// to the local copy.
func TestEnsureImage(t *testing.T) {
	notFound := func(string) error { return cerrdefs.ErrNotFound }
	present := func(string) error { return nil }
	okPull := func(string) (io.ReadCloser, error) { return io.NopCloser(strings.NewReader("{}")), nil }
	failPull := func(string) (io.ReadCloser, error) { return nil, errDaemon }
	cases := map[string]struct {
		inspect func(string) error
		pull    func(string) (io.ReadCloser, error)
		always  bool
		calls   string
		wantErr bool
	}{
		"local kept":             {present, nil, false, "inspect-image", false},
		"missing pulled":         {notFound, okPull, false, "inspect-image pull", false},
		"missing pull fails":     {notFound, failPull, false, "inspect-image pull", true},
		"always pulls":           {present, okPull, true, "inspect-image pull", false},
		"always falls back":      {present, failPull, true, "inspect-image pull", false},
		"inspect daemon failure": {func(string) error { return errDaemon }, nil, false, "inspect-image", true},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeAPI{imageInspect: tc.inspect, imagePull: tc.pull}
			err := newFakeClient(f).EnsureImage(context.Background(), "heracles/x:1", tc.always)
			if (err != nil) != tc.wantErr || f.called() != tc.calls {
				t.Fatalf("EnsureImage = %v, calls %q; want err=%v calls %q", err, f.called(), tc.wantErr, tc.calls)
			}
		})
	}
}

// TestRemoveByLabelsContinuesPastFailure checks one stuck container does not
// stop the sweep, its error is returned, and every label is a filter term.
func TestRemoveByLabelsContinuesPastFailure(t *testing.T) {
	var filter client.Filters
	f := &fakeAPI{
		containerList: func(opts client.ContainerListOptions) ([]container.Summary, error) {
			filter = opts.Filters
			return []container.Summary{{ID: "a"}, {ID: "b"}, {ID: "c"}}, nil
		},
		containerRemove: func(id string) error {
			if id == "b" {
				return errDaemon
			}
			return nil
		},
	}
	n, err := newFakeClient(f).RemoveByLabels(context.Background(), map[string]string{ScenarioLabel: "s1", HomeLabel: "h1"})
	if n != 2 || !errors.Is(err, errDaemon) {
		t.Fatalf("RemoveByLabels = %d, %v; want 2 and the failure", n, err)
	}
	if want := map[string]bool{"heracles.scenario=s1": true, "heracles.home=h1": true}; !reflect.DeepEqual(filter["label"], want) {
		t.Fatalf("filter = %v, want label terms %v", filter, want)
	}
}

// TestLabelFilters checks an empty value matches any value of the key and
// every label becomes its own term, which the daemon ANDs.
func TestLabelFilters(t *testing.T) {
	got := labelFilters(map[string]string{"k": "", "a": "v"})
	if want := map[string]bool{"k": true, "a=v": true}; !reflect.DeepEqual(got["label"], want) {
		t.Errorf("labelFilters = %v, want label terms %v", got, want)
	}
}

// TestLiveHomes checks the homes are those the labels of containers and
// networks carry, that only Heracles resources are listed, and that a failing
// list is returned.
func TestLiveHomes(t *testing.T) {
	var containerFilter, networkFilter client.Filters
	f := &fakeAPI{
		containerList: func(opts client.ContainerListOptions) ([]container.Summary, error) {
			containerFilter = opts.Filters
			return []container.Summary{
				{ID: "a", Labels: map[string]string{ScenarioLabel: "s", HomeLabel: "h1"}},
				{ID: "b", Labels: map[string]string{ScenarioLabel: "s", HomeLabel: "h1"}},
				{ID: "c", Labels: map[string]string{ScenarioLabel: "s", HomeLabel: "h2"}},
			}, nil
		},
		networkList: func(opts client.NetworkListOptions) (client.NetworkListResult, error) {
			networkFilter = opts.Filters
			return client.NetworkListResult{Items: []network.Summary{
				{Network: network.Network{ID: "n1", Labels: map[string]string{HomeLabel: "h2"}}},
				{Network: network.Network{ID: "n3", Labels: map[string]string{HomeLabel: "h3"}}},
			}}, nil
		},
	}
	got, err := newFakeClient(f).LiveHomes(context.Background())
	if err != nil {
		t.Fatalf("LiveHomes: %v", err)
	}
	want := map[string]bool{"h1": true, "h2": true, "h3": true}
	if !reflect.DeepEqual(got, want) {
		t.Fatalf("LiveHomes = %+v, want %+v", got, want)
	}
	if !containerFilter["label"][HomeLabel] || !networkFilter["label"][HomeLabel] {
		t.Fatalf("filters = %v and %v, want the Heracles markers", containerFilter, networkFilter)
	}

	f.networkList = func(client.NetworkListOptions) (client.NetworkListResult, error) {
		return client.NetworkListResult{}, errDaemon
	}
	if _, err := newFakeClient(f).LiveHomes(context.Background()); !errors.Is(err, errDaemon) {
		t.Fatalf("LiveHomes with a failing network list = %v", err)
	}
	f.containerList = func(client.ContainerListOptions) ([]container.Summary, error) { return nil, errDaemon }
	if _, err := newFakeClient(f).LiveHomes(context.Background()); !errors.Is(err, errDaemon) {
		t.Fatalf("LiveHomes with a failing container list = %v", err)
	}
}

// TestPruneEachKind checks each kind calls its own prune, widens the image
// prune to every unused image and the volume prune to named volumes, counts
// what went, and leaves out the containers and networks that carry a home
// label: a scenario's stopped nodes, and its network before its nodes start.
func TestPruneEachKind(t *testing.T) {
	f := &fakeAPI{
		containerPrune: func() (client.ContainerPruneResult, error) {
			return client.ContainerPruneResult{Report: container.PruneReport{ContainersDeleted: []string{"a", "b"}, SpaceReclaimed: 10}}, nil
		},
		imagePrune: func() (client.ImagePruneResult, error) {
			return client.ImagePruneResult{Report: image.PruneReport{ImagesDeleted: []image.DeleteResponse{{Untagged: "x:1"}, {Deleted: "x"}, {Deleted: "layer"}}, SpaceReclaimed: 7}}, nil
		},
		volumePrune: func() (client.VolumePruneResult, error) {
			return client.VolumePruneResult{Report: volume.PruneReport{VolumesDeleted: []string{"v"}, SpaceReclaimed: 3}}, nil
		},
		networkPrune: func() (client.NetworkPruneResult, error) {
			return client.NetworkPruneResult{Report: network.PruneReport{NetworksDeleted: []string{"n1", "n2"}}}, nil
		},
		cachePrune: func() (client.BuildCachePruneResult, error) {
			return client.BuildCachePruneResult{Report: build.CachePruneReport{CachesDeleted: []string{"r1", "r2", "r3"}, SpaceReclaimed: 5}}, nil
		},
	}
	// The report's three records are one image: its tag, itself and a layer
	f.images = []image.Summary{{ID: "used"}, {ID: "x"}}
	c := newFakeClient(f)
	ctx := context.Background()
	for _, tc := range []struct {
		kind ResourceKind
		want PruneResult
	}{
		{KindContainers, PruneResult{Deleted: 2, SpaceReclaimedBytes: 10}},
		{KindImages, PruneResult{Deleted: 1, SpaceReclaimedBytes: 7}},
		{KindVolumes, PruneResult{Deleted: 1, SpaceReclaimedBytes: 3}},
		{KindNetworks, PruneResult{Deleted: 2}},
		{KindBuildCache, PruneResult{Deleted: 3, SpaceReclaimedBytes: 5}},
	} {
		f.pruneFilters = nil
		got, err := c.Prune(ctx, tc.kind)
		if err != nil || got != tc.want {
			t.Fatalf("Prune(%s) = %+v, %v; want %+v", tc.kind, got, err, tc.want)
		}
		if owned := tc.kind == KindContainers || tc.kind == KindNetworks; f.pruneFilters["label!"][HomeLabel] != owned {
			t.Fatalf("Prune(%s) filters = %v; want the home label left out: %v", tc.kind, f.pruneFilters, owned)
		}
		if tc.kind == KindImages && !f.pruneFilters["dangling"]["false"] {
			t.Fatalf("image prune filters %v, want every unused image (dangling=false)", f.pruneFilters)
		}
	}
	if !f.volumePruneAll {
		t.Fatal("the volume prune left named volumes out")
	}
}

// TestPruneFailures checks an unknown kind is refused before any daemon call,
// and a daemon failure is wrapped.
func TestPruneFailures(t *testing.T) {
	f := &fakeAPI{networkPrune: func() (client.NetworkPruneResult, error) { return client.NetworkPruneResult{}, errDaemon }}
	c := newFakeClient(f)
	ctx := context.Background()
	if _, err := c.Prune(ctx, "everything"); err == nil {
		t.Fatal("an unknown kind was pruned")
	}
	if f.called() != "" {
		t.Fatalf("a refused prune reached the daemon: %q", f.called())
	}
	if _, err := c.Prune(ctx, KindNetworks); !errors.Is(err, errDaemon) {
		t.Fatalf("Prune(networks) = %v, want the daemon failure", err)
	}
}

// TestHostInventory checks every kind is mapped with its size, use,
// ownership and the scenario and node its labels name, the daemon's own
// networks are marked builtin, and a failure of either daemon call is
// returned.
func TestHostInventory(t *testing.T) {
	usage := client.DiskUsageResult{
		Containers: client.ContainersDiskUsage{Items: []container.Summary{
			{
				ID: "abc", Names: []string{"/heracles-s-n"}, Labels: map[string]string{ScenarioLabel: "s", NodeLabel: "n", HomeLabel: "h1"}, State: "running", SizeRw: 64,
				NetworkSettings: &container.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{"heracles-s": {NetworkID: "n2"}, "gone": nil}},
			},
			{
				ID: "def", Names: []string{"/other"}, State: "exited", SizeRw: 5,
				NetworkSettings: &container.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{"idle": {NetworkID: "n3"}}},
			},
			{
				ID: "jkl", Names: []string{"/frozen"}, State: "paused", SizeRw: 11,
				NetworkSettings: &container.NetworkSettingsSummary{Networks: map[string]*network.EndpointSettings{"held": {NetworkID: "n4"}}},
			},
			{ID: "ghi", Names: []string{"/heracles-s-off"}, Labels: map[string]string{ScenarioLabel: "s", HomeLabel: "h1"}, State: "exited", SizeRw: 7},
		}, TotalSize: 76, Reclaimable: 12},
		Images: client.ImagesDiskUsage{Items: []image.Summary{
			{ID: "i1", RepoTags: []string{"a/b:latest", "b:2"}, Labels: map[string]string{ImageLabel: "true"}, Size: 100, Containers: 2},
			{ID: "i2", Labels: map[string]string{ImageLabel: "true"}, Containers: -1},
			{ID: "i3", RepoTags: []string{"heracles/theirs:3"}},
		}, TotalSize: 130, Reclaimable: 30},
		Volumes: client.VolumesDiskUsage{Items: []volume.Volume{
			{Name: "data", Driver: "local", UsageData: &volume.UsageData{Size: 42, RefCount: 1}},
			{Name: "remote", Driver: "nfs"},
		}, TotalSize: 42, Reclaimable: 1},
		BuildCache: client.BuildCacheDiskUsage{TotalSize: 900, Reclaimable: 600, Items: []build.CacheRecord{{ID: "r1"}, {ID: "r2"}}},
	}
	nets := []network.Summary{
		{Network: network.Network{ID: "n1", Name: "bridge", Driver: "bridge"}},
		{Network: network.Network{ID: "n2", Name: "heracles-s", Driver: "bridge", Labels: map[string]string{ScenarioLabel: "s", HomeLabel: "h1"}}},
		{Network: network.Network{ID: "n3", Name: "idle", Driver: "bridge"}},
		{Network: network.Network{ID: "n4", Name: "held", Driver: "bridge"}},
	}
	f := &fakeAPI{
		diskUsage: func() (client.DiskUsageResult, error) { return usage, nil },
		networkList: func(client.NetworkListOptions) (client.NetworkListResult, error) {
			return client.NetworkListResult{Items: nets}, nil
		},
	}
	got, err := newFakeClient(f).HostInventory(context.Background())
	if err != nil {
		t.Fatalf("HostInventory: %v", err)
	}
	if c := got.Containers; len(c) != 4 || c[0].Name != "heracles-s-n" || c[0].SizeBytes != 64 || c[0].State != StatusRunning ||
		c[0].Scenario != "s" || c[0].Node != "n" || c[0].Home != "h1" || c[1].Scenario != "" || c[1].Node != "" || c[1].Home != "" {
		t.Fatalf("containers = %+v", c)
	}
	img := got.Images
	if len(img) != 3 || !img[0].IsHeracles || !img[0].InUse || !slices.Equal(img[0].Tags, []string{"a/b:latest", "b:2"}) ||
		!img[1].IsHeracles || img[1].InUse || len(img[1].Tags) != 0 || img[2].IsHeracles {
		t.Fatalf("images = %+v", img)
	}
	if v := got.Volumes; len(v) != 2 || v[0].SizeBytes != 42 || !v[0].InUse || v[1].SizeBytes != -1 || v[1].InUse {
		t.Fatalf("volumes = %+v", v)
	}
	// Only the networks a live container, frozen or not, is attached to are in use
	if n := got.Networks; len(n) != 4 || n[2].InUse || !n[3].InUse || !n[0].Builtin || n[0].Home != "" || n[1].Builtin ||
		n[0].Scenario != "" || n[0].InUse || n[1].Scenario != "s" || n[1].Home != "h1" || !n[1].InUse {
		t.Fatalf("networks = %+v", n)
	}
	// The totals are the daemon's, except that a scenario's stopped node is kept
	if got.ContainerSpace != (DiskSpace{76, 5}) || got.ImageSpace != (DiskSpace{130, 30}) || got.VolumeSpace != (DiskSpace{42, 1}) ||
		got.BuildCacheSpace != (DiskSpace{900, 600}) || got.BuildCacheRecords != 2 {
		t.Fatalf("totals = %+v", got)
	}

	f.networkList = func(client.NetworkListOptions) (client.NetworkListResult, error) {
		return client.NetworkListResult{}, errDaemon
	}
	if _, err := newFakeClient(f).HostInventory(context.Background()); !errors.Is(err, errDaemon) {
		t.Fatalf("HostInventory with a failing network list = %v", err)
	}
	f.diskUsage = func() (client.DiskUsageResult, error) { return client.DiskUsageResult{}, errDaemon }
	if _, err := newFakeClient(f).HostInventory(context.Background()); !errors.Is(err, errDaemon) {
		t.Fatalf("HostInventory with a failing disk usage = %v", err)
	}
}

// bridgeIPAM is a network IPAM with one IPv4 subnet.
var bridgeIPAM = network.IPAM{Config: []network.IPAMConfig{{Subnet: netip.MustParsePrefix("172.30.0.0/16"), Gateway: netip.MustParseAddr("172.30.0.1")}}}

// inspected is a network inspect answer.
func inspected(id, driver string, ipam network.IPAM) client.NetworkInspectResult {
	var r client.NetworkInspectResult
	r.Network.ID, r.Network.Driver, r.Network.IPAM = id, driver, ipam
	return r
}

// demoLabels are the owner labels the EnsureNetwork tests pass.
var demoLabels = map[string]string{ScenarioLabel: "demo", HomeLabel: "h1"}

// testNetworkID is the id of the network the EnsureNetwork tests inspect, and
// wantNetwork what they expect of it.
const testNetworkID = "0123456789abcdef0123456789abcdef"

var wantNetwork = Network{
	ID: testNetworkID, Subnet: netip.MustParsePrefix("172.30.0.0/16"), Gateway: netip.MustParseAddr("172.30.0.1"), Bridge: "br-0123456789ab",
}

// TestEnsureNetwork covers reuse of a valid network, refusal of a foreign
// one, and creation of a missing one.
func TestEnsureNetwork(t *testing.T) {
	t.Run("reuse", func(t *testing.T) {
		f := &fakeAPI{networkInspect: func(string) (client.NetworkInspectResult, error) {
			return inspected(testNetworkID, "bridge", bridgeIPAM), nil
		}}
		n, err := newFakeClient(f).EnsureNetwork(context.Background(), "net", demoLabels)
		if err != nil || n != wantNetwork || f.called() != "inspect-network" {
			t.Fatalf("EnsureNetwork = %+v %v, calls %q", n, err, f.called())
		}
	})
	t.Run("foreign refused", func(t *testing.T) {
		f := &fakeAPI{networkInspect: func(string) (client.NetworkInspectResult, error) {
			return inspected("n1", "macvlan", network.IPAM{}), nil
		}}
		if _, err := newFakeClient(f).EnsureNetwork(context.Background(), "net", demoLabels); err == nil {
			t.Fatal("EnsureNetwork adopted a macvlan network")
		}
	})
	t.Run("create", func(t *testing.T) {
		first := true
		f := &fakeAPI{
			networkInspect: func(string) (client.NetworkInspectResult, error) {
				if first {
					first = false
					return client.NetworkInspectResult{}, cerrdefs.ErrNotFound
				}
				return inspected(testNetworkID, "bridge", bridgeIPAM), nil
			},
			networkCreate: func(string) (string, error) { return testNetworkID, nil },
		}
		n, err := newFakeClient(f).EnsureNetwork(context.Background(), "net", demoLabels)
		if err != nil || n != wantNetwork {
			t.Fatalf("EnsureNetwork = %+v %v", n, err)
		}
		// Its owner is all the sweep goes by
		if !reflect.DeepEqual(f.networkLabels, demoLabels) {
			t.Fatalf("created network labels = %v, want %v", f.networkLabels, demoLabels)
		}
		// No packet passes between its containers, from their first moment on
		if want := map[string]string{"com.docker.network.bridge.enable_icc": "false"}; !reflect.DeepEqual(f.networkOptions, want) {
			t.Fatalf("created network options = %v, want %v", f.networkOptions, want)
		}
	})
}

// TestRemoveNetworkToleratesGone checks a missing network counts as removed.
func TestRemoveNetworkToleratesGone(t *testing.T) {
	f := &fakeAPI{networkRemove: func(string) error { return cerrdefs.ErrNotFound }}
	c := newFakeClient(f)
	if err := c.RemoveNetwork(context.Background(), "n1"); err != nil {
		t.Fatalf("RemoveNetwork(gone) = %v", err)
	}
}

// TestRemoveNetworksByLabels checks it removes every listed network, filters by
// the label, counts only the successes and reports the first failure while
// still attempting the rest.
func TestRemoveNetworksByLabels(t *testing.T) {
	var listed client.Filters
	var removed []string
	f := &fakeAPI{
		networkList: func(opts client.NetworkListOptions) (client.NetworkListResult, error) {
			listed = opts.Filters
			return client.NetworkListResult{Items: []network.Summary{
				{Network: network.Network{ID: "n1"}},
				{Network: network.Network{ID: "n2"}},
				{Network: network.Network{ID: "n3"}},
			}}, nil
		},
		networkRemove: func(id string) error {
			removed = append(removed, id)
			if id == "n2" {
				return errDaemon
			}
			return nil
		},
	}
	c := newFakeClient(f)
	n, err := c.RemoveNetworksByLabels(context.Background(), map[string]string{ScenarioLabel: ""})
	if !errors.Is(err, errDaemon) {
		t.Fatalf("RemoveNetworksByLabels error = %v, want the daemon failure", err)
	}
	if n != 2 {
		t.Fatalf("removed = %d, want 2 (n2 failed)", n)
	}
	if len(removed) != 3 {
		t.Fatalf("attempted removes = %v, want all three tried", removed)
	}
	if _, ok := listed["label"][ScenarioLabel]; !ok {
		t.Fatalf("list filter = %v, want label %s", listed, ScenarioLabel)
	}
}

// TestRemoveNetworksByLabelsListFailure checks a list failure is returned and
// removes nothing.
func TestRemoveNetworksByLabelsListFailure(t *testing.T) {
	f := &fakeAPI{networkList: func(client.NetworkListOptions) (client.NetworkListResult, error) {
		return client.NetworkListResult{}, errDaemon
	}}
	if n, err := newFakeClient(f).RemoveNetworksByLabels(context.Background(), map[string]string{HomeLabel: ""}); n != 0 || !errors.Is(err, errDaemon) {
		t.Fatalf("RemoveNetworksByLabels = %d, %v; want 0 and the daemon failure", n, err)
	}
}

// execFake serves output then closes, with the given inspect answers in turn.
func execFake(output string, inspects ...client.ExecInspectResult) *fakeAPI {
	i := 0
	return &fakeAPI{
		execAttach: func() (net.Conn, error) {
			server, conn := net.Pipe()
			go func() {
				_, _ = server.Write(frame(output))
				_ = server.Close()
			}()
			return conn, nil
		},
		execInspect: func() (client.ExecInspectResult, error) {
			r := inspects[min(i, len(inspects)-1)]
			i++
			return r, nil
		},
	}
}

// TestExecWaitsForRecordedExit checks an exit the daemon records after the
// output ends is still reported.
func TestExecWaitsForRecordedExit(t *testing.T) {
	f := execFake("hi\n", client.ExecInspectResult{Running: true}, client.ExecInspectResult{ExitCode: 3})
	code, out, err := newFakeClient(f).Exec(context.Background(), "c1", []string{"true"})
	if err != nil || code != 3 || out != "hi\n" {
		t.Fatalf("Exec = %d %q %v, want 3 \"hi\\n\"", code, out, err)
	}
}

// TestExecKeepsTheOutputTail checks an output over maxExecOutputBytes keeps
// at most its last bytes, starting on a whole rune, behind a note saying how many
// earlier bytes were dropped; a shorter one comes back whole.
func TestExecKeepsTheOutputTail(t *testing.T) {
	head := strings.Repeat("\u00e9", maxExecOutputBytes)
	exact := strings.Repeat("x", maxExecOutputBytes)
	cases := []struct {
		name, output, want string
	}{
		{"exactly the bound", exact, exact},
		{"just over the bound", exact + "yz", fmt.Sprintf(truncatedOutputNote, 2) + exact[2:] + "yz"},
		// The tail would start inside a two-byte rune: one more byte goes.
		{"over the bound, cut inside a rune", head + "ok\n",
			fmt.Sprintf(truncatedOutputNote, maxExecOutputBytes+4) + head[maxExecOutputBytes+4:] + "ok\n"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, out, err := newFakeClient(execFake(c.output, client.ExecInspectResult{})).Exec(context.Background(), "c1", []string{"true"})
			if err != nil || out != c.want {
				t.Fatalf("Exec = %d bytes %.60q..., %v; want %d bytes %.60q...", len(out), out, err, len(c.want), c.want)
			}
		})
	}
}

// TestExecHonoursContext checks a command that never ends is released when
// ctx expires.
func TestExecHonoursContext(t *testing.T) {
	f := &fakeAPI{execAttach: func() (net.Conn, error) {
		_, conn := net.Pipe()
		return conn, nil
	}}
	ctx, cancel := context.WithTimeout(context.Background(), 50*time.Millisecond)
	defer cancel()
	done := make(chan error, 1)
	go func() {
		_, _, err := newFakeClient(f).Exec(ctx, "c1", []string{"sleep", "inf"})
		done <- err
	}()
	select {
	case err := <-done:
		if !errors.Is(err, context.DeadlineExceeded) {
			t.Fatalf("Exec = %v, want deadline exceeded", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("Exec did not return after its context expired")
	}
}

// blockingStream is a log stream that blocks until closed.
type blockingStream struct{ closed chan struct{} }

// Read blocks until Close.
func (b *blockingStream) Read([]byte) (int, error) {
	<-b.closed
	return 0, io.EOF
}

// Close unblocks Read.
func (b *blockingStream) Close() error {
	select {
	case <-b.closed:
	default:
		close(b.closed)
	}
	return nil
}

// TestLogsDemuxesAndClosesStream checks frames are stripped, and closing the
// reader of an idle follow closes the daemon stream.
func TestLogsDemuxesAndClosesStream(t *testing.T) {
	f := &fakeAPI{containerLogs: func(string) (io.ReadCloser, error) {
		return io.NopCloser(strings.NewReader(string(frame("a\n")) + string(frame("b\n")))), nil
	}}
	rc, err := newFakeClient(f).Logs(context.Background(), "c1", false, 5)
	if err != nil {
		t.Fatal(err)
	}
	got, _ := io.ReadAll(rc)
	if string(got) != "a\nb\n" {
		t.Fatalf("logs = %q", got)
	}

	idle := &blockingStream{closed: make(chan struct{})}
	f.containerLogs = func(string) (io.ReadCloser, error) { return idle, nil }
	rc, err = newFakeClient(f).Logs(context.Background(), "c1", true, 0)
	if err != nil {
		t.Fatal(err)
	}
	_ = rc.Close()
	select {
	case <-idle.closed:
	case <-time.After(5 * time.Second):
		t.Fatal("closing the reader left the daemon stream open")
	}
}

// TestInspect checks what is read of a running container, its image and its
// namespace path among it, and that one with no process has no namespace.
func TestInspect(t *testing.T) {
	pid := 42
	f := &fakeAPI{containerInspect: func(string) (container.InspectResponse, error) {
		return container.InspectResponse{
			Config: &container.Config{Image: "heracles/node:1"},
			State:  &container.State{Status: "running", Pid: pid, ExitCode: 0},
			NetworkSettings: &container.NetworkSettings{Networks: map[string]*network.EndpointSettings{
				"n": {IPAddress: netip.MustParseAddr("172.30.0.2")},
			}},
		}, nil
	}}
	c := newFakeClient(f)
	st, err := c.Inspect(context.Background(), "c1")
	if want := (ContainerState{State: StatusRunning, IP: "172.30.0.2", Image: "heracles/node:1", Netns: "/proc/42/ns/net"}); err != nil || st != want {
		t.Fatalf("Inspect = %+v, %v; want %+v", st, err, want)
	}
	pid = 0
	if st, err := c.Inspect(context.Background(), "c1"); err != nil || st.Netns != "" {
		t.Fatalf("Inspect of a container with no process = %+v, %v; want no namespace", st, err)
	}
}

// TestSimpleCallsWrapDaemonErrors checks each single-call method returns
// the daemon's failure, and succeeds when the daemon does.
func TestSimpleCallsWrapDaemonErrors(t *testing.T) {
	ctx := context.Background()
	calls := map[string]func(*Client) error{
		"info": func(c *Client) error {
			version, options, err := c.ServerInfo(ctx)
			if err == nil && (version != "29.0" || len(options) != 1 || options[0] != "name=rootless") {
				return fmt.Errorf("ServerInfo = %q, %v", version, options)
			}
			return err
		},
		"copy": func(c *Client) error {
			rc, err := c.CopyFrom(ctx, "c1", "/x")
			if err == nil {
				_ = rc.Close()
			}
			return err
		},
		"stop":    func(c *Client) error { return c.Stop(ctx, "c1") },
		"restart": func(c *Client) error { return c.Restart(ctx, "c1") },
		"pause":   func(c *Client) error { return c.Pause(ctx, "c1") },
		"unpause": func(c *Client) error { return c.Unpause(ctx, "c1") },
		"wait":    func(c *Client) error { _, err := c.Wait(ctx, "c1"); return err },
	}
	for name, call := range calls {
		t.Run(name, func(t *testing.T) {
			if err := call(newFakeClient(&fakeAPI{})); err != nil {
				t.Fatalf("success path = %v", err)
			}
			if err := call(newFakeClient(&fakeAPI{fail: errDaemon})); !errors.Is(err, errDaemon) {
				t.Fatalf("failure path = %v, want the daemon failure", err)
			}
		})
	}
}

// TestRemoveFailure checks a failed remove is reported.
func TestRemoveFailure(t *testing.T) {
	f := &fakeAPI{containerRemove: func(string) error { return errDaemon }}
	if err := newFakeClient(f).Remove(context.Background(), "c1"); !errors.Is(err, errDaemon) {
		t.Fatalf("Remove = %v", err)
	}
	f.containerRemove = func(string) error { return nil }
	if err := newFakeClient(f).Remove(context.Background(), "c1"); err != nil {
		t.Fatalf("Remove = %v", err)
	}
}

// TestRemoveTakesAnonymousVolumes checks a container's anonymous volumes go
// with it: nothing would ever mount them again.
func TestRemoveTakesAnonymousVolumes(t *testing.T) {
	f := &fakeAPI{containerRemove: func(string) error { return nil }}
	if err := newFakeClient(f).Remove(context.Background(), "c1"); err != nil || !f.removedVolumes {
		t.Fatalf("Remove = %v, volumes removed %v; want them gone", err, f.removedVolumes)
	}
}

// TestStopRemoveTolerateGone checks a container already gone counts as
// stopped and removed, so a retried cleanup converges.
func TestStopRemoveTolerateGone(t *testing.T) {
	f := &fakeAPI{fail: cerrdefs.ErrNotFound, containerRemove: func(string) error { return cerrdefs.ErrNotFound }}
	c := newFakeClient(f)
	if err := c.Stop(context.Background(), "c1"); err != nil {
		t.Fatalf("Stop(gone) = %v", err)
	}
	if err := c.Remove(context.Background(), "c1"); err != nil {
		t.Fatalf("Remove(gone) = %v", err)
	}
}

// TestPauseFreezesWithoutStopping checks Pause and Unpause reach the
// daemon's pause and unpause, never a stop.
func TestPauseFreezesWithoutStopping(t *testing.T) {
	f := &fakeAPI{}
	c := newFakeClient(f)
	if err := c.Pause(context.Background(), "c1"); err != nil {
		t.Fatalf("Pause = %v", err)
	}
	if err := c.Unpause(context.Background(), "c1"); err != nil {
		t.Fatalf("Unpause = %v", err)
	}
	if got := f.called(); got != "pause unpause" {
		t.Fatalf("daemon calls = %q, want pause then unpause", got)
	}
}

// TestWaitReportsExitCode checks the exit status is returned.
func TestWaitReportsExitCode(t *testing.T) {
	code, err := newFakeClient(&fakeAPI{waitCode: 7}).Wait(context.Background(), "c1")
	if err != nil || code != 7 {
		t.Fatalf("Wait = %d, %v", code, err)
	}
}

// TestWaitEndedByCallerReturnsCause checks a wait the caller cancels returns
// the cancellation cause, not the daemon's error.
func TestWaitEndedByCallerReturnsCause(t *testing.T) {
	cause := errors.New("scenario destroyed")
	ctx, cancel := context.WithCancelCause(context.Background())
	cancel(cause)
	_, err := newFakeClient(&fakeAPI{fail: context.Canceled}).Wait(ctx, "c1")
	if !errors.Is(err, cause) {
		t.Fatalf("Wait(cancelled) = %v, want %v", err, cause)
	}
}

// TestBuild covers a successful inline build handing each output line to
// the spec's Output, a failed step, a daemon refusal and an invalid spec.
func TestBuild(t *testing.T) {
	ctx := context.Background()
	spec := BuildSpec{Tag: "heracles/x:1", Dockerfile: "FROM scratch"}
	var lines []string
	withOutput := spec
	withOutput.Output = func(line string) { lines = append(lines, line) }
	if err := newFakeClient(&fakeAPI{buildStream: `{"stream":"Step 1/1 : FROM scratch\n"}{"stream":"ok\n"}`}).Build(ctx, withOutput); err != nil {
		t.Fatalf("Build = %v", err)
	}
	if !slices.Equal(lines, []string{"Step 1/1 : FROM scratch", "ok"}) {
		t.Fatalf("output lines = %q, want both stream lines", lines)
	}
	if err := newFakeClient(&fakeAPI{buildStream: `{"stream":"ok"}`}).Build(ctx, spec); err != nil {
		t.Fatalf("Build without Output = %v", err)
	}
	if err := newFakeClient(&fakeAPI{buildStream: `{"error":"boom"}`}).Build(ctx, spec); err == nil || !strings.Contains(err.Error(), "boom") {
		t.Fatalf("Build(failed step) = %v", err)
	}
	if err := newFakeClient(&fakeAPI{fail: errDaemon}).Build(ctx, spec); !errors.Is(err, errDaemon) {
		t.Fatalf("Build(daemon refusal) = %v", err)
	}
	f := &fakeAPI{}
	if err := newFakeClient(f).Build(ctx, BuildSpec{Tag: "t"}); err == nil || f.called() != "" {
		t.Fatalf("Build(invalid) = %v, calls %q", err, f.called())
	}
}

// TestBuildPassesArgs checks the spec's build arguments reach the daemon by
// name and value, and a spec without any sends none.
func TestBuildPassesArgs(t *testing.T) {
	ctx := context.Background()
	f := &fakeAPI{buildStream: `{"stream":"ok"}`}
	spec := BuildSpec{Tag: "t", Dockerfile: "FROM scratch", Args: map[string]string{"A": "1", "B": "two"}}
	if err := newFakeClient(f).Build(ctx, spec); err != nil {
		t.Fatalf("Build = %v", err)
	}
	got := map[string]string{}
	for name, value := range f.buildOptions.BuildArgs {
		got[name] = *value
	}
	if !maps.Equal(got, spec.Args) {
		t.Fatalf("build args = %v, want %v", got, spec.Args)
	}
	spec.Args = nil
	if err := newFakeClient(f).Build(ctx, spec); err != nil || f.buildOptions.BuildArgs != nil {
		t.Fatalf("Build without args = %v, args %v", err, f.buildOptions.BuildArgs)
	}
}

// shellFake serves a shell's exec over the first connection, whose process is the
// test's own, and the exec that ends the shell over the second.
func shellFake(shell, ending net.Conn) *fakeAPI {
	conns := []net.Conn{shell, ending}
	inspects := []client.ExecInspectResult{{}, {Running: true}, {Running: true, PID: os.Getpid()}}
	return &fakeAPI{
		execAttach: func() (net.Conn, error) {
			conn := conns[0]
			conns = conns[1:]
			return conn, nil
		},
		execInspect: func() (client.ExecInspectResult, error) {
			r := inspects[0]
			inspects = inspects[1:]
			return r, nil
		},
	}
}

// TestOpenShellSession checks a shell session reads, writes, resizes and, on
// Close, ends the stdin of the exec that hangs up the shell's process, named
// by its id inside the container.
func TestOpenShellSession(t *testing.T) {
	server, conn := net.Pipe()
	_, endingConn := net.Pipe()
	ending := &halfCloseConn{Conn: endingConn, closedWrite: make(chan struct{})}
	f := shellFake(conn, ending)
	sess, err := newFakeClient(f).OpenShell(t.Context(), "c1", []string{"sh"})
	if err != nil {
		t.Fatal(err)
	}
	if len(f.execOptions) != 2 {
		t.Fatalf("execs = %+v, want the shell and the one that ends it", f.execOptions)
	}
	hangup := f.execOptions[1]
	pid := hangup.Cmd[len(hangup.Cmd)-1]
	if !f.execOptions[0].TTY || hangup.TTY || !hangup.AttachStdin || pid != strconv.Itoa(os.Getpid()) {
		t.Fatalf("execs = %+v, want a TTY shell and an exec on stdin naming process %d", f.execOptions, os.Getpid())
	}
	go func() {
		buf := make([]byte, 2)
		_, _ = io.ReadFull(server, buf)
		_, _ = server.Write(buf)
	}()
	if _, err := sess.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 2)
	if _, err := io.ReadFull(sess, got); err != nil || string(got) != "hi" {
		t.Fatalf("Read = %q, %v", got, err)
	}
	if err := sess.Resize(t.Context(), 24, 80); err != nil {
		t.Fatal(err)
	}
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-ending.closedWrite:
	default:
		t.Fatal("Close did not hang up the shell")
	}
	if err := (&execShellSession{api: &fakeAPI{fail: errDaemon}}).Resize(t.Context(), 1, 1); !errors.Is(err, errDaemon) {
		t.Fatalf("Resize = %v", err)
	}
}

// TestPIDInContainer checks the id is the last on the NSpid line, the innermost
// namespace's, and that a status without one is an error.
func TestPIDInContainer(t *testing.T) {
	for status, want := range map[string]string{
		"Name:\tsh\nPid:\t4021\nNSpid:\t4021\t17\nNSpgid:\t4021\t17\n": "17",
		"NSpid: 4021 300 17\n": "17",
		"NSpid:\t4021\n":       "4021",
		"NSpid:\n":             "",
		"Name:\tsh\n":          "",
	} {
		got, err := pidInContainer(status)
		if got != want || (err == nil) != (want != "") {
			t.Errorf("pidInContainer(%q) = %q, %v; want %q", status, got, err, want)
		}
	}
}

// TestHangupScript checks the script ends a shell once its stdin ends, not
// before, and leaves a program the shell started with nohup.
func TestHangupScript(t *testing.T) {
	dir := t.TempDir()
	// setsid gives the shell a session of its own, as an exec has
	shell := exec.CommandContext(t.Context(), "setsid", "--wait", "sh", "-c",
		`echo $$ > leader; nohup sleep 60 >/dev/null 2>&1 & echo $! > kept; wait`)
	shell.Dir = dir
	if err := shell.Start(); err != nil {
		t.Skipf("setsid: %v", err)
	}
	pid := func(name string) int {
		for range 500 {
			if text, err := os.ReadFile(filepath.Join(dir, name)); err == nil && len(text) > 0 { // #nosec G304 -- the test's own directory
				id, err := strconv.Atoi(strings.TrimSpace(string(text)))
				if err != nil {
					t.Fatal(err)
				}
				return id
			}
			time.Sleep(10 * time.Millisecond)
		}
		t.Fatalf("the shell never wrote %s", name)
		return 0
	}
	leader, kept := pid("leader"), pid("kept")
	defer func() { _ = syscall.Kill(kept, syscall.SIGKILL) }()

	hangup := hangupCommand(strconv.Itoa(leader))
	ending := exec.CommandContext(t.Context(), hangup[0], hangup[1:]...) // #nosec G204 -- the command under test
	stdin, err := ending.StdinPipe()
	if err != nil {
		t.Fatal(err)
	}
	if err := ending.Start(); err != nil {
		t.Fatal(err)
	}
	if syscall.Kill(leader, 0) != nil {
		t.Fatal("the shell ended while its session was open")
	}
	if err := stdin.Close(); err != nil {
		t.Fatal(err)
	}
	if err := ending.Wait(); err != nil {
		t.Fatalf("hangup = %v", err)
	}
	if err := shell.Wait(); err == nil {
		t.Fatal("the shell ended by itself, want it hung up")
	}
	if syscall.Kill(kept, 0) != nil {
		t.Fatal("the program under nohup ended with the shell")
	}
}

// halfCloseConn is one end of a net.Pipe that records CloseWrite, as the
// daemon's TCP or unix connection supports it.
type halfCloseConn struct {
	net.Conn
	closedWrite chan struct{}
}

// CloseWrite records the half close.
func (c *halfCloseConn) CloseWrite() error {
	close(c.closedWrite)
	return nil
}

// TestOpenBridge checks a bridge runs without a TTY as the given user,
// reads stdout with the frames stripped, takes writes on stdin, and on Close
// ends stdin before the connection, so the bridge process sees EOF and exits.
func TestOpenBridge(t *testing.T) {
	server, conn := net.Pipe()
	hc := &halfCloseConn{Conn: conn, closedWrite: make(chan struct{})}
	f := &fakeAPI{execAttach: func() (net.Conn, error) { return hc, nil }}
	sess, err := newFakeClient(f).OpenBridge(context.Background(), "c1", "qemu", []string{"socat", "-", "UNIX-CONNECT:/x"})
	if err != nil {
		t.Fatal(err)
	}
	opts := f.execOptions[0]
	if opts.TTY || !opts.AttachStdin || !opts.AttachStdout || !opts.AttachStderr || opts.User != "qemu" {
		t.Fatalf("exec options = %+v, want no TTY, every stream attached, user qemu", opts)
	}
	go func() {
		buf := make([]byte, 2)
		_, _ = io.ReadFull(server, buf)
		_, _ = server.Write(frame(string(buf)))
	}()
	if _, err := sess.Write([]byte("hi")); err != nil {
		t.Fatal(err)
	}
	got := make([]byte, 2)
	if _, err := io.ReadFull(sess, got); err != nil || string(got) != "hi" {
		t.Fatalf("Read = %q, %v; want the bridge's output", got, err)
	}
	if err := sess.Close(); err != nil {
		t.Fatal(err)
	}
	select {
	case <-hc.closedWrite:
	default:
		t.Fatal("Close did not end the bridge's stdin")
	}
	if _, err := sess.Read(got); err == nil {
		t.Fatal("Read after Close = nil, want the stream ended")
	}
}

// TestOpenBridgeReportsItsComplaint checks what a bridge writes to stderr never
// mixes with its output and is the error its stream ends with.
func TestOpenBridgeReportsItsComplaint(t *testing.T) {
	complaint := frame("E connect: Connection refused\n")
	complaint[0] = 2
	for name, tc := range map[string]struct{ sent, output, failure string }{
		"complaint": {string(frame("RFB")) + string(complaint), "RFB", "E connect: Connection refused"},
		"plain end": {string(frame("RFB")), "RFB", ""},
	} {
		t.Run(name, func(t *testing.T) {
			server, conn := net.Pipe()
			f := &fakeAPI{execAttach: func() (net.Conn, error) { return conn, nil }}
			sess, err := newFakeClient(f).OpenBridge(t.Context(), "c1", "", []string{"socat"})
			if err != nil {
				t.Fatal(err)
			}
			go func() {
				_, _ = io.WriteString(server, tc.sent)
				_ = server.Close()
			}()
			output, err := io.ReadAll(sess)
			failure := ""
			if err != nil {
				failure = err.Error()
			}
			if string(output) != tc.output || failure != tc.failure {
				t.Fatalf("bridge = %q, %q; want %q, %q", output, failure, tc.output, tc.failure)
			}
		})
	}
}

// TestOpenBridgeFailures checks a failed create or attach opens no bridge.
func TestOpenBridgeFailures(t *testing.T) {
	for name, f := range map[string]*fakeAPI{
		"create fails": {fail: errDaemon},
		"attach fails": {execAttach: func() (net.Conn, error) { return nil, errDaemon }},
	} {
		t.Run(name, func(t *testing.T) {
			sess, err := newFakeClient(f).OpenBridge(context.Background(), "c1", "", []string{"socat"})
			if sess != nil || !errors.Is(err, errDaemon) {
				t.Fatalf("OpenBridge = %v, %v; want no bridge and the daemon failure", sess, err)
			}
		})
	}
}

// TestStats checks one daemon call answers the sample, and a malformed body or a
// failed call is an error.
func TestStats(t *testing.T) {
	f := &fakeAPI{statsBody: `{"memory_stats":{"usage":100,"limit":200}}`}
	m, err := newFakeClient(f).Stats(t.Context(), "c1")
	if err != nil || m.MemBytes != 100 || m.MemLimitBytes != 200 || f.called() != "stats" {
		t.Fatalf("Stats = %+v, %v, calls %q", m, err, f.called())
	}
	f.statsBody = "{"
	if _, err := newFakeClient(f).Stats(t.Context(), "c1"); err == nil {
		t.Fatal("Stats(malformed) = nil error")
	}
	if _, err := newFakeClient(&fakeAPI{fail: errDaemon}).Stats(t.Context(), "c1"); !errors.Is(err, errDaemon) {
		t.Fatalf("Stats = %v, want the daemon failure", err)
	}
}

// TestSelfMounts checks the mounts of the process's own container are mapped
// by destination, no daemon call is made outside a container, and a failed
// inspect or an unreadable table is reported.
func TestSelfMounts(t *testing.T) {
	ownTable := "40 36 8:1 /var/lib/docker/containers/" + testContainerID + "/hostname /etc/hostname rw - ext4 /dev/sda1 rw\n"
	mounted := func(string) (container.InspectResponse, error) {
		return container.InspectResponse{Mounts: []container.MountPoint{{Destination: "/data", Source: "/srv/data"}}}, nil
	}
	cases := map[string]struct {
		table       string
		inspect     func(string) (container.InspectResponse, error)
		mounts      map[string]string
		inContainer bool
		wantErr     bool
		calls       string
	}{
		"in a container": {ownTable, mounted, map[string]string{"/data": "/srv/data"}, true, false, "inspect"},
		"on the host":    {"25 1 8:1 / / rw - ext4 /dev/sda1 rw\n", nil, nil, false, false, ""},
		"inspect fails": {ownTable, func(string) (container.InspectResponse, error) {
			return container.InspectResponse{}, errDaemon
		}, nil, true, true, "inspect"},
		"unreadable table": {strings.Repeat("x", bufio.MaxScanTokenSize), nil, nil, false, true, ""},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := &fakeAPI{containerInspect: tc.inspect}
			mounts, inContainer, err := newFakeClient(f).selfMounts(context.Background(), strings.NewReader(tc.table))
			if (err != nil) != tc.wantErr || inContainer != tc.inContainer || !maps.Equal(mounts, tc.mounts) || f.called() != tc.calls {
				t.Fatalf("selfMounts = %v, %v, %v, calls %q", mounts, inContainer, err, f.called())
			}
		})
	}
}

// TestSelfMountsReadsOwnTable checks SelfMounts reads this process's real
// mount table: it reports a container exactly when the table names one.
func TestSelfMountsReadsOwnTable(t *testing.T) {
	table, err := os.ReadFile(mountinfoPath)
	if err != nil {
		t.Skipf("no mount table: %v", err)
	}
	id, err := containerIDFromMountinfo(bytes.NewReader(table))
	if err != nil {
		t.Fatalf("containerIDFromMountinfo: %v", err)
	}
	want := id != ""
	f := &fakeAPI{containerInspect: func(string) (container.InspectResponse, error) { return container.InspectResponse{}, nil }}
	_, inContainer, err := newFakeClient(f).SelfMounts(context.Background())
	if err != nil || inContainer != want {
		t.Fatalf("SelfMounts = %v, %v; want inContainer %v", inContainer, err, want)
	}
}

// TestFilesArchiveRejectsNUL checks a path tar cannot encode is an error.
func TestFilesArchiveRejectsNUL(t *testing.T) {
	if _, err := filesArchive([]ContainerFile{{Path: "/a\x00b"}}); err == nil {
		t.Fatal("filesArchive(NUL path) = nil error")
	}
}

// TestDeployStopsAtFirstFailure checks an image or create failure is returned
// before anything is started, so there is nothing to roll back.
func TestDeployStopsAtFirstFailure(t *testing.T) {
	cases := map[string]struct {
		set   func(*fakeAPI)
		calls string
	}{
		"image inspect fails": {func(f *fakeAPI) { f.imageInspect = func(string) error { return errDaemon } }, "inspect-image"},
		"create fails": {func(f *fakeAPI) {
			f.containerCreate = func(client.ContainerCreateOptions) (string, error) { return "", errDaemon }
		}, "inspect-image create"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			f := deployFake()
			tc.set(f)
			id, err := newFakeClient(f).Deploy(context.Background(), ContainerSpec{Name: "n", Image: "img"})
			if id != "" || !errors.Is(err, errDaemon) || f.called() != tc.calls {
				t.Fatalf("Deploy = %q, %v, calls %q; want the daemon failure after %q", id, err, f.called(), tc.calls)
			}
		})
	}
}

// TestWaitReportsDaemonFailures checks a wait error the daemon reports in the
// result, or on its error channel, is returned as a failure.
func TestWaitReportsDaemonFailures(t *testing.T) {
	if _, err := newFakeClient(&fakeAPI{waitError: "no such container"}).Wait(context.Background(), "c1"); err == nil || !strings.Contains(err.Error(), "no such container") {
		t.Fatalf("Wait(result error) = %v, want the daemon's message", err)
	}
	if _, err := newFakeClient(&fakeAPI{fail: errDaemon}).Wait(context.Background(), "c1"); !errors.Is(err, errDaemon) {
		t.Fatalf("Wait(channel error) = %v, want the daemon failure", err)
	}
}

// TestListFailuresRemoveNothing checks a sweep whose list call fails removes
// nothing and returns the failure.
func TestListFailuresRemoveNothing(t *testing.T) {
	f := &fakeAPI{containerList: func(client.ContainerListOptions) ([]container.Summary, error) { return nil, errDaemon }}
	if n, err := newFakeClient(f).RemoveByLabels(context.Background(), map[string]string{ScenarioLabel: ""}); n != 0 || !errors.Is(err, errDaemon) {
		t.Fatalf("RemoveByLabels = %d, %v; want 0 and the daemon failure", n, err)
	}
}

// TestInspectReportsHealthAndExitCode checks the healthcheck result and the
// exit code of a stopped container, and the zero snapshot of a container the
// daemon reports no state or network for.
func TestInspectReportsHealthAndExitCode(t *testing.T) {
	answer := container.InspectResponse{State: &container.State{Status: "exited", ExitCode: 2, Health: &container.Health{Status: "unhealthy"}}}
	f := &fakeAPI{containerInspect: func(string) (container.InspectResponse, error) { return answer, nil }}
	st, err := newFakeClient(f).Inspect(context.Background(), "c1")
	if err != nil || st != (ContainerState{State: StatusExited, Health: "unhealthy", ExitCode: 2}) {
		t.Fatalf("Inspect = %+v, %v", st, err)
	}
	answer = container.InspectResponse{}
	st, err = newFakeClient(f).Inspect(context.Background(), "c1")
	if err != nil || st != (ContainerState{}) {
		t.Fatalf("Inspect(no state) = %+v, %v; want the zero snapshot", st, err)
	}
}

// TestInspectReportsTheDaemonFailure checks a failed inspect is returned.
func TestInspectReportsTheDaemonFailure(t *testing.T) {
	f := &fakeAPI{containerInspect: func(string) (container.InspectResponse, error) { return container.InspectResponse{}, errDaemon }}
	if _, err := newFakeClient(f).Inspect(t.Context(), "c1"); !errors.Is(err, errDaemon) {
		t.Fatalf("Inspect = %v, want the daemon failure", err)
	}
}

// TestInspectReportsUptimeWhileRunning checks only a running container has an
// uptime: the daemon keeps the start time of one that is frozen or has ended.
func TestInspectReportsUptimeWhileRunning(t *testing.T) {
	started := time.Now().Add(-time.Minute).Format(time.RFC3339Nano)
	for status, running := range map[container.ContainerState]bool{"running": true, "paused": false, "exited": false} {
		f := &fakeAPI{containerInspect: func(string) (container.InspectResponse, error) {
			return container.InspectResponse{State: &container.State{Status: status, StartedAt: started}}, nil
		}}
		st, err := newFakeClient(f).Inspect(t.Context(), "c1")
		if err != nil || (st.Uptime >= time.Minute) != running || (st.Uptime == 0) == running {
			t.Errorf("%s: uptime = %v, %v; want about a minute only while running", status, st.Uptime, err)
		}
	}
}

// TestLogsFailure checks a refused log request is returned.
func TestLogsFailure(t *testing.T) {
	f := &fakeAPI{containerLogs: func(string) (io.ReadCloser, error) { return nil, errDaemon }}
	if _, err := newFakeClient(f).Logs(t.Context(), "c1", true, 0); !errors.Is(err, errDaemon) {
		t.Fatalf("Logs = %v, want the daemon failure", err)
	}
}

// TestOpenShellFailures checks a failed create or attach opens no session.
func TestOpenShellFailures(t *testing.T) {
	for name, f := range map[string]*fakeAPI{
		"create fails": {fail: errDaemon},
		"attach fails": {execAttach: func() (net.Conn, error) { return nil, errDaemon }},
	} {
		t.Run(name, func(t *testing.T) {
			sess, err := newFakeClient(f).OpenShell(context.Background(), "c1", []string{"sh"})
			if sess != nil || !errors.Is(err, errDaemon) {
				t.Fatalf("OpenShell = %v, %v; want no session and the daemon failure", sess, err)
			}
		})
	}
}

// TestOpenShellOfAShellThatDoesNotStart checks a shell the container cannot start
// is an error with the daemon's words, and one whose process cannot be read, or
// that no exec could end, leaves no session.
func TestOpenShellOfAShellThatDoesNotStart(t *testing.T) {
	cases := map[string]struct {
		inspect func() (client.ExecInspectResult, error)
		want    string
	}{
		"no shell in the image": {func() (client.ExecInspectResult, error) { return client.ExecInspectResult{ExitCode: 127}, nil }, "exit code 127: no such file"},
		"exec not readable":     {func() (client.ExecInspectResult, error) { return client.ExecInspectResult{}, errDaemon }, errDaemon.Error()},
		"process already gone":  {func() (client.ExecInspectResult, error) { return client.ExecInspectResult{PID: 1 << 30}, nil }, "no such file"},
	}
	for name, tc := range cases {
		t.Run(name, func(t *testing.T) {
			server, conn := net.Pipe()
			go func() {
				_, _ = io.WriteString(server, "no such file\r\n")
				_ = server.Close()
			}()
			f := &fakeAPI{execAttach: func() (net.Conn, error) { return conn, nil }, execInspect: tc.inspect}
			sess, err := newFakeClient(f).OpenShell(t.Context(), "c1", []string{"/bin/sh"})
			if sess != nil || err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("OpenShell = %v, %v; want no session and %q", sess, err, tc.want)
			}
			if _, err := conn.Read(make([]byte, 1)); !errors.Is(err, io.ErrClosedPipe) {
				t.Fatalf("connection read = %v, want it closed", err)
			}
		})
	}
}

// TestOpenShellHonoursContext checks a shell that never starts is released when
// ctx ends.
func TestOpenShellHonoursContext(t *testing.T) {
	_, conn := net.Pipe()
	f := &fakeAPI{
		execAttach:  func() (net.Conn, error) { return conn, nil },
		execInspect: func() (client.ExecInspectResult, error) { return client.ExecInspectResult{Running: true}, nil },
	}
	ctx, cancel := context.WithTimeout(t.Context(), 30*time.Millisecond)
	defer cancel()
	if _, err := newFakeClient(f).OpenShell(ctx, "c1", []string{"sh"}); !errors.Is(err, context.DeadlineExceeded) {
		t.Fatalf("OpenShell = %v, want its context's deadline", err)
	}
}
