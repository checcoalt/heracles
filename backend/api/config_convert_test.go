package api

import (
	"errors"
	"testing"

	"google.golang.org/protobuf/proto"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
)

// TestToProtoBuildArgs checks only the declared arguments cross the wire, one
// without a default apart from one whose default is empty, and an unreadable
// Dockerfile's error with them.
func TestToProtoBuildArgs(t *testing.T) {
	got := toProtoBuildArgs([]orchestration.FrameworkBuildArgs{
		{Image: "frr", Args: []orchestration.BuildArg{
			{Name: "FRR_VERSION", Value: "frr-2", Default: "frr-1", HasDefault: true, Overridden: true, Declared: true},
			{Name: "EMPTY", HasDefault: true, Declared: true},
			{Name: "BASE", Declared: true},
			{Name: "TYPO", Value: "x", Overridden: true},
		}},
		{Image: "qemu", Err: errors.New("open runners/qemu-runner/Dockerfile: no such file")},
	})
	want := []*heraclesv1.FrameworkImageBuildArgs{
		{Image: "frr", Args: []*heraclesv1.BuildArg{
			{Name: "FRR_VERSION", DefaultValue: proto.String("frr-1")},
			{Name: "EMPTY", DefaultValue: proto.String("")},
			{Name: "BASE"},
		}},
		{Image: "qemu", Error: "open runners/qemu-runner/Dockerfile: no such file"},
	}
	if len(got) != len(want) {
		t.Fatalf("build args = %v, want %v", got, want)
	}
	for i := range want {
		if !proto.Equal(got[i], want[i]) {
			t.Errorf("build args[%d] = %v, want %v", i, got[i], want[i])
		}
	}
}
