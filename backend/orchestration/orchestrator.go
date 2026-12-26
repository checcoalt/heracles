// Package orchestration is the backend's control plane (layer L3): the
// Orchestrator behind Control builds, deploys and tears down scenarios,
// tracks the running ones, and serves their observation, host resources and
// configuration to the api layer.
package orchestration

import (
	"cmp"
	"context"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"path/filepath"
	"slices"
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

	"golang.org/x/sync/semaphore"
)

// Radio drives the simulated radios and the host's real ones; adapters/dot11.Client
// satisfies it.
type Radio interface {
	wifi.Driver
	hardware.Radio
}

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
	radio     Radio
	canMedium canbus.Medium
	registry  *registry.Registry[*session.Session]
	// console is the process's logger, which a scenario's own logger writes
	// through; logger is it with this layer's component.
	console, logger *slog.Logger

	// sources serializes source access per scenario, shared with the
	// management Library: a deploy snapshots and registers under the same
	// lock a Delete checks the registry under.
	sources *sources.Coordinator

	egress   deployment.EgressRules
	resolver deployment.HostResolver
	// disk tells the free space recorded runs have left.
	disk Disk
	// capturer is the port a recorded scenario's link captures open through.
	capturer capture.Opener
	// provenance identifies the sources each deploy snapshotted, for its run
	// to record.
	provenance SourceProvenance
	// actors owns the identity tokens actor nodes present to the observer's
	// model proxy: deploys mint them, teardowns revoke them. nil when the
	// proxy is disabled.
	actors *modelproxy.Registry

	// claims keeps what a scenario takes whole on the host (hostPlan) to it while
	// it runs, and portProbe finds the ports other programs hold.
	claims    medium.Claims
	portProbe deployment.PortProbe
	// compiler compiles OpenPLC Editor projects, for checks and deploys alike.
	compiler *deployment.OpenPLCCompiler

	// images is held once by each build and each startup of a deploy, whose images
	// have no container yet, and whole (allImages) by a prune of the images.
	images *semaphore.Weighted

	// radioLinks addresses radio interfaces in node namespaces.
	radioLinks wifi.Links

	putConfigMu sync.Mutex
	configFile  *config.File

	// lifecycle orders registrations against Shutdown: a deploy registers
	// under its read lock, Shutdown sets closed under its write lock.
	lifecycle sync.RWMutex
	closed    bool

	// savedCfg is the configuration as read at boot, equal to cfg, or last
	// written by PutConfig. A restart is what makes savedCfg become cfg.
	savedCfg atomic.Pointer[config.AppConfig]
}

// Adapters are the host-side ports an Orchestrator drives.
type Adapters struct {
	Deployer   deployment.Deployer
	Linker     ethernet.Linker
	Port       hardware.Port
	Host       hardware.Host
	Radio      Radio
	RadioLinks wifi.Links
	CANMedium  canbus.Medium
	Egress     deployment.EgressRules
	Resolver   deployment.HostResolver
	Capturer   capture.Opener
	PortProbe  deployment.PortProbe
	Disk       Disk
}

// Disk reads the size of a filesystem. host.Probe satisfies it.
type Disk interface {
	// DiskUsage reports the size of the filesystem holding path and the
	// bytes an unprivileged writer can still use on it.
	DiskUsage(ctx context.Context, path string) (total, free uint64, err error)
}

