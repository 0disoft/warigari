package storage

import (
	"context"
	"sync"
)

const restoreProbeWorkers = 4

// Each probe owns its result slots. Callers aggregate after all workers stop.
func runProbeBatch(ctx context.Context, count int, check func(int)) {
	if count <= 1 {
		if count == 1 && ctx.Err() == nil {
			check(0)
		}
		return
	}
	jobs := make(chan int, count)
	for i := range count {
		jobs <- i
	}
	close(jobs)
	var workers sync.WaitGroup
	for range min(restoreProbeWorkers, count) {
		workers.Go(func() {
			for i := range jobs {
				if ctx.Err() != nil {
					return
				}
				check(i)
			}
		})
	}
	workers.Wait()
}
