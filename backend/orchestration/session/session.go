// Package session owns one running scenario's lifecycle: deploying its
// nodes, wiring its media, operating on single nodes while it runs, and
// tearing it all down, reporting status and diagnostics along the way.
package session

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"path/filepath"
	"slices"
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
	"heracles/backend/orchestration/events"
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
	id            string
	sc            *schema.Scenario
	socketPath    string
	srcDir        string
	pkiDir        string
	specDir       string
	vmDir         string
	deploy        deployment.ManagerConfig
	readyTimeout  time.Duration
	readyInterval time.Duration
	deployer      deployment.Deployer
	linker        ethernet.Linker
	wifiMgr       *wifi.Manager
	hwMgr         *hardware.Manager
	sigMgr        *signalloop.Manager
	canMgr        *canbus.Manager
	bus           *events.EventBus[events.Event]
	logger        *slog.Logger
	deployLogFile io.Closer

	// vmMonitorTimeout bounds how long a QMP operation waits for a vm's
	// monitor to come up, qmpGreetingTimeout how long a connected bridge
	// waits for the greeting, and qmpCallLimit a whole QMP call; they are
	// vmMonitorWait, qmpGreetingWait and qmpCallBound outside tests.
	vmMonitorTimeout   time.Duration
	qmpGreetingTimeout time.Duration
	qmpCallLimit       time.Duration
	// qmpMu guards qmpTurns, which holds one token per vm node: a QMP call
	// holds its node's token while it runs.
	qmpMu    sync.Mutex
	qmpTurns map[string]chan struct{}

	// media are the media that exist before the nodes: the signal bus and
	// wifi.
	media []mediumEntry

	// ops serialises node operations, pause, resume, link conditioning and
	// teardown: each reads and rewires shared media state across several
	// calls.
	ops sync.Mutex

	// mu guards ph, mgr, ethernetMgr, signals, watchCtx and exitGen.
	mu sync.Mutex
	ph Phase
	// failure is the message of the transition into PhaseFailed.
	failure string
	// failureErr is the error behind failure, set by fail.
	failureErr  error
	mgr         *deployment.Manager
	ethernetMgr *ethernet.Manager
	// watchCtx is the session's run context once the nodes are deployed: it
	// bounds the exit watchers and the node operations. exitGen counts, per
	// node, the stops the session itself caused; a watcher armed under an
	// older count stays silent.
	watchCtx context.Context
	exitGen  map[string]uint64

	// run is the observer run this execution writes into, nil to observe
	// nothing; captures, logs, signals and mediaRec record into it.
	run      *observer.Run
	captures *observer.Captures
	logs     *observer.LogFollowers
	signals  *observer.Sampler
	mediaRec *observer.MediaRecorder
	// sources reports the files of srcDir changed since the deploy; nil
	// checks nothing.
	sources              SourceChanges
	signalSampleInterval time.Duration
	startMargin          time.Duration
	startTimeout         time.Duration
	actorWorkspace       string
	evidenceTimeout      time.Duration

	startupDone     chan struct{}
	startupDoneOnce sync.Once
}

