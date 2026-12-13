package api

import "strings"

// TrimTrackerField bounds a reported source or version to 64 bytes without
// splitting a UTF-8 character. An absent value stays unknown.
func TrimTrackerField(value string) string {
	value = strings.TrimSpace(value)
	if len(value) > 64 {
		value = strings.TrimSpace(strings.ToValidUTF8(value[:64], ""))
	}
	return value
}
