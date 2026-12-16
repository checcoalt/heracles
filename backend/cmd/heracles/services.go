package main

import (
	"context"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"time"

	"heracles/backend/adapters/docker"
	"heracles/backend/api"
	"heracles/backend/config"
	"heracles/backend/domain/hostprobe"
	"heracles/backend/domain/tutorial"
	"heracles/backend/logging"
	"heracles/backend/orchestration"
	"heracles/backend/orchestration/diagnostics"
	"heracles/backend/orchestration/editing"
	"heracles/backend/orchestration/hostusage"
	"heracles/backend/orchestration/management"
	"heracles/backend/orchestration/observer/modelproxy"
	"heracles/backend/orchestration/vcs"
	"heracles/proto/gen/heracles/v1/heraclesv1connect"

	"connectrpc.com/connect"
)

// services are the orchestration services the API serves.
type services struct {
	orch      *orchestration.Orchestrator
	library   *management.Library
	vcs       *vcs.Service
	editing   *editing.Service
	diag      *diagnostics.Service
	hostUsage *hostusage.Service
	github    gitHubIntegration
	// modelProxy is nil unless observer.model_proxy.enabled.
	modelProxy http.Handler
	// stopGrace bounds Close's wait for the GitHub workers.
	stopGrace time.Duration
}

// hostProbe is what the services read from the host: usage samples and the
// vm library's free space. The host adapter's Probe satisfies it.
type hostProbe interface {
	hostprobe.Prober
	management.DiskProbe
}

// buildServices wires the orchestration services over the host adapters:
// one source coordinator shared by every surface, so per-scenario work
// never interleaves.
func buildServices(ctx context.Context, cfg *config.AppConfig, configPath string, ports orchestration.Adapters, diag *diagnostics.Service, probe hostProbe, logger *slog.Logger) (_ *services, err error) {
	coord, err := orchestration.NewSourceCoordinator(ctx, cfg, gitOpener{}, logger)
	if err != nil {
		return nil, fmt.Errorf("source coordinator: %w", err)
	}
	svc := &services{diag: diag, hostUsage: hostusage.New(hostusage.Config{SampleWindow: cfg.HostUsage.SampleWindow}, probe), stopGrace: cfg.API.ShutdownTimeout}
	// A failure stops what was already started
	defer func() {
		if err != nil {
			svc.Close()
		}
	}()
	svc.orch = orchestration.New(cfg, configPath, ports, coord, logger)
	if svc.github, err = newGitHubIntegration(cfg, logger); err != nil {
		return nil, fmt.Errorf("github integration: %w", err)
	}
	// Version control guards linked scenarios' removal and records each deploy's source provenance
	svc.editing = editing.New(cfg, coord, time.Now)
	svc.vcs = vcs.New(cfg, logger, svc.orch, coord, gitOpener{http: svc.github.gitHTTP}, svc.github.repos, svc.editing)
	svc.orch.UseSourceProvenance(svc.vcs)
	tutorials, err := tutorial.Load(cfg.Paths.TutorialsDir, logger)
	if err != nil {
		return nil, err
	}
	if svc.library, err = management.NewLibrary(cfg, logger, svc.orch, coord, svc.vcs, svc.orch, tutorials, probe, diag); err != nil {
		return nil, fmt.Errorf("management library: %w", err)
	}
	// The library reads the vm nodes' image files for the checks before a deploy
	svc.orch.UseVMImages(svc.library)
	if cfg.Observer.ModelProxy.Enabled {
		if svc.modelProxy, err = buildModelProxy(cfg, svc.orch.ActorIdentities(), svc.orch.ModelExchanges(), svc.orch.ObserverRuns(), logger); err != nil {
			return nil, fmt.Errorf("build model proxy: %w", err)
		}
	}
	return svc, nil
}

