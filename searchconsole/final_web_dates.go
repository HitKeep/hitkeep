package searchconsole

import (
	"sync"
	"time"
)

var loadPacific = sync.OnceValues(func() (*time.Location, error) {
	return time.LoadLocation("America/Los_Angeles")
})

// FinalWebDates returns the inclusive fetch window as UTC calendar labels.
// The dates follow Pacific time. Callers apply any shorter site retention.
func FinalWebDates(now time.Time, scope string) (time.Time, time.Time, error) {
	pacific, err := loadPacific()
	if err != nil {
		return time.Time{}, time.Time{}, err
	}
	// Convert the calendar label before doing arithmetic, even across DST.
	year, month, day := now.In(pacific).Date()
	latest := time.Date(year, month, day-3, 0, 0, 0, 0, time.UTC)
	// Google retains 16 months. Clamp the day before constructing the
	// label so October 31 maps to June 30 instead of rolling into July.
	firstMonth := month - 16
	lastDay := time.Date(year, firstMonth+1, 0, 0, 0, 0, 0, time.UTC).Day()
	earliest := time.Date(year, firstMonth, min(day, lastDay), 0, 0, 0, 0, time.UTC)
	if scope == ScopeGenerativeAI {
		floor := time.Date(2026, 5, 18, 0, 0, 0, 0, time.UTC)
		if earliest.Before(floor) {
			earliest = floor
		}
	}
	return earliest, latest, nil
}
