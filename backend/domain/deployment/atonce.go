package deployment

import (
	"context"
	"sync"

	"golang.org/x/sync/errgroup"
)

const (
	// nodesAtOnce is how many containers a deploy starts together.
	nodesAtOnce = 8
	// imagesAtOnce is how many images are built, or pulled, together: a build
	// may compile, which takes the CPUs and memory of several nodes.
	imagesAtOnce = 2
)

// atOnce calls do for each index below n, at most limit together, and returns
// the first error. After an error, or once ctx ends, no other call begins; it
// returns when every call that began has ended.
func atOnce(ctx context.Context, limit, n int, do func(i int) error) error {
	g, failed := errgroup.WithContext(ctx)
	g.SetLimit(limit)
	for i := range n {
		g.Go(func() error {
			if err := failed.Err(); err != nil {
				return err
			}
			return do(i)
		})
	}
	return g.Wait()
}

// oneAtATime returns report made safe for calls from several goroutines; nil
// reports nothing.
func oneAtATime(report func(string)) func(string) {
	var mu sync.Mutex
	return func(msg string) {
		if report != nil {
			mu.Lock()
			defer mu.Unlock()
			report(msg)
		}
	}
}