// bindControlPlane is the "Starting control plane" stage: it builds the
// services and binds the servers, and reports the bound API address.
func bindControlPlane(ctx context.Context, w io.Writer, cfg *config.AppConfig, configPath string, adapters hostAdapters, diag *diagnostics.Service, streams *streamScope, logger *slog.Logger) (*services, *listening, error) {
	var svc *services
	var bound *listening
	err := stage(w, "Starting control plane", func() (string, error) {
		var err error
		if svc, err = buildServices(ctx, cfg, configPath, adapters.ports(), diag, adapters.probe, logger); err != nil {
			return "", err
		}
		if bound, err = listen(ctx, cfg, newServerHandler(cfg, svc, streams, logger), svc.modelProxy); err != nil {
			svc.Close()
			return "", err
		}
		return "Control plane ready on " + bound.address(), nil
	})
	return svc, bound, err
}

// Close stops the services' background work: the GitHub sessions and
// workers, then the management library; either may not exist yet.
func (s *services) Close() {
	if s.github.auth != nil {
		ctx, cancel := context.WithTimeout(context.Background(), s.stopGrace)
		defer cancel()
		_ = s.github.auth.Shutdown(ctx)
	}
	if s.library != nil {
		_ = s.library.Close()
	}
}

// buildModelProxy builds the observer's model proxy over the orchestrator's
// actor identities, live-watcher hub and open runs. Each actor brings its
// own provider chain, bound to its identity token at deploy.
func buildModelProxy(cfg *config.AppConfig, identities *modelproxy.Registry, hub *modelproxy.Hub, runs modelproxy.RunLocator, logger *slog.Logger) (*modelproxy.Proxy, error) {
	mp := cfg.Observer.ModelProxy
	return modelproxy.New(modelproxy.Config{AllowedPaths: mp.AllowedPaths, FailoverErrors: mp.FailoverErrors, MaxRequestBytes: mp.MaxRequestBytes}, identities, hub, runs, logger)
}

// newServerHandler is the server's whole HTTP surface: every Connect
// service, both node WebSockets and the built frontend on one mux, behind
// serverHandler's chain. Streams and WebSockets end with streams.
func newServerHandler(cfg *config.AppConfig, svc *services, streams *streamScope, logger *slog.Logger) http.Handler {
	chunk := cfg.Management.ExportChunkBytes
	opts := append(api.HandlerOptions(cfg.Management, logger), connect.WithInterceptors(streams))
	mux := http.NewServeMux()
	mux.Handle(heraclesv1connect.NewControlServiceHandler(api.NewControlHandler(svc.orch, chunk, logger), opts...))
	mux.Handle(heraclesv1connect.NewManagementServiceHandler(api.NewManagementHandler(svc.library, chunk, logger), opts...))
	mux.Handle(heraclesv1connect.NewTutorialServiceHandler(api.NewTutorialHandler(svc.library), opts...))
	mux.Handle(heraclesv1connect.NewDiagnosticsServiceHandler(api.NewDiagnosticsHandler(svc.diag), opts...))
	mux.Handle(heraclesv1connect.NewHostUsageServiceHandler(api.NewHostUsageHandler(svc.hostUsage), opts...))
	mux.Handle(heraclesv1connect.NewVersionControlServiceHandler(api.NewVersionControlHandler(svc.vcs, svc.github.auth, logger), opts...))
	mux.Handle(heraclesv1connect.NewEditingServiceHandler(api.NewEditingHandler(svc.editing, logger), opts...))
	mux.Handle(api.NoStore(heraclesv1connect.NewGitHubServiceHandler(api.NewGitHubHandler(svc.github.auth, logger), opts...)))
	shellPath, shell := api.NewShellHandler(svc.orch, cfg.API, cfg.Shell, logger)
	mux.Handle(shellPath, streams.Wrap(shell))
	displayPath, display := api.NewDisplayHandler(svc.orch, cfg.API, cfg.Display, logger)
	mux.Handle(displayPath, streams.Wrap(display))
	mux.Handle(api.NewStaticSiteHandler(cfg.Paths.FrontendDistDir, logger))
	return serverHandler(cfg, mux, svc.github.policy)
}

