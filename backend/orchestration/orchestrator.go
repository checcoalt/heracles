// Package orchestration is the backend's control plane (layer L3): the
// Orchestrator behind Control builds, deploys and tears down scenarios,
// tracks the running ones, and serves their observation, host resources and
// configuration to the api layer.
package orchestration

import (
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"sync"
	"sync/atomic"
	"time"

	"heracles/backend/config"
	"heracles/backend/domain/capture"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/hardware"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/domain/scenario/storage"
	domainvcs "heracles/backend/domain/vcs"
	"heracles/backend/logging"
	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/orchestration/observer/modelproxy"
	"heracles/backend/orchestration/registry"
	"heracles/backend/orchestration/session"
	"heracles/backend/orchestration/sources"
	"heracles/backend/schema"
)

// Orchestrator implements Control: it runs scenarios through the injected
// host adapters and tracks the live ones in its registry.
type Orchestrator struct {
	// cfg is the configuration frozen at boot; PutConfig changes only
	// savedCfg.
	cfg *config.AppConfig
	// home is the instance's home id (deployment.HomeID of the frozen
	// scenarios directory): it scopes every container and network it owns.
	home      string
	deployer  deployment.Deployer
	linker    ethernet.Linker
	port      hardware.Port
	host      hardware.Host
	radio     wifi.Driver
	canMedium canbus.Medium
	registry  *registry.Registry[*session.Session]
	logger    *slog.Logger

	// sources serializes source access per scenario, shared with the
	// management Library: a deploy snapshots and registers under the same
	// lock a Delete checks the registry under.
	sources *sources.Coordinator

	egress   deployment.EgressRules
	resolver deployment.HostResolver
	// runs holds the observer run each running scenario writes into, and
	// capturer is the port its link captures open through (nil captures
	// nothing).
	capturer capture.Opener
	// provenance identifies the sources each deploy snapshotted, for its run
	// to record; nil records none.
	provenance SourceProvenance
	// actors owns the identity tokens actor nodes present to the observer's
	// model proxy: deploys mint them, teardowns revoke them. nil when the
	// proxy is disabled.
	actors *modelproxy.Registry

	// hostClaims keeps the simulated radios, a passthrough port or a real
	// radio to one scenario at a time.
	hostClaims medium.Claims
	// devClaims keeps a hardware-in-the-loop device to one scenario at a time.
	devClaims deployment.DeviceClaims
	// portClaims keeps each published host port to one running scenario,
	// and portProbe finds the ones other programs hold (nil probes none).
	portClaims *deployment.PortClaims
	portProbe  deployment.PortProbe
	// compiler compiles OpenPLC Editor projects, for checks and deploys alike.
	compiler *deployment.OpenPLCCompiler

	// buildsImages is read-locked by each build and each startup of a deploy,
	// whose images have no container yet, and locked by a prune of the images.
	buildsImages sync.RWMutex

	// radioLinks addresses radio interfaces in node namespaces.
	radioLinks wifi.Links

	putConfigMu sync.Mutex
	configPath  string

	// lifecycle orders registrations against Shutdown: a deploy registers
	// under its read lock, Shutdown sets closed under its write lock.
	lifecycle sync.RWMutex
	closed    bool

	// savedCfg is what PutConfig has written to config.toml, starting equal
	// to cfg at boot; only GetConfig (the Settings UI) reads it. A restart is
	// what makes savedCfg become cfg.
	savedCfg atomic.Pointer[config.AppConfig]
}

// Adapters are the host-side ports an Orchestrator drives; a nil port
// disables what needs it.
type Adapters struct {
	Deployer   deployment.Deployer
	Linker     ethernet.Linker
	Port       hardware.Port
	Host       hardware.Host
	Radio      wifi.Driver
	RadioLinks wifi.Links
	CANMedium  canbus.Medium
	Egress     deployment.EgressRules
	Resolver   deployment.HostResolver
	Capturer   capture.Opener
	PortProbe  deployment.PortProbe
}

// New builds an orchestrator over the frozen configuration (saved at
// configPath), the host adapters, and the process's source coordinator.
func New(cfg *config.AppConfig, configPath string, a Adapters, coord *sources.Coordinator, logger *slog.Logger) *Orchestrator {
	o := &Orchestrator{
		sources:    coord,
		cfg:        cfg,
		home:       deployment.HomeID(cfg.Paths.ScenariosDir),
		configPath: configPath,
		deployer:   a.Deployer,
		linker:     a.Linker,
		port:       a.Port,
		host:       a.Host,
		radio:      a.Radio,
		radioLinks: a.RadioLinks,
		portClaims: deployment.NewPortClaims(),
		portProbe:  a.PortProbe,
		compiler: deployment.NewOpenPLCCompiler(a.Deployer, builtImages(cfg)[deployment.FrameworkOpenPLC], cfg.Deployment.OpenPLCCompileTimeout,
			cfg.Deployment.OpenPLCProjectMaxBytes, cfg.Deployment.DefaultPidsLimit, cfg.Deployment.FailureLogLines),
		canMedium: a.CANMedium,
		egress:    a.Egress,
		resolver:  a.Resolver,
		capturer:  a.Capturer,
		registry:  registry.New[*session.Session](),
		logger:    logging.WithComponent(logger, "orchestration"),
	}
	if cfg.Observer.ModelProxy.Enabled {
		o.actors = modelproxy.NewRegistry()
	}
	o.savedCfg.Store(cfg)
	return o
}

