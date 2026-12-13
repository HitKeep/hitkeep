package dataforseo

import (
	"context"
	"math"
	"net/http"
	"regexp"
	"slices"
	"strings"

	"golang.org/x/text/language"
)

// Market describes one exact location and language pair. Platform availability
// is specific to the pair, even for languages within the same country.
type Market struct {
	LocationCode int      `json:"location_code"`
	LocationName string   `json:"location_name"`
	LanguageCode string   `json:"language_code"`
	Platforms    []string `json:"platforms"`
}

var (
	locationLabel = regexp.MustCompile(`^[\pL][\pL\pM .’'()-]{0,79}$`)
	languageCode  = regexp.MustCompile(`^[a-z]{2}(-[A-Z]{2})?$`)
)

// Markets uses the same free lookup as Check. Never infer a country from
// the provider's numeric ID or merge conflicting entries.
func (c Credentials) Markets(ctx context.Context, transport http.RoundTripper) ([]Market, error) {
	locations, err := c.lookup(ctx, transport)
	if err != nil {
		return nil, err
	}

	markets := make([]Market, 0, len(locations))
	seenLocations := make(map[int]bool, len(locations))
	for _, location := range locations {
		name := strings.Trim(location.Name, " ")
		if location.Code > math.MaxInt32 || !locationLabel.MatchString(name) || seenLocations[location.Code] {
			return nil, ErrUnavailable
		}
		seenLocations[location.Code] = true
		seenLanguages := make(map[string]bool, len(location.Languages))
		for _, lang := range location.Languages {
			if !validLanguageCode(lang.Code) || seenLanguages[lang.Code] {
				return nil, ErrUnavailable
			}
			seenLanguages[lang.Code] = true
			platforms := make([]string, 0, 2)
			for _, platform := range lang.Platforms {
				if platform != "google" && platform != "chat_gpt" {
					continue
				}
				if slices.Contains(platforms, platform) {
					return nil, ErrUnavailable
				}
				platforms = append(platforms, platform)
			}
			if len(platforms) > 0 {
				markets = append(markets, Market{
					LocationCode: location.Code, LocationName: name,
					LanguageCode: lang.Code, Platforms: platforms,
				})
			}
		}
	}
	if len(markets) == 0 {
		return nil, ErrUnavailable
	}
	return markets, nil
}

// The catalog uses two-letter languages and also regional tags such as
// zh-TW. Validate the parts without rewriting aliases or inferring regions.
func validLanguageCode(code string) bool {
	if !languageCode.MatchString(code) {
		return false
	}
	base, region, ok := strings.Cut(code, "-")
	if _, err := language.ParseBase(base); err != nil {
		return false
	}
	if !ok {
		return true
	}
	r, err := language.ParseRegion(region)
	return err == nil && r.IsCountry()
}
