package application

import (
	"testing"
	"time"
)

func TestCatalogUploadQuietPeriodRestartsForNewRevision(t *testing.T) {
	now := time.Now()
	var schedule CatalogUploadSchedule
	if schedule.ready("first", now) || schedule.ready("first", now.Add(30*time.Second)) {
		t.Fatal("first revision uploaded before its delay")
	}
	edited := now.Add(45 * time.Second)
	if schedule.ready("second", edited) || schedule.ready("second", now.Add(catalogUploadQuietPeriod)) {
		t.Fatal("editing did not restart the quiet period")
	}
	if !schedule.ready("second", edited.Add(catalogUploadQuietPeriod)) {
		t.Fatal("the stable revision did not become eligible")
	}
	schedule.due = time.Time{}
	if schedule.ready("second", edited.Add(2*catalogUploadQuietPeriod)) {
		t.Fatal("a completed or conflicted revision was retried without a change")
	}
}
