package ingest

import (
	"net/http"
	"net/url"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/google/uuid"
	"golang.org/x/text/language"
)

const (
	maxServerIngestBodyBytes  = 64 << 10
	maxBrowserIngestBodyBytes = 1 << 20
	maxUTMFieldLen            = 256
)

type queryAttribution struct {
	utmSource   *string
	utmMedium   *string
	utmCampaign *string
	utmTerm     *string
	utmContent  *string
	qrCodeID    *uuid.UUID
}

// extractQueryAttribution reads UTM and hk_qr parameters deterministically:
// exact lowercase keys win over mixed-case variants, and values are trimmed
// and truncated on UTF-8 rune boundaries.
func extractQueryAttribution(values url.Values) queryAttribution {
	if len(values) == 0 {
		return queryAttribution{}
	}
	get := func(target string) string {
		if vals, ok := values[target]; ok {
			if v := firstTrimmedUTF8(vals, maxUTMFieldLen); v != "" {
				return v
			}
		}
		var matched []string
		for k := range values {
			if strings.EqualFold(strings.TrimSpace(k), target) {
				matched = append(matched, k)
			}
		}
		slices.Sort(matched)
		for _, k := range matched {
			if v := firstTrimmedUTF8(values[k], maxUTMFieldLen); v != "" {
				return v
			}
		}
		return ""
	}
	strPtr := func(target string) *string {
		v := get(target)
		if v == "" {
			return nil
		}
		return &v
	}
	var qrID *uuid.UUID
	if rawQR := get("hk_qr"); rawQR != "" {
		if id, err := uuid.Parse(rawQR); err == nil {
			qrID = &id
		}
	}
	return queryAttribution{
		utmSource:   strPtr("utm_source"),
		utmMedium:   strPtr("utm_medium"),
		utmCampaign: strPtr("utm_campaign"),
		utmTerm:     strPtr("utm_term"),
		utmContent:  strPtr("utm_content"),
		qrCodeID:    qrID,
	}
}

func firstTrimmedUTF8(vals []string, maxBytes int) string {
	for _, raw := range vals {
		v := strings.TrimSpace(raw)
		if v == "" {
			continue
		}
		return truncateUTF8(v, maxBytes)
	}
	return ""
}

func truncateUTF8(s string, maxBytes int) string {
	if len(s) <= maxBytes {
		return s
	}
	end := 0
	for i := range s {
		if i > maxBytes {
			break
		}
		end = i
	}
	if end == 0 && maxBytes > 0 {
		_, size := utf8.DecodeRuneInString(s)
		if size <= maxBytes {
			return s[:size]
		}
		return ""
	}
	return s[:end]
}

// normalizeLanguage parses RFC 9110 Accept-Language lists or single BCP-47 tags
// and returns the highest-priority valid tag (for example "de-DE,de;q=0.9" ->
// "de-DE"). Falls back to acceptLanguageHeader when raw is empty.
func normalizeLanguage(raw *string, acceptLanguageHeader string) *string {
	candidates := [2]string{stringValue(raw), acceptLanguageHeader}
	for _, candidate := range candidates {
		candidate = strings.TrimSpace(candidate)
		if candidate == "" {
			continue
		}
		tags, weights, err := language.ParseAcceptLanguage(candidate)
		if err == nil {
			for i, tag := range tags {
				if i < len(weights) && weights[i] <= 0 {
					continue
				}
				if tag == language.Und {
					continue
				}
				normalized := tag.String()
				if normalized != "" && normalized != "und" && normalized != "mul" {
					return &normalized
				}
			}
			// Valid Accept-Language with only wildcard or q=0 entries means no preference.
			continue
		}
		// Fallback for single non-standard underscore tags such as "en_US".
		if strings.ContainsAny(candidate, ",;") {
			continue
		}
		if tag, err := language.Parse(strings.ReplaceAll(candidate, "_", "-")); err == nil && tag != language.Und {
			normalized := tag.String()
			if normalized != "" && normalized != "und" && normalized != "mul" {
				return &normalized
			}
		}
	}
	return nil
}

// sanitizeReferrer strips userinfo, query strings, and fragments to prevent
// PII/token leakage and drops non-HTTP(S) schemes such as javascript: or data:.
func sanitizeReferrer(raw *string) *string {
	if raw == nil {
		return nil
	}
	value := strings.TrimSpace(*raw)
	if value == "" {
		return nil
	}
	lower := strings.ToLower(value)
	if strings.HasPrefix(lower, "http://") || strings.HasPrefix(lower, "https://") || strings.HasPrefix(value, "//") {
		parsed, err := url.Parse(value)
		if err != nil || parsed.Host == "" {
			return nil
		}
		parsed.User = nil
		parsed.RawQuery = ""
		parsed.ForceQuery = false
		parsed.Fragment = ""
		cleaned := parsed.String()
		return &cleaned
	}
	cleaned := strings.TrimSpace(stripQueryAndFragment(value))
	if cleaned == "" {
		return nil
	}
	// Reject non-HTTP schemes (javascript:, data:, about:, file:, chrome-extension:)
	// while still permitting bare hostnames with an optional port (example.com:8080).
	if colon := strings.IndexByte(cleaned, ':'); colon >= 0 {
		slash := strings.IndexByte(cleaned, '/')
		if slash < 0 || colon < slash {
			hostPart := cleaned[:colon]
			portPart := cleaned[colon+1:]
			if slash >= 0 {
				portPart = cleaned[colon+1 : slash]
			}
			if !strings.Contains(hostPart, ".") || !isASCIIDigits(portPart) {
				return nil
			}
		}
	}
	return &cleaned
}

func isASCIIDigits(s string) bool {
	if s == "" {
		return false
	}
	for i := range len(s) {
		if s[i] < '0' || s[i] > '9' {
			return false
		}
	}
	return true
}

func hasSpeculativeHeaders(header http.Header) bool {
	return hasSpeculativePurpose(header.Get("Sec-Purpose")) ||
		hasSpeculativePurpose(header.Get("Purpose")) ||
		hasSpeculativePurpose(header.Get("X-Purpose")) ||
		hasSpeculativePurpose(header.Get("X-Moz"))
}
