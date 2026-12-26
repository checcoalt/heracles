// Package session owns one running scenario's lifecycle: deploying its
// nodes, wiring its media, operating on single nodes while it runs, and
// tearing it all down, reporting status and diagnostics along the way.
package session

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"time"

	"heracles/backend/domain/capture"
	"heracles/backend/domain/deployment"
	"heracles/backend/domain/medium/canbus"
	"heracles/backend/domain/medium/ethernet"
	"heracles/backend/domain/medium/hardware"
	"heracles/backend/domain/medium/signalloop"
	"heracles/backend/domain/medium/wifi"
	"heracles/backend/logging"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

const (
	socketRel  = "var/bus/signal/signalloop.sock"
	specDirRel = "var/specs"
	busDirPerm = 0o755
)

// Session runs one scenario's lifecycle.
type Session struct {
	// cfg is the session's configuration; its Scenario is replaced by the prepared
	// one, under mu.
	cfg        Config
	socketPath string
	specDir    string

	// ops serialises the wiring of the nodes, node operations, a vm's snapshots,
	// pause, resume, link conditioning and teardown: each reads and rewires shared
	// media state across several calls, or needs the node to stay as it is.
	ops sync.Mutex

	// The media and the observer, made by adopt once the scenario is prepared and
	// read by nobody before the nodes are deployed. run is the observer run this
	// execution writes into, nil to observe nothing; captures, logs, signals and
	// mediaRec record into it.
	sigMgr      *signalloop.Manager
	wifiMgr     *wifi.Manager
	ethernetMgr *ethernet.Manager
	hwMgr       *hardware.Manager
	canMgr      *canbus.Manager
	media       []mediumEntry
	run         *observer.Run
	captures    *observer.Captures
	logs        *observer.LogFollowers
	signals     *observer.Sampler
	mediaRec    *observer.MediaRecorder
	// uncaptured says that the captures wait for a resume; under ops.
	uncaptured bool
	// space watches the run's disk; nil to observe nothing.
	space *background

	// mu guards ph, pauseReason, failure, leftBehind, mgr, run and the scenario of cfg
	// while the session starts, signals, watchCtx and exitGen.
	mu sync.Mutex
	ph Phase
	// pauseReason is Status.PauseReason, while the session is in PhasePaused.
	pauseReason string
	// failure is why the session is in PhaseFailed.
	failure error
	// leftBehind is what the teardown could not undo.
	leftBehind error
	mgr        *deployment.Manager
	// watchCtx is the session's run context once the nodes are deployed: it
	// bounds the exit watchers and the node operations. exitGen counts, per
	// node, the stops the session itself caused; a watcher armed under an
	// older count stays silent.
	watchCtx context.Context
	exitGen  map[string]uint64

	up chan struct{}
}

// Config bundles all parameters required to instantiate a Session.
type Config struct {
	ID string
	// Scenario is the scenario as its descriptor declares it.
	Scenario *schema.Scenario
	// Prepare is the first step of the startup: it completes the scenario, or
	// refuses to run it, and gives the session what it runs with.
	Prepare func(ctx context.Context) (Prepared, error)
	// Dir is the scenario's directory: var/ (specs, bus sockets) is created under
	// it.
	Dir string
	// SrcDir is the source tree the session reads authored files from for its
	// whole lifetime -- scripts, binds, model files, VM disks, OpenPLC
	// programs -- a snapshot of src/ taken at deploy.
	SrcDir string
	// Sources reports the files of SrcDir rewritten in place since the deploy.
	Sources   SourceChanges
	Deployer  deployment.Deployer
	Linker    ethernet.Linker
	CANMedium canbus.Medium
	// Deployment configures the scenario's deployment manager; the session
	// adds only its recorder.
	Deployment deployment.ManagerConfig
	VMDir      string
	// PKIDir holds the scenario PKI of secured OPC UA bindings.
	PKIDir        string
	ReadyTimeout  time.Duration
	ReadyInterval time.Duration
	// VMMonitorTimeout is how long a snapshot call waits for a vm's monitor, and
	// VMSnapshotTimeout how long the whole call may take.
	VMMonitorTimeout  time.Duration
	VMSnapshotTimeout time.Duration
	// Capturer is the port the link captures of a recorded session open through.
	Capturer capture.Opener
	// SignalSampleInterval is how often the signals are recorded into the run.
	SignalSampleInterval time.Duration
	// MediaQueueRecords bounds the CAN records waiting to be written into the run.
	MediaQueueRecords int
	// ActorWorkspace is the directory copied out of every actor node into
	// the run at teardown; empty copies none.
	ActorWorkspace string
	// EvidenceTimeout bounds the copy of observed files out of the
	// containers at teardown.
	EvidenceTimeout time.Duration
	// Space keeps a recorded session from filling the disk its run is on.
	Space          SpaceConfig
	SignalMaxConns int
	// SignalStartMargin is how long after the last node-runner node is
	// ready their common first step falls, and SignalStartTimeout how long
	// the session waits for them to be ready.
	SignalStartMargin  time.Duration
	SignalStartTimeout time.Duration
	CANDefaultBitrate  int
	CANTxQueueFrames   int
	// CANRestart is how long a bus-off CAN controller waits before it
	// restarts.
	CANRestart time.Duration
	// Logger takes everything the session tells; its records are the scenario's
	// events.
	Logger *slog.Logger
}

