// Package editing records the editing sessions browser tabs hold on a
// scenario, so a deletion or unlink is refused while a tab may hold unsaved
// work. The record is stored with the scenario; when each session was last
// heard is kept in memory.
package editing

import (
	"context"
	"errors"
	"fmt"
	"io/fs"
	"strings"
	"sync"
	"time"

	"heracles/backend/config"
	"heracles/backend/domain/scenario/storage"
	"heracles/backend/logging"
	"heracles/backend/orchestration/sources"
)

// The refusals of this package; the api layer maps each to its wire reason.
var (
	// ErrSessionUnknown: the session is not registered on the scenario.
	ErrSessionUnknown = errors.New("the editing session is not registered on the scenario")
	// ErrSessionReleased: the session was released from another context.
	ErrSessionReleased = errors.New("the editing session was released from another context")
	// ErrSessionLive: the session can still be heard, so only its own tab
	// may end it.
	ErrSessionLive = errors.New("the editing session is still reachable")
	// ErrSessionStale: the session reported since the generation named.
	ErrSessionStale = errors.New("the editing session changed since it was inspected")
	// ErrInvalidSession: a malformed request.
	ErrInvalidSession = errors.New("invalid editing session request")
	// ErrEditingInProgress: an editing session holds the scenario, so it
	// cannot be deleted or unlinked.
	ErrEditingInProgress = errors.New("an editing session holds the scenario")
)

// The bounds of what a session may record, refused with ErrInvalidSession:
// generous for real use, small enough to keep the record and the memory
// bounded against a misbehaving client.
const (
	// MaxSessions is the number of sessions one scenario may hold.
	MaxSessions = 64
	// MaxBuffers is the number of buffers one report may name.
	MaxBuffers = 256
	// MaxBufferPathBytes is the length of a buffer's path.
	MaxBufferPathBytes = 4096
	// MaxClientIDBytes is the length of a browser's client id.
	MaxClientIDBytes = 128
)

// Aliases of the recorded shapes, named through this package for the layers
// above.
type (
	// Work is storage.EditingWork.
	Work = storage.EditingWork
	// Buffer is storage.EditingBuffer.
	Buffer = storage.EditingBuffer
	// BufferState is storage.EditingBufferState.
	BufferState = storage.EditingBufferState
	// CanvasState is storage.EditingCanvasState.
	CanvasState = storage.EditingCanvasState
	// SessionRecord is storage.EditingSession, the recorded part of a Session.
	SessionRecord = storage.EditingSession
)

// The recorded states, named through this package for the layers above.
const (
	// Dirty: the buffer's text differs from what is saved.
	Dirty = storage.EditingDirty
	// Saving: a save of the buffer is on the wire.
	Saving = storage.EditingSaving
	// SaveError: the buffer's last save failed.
	SaveError = storage.EditingSaveError
	// CanvasSaved: the canvas equals its last autosave.
	CanvasSaved = storage.EditingCanvasSaved
	// CanvasUnsaved: the canvas has edits not saved yet.
	CanvasUnsaved = storage.EditingCanvasUnsaved
	// CanvasSaving: a canvas save is on the wire.
	CanvasSaving = storage.EditingCanvasSaving
	// CanvasError: the last canvas save failed.
	CanvasError = storage.EditingCanvasError
)

// Session is one editing session as the removal summary shows it: the
// record plus what the backend last heard.
type Session struct {
	storage.EditingSession
	// Reachable is false when the backend has not heard from the session
	// for editing.unreachable_after.
	Reachable bool
	// LastSeen is when the backend last heard from the session; zero when
	// never since it started.
	LastSeen time.Time
	// Requester marks the session of the caller asking.
	Requester bool
}

// Blocks reports whether the session refuses a removal: any session but the
// requester's (reports are asynchronous, so a clean report proves nothing),
// and the requester's own while its work is not clean.
func (s Session) Blocks() bool {
	return !s.Requester || !s.Work.Clean()
}

// OpenRequest registers a session: the tab's session id, its browser's
// client id, and the work it holds.
type OpenRequest struct {
	SessionID string
	ClientID  string
	Work      Work
}

// Service records the editing sessions of every scenario. It is safe for
// concurrent use.
type Service struct {
	cfg     *config.AppConfig
	sources *sources.Coordinator
	now     func() time.Time
	// started is when this process began hearing: an older session counts
	// as heard then, so a restart never shows it unreachable too early.
	started time.Time

	// mu guards scenarios; it is never held while a scenario lock is
	// acquired.
	mu sync.Mutex
	// scenarios is what was heard of each scenario's sessions, by id.
	scenarios map[string]*memory
}