// New builds an orchestrator over the frozen configuration (saved in
// configFile), the host adapters, and the process's source coordinator.
func New(cfg *config.AppConfig, configFile *config.File, a Adapters, coord *sources.Coordinator, logger *slog.Logger) *Orchestrator {
	home := deployment.HomeID(cfg.Paths.ScenariosDir)
	o := &Orchestrator{
		sources:    coord,
		cfg:        cfg,
		home:       home,
		configFile: configFile,
		deployer:   a.Deployer,
		linker:     a.Linker,
		port:       a.Port,
		host:       a.Host,
		radio:      a.Radio,
		radioLinks: a.RadioLinks,
		portProbe:  a.PortProbe,
		compiler: deployment.NewOpenPLCCompiler(a.Deployer, home, builtImages(cfg)[deployment.FrameworkOpenPLC], cfg.Deployment.OpenPLCCompileTimeout,
			cfg.Deployment.OpenPLCProjectMaxBytes, cfg.Deployment.DefaultPidsLimit),
		canMedium: a.CANMedium,
		egress:    a.Egress,
		resolver:  a.Resolver,
		capturer:  a.Capturer,
		disk:      a.Disk,
		registry:  registry.New[*session.Session](),
		images:    semaphore.NewWeighted(allImages),
		console:   logger,
		logger:    logging.WithComponent(logger, "orchestration"),
	}
	if cfg.Observer.ModelProxy.Enabled {
		o.actors = modelproxy.NewRegistry()
	}
	o.savedCfg.Store(cfg)
	return o
}

// SourceProvenance identifies the sources a deploy snapshotted at revision by
// content and commit (the version-control service). On a failure it still returns
// what it had found.
type SourceProvenance interface {
	SnapshotProvenance(ctx context.Context, id, revision string, snap *storage.Snapshot) (domainvcs.Provenance, error)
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
		return rs.Session.Recording()
	}
	return nil
}

// ActorIdentities returns the registry of actor identity tokens, for the
// composition root to hand to the model proxy; nil when the proxy is
// disabled.
func (o *Orchestrator) ActorIdentities() *modelproxy.Registry {
	return o.actors
}

// scenarioLogger returns a logger for scenario id that writes to the console, at
// the console's level, and publishes every record of level INFO or above on bus.
// The component is bound over the event logger, so the event carries it in its own
// field.
func (o *Orchestrator) scenarioLogger(id string, bus *events.EventBus) *slog.Logger {
	publish := func(e events.Event) error {
		err := bus.Publish(e)
		if err != nil {
			o.logger.Warn("the rest of the deploy log is lost", "scenario_id", id, "error", err)
		}
		return err
	}
	return logging.WithScenario(logging.WithComponent(events.NewEventLogger(o.console, publish), "orchestration"), id)
}

// Orchestrator implements the client-facing Control surface.
var _ Control = (*Orchestrator)(nil)

// List summarises every scenario available to run by reading the scenarios
// root. Each summary carries the source revision it was read at, the
// revision a client deleting or re-describing that scenario must present,
// the GitHub repository it is linked to, if any, its phase (its session's, or
// endedPhase without one) and when its sources last changed. A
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
	if rs := o.registry.Get(id); rs == nil {
		summary.Phase, summary.Failure = o.endedPhase(ctx, id, dir)
	} else if phase, failure := rs.Session.State(); failure == nil {
		summary.Phase = phase
	} else {
		summary.Phase, summary.Failure = phase, failureReason(failure.Error())
	}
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
// context, by the name of their [deployment.images] table.
func builtImages(cfg *config.AppConfig) map[deployment.FrameworkImageKey]deployment.FrameworkImage {
	built := map[deployment.FrameworkImageKey]deployment.FrameworkImage{}
	for name, i := range cfg.Deployment.Images.All() {
		built[deployment.FrameworkImageKey(name)] = deployment.FrameworkImage{Ref: i.Image, ContextDir: i.Context, Dockerfile: i.Dockerfile, BuildArgs: i.BuildArgs}
	}
	return built
}

