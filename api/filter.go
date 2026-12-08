package api

import (
	"maps"
	"slices"
	"strings"
	"uuid"
)

// Text dimensions support literal substring comparisons in addition to equality.
var hitFilterDimensions = map[string]bool{
	"path": true, "landing": true, "entry_source": true, "hostname": true, "referrer": true, "referrer_host": true,
	"city": true, "provider": true, "utm_source": true, "utm_medium": true, "utm_campaign": true, "utm_term": true, "utm_content": true,
	"country": false, "asn": false, "language": false, "device": false, "browser": false,
	"ai_bot": false, "ai_bot_category": false, "ai_source": false, "qr_code_id": false,
}

func HitFilterTypes() []string { return slices.Sorted(maps.Keys(hitFilterDimensions)) }

func (op FilterOperator) Allowed(dimension string) bool {
	text, known := hitFilterDimensions[dimension]
	switch op.Effective() {
	case FilterEqual, FilterNotEqual:
		return known
	case FilterContains, FilterNotContains:
		return text
	default:
		return false
	}
}

func (f Filter) Valid() bool {
	if !f.Operator.Allowed(f.Type) || strings.TrimSpace(f.Value) == "" {
		return false
	}
	if f.Type == "qr_code_id" && f.Operator == FilterNotEqual {
		_, err := uuid.Parse(strings.TrimSpace(f.Value))
		return err == nil
	}
	return true
}
