package docker

import (
	"context"
	"errors"
	"testing"

	cerrdefs "github.com/containerd/errdefs"
	"github.com/moby/moby/api/types/container"
	"github.com/moby/moby/client"
)

// TestHostContainerName checks the shown name is the first one without its
// slash, and empty for a container that has none.
func TestHostContainerName(t *testing.T) {
	for want, names := range map[string][]string{"one": {"/one", "/two"}, "": nil} {
		if got := hostContainer(container.Summary{ID: "abc", Names: names}).Name; got != want {
			t.Errorf("name of %v = %q, want %q", names, got, want)
		}
	}
}

// TestRemoveResource checks each kind reaches its own daemon call, one
// already gone counts as removed for every kind, a failure is returned, and
// the build cache and an unknown kind never reach the daemon.
func TestRemoveResource(t *testing.T) {
	ctx := context.Background()
	for kind, call := range map[ResourceKind]string{
		KindContainers: "remove:x",
		KindImages:     "inspect-image image-remove",
		KindVolumes:    "volume-remove",
		KindNetworks:   "remove-network",
	} {
		for _, tc := range []struct {
			name           string
			answer, wanted error
		}{{"removed", nil, nil}, {"gone", cerrdefs.ErrNotFound, nil}, {"refused", cerrdefs.ErrConflict, cerrdefs.ErrConflict}} {
			t.Run(string(kind)+" "+tc.name, func(t *testing.T) {
				answer := func(string) error { return tc.answer }
				f := &fakeAPI{fail: tc.answer, containerRemove: answer, networkRemove: answer, imageInspect: func(string) error { return nil }}
				if err := newFakeClient(f).RemoveResource(ctx, kind, "x"); !errors.Is(err, tc.wanted) || f.called() != call {
					t.Fatalf("RemoveResource = %v, calls %q; want %v, %q", err, f.called(), tc.wanted, call)
				}
			})
		}
	}
	for _, kind := range []ResourceKind{KindBuildCache, "everything"} {
		f := &fakeAPI{}
		if err := newFakeClient(f).RemoveResource(ctx, kind, "x"); err == nil || f.called() != "" {
			t.Errorf("RemoveResource(%s) = %v, calls %q; want it refused here", kind, err, f.called())
		}
	}
}

// TestRemoveImageForce checks force is given only to detach the tags of an
// image no container uses, running or stopped, and that the untagged parents
// always go too.
func TestRemoveImageForce(t *testing.T) {
	cases := []struct {
		name  string
		tags  []string
		users []container.Summary
		want  bool
	}{
		{"untagged", nil, nil, false},
		{"one tag", []string{"a:1"}, []container.Summary{{ImageID: "sha256:i1"}}, false},
		{"two tags, unused", []string{"a:1", "b:1"}, []container.Summary{{ImageID: "sha256:other"}}, true},
		{"two tags, a stopped container", []string{"a:1", "b:1"}, []container.Summary{{ImageID: "sha256:i1", State: "exited"}}, false},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAPI{
				imageInspect: func(string) error { return nil }, imageTags: tc.tags,
				containerList: func(opts client.ContainerListOptions) ([]container.Summary, error) {
					if !opts.All {
						t.Error("only the running containers were asked for")
					}
					return tc.users, nil
				},
			}
			if err := newFakeClient(f).RemoveResource(context.Background(), KindImages, "i1"); err != nil {
				t.Fatalf("RemoveResource = %v", err)
			}
			if want := (client.ImageRemoveOptions{Force: tc.want, PruneChildren: true}); f.imageRemoved.Force != want.Force || !f.imageRemoved.PruneChildren {
				t.Fatalf("ImageRemove options = %+v, want %+v", f.imageRemoved, want)
			}
		})
	}
}

// TestRemoveImageUnreadable checks an image gone before its inspect counts
// as removed, and that a failed inspect or container list removes nothing.
func TestRemoveImageUnreadable(t *testing.T) {
	noList := func(client.ContainerListOptions) ([]container.Summary, error) { return nil, errDaemon }
	for _, tc := range []struct {
		name    string
		inspect error
		want    error
	}{{"gone", cerrdefs.ErrNotFound, nil}, {"inspect fails", errDaemon, errDaemon}, {"list fails", nil, errDaemon}} {
		t.Run(tc.name, func(t *testing.T) {
			f := &fakeAPI{imageInspect: func(string) error { return tc.inspect }, imageTags: []string{"a:1", "b:1"}, containerList: noList}
			if err := newFakeClient(f).RemoveResource(context.Background(), KindImages, "i1"); !errors.Is(err, tc.want) {
				t.Fatalf("RemoveResource = %v, want %v", err, tc.want)
			}
			if f.imageRemoved.PruneChildren {
				t.Fatal("the image was removed")
			}
		})
	}
}