// staleState reaps the containers and scenario networks a crashed previous
// run of this home left behind, and counts every home's. docker.Client
// satisfies it.
type staleState interface {
	RemoveByLabels(ctx context.Context, labels map[string]string) (int, error)
	RemoveNetworksByLabels(ctx context.Context, labels map[string]string) (int, error)
	HomeCensus(ctx context.Context) (docker.HomeCensus, error)
}

// firewallResetter drops the scenario firewall rules a crashed run of this
// home left behind, and the tables of homes that own nothing any more.
// deployment.HostBoundary satisfies it.
type firewallResetter interface {
	Reset(ctx context.Context) error
	DropStale(ctx context.Context, live func(home string) bool) (int, error)
}

// reconcileStaleState removes what a crashed previous run of this home
// (home, a deployment.HomeID) left behind, logging on ctx's logger. Other
// homes' containers and networks are another running instance's, and are
// never touched. Legacy ones, which an older binary made without a home
// label, are kept too, since a still-running older instance may own them: a
// warning counts them and says how to remove them. A firewall table is
// dropped only once its home, legacy included, owns no container or network
// on the host. Only the container sweep can fail startup, since a leftover
// container blocks a redeploy; a deploy recreates networks and rules, so
// their cleanup only warns.
func reconcileStaleState(ctx context.Context, home string, state staleState, firewall firewallResetter) error {
	logger := logging.FromContext(ctx, nil)
	containers, err := state.RemoveByLabels(ctx, map[string]string{docker.HomeLabel: home})
	if err != nil {
		return fmt.Errorf("sweep stale containers: %w", err)
	}
	if containers > 0 {
		logger.Info("removed stale containers left by a previous run", "count", containers, "home", home)
	}
	networks, err := state.RemoveNetworksByLabels(ctx, map[string]string{docker.HomeLabel: home, docker.NetworkLabel: ""})
	if err != nil {
		logger.Warn("could not remove every stale scenario network", "removed", networks, "error", err)
	} else if networks > 0 {
		logger.Info("removed stale scenario networks left by a previous run", "count", networks, "home", home)
	}
	if err := firewall.Reset(ctx); err != nil {
		logger.Warn("could not reset stale scenario firewall rules", "error", err)
	}
	census, err := state.HomeCensus(ctx)
	if err != nil {
		logger.Warn("could not count other instances' resources; their firewall tables are kept", "error", err)
		return nil
	}
	warnLegacy(logger, census)
	dropped, err := firewall.DropStale(ctx, census.Live)
	if err != nil {
		logger.Warn("could not drop the firewall tables of instances that left nothing running", "error", err)
	} else if dropped > 0 {
		logger.Info("dropped the firewall tables of instances that left nothing running", "count", dropped)
	}
	return nil
}

// legacyHint tells the operator how to remove legacy resources.
const legacyHint = "stop any Heracles instance older than this one, then remove them on the Docker page (Heracles resources of no home) or with docker rm -f and docker network rm; docker ps -a --filter label=heracles.scenario lists them with the ones of other homes, which carry a heracles.home label"

// warnLegacy logs one warning counting the legacy containers and networks
// census found, if any.
func warnLegacy(logger *slog.Logger, census docker.HomeCensus) {
	containers, networks := census.Containers[""], census.Networks[""]
	if containers == 0 && networks == 0 {
		return
	}
	logger.Warn("kept Heracles containers and networks without a home label, made by an older binary that may still run them",
		"containers", containers, "networks", networks, "hint", legacyHint)
}

// shutdownScenarios tears down every running scenario within
// orchestration.teardown_timeout, on ctx's values but not its cancellation:
// ctx has already ended when the signal arrived.
func shutdownScenarios(ctx context.Context, cfg *config.AppConfig, orch *orchestration.Orchestrator) error {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), cfg.Orchestration.TeardownTimeout)
	defer cancel()
	return orch.Shutdown(ctx)
}
