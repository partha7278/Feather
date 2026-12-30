package source

import (
	"context"
	"sync/atomic"

	"golang.org/x/sync/errgroup"
)

// DeleteChunks splits total records into chunks of chunkSize and calls del for
// each, with at most parallel calls in flight. It returns the sum of what the
// calls reported deleted, alongside the first error.
//
// Most of a chunk's time goes on waiting for the server to read records and
// index pages from disk, so a few in flight finish much sooner than one.
//
// The count is returned with the error on purpose: chunks that succeeded
// really are deleted, and the caller has to record that or the catalogue will
// disagree with the source database. For the same reason a failure does not
// cancel the other chunks in flight — a delete cut off halfway may have removed
// records nobody counted. No new chunk starts after a failure.
func DeleteChunks(ctx context.Context, total, chunkSize, parallel int,
	del func(ctx context.Context, start, end int) (int64, error)) (int64, error) {

	if chunkSize <= 0 {
		chunkSize = 5000
	}

	var (
		group   errgroup.Group // not WithContext: see above
		deleted atomic.Int64
		failed  atomic.Bool
	)
	group.SetLimit(max(parallel, 1))

	for start := 0; start < total; start += chunkSize {
		end := min(start+chunkSize, total)

		// Go blocks while every slot is busy, so by the time this chunk gets one
		// an earlier chunk may have failed or the run may have been stopped.
		group.Go(func() error {
			if failed.Load() {
				return nil
			}
			if err := ctx.Err(); err != nil {
				return err
			}
			n, err := del(ctx, start, end)
			deleted.Add(n)
			if err != nil {
				failed.Store(true)
			}
			return err
		})
	}

	err := group.Wait()
	return deleted.Load(), err
}