// Prepared is what a session runs with, once its scenario may run.
type Prepared struct {
	// Scenario is the scenario with the signals its nodes' code declares.
	Scenario    *schema.Scenario
	WifiMgr     *wifi.Manager
	HardwareMgr *hardware.Manager
	// Run is the observer run this execution writes into, nil to observe nothing.
	Run *observer.Run
}

// New creates a Session for c's scenario, in PhaseStarting; Run starts it.
func New(c Config) *Session {
	return &Session{
		cfg:        c,
		socketPath: filepath.Join(c.Dir, socketRel),
		specDir:    filepath.Join(c.Dir, specDirRel),
		up:         make(chan struct{}),
	}
}

// adopt takes what Prepare gave and builds the media and the observer on it.
func (s *Session) adopt(p Prepared) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cfg.Scenario, s.wifiMgr, s.hwMgr, s.run = p.Scenario, p.WifiMgr, p.HardwareMgr, p.Run

	// The collectors tell in the run what they could not record
	var canRec canbus.Recorder
	if s.run != nil {
		s.mediaRec = observer.NewMediaRecorder(s.run, s.cfg.MediaQueueRecords, s.tellRun)
		canRec = s.mediaRec
		s.logs = observer.NewLogFollowers(logging.IntoContext(context.Background(), s.cfg.Logger), s.run, s.openLog, s.tellRun)
		s.captures = observer.NewCaptures(s.run, s.cfg.Capturer, s.tellRun)
	}

	// The media, those that reach into the nodes in attach order
	sc := s.cfg.Scenario
	s.sigMgr = signalloop.Build(sc, s.socketPath, s.cfg.SignalMaxConns)
	s.ethernetMgr = ethernet.NewManager(s.cfg.Linker, sc.Links, sc.Nodes, deployment.GuestBridges(sc.Nodes))
	s.canMgr = canbus.NewManager(s.cfg.CANMedium, canBuses(sc), s.cfg.CANDefaultBitrate, s.cfg.CANTxQueueFrames, s.cfg.CANRestart, canRec)
	s.media = []mediumEntry{
		{Name: "wifi", LeftBehind: "radios/daemons", AttachMsg: activeMsg(s.wifiMgr.Active(), "applying wifi"), wirer: s.wifiMgr},
		{Name: "links", LeftBehind: "links", wirer: s.ethernetMgr},
		{Name: "hardware", LeftBehind: "host ports", AttachMsg: activeMsg(s.hwMgr.Active(), "claiming and wiring hardware devices"), wirer: s.hwMgr},
		{Name: "CAN bus", LeftBehind: "vcan interfaces/relay", wirer: s.canMgr},
	}
}