// memory is what the service heard of one scenario instance's sessions.
type memory struct {
	// instance is the scenario's instance identity the entries belong to.
	instance string
	// seen is when each session was last heard.
	seen map[string]time.Time
	// released records the sessions released from another context, so a
	// tab that comes back learns why it is unknown.
	released map[string]struct{}
}

// New builds a Service over the shared coordinator; now is its clock
// (time.Now in production), read for every heartbeat and reachability
// check and for the moment the process started hearing.
func New(cfg *config.AppConfig, coord *sources.Coordinator, now func() time.Time) *Service {
	return &Service{
		cfg:       cfg,
		sources:   coord,
		now:       now,
		started:   now(),
		scenarios: map[string]*memory{},
	}
}

// memoryOf returns the memory of scenario id's instance, replacing what
// was held for another instance. The caller holds mu.
func (s *Service) memoryOf(id, instance string) *memory {
	m := s.scenarios[id]
	if m == nil || m.instance != instance {
		m = &memory{instance: instance, seen: map[string]time.Time{}, released: map[string]struct{}{}}
		s.scenarios[id] = m
	}
	return m
}

// peek returns the memory of scenario id's instance without creating it:
// nil when none is held. The caller holds mu.
func (s *Service) peek(id, instance string) *memory {
	if m := s.scenarios[id]; m != nil && m.instance == instance {
		return m
	}
	return nil
}

// forgetIfGone drops scenario id's memory when err says the scenario does
// not exist, and returns err.
func (s *Service) forgetIfGone(id string, err error) error {
	if errors.Is(err, fs.ErrNotExist) {
		s.mu.Lock()
		delete(s.scenarios, id)
		s.mu.Unlock()
	}
	return err
}

// validID refuses a session id without the shape storage records.
func validID(sessionID string) error {
	if !storage.ValidEditingSessionID(sessionID) {
		return fmt.Errorf("%w: session id %q", ErrInvalidSession, sessionID)
	}
	return nil
}

// validate checks the shape of a session id and of reported work, within
// the package's bounds.
func validate(sessionID string, work Work) error {
	if err := validID(sessionID); err != nil {
		return err
	}
	if !work.Canvas.Valid() {
		return fmt.Errorf("%w: canvas state %q", ErrInvalidSession, work.Canvas)
	}
	if len(work.Buffers) > MaxBuffers {
		return fmt.Errorf("%w: %d buffers, at most %d", ErrInvalidSession, len(work.Buffers), MaxBuffers)
	}
	for _, b := range work.Buffers {
		if strings.TrimSpace(b.Path) == "" {
			return fmt.Errorf("%w: a buffer has no path", ErrInvalidSession)
		}
		if len(b.Path) > MaxBufferPathBytes {
			return fmt.Errorf("%w: a buffer path of %d bytes, at most %d", ErrInvalidSession, len(b.Path), MaxBufferPathBytes)
		}
		if !b.State.Valid() {
			return fmt.Errorf("%w: buffer state %q", ErrInvalidSession, b.State)
		}
	}
	return nil
}

// change is one record change: it maps the recorded sessions to the next
// ones, reporting whether they changed, and may consult the scenario's
// memory, under mu, to decide.
type change func(m *memory, sessions []storage.EditingSession) ([]storage.EditingSession, bool, error)

// record runs fn over scenario id's recorded sessions under its lock and
// writes back what fn returns when fn reports a change. Once the write
// succeeds, still under the lock, it runs commit on the scenario's memory
// and drops what was heard of sessions no longer recorded.
func (s *Service) record(ctx context.Context, id string, fn change, commit func(m *memory)) error {
	_, err := s.sources.Read(ctx, id, func() error {
		repo := s.sources.Repo()
		instance, err := repo.EnsureInstance(ctx, id)
		if err != nil {
			return err
		}
		sessions, err := repo.ReadEditingSessions(ctx, id, instance)
		if err != nil {
			return err
		}
		s.mu.Lock()
		m := s.memoryOf(id, instance)
		s.mu.Unlock()
		next, changed, err := fn(m, sessions)
		if err != nil {
			return err
		}
		if changed {
			if err := repo.WriteEditingSessions(ctx, id, instance, next); err != nil {
				return err
			}
		}
		// Apply the memory changes in the order the record changes happened.
		s.mu.Lock()
		defer s.mu.Unlock()
		m = s.memoryOf(id, instance)
		commit(m)
		m.prune(next)
		return nil
	})
	return s.forgetIfGone(id, err)
}

// prune drops what was heard of every session not in recorded.
func (m *memory) prune(recorded []storage.EditingSession) {
	kept := make(map[string]time.Time, len(recorded))
	for _, cur := range recorded {
		if at, ok := m.seen[cur.ID]; ok {
			kept[cur.ID] = at
		}
	}
	m.seen = kept
}

