package user

import (
	"errors"
	"regexp"
	"strings"

	"golang.org/x/text/language"

	"hitkeep/api"
)

const (
	defaultLocaleFallback = "en-US"
)

var localeTagPattern = regexp.MustCompile(`^[A-Za-z]{1,8}(-[A-Za-z0-9]{1,8})*$`)

func defaultPreferencesFromHeader(header string) api.UserPreferences {
	header = strings.TrimSpace(header)
	if header != "" {
		tags, _, err := language.ParseAcceptLanguage(header)
		if err == nil {
			for _, tag := range tags {
				base, _ := tag.Base()
				switch base.String() {
				case "", language.Und.String(), "mul":
					continue
				}
				return api.UserPreferences{
					DefaultLocale: base.String(),
				}
			}
		}
	}

	return api.UserPreferences{
		DefaultLocale: defaultLocaleFallback,
	}
}

var validMetricCardLayoutKeys = map[string]struct{}{
	"dashboard":        {},
	"events":           {},
	"ecommerce":        {},
	"ai-agents":        {},
	"ai-agents-detail": {},
	"ai-chatbots":      {},
	"search-console":   {},
	"utm":              {},
}

var metricCardIDPattern = regexp.MustCompile(`^[a-z0-9-]{1,40}$`)

func validateUserPreferences(payload api.UserPreferences) (api.UserPreferences, error) {
	prefs := api.UserPreferences{OnboardingIntent: payload.OnboardingIntent}
	if prefs.OnboardingIntent != nil {
		switch *prefs.OnboardingIntent {
		case "", "referrals", "conversions", "portfolio", "plausible_migration":
		default:
			return prefs, errors.New("invalid onboarding intent")
		}
	}
	if payload.MetricCardOrders != nil {
		if len(payload.MetricCardOrders) > len(validMetricCardLayoutKeys) {
			return prefs, errors.New("invalid metric card orders")
		}
		cleanMap := make(map[string][]string, len(payload.MetricCardOrders))
		for layoutKey, order := range payload.MetricCardOrders {
			if _, ok := validMetricCardLayoutKeys[layoutKey]; !ok {
				return prefs, errors.New("invalid metric card layout key")
			}
			if len(order) > 20 {
				return prefs, errors.New("invalid metric card order")
			}
			seen := make(map[string]struct{}, len(order))
			cleanOrder := make([]string, 0, len(order))
			for _, id := range order {
				if !metricCardIDPattern.MatchString(id) {
					return prefs, errors.New("invalid metric card id")
				}
				if _, dup := seen[id]; dup {
					return prefs, errors.New("duplicate metric card id")
				}
				seen[id] = struct{}{}
				cleanOrder = append(cleanOrder, id)
			}
			cleanMap[layoutKey] = cleanOrder
		}
		prefs.MetricCardOrders = cleanMap
	}
	if payload.MetricCardSpans != nil {
		if len(payload.MetricCardSpans) > len(validMetricCardLayoutKeys) {
			return prefs, errors.New("invalid metric card spans")
		}
		cleanSpans := make(map[string]map[string]int, len(payload.MetricCardSpans))
		for layoutKey, spans := range payload.MetricCardSpans {
			if _, ok := validMetricCardLayoutKeys[layoutKey]; !ok {
				return prefs, errors.New("invalid metric card layout key")
			}
			if len(spans) > 20 {
				return prefs, errors.New("invalid metric card spans")
			}
			cleanLayout := make(map[string]int, len(spans))
			for cardID, span := range spans {
				if !metricCardIDPattern.MatchString(cardID) {
					return prefs, errors.New("invalid metric card id")
				}
				switch span {
				case 0, 2, 3, 4, 6:
					if span > 0 {
						cleanLayout[cardID] = span
					}
				default:
					return prefs, errors.New("invalid metric card span")
				}
			}
			cleanSpans[layoutKey] = cleanLayout
		}
		prefs.MetricCardSpans = cleanSpans
	}
	if (prefs.OnboardingIntent != nil || prefs.MetricCardOrders != nil || prefs.MetricCardSpans != nil) && payload.DefaultLocale == "" {
		return prefs, nil
	}
	prefs.DefaultLocale = baseLocaleTag(normalizeLocaleTag(payload.DefaultLocale))
	if prefs.DefaultLocale == "" {
		return prefs, errors.New("default locale is required")
	}
	return prefs, nil
}

func normalizeLocaleTag(tag string) string {
	tag = strings.TrimSpace(tag)
	if tag == "" {
		return ""
	}
	tag = strings.ReplaceAll(tag, "_", "-")
	if !localeTagPattern.MatchString(tag) {
		return ""
	}

	parts := strings.Split(tag, "-")
	for i, part := range parts {
		if part == "" {
			return ""
		}
		switch {
		case i == 0:
			parts[i] = strings.ToLower(part)
		case len(part) == 2:
			parts[i] = strings.ToUpper(part)
		case len(part) == 4:
			parts[i] = strings.ToUpper(part[:1]) + strings.ToLower(part[1:])
		default:
			parts[i] = strings.ToLower(part)
		}
	}
	return strings.Join(parts, "-")
}

func baseLocaleTag(tag string) string {
	if tag == "" {
		return ""
	}
	parts := strings.Split(tag, "-")
	if len(parts) == 0 {
		return ""
	}
	return parts[0]
}
