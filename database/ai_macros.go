package database

import (
	"context"
	"fmt"
	"strings"

	"hitkeep/aianalytics"
)

// Keep both persisted macros self-contained so a backup can import them in any order.
const browserRules = `        WHEN contains(lua, 'fban/') OR contains(lua, 'fbav/') THEN 'Facebook'
        WHEN contains(lua, 'instagram') THEN 'Instagram'
        WHEN contains(lua, 'musical_ly') OR contains(lua, 'tiktok') OR contains(lua, 'bytedancewebview') THEN 'TikTok'
        WHEN contains(lua, 'twitter') THEN 'Twitter'
        WHEN contains(lua, 'linkedinapp') THEN 'LinkedIn'
        WHEN contains(lua, 'micromessenger') THEN 'WeChat'
        WHEN contains(lua, ' line/') THEN 'Line'
        WHEN contains(lua, 'gsa/') THEN 'GSA'
        WHEN contains(lua, 'duckduckgo/') THEN 'DuckDuckGo'
        WHEN contains(lua, 'ecosia') THEN 'Ecosia'
        WHEN contains(lua, 'whale/') THEN 'Whale'
        WHEN contains(lua, 'qqbrowser/') THEN 'QQBrowser'
        WHEN contains(lua, 'quark/') THEN 'Quark'
        WHEN contains(lua, 'ucbrowser/') OR contains(lua, 'ubrowser/') THEN 'UCBrowser'
        WHEN contains(lua, 'miuibrowser/') THEN 'MIUI Browser'
        WHEN contains(lua, 'huaweibrowser/') THEN 'Huawei Browser'
        WHEN contains(lua, 'vivobrowser/') THEN 'Vivo Browser'
        WHEN contains(lua, '360se/') OR contains(lua, '360browser/') OR contains(lua, 'qihu') THEN '360'
        WHEN contains(lua, 'avast/') OR contains(lua, 'avastsecurebrowser') THEN 'Avast Secure Browser'
        WHEN contains(lua, 'avg/') OR contains(lua, 'avgsecurebrowser') THEN 'AVG Secure Browser'
        WHEN contains(lua, 'silk/') THEN 'Silk'
        WHEN contains(lua, 'edg/') OR contains(lua, 'edga/') OR contains(lua, 'edgios/') THEN 'Edge'
        WHEN contains(lua, 'opt/') THEN 'Opera Touch'
        WHEN contains(lua, 'opgx/') THEN 'Opera GX'
        WHEN contains(lua, 'opr/') OR contains(lua, 'opera') THEN 'Opera'
        WHEN contains(lua, 'brave') THEN 'Brave'
        WHEN contains(lua, 'vivaldi') THEN 'Vivaldi'
        WHEN contains(lua, 'samsungbrowser') THEN 'Samsung Internet'
        WHEN contains(lua, 'yabrowser/') THEN 'Yandex'
        WHEN contains(lua, 'electron/') THEN 'Electron'
        WHEN contains(lua, '; wv)') AND (contains(lua, 'chrome/') OR contains(lua, 'crios/')) THEN 'Chrome WebView'
        WHEN (contains(lua, 'firefox/') OR contains(lua, 'fxios/')) AND contains(lua, 'mobile') THEN 'Mobile Firefox'
        WHEN contains(lua, 'firefox/') OR contains(lua, 'fxios/') THEN 'Firefox'
        WHEN (contains(lua, 'chrome/') OR contains(lua, 'crios/')) AND contains(lua, 'mobile') THEN 'Mobile Chrome'
        WHEN contains(lua, 'chrome/') OR contains(lua, 'crios/') THEN 'Chrome'
        WHEN contains(lua, 'safari/') AND contains(lua, 'mobile') THEN 'Mobile Safari'
        WHEN contains(lua, 'safari/') THEN 'Safari'
        WHEN contains(lua, 'trident') OR contains(lua, 'msie') THEN 'IE'
        WHEN contains(lua, 'android') THEN 'Android Browser'
        WHEN contains(lua, 'webkit') THEN 'WebKit'
        ELSE '(Other)'
`

// coreAnalyticsMacroStatements refreshes hot core analytics macros on store
// open so existing databases gain DuckDB 2.0 fast paths without schema
// migrations: single-pass lower()+contains() browser detection and
// direct-first external referrer classification.
var coreAnalyticsMacroStatements = [...]string{
	`CREATE OR REPLACE MACRO hk_browser_lc(lua) AS
    CASE
` + browserRules + `    END;`,
	`CREATE OR REPLACE MACRO hk_browser(ua) AS
    CASE
        WHEN ua IS NULL OR TRIM(ua) = '' THEN '(Unknown)'
` + strings.ReplaceAll(browserRules, "lua", "lower(ua)") + `    END;`,
	`CREATE OR REPLACE MACRO hk_external_referrer(ref, ref_site_id) AS (
    CASE
        WHEN ref IS NULL OR ref = '' THEN '(Direct)'
        WHEN regexp_extract(lower(trim(ref)), '^(?:https?://|//)?(?:www\.)?([^/:?#]+)(?::[0-9]+)?(?:[/?#]|$)', 1) = (
            SELECT regexp_replace(lower(trim(domain)), '^www\.', '')
            FROM sites WHERE id = ref_site_id
        ) THEN NULL
        WHEN starts_with(ref, 'https://') THEN split_part(ref[9:], '/', 1)
        WHEN starts_with(ref, 'http://') THEN split_part(ref[8:], '/', 1)
        WHEN ref LIKE 'http%' THEN regexp_extract(ref, 'https?://([^/]+)', 1)
        ELSE ref
    END
);`,
}

// ensureAIClassificationMacros recreates the AI classification and hot core
// analytics macros from the embedded definitions on every store open — macros
// are persisted catalog objects, so recreating them applies fresher rules and
// faster SQL paths to all historical rows without a schema migration.
func (s *Store) ensureAIClassificationMacros(ctx context.Context) error {
	for _, statement := range coreAnalyticsMacroStatements {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("ensure core analytics macros: %w", err)
		}
	}
	for _, statement := range aianalytics.EmbeddedAIClassificationMacroStatements() {
		if _, err := s.db.ExecContext(ctx, statement); err != nil {
			return fmt.Errorf("ensure AI classification macros: %w", err)
		}
	}
	return nil
}
