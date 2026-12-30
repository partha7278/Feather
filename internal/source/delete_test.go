package source

import (
	"context"
	"errors"
	"sync"
	"sync/atomic"
	"testing"
	"testing/synctest"
	"time"
)

func TestDeleteChunksCoversEveryRecordOnceWithinTheLimit(t *testing.T) {
	for _, parallel := range []int{0, 1, 4, 8} {
		synctest.Test(t, func(t *testing.T) {
			const total = 1_003
			var (
				mu             sync.Mutex
				seen           [total]int
				inFlight, peak int
			)
			deleted, err := DeleteChunks(t.Context(), total, 10, parallel, func(_ context.Context, start, end int) (int64, error) {
				mu.Lock()
				inFlight++
				peak = max(peak, inFlight)
				for i := start; i < end; i++ {
					seen[i]++
				}
				mu.Unlock()
				time.Sleep(time.Millisecond)
				mu.Lock()
				inFlight--
				mu.Unlock()
				return int64(end - start), nil
			})
			if err != nil || deleted != total {
				t.Fatalf("parallel %d: DeleteChunks = %d, %v, want %d", parallel, deleted, err, total)
			}
			for i, n := range seen {
				if n != 1 {
					t.Fatalf("parallel %d: record %d was offered %d times", parallel, i, n)
				}
			}
			if want := max(parallel, 1); peak != want {
				t.Errorf("parallel %d: %d chunks in flight at most, want %d", parallel, peak, want)
			}
		})
	}
}

func TestDeleteChunksCountsWhatSucceededAndStopsAfterAFailure(t *testing.T) {
	boom := errors.New("boom")
	var calls atomic.Int64
	deleted, err := DeleteChunks(t.Context(), 1_000, 10, 1, func(_ context.Context, start, _ int) (int64, error) {
		calls.Add(1)
		if start == 50 {
			return 0, boom
		}
		return 10, nil
	})
	if !errors.Is(err, boom) || deleted != 50 {
		t.Errorf("DeleteChunks = %d, %v, want 50 and the failure", deleted, err)
	}
	if calls.Load() != 6 {
		t.Errorf("%d chunks started, want none after the sixth failed", calls.Load())
	}
}

func TestDeleteChunksStartsNothingOnceStopped(t *testing.T) {
	ctx, cancel := context.WithCancel(t.Context())
	cancel()
	deleted, err := DeleteChunks(ctx, 100, 10, 4, func(context.Context, int, int) (int64, error) {
		t.Error("a chunk started after the run was stopped")
		return 0, nil
	})
	if !errors.Is(err, context.Canceled) || deleted != 0 {
		t.Errorf("DeleteChunks = %d, %v, want 0 and context.Canceled", deleted, err)
	}
}