// SourceProvenance identifies the sources a deploy snapshotted by content
// and commit (the version-control service). It is called under the
// scenario's source lock the snapshot was taken under.
type SourceProvenance interface {
	SnapshotProvenance(ctx context.Context, id string, snap *storage.Snapshot) (domainvcs.Provenance, error)
}

// UseSourceProvenance installs the provenance every later deploy records;
// call it once before serving (its implementation is built over o).
func (o *Orchestrator) UseSourceProvenance(p SourceProvenance) {
	o.provenance = p
}

// CurrentRun returns the observer run scenario id is being recorded in, nil
// when it is not running or not recorded. The model proxy, which lives outside
// the session, finds there where to write.
func (o *Orchestrator) CurrentRun(id string) *observer.Run {
	if rs := o.registry.Get(id); rs != nil {
		return rs.Run
	}
	return nil
}

// ActorIdentities returns the registry of actor identity tokens, for the
// composition root to hand to the model proxy; nil when the proxy is
// disabled.
func (o *Orchestrator) ActorIdentities() *modelproxy.Registry {
	return o.actors
}

// sessionLogging builds scenario id's logger, which publishes every record
// through publish and writes it to dir's var/deploy.log, or to the console
// alone when that file cannot be opened.
func (o *Orchestrator) sessionLogging(ctx context.Context, id, dir string, publish func(events.Event)) session.LoggingConfig {
	file, err := createDeployLog(ctx, dir)
	if err != nil {
		logging.FromContext(ctx, o.logger).Warn("cannot open scenario deploy.log", "scenario_id", id, "error", err)
		return session.LoggingConfig{Logger: o.scenarioLogger(id, publish)}
	}
	return session.LoggingConfig{Logger: o.scenarioLogger(id, publish, file), DeployLogFile: file}
}

// scenarioLogger returns a logger for scenario id at the configured level,
// writing to the console and to each of extra, that also publishes every
// record it accepts through publish. The component is bound over the event
// logger, so the event carries it in its own field.
func (o *Orchestrator) scenarioLogger(id string, publish func(events.Event), extra ...io.Writer) *slog.Logger {
	cfg := o.cfg.Logging
	logger := events.NewEventLogger(logging.New(cfg.Level, cfg.Format, cfg.Color, extra...), publish)
	return logging.WithScenario(logging.WithComponent(logger, "orchestration"), id)
}

// Orchestrator implements the client-facing Control surface.
var _ Control = (*Orchestrator)(nil)

// List summarises every scenario available to run by reading the scenarios
// root. Each summary carries the source revision it was read at, the
// revision a client deleting or re-describing that scenario must present,
// the GitHub repository it is linked to, if any, the phase of its
// session ("stopped" without one, or "failed" with the reason while its last
// deploy is recorded as failed) and when its sources last changed. A
// scenario that cannot be read is listed with the reason in LoadError; one
// deleted meanwhile is left out.
func (o *Orchestrator) List(ctx context.Context) ([]session.Summary, error) {
	ids, err := o.sources.Repo().IDs(ctx)
	if err != nil {
		return nil, err
	}
	summaries := make([]session.Summary, 0, len(ids))
	for _, id := range ids {
		summary, err := o.summarize(ctx, id)
		if errors.Is(err, ErrScenarioNotFound) {
			continue
		}
		if err != nil {
			return nil, err
		}
		summaries = append(summaries, summary)
	}
	// A listing cut short would report every scenario left as unreadable
	return summaries, ctx.Err()
}

// summarize builds scenario id's entry of the listing, reading once more the
// sources that change during the read. It fails with ErrScenarioNotFound when
// the scenario is gone; any other failed read is the entry's LoadError.
func (o *Orchestrator) summarize(ctx context.Context, id string) (session.Summary, error) {
	dir, err := o.sources.Repo().Dir(id)
	if err != nil {
		return session.Summary{}, err
	}
	summary, err := o.readSummary(ctx, id)
	if errors.Is(err, sources.ErrSourceUnstable) {
		summary, err = o.readSummary(ctx, id)
	}
	if errors.Is(err, ErrScenarioNotFound) {
		return session.Summary{}, err
	}
	if err != nil {
		summary = session.Summary{ID: id, LoadError: failureReason(err.Error())}
	}
	summary.Phase, summary.Failure = o.listedPhase(ctx, id, dir)
	return summary, nil
}

// readSummary reads from scenario id's sources the part of its listing entry
// they give, with the revision it was read at.
func (o *Orchestrator) readSummary(ctx context.Context, id string) (session.Summary, error) {
	var summary session.Summary
	rev, err := o.sources.ReadState(ctx, id, func(st storage.SourceState) error {
		// Kept out of the read's own error: the revision still lets the
		// client delete a scenario whose sources do not load
		var sc *schema.Scenario
		err := st.Check()
		if err == nil {
			sc, err = o.sources.Repo().Load(ctx, id)
		}
		if err != nil {
			summary = session.Summary{ID: id, LoadError: failureReason(err.Error())}
		} else {
			summary = session.Summarize(id, sc)
		}
		summary.GitHubRepository = o.linkedRemote(ctx, id, st.Instance)
		summary.UpdatedAt = st.ModTime()
		return nil
	})
	summary.Revision = rev
	return summary, err
}