// State returns the current phase of the session and why it failed, nil when it is
// not in PhaseFailed. The failure is marked with ErrDockerUnreachable when the
// Docker daemon could not be reached, and is followed by what the teardown left
// behind.
func (s *Session) State() (Phase, error) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ph != PhaseFailed {
		return s.ph, nil
	}
	return s.ph, s.failure
}

// Phase returns the phase of State.
func (s *Session) Phase() Phase {
	phase, _ := s.State()
	return phase
}

// Failure returns the failure of State.
func (s *Session) Failure() error {
	_, failure := s.State()
	return failure
}

// LeftBehind returns what the teardown could not undo, nil when it undid it all or
// has not ended.
func (s *Session) LeftBehind() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.leftBehind
}

// Recording returns the observer run the session writes into, nil before it is
// opened and for a session that is not recorded.
func (s *Session) Recording() *observer.Run {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.run
}

// Run brings the scenario up, keeps it running until ctx is cancelled, the
// signal bus stops or the scenario cannot be paused on a full disk, then tears it
// down. It returns why it ended: the cause ctx was cancelled with, also when that cut
// the startup short, or nil when the scenario broke by itself. The session ends in PhaseStopped, or in PhaseFailed when it
// broke or left something behind.
func (s *Session) Run(ctx context.Context) (cause error) {
	ctx = logging.IntoContext(ctx, s.cfg.Logger)
	// Cancelled with ctx but without its cause, which the Docker client would return in
	// place of context.Canceled: a stop would read as a failure
	runCtx, cancel := context.WithCancel(context.WithoutCancel(ctx))
	defer cancel()
	defer context.AfterFunc(ctx, cancel)()
	bus, mgr, err := s.start(runCtx)
	ran := err == nil
	if ran {
		s.transition(PhaseRunning, slog.LevelInfo, "running")
		close(s.up)
		err = s.broken(runCtx, bus)
	}

	// Decided once, as the end begins: a stop asked for from here on changes nothing,
	// and one that came ended the scenario unless a failure of its own did
	if err == nil || ctx.Err() != nil && errors.Is(err, context.Canceled) {
		cause, err = context.Cause(ctx), nil
	}
	// Cancelled first: a node operation in flight gives up the lock teardown waits for
	cancel()
	left := DockerError(s.teardown(context.WithoutCancel(ctx), mgr, ran))
	for _, b := range []*background{bus, s.space} {
		if b != nil {
			<-b.ended
		}
	}
	s.finish(err, left)
	return cause
}

// broken blocks until ctx ends, bus stops or the watch of the run's disk asks for the end
// of the scenario. A bus that stopped by itself is the failure that ends the scenario,
// also when ctx has ended since.
func (s *Session) broken(ctx context.Context, bus *background) error {
	var full <-chan struct{}
	if s.space != nil {
		full = s.space.ended
	}
	select {
	case <-ctx.Done():
	case <-bus.ended:
	case <-full:
		if s.space.err != nil {
			return s.space.err
		}
	}
	if ctx.Err() != nil && bus.failed() == nil {
		return nil
	}
	return fmt.Errorf("signal bus stopped: %w", bus.err)
}

// finish moves the session to its last phase: failed when it broke because of err
// or the teardown left something behind.
func (s *Session) finish(err, left error) {
	s.mu.Lock()
	s.leftBehind = left
	s.mu.Unlock()
	switch {
	case err != nil:
		s.fail(DockerError(errors.Join(err, left)))
	case left != nil:
		s.fail(fmt.Errorf("stopped with errors: %w", left))
	default:
		s.transition(PhaseStopped, slog.LevelInfo, "stopped")
	}
}

