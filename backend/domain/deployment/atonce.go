package deployment

import (
	"context"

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
// the first error. After an error, or once ctx ends, no other call begins and the
// context of the ones under way ends too; it returns when they have ended.
func atOnce(ctx context.Context, limit, n int, do func(ctx context.Context, i int) error) error {
	g, failed := errgroup.WithContext(ctx)
	g.SetLimit(limit)
	for i := range n {
		g.Go(func() error {
			if err := failed.Err(); err != nil {
				return err
			}
			return do(failed, i)
		})
	}
	return g.Wait()
}
