package shared

import (
	"net/netip"
	"strings"
	"sync"

	"golang.org/x/text/language"

	"hitkeep/ipmeta"
)

func CountryCodeFromAddr(addr netip.Addr) string {
	return NormalizeCountryCode(ipmeta.LookupCountry(addr))
}

var (
	validCountryCodesOnce sync.Once
	validCountryCodes     [26][26]string
)

func initValidCountryCodes() {
	var buf [2]byte
	for i := range 26 {
		buf[0] = byte('A' + i)
		for j := range 26 {
			buf[1] = byte('A' + j)
			if region, err := language.ParseRegion(string(buf[:])); err == nil && region.IsCountry() {
				validCountryCodes[i][j] = region.String()
			}
		}
	}
}

func NormalizeCountryCode(code string) string {
	code = strings.TrimSpace(code)
	if len(code) != 2 {
		return ""
	}
	c0, c1 := code[0], code[1]
	if c0 >= 'a' && c0 <= 'z' {
		c0 -= 'a' - 'A'
	}
	if c1 >= 'a' && c1 <= 'z' {
		c1 -= 'a' - 'A'
	}
	if c0 < 'A' || c0 > 'Z' || c1 < 'A' || c1 > 'Z' {
		return ""
	}
	validCountryCodesOnce.Do(initValidCountryCodes)
	return validCountryCodes[c0-'A'][c1-'A']
}