// start brings the scenario up: its preparation, the signal bus, the wifi radios
// and the host hardware check, the nodes, every medium attached to them, then the
// start instant. Whatever it returns is for the caller to end: the signal bus and
// the deployment manager are nil when it did not get that far.
func (s *Session) start(ctx context.Context) (bus *background, mgr *deployment.Manager, err error) {
	if err := signalloop.CheckSocketPath(s.socketPath); err != nil {
		return nil, nil, err
	}
	prepared, err := s.cfg.Prepare(ctx)
	if err != nil {
		return nil, nil, err
	}
	s.adopt(prepared)
	if s.run != nil {
		s.space = runBackground(ctx, s.watchSpace)
	}
	if err := os.MkdirAll(filepath.Dir(s.socketPath), busDirPerm); err != nil {
		return nil, nil, fmt.Errorf("prepare bus dir: %w", err)
	}
	s.Emit(slog.LevelInfo, "starting signal bus")
	bus = runBackground(ctx, s.sigMgr.Run)
	if err := s.prepareMedia(ctx); err != nil {
		return bus, nil, err
	}

	mgr = deployment.NewManager(s.cfg.Deployer, s.cfg.ID, s.deploymentConfig())
	err = s.bringUp(ctx, mgr)
	// A bus that has stopped is usually why the nodes did not come up, and is the
	// failure of a startup that a stop then cut short
	busErr := bus.failed()
	if busErr != nil && errors.Is(err, context.Canceled) {
		return bus, mgr, fmt.Errorf("signal bus stopped: %w", busErr)
	}
	if err != nil && busErr != nil {
		err = fmt.Errorf("%w (the signal bus had already stopped: %w)", err, busErr)
	}
	return bus, mgr, err
}

// bringUp deploys the nodes, wires them and waits until they are ready.
func (s *Session) bringUp(ctx context.Context, mgr *deployment.Manager) error {
	if err := s.deployNodes(ctx, mgr); err != nil {
		return fmt.Errorf("deploy nodes: %w", err)
	}
	if err := s.wire(ctx, mgr); err != nil {
		return fmt.Errorf("wire links: %w", err)
	}
	return s.awaitNodes(ctx, mgr)
}

// prepareMedia loads the wifi radios, then checks the host hardware the
// scenario borrows.
func (s *Session) prepareMedia(ctx context.Context) error {
	if s.wifiMgr.Active() {
		s.Emit(slog.LevelInfo, "provisioning wifi")
	}
	if err := s.wifiMgr.Prepare(ctx); err != nil {
		return fmt.Errorf("provision wifi: %w", err)
	}
	if s.hwMgr.Active() {
		s.Emit(slog.LevelInfo, "checking host hardware")
	}
	if err := s.hwMgr.Prepare(ctx); err != nil {
		return fmt.Errorf("check host hardware: %w", err)
	}
	return nil
}

// deployNodes deploys every node through mgr, then follows and watches the
// containers.
func (s *Session) deployNodes(ctx context.Context, mgr *deployment.Manager) error {
	s.Emit(slog.LevelInfo, "deploying nodes")
	sc := s.cfg.Scenario
	if err := mgr.Deploy(ctx, sc.Nodes, sc.Links, sc.Buses, s.layout(sc.Nodes), s.progress); err != nil {
		return err
	}
	s.mu.Lock()
	s.mgr = mgr
	s.watchCtx = ctx
	s.mu.Unlock()
	s.containersStarted(mgr)
	return nil
}

// wire attaches the media to the namespaces of the nodes that run, then starts
// observing the wired scenario. A node that has exited keeps no interface, its
// neighbours' ones standing without a cable; one that exits meanwhile is
// disconnected afterwards (containerStopped waits for the lock).
func (s *Session) wire(ctx context.Context, mgr *deployment.Manager) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	s.Emit(slog.LevelInfo, "wiring links")
	names := make([]string, len(s.cfg.Scenario.Nodes))
	for i, n := range s.cfg.Scenario.Nodes {
		names[i] = n.Name
	}
	netnsByNode, err := mgr.RunningNamespaces(ctx, names)
	if err != nil {
		return err
	}
	if err := attachAll(ctx, s.media, netnsByNode, s.Emit); err != nil {
		return err
	}
	s.startObserving(ctx, s.ethernetMgr.Links(), netnsByNode)
	return nil
}