// deploymentConfig maps the configuration onto a deployment manager's. A hardware
// node's container only holds the network namespace of its port, so it sleeps.
func (o *Orchestrator) deploymentConfig() deployment.ManagerConfig {
	cfg := o.cfg
	framework := builtImages(cfg)
	framework[deployment.FrameworkHardware] = deployment.FrameworkImage{Ref: cfg.Hardware.Image, Cmd: []string{"sleep", "infinity"}}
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
		BusExchangeTimeout: cfg.Signal.ExchangeTimeout,
		OpenPLCCompiler:    o.compiler,
		DefaultPidsLimit:   cfg.Deployment.DefaultPidsLimit,
		BindMountAllowlist: cfg.Deployment.BindMountAllowlist,
		OwnDirs:            []string{filepath.Dir(o.configFile.Path), cfg.Paths.ScenariosDir, o.sources.Repo().TrashDir()},
		Egress:             o.egress,
		Resolver:           o.resolver,
		DNSBlackhole:       cfg.Deployment.DNSBlackhole,
		PublishAddress:     cfg.Deployment.PublishedPortAddress,
		PullAlways:         cfg.Deployment.PullAlways,
		Actor:              o.actorConfig(),
		CleanupTimeout:     cfg.Deployment.CleanupTimeout,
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

// Build builds every image scenario id's nodes need and streams the build's
// progress until it ends, for as long as ctx lives; the Progress ends with why it
// failed. It touches nothing the scenario keeps of its last deploy.
func (o *Orchestrator) Build(ctx context.Context, id string) (Progress, error) {
	var sc *schema.Scenario
	if _, err := o.sources.Read(ctx, id, func() (err error) {
		sc, err = o.sources.Repo().Load(ctx, id)
		return err
	}); err != nil {
		return Progress{}, err
	}
	bus := events.NewEventBus(nil)
	var failure error
	done := make(chan struct{})
	go func() {
		defer func() { _ = bus.Close() }()
		defer close(done)
		failure = o.build(ctx, id, sc.Nodes, o.scenarioLogger(id, bus))
	}()
	return NewProgress(bus.Follow(ctx, 0, nil), func() error {
		<-done
		return failure
	}), nil
}

// build builds the images of nodes, logging its progress and its outcome through
// logger; one ctx cuts short is cancelled, not failed.
func (o *Orchestrator) build(ctx context.Context, id string, nodes []schema.Node, logger *slog.Logger) error {
	// The report text is the message the clients show
	report := func(msg string) {
		logger.Info(msg) //nolint:sloglint // report text, not a constant
	}
	err := o.holdImages(ctx, report)
	if err == nil {
		defer o.images.Release(1)
		mgr := deployment.NewManager(o.deployer, id, o.deploymentConfig())
		err = session.DockerError(mgr.BuildImages(logging.IntoContext(ctx, logger), nodes, report))
	}
	switch {
	case err == nil:
		logger.Info("build complete")
	case ctx.Err() != nil:
		logger.Info("build cancelled")
	default:
		logger.Error("build failed", "error", err)
	}
	return err
}

// deploy is one deploy of a scenario: its sources, snapshotted at revision, and
// where the scenario is.
type deploy struct {
	id, dir, revision string
	snap              *storage.Snapshot
	scenario          *schema.Scenario
	// record opens an observer run for it.
	record bool
	// cleared says that nothing of an earlier run is left on the host.
	cleared bool
}

// pkiDir is the directory of the scenario's OPC UA certificates and keys.
func (d *deploy) pkiDir() string {
	return filepath.Join(d.dir, storage.PKIRel)
}

// Deploy starts scenario id at expectedRevision in the background and
// streams its events until it runs or its startup has been undone, recording into
// an observer run when record is set or the scenario has an actor node. The
// Progress ends with why the startup failed, a refusal (ErrNotDeployable) included;
// one a Destroy cut short did not fail. The scenario's source lock is held only
// while the sources are snapshotted and the session registered, so a concurrent
// Delete either finishes first or finds the scenario running.
func (o *Orchestrator) Deploy(ctx context.Context, id, expectedRevision string, record bool) (Progress, error) {
	dir, err := o.sources.Repo().Dir(id)
	if err != nil {
		return Progress{}, err
	}
	var rs *registry.RunningScenario[*session.Session]
	if _, err := o.sources.SnapshotAt(ctx, id, expectedRevision, func(snap *storage.Snapshot) error {
		sc, err := o.sources.Repo().LoadSnapshot(ctx, snap)
		if err != nil {
			return err
		}
		rs, err = o.register(ctx, &deploy{id: id, dir: dir, revision: expectedRevision, snap: snap, scenario: sc, record: record})
		return err
	}); err != nil {
		return Progress{}, err
	}
	return NewProgress(rs.Events.Follow(ctx, 0, rs.Session.Up()), func() error {
		select {
		case <-rs.Session.Up():
			return nil
		default:
			return rs.Session.Failure()
		}
	}), nil
}

// register makes d's session, registers it and starts it, under the scenario's
// source lock. From then on the session owns d's snapshot and removes it after the
// teardown; on failure the caller does.
func (o *Orchestrator) register(ctx context.Context, d *deploy) (*registry.RunningScenario[*session.Session], error) {
	o.lifecycle.RLock()
	defer o.lifecycle.RUnlock()
	if o.closed {
		return nil, ErrShuttingDown
	}
	if o.registry.IsRunning(d.id) {
		return nil, fmt.Errorf("scenario %q: %w", d.id, session.ErrAlreadyRunning)
	}
	bus := o.deployBus(ctx, d)
	runCtx, cancel := context.WithCancelCause(context.Background())
	rs := &registry.RunningScenario[*session.Session]{
		Session: session.New(o.sessionConfig(d, o.scenarioLogger(d.id, bus))),
		Events:  bus, Cancel: cancel, Done: make(chan struct{}),
	}
	// Under the source lock nothing else registers the id since the check above
	if !o.registry.Add(d.id, rs) {
		panic(fmt.Sprintf("orchestration: scenario %q registered twice under its source lock", d.id))
	}
	go o.runUntilTeardown(runCtx, d, rs)
	return rs, nil
}

// deployBus returns the bus of d's events, which keeps them in the scenario's
// var/deploy.log too, or in memory alone when that file cannot be created.
func (o *Orchestrator) deployBus(ctx context.Context, d *deploy) *events.EventBus {
	file, err := createDeployLog(ctx, d.dir)
	if err != nil {
		logging.FromContext(ctx, o.logger).Warn("cannot create the deploy log", "scenario_id", d.id, "error", err)
		return events.NewEventBus(nil)
	}
	return events.NewEventBus(file)
}

const (
	// opcuaKeyBits is the RSA key size of the scenario PKI behind secured OPC UA
	// bindings, which Basic256Sha256 and the Aes profiles want of 2048 to 4096 bits.
	opcuaKeyBits = 2048
	// opcuaValidity is how long a certificate of that PKI is valid.
	opcuaValidity = 10 * 365 * 24 * time.Hour
)

// prepare is the first step of d's startup (session.Config.Prepare): it refuses a
// scenario that cannot run, claims what it takes on the host (admit), and opens its
// observer run, last, so a refused deploy leaves none.
func (o *Orchestrator) prepare(ctx context.Context, d *deploy) (session.Prepared, error) {
	logger := logging.FromContext(ctx, o.logger)
	logger.Info("checking the scenario")
	// An actor's model calls are recorded into the run, so it cannot go without one
	record := d.record || d.scenario.HasActor()
	var source *observer.Source
	var sourceErr error
	if record {
		source, sourceErr = o.identifySources(ctx, d)
	}
	sc, plan, err := o.admit(ctx, d)
	if err != nil {
		return session.Prepared{}, err
	}
	pki := deployment.OpcuaPKIConfig{KeyBits: opcuaKeyBits, Validity: opcuaValidity}
	if err := deployment.EnsureOpcuaPKI(d.pkiDir(), sc.Nodes, pki, time.Now()); err != nil {
		return session.Prepared{}, fmt.Errorf("opcua pki: %w", err)
	}
	p := session.Prepared{
		Scenario:    sc,
		WifiMgr:     wifi.NewManager(o.radio, o.radioLinks, plan.wifi),
		HardwareMgr: hardware.NewManager(o.port, o.host, o.radio, plan.hardware, o.cfg.API.Address),
	}
	if !record {
		logger.Info("not recording this run")
		return p, nil
	}
	if p.Run, err = o.openRun(ctx, d, source, sourceErr); err != nil {
		return session.Prepared{}, err
	}
	logger.Info("observing run " + p.Run.ID) //nolint:sloglint // progress text the clients show
	return p, nil
}

// admit clears what an earlier run of d's scenario left on the host, reads its
// nodes' signals from their code, compiling the OpenPLC projects not compiled yet,
// and refuses with ErrNotDeployable a scenario with any of the errors
// CheckScenario lists, logging the warnings. It returns the scenario with those
// signals and what it takes on the host, claimed until its teardown.
func (o *Orchestrator) admit(ctx context.Context, d *deploy) (*schema.Scenario, hostPlan, error) {
	if err := o.clearLeftovers(ctx, d.id, d.dir); err != nil {
		return nil, hostPlan{}, err
	}
	d.cleared = true
	// The status goes on reading the declared nodes: their signals go into a copy
	sc := *d.scenario
	sc.Nodes = slices.Clone(sc.Nodes)
	if slices.ContainsFunc(sc.Nodes, func(n schema.Node) bool { return n.OpenPLC != nil }) {
		logging.FromContext(ctx, o.logger).Info("reading the OpenPLC programs; a project not compiled yet is compiled, after its image is built")
	}
	files, err := o.readNodeFiles(ctx, d.snap.SrcDir(), sc.Nodes)
	if err != nil {
		return nil, hostPlan{}, err
	}
	plan, problems, err := o.deployProblems(ctx, d.id, &sc, files, o.claims.Take)
	for _, p := range problems {
		if p.Severity() == ProblemSeverityWarning {
			logging.FromContext(ctx, o.logger).Warn(p.Error(), "code", p.Code) //nolint:sloglint // progress text the clients show
		}
	}
	return &sc, plan, cmp.Or(err, notDeployable(problems))
}

// observerChunkBytes is the size at which every append-only stream of a run is split
// into numbered files.
const observerChunkBytes = 45 << 20

// openRun opens d's observer run on source, noting in it, when sourceErr says so,
// that its sources could not be fully identified, which never refuses the deploy.
func (o *Orchestrator) openRun(ctx context.Context, d *deploy, source *observer.Source, sourceErr error) (*observer.Run, error) {
	run, err := observer.Open(ctx, d.dir, d.id, source, time.Now(), observerChunkBytes)
	if err != nil {
		return nil, err
	}
	if sourceErr != nil {
		_ = run.Note(ctx, "sources not identified: "+sourceErr.Error())
	}
	return run, nil
}

const (
	// readyInterval is how often a vm node's guest is probed until it is ready.
	readyInterval = 2 * time.Second
	// spaceCheckInterval is how often a recorded scenario checks the free space of
	// its disk.
	spaceCheckInterval = time.Second
)

// sessionConfig assembles d's session from the configuration, logging to logger.
func (o *Orchestrator) sessionConfig(d *deploy, logger *slog.Logger) session.Config {
	cfg := o.cfg
	return session.Config{
		ID:                   d.id,
		Scenario:             d.scenario,
		Prepare:              func(ctx context.Context) (session.Prepared, error) { return o.prepare(ctx, d) },
		Dir:                  d.dir,
		SrcDir:               d.snap.SrcDir(),
		Sources:              d.snap,
		Deployer:             o.deployer,
		Linker:               o.linker,
		CANMedium:            o.canMedium,
		Deployment:           o.deploymentConfig(),
		VMDir:                cfg.Paths.VMDir,
		PKIDir:               d.pkiDir(),
		ReadyTimeout:         cfg.Deployment.ReadinessTimeout,
		ReadyInterval:        readyInterval,
		VMMonitorTimeout:     cfg.Deployment.VMMonitorTimeout,
		VMSnapshotTimeout:    cfg.Deployment.VMSnapshotTimeout,
		Capturer:             o.capturer,
		SignalSampleInterval: cfg.Observer.SignalSampleInterval,
		ActorWorkspace:       cfg.Observer.ActorWorkspace,
		EvidenceTimeout:      cfg.Orchestration.EvidenceTimeout,
		MediaQueueRecords:    cfg.Observer.MediaQueueRecords,
		Space: session.SpaceConfig{
			Free: func(ctx context.Context, dir string) (uint64, error) {
				_, free, err := o.disk.DiskUsage(ctx, dir)
				return free, err
			},
			// #nosec G115 -- validated positive.
			Low: uint64(cfg.Diagnostics.MinFreeBytes), Reserve: uint64(cfg.Observer.MinFreeBytes),
			CheckInterval: spaceCheckInterval,
		},
		SignalMaxConns:     cfg.Signal.MaxConnections,
		SignalStartMargin:  cfg.Signal.StartMargin,
		SignalStartTimeout: cfg.Signal.StartTimeout,
		Logger:             logger,
	}
}

// holdImages keeps the prunes of the images out until the caller releases one of
// images, first reporting that it waits when one is under way. It fails when ctx ends
// before the prune does.
func (o *Orchestrator) holdImages(ctx context.Context, report func(string)) error {
	if o.images.TryAcquire(1) {
		return nil
	}
	report("waiting for the clean-up of the images to end")
	return o.images.Acquire(ctx, 1)
}

// runUntilTeardown runs d's session until it ends, then records why it failed, if
// it did, closes its run and frees everything it held before the registry admits a
// new deploy. The events end last, so whoever reads them to the end can deploy at
// once.
func (o *Orchestrator) runUntilTeardown(runCtx context.Context, d *deploy, rs *registry.RunningScenario[*session.Session]) {
	// A stop that ends the wait ends the session's startup too
	if err := o.holdImages(runCtx, func(msg string) { rs.Session.Emit(slog.LevelInfo, msg) }); err == nil {
		go func() {
			select {
			case <-rs.Session.Up():
			case <-rs.Done:
			}
			o.images.Release(1)
		}()
	}
	// The session publishes its own failure as an event
	cause := rs.Session.Run(runCtx)

	// Release what the deploy holds, under a context the cancel did not end
	ctx := logging.IntoContext(context.WithoutCancel(runCtx), o.logger)
	if err := rs.Session.Failure(); err != nil {
		o.recordFailure(ctx, d.id, d.dir, err)
	}
	if run := rs.Session.Recording(); run != nil {
		if err := run.Close(ctx, closeReason(cause), time.Now()); err != nil {
			o.logger.Warn("cannot close observer run", "scenario_id", d.id, "run_id", run.ID, "error", err)
		}
	}
	// A container that survives, of this run or of an earlier one, still holds its
	// ports: the next deploy removes it and takes them again
	if d.cleared && rs.Session.LeftBehind() == nil {
		o.claims.Release(d.id)
	}
	d.snap.Remove(ctx)
	o.registry.Remove(d.id)
	close(rs.Done)
	if err := rs.Events.Close(); err != nil {
		o.logger.Warn("cannot close the deploy log", "scenario_id", d.id, "error", err)
	}
}

// identifySources returns the provenance of d's sources for its run, what could be
// found of it when identifying them fails, with the failure.
func (o *Orchestrator) identifySources(ctx context.Context, d *deploy) (*observer.Source, error) {
	p, err := o.provenance.SnapshotProvenance(ctx, d.id, d.revision, d.snap)
	if p.Tree == "" {
		return nil, err
	}
	return &observer.Source{Tree: p.Tree, Commit: p.Commit, Clean: p.Clean}, err
}

// Destroy stops scenario id, running or still starting, and streams its events
// from here to the end of the teardown, when it has left the registry, or until ctx
// ends, which does not stop the teardown. The Progress ends with what was left on
// the host, if anything.
func (o *Orchestrator) Destroy(ctx context.Context, id string) (Progress, error) {
	rs, err := o.live(id)
	if err != nil {
		return Progress{}, err
	}
	stream := rs.Events.Follow(ctx, rs.Events.Len(), nil)
	rs.Cancel(errDestroyed)
	return NewProgress(stream, func() error {
		if left := rs.Session.LeftBehind(); left != nil {
			return fmt.Errorf("scenario %q: %w", id, left)
		}
		return nil
	}), nil
}

// errDestroyed and errShutdown are the causes a scenario's context is
// cancelled with, so its observer run records why it ended.
var (
	errDestroyed = errors.New("scenario destroyed")
	errShutdown  = errors.New("backend shutting down")
)

// closeReason maps the cause a session ended for to its run's close reason:
// stopped by Destroy or by the backend's shutdown, or, without one, broken by
// itself (a failed deploy or a signal bus that stopped).
func closeReason(cause error) observer.CloseReason {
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

// Status reports scenario id's phase, why it failed and, while it has a session, its
// run and its nodes; an unknown scenario is ErrScenarioNotFound. A Docker daemon that
// does not answer for a node fails it.
func (o *Orchestrator) Status(ctx context.Context, id string) (session.Status, error) {
	if rs := o.registry.Get(id); rs != nil {
		st, err := rs.Session.Status(ctx)
		st.Failure = failureReason(st.Failure)
		return st, session.DockerError(err)
	}
	dir, err := o.sources.Repo().ExistingDir(id)
	if err != nil {
		return session.Status{}, err
	}
	phase, failure := o.endedPhase(ctx, id, dir)
	return session.Status{Phase: phase, Failure: failure}, nil
}

// Events streams the events of scenario id, which has a session, from the first of
// its deploy to the end of its teardown, or until ctx ends.
func (o *Orchestrator) Events(ctx context.Context, id string) (<-chan events.Event, error) {
	rs, err := o.live(id)
	if err != nil {
		return nil, err
	}
	return rs.Events.Follow(ctx, 0, nil), nil
}

// Logs streams a node's container logs from a running scenario.
func (o *Orchestrator) Logs(ctx context.Context, id, node string, follow bool, tail int) (io.ReadCloser, error) {
	return fromLive(o, id, func(s *session.Session) (io.ReadCloser, error) { return s.Logs(ctx, node, follow, tail) })
}

// Metrics reports one node's observed resource usage in a running scenario.
func (o *Orchestrator) Metrics(ctx context.Context, id, node string) (session.NodeMetrics, error) {
	return fromLive(o, id, func(s *session.Session) (session.NodeMetrics, error) { return s.Metrics(ctx, node) })
}

// ReadSignals returns the signals ids of a running scenario, all of them when there are
// none, as they are at one instant.
func (o *Orchestrator) ReadSignals(_ context.Context, id string, ids []string) (map[string]session.Signal, error) {
	return fromLive(o, id, func(s *session.Session) (map[string]session.Signal, error) { return s.ReadSignals(ids) })
}

// IsRunning reports whether scenario id is currently registered as running.
func (o *Orchestrator) IsRunning(id string) bool {
	return o.registry.IsRunning(id)
}

// RestartNode starts one node's container in a running scenario again.
func (o *Orchestrator) RestartNode(ctx context.Context, id, node string) error {
	return o.onLive(id, func(s *session.Session) error { return s.RestartNode(ctx, node) })
}

// StopNode stops one node's container in a running scenario.
func (o *Orchestrator) StopNode(ctx context.Context, id, node string) error {
	return o.onLive(id, func(s *session.Session) error { return s.StopNode(ctx, node) })
}

// ResetNode starts one node of a running scenario again from its image.
func (o *Orchestrator) ResetNode(ctx context.Context, id, node string) error {
	return o.onLive(id, func(s *session.Session) error { return s.ResetNode(ctx, node) })
}

// ConditionLink changes the conditioning of a running or paused scenario's wired link
// ending at node's iface, seen from that endpoint.
func (o *Orchestrator) ConditionLink(ctx context.Context, id, node, iface string, outbound, inbound *schema.Conditioning) error {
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

// Shell opens an interactive shell inside a node's container, or a vm's console.
func (o *Orchestrator) Shell(ctx context.Context, id, node string) (session.ShellSession, error) {
	return fromLive(o, id, func(s *session.Session) (session.ShellSession, error) { return s.Shell(ctx, node) })
}

// Display opens an interactive bridge onto a vm node's guest framebuffer.
func (o *Orchestrator) Display(ctx context.Context, id, node string) (io.ReadWriteCloser, error) {
	return fromLive(o, id, func(s *session.Session) (io.ReadWriteCloser, error) { return s.Display(ctx, node) })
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
