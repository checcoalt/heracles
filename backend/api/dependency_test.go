package api

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"log/slog"
	"testing"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/session"

	"heracles/backend/orchestration"
	heraclesv1 "heracles/proto/gen/heracles/v1"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// unavailableDependency extracts the DependencyUnavailable detail of a
// Connect error, or UNSPECIFIED when it carries none.
func unavailableDependency(t *testing.T, err error) heraclesv1.Dependency {
	t.Helper()
	var cerr *connect.Error
	if !errors.As(err, &cerr) {
		t.Fatalf("error %v is not a Connect error", err)
	}
	for _, d := range cerr.Details() {
		msg, derr := d.Value()
		if derr != nil {
			t.Fatalf("decode detail: %v", derr)
		}
		if u, ok := msg.(*heraclesv1.DependencyUnavailable); ok {
			return u.GetDependency()
		}
	}
	return heraclesv1.Dependency_DEPENDENCY_UNSPECIFIED
}

// dockerRPCs returns every Docker RPC of client by name.
func dockerRPCs(client heraclesv1connect.ControlServiceClient) map[string]func() error {
	ctx := context.Background()
	return map[string]func() error{
		"ListDockerResources": func() error {
			_, err := client.ListDockerResources(ctx, connect.NewRequest(&heraclesv1.ListDockerResourcesRequest{}))
			return err
		},
		"PruneDocker": func() error {
			_, err := client.PruneDocker(ctx, connect.NewRequest(&heraclesv1.PruneDockerRequest{Kind: heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_IMAGES}))
			return err
		},
		"RemoveDockerResource": func() error {
			_, err := client.RemoveDockerResource(ctx, connect.NewRequest(&heraclesv1.RemoveDockerResourceRequest{Kind: heraclesv1.DockerResourceKind_DOCKER_RESOURCE_KIND_IMAGES, Id: "abc"}))
			return err
		},
	}
}

// failingDocker returns a Control whose every Docker operation fails with
// err.
func failingDocker(err error) *fakeControl {
	return &fakeControl{
		listDockerFn: func(context.Context) (orchestration.DockerInventory, error) {
			return orchestration.DockerInventory{}, err
		},
		pruneFn: func(context.Context, orchestration.DockerResourceKind) (orchestration.PruneResult, error) {
			return orchestration.PruneResult{}, err
		},
		removeDockerFn: func(context.Context, orchestration.DockerResourceKind, string) error { return err },
	}
}

// TestDockerUnreachableIsUnavailableWithItsDependency checks every Docker
// RPC answers an unreachable daemon with Unavailable and a detail naming
// Docker, even when the error is wrapped.
func TestDockerUnreachableIsUnavailableWithItsDependency(t *testing.T) {
	unreachable := fmt.Errorf("disk usage: %w: cannot connect to the Docker daemon", session.ErrDockerUnreachable)
	for name, call := range dockerRPCs(newTestClient(t, failingDocker(unreachable))) {
		err := call()
		if connect.CodeOf(err) != connect.CodeUnavailable {
			t.Errorf("%s: code = %v, want Unavailable", name, connect.CodeOf(err))
			continue
		}
		if got := unavailableDependency(t, err); got != heraclesv1.Dependency_DEPENDENCY_DOCKER {
			t.Errorf("%s: dependency detail = %v, want DEPENDENCY_DOCKER", name, got)
		}
	}
}

// TestOtherDockerFailuresKeepTheirCode checks a failure of a daemon that
// answered stays Internal, a cancelled call Canceled, and that neither they
// nor a backend shutting down carry the dependency detail.
func TestOtherDockerFailuresKeepTheirCode(t *testing.T) {
	cases := []struct {
		err  error
		want connect.Code
	}{
		{errors.New("driver failure"), connect.CodeInternal},
		{context.Canceled, connect.CodeCanceled},
		{context.DeadlineExceeded, connect.CodeDeadlineExceeded},
		{orchestration.ErrShuttingDown, connect.CodeUnavailable},
	}
	for _, c := range cases {
		for name, call := range dockerRPCs(newTestClient(t, failingDocker(c.err))) {
			err := call()
			if connect.CodeOf(err) != c.want {
				t.Errorf("%s failing with %v: code = %v, want %v", name, c.err, connect.CodeOf(err), c.want)
				continue
			}
			if got := unavailableDependency(t, err); got != heraclesv1.Dependency_DEPENDENCY_UNSPECIFIED {
				t.Errorf("%s failing with %v carries the dependency detail %v", name, c.err, got)
			}
		}
	}
}