// Config bundles all parameters required to instantiate a Session.
type Config struct {
	ID       string
	Scenario *schema.Scenario
	// Dir is the scenario's directory: var/ (deploy log, specs, bus sockets,
	// captures) is created under it.
	Dir string
	// SrcDir is the source tree the session reads authored files from for its
	// whole lifetime -- scripts, binds, model files, VM disks, OpenPLC
	// programs -- a snapshot of src/ taken at deploy.
	SrcDir string
	// PKIDir holds the scenario PKI of secured OPC UA bindings.
	PKIDir string
	// Sources reports the files of SrcDir rewritten in place since the
	// deploy; nil checks nothing.
	Sources     SourceChanges
	Deployer    deployment.Deployer
	Linker      ethernet.Linker
	CANMedium   canbus.Medium
	WifiMgr     *wifi.Manager
	HardwareMgr *hardware.Manager
	Bus         *events.EventBus[events.Event]
	// Deployment configures the scenario's deployment manager; the session
	// adds only its seed recorder.
	Deployment    deployment.ManagerConfig
	VMDir         string
	ReadyTimeout  time.Duration
	ReadyInterval time.Duration
	// Run is the observer run this execution writes into, and Capturer the
	// port its link captures open through; with either nil the session
	// captures nothing, with Run nil it observes nothing.
	Run      *observer.Run
	Capturer capture.Opener
	// SignalSampleInterval is how often the signals are recorded into Run.
	SignalSampleInterval time.Duration
	// MediaQueueRecords bounds the CAN records waiting to be written into
	// Run.
	MediaQueueRecords int
	// ActorWorkspace is the directory copied out of every actor node into
	// Run at teardown; empty copies none.
	ActorWorkspace string
	// EvidenceTimeout bounds the copy of observed files out of the
	// containers at teardown; non-positive leaves it unbounded.
	EvidenceTimeout time.Duration
	SignalMaxConns  int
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
	Logging    LoggingConfig
}

// New creates a Session for c's scenario, in PhaseStarting; Run starts it.
func New(c Config) *Session {
	s := &Session{
		id:                   c.ID,
		sc:                   c.Scenario,
		socketPath:           filepath.Join(c.Dir, socketRel),
		srcDir:               c.SrcDir,
		pkiDir:               c.PKIDir,
		specDir:              filepath.Join(c.Dir, specDirRel),
		vmDir:                c.VMDir,
		deploy:               c.Deployment,
		readyTimeout:         c.ReadyTimeout,
		readyInterval:        c.ReadyInterval,
		vmMonitorTimeout:     vmMonitorWait,
		qmpGreetingTimeout:   qmpGreetingWait,
		qmpCallLimit:         qmpCallBound,
		deployer:             c.Deployer,
		linker:               c.Linker,
		wifiMgr:              c.WifiMgr,
		hwMgr:                c.HardwareMgr,
		bus:                  c.Bus,
		logger:               c.Logging.Logger,
		deployLogFile:        c.Logging.DeployLogFile,
		ph:                   PhaseStarting,
		run:                  c.Run,
		sources:              c.Sources,
		signalSampleInterval: c.SignalSampleInterval,
		startMargin:          c.SignalStartMargin,
		startTimeout:         c.SignalStartTimeout,
		actorWorkspace:       c.ActorWorkspace,
		evidenceTimeout:      c.EvidenceTimeout,
		startupDone:          make(chan struct{}),
	}

	// The observer's collectors report their problems as scenario warnings
	var canRec canbus.Recorder
	if c.Run != nil {
		s.mediaRec = observer.NewMediaRecorder(c.Run, c.MediaQueueRecords, s.observerWarning)
		canRec = s.mediaRec
		s.logs = observer.NewLogFollowers(logging.IntoContext(context.Background(), s.logger), c.Run, s.openLog, s.observerWarning)
		if c.Capturer != nil {
			s.captures = observer.NewCaptures(c.Run, c.Capturer, s.observerWarning)
		}
	}

	// The media that exist before the nodes; the others follow the deploy
	s.sigMgr = signalloop.Build(c.Scenario, s.socketPath, c.SignalMaxConns)
	s.canMgr = canbus.NewManager(c.CANMedium, canBuses(c.Scenario), c.CANDefaultBitrate, c.CANTxQueueFrames, c.CANRestart, canRec)
	s.media = []mediumEntry{
		{Name: "signal bus", Manager: s.sigMgr},
		{Name: "wifi", LeftBehind: "radios/daemons", AttachMsg: activeMsg(c.WifiMgr.Active(), "applying wifi"), Manager: c.WifiMgr},
	}
	return s
}

// Events returns a subscription to the session's events and its
// unsubscribe function.
func (s *Session) Events() (<-chan events.Event, func()) {
	return s.bus.Subscribe()
}

// Phase returns the current phase of the session.
func (s *Session) Phase() Phase {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.ph
}