// Open registers req.SessionID on scenario id, or resets it when the same
// tab opens the scenario again, with the work the tab holds now. It returns
// the session's generation. A new session past MaxSessions is refused.
func (s *Service) Open(ctx context.Context, id string, req OpenRequest) (uint64, error) {
	if err := validate(req.SessionID, req.Work); err != nil {
		return 0, err
	}
	if len(req.ClientID) > MaxClientIDBytes {
		return 0, fmt.Errorf("%w: a client id of %d bytes, at most %d", ErrInvalidSession, len(req.ClientID), MaxClientIDBytes)
	}
	var generation uint64
	err := s.record(ctx, id, func(_ *memory, sessions []storage.EditingSession) ([]storage.EditingSession, bool, error) {
		// Replace any earlier record of the same tab, one generation later.
		kept, prev, found := without(sessions, req.SessionID)
		generation = 1
		if found {
			generation = prev.Generation + 1
			logging.FromContext(ctx, nil).Debug("editing session reopened", "scenario_id", id, "session", req.SessionID, "generation", generation)
		} else if len(kept) >= MaxSessions {
			return nil, false, fmt.Errorf("%w: scenario %q already holds %d sessions", ErrInvalidSession, id, MaxSessions)
		}
		kept = append(kept, storage.EditingSession{
			ID: req.SessionID, ClientID: req.ClientID, OpenedAt: s.now().UTC(), Generation: generation, Work: req.Work,
		})
		return kept, true, nil
	}, func(m *memory) {
		m.seen[req.SessionID] = s.now()
		delete(m.released, req.SessionID)
	})
	if err != nil {
		return 0, err
	}
	return generation, nil
}

// without returns sessions minus the one named sessionID, that one, and
// whether it was present. It never modifies sessions.
func without(sessions []storage.EditingSession, sessionID string) ([]storage.EditingSession, storage.EditingSession, bool) {
	kept := make([]storage.EditingSession, 0, len(sessions)+1)
	var removed storage.EditingSession
	found := false
	for _, cur := range sessions {
		if cur.ID == sessionID {
			removed, found = cur, true
			continue
		}
		kept = append(kept, cur)
	}
	return kept, removed, found
}

// find returns the index of the session named, or the refusal: released
// when m records it as released from another context, unknown otherwise.
// A nil m holds nothing.
func (s *Service) find(m *memory, sessions []storage.EditingSession, sessionID string) (int, error) {
	for i, cur := range sessions {
		if cur.ID == sessionID {
			return i, nil
		}
	}
	if m == nil {
		return -1, ErrSessionUnknown
	}
	s.mu.Lock()
	_, released := m.released[sessionID]
	s.mu.Unlock()
	if released {
		return -1, ErrSessionReleased
	}
	return -1, ErrSessionUnknown
}

// Update records the work session sessionID holds, as its report sequence
// says; a report older than the last applied changes nothing. It returns
// the generation of what is recorded.
func (s *Service) Update(ctx context.Context, id, sessionID string, sequence uint64, work Work) (uint64, error) {
	if err := validate(sessionID, work); err != nil {
		return 0, err
	}
	var generation uint64
	err := s.record(ctx, id, func(m *memory, sessions []storage.EditingSession) ([]storage.EditingSession, bool, error) {
		i, err := s.find(m, sessions, sessionID)
		if err != nil {
			return nil, false, err
		}
		// A report older than the last applied changes nothing.
		cur := &sessions[i]
		if sequence <= cur.Sequence {
			generation = cur.Generation
			logging.FromContext(ctx, nil).Debug("editing report ignored as older", "scenario_id", id, "session", sessionID, "sequence", sequence, "applied", cur.Sequence)
			return sessions, false, nil
		}
		cur.Sequence, cur.Generation, cur.Work = sequence, cur.Generation+1, work
		generation = cur.Generation
		return sessions, true, nil
	}, func(m *memory) {
		m.seen[sessionID] = s.now()
	})
	if err != nil {
		return 0, err
	}
	return generation, nil
}

// Touch is the heartbeat: it records that the session was heard, without
// the scenario lock and without writing anything to the scenario. A session
// that is not recorded is refused as released or unknown, so the tab
// learns it.
func (s *Service) Touch(ctx context.Context, id, sessionID string) error {
	if err := ctx.Err(); err != nil {
		return err
	}
	if err := validID(sessionID); err != nil {
		return err
	}
	// Find the session in the record, read without the scenario lock; no
	// instance identity means no record.
	repo := s.sources.Repo()
	instance, err := repo.Instance(ctx, id)
	if err != nil {
		return s.forgetIfGone(id, err)
	}
	if instance == "" {
		return ErrSessionUnknown
	}
	sessions, err := repo.ReadEditingSessions(ctx, id, instance)
	if err != nil {
		return s.forgetIfGone(id, err)
	}
	s.mu.Lock()
	m := s.peek(id, instance)
	s.mu.Unlock()
	if _, err := s.find(m, sessions, sessionID); err != nil {
		return err
	}
	// Remember the heartbeat; a later record change drops it if the
	// session was closed or released meanwhile.
	s.mu.Lock()
	s.memoryOf(id, instance).seen[sessionID] = s.now()
	s.mu.Unlock()
	return nil
}

