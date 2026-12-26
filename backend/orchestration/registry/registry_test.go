package registry

import (
	"slices"
	"strconv"
	"sync"
	"testing"
)

// newEntry returns a running scenario.
func newEntry() *RunningScenario {
	return &RunningScenario{Done: make(chan struct{})}
}

// TestAdd checks Add accepts a fresh id, rejects a duplicate while keeping the
// first entry, and accepts the id again once it is removed.
func TestAdd(t *testing.T) {
	r := New()
	first := newEntry()

	if !r.Add("a", first) {
		t.Fatal("Add of a fresh id = false, want true")
	}
	if r.Add("a", newEntry()) {
		t.Fatal("Add of a running id = true, want false")
	}
	if got := r.Get("a"); got != first {
		t.Fatalf("Get after a rejected Add = %+v, want the first entry", got)
	}
	r.Remove("a")
	again := newEntry()
	if !r.Add("a", again) || r.Get("a") != again {
		t.Fatal("Add after Remove did not register the new entry")
	}
}

// TestLookup checks Get and IsRunning agree on present and absent ids.
func TestLookup(t *testing.T) {
	r := New()
	entry := newEntry()
	r.Add("a", entry)

	tests := []struct {
		name    string
		id      string
		want    *RunningScenario
		running bool
	}{
		{name: "registered id is found", id: "a", want: entry, running: true},
		{name: "unknown id is absent", id: "missing", want: nil, running: false},
		{name: "empty id is absent", id: "", want: nil, running: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := r.Get(tt.id); got != tt.want {
				t.Errorf("Get(%q) = %v, want %v", tt.id, got, tt.want)
			}
			if got := r.IsRunning(tt.id); got != tt.running {
				t.Errorf("IsRunning(%q) = %v, want %v", tt.id, got, tt.running)
			}
		})
	}
}

// TestRemove checks Remove deletes only its id and is a no-op for an id that
// is not running.
func TestRemove(t *testing.T) {
	a, b := newEntry(), newEntry()
	tests := []struct {
		name   string
		remove string
		want   []*RunningScenario
	}{
		{name: "running id is removed", remove: "a", want: []*RunningScenario{b}},
		{name: "unknown id leaves the others", remove: "missing", want: []*RunningScenario{a, b}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			r := New()
			r.Add("a", a)
			r.Add("b", b)
			r.Remove(tt.remove)
			if got := r.Entries(); !slices.Equal(got, tt.want) {
				t.Fatalf("Entries() after Remove(%q) = %v, want %v", tt.remove, got, tt.want)
			}
			if r.IsRunning(tt.remove) {
				t.Fatalf("IsRunning(%q) after Remove = true, want false", tt.remove)
			}
		})
	}
}

// TestEntries checks Entries returns the registered entries themselves,
// sorted by id whatever the order they were added in, and nil for an empty
// registry.
func TestEntries(t *testing.T) {
	r := New()
	if entries := r.Entries(); entries != nil {
		t.Fatalf("Entries() on an empty registry = %#v, want nil", entries)
	}
	a, b, c := newEntry(), newEntry(), newEntry()
	r.Add("c", c)
	r.Add("a", a)
	r.Add("b", b)
	if got, want := r.Entries(), []*RunningScenario{a, b, c}; !slices.Equal(got, want) {
		t.Fatalf("Entries() = %v, want %v", got, want)
	}
}

// TestConcurrentUse checks concurrent adds, lookups and removes leave the
// registry empty and race-free (run with -race).
func TestConcurrentUse(t *testing.T) {
	r := New()
	var wg sync.WaitGroup
	for i := range 50 {
		id := "s" + strconv.Itoa(i)
		wg.Go(func() {
			if !r.Add(id, newEntry()) {
				t.Errorf("Add(%q) = false, want true", id)
			}
			if !r.IsRunning(id) {
				t.Errorf("IsRunning(%q) = false after Add", id)
			}
			_ = r.Entries()
			r.Remove(id)
		})
	}
	wg.Wait()
	if entries := r.Entries(); len(entries) != 0 {
		t.Fatalf("Entries() after every Remove = %v, want none", entries)
	}
}
