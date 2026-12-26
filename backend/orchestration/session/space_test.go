package session

import (
	"context"
	"errors"
	"log/slog"
	"slices"
	"strings"
	"sync"
	"testing"
	"time"

	"heracles/backend/orchestration/events"
	"heracles/backend/orchestration/observer"
	"heracles/backend/schema"
)

// fakeDisk is a disk whose free space the test sets.
type fakeDisk struct {
	mu     sync.Mutex
	free   uint64
	err    error
	checks int
	// dir is the directory last asked about.
	dir string
}

// read returns the free space, as SpaceConfig.Free.
func (d *fakeDisk) read(_ context.Context, dir string) (uint64, error) {
	d.mu.Lock()
	defer d.mu.Unlock()
	d.dir = dir
	d.checks++
	return d.free, d.err
}

// set changes the free space and waits until it was checked twice since, so whatever the
// first check does has been done.
func (d *fakeDisk) set(t *testing.T, free uint64, err error) {
	t.Helper()
	d.mu.Lock()
	d.free, d.err = free, err
	from := d.checks
	d.mu.Unlock()
	for deadline := time.Now().Add(2 * time.Second); ; time.Sleep(time.Millisecond) {
		d.mu.Lock()
		checks := d.checks
		d.mu.Unlock()
		if checks >= from+3 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatal("the free space is not checked")
		}
	}
}

// spaceSession is a session recording into a run under dir, on disk: it warns under
// 1000 bytes and pauses under 100.
func spaceSession(t *testing.T, dir string, dep *recordingDeployer, disk *fakeDisk) (*Session, *observer.Run) {
	t.Helper()
	run := openTestRun(t, dir)
	s := recordedSession(exitScenario(), dir, dep, run)
	s.cfg.Space = SpaceConfig{Free: disk.read, Low: 1000, Reserve: 100, CheckInterval: time.Millisecond}
	return s, run
}

// warnings returns the text of every warning about the disk published on evs so far.
func warnings(evs <-chan events.Event) []string {
	var out []string
	for {
		select {
		case e := <-evs:
			if e.Level == slog.LevelWarn && strings.Contains(e.Message, "free") {
				out = append(out, e.Message)
			}
		case <-time.After(20 * time.Millisecond):
			return out
		}
	}
}

