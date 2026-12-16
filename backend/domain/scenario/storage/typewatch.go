package storage

import (
	"fmt"
	"log/slog"
	"os"
	"path/filepath"
	"strings"

	"github.com/fsnotify/fsnotify"
)

// TypeChangedEvent reports that a node-type file changed on disk, in the
// shared library (ScenarioID "") or in a scenario's src/nodes/.
type TypeChangedEvent struct {
	TypeID     string
	ScenarioID string
}

// TypeWatcher publishes a TypeChangedEvent whenever a node type .yaml file
// is created or written in the shared library or a scenario's src/nodes/,
// following each relevant directory as it appears.
type TypeWatcher struct {
	w            *fsnotify.Watcher
	nodeTypesDir string
	scenariosDir string
	events       chan TypeChangedEvent
	logger       *slog.Logger
}

// NewTypeWatcher starts watching the libraries and scenarios immediately;
// bufferSize is the Events channel depth, at least one, beyond which events
// are dropped, and a nil logger discards the watcher's lines. It returns an error when a
// watch cannot be set up. Call Close when done.
func NewTypeWatcher(nodeTypesDir, customTypesDir, scenariosDir string, bufferSize int, logger *slog.Logger) (*TypeWatcher, error) {
	w, err := fsnotify.NewWatcher()
	if err != nil {
		return nil, fmt.Errorf("type watcher: %w", err)
	}
	if logger == nil {
		logger = slog.New(slog.DiscardHandler)
	}
	tw := &TypeWatcher{
		w:            w,
		nodeTypesDir: nodeTypesDir,
		scenariosDir: scenariosDir,
		events:       make(chan TypeChangedEvent, max(bufferSize, 1)),
		logger:       logger,
	}
	if err := tw.watchAll(customTypesDir); err != nil {
		_ = w.Close()
		return nil, err
	}
	go tw.run()
	return tw, nil
}

// Events streams a TypeChangedEvent for every relevant filesystem change.
// Closed once the watcher itself closes.
func (tw *TypeWatcher) Events() <-chan TypeChangedEvent {
	return tw.events
}

// Close stops watching and releases the underlying OS resources.
func (tw *TypeWatcher) Close() error {
	return tw.w.Close()
}

// watchAll watches the catalog and its category subfolders, the custom
// directory, the scenarios root, and each scenario's src/ and src/nodes/.
func (tw *TypeWatcher) watchAll(customTypesDir string) error {
	if err := tw.addIfExists(tw.nodeTypesDir); err != nil {
		return err
	}
	if entries, err := os.ReadDir(tw.nodeTypesDir); err == nil {
		for _, e := range entries {
			if e.IsDir() {
				if err := tw.addIfExists(filepath.Join(tw.nodeTypesDir, e.Name())); err != nil {
					return err
				}
			}
		}
	}
	if err := tw.addIfExists(customTypesDir); err != nil {
		return err
	}
	// The scenarios root and each existing scenario's src/ and src/nodes/.
	if err := tw.addIfExists(tw.scenariosDir); err != nil {
		return err
	}
	entries, err := os.ReadDir(tw.scenariosDir)
	if err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("type watcher: read scenarios dir: %w", err)
	}
	for _, e := range entries {
		if !e.IsDir() {
			continue
		}
		srcDir := filepath.Join(tw.scenariosDir, e.Name(), srcRel)
		if err := tw.addIfExists(srcDir); err != nil {
			return err
		}
		if err := tw.addIfExists(filepath.Join(srcDir, nodesRel)); err != nil {
			return err
		}
	}
	return nil
}

// addIfExists adds a watch on dir, doing nothing if dir does not exist.
func (tw *TypeWatcher) addIfExists(dir string) error {
	if _, err := os.Stat(dir); err != nil {
		if os.IsNotExist(err) {
			return nil
		}
		return fmt.Errorf("type watcher: stat %q: %w", dir, err)
	}
	if err := tw.w.Add(dir); err != nil {
		return fmt.Errorf("type watcher: watch %q: %w", dir, err)
	}
	return nil
}

