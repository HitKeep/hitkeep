package opportunities

import (
	"fmt"
	"strings"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

func safeJSON(value any) (string, error) {
	raw, err := json.Marshal(value)
	if err != nil {
		return "", err
	}
	return string(raw), nil
}

func stableOpportunityID(siteID uuid.UUID, key string) uuid.UUID {
	return uuid.NewSHA1(siteID, []byte("hitkeep:opportunity:"+key))
}

func confidence(high bool) string {
	if high {
		return "high"
	}
	return "medium"
}

func topMetricName(items []api.MetricStat, fallback string) string {
	for _, item := range items {
		if strings.TrimSpace(item.Name) != "" {
			return item.Name
		}
	}
	return fallback
}

// Keep the usual precision unless rounding would hide a nonzero rate or
// make a qualifying gap look like equality with the search scenario.
func formatSearchCTR(value float64) string {
	if value > 0 && value < 0.0005 {
		return "<0.1%"
	}
	for digits := 1; digits <= 4; digits++ {
		rate := fmt.Sprintf("%.*f%%", digits, value*100)
		if value >= searchScenarioCTR || rate != fmt.Sprintf("%.*f%%", digits, searchScenarioCTR*100) {
			return rate
		}
	}
	return fmt.Sprintf("<%.0f%%", searchScenarioCTR*100)
}

func clampScore(score int) int {
	if score < 1 {
		return 1
	}
	if score > 99 {
		return 99
	}
	return score
}

func minInt64(a, b int64) int64 {
	if a < b {
		return a
	}
	return b
}

func maxInt64(a, b int64) int64 {
	if a > b {
		return a
	}
	return b
}

func copyOpportunityMap(value map[string]any) map[string]any {
	if value == nil {
		return nil
	}
	out := make(map[string]any, len(value))
	for key, item := range value {
		out[key] = copyOpportunityValue(item)
	}
	return out
}

func copyOpportunityValue(value any) any {
	switch typed := value.(type) {
	case map[string]any:
		return copyOpportunityMap(typed)
	case []any:
		out := make([]any, len(typed))
		for i, item := range typed {
			out[i] = copyOpportunityValue(item)
		}
		return out
	case []string:
		return append([]string(nil), typed...)
	case []int:
		return append([]int(nil), typed...)
	case []float64:
		return append([]float64(nil), typed...)
	case []bool:
		return append([]bool(nil), typed...)
	default:
		return value
	}
}