// TestAShrinkingDiskWarnsTwiceThenPauses checks a recorded scenario warns once as the free
// space nears the reserve and once more close to it, is paused at the reserve with the
// reason in the status and in the run, and is not resumed until there is space.
func TestAShrinkingDiskWarnsTwiceThenPauses(t *testing.T) {
	dir := t.TempDir()
	disk := &fakeDisk{free: 5000}
	dep := &recordingDeployer{}
	s, run := spaceSession(t, dir, dep, disk)
	evs, _ := follow(t, s)
	stop := runSession(t, s)

	if got := warnings(evs); len(got) != 0 {
		t.Fatalf("warnings with space = %q", got)
	}
	disk.mu.Lock()
	watched := disk.dir
	disk.mu.Unlock()
	if watched != run.Dir {
		t.Fatalf("disk watched = that of %q, want the run's own %q", watched, run.Dir)
	}
	disk.set(t, 900, nil)
	disk.set(t, 800, nil)
	disk.set(t, 150, nil)
	disk.set(t, 120, nil)
	want := []string{"900 B free", "150 B free"}
	if got := warnings(evs); !slices.EqualFunc(got, want, strings.Contains) {
		t.Fatalf("warnings = %q, want one for each of %q", got, want)
	}
	if s.Phase() != PhaseRunning {
		t.Fatalf("phase above the reserve = %v", s.Phase())
	}

	disk.set(t, 90, nil)
	st, err := s.Status(t.Context())
	if err != nil || st.Phase != PhasePaused || !strings.Contains(st.PauseReason, "less than 100 B free") {
		t.Fatalf("status at the reserve = %+v, %v; want paused with the reason", st, err)
	}
	if err := s.Resume(t.Context()); !errors.Is(err, ErrNoSpace) || !strings.Contains(err.Error(), "less than 100 B free") || s.Phase() != PhasePaused {
		t.Fatalf("Resume without space = %v, phase %v; want it refused with the reason", err, s.Phase())
	}
	if pauses := runPauses(t, dir, run); len(pauses) != 1 || pauses[0].Reason != st.PauseReason || pauses[0].End != nil {
		t.Fatalf("pauses in the run = %+v, want one that goes on, with the reason", pauses)
	}

	disk.set(t, 5000, nil)
	if err := s.Resume(t.Context()); err != nil {
		t.Fatalf("Resume with space: %v", err)
	}
	if st, err := s.Status(t.Context()); err != nil || st.Phase != PhaseRunning || st.PauseReason != "" {
		t.Fatalf("status after the resume = %+v, %v", st, err)
	}
	// The space runs out again: it is warned of, paused and noted again
	warnings(evs)
	disk.set(t, 900, nil)
	if got := warnings(evs); len(got) != 1 || !strings.Contains(got[0], "900 B free") {
		t.Fatalf("warnings after a pause = %q, want one again", got)
	}
	disk.set(t, 90, nil)
	if s.Phase() != PhasePaused {
		t.Fatalf("phase the second time = %v, want paused", s.Phase())
	}
	if pauses := runPauses(t, dir, run); len(pauses) != 2 || pauses[0].End == nil || pauses[1].Reason != st.PauseReason {
		t.Fatalf("pauses in the run = %+v, want one that ended and one with the reason", pauses)
	}
	// A pause of the user's after one of the observer's has no reason
	disk.set(t, 5000, nil)
	if err := errors.Join(s.Resume(t.Context()), s.Pause(t.Context())); err != nil {
		t.Fatal(err)
	}
	if st, err := s.Status(t.Context()); err != nil || st.Phase != PhasePaused || st.PauseReason != "" {
		t.Fatalf("status of the user's pause = %+v, %v; want no reason", st, err)
	}
	if pauses := runPauses(t, dir, run); len(pauses) != 3 || pauses[2].Reason != "" {
		t.Fatalf("pauses in the run = %+v, want the user's without a reason", pauses)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestAPauseThatFailsStopsTheScenario checks a scenario that cannot be paused at the
// reserve is stopped, with the reason in its failure and in its run, which is whole; also
// when the pause cannot be undone and a node stays frozen.
func TestAPauseThatFailsStopsTheScenario(t *testing.T) {
	busy := func(context.Context, string) error { return errors.New("freezer busy") }
	for name, dep := range map[string]*recordingDeployer{
		"undone":        {onPause: busy},
		"a node frozen": {onPause: busy, onUnpause: func(context.Context, string) error { return errors.New("cannot thaw") }},
	} {
		t.Run(name, func(t *testing.T) { checkFailedPauseStops(t, dep) })
	}
}

// checkFailedPauseStops checks a scenario on dep, which cannot freeze its nodes, ends when
// its disk reaches the reserve.
func checkFailedPauseStops(t *testing.T, dep *recordingDeployer) {
	t.Helper()
	dir := t.TempDir()
	disk := &fakeDisk{free: 5000}
	s, run := spaceSession(t, dir, dep, disk)
	done := make(chan error, 1)
	go func() { done <- runToEnd(context.Background(), s) }()
	waitPhase(t, s)
	disk.mu.Lock()
	disk.free = 90
	disk.mu.Unlock()
	select {
	case err := <-done:
		if err == nil || !strings.Contains(err.Error(), "less than 100 B free") || !strings.Contains(err.Error(), "freezer busy") {
			t.Fatalf("failure = %v, want the space and why the pause failed", err)
		}
	case <-time.After(2 * time.Second):
		t.Fatal("the scenario goes on")
	}
	if _, removed := dep.snapshot(); len(removed) == 0 {
		t.Fatal("the nodes were left on the host")
	}
	if notes := runNotes(t, dir, run); !slices.ContainsFunc(notes, func(n string) bool { return strings.Contains(n, "freezer busy") }) {
		t.Fatalf("notes = %q, want why the run ends", notes)
	}
}

// TestAPauseAskedForIsKept checks the watch of the disk leaves alone a scenario that is
// already paused.
func TestAPauseAskedForIsKept(t *testing.T) {
	disk := &fakeDisk{free: 5000}
	dep := &recordingDeployer{}
	s, _ := spaceSession(t, t.TempDir(), dep, disk)
	stop := runSession(t, s)
	if err := s.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	disk.set(t, 90, nil)
	if st, err := s.Status(t.Context()); err != nil || st.Phase != PhasePaused || st.PauseReason != "" {
		t.Fatalf("status = %+v, %v; want the pause as it was asked for", st, err)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestADeployOnAFullDiskWarnsFirst checks a disk already short is told as the startup
// begins, and the scenario is paused once it runs.
func TestADeployOnAFullDiskWarnsFirst(t *testing.T) {
	disk := &fakeDisk{free: 90}
	s, _ := spaceSession(t, t.TempDir(), &recordingDeployer{}, disk)
	evs, _ := follow(t, s)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- runToEnd(ctx, s) }()
	first := waitEvent(t, evs, "less than 100 B free")
	if first.Level != slog.LevelWarn {
		t.Fatalf("event = %+v, want a warning", first)
	}
	waitEvent(t, evs, "free some, then resume")
	if s.Phase() != PhasePaused {
		t.Fatalf("phase = %v, want paused", s.Phase())
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestAnUnreadableDiskIsToldOnce checks a free space that cannot be read is one warning,
// and does not end the watch.
func TestAnUnreadableDiskIsToldOnce(t *testing.T) {
	disk := &fakeDisk{free: 5000}
	s, _ := spaceSession(t, t.TempDir(), &recordingDeployer{}, disk)
	evs, _ := follow(t, s)
	stop := runSession(t, s)
	disk.set(t, 0, errors.New("statfs failed"))
	if got := warnings(evs); len(got) != 1 || !strings.Contains(got[0], "statfs failed") {
		t.Fatalf("warnings = %q, want one", got)
	}
	if s.Phase() != PhaseRunning {
		t.Fatalf("phase = %v, want running", s.Phase())
	}
	disk.set(t, 90, nil)
	if s.Phase() != PhasePaused {
		t.Fatalf("phase once it is read = %v, want paused", s.Phase())
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestAnUnrecordedSessionIgnoresTheDisk checks a scenario with no run is not paused.
func TestAnUnrecordedSessionIgnoresTheDisk(t *testing.T) {
	disk := &fakeDisk{free: 1}
	s := newTestSession(exitScenario(), t.TempDir(), &recordingDeployer{}, &recordingLinker{})
	s.cfg.Space = SpaceConfig{Free: disk.read, Low: 1000, Reserve: 100, CheckInterval: time.Millisecond}
	stop := runSession(t, s)
	time.Sleep(20 * time.Millisecond)
	if s.Phase() != PhaseRunning || disk.checks != 0 {
		t.Fatalf("phase = %v after %d checks, want running and none", s.Phase(), disk.checks)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestNothingIsSampledWhilePaused checks the signals, which stand still, add nothing to
// the run of a paused scenario.
func TestNothingIsSampledWhilePaused(t *testing.T) {
	s, _ := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	if s.sampleSignals() == nil {
		t.Fatal("a running scenario gives no sample")
	}
	if err := s.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := s.sampleSignals(); got != nil {
		t.Fatalf("sample while paused = %v, want none", got)
	}
}

// TestAPauseTheUserAskedForFirstIsTheUsers checks the observer, finding the scenario just
// paused by the user, neither stops it nor gives that pause its reason.
func TestAPauseTheUserAskedForFirstIsTheUsers(t *testing.T) {
	s, _ := spaceSession(t, t.TempDir(), &recordingDeployer{}, &fakeDisk{free: 5000})
	stop := runSession(t, s)
	if err := s.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	if err := s.pauseForSpace(t.Context()); err != nil {
		t.Fatalf("pauseForSpace of a paused scenario = %v, want it left alone", err)
	}
	if st, err := s.Status(t.Context()); err != nil || st.Phase != PhasePaused || st.PauseReason != "" {
		t.Fatalf("status = %+v, %v; want the user's pause", st, err)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestAPauseForSpaceStopsTheCaptures checks nothing is captured while the scenario is
// paused for space, though a real device goes on sending, that the run says so when there
// is one, and that the captures start again before the nodes do.
func TestAPauseForSpaceStopsTheCaptures(t *testing.T) {
	dir := t.TempDir()
	disk, dep := &fakeDisk{free: 5000}, &recordingDeployer{}
	run := openTestRun(t, dir)
	s := recordedSession(linkedScenario(), dir, dep, run)
	s.cfg.Space = SpaceConfig{Free: disk.read, Low: 1000, Reserve: 100, CheckInterval: time.Millisecond}
	opener := &openerLog{}
	s.cfg.Capturer = opener
	stop := runSession(t, s)
	before := opener.sources()
	if len(before) != 2 {
		t.Fatalf("captures = %d, want both ends of the link", len(before))
	}

	disk.set(t, 90, nil)
	for i, src := range before {
		select {
		case <-src.closed:
		default:
			t.Errorf("capture %d goes on while paused for space", i)
		}
	}
	disk.set(t, 5000, nil)
	if err := s.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := len(opener.sources()); got != 4 {
		t.Fatalf("captures opened = %d, want the two again after the resume", got)
	}

	// The user's own pause leaves them alone
	if err := s.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	select {
	case <-opener.sources()[2].closed:
		t.Fatal("a pause of the user's closed the captures")
	default:
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}

// TestAPauseForSpaceTellsWhatARealDeviceSends checks the run of a scenario with host
// hardware says that the captures wait for the resume.
func TestAPauseForSpaceTellsWhatARealDeviceSends(t *testing.T) {
	dir := t.TempDir()
	s, _ := deployedSession(t, &recordingDeployer{}, &recordingLinker{})
	s.run = openTestRun(t, dir)
	s.captures = observer.NewCaptures(s.run, &openerLog{}, func(string) {})
	s.stopCaptures(t.Context())
	if notes := runNotes(t, dir, s.run); len(notes) != 0 {
		t.Fatalf("notes without hardware = %q", notes)
	}
	s.cfg.Scenario.Nodes[1].Hardware = &schema.HardwareSpec{}
	s.uncaptured = false
	s.stopCaptures(t.Context())
	if notes := runNotes(t, dir, s.run); len(notes) != 1 || !strings.Contains(notes[0], "real devices") {
		t.Fatalf("notes with hardware = %q", notes)
	}
}

// TestAResumeCapturesOnlyCabledLinks checks the captures that start again after a full
// disk are those of the links that have their cable: one with a node down has none.
func TestAResumeCapturesOnlyCabledLinks(t *testing.T) {
	opener := &openerLog{}
	s := capturedSession(t, starScenario(), &recordingDeployer{}, &recordingLinker{}, openTestRun(t, t.TempDir()), opener)
	if err := s.StopNode(t.Context(), "left"); err != nil {
		t.Fatal(err)
	}
	s.stopCaptures(t.Context())
	before := len(opener.snapshot())
	s.resumeCaptures(t.Context(), s.mgr)
	if got := opener.snapshot()[before:]; len(got) != 2 {
		t.Fatalf("captures opened = %v, want the two ends of the link still cabled", got)
	}
}

// TestAFullDiskStopsTheCapturesOfAUsersPause checks a scenario the user paused is not
// captured either once the disk is under the reserve, keeps its pause without a reason,
// and is captured again after the resume.
func TestAFullDiskStopsTheCapturesOfAUsersPause(t *testing.T) {
	dir := t.TempDir()
	disk, opener := &fakeDisk{free: 5000}, &openerLog{}
	s := recordedSession(linkedScenario(), dir, &recordingDeployer{}, openTestRun(t, dir))
	s.cfg.Space = SpaceConfig{Free: disk.read, Low: 1000, Reserve: 100, CheckInterval: time.Millisecond}
	s.cfg.Capturer = opener
	stop := runSession(t, s)
	if err := s.Pause(t.Context()); err != nil {
		t.Fatal(err)
	}
	disk.set(t, 90, nil)
	for i, src := range opener.sources() {
		select {
		case <-src.closed:
		default:
			t.Errorf("capture %d goes on under the reserve", i)
		}
	}
	if err := s.ConditionLink(t.Context(), "plc1", "eth1", &schema.Conditioning{LossPercent: 5}, nil); err != nil {
		t.Fatalf("ConditionLink while paused: %v", err)
	}
	if got := len(opener.sources()); got != 2 {
		t.Errorf("captures opened = %d, want none by a change of conditioning", got)
	}
	if st, err := s.Status(t.Context()); err != nil || st.Phase != PhasePaused || st.PauseReason != "" {
		t.Errorf("status = %+v, %v; want the user's pause", st, err)
	}
	disk.set(t, 5000, nil)
	if err := s.Resume(t.Context()); err != nil {
		t.Fatal(err)
	}
	if got := len(opener.sources()); got != 4 {
		t.Errorf("captures opened = %d, want the two again after the resume", got)
	}
	if err := stop(); err != nil {
		t.Fatalf("Run: %v", err)
	}
}
