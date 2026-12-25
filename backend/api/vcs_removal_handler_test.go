package api

import (
	"context"
	"fmt"
	"testing"

	"heracles/backend/orchestration/vcs"
	heraclesv1 "heracles/proto/gen/heracles/v1"

	"connectrpc.com/connect"
)

func TestRemovalOverTheWire(t *testing.T) {
	ctx := context.Background()
	fake := &fakeVersionControl{
		removal: vcs.RemovalReport{
			Revision: "r1", Linked: true, Token: "tok", RemotePending: true,
			Uncommitted: []vcs.Change{{Path: "files/draft.py", Kind: vcs.ChangeAdded}},
			Branches: []vcs.RemovalBranch{
				{Name: "side", Unpublished: 2},
				{Name: "trunk"},
			},
		},
	}
	client := newVCSClient(t, fake)

	rep, err := client.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: "plant"}))
	if err != nil || fake.gotMethod != "InspectRemoval" || fake.gotID != "plant" {
		t.Fatalf("InspectRemoval = %v (method %q)", err, fake.gotMethod)
	}
	r := rep.Msg
	if r.GetRevision() != "r1" || !r.GetLinked() || r.GetToken() != "tok" || !r.GetRemotePending() ||
		len(r.GetUncommitted()) != 1 || r.GetUncommitted()[0].GetKind() != heraclesv1.ChangeKind_CHANGE_KIND_ADDED {
		t.Fatalf("report = %+v", r)
	}
	if b := r.GetBranches(); len(b) != 2 || b[0].GetName() != "side" || b[0].GetUnpublished() != 2 || b[1].GetUnpublished() != 0 {
		t.Fatalf("branches = %+v", b)
	}
	fake.removal = vcs.RemovalReport{Linked: true, StorageDamaged: true}
	if rep, err := client.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: "plant"})); err != nil || !rep.Msg.GetStorageDamaged() {
		t.Fatalf("report of a damaged storage = %+v, %v", rep, err)
	}

	_, err = client.UnlinkScenario(ctx, connect.NewRequest(&heraclesv1.UnlinkScenarioRequest{ScenarioId: "plant", ExpectedRevision: "r1"}))
	if err != nil || fake.gotMethod != "UnlinkScenario" || fake.gotRevision != "r1" {
		t.Fatalf("UnlinkScenario = %v (revision %q)", err, fake.gotRevision)
	}

	// Ids are checked before anything runs.
	fake.gotMethod = ""
	for name, call := range map[string]func() error{
		"InspectRemoval": func() error {
			_, err := client.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: " "}))
			return err
		},
		"UnlinkScenario": func() error {
			_, err := client.UnlinkScenario(ctx, connect.NewRequest(&heraclesv1.UnlinkScenarioRequest{}))
			return err
		},
	} {
		if err := call(); connect.CodeOf(err) != connect.CodeInvalidArgument || fake.gotMethod != "" {
			t.Fatalf("%s with a blank id = %v (ran %q)", name, err, fake.gotMethod)
		}
	}
}

func TestRemovalRefusalsCarryReasons(t *testing.T) {
	ctx := context.Background()
	fake := &fakeVersionControl{}
	client := newVCSClient(t, fake)
	for _, c := range []struct {
		err    error
		code   connect.Code
		reason heraclesv1.VersionControlReason
	}{
		{vcs.ErrHistoryLossUnacknowledged, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_HISTORY_LOSS_UNACKNOWLEDGED},
		{vcs.ErrRemovalStale, connect.CodeAborted, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOVAL_STALE},
		{vcs.ErrRemoteOperationPending, connect.CodeFailedPrecondition, heraclesv1.VersionControlReason_VERSION_CONTROL_REASON_REMOTE_OPERATION_PENDING},
	} {
		fake.err = fmt.Errorf("scenario %q: %w", "plant", c.err)
		calls := map[string]func() error{
			"UnlinkScenario": func() error {
				_, err := client.UnlinkScenario(ctx, connect.NewRequest(&heraclesv1.UnlinkScenarioRequest{ScenarioId: "plant"}))
				return err
			},
			"InspectRemoval": func() error {
				_, err := client.InspectRemoval(ctx, connect.NewRequest(&heraclesv1.InspectRemovalRequest{ScenarioId: "plant"}))
				return err
			},
		}
		for name, call := range calls {
			if err := call(); connect.CodeOf(err) != c.code || vcsReason(t, err) != c.reason {
				t.Fatalf("%s refused with %v: %v / %v", name, c.err, connect.CodeOf(err), vcsReason(t, err))
			}
		}
	}
}