// TestScenarioRPCsAnswerAnUnreachableDocker checks a unary RPC on a running
// scenario answers a daemon that went away with Unavailable and the Docker
// detail, and a daemon's refusal with Internal and no detail.
func TestScenarioRPCsAnswerAnUnreachableDocker(t *testing.T) {
	unreachable := fmt.Errorf("%w: scenario \"demo\": pause: dial unix: connect: no such file", session.ErrDockerUnreachable)
	cases := []struct {
		err        error
		code       connect.Code
		dependency heraclesv1.Dependency
	}{
		{unreachable, connect.CodeUnavailable, heraclesv1.Dependency_DEPENDENCY_DOCKER},
		{errors.New("container is not running"), connect.CodeInternal, heraclesv1.Dependency_DEPENDENCY_UNSPECIFIED},
	}
	for _, c := range cases {
		ctrl := &fakeControl{
			pauseFn:   func(context.Context, string) error { return c.err },
			restartFn: func(context.Context, string, string) error { return c.err },
			checkFn:   func(context.Context, string) ([]orchestration.ScenarioProblem, error) { return nil, c.err },
		}
		client := newTestClient(t, ctrl)
		ctx := context.Background()
		calls := map[string]func() error{
			"Pause": func() error {
				_, err := client.Pause(ctx, connect.NewRequest(&heraclesv1.PauseRequest{ScenarioId: "demo"}))
				return err
			},
			"RestartNode": func() error {
				_, err := client.RestartNode(ctx, connect.NewRequest(&heraclesv1.RestartNodeRequest{ScenarioId: "demo", Node: "plc"}))
				return err
			},
			"CheckScenario": func() error {
				_, err := client.CheckScenario(ctx, connect.NewRequest(&heraclesv1.CheckScenarioRequest{ScenarioId: "demo"}))
				return err
			},
		}
		for name, call := range calls {
			err := call()
			if connect.CodeOf(err) != c.code {
				t.Errorf("%s failing with %v: code = %v, want %v", name, c.err, connect.CodeOf(err), c.code)
				continue
			}
			if got := unavailableDependency(t, err); got != c.dependency {
				t.Errorf("%s failing with %v: dependency detail = %v, want %v", name, c.err, got, c.dependency)
			}
		}
	}
}

// lifecycleStreams returns the Build, Deploy and Destroy streams of client
// by name, each read to its end: the events received and the final error.
func lifecycleStreams(client heraclesv1connect.ControlServiceClient) map[string]func() (int, error) {
	ctx := context.Background()
	drain := func(stream *connect.ServerStreamForClient[heraclesv1.Event], err error) (int, error) {
		if err != nil {
			return 0, err
		}
		events := 0
		for stream.Receive() {
			events++
		}
		return events, stream.Err()
	}
	return map[string]func() (int, error){
		"Build": func() (int, error) {
			return drain(client.Build(ctx, connect.NewRequest(&heraclesv1.BuildRequest{ScenarioId: "demo"})))
		},
		"Deploy": func() (int, error) {
			return drain(client.Deploy(ctx, connect.NewRequest(&heraclesv1.DeployRequest{ScenarioId: "demo"})))
		},
		"Destroy": func() (int, error) {
			return drain(client.Destroy(ctx, connect.NewRequest(&heraclesv1.DestroyRequest{ScenarioId: "demo"})))
		},
	}
}

// failedStream returns a closed stream of one error event, as a failed
// build, deploy or destroy leaves.
func failedStream(context.Context, string) (<-chan events.Event, error) {
	ch := make(chan events.Event, 1)
	ch <- events.Event{Level: slog.LevelError, Message: "failed"}
	close(ch)
	return ch, nil
}

// TestLifecycleStreamsEndWithAnUnreachableDocker checks Build, Deploy and
// Destroy deliver their events and then end the stream with Unavailable and
// the Docker detail when the operation ended on an unreachable daemon.
func TestLifecycleStreamsEndWithAnUnreachableDocker(t *testing.T) {
	ctrl := &fakeControl{
		buildFn: failedStream, deployFn: failedStream, destroyFn: failedStream,
		progressErr: fmt.Errorf("%w: deploy nodes: dial unix: connect: no such file", session.ErrDockerUnreachable),
	}
	for name, call := range lifecycleStreams(newTestClient(t, ctrl)) {
		events, err := call()
		if events != 1 {
			t.Errorf("%s: %d events before the error, want the failure event", name, events)
		}
		if connect.CodeOf(err) != connect.CodeUnavailable {
			t.Errorf("%s: final error = %v, want Unavailable", name, err)
			continue
		}
		if got := unavailableDependency(t, err); got != heraclesv1.Dependency_DEPENDENCY_DOCKER {
			t.Errorf("%s: dependency detail = %v, want DEPENDENCY_DOCKER", name, got)
		}
	}
}

