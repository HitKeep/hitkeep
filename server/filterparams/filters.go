package filterparams

import (
	"errors"
	"net/url"
	"strings"

	"hitkeep/api"
)

// LegacyPair describes the older split query-parameter form for a single filter.
type LegacyPair struct {
	TypeParam          string
	ValueParam         string
	MissingMessage     string
	InvalidTypeMessage string
}

// AllowedHitFilterTypes returns the canonical analytics dimension catalog.
func AllowedHitFilterTypes() []string { return api.HitFilterTypes() }

// ParseHitFilters parses repeatable filter=type:value params and an optional
// legacy type/value pair into the shared API filter shape.
func ParseHitFilters(q url.Values, legacy LegacyPair) ([]api.Filter, error) {
	var filters []api.Filter

	for _, raw := range q["filter"] {
		filter, ok, err := parseRawHitFilter(raw, legacy)
		if err != nil {
			return nil, err
		}
		if ok {
			filters = append(filters, filter)
		}
	}

	if legacy.TypeParam == "" || legacy.ValueParam == "" {
		return filters, nil
	}

	filterType := strings.ToLower(strings.TrimSpace(q.Get(legacy.TypeParam)))
	filterValue := strings.TrimSpace(q.Get(legacy.ValueParam))
	if filterType == "" && filterValue == "" {
		return filters, nil
	}
	if err := validateHitFilter(filterType, filterValue, legacy); err != nil {
		return nil, err
	}

	return append(filters, api.Filter{Type: filterType, Value: filterValue}), nil
}

func parseRawHitFilter(raw string, legacy LegacyPair) (api.Filter, bool, error) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return api.Filter{}, false, nil
	}

	dimension, value, found := strings.Cut(raw, ":")
	if !found {
		return api.Filter{}, false, errors.New("invalid filter format")
	}

	filterType := strings.ToLower(strings.TrimSpace(dimension))
	filterValue := strings.TrimSpace(value)
	filterType, suffix, explicit := strings.Cut(filterType, "[")
	var op api.FilterOperator
	if explicit {
		name, ok := strings.CutSuffix(suffix, "]")
		if !ok || name == "" {
			return api.Filter{}, false, errors.New("invalid filter operator")
		}
		op = api.FilterOperator(name)
	}
	if err := validateHitFilter(filterType, filterValue, legacy); err != nil {
		return api.Filter{}, false, err
	}

	filter := api.Filter{Type: filterType, Operator: op, Value: filterValue}
	if !filter.Valid() {
		return api.Filter{}, false, errors.New("invalid filter operator or value")
	}
	return filter, true, nil
}

func validateHitFilter(filterType, filterValue string, legacy LegacyPair) error {
	if filterType == "" || filterValue == "" {
		return errors.New(messageOrDefault(legacy.MissingMessage, "filter type and value are required together"))
	}
	if filterType == "channel" && !api.ValidChannel(filterValue) {
		return errors.New("invalid acquisition channel")
	}
	if !api.FilterEqual.Allowed(filterType) {
		return errors.New(messageOrDefault(legacy.InvalidTypeMessage, "invalid filter type"))
	}
	return nil
}

func messageOrDefault(message, fallback string) string {
	if message != "" {
		return message
	}
	return fallback
}
