package signalloop

import (
	"slices"
	"testing"
)

// TestRegistryLookup checks an added signal resolves to the slot add
// returned, and an unknown one does not resolve.
func TestRegistryLookup(t *testing.T) {
	reg := newRegistry()
	added := reg.add("a")

	if got, ok := reg.lookup("a"); !ok || got != added {
		t.Fatalf("lookup(a) = (%p, %v), want (%p, true)", got, ok, added)
	}
	if _, ok := reg.lookup("missing"); ok {
		t.Fatal("lookup(missing) found a slot")
	}
}

// TestRegistryAddAgainReplacesTheSlot checks adding an ID twice leaves it
// bound to a new, zero slot.
func TestRegistryAddAgainReplacesTheSlot(t *testing.T) {
	reg := newRegistry()
	reg.add("a").write(5)
	second := reg.add("a")

	got, _ := reg.lookup("a")
	if value, seq := got.snapshot(); got != second || value != 0 || seq != 0 {
		t.Fatalf("lookup(a) after a second add = %p (%v, %d), want the new zero slot %p", got, value, seq, second)
	}
}

// TestRegistryIDsSorted checks ids returns every ID in sorted order, whatever
// the order they were added in, and none for an empty registry.
func TestRegistryIDsSorted(t *testing.T) {
	reg := newRegistry()
	if got := reg.ids(); len(got) != 0 {
		t.Fatalf("ids of an empty registry = %v, want none", got)
	}
	for _, id := range []string{"c", "a", "b"} {
		reg.add(id)
	}
	if got := reg.ids(); !slices.Equal(got, []string{"a", "b", "c"}) {
		t.Fatalf("ids = %v, want [a b c]", got)
	}
}
