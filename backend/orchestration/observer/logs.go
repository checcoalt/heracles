package observer

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"io"
	"sync"

	"heracles/backend/logging"
)

// Layout of the container logs inside a run: logs/<node>/<node>-N.log.
const (
	logsDir = "logs"
	logExt  = ".log"
)

// LogOpener opens the followed log stream of one container.
type LogOpener func(ctx context.Context, containerID string) (io.ReadCloser, error)

// LogFollowers copies the log of every followed node's container into the
// run until the container stops or Stop is called. Following the same
// container again (a restart keeps its log) resumes after the bytes already
// written; a new container (a node that was reset) starts from its first byte.
type LogFollowers struct {
	run  *Run
	open LogOpener
	warn func(string)

	ctx    context.Context
	cancel context.CancelFunc
	wg     sync.WaitGroup

	// following serialises Follow calls.
	following sync.Mutex
	// mu guards nodes and every follow's written.
	mu    sync.Mutex
	nodes map[string]*follow
}

// follow is one node's current log follower and how far it got.
type follow struct {
	container string
	// written counts the bytes of the container's log copied into the run.
	written int64
	cancel  context.CancelFunc
	done    chan struct{}
}

// NewLogFollowers returns followers writing into run through open, until
// ctx ends or Stop; ctx carries the logger. warn reports a log that could
// not be opened or written.
func NewLogFollowers(ctx context.Context, run *Run, open LogOpener, warn func(string)) *LogFollowers {
	ctx, cancel := context.WithCancel(ctx)
	return &LogFollowers{run: run, open: open, warn: warn, ctx: ctx, cancel: cancel, nodes: map[string]*follow{}}
}

// Follow starts copying node's log from containerID, ending any follower
// the node had first. Following the container already followed resumes
// after the bytes it wrote.
func (l *LogFollowers) Follow(node, containerID string) {
	// Two concurrent calls could each replace the same previous follower
	l.following.Lock()
	defer l.following.Unlock()

	// End the previous follower first, so the count it leaves is final
	l.mu.Lock()
	prev := l.nodes[node]
	l.mu.Unlock()
	var skip int64
	if prev != nil {
		prev.cancel()
		<-prev.done
		if prev.container == containerID {
			skip = prev.written
		}
	}

	ctx, cancel := context.WithCancel(l.ctx)
	f := &follow{container: containerID, written: skip, cancel: cancel, done: make(chan struct{})}
	l.mu.Lock()
	l.nodes[node] = f
	l.mu.Unlock()
	l.wg.Add(1)
	go func() {
		defer l.wg.Done()
		defer close(f.done)
		defer cancel()
		l.copyLog(ctx, node, f, skip)
	}()
}

// Drain waits, until ctx ends, for node's follower to have copied the whole log of a
// container that has stopped, and returns whether it has.
func (l *LogFollowers) Drain(ctx context.Context, node string) bool {
	l.mu.Lock()
	f := l.nodes[node]
	l.mu.Unlock()
	if f == nil {
		return true
	}
	select {
	case <-f.done:
		return true
	case <-ctx.Done():
		return false
	}
}

// copyLog copies the follower's container log into logs/<node>/, after its
// first skip bytes, until the stream ends, fails or the budget runs out.
func (l *LogFollowers) copyLog(ctx context.Context, node string, f *follow, skip int64) {
	rc, err := l.open(ctx, f.container)
	if err != nil {
		if ctx.Err() == nil {
			l.warn(fmt.Sprintf("observer: cannot follow the log of %s: %v", node, err))
		}
		return
	}
	defer func() { _ = rc.Close() }()
	if _, err := io.CopyN(io.Discard, rc, skip); err != nil {
		return
	}
	logging.Trace(ctx, nil, "observer following log", "node", node, "container", f.container, "skip_bytes", skip)
	w := l.run.newChunkWriter(logsDir+"/"+node, node, logExt, nil)
	defer func() {
		if err := w.close(); err != nil {
			l.warn(err.Error())
		}
	}()
	// Lines are written whole up to the reader's buffer; a longer one goes
	// in pieces, so a guest writing without newlines never grows memory
	r := bufio.NewReader(rc)
	for {
		piece, readErr := r.ReadSlice('\n')
		if len(piece) > 0 {
			if err := w.write(piece); err != nil {
				if !errors.Is(err, ErrTruncated) {
					l.warn(fmt.Sprintf("observer: log of %s stopped: %v", node, err))
				}
				return
			}
			l.mu.Lock()
			f.written += int64(len(piece))
			l.mu.Unlock()
		}
		if readErr != nil && !errors.Is(readErr, bufio.ErrBufferFull) {
			return
		}
	}
}

// Stop ends every follower and waits for their logs to close.
func (l *LogFollowers) Stop() {
	l.cancel()
	l.wg.Wait()
}
