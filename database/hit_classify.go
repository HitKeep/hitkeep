package database

import (
	"bytes"
	"strings"
	"unicode/utf8"
)

var (
	mobileToken   = []byte("mobile")
	androidToken  = []byte("android")
	silkToken     = []byte("silk/")
	webViewToken  = []byte("; wv)")
	safariToken   = []byte("safari/")
	webKitToken   = []byte("webkit")
	firefoxTokens = [][]byte{[]byte("firefox/"), []byte("fxios/")}
	chromeTokens  = [][]byte{[]byte("chrome/"), []byte("crios/")}
	ieTokens      = [][]byte{[]byte("trident"), []byte("msie")}
	tabletTokens  = [][]byte{
		[]byte("ipad"), []byte("tablet"), []byte("playbook"), []byte("kindle"),
		[]byte("sm-t"), []byte("sm-x"), []byte("gt-p"), []byte("nexus 7"),
		[]byte("nexus 9"), []byte("nexus 10"), []byte("lenovo tab"), []byte("mediapad"),
		[]byte("matepad"),
	}
	mobileTokens = [][]byte{
		[]byte("iphone"), []byte("ipod"), []byte("android"), []byte("windows phone"),
		[]byte("iemobile"), []byte("opera mini"), []byte("opera mobi"), []byte("blackberry"),
		[]byte("bb10"), []byte("webos"), []byte("fennec"), []byte("crios/"),
		[]byte("fxios/"), []byte("edgios/"),
	}
	desktopTokens = [][]byte{
		[]byte("windows nt"), []byte("macintosh"), []byte("mac os x"), []byte("x11"),
		[]byte("cros"), []byte("linux"), []byte("freebsd"), []byte("openbsd"),
	}
)

// First match wins, in the same order as hk_browser.
var browserTokens = []struct {
	token   []byte
	browser string
}{
	{[]byte("fban/"), "Facebook"},
	{[]byte("fbav/"), "Facebook"},
	{[]byte("instagram"), "Instagram"},
	{[]byte("musical_ly"), "TikTok"},
	{[]byte("tiktok"), "TikTok"},
	{[]byte("bytedancewebview"), "TikTok"},
	{[]byte("twitter"), "Twitter"},
	{[]byte("linkedinapp"), "LinkedIn"},
	{[]byte("micromessenger"), "WeChat"},
	{[]byte(" line/"), "Line"},
	{[]byte("gsa/"), "GSA"},
	{[]byte("duckduckgo/"), "DuckDuckGo"},
	{[]byte("ecosia"), "Ecosia"},
	{[]byte("whale/"), "Whale"},
	{[]byte("qqbrowser/"), "QQBrowser"},
	{[]byte("quark/"), "Quark"},
	{[]byte("ucbrowser/"), "UCBrowser"},
	{[]byte("ubrowser/"), "UCBrowser"},
	{[]byte("miuibrowser/"), "MIUI Browser"},
	{[]byte("huaweibrowser/"), "Huawei Browser"},
	{[]byte("vivobrowser/"), "Vivo Browser"},
	{[]byte("360se/"), "360"},
	{[]byte("360browser/"), "360"},
	{[]byte("qihu"), "360"},
	{[]byte("avast/"), "Avast Secure Browser"},
	{[]byte("avastsecurebrowser"), "Avast Secure Browser"},
	{[]byte("avg/"), "AVG Secure Browser"},
	{[]byte("avgsecurebrowser"), "AVG Secure Browser"},
	{silkToken, "Silk"},
	{[]byte("edg/"), "Edge"},
	{[]byte("edga/"), "Edge"},
	{[]byte("edgios/"), "Edge"},
	{[]byte("opt/"), "Opera Touch"},
	{[]byte("opgx/"), "Opera GX"},
	{[]byte("opr/"), "Opera"},
	{[]byte("opera"), "Opera"},
	{[]byte("brave"), "Brave"},
	{[]byte("vivaldi"), "Vivaldi"},
	{[]byte("samsungbrowser"), "Samsung Internet"},
	{[]byte("yabrowser/"), "Yandex"},
	{[]byte("electron/"), "Electron"},
}

