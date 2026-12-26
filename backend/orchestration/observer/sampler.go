package observer

import (
	"encoding/json"
	"errors"
	"fmt"
	"sync"
	"time"
)

// Layout of the signals stream inside a run: signals-N.jsonl at its root.
const (
	signalsStream = "signals"
	jsonlExt      = ".jsonl"
)

// SignalSample is one signal's value in a line of the signals stream.
type SignalSample struct {
	// Value is the signal's value on the field bus.
	Value float64 `json:"value"`
	// Seq is the number of writes that produced the value, 0 for a signal never written.
	Seq uint64 `json:"seq"`
}

// sampleLine is one line of the signals stream: the tick's instant on the
// wall clock and on CLOCK_MONOTONIC, and the samples keyed by signal id.
type sampleLine struct {
	Time      time.Time               `json:"time"`
	Monotonic time.Duration           `json:"monotonic_ns"`
	Values    map[string]SignalSample `json:"values"`
}

// Sampler writes the signals stream of a run, one line per tick, until Stop,
// the run's budget running out, or a clock, encode or write error.
type Sampler struct {
	stop chan struct{}
	done chan struct{}
	once sync.Once
}

// encodeSample encodes one line of the signals stream, with at in UTC.
func encodeSample(at time.Time, monotonic time.Duration, values map[string]SignalSample) ([]byte, error) {
	line, err := json.Marshal(sampleLine{Time: at.UTC(), Monotonic: monotonic, Values: values})
	if err != nil {
		return nil, err
	}
	return append(line, '\n'), nil
}

// StartSignalSampler writes one line of the signals stream every interval:
// now reads the wall clock and CLOCK_MONOTONIC at one moment, sample returns
// the signals' values. warn reports a stream that broke off; running out of
// budget ends it quietly.
func (r *Run) StartSignalSampler(interval time.Duration, now func() (time.Time, time.Duration, error), sample func() map[string]SignalSample, warn func(string)) *Sampler {
	s := &Sampler{stop: make(chan struct{}), done: make(chan struct{})}
	w := r.newChunkWriter(".", signalsStream, jsonlExt, nil)
	go func() {
		defer close(s.done)
		defer func() {
			if err := w.close(); err != nil {
				warn(err.Error())
			}
		}()
		ticker := time.NewTicker(interval)
		defer ticker.Stop()
		for {
			select {
			case <-s.stop:
				return
			case <-ticker.C:
			}
			if err := writeSample(w, now, sample); err != nil {
				if !errors.Is(err, ErrTruncated) {
					warn(err.Error())
				}
				return
			}
		}
	}()
	return s
}

// writeSample reads the clocks and the samples and writes them as one line
// to w.
func writeSample(w *chunkWriter, now func() (time.Time, time.Duration, error), sample func() map[string]SignalSample) error {
	at, monotonic, err := now()
	if err != nil {
		return fmt.Errorf("observer: %s clock: %w", signalsStream, err)
	}
	line, err := encodeSample(at, monotonic, sample())
	if err != nil {
		return fmt.Errorf("observer: encode %s sample: %w", signalsStream, err)
	}
	if err := w.write(line); err != nil {
		return fmt.Errorf("observer: %s stopped: %w", signalsStream, err)
	}
	return nil
}

// Stop ends the sampler and waits for its stream to close. Safe to call
// more than once.
func (s *Sampler) Stop() {
	s.once.Do(func() { close(s.stop) })
	<-s.done
}