// linkedRemote returns the GitHub repository of scenario id, whose identity is
// instance, zero when it has none or when its binding cannot be read: the
// scenario's version-control status reports that problem, so the listing goes
// on without it.
func (o *Orchestrator) linkedRemote(ctx context.Context, id, instance string) storage.RemoteRepository {
	binding, err := o.sources.Repo().ReadBinding(ctx, id, instance)
	if err == nil {
		return binding.Remote
	}
	if !errors.Is(err, storage.ErrNotLinked) {
		logging.FromContext(ctx, o.logger).Debug("listing scenario without its unreadable remote", "scenario_id", id, "error", err)
	}
	return storage.RemoteRepository{}
}

// builtImages maps cfg onto the framework images Heracles builds from a
// context, each with its [deployment.build_args] overrides.
func builtImages(cfg *config.AppConfig) map[deployment.FrameworkImageKey]deployment.FrameworkImage {
	d := cfg.Deployment
	return map[deployment.FrameworkImageKey]deployment.FrameworkImage{
		deployment.FrameworkRunner:  {Ref: d.RunnerImage, ContextDir: d.RunnerContext, BuildArgs: d.BuildArgs.Runner},
		deployment.FrameworkQemu:    {Ref: d.QEMUImage, ContextDir: d.QEMUContext, BuildArgs: d.BuildArgs.QEMU},
		deployment.FrameworkFRR:     {Ref: d.FRRImage, ContextDir: d.FRRContext, BuildArgs: d.BuildArgs.FRR},
		deployment.FrameworkOpenPLC: {Ref: d.OpenPLCImage, ContextDir: d.OpenPLCContext, Dockerfile: d.OpenPLCDockerfile, BuildArgs: d.BuildArgs.OpenPLC},
	}
}

// deploymentConfig maps the configuration onto a deployment manager's.
func (o *Orchestrator) deploymentConfig() deployment.ManagerConfig {
	cfg := o.cfg
	framework := builtImages(cfg)
	framework[deployment.FrameworkHardware] = deployment.FrameworkImage{Ref: cfg.Hardware.Image, Cmd: cfg.Hardware.IdleCmd}
	return deployment.ManagerConfig{
		Home:      o.home,
		Framework: framework,
		Hardware: deployment.HardwareConfig{
			Devices:     cfg.Hardware.Devices,
			HandshakeMs: cfg.Hardware.HandshakeTimeout.Milliseconds(),
		},
		Logging: deployment.LoggingConfig{
			Level:                cfg.Logging.Level,
			Format:               cfg.Logging.Format,
			IOSnapshotIntervalMs: cfg.Logging.IOSnapshotInterval.Milliseconds(),
		},
		FailureLogLines:       cfg.Deployment.FailureLogLines,
		OpenPLCStep:           cfg.Deployment.OpenPLCStep,
		BusExchangeTimeout:    cfg.Signal.ExchangeTimeout,
		OpenPLCCompiler:       o.compiler,
		DefaultPidsLimit:      cfg.Deployment.DefaultPidsLimit,
		BindMountAllowlist:    cfg.Deployment.BindMountAllowlist,
		Egress:                o.egress,
		Resolver:              o.resolver,
		DNSBlackhole:          cfg.Deployment.DNSBlackhole,
		PublishAddress:        cfg.Deployment.PublishedPortAddress,
		DeviceClaims:          &o.devClaims,
		PullAlways:            cfg.Deployment.PullAlways,
		Actor:                 o.actorConfig(),
		NetworkAttachTimeout:  cfg.Deployment.NetworkAttachTimeout,
		NetworkAttachInterval: cfg.Deployment.NetworkAttachInterval,
		CleanupTimeout:        cfg.Deployment.CleanupTimeout,
	}
}

// OpenPLCProgram returns the program an openplc node runs out of its archive,
// compiled when that is an Editor project (deployment.OpenPLCCompiler.Program);
// a Docker daemon that cannot be reached fails it with
// session.ErrDockerUnreachable.
func (o *Orchestrator) OpenPLCProgram(ctx context.Context, archive []byte) ([]byte, error) {
	program, err := o.compiler.Program(ctx, archive)
	err = session.DockerError(err)
	if errors.Is(err, fs.ErrNotExist) && !errors.Is(err, session.ErrDockerUnreachable) {
		// A build context this host lacks, which must not read as a missing scenario
		err = errors.New(err.Error())
	}
	return program, err
}

// actorConfig wires actor nodes to the model proxy, or returns nil when the
// proxy is disabled.
func (o *Orchestrator) actorConfig() *deployment.ActorConfig {
	if o.actors == nil {
		return nil
	}
	// Config validation already checked the listen address
	port, _ := o.cfg.Observer.ModelProxy.Port()
	return &deployment.ActorConfig{ProxyPort: port, Credentials: o.actors}
}

