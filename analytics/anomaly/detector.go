// Package anomaly compares completed UTC hours with the same hours in earlier weeks.
package anomaly

import (
	"slices"
	"time"
)

type Result struct {
	Status      string    `json:"status"`
	Observed    int64     `json:"observed"`
	Expected    float64   `json:"expected"`
	Start       time.Time `json:"window_start"`
	End         time.Time `json:"window_end"`
	Driver      string    `json:"driver,omitempty"`
	DriverDelta int64     `json:"driver_delta,omitempty"`
	Weeks       int       `json:"-"`
}

// Evaluate interprets missing buckets after the first retained bucket as zero.
func Evaluate(counts map[time.Time]int64, first, now time.Time, hours int) Result {
	end := now.UTC().Truncate(time.Hour)
	window := func(n int) Result {
		start := end.Add(-time.Duration(n) * time.Hour)
		sum := func(start time.Time) int64 {
			var total int64
			for i := range n {
				total += counts[start.Add(time.Duration(i)*time.Hour)]
			}
			return total
		}
		r := Result{Status: "insufficient_baseline", Start: start, End: end, Observed: sum(start)}
		var weeks []int64
		for i := 1; i <= 4; i++ {
			then := start.AddDate(0, 0, -7*i)
			if first.IsZero() || then.Before(first) {
				break
			}
			weeks = append(weeks, sum(then))
		}
		if len(weeks) < 2 {
			return r
		}
		r.Weeks = len(weeks)
		slices.Sort(weeks)
		r.Expected = float64(weeks[(len(weeks)-1)/2]+weeks[len(weeks)/2]) / 2
		r.Status = "normal"
		return r
	}
	r := window(hours)
	// A quiet period may take more than two hours to reach 20 expected hits.
	for n := 2; n <= max(2, hours); n++ {
		outage := window(n)
		if outage.Observed != 0 || outage.Status != "normal" {
			break
		}
		if outage.Expected >= 20 {
			outage.Status = "outage"
			return outage
		}
	}
	if r.Status == "normal" {
		switch {
		case r.Observed >= 50 && float64(r.Observed) >= r.Expected*2:
			r.Status = "spike"
		case r.Expected >= 50 && float64(r.Observed) <= r.Expected/2:
			r.Status = "drop"
		}
	}
	return r
}
func (r Result) Notable() bool {
	return r.Status == "spike" || r.Status == "drop" || r.Status == "outage"
}