// run translates raw filesystem events into TypeChangedEvents until the
// underlying watcher closes.
func (tw *TypeWatcher) run() {
	defer close(tw.events)
	for {
		select {
		case ev, ok := <-tw.w.Events:
			if !ok {
				return
			}
			tw.handle(ev)
		case err, ok := <-tw.w.Errors:
			if !ok {
				return
			}
			tw.logger.Warn("type watcher error", "scenarios", tw.scenariosDir, "error", err)
		}
	}
}

// handle follows a newly created directory and publishes a created or
// written file.
func (tw *TypeWatcher) handle(ev fsnotify.Event) {
	if ev.Has(fsnotify.Create) {
		if info, err := os.Stat(ev.Name); err == nil && info.IsDir() {
			tw.follow(ev.Name)
			return
		}
	}
	if !ev.Has(fsnotify.Create) && !ev.Has(fsnotify.Write) {
		return
	}
	tw.publish(ev.Name)
}

// follow watches dir and the type-holding directories already beneath it
// and publishes the files they hold; a failed watch is logged and skipped.
func (tw *TypeWatcher) follow(dir string) {
	for _, d := range []string{dir, filepath.Join(dir, nodesRel), filepath.Join(dir, srcRel), filepath.Join(dir, localNodesRel)} {
		if !tw.typeDir(d) {
			continue
		}
		if err := tw.addIfExists(d); err != nil {
			tw.logger.Warn("type watcher: cannot follow directory", "dir", d, "error", err)
			continue
		}
		entries, err := os.ReadDir(d)
		if err != nil {
			continue
		}
		for _, e := range entries {
			if !e.IsDir() {
				tw.publish(filepath.Join(d, e.Name()))
			}
		}
	}
}

// typeDir reports whether dir holds node types or leads to a directory that
// does: a category of the shared library, or a scenario, its src/ and its
// src/nodes/; never a scenario's var/, dist/ or a dot-directory.
func (tw *TypeWatcher) typeDir(dir string) bool {
	rel, err := filepath.Rel(tw.scenariosDir, dir)
	if err != nil || rel == "." || strings.HasPrefix(rel, "..") {
		return filepath.Dir(dir) == tw.nodeTypesDir
	}
	parts := strings.Split(rel, string(filepath.Separator))
	switch {
	case !isScenarioDir(parts[0]):
		return false
	case len(parts) == 1:
		return true
	case len(parts) == 2:
		return parts[1] == srcRel
	case len(parts) == 3:
		return parts[1] == srcRel && parts[2] == nodesRel
	}
	return false
}

// publish emits a TypeChangedEvent for path when it is a node type file in
// one of the watched libraries, and does nothing otherwise.
func (tw *TypeWatcher) publish(path string) {
	if filepath.Ext(path) != ".yaml" || !tw.isNodeTypeFile(path) {
		return
	}
	typeID := strings.TrimSuffix(filepath.Base(path), ".yaml")
	event := TypeChangedEvent{TypeID: typeID, ScenarioID: tw.scenarioIDFor(path)}
	// A slow consumer never blocks the watcher: the event is dropped.
	select {
	case tw.events <- event:
	default:
		tw.logger.Debug("type watcher: event dropped", "type", event.TypeID, "scenario", event.ScenarioID)
	}
}

// isNodeTypeFile reports whether path can hold a node type: anywhere in a
// library directory, but only <id>/src/nodes/ under the scenarios root.
func (tw *TypeWatcher) isNodeTypeFile(path string) bool {
	rel, err := filepath.Rel(tw.scenariosDir, filepath.Dir(path))
	if err != nil || strings.HasPrefix(rel, "..") {
		// Outside the scenarios root: a shared-library directory.
		return true
	}
	parts := strings.Split(rel, string(filepath.Separator))
	return len(parts) == 3 && isScenarioDir(parts[0]) && parts[1] == srcRel && parts[2] == nodesRel
}

// isScenarioDir reports whether name, a direct child of the scenarios root,
// can be a scenario: a dot-directory (an import's staging) never is.
func isScenarioDir(name string) bool {
	return !strings.HasPrefix(name, ".")
}

// scenarioIDFor returns the scenario path falls under, or "" for the shared
// library.
func (tw *TypeWatcher) scenarioIDFor(path string) string {
	rel, err := filepath.Rel(tw.scenariosDir, path)
	if err != nil || strings.HasPrefix(rel, "..") {
		return ""
	}
	id, _, _ := strings.Cut(rel, string(filepath.Separator))
	return id
}
