package anomaly

import (
	"testing"
	"time"
)

func TestEvaluate(t *testing.T) {
	end := time.Date(2026, 11, 28, 8, 0, 0, 0, time.UTC)
	for _, tc := range []struct {
		observed, historical, weeks int
		want                        string
	}{{60, 30, 2, "spike"}, {25, 60, 4, "drop"}, {0, 60, 4, "outage"}, {55, 50, 3, "normal"}, {60, 20, 1, "insufficient_baseline"}} {
		counts := map[time.Time]int64{end: 9999, end.Add(-time.Hour): int64(tc.observed)}
		for i := 1; i <= tc.weeks; i++ {
			counts[end.AddDate(0, 0, -7*i).Add(-time.Hour)] = int64(tc.historical)
		}
		got := Evaluate(counts, end.AddDate(0, 0, -7*tc.weeks).Add(-3*time.Hour), end.Add(time.Minute), 3)
		if got.Status != tc.want {
			t.Errorf("%+v: %+v", tc, got)
		}
	}
}