// TestLifecycleStreamsEndWithTheFailure checks a build, deploy or destroy that
// failed ends its stream with the failure, after its events: a refusal with its code,
// and anything else as Internal, whatever it wraps, since it says nothing about the
// request; one that succeeded ends cleanly.
func TestLifecycleStreamsEndWithTheFailure(t *testing.T) {
	for _, c := range []struct {
		err  error
		want connect.Code
	}{
		{nil, 0},
		{errors.New("exit status 1"), connect.CodeInternal},
		{fmt.Errorf("%w: node plc has no script", orchestration.ErrNotDeployable), connect.CodeFailedPrecondition},
		{&fs.PathError{Op: "lstat", Path: "runners", Err: fs.ErrNotExist}, connect.CodeInternal},
		{context.DeadlineExceeded, connect.CodeInternal},
	} {
		ctrl := &fakeControl{buildFn: failedStream, deployFn: failedStream, destroyFn: failedStream, progressErr: c.err}
		for name, call := range lifecycleStreams(newTestClient(t, ctrl)) {
			events, err := call()
			if events != 1 || (err == nil) != (c.want == 0) || err != nil && connect.CodeOf(err) != c.want {
				t.Errorf("%s ending with %v: %d events, final error %v; want its event and code %v", name, c.err, events, err, c.want)
			}
		}
	}
}

// TestAStreamCutShortIsNotASuccess checks a deploy's stream that its context ended, as
// the backend's stop does while the scenario still starts, ends with that, never
// cleanly, though its events have closed too.
func TestAStreamCutShortIsNotASuccess(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	closed := make(chan events.Event)
	close(closed)
	for range 50 {
		p := orchestration.NewProgress(closed, func() error { return nil })
		if err := relayProgress(ctx, p, nil); !errors.Is(err, context.Canceled) {
			t.Fatalf("relayProgress = %v, want the context's end", err)
		}
	}
}

// TestDeployRefusedBeforeStartingKeepsItsCode checks a deploy that never
// started answers an unreachable daemon with the detail, and a backend
// shutting down with a bare Unavailable.
func TestDeployRefusedBeforeStartingKeepsItsCode(t *testing.T) {
	cases := []struct {
		err        error
		dependency heraclesv1.Dependency
	}{
		{fmt.Errorf("scenario \"demo\": %w: compile openplc project", session.ErrDockerUnreachable), heraclesv1.Dependency_DEPENDENCY_DOCKER},
		{orchestration.ErrShuttingDown, heraclesv1.Dependency_DEPENDENCY_UNSPECIFIED},
	}
	for _, c := range cases {
		ctrl := &fakeControl{deployFn: func(context.Context, string) (<-chan events.Event, error) { return nil, c.err }}
		_, err := lifecycleStreams(newTestClient(t, ctrl))["Deploy"]()
		if connect.CodeOf(err) != connect.CodeUnavailable {
			t.Errorf("Deploy refused with %v: code = %v, want Unavailable", c.err, connect.CodeOf(err))
			continue
		}
		if got := unavailableDependency(t, err); got != c.dependency {
			t.Errorf("Deploy refused with %v: dependency detail = %v, want %v", c.err, got, c.dependency)
		}
	}
}

// TestManagementAnswersAnUnreachableDocker checks a Management RPC that
// compiles an OpenPLC project answers a daemon that cannot be reached with
// Unavailable and the Docker detail.
func TestManagementAnswersAnUnreachableDocker(t *testing.T) {
	mgmt := &fakeManagement{signalsErr: fmt.Errorf("compile openplc project: %w: dial unix: no such file", session.ErrDockerUnreachable)}
	_, err := newMgmtClient(t, mgmt).ListNodeSignals(context.Background(), connect.NewRequest(&heraclesv1.ListNodeSignalsRequest{ScenarioId: "demo", Node: "plc"}))
	if connect.CodeOf(err) != connect.CodeUnavailable {
		t.Fatalf("code = %v, want Unavailable", connect.CodeOf(err))
	}
	if got := unavailableDependency(t, err); got != heraclesv1.Dependency_DEPENDENCY_DOCKER {
		t.Fatalf("dependency detail = %v, want DEPENDENCY_DOCKER", got)
	}
}