func containsAnyToken(ua []byte, tokens [][]byte) bool {
	for _, token := range tokens {
		if bytes.Contains(ua, token) {
			return true
		}
	}
	return false
}

// Lowercase short ASCII input directly into caller-owned scratch space.
func lowercaseAgentText(s string, buf []byte) []byte {
	if len(s) > len(buf) {
		return []byte(strings.ToLower(s))
	}
	buf = buf[:len(s)]
	for i := range len(s) {
		c := s[i]
		if c >= utf8.RuneSelf {
			return []byte(strings.ToLower(s))
		}
		if c >= 'A' && c <= 'Z' {
			c += 'a' - 'A'
		}
		buf[i] = c
	}
	return buf
}

// ClassifyHitAgent resolves device and browser from the same lowercase user agent.
func ClassifyHitAgent(userAgent, secCHUAMobile, secCHUAPlatform string, viewportWidth *int) (deviceType, browser string) {
	var buf [512]byte
	ua := lowercaseAgentText(userAgent, buf[:])
	mobile := bytes.Contains(ua, mobileToken)
	return classifyHitDevice(ua, mobile, secCHUAMobile, secCHUAPlatform, viewportWidth), classifyHitBrowser(ua, mobile)
}

// ClassifyHitDevice resolves low-entropy Client Hints before UA and viewport fallbacks.
func ClassifyHitDevice(userAgent, secCHUAMobile, secCHUAPlatform string, viewportWidth *int) string {
	var buf [512]byte
	ua := lowercaseAgentText(userAgent, buf[:])
	return classifyHitDevice(ua, bytes.Contains(ua, mobileToken), secCHUAMobile, secCHUAPlatform, viewportWidth)
}

func classifyHitDevice(ua []byte, mobile bool, secCHUAMobile, secCHUAPlatform string, viewportWidth *int) string {
	hint := strings.TrimSpace(secCHUAMobile)
	if containsAnyToken(ua, tabletTokens) ||
		(!mobile && (bytes.Contains(ua, silkToken) || (hint != "?1" && bytes.Contains(ua, androidToken)))) {
		return "Tablet"
	}
	if hint == "?1" {
		return "Mobile"
	}
	if hint == "?0" {
		var buf [16]byte
		platform := strings.Trim(strings.TrimSpace(secCHUAPlatform), "\"")
		switch string(lowercaseAgentText(platform, buf[:])) {
		case "windows", "macos", "chrome os", "chromium os", "linux":
			return "Desktop"
		}
	}
	if mobile || containsAnyToken(ua, mobileTokens) {
		return "Mobile"
	}
	if containsAnyToken(ua, desktopTokens) {
		return "Desktop"
	}
	if viewportWidth != nil {
		if *viewportWidth < 576 {
			return "Mobile"
		}
		if *viewportWidth < 992 {
			return "Tablet"
		}
	}
	return "Desktop"
}

// ClassifyHitBrowser matches the ordered labels of the hk_browser SQL macro.
func ClassifyHitBrowser(userAgent string) string {
	var buf [512]byte
	ua := lowercaseAgentText(userAgent, buf[:])
	return classifyHitBrowser(ua, bytes.Contains(ua, mobileToken))
}

func classifyHitBrowser(ua []byte, mobile bool) string {
	if len(bytes.TrimSpace(ua)) == 0 {
		return "(Unknown)"
	}
	for _, rule := range browserTokens {
		if bytes.Contains(ua, rule.token) {
			return rule.browser
		}
	}

	chrome := containsAnyToken(ua, chromeTokens)
	switch {
	case chrome && bytes.Contains(ua, webViewToken):
		return "Chrome WebView"
	case containsAnyToken(ua, firefoxTokens):
		if mobile {
			return "Mobile Firefox"
		}
		return "Firefox"
	case chrome:
		if mobile {
			return "Mobile Chrome"
		}
		return "Chrome"
	case bytes.Contains(ua, safariToken):
		if mobile {
			return "Mobile Safari"
		}
		return "Safari"
	case containsAnyToken(ua, ieTokens):
		return "IE"
	case bytes.Contains(ua, androidToken):
		return "Android Browser"
	case bytes.Contains(ua, webKitToken):
		return "WebKit"
	default:
		return "(Other)"
	}
}