// Build builds every image scenario id's nodes need, if id is still at
// expectedRevision, and streams the build's progress until it ends; the
// Progress ends with session.ErrDockerUnreachable when the daemon could not be
// reached.
func (o *Orchestrator) Build(ctx context.Context, id, expectedRevision string) (Progress, error) {
	if err := ctx.Err(); err != nil {
		return Progress{}, err
	}
	repo := o.sources.Repo()
	dir, err := repo.Dir(id)
	if err != nil {
		return Progress{}, fmt.Errorf("scenario %q: %w", id, err)
	}
	// A build reads only the descriptor and the node types it resolves, so a
	// coordinated read at the revision the caller saw is all it consumes
	var sc *schema.Scenario
	if _, err := o.sources.ReadAt(ctx, id, expectedRevision, func() error {
		var err error
		sc, err = repo.Load(ctx, id)
		return err
	}); err != nil {
		return Progress{}, fmt.Errorf("scenario %q: %w", id, err)
	}
	stream := make(chan events.Event, o.cfg.Orchestration.EventBufferSize)
	var failure outcome
	go o.runBuild(ctx, id, dir, sc, stream, &failure)
	return NewProgress(stream, failure.get), nil
}

// outcome holds the error an operation running in the background ended
// with, for the Progress its caller reads.
type outcome struct {
	mu  sync.Mutex
	err error
}

// set records err as the operation's outcome.
func (o *outcome) set(err error) {
	o.mu.Lock()
	defer o.mu.Unlock()
	o.err = err
}

// get returns the recorded outcome, nil until one is set.
func (o *outcome) get() error {
	o.mu.Lock()
	defer o.mu.Unlock()
	return o.err
}

// runBuild builds sc's images, logging progress and outcome through the
// scenario's logger, which writes deploy.log and sends each record on
// stream; it closes stream when the build ends, after recording a failure,
// marked by session.DockerError, in failure. A record finding no room once
// ctx has ended is dropped.
func (o *Orchestrator) runBuild(ctx context.Context, id, dir string, sc *schema.Scenario, stream chan<- events.Event, failure *outcome) {
	defer close(stream)
	send := func(e events.Event) {
		e.Scenario = id
		select {
		case stream <- e:
		case <-ctx.Done():
		}
	}
	// The operator is trying again: the last deploy's failure is history
	o.forgetDeployFailure(ctx, id, dir)
	sessLog := o.sessionLogging(ctx, id, dir, send)
	if sessLog.DeployLogFile != nil {
		defer func() { _ = sessLog.DeployLogFile.Close() }()
	}
	logger := sessLog.Logger
	mgr := deployment.NewManager(o.deployer, id, o.deploymentConfig())
	// The build report text is the message the deploy shell shows.
	report := func(msg string) {
		logger.Info(msg) //nolint:sloglint // report text, not a constant
	}
	o.holdImages(report)
	defer o.buildsImages.RUnlock()
	if err := session.DockerError(mgr.BuildImages(logging.IntoContext(ctx, logger), sc.Nodes, report)); err != nil {
		failure.set(err)
		logger.Error("build failed", "error", err)
		return
	}
	logger.Info("build complete")
}

// eventsUntil forwards sess's events until done closes, then drains the ones
// already buffered and closes, never before done; it stops early when ctx
// ends, so an abandoned stream never pins a goroutine.
func eventsUntil(ctx context.Context, sess *session.Session, done <-chan struct{}) <-chan events.Event {
	sub, unsubscribe := sess.Events()
	out := make(chan events.Event)
	go func() {
		defer close(out)
		defer unsubscribe()
		forward := func(e events.Event) bool {
			select {
			case out <- e:
				return true
			case <-ctx.Done():
				return false
			}
		}
		for {
			select {
			case <-ctx.Done():
				return
			case e, ok := <-sub:
				if !ok {
					// The bus closed first: the stream still ends with done.
					select {
					case <-done:
					case <-ctx.Done():
					}
					return
				}
				if !forward(e) {
					return
				}
			case <-done:
				for {
					select {
					case e, ok := <-sub:
						if !ok || !forward(e) {
							return
						}
					default:
						return
					}
				}
			}
		}
	}()
	return out
}

// Deploy starts scenario id at expectedRevision in the background and
// streams its events until the startup ends, recording into an observer run
// when record is set or the scenario has an actor node. The sources are
// snapshotted and the session registered under the source lock, so a
// concurrent Delete either finishes first or finds the scenario running.
// A Docker daemon that cannot be reached is session.ErrDockerUnreachable: returned
// when a program's compile (OpenPLCProgram) meets it before the
// session starts, the Progress's Err when the startup does.
func (o *Orchestrator) Deploy(ctx context.Context, id, expectedRevision string, record bool) (Progress, error) {
	if err := ctx.Err(); err != nil {
		return Progress{}, err
	}
	dir, err := o.sources.Repo().Dir(id)
	if err != nil {
		return Progress{}, err
	}
	var progress Progress
	if _, err := o.sources.SnapshotAt(ctx, id, expectedRevision, func(snap *storage.Snapshot) error {
		var err error
		progress, err = o.startSession(ctx, id, dir, expectedRevision, snap, record)
		return err
	}); err != nil {
		return Progress{}, fmt.Errorf("scenario %q: %w", id, err)
	}
	return progress, nil
}

