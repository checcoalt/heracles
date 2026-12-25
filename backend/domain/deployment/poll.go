package deployment

import (
	"context"
	"errors"
	"time"
)

// errTimedOut is what poll ends with when its time is over.
var errTimedOut = errors.New("timed out")

// poll calls check every interval, the first time at once, until it is done or
// fails, and returns its failure. After timeout it returns errTimedOut, and when
// ctx ends ctx's error; the context check gets ends with either.
func poll(ctx context.Context, timeout, interval time.Duration, check func(ctx context.Context) (done bool, err error)) error {
	limited, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	ticker := time.NewTicker(interval)
	defer ticker.Stop()
	for {
		done, err := check(limited)
		if done || err != nil && limited.Err() == nil {
			return err
		}
		select {
		case <-limited.Done():
			if err := ctx.Err(); err != nil {
				return err
			}
			return errTimedOut
		case <-ticker.C:
		}
	}
}
