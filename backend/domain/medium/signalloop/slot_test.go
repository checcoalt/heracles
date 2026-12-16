package signalloop

import "testing"

// TestSlotSnapshot checks a new slot reads zero with no writes, and that each
// write replaces the value and advances the write count.
func TestSlotSnapshot(t *testing.T) {
	var s slot
	if value, seq := s.snapshot(); value != 0 || seq != 0 {
		t.Fatalf("new slot snapshot = (%v, %d), want (0, 0)", value, seq)
	}
	s.write(1.0)
	s.write(3.14159)
	if value, seq := s.snapshot(); value != 3.14159 || seq != 2 {
		t.Fatalf("snapshot after two writes = (%v, %d), want (3.14159, 2)", value, seq)
	}
}