// awaitNodes waits for the vm guests, provisions the OpenPLC nodes, then
// sets the instant the simulated nodes take their first step at.
func (s *Session) awaitNodes(ctx context.Context, mgr *deployment.Manager) error {
	nodes, timeout, interval := s.cfg.Scenario.Nodes, s.cfg.ReadyTimeout, s.cfg.ReadyInterval
	if err := mgr.WaitVMsReady(ctx, nodes, timeout, interval, s.progress); err != nil {
		return fmt.Errorf("wait guests: %w", err)
	}
	if err := mgr.ProvisionOpenPLCNodes(ctx, nodes, s.cfg.SrcDir, timeout, interval, s.progress); err != nil {
		return fmt.Errorf("provision openplc nodes: %w", err)
	}
	if err := s.setStart(ctx); err != nil {
		return fmt.Errorf("set start instant: %w", err)
	}
	return nil
}

// setStart waits, up to startTimeout, for every node-runner node to be ready
// on the signal bus, then sets the instant they take their first step at,
// startMargin later, and records it in the run. A node not ready in time is
// named in a warning and joins the instant's grid when it is.
func (s *Session) setStart(ctx context.Context) error {
	var nodes []string
	for _, n := range s.cfg.Scenario.Nodes {
		if n.RunsNodeRunner() {
			nodes = append(nodes, n.Name)
		}
	}
	if len(nodes) > 0 {
		s.Emit(slog.LevelInfo, fmt.Sprintf("waiting for %d simulated nodes to be ready", len(nodes)))
	}
	start, missing, err := s.sigMgr.StartNodes(ctx, nodes, s.cfg.SignalStartMargin, s.cfg.SignalStartTimeout)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		s.Emit(slog.LevelWarn, fmt.Sprintf("simulated nodes not ready within %s: %s (they join the start grid when ready)", s.cfg.SignalStartTimeout, strings.Join(missing, ", ")))
	}
	s.Emit(slog.LevelInfo, "simulated nodes start at "+start.Wall.UTC().Format(time.RFC3339Nano))
	if s.run != nil {
		if err := s.run.RecordStart(ctx, start.Monotonic, start.Wall); err != nil {
			s.observerWarning(err.Error())
		}
	}
	return nil
}

// teardown undoes what start did, however far it got, under the operation lock: it
// silences the node exits, stops observing and, for a scenario that ran, notes the
// changed sources and copies the observed files out; then it releases the media and
// mgr's nodes, if any, and closes the recordings. It returns every failure to
// release, joined.
func (s *Session) teardown(ctx context.Context, mgr *deployment.Manager, ran bool) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	s.transition(PhaseStopping, slog.LevelInfo, "stopping")
	s.quietExits()
	s.stopObserving()
	if ran {
		s.noteSourceChanges(ctx, "at teardown")
		s.collectEvidence(ctx, mgr)
	}
	err := teardownMedia(ctx, s.media, s.Emit)
	if mgr != nil {
		if nodesErr := mgr.Teardown(ctx); nodesErr != nil {
			s.Emit(slog.LevelWarn, fmt.Sprintf("teardown nodes: %v (containers may be left on the host)", nodesErr))
			err = errors.Join(err, fmt.Errorf("teardown nodes: %w", nodesErr))
		}
	}
	// The log followers end with the containers, the CAN recordings with the bus
	s.stopLogs()
	s.closeMedia()
	return err
}

// deploymentConfig is the deployment manager's configuration, with the run
// recording the copied and compiled files.
func (s *Session) deploymentConfig() deployment.ManagerConfig {
	cfg := s.cfg.Deployment
	cfg.Recorder = s.runRecorder()
	return cfg
}

// layout is where nodes' deployment artifacts live, with the bind mounts
// the media declare for them.
func (s *Session) layout(nodes []schema.Node) deployment.Layout {
	return deployment.Layout{
		Mounts:  s.nodeMounts(nodes),
		SrcDir:  s.cfg.SrcDir,
		SpecDir: s.specDir,
		VMDir:   s.cfg.VMDir,
		PKIDir:  s.cfg.PKIDir,
	}
}

// deployed returns the deployment manager, nil until the nodes are deployed.
func (s *Session) deployed() *deployment.Manager {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mgr
}

// activeMsg is msg when active, empty otherwise.
func activeMsg(active bool, msg string) string {
	if active {
		return msg
	}
	return ""
}