// Failure returns the message the session failed with, the one its error
// event carries, or "" when it is not in PhaseFailed.
func (s *Session) Failure() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ph != PhaseFailed {
		return ""
	}
	return s.failure
}

// FailureErr returns the error the session failed with, marked with
// ErrDockerUnreachable when the Docker daemon could not be reached and a
// *StartupError when the scenario never came up, or nil when it is not in
// PhaseFailed.
func (s *Session) FailureErr() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.ph != PhaseFailed {
		return nil
	}
	return s.failureErr
}

// Run brings the scenario up, keeps it running until ctx is cancelled or a
// medium it runs stops, then tears it down. It returns the startup failure
// as a *StartupError, or the medium's and the teardown's failures joined,
// either under ErrDockerUnreachable when the Docker daemon could not be
// reached; the session ends in PhaseStopped, or PhaseFailed when anything
// failed.
// The event bus closes when Run returns.
func (s *Session) Run(ctx context.Context) error {
	ctx = logging.IntoContext(ctx, s.logger)
	defer s.bus.Close()
	defer s.closeDeployLog()
	// Every medium has stopped, and its recordings are written, by then
	defer s.closeMedia(context.WithoutCancel(ctx))

	runCtx, cancel := context.WithCancel(ctx)
	defer cancel()
	run := newRunners(len(s.media) + 1)
	mgr, media, err := s.start(runCtx, run)
	if err != nil {
		cancel()
		// Marked first, so the failure message names Docker before the step
		err = DockerError(&StartupError{Err: errors.Join(err, run.wait())})
		s.fail(err.Error(), err)
		return fmt.Errorf("scenario %q: %w", s.id, err)
	}
	s.transition(PhaseRunning, events.EventInfo, "running")
	return s.supervise(ctx, cancel, run, mgr, media)
}

// start brings the scenario up: the signal bus, the wifi radios and the host
// hardware check, the nodes, every medium attached to them, then the start
// instant. It returns the deployment manager and the media to tear down; on
// failure it rolls back what it brought up and returns the failure joined
// with the rollback's.
func (s *Session) start(ctx context.Context, run *runners) (*deployment.Manager, []mediumEntry, error) {
	if err := os.MkdirAll(filepath.Dir(s.socketPath), busDirPerm); err != nil {
		return nil, nil, fmt.Errorf("prepare bus dir: %w", err)
	}
	run.start(ctx, s.media, s.Emit)
	if err := s.prepareMedia(ctx); err != nil {
		return nil, nil, err
	}

	mgr := deployment.NewManager(s.deployer, s.id, s.deploymentConfig())
	if err := s.deployNodes(ctx, mgr, run); err != nil {
		return nil, nil, s.rollback(ctx, err, s.media, nil)
	}
	media := s.nodeMedia()
	if err := s.wire(ctx, mgr, media); err != nil {
		return nil, nil, s.rollback(ctx, fmt.Errorf("wire links: %w", err), media, mgr)
	}
	if len(canBuses(s.sc)) > 0 {
		run.start(ctx, []mediumEntry{s.canEntry()}, s.Emit)
	}
	if err := s.awaitNodes(ctx, mgr); err != nil {
		return nil, nil, s.rollback(ctx, err, media, mgr)
	}
	return mgr, media, nil
}

// prepareMedia loads the wifi radios, then checks the host hardware the
// scenario borrows; a failed check gives the radios back.
func (s *Session) prepareMedia(ctx context.Context) error {
	if s.wifiMgr.Active() {
		s.Emit(events.EventInfo, "provisioning wifi")
	}
	if err := s.wifiMgr.Prepare(ctx); err != nil {
		return fmt.Errorf("provision wifi: %w", err)
	}
	if s.hwMgr.Active() {
		s.Emit(events.EventInfo, "checking host hardware")
	}
	if err := s.hwMgr.Prepare(ctx); err != nil {
		return s.rollback(ctx, fmt.Errorf("check host hardware: %w", err), s.media, nil)
	}
	return nil
}

