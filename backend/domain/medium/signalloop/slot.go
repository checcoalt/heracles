package signalloop

import "sync"

// slot holds one signal's latest value and the number of writes that produced
// it. It is safe for concurrent use.
type slot struct {
	mu    sync.RWMutex
	value float64
	seq   uint64
}

// write stores v as the signal's value and advances the write count.
func (s *slot) write(v float64) {
	s.mu.Lock()
	s.value = v
	s.seq++
	s.mu.Unlock()
}

// snapshot returns the latest value and the number of writes that produced
// it, read together.
func (s *slot) snapshot() (float64, uint64) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return s.value, s.seq
}