// startupFailure returns the error sess's startup failed with, nil when it
// came up, whatever happened to it afterwards.
func startupFailure(sess *session.Session) error {
	err := sess.FailureErr()
	var startup *session.StartupError
	if !errors.As(err, &startup) {
		return nil
	}
	return err
}

// ensureOpcuaPKI issues what the scenario PKI behind sc's secured OPC UA
// bindings misses into scenario id's live src/pki, under the source lock
// Deploy holds, and returns that directory for the deploy to mount.
func (o *Orchestrator) ensureOpcuaPKI(id string, sc *schema.Scenario) (string, error) {
	srcDir, err := o.sources.Repo().SrcDir(id)
	if err != nil {
		return "", err
	}
	cfg := deployment.OpcuaPKIConfig{
		KeyBits:  o.cfg.Deployment.OpcuaKeyBits,
		Validity: o.cfg.Deployment.OpcuaCertificateValidity,
	}
	dir, err := deployment.EnsureOpcuaPKI(srcDir, sc.Nodes, cfg, time.Now())
	if err != nil {
		return "", fmt.Errorf("opcua pki: %w", err)
	}
	return dir, nil
}

// startSession loads scenario id from snap, claims its media, opens its
// observer run when record is set or an actor needs it, registers its
// session and starts it, under Deploy's source lock. On success the session
// owns snap and removes it after teardown; on failure the caller removes it.
func (o *Orchestrator) startSession(ctx context.Context, id, dir, revision string, snap *storage.Snapshot, record bool) (_ Progress, err error) {
	o.lifecycle.RLock()
	defer o.lifecycle.RUnlock()
	if o.closed {
		return Progress{}, ErrShuttingDown
	}
	if o.registry.IsRunning(id) {
		return Progress{}, session.ErrAlreadyRunning
	}
	sc, err := o.loadDeployable(ctx, id, snap)
	if err != nil {
		return Progress{}, err
	}
	if err := o.claimHostPorts(id, sc); err != nil {
		return Progress{}, err
	}
	defer func() {
		if err != nil {
			o.releaseClaims(id)
		}
	}()
	pkiDir, err := o.ensureOpcuaPKI(id, sc)
	if err != nil {
		return Progress{}, err
	}
	wifiMgr, hwMgr, err := o.claimMedia(id, sc)
	if err != nil {
		return Progress{}, err
	}
	// An actor's model calls are recorded into the run, so it cannot go without one
	var run *observer.Run
	if record || sc.HasActor() {
		if run, err = o.openRun(ctx, id, dir, revision, snap); err != nil {
			return Progress{}, err
		}
	}
	sess := session.New(o.sessionConfig(ctx, id, dir, pkiDir, sc, snap, run, wifiMgr, hwMgr))
	runCtx, cancel := context.WithCancelCause(context.Background())
	rs := &registry.RunningScenario[*session.Session]{Session: sess, Run: run, Cancel: cancel, Done: make(chan struct{})}
	// Under the source lock nothing else registers id since the check above
	if !o.registry.Add(id, rs) {
		panic(fmt.Sprintf("orchestration: scenario %q registered twice under its source lock", id))
	}
	// Registered first, so the listing goes from the old failure to this session
	o.forgetDeployFailure(ctx, id, dir)
	// Subscribe before the first event, so the deploy stream misses none
	deployEvents := eventsUntil(ctx, sess, sess.StartupDone())
	if run != nil {
		sess.Emit(events.EventInfo, "observing run "+run.ID)
	} else {
		sess.Emit(events.EventInfo, "not recording this run")
	}
	go o.runUntilTeardown(runCtx, id, dir, rs, snap)
	return NewProgress(deployEvents, func() error { return startupFailure(sess) }), nil
}

// loadDeployable loads the scenario id's snap holds with its nodes' signals
// read from their code, refusing with ErrNotDeployable one with any of the
// problems CheckScenario lists.
func (o *Orchestrator) loadDeployable(ctx context.Context, id string, snap *storage.Snapshot) (*schema.Scenario, error) {
	sc, err := o.sources.Repo().LoadSnapshot(ctx, snap)
	if err != nil {
		return nil, err
	}
	code, fileProblems, err := o.readNodeFiles(ctx, snap.SrcDir(), sc.Nodes)
	if err != nil {
		return nil, err
	}
	problems, err := o.deployProblems(ctx, id, sc, code, fileProblems)
	if err != nil {
		return nil, err
	}
	return sc, notDeployable(problems)
}

// releaseClaims frees the host ports and resources scenario id holds.
func (o *Orchestrator) releaseClaims(id string) {
	o.hostClaims.Release(id)
	o.portClaims.Release(id)
}

// mediaPlan is what a scenario's wireless and hardware mediums do, and the host
// resources they take.
type mediaPlan struct {
	wifi     wifi.Plan
	hardware hardware.Plan
	claims   []medium.Claim
}

