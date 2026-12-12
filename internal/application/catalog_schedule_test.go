package application

import (
	"context"
	"slices"
	"sync"
	"testing"
	"testing/synctest"
	"time"
)

func TestCatalogScheduleChecksBeforeDueUploadAndCoalescesRequests(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		requests := make(chan struct{}, 1)
		changed := make(chan struct{}, 1)
		start := time.Now()
		var calls []string
		var mu sync.Mutex
		record := func(call string) int {
			mu.Lock()
			defer mu.Unlock()
			calls = append(calls, call)
			return len(calls)
		}
		assertCalls := func(want ...string) {
			mu.Lock()
			defer mu.Unlock()
			if !slices.Equal(calls, want) {
				t.Fatalf("transfer order = %v, want %v", calls, want)
			}
		}
		go RunCatalogSchedule(ctx, 5*time.Minute, true, requests, changed, func(source string, next time.Time) time.Time {
			record(source)
			if source == "startup" || source == "interval" {
				if next.Sub(time.Now()) != 5*time.Minute {
					t.Errorf("next scheduled check = %v", next)
				}
			}
			return time.Time{}
		}, func() time.Time {
			count := record("upload")
			if time.Now().Equal(start) {
				return start.Add(5 * time.Minute)
			}
			// Requests arriving during transport are coalesced and run only after it.
			if count == 4 {
				for range 3 {
					select {
					case requests <- struct{}{}:
					default:
					}
				}
			}
			return time.Now().Add(time.Hour)
		})
		synctest.Wait()
		assertCalls("startup", "upload")
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		assertCalls("startup", "upload", "interval", "upload", "manual", "upload")
	})
}

func TestCatalogScheduleRetryKeepsThePeriodicDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		var calls []string
		finished := make(chan struct{})
		go func() {
			defer close(finished)
			RunCatalogSchedule(ctx, 5*time.Minute, true, nil, nil, func(source string, next time.Time) time.Time {
				calls = append(calls, source)
				if source == "startup" {
					return start.Add(CatalogAutomationRetryDelay)
				}
				if source == "retry" && !next.Equal(start.Add(5*time.Minute)) {
					t.Errorf("retry shifted the periodic deadline to %v", next)
				}
				return time.Time{}
			}, func() time.Time { return time.Now().Add(time.Hour) })
		}()
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		cancel()
		<-finished
		if !slices.Equal(calls, []string{"startup", "retry", "interval"}) {
			t.Fatalf("check sources = %v", calls)
		}
	})
}