// deployNodes deploys every node through mgr, then follows and watches the
// containers. A failure carries the errors of the media that had already
// stopped, usually its cause.
func (s *Session) deployNodes(ctx context.Context, mgr *deployment.Manager, run *runners) error {
	s.Emit(events.EventInfo, "deploying nodes")
	if err := mgr.Deploy(ctx, s.sc.Nodes, s.sc.Links, s.sc.Buses, s.layout(s.sc.Nodes), s.progress); err != nil {
		if runErr := run.stopped(); runErr != nil {
			err = fmt.Errorf("%w (a medium had already stopped: %w)", err, runErr)
		}
		return fmt.Errorf("deploy nodes: %w", err)
	}
	s.mu.Lock()
	s.mgr = mgr
	s.watchCtx = ctx
	s.mu.Unlock()
	s.containersStarted(mgr)
	return nil
}

// nodeMedia creates the wired medium over the deployed scenario and returns
// every medium in attach order: wifi, links, hardware, CAN bus.
func (s *Session) nodeMedia() []mediumEntry {
	ethernetMgr := ethernet.NewManager(s.linker, s.sc.Links, s.sc.Nodes, addrInGuestNodes(s.sc.Nodes))
	s.mu.Lock()
	s.ethernetMgr = ethernetMgr
	s.mu.Unlock()
	return append(slices.Clone(s.media),
		mediumEntry{Name: "links", LeftBehind: "links", Manager: ethernetMgr},
		mediumEntry{Name: "hardware", LeftBehind: "host ports", AttachMsg: activeMsg(s.hwMgr.Active(), "claiming and wiring hardware devices"), Manager: s.hwMgr},
		s.canEntry(),
	)
}

// canEntry is the CAN bus medium.
func (s *Session) canEntry() mediumEntry {
	return mediumEntry{Name: "CAN bus", LeftBehind: "vcan interfaces/relay", Manager: s.canMgr}
}

// wire attaches media to the namespaces of the nodes they reach, then starts
// observing the wired scenario.
func (s *Session) wire(ctx context.Context, mgr *deployment.Manager, media []mediumEntry) error {
	s.Emit(events.EventInfo, "wiring links")
	netnsByNode, err := resolveNamespaces(ctx, mgr, s.sc.Links, s.sc.Buses)
	if err != nil {
		return err
	}
	if err := attachAll(ctx, media, netnsByNode, s.Emit); err != nil {
		return err
	}
	_, ethernetMgr := s.deployed()
	s.startObserving(ctx, ethernetMgr.Links(), netnsByNode)
	return nil
}