// planMedia derives sc's mediaPlan, with a problem for each port or radio this
// host cannot give it.
func (o *Orchestrator) planMedia(sc *schema.Scenario) (mediaPlan, []ScenarioProblem) {
	wifiPlan := wifi.BuildPlan(sc.Nodes, sc.Links)
	hwPlan, problems := hardware.BuildPlan(sc.Nodes, sc.Links, o.cfg.Hardware.Ports)
	claims := hwPlan.Claims()
	if len(wifiPlan.Radios) > 0 {
		// mac80211_hwsim is one module for the whole host
		claims = append(claims, medium.Claim{Node: wifiPlan.Radios[0].Node, Resource: "the simulated wifi radios", Exclusive: true})
	}
	return mediaPlan{wifi: wifiPlan, hardware: hwPlan, claims: claims}, problems
}

// claimMedia builds scenario id's wireless and hardware managers, claiming the
// host resources both plans take: the claim closes the window between two
// deploys' checks. On failure nothing stays claimed.
func (o *Orchestrator) claimMedia(id string, sc *schema.Scenario) (*wifi.Manager, *hardware.Manager, error) {
	media, problems := o.planMedia(sc)
	if err := notDeployable(problems); err != nil {
		return nil, nil, err
	}
	if err := notDeployable(conflictProblems(o.hostClaims.Take(id, media.claims))); err != nil {
		return nil, nil, err
	}
	return wifi.NewManager(o.radio, o.radioLinks, media.wifi),
		hardware.NewManager(o.port, o.host, o.radio, media.hardware, o.cfg.API.Address), nil
}

// openRun opens scenario id's observer run, noting in it when its sources
// could not be identified, which never refuses the deploy.
func (o *Orchestrator) openRun(ctx context.Context, id, dir, revision string, snap *storage.Snapshot) (*observer.Run, error) {
	source, sourceErr := o.identifySources(ctx, id, snap)
	run, err := observer.Open(ctx, dir, id, revision, source, time.Now(), observer.Limits{ChunkBytes: o.cfg.Observer.ChunkBytes, MaxRunBytes: o.cfg.Observer.MaxRunBytes})
	if err != nil {
		return nil, err
	}
	if sourceErr != nil {
		_ = run.Note(ctx, "sources not identified: "+sourceErr.Error())
	}
	return run, nil
}

// sessionConfig assembles scenario id's session from the configuration and
// what startSession prepared, with a fresh event bus its logger publishes to.
func (o *Orchestrator) sessionConfig(ctx context.Context, id, dir, pkiDir string, sc *schema.Scenario, snap *storage.Snapshot, run *observer.Run, wifiMgr *wifi.Manager, hwMgr *hardware.Manager) session.Config {
	cfg := o.cfg
	bus := events.NewEventBus(cfg.Orchestration.EventBufferSize)
	publish := func(e events.Event) {
		e.Scenario = id
		bus.Publish(e)
	}
	return session.Config{
		ID:                   id,
		Scenario:             sc,
		Dir:                  dir,
		SrcDir:               snap.SrcDir(),
		PKIDir:               pkiDir,
		Sources:              snap,
		Deployer:             o.deployer,
		Linker:               o.linker,
		CANMedium:            o.canMedium,
		WifiMgr:              wifiMgr,
		HardwareMgr:          hwMgr,
		Bus:                  bus,
		Deployment:           o.deploymentConfig(),
		VMDir:                cfg.Paths.VMDir,
		ReadyTimeout:         cfg.Deployment.ReadinessTimeout,
		ReadyInterval:        cfg.Deployment.ReadinessInterval,
		Run:                  run,
		Capturer:             o.capturer,
		SignalSampleInterval: cfg.Observer.SignalSampleInterval,
		ActorWorkspace:       cfg.Observer.ActorWorkspace,
		EvidenceTimeout:      cfg.Orchestration.EvidenceTimeout,
		MediaQueueRecords:    cfg.Observer.MediaQueueRecords,
		SignalMaxConns:       cfg.Signal.MaxConnections,
		SignalStartMargin:    cfg.Signal.StartMargin,
		SignalStartTimeout:   cfg.Signal.StartTimeout,
		CANDefaultBitrate:    cfg.CAN.DefaultBitrate,
		CANTxQueueFrames:     cfg.CAN.TxQueueFrames,
		CANRestart:           cfg.CAN.Restart,
		Logging:              o.sessionLogging(ctx, id, dir, publish),
	}
}

// holdImages read-locks buildsImages, first reporting that it waits when a
// prune of the images is under way. The caller unlocks it.
func (o *Orchestrator) holdImages(report func(string)) {
	if o.buildsImages.TryRLock() {
		return
	}
	report("waiting for the clean-up of the images to end")
	o.buildsImages.RLock()
}

