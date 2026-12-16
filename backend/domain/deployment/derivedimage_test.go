package deployment

import (
	"context"
	"errors"
	"fmt"
	"testing"
)

// derivedImages is the slice of the Docker client an integration test needs
// to clean up the image a deploy builds for a node: adapters/docker.Client
// satisfies it, and the unit tests below use a fake.
type derivedImages interface {
	ImageExists(ctx context.Context, ref string) (bool, error)
	RemoveImage(ctx context.Context, id string, force bool) error
}

// claimDerivedImage prepares the cleanup of ref, the content-hashed image a
// test's deploy is about to build (imagePlan) -- called before the deploy, so
// what the daemon already had is on record. The release it returns removes
// ref only when the test created it: an image present beforehand belongs to
// whoever built it and is left alone, and one never built (a deploy that
// failed earlier) is nothing to remove. The removal is not forced, so a
// reference the image shares with other tags is merely untagged and an image
// a container still uses is refused -- an error release returns for the test
// to report, never a silent no-op. Tests pair this with a per-run node name:
// the tag carries the node name, so two runs of one test would otherwise
// share the reference, and "absent before the run" would prove nothing.
//
//nolint:unparam // the integration tests pass each run's own reference
func claimDerivedImage(ctx context.Context, images derivedImages, ref string) (release func() error, err error) {
	existed, err := images.ImageExists(ctx, ref)
	if err != nil {
		return nil, fmt.Errorf("derived image %s: %w", ref, err)
	}
	return func() error {
		if existed {
			return nil
		}
		present, err := images.ImageExists(ctx, ref)
		if err != nil {
			return fmt.Errorf("derived image %s: %w", ref, err)
		}
		if !present {
			return nil
		}
		return images.RemoveImage(ctx, ref, false)
	}, nil
}

// fakeDerivedImages scripts ImageExists one answer per call (the last answer
// repeats), fails the errOn-th call when errOn is set, and records removals.
type fakeDerivedImages struct {
	exists    []bool
	errOn     int
	removeErr error
	calls     int
	removed   []string
	forced    bool
}

func (f *fakeDerivedImages) ImageExists(context.Context, string) (bool, error) {
	f.calls++
	if f.errOn == f.calls {
		return false, errors.New("daemon unreachable")
	}
	return f.exists[min(f.calls, len(f.exists))-1], nil
}

func (f *fakeDerivedImages) RemoveImage(_ context.Context, ref string, force bool) error {
	f.removed = append(f.removed, ref)
	f.forced = f.forced || force
	return f.removeErr
}

const derivedRef = "heracles/dns123:0123456789ab"

// TestClaimDerivedImagePreservesPreexistingImage checks an image the daemon
// already had before the test is never removed, whatever the test did.
func TestClaimDerivedImagePreservesPreexistingImage(t *testing.T) {
	images := &fakeDerivedImages{exists: []bool{true}}
	release, err := claimDerivedImage(context.Background(), images, derivedRef)
	if err != nil {
		t.Fatalf("claimDerivedImage: %v", err)
	}
	if err := release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if len(images.removed) != 0 {
		t.Fatalf("removed %v, want nothing: the image existed before the test", images.removed)
	}
}

// TestClaimDerivedImageRemovesWhatTheTestBuilt checks an image absent before
// the test and present after it is removed, by reference and without force.
func TestClaimDerivedImageRemovesWhatTheTestBuilt(t *testing.T) {
	images := &fakeDerivedImages{exists: []bool{false, true}}
	release, err := claimDerivedImage(context.Background(), images, derivedRef)
	if err != nil {
		t.Fatalf("claimDerivedImage: %v", err)
	}
	if err := release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if len(images.removed) != 1 || images.removed[0] != derivedRef {
		t.Fatalf("removed %v, want exactly %s", images.removed, derivedRef)
	}
	if images.forced {
		t.Fatal("the removal was forced; a test must not force past a shared tag or a container still using the image")
	}
}

// TestClaimDerivedImageSkipsAnImageNeverBuilt checks a deploy that failed
// before building leaves nothing to remove, and nothing is attempted.
func TestClaimDerivedImageSkipsAnImageNeverBuilt(t *testing.T) {
	images := &fakeDerivedImages{exists: []bool{false}}
	release, err := claimDerivedImage(context.Background(), images, derivedRef)
	if err != nil {
		t.Fatalf("claimDerivedImage: %v", err)
	}
	if err := release(); err != nil {
		t.Fatalf("release: %v", err)
	}
	if len(images.removed) != 0 {
		t.Fatalf("removed %v, want nothing: the image was never built", images.removed)
	}
}

// TestClaimDerivedImageReportsARefusedRemoval checks the daemon's refusal (an
// image still in use) reaches the test instead of being swallowed.
func TestClaimDerivedImageReportsARefusedRemoval(t *testing.T) {
	refused := errors.New("image is being used by stopped container")
	images := &fakeDerivedImages{exists: []bool{false, true}, removeErr: refused}
	release, err := claimDerivedImage(context.Background(), images, derivedRef)
	if err != nil {
		t.Fatalf("claimDerivedImage: %v", err)
	}
	if err := release(); !errors.Is(err, refused) {
		t.Fatalf("release error = %v, want the daemon's refusal", err)
	}
}

// TestClaimDerivedImageReportsProbeErrors checks a daemon that cannot answer
// whether the image exists fails the claim, or the release, rather than being
// read as "absent" -- which would remove, or keep, the wrong image.
func TestClaimDerivedImageReportsProbeErrors(t *testing.T) {
	if _, err := claimDerivedImage(context.Background(), &fakeDerivedImages{exists: []bool{false}, errOn: 1}, derivedRef); err == nil {
		t.Fatal("claimDerivedImage with a failing probe = nil error, want an error")
	}
	images := &fakeDerivedImages{exists: []bool{false}, errOn: 2}
	release, err := claimDerivedImage(context.Background(), images, derivedRef)
	if err != nil {
		t.Fatalf("claimDerivedImage: %v", err)
	}
	if err := release(); err == nil {
		t.Fatal("release with a failing probe = nil error, want an error")
	}
	if len(images.removed) != 0 {
		t.Fatalf("removed %v after a failed probe, want nothing", images.removed)
	}
}
