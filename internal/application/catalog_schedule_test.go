package application

import (
	"context"
	"slices"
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
		go RunCatalogSchedule(ctx, 5*time.Minute, true, requests, changed, func(source string, next time.Time) time.Time {
			calls = append(calls, source)
			if source == "startup" || source == "interval" {
				if next.Sub(time.Now()) != 5*time.Minute {
					t.Errorf("next scheduled check = %v", next)
				}
			}
			return time.Time{}
		}, func() time.Time {
			calls = append(calls, "upload")
			if time.Now().Equal(start) {
				return start.Add(5 * time.Minute)
			}
			// Requests arriving during transport are coalesced and run only after it.
			if len(calls) == 4 {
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
		if !slices.Equal(calls, []string{"startup", "upload"}) {
			t.Fatalf("startup order = %v", calls)
		}
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if !slices.Equal(calls, []string{"startup", "upload", "interval", "upload", "manual", "upload"}) {
			t.Fatalf("transfer order = %v", calls)
		}
	})
}

func TestCatalogScheduleRetryKeepsThePeriodicDeadline(t *testing.T) {
	synctest.Test(t, func(t *testing.T) {
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		start := time.Now()
		var calls []string
		go RunCatalogSchedule(ctx, 5*time.Minute, true, nil, nil, func(source string, next time.Time) time.Time {
			calls = append(calls, source)
			if source == "startup" {
				return start.Add(CatalogAutomationRetryDelay)
			}
			if source == "retry" && !next.Equal(start.Add(5*time.Minute)) {
				t.Errorf("retry shifted the periodic deadline to %v", next)
			}
			return time.Time{}
		}, func() time.Time { return time.Now().Add(time.Hour) })
		time.Sleep(5 * time.Minute)
		synctest.Wait()
		if !slices.Equal(calls, []string{"startup", "retry", "interval"}) {
			t.Fatalf("check sources = %v", calls)
		}
	})
}