// runUntilTeardown runs the session until it ends, then records a deploy
// that failed in dir, closes its run and frees every claim before the
// registry admits a redeploy of id.
func (o *Orchestrator) runUntilTeardown(runCtx context.Context, id, dir string, rs *registry.RunningScenario[*session.Session], snap *storage.Snapshot) {
	o.holdImages(func(msg string) { rs.Session.Emit(events.EventInfo, msg) })
	go func() {
		<-rs.Session.StartupDone()
		o.buildsImages.RUnlock()
	}()
	// The session publishes its own failure as an event
	runErr := rs.Session.Run(runCtx)

	// Release what the deploy claimed, under a context the cancel did not end
	ctx := logging.IntoContext(context.WithoutCancel(runCtx), o.logger)
	// A startup cut short by Destroy or by the shutdown did not fail
	var startup *session.StartupError
	if errors.As(runErr, &startup) && context.Cause(runCtx) == nil {
		o.recordDeployFailure(ctx, id, dir, rs.Session.Failure())
	}
	if run := rs.Run; run != nil {
		if err := run.Close(ctx, closeReason(runCtx), time.Now()); err != nil {
			o.logger.Warn("cannot close observer run", "scenario_id", id, "run_id", run.ID, "error", err)
		}
	}
	o.releaseClaims(id)
	if err := snap.Remove(ctx); err != nil {
		o.logger.Warn("cannot remove deploy snapshot", "scenario_id", id, "error", err)
	}
	o.registry.Remove(id)
	close(rs.Done)
}

// identifySources returns the provenance of snap for scenario id's run, nil
// without a SourceProvenance or when identifying fails, with the failure.
func (o *Orchestrator) identifySources(ctx context.Context, id string, snap *storage.Snapshot) (*observer.Source, error) {
	if o.provenance == nil {
		return nil, nil
	}
	p, err := o.provenance.SnapshotProvenance(ctx, id, snap)
	if err != nil {
		return nil, err
	}
	return &observer.Source{Tree: p.Tree, Commit: p.Commit, Clean: p.Clean}, nil
}

// Destroy stops running scenario id and streams its teardown events until
// the teardown completes or ctx ends; the Progress ends with
// session.ErrDockerUnreachable when the teardown could not reach the daemon.
func (o *Orchestrator) Destroy(ctx context.Context, id string) (Progress, error) {
	rs, err := o.live(id)
	if err != nil {
		return Progress{}, err
	}
	stream := eventsUntil(ctx, rs.Session, rs.Done)
	rs.Cancel(errDestroyed)
	return NewProgress(stream, rs.Session.FailureErr), nil
}

// errDestroyed and errShutdown are the causes a scenario's context is
// cancelled with, so its observer run records why it ended.
var (
	errDestroyed = errors.New("scenario destroyed")
	errShutdown  = errors.New("backend shutting down")
)

// closeReason maps why a session's context ended to its run's close reason:
// cancelled by Destroy or by the backend's shutdown, or still live when the
// session returned on its own (a failed deploy or a fatal medium).
func closeReason(runCtx context.Context) observer.CloseReason {
	cause := context.Cause(runCtx)
	switch {
	case errors.Is(cause, errDestroyed):
		return observer.CloseDestroy
	case errors.Is(cause, errShutdown):
		return observer.CloseShutdown
	default:
		return observer.CloseFailed
	}
}

// Pause freezes every node's container in a running scenario.
func (o *Orchestrator) Pause(ctx context.Context, id string) error {
	return o.onLive(id, func(s *session.Session) error { return s.Pause(ctx) })
}

// Resume thaws every node's container in a paused scenario.
func (o *Orchestrator) Resume(ctx context.Context, id string) error {
	return o.onLive(id, func(s *session.Session) error { return s.Resume(ctx) })
}

// Status reports scenario id's phase, nodes and links, with the id of the
// observer run it writes, if any. A scenario that is not running has an
// empty phase, which is no error: a polling client cannot know in advance
// whether it is deployed. Failure is why it failed, or why its last deploy
// did.
func (o *Orchestrator) Status(ctx context.Context, id string) (session.Status, error) {
	dir, err := o.sources.Repo().Dir(id)
	if err != nil {
		return session.Status{}, fmt.Errorf("scenario %q: %w", id, err)
	}
	_, failure := o.listedPhase(ctx, id, dir)
	rs := o.registry.Get(id)
	if rs == nil {
		return session.Status{ScenarioID: id, Failure: failure}, nil
	}
	st := rs.Session.Status(ctx)
	st.Failure = failure
	if rs.Run != nil {
		st.RunID = rs.Run.ID
	}
	return st, nil
}

// Events streams a running scenario's events until cancelled.
func (o *Orchestrator) Events(ctx context.Context, id string) (<-chan events.Event, error) {
	rs, err := o.live(id)
	if err != nil {
		return nil, err
	}
	ch, unsubscribe := rs.Session.Events()
	go func() {
		<-ctx.Done()
		unsubscribe()
	}()
	return ch, nil
}

// Logs streams a node's container logs from a running scenario.
func (o *Orchestrator) Logs(ctx context.Context, id, node string, follow bool, tail int) (io.ReadCloser, error) {
	return fromLive(o, id, func(s *session.Session) (io.ReadCloser, error) { return s.Logs(ctx, node, follow, tail) })
}

// Metrics reports one node's observed resource usage in a running scenario.
func (o *Orchestrator) Metrics(ctx context.Context, id, node string) (session.NodeMetrics, error) {
	return fromLive(o, id, func(s *session.Session) (session.NodeMetrics, error) { return s.Metrics(ctx, node) })
}

