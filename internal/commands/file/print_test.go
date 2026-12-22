package file

import "testing"

// The files in archives that were not opened are not known, so there is no total.
func TestOutOfCreditsWithArchivesHasNoTotal(t *testing.T) {
	report := &scanReport{folder: true, archives: true, outOfCredits: true, cleanCount: 7, notSent: 4}
	status := outOfCreditsStatus(report, 7, "scanned")
	if want := "7 files were scanned, and the rest were not."; status != want {
		t.Errorf("got %q, want %q", status, want)
	}
	report.archives = false
	if status, want := outOfCreditsStatus(report, 7, "scanned"), "7 of 11 files were scanned."; status != want {
		t.Errorf("got %q, want %q", status, want)
	}
}