// Close ends session sessionID: the tab leaves with everything saved. An
// unknown session is already closed.
func (s *Service) Close(ctx context.Context, id, sessionID string) error {
	if err := validID(sessionID); err != nil {
		return err
	}
	return s.record(ctx, id, func(_ *memory, sessions []storage.EditingSession) ([]storage.EditingSession, bool, error) {
		kept, _, found := without(sessions, sessionID)
		return kept, found, nil
	}, func(*memory) {})
}

// Release drops session sessionID at the generation the caller saw, an
// explicit decision to give up the work it reported. It refuses a session
// that can still be heard (ErrSessionLive: its own tab must save or close)
// and one that reported since (ErrSessionStale).
func (s *Service) Release(ctx context.Context, id, sessionID string, generation uint64) error {
	if err := validID(sessionID); err != nil {
		return err
	}
	return s.record(ctx, id, func(m *memory, sessions []storage.EditingSession) ([]storage.EditingSession, bool, error) {
		i, err := s.find(m, sessions, sessionID)
		if err != nil {
			return nil, false, err
		}
		// Refuse a session still heard, then one that reported since.
		cur := sessions[i]
		s.mu.Lock()
		_, since := s.lastSeen(m, cur)
		s.mu.Unlock()
		if s.heardWithin(since) {
			return nil, false, ErrSessionLive
		}
		if cur.Generation != generation {
			return nil, false, ErrSessionStale
		}
		return append(sessions[:i:i], sessions[i+1:]...), true, nil
	}, func(m *memory) {
		m.markReleased(sessionID)
	})
}

// markReleased records sessionID as released, forgetting an arbitrary
// earlier release once MaxSessions are held: that tab then reads as unknown.
func (m *memory) markReleased(sessionID string) {
	if len(m.released) >= MaxSessions {
		for old := range m.released {
			delete(m.released, old)
			break
		}
	}
	m.released[sessionID] = struct{}{}
}

// heardWithin reports whether since is within editing.unreachable_after of
// now.
func (s *Service) heardWithin(since time.Time) bool {
	return s.now().Sub(since) < s.cfg.Editing.UnreachableAfter
}

// lastSeen returns when session cur was last heard according to m (zero
// when never by this process; m may be nil) and the moment its silence is
// measured from: the heartbeat, or else the later of its opening and this
// process's start. The caller holds mu.
func (s *Service) lastSeen(m *memory, cur storage.EditingSession) (time.Time, time.Time) {
	if m != nil {
		if seen, ok := m.seen[cur.ID]; ok {
			return seen, seen
		}
	}
	since := s.started
	if cur.OpenedAt.After(since) {
		since = cur.OpenedAt
	}
	return time.Time{}, since
}

// Sessions returns scenario id's sessions for instance, with their
// reachability, the one named requester marked. It takes no lock: the
// caller holds the scenario's, as a removal does.
func (s *Service) Sessions(ctx context.Context, id, instance, requester string) ([]Session, error) {
	recorded, err := s.sources.Repo().ReadEditingSessions(ctx, id, instance)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	m := s.peek(id, instance)
	out := make([]Session, 0, len(recorded))
	for _, cur := range recorded {
		seen, since := s.lastSeen(m, cur)
		out = append(out, Session{
			EditingSession: cur,
			Reachable:      s.heardWithin(since),
			LastSeen:       seen,
			Requester:      cur.ID == requester,
		})
	}
	return out, nil
}

// RefuseRemoval is the ErrEditingInProgress error for the sessions that
// block a removal (Session.Blocks), naming how many hold unsaved work and
// how many cannot be reached; nil when none blocks.
func RefuseRemoval(sessions []Session) error {
	blocking, unsaved, unreachable := 0, 0, 0
	for _, cur := range sessions {
		if !cur.Blocks() {
			continue
		}
		blocking++
		if !cur.Work.Clean() {
			unsaved++
		}
		if !cur.Reachable {
			unreachable++
		}
	}
	if blocking == 0 {
		return nil
	}
	return fmt.Errorf("%w: %d open (%d with unsaved work, %d not reachable)", ErrEditingInProgress, blocking, unsaved, unreachable)
}