// SignalDiagnostics reports an electrical signal's current values.
func (o *Orchestrator) SignalDiagnostics(_ context.Context, id, signalID string) (session.SignalDiagnostics, error) {
	rs, err := o.live(id)
	if err != nil {
		return session.SignalDiagnostics{}, err
	}
	return rs.Session.SignalDiagnostics(signalID)
}

// IsRunning reports whether scenario id is currently registered as running.
func (o *Orchestrator) IsRunning(id string) bool {
	return o.registry.IsRunning(id)
}

// RestartNode restarts one node's container in a running scenario.
func (o *Orchestrator) RestartNode(ctx context.Context, id, node string) error {
	return o.onLive(id, func(s *session.Session) error { return s.RestartNode(ctx, node) })
}

// StopNode stops one node's container in a running scenario.
func (o *Orchestrator) StopNode(ctx context.Context, id, node string) error {
	return o.onLive(id, func(s *session.Session) error { return s.StopNode(ctx, node) })
}

// RemoveNode stops, removes, and rebuilds one node's container in a running scenario.
func (o *Orchestrator) RemoveNode(ctx context.Context, id, node string) error {
	return o.onLive(id, func(s *session.Session) error { return s.RemoveNode(ctx, node) })
}

// ConditionLink changes the conditioning of a running scenario's wired link
// ending at node's iface, seen from that endpoint.
func (o *Orchestrator) ConditionLink(ctx context.Context, id, node, iface string, outbound, inbound schema.Conditioning) error {
	return o.onLive(id, func(s *session.Session) error { return s.ConditionLink(ctx, node, iface, outbound, inbound) })
}

// Snapshot saves a vm node's full running guest state under name.
func (o *Orchestrator) Snapshot(ctx context.Context, id, node, name string) error {
	return o.onLive(id, func(s *session.Session) error { return s.Snapshot(ctx, node, name) })
}

// RestoreSnapshot loads a vm node's snapshot previously written by Snapshot.
func (o *Orchestrator) RestoreSnapshot(ctx context.Context, id, node, name string) error {
	return o.onLive(id, func(s *session.Session) error { return s.RestoreSnapshot(ctx, node, name) })
}

// ListSnapshots lists a vm node's snapshots, newest first.
func (o *Orchestrator) ListSnapshots(ctx context.Context, id, node string) ([]session.SnapshotInfo, error) {
	return fromLive(o, id, func(s *session.Session) ([]session.SnapshotInfo, error) { return s.ListSnapshots(ctx, node) })
}

// Shell opens an interactive shell inside a node's container.
func (o *Orchestrator) Shell(ctx context.Context, id, node string) (session.ShellSession, error) {
	return fromLive(o, id, func(s *session.Session) (session.ShellSession, error) { return s.Shell(ctx, node) })
}

// Display opens an interactive bridge onto a vm node's guest framebuffer.
func (o *Orchestrator) Display(ctx context.Context, id, node string) (session.ShellSession, error) {
	return fromLive(o, id, func(s *session.Session) (session.ShellSession, error) { return s.Display(ctx, node) })
}

// Shutdown refuses every later Deploy with ErrShuttingDown, cancels every
// running scenario at once, then waits for each teardown; when ctx ends
// first it returns how many are still tearing down, wrapping ctx's error.
func (o *Orchestrator) Shutdown(ctx context.Context) error {
	stopping := o.close()
	for _, rs := range stopping {
		rs.Cancel(errShutdown)
	}
	for i, rs := range stopping {
		select {
		case <-rs.Done:
		case <-ctx.Done():
			return fmt.Errorf("%d of %d scenarios still tearing down: %w", len(stopping)-i, len(stopping), ctx.Err())
		}
	}
	if len(stopping) > 0 {
		o.logger.Info("stopped every scenario", "count", len(stopping))
	}
	return nil
}

// close marks the orchestrator closed and returns the scenarios registered
// so far; a deploy registering meanwhile finishes first.
func (o *Orchestrator) close() []*registry.RunningScenario[*session.Session] {
	o.lifecycle.Lock()
	defer o.lifecycle.Unlock()
	o.closed = true
	return o.registry.Entries()
}

// live returns running scenario id, or session.ErrNotRunning.
func (o *Orchestrator) live(id string) (*registry.RunningScenario[*session.Session], error) {
	rs := o.registry.Get(id)
	if rs == nil {
		return nil, fmt.Errorf("scenario %q: %w", id, session.ErrNotRunning)
	}
	return rs, nil
}

// fromLive returns what call reports about the session of running scenario id,
// a failure to reach Docker marked as such; session.ErrNotRunning when it does not run.
func fromLive[T any](o *Orchestrator, id string, call func(*session.Session) (T, error)) (T, error) {
	rs, err := o.live(id)
	if err != nil {
		var none T
		return none, err
	}
	v, err := call(rs.Session)
	return v, session.DockerError(err)
}

// onLive is fromLive for a call that reports only its error.
func (o *Orchestrator) onLive(id string, call func(*session.Session) error) error {
	_, err := fromLive(o, id, func(s *session.Session) (struct{}, error) { return struct{}{}, call(s) })
	return err
}