// awaitNodes waits for the vm guests, provisions the OpenPLC nodes, then
// sets the instant the simulated nodes take their first step at.
func (s *Session) awaitNodes(ctx context.Context, mgr *deployment.Manager) error {
	if err := mgr.WaitVMsReady(ctx, s.sc.Nodes, s.readyTimeout, s.readyInterval, s.progress); err != nil {
		return fmt.Errorf("wait guests: %w", err)
	}
	if err := mgr.ProvisionOpenPLCNodes(ctx, s.sc.Nodes, s.srcDir, s.readyTimeout, s.readyInterval, s.progress); err != nil {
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
	for _, n := range s.sc.Nodes {
		if n.RunsNodeRunner() {
			nodes = append(nodes, n.Name)
		}
	}
	if len(nodes) > 0 {
		s.Emit(events.EventInfo, fmt.Sprintf("waiting for %d simulated nodes to be ready", len(nodes)))
	}
	start, missing, err := s.sigMgr.StartNodes(ctx, nodes, s.startMargin, s.startTimeout)
	if err != nil {
		return err
	}
	if len(missing) > 0 {
		s.Emit(events.EventWarning, fmt.Sprintf("simulated nodes not ready within %s: %s (they join the start grid when ready)", s.startTimeout, strings.Join(missing, ", ")))
	}
	s.Emit(events.EventInfo, "simulated nodes start at "+start.Wall.UTC().Format(time.RFC3339Nano))
	if s.run != nil {
		if err := s.run.RecordStart(ctx, start.Monotonic, start.Wall); err != nil {
			s.observerWarning(err.Error())
		}
	}
	return nil
}

// supervise waits until ctx is cancelled or a medium it runs stops, then
// tears the scenario down and moves it to its final phase. It returns the
// medium's failure joined with the teardown's, marked by DockerError.
func (s *Session) supervise(ctx context.Context, cancel context.CancelFunc, run *runners, mgr *deployment.Manager, media []mediumEntry) error {
	stopped := run.next(ctx)
	// Cancelled first: a node operation in flight gives up the lock teardown waits for
	cancel()
	err := DockerError(errors.Join(stopped, s.teardown(context.WithoutCancel(ctx), mgr, media), run.wait()))
	switch {
	case stopped != nil:
		s.fail(stopped.Error(), err)
	case err != nil:
		s.fail(fmt.Sprintf("stopped with errors: %v", err), err)
	default:
		s.transition(PhaseStopped, events.EventInfo, "stopped")
		return nil
	}
	return fmt.Errorf("scenario %q: %w", s.id, err)
}

// teardown stops the running scenario under the operation lock: it silences
// the node exits, stops observing, notes the changed sources, copies the
// observed files out, then releases media and nodes.
func (s *Session) teardown(ctx context.Context, mgr *deployment.Manager, media []mediumEntry) error {
	s.ops.Lock()
	defer s.ops.Unlock()
	s.transition(PhaseStopping, events.EventInfo, "stopping")
	s.quietExits()
	s.stopObserving()
	s.noteSourceChanges(ctx, "at teardown")
	s.collectEvidence(ctx, mgr)
	return s.release(ctx, "teardown", media, mgr)
}

// rollback undoes a failed startup: it silences the node exits, stops
// observing, then releases media and, when set, mgr's nodes. It returns
// cause joined with what could not be undone.
func (s *Session) rollback(ctx context.Context, cause error, media []mediumEntry, mgr *deployment.Manager) error {
	s.quietExits()
	s.stopObserving()
	return errors.Join(cause, s.release(context.WithoutCancel(ctx), "rollback", media, mgr))
}

// release tears down media, then mgr's nodes when mgr is set, then ends the
// log followers once the containers are gone. verb names the step in the
// warnings and in the returned error, which joins every failure.
func (s *Session) release(ctx context.Context, verb string, media []mediumEntry, mgr *deployment.Manager) error {
	err := teardownMedia(ctx, media, verb, s.Emit)
	if mgr != nil {
		if nodesErr := mgr.Teardown(ctx); nodesErr != nil {
			s.Emit(events.EventWarning, fmt.Sprintf("%s nodes: %v (containers may be left on the host)", verb, nodesErr))
			err = errors.Join(err, fmt.Errorf("%s nodes: %w", verb, nodesErr))
		}
	}
	s.stopLogs()
	return err
}

// deploymentConfig is the deployment manager's configuration, with the run
// recording the seeded and compiled files.
func (s *Session) deploymentConfig() deployment.ManagerConfig {
	cfg := s.deploy
	cfg.Recorder = s.runRecorder()
	return cfg
}

// layout is where nodes' deployment artifacts live, with the bind mounts
// the media declare for them.
func (s *Session) layout(nodes []schema.Node) deployment.Layout {
	return deployment.Layout{
		Mounts:  s.nodeMounts(nodes),
		SrcDir:  s.srcDir,
		SpecDir: s.specDir,
		VMDir:   s.vmDir,
		PKIDir:  s.pkiDir,
	}
}

// deployed returns the deployment manager and the wired medium, both nil
// until the nodes are deployed.
func (s *Session) deployed() (*deployment.Manager, *ethernet.Manager) {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.mgr, s.ethernetMgr
}

// closeDeployLog closes the deploy log file, when the session writes one.
func (s *Session) closeDeployLog() {
	if s.deployLogFile != nil {
		_ = s.deployLogFile.Close()
	}
}

// activeMsg is msg when active, empty otherwise.
func activeMsg(active bool, msg string) string {
	if active {
		return msg
	}
	return ""
}
