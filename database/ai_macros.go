package database

import (
	"context"
	"fmt"

	"hitkeep/aianalytics"
)

// coreAnalyticsMacroStatements refreshes hot core analytics macros on store
// open so existing databases gain DuckDB 2.0 fast paths without schema
// migrations.
// Keep every persisted macro self-contained (never calling another persisted
// macro) so DuckDB EXPORT/IMPORT DATABASE can restore macros in any order.
var coreAnalyticsMacroStatements = [...]string{
	defaultChannelMacro,
	`CREATE OR REPLACE MACRO hk_language(lang) AS (
        CASE
            WHEN NULLIF(TRIM(lang), '') IS NULL THEN '(Unspecified)'
            WHEN lower(split_part(split_part(split_part(split_part(TRIM(lang), ',', 1), ';', 1), '_', 1), '-', 1)) IN ('', '*') THEN '(Unspecified)'
            ELSE lower(split_part(split_part(split_part(split_part(TRIM(lang), ',', 1), ';', 1), '_', 1), '-', 1))
        END
    );`,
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
