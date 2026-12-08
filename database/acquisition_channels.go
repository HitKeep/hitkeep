package database

import (
	"strings"

	"hitkeep/api"
)

// Source aliases and DNS names are exact. A new regional domain is a rules change.
const searchDomains = "'google.com','google.de','google.co.uk','bing.com','duckduckgo.com','ecosia.org'"
const socialDomains = "'facebook.com','m.facebook.com','l.facebook.com','instagram.com','l.instagram.com','linkedin.com','lnkd.in','twitter.com','x.com','t.co','reddit.com','youtube.com','youtu.be'"

const defaultChannelMacro = `CREATE OR REPLACE MACRO hk_default_channel(medium, source, placement, paid, ai_match, has_host, has_ref, tagged) AS (
	CASE
	WHEN medium IN ('email','e_mail') THEN 'email'
	WHEN medium IN ('affiliate','affiliates') THEN 'affiliates'
	WHEN medium IN ('paid_search','sem') THEN 'paid_search'
	WHEN medium IN ('paid_social','paidsocial') THEN 'paid_social'
	WHEN medium IN ('display','banner','cpm') THEN 'paid_other'
	WHEN medium IN ('cpc','ppc','paid') OR paid THEN 'paid_' || coalesce(placement, 'other')
	WHEN medium IN ('social','social_media','organic_social') THEN 'organic_social'
	WHEN medium IN ('organic_search','seo') THEN 'organic_search'
	WHEN medium = 'referral' THEN 'referral'
	WHEN ai_match OR source IN ('chatgpt','perplexity','claude','gemini','copilot') THEN 'ai_assistants'
	WHEN medium IN ('','organic') AND placement IS NOT NULL THEN 'organic_' || placement
	WHEN medium <> '' THEN 'unassigned'
	WHEN has_host THEN 'referral'
	WHEN source = '' AND NOT has_ref AND NOT tagged THEN 'direct'
	ELSE 'unassigned' END
)`

const channelFields = "utm_source, utm_medium, utm_campaign, utm_content, utm_term, paid_click, qr_code_id, referrer"

// Restrict the retained-history lookup to sessions with matching activity, without
// restricting its timestamps. Packing before arg_min keeps null fields together.
func sessionChannelsSQL(hitScope string) string {
	return classifyChannelEntriesSQL(`SELECT site_id, session_id,
		arg_min(struct_pack(` + channelFields + `), (timestamp, page_id, id, ch.rowid)) AS entry
		FROM hits ch ` + hitScope + ` GROUP BY site_id, session_id`)
}

func classifyChannelEntriesSQL(entries string) string {
	return `WITH channel_entries AS (` + entries + `), evidence AS (
		SELECT site_id, session_id,
			regexp_replace(lower(trim(coalesce(entry.utm_source,''))), '[[:space:]-]+', '_', 'g') AS src,
			regexp_replace(lower(trim(coalesce(entry.utm_medium,''))), '[[:space:]-]+', '_', 'g') AS med,
			nullif(trim(entry.referrer),'') AS ref, entry.paid_click AS paid,
			concat(trim(entry.utm_campaign), trim(entry.utm_content), trim(entry.utm_term)) <> '' OR entry.qr_code_id IS NOT NULL AS tagged,
			nullif(regexp_extract(lower(ref), '^(?:https?://|//)?((?:[a-z0-9](?:[a-z0-9-]*[a-z0-9])?\.)+[a-z0-9](?:[a-z0-9-]*[a-z0-9])?)\.?(?::[0-9]+)?(?:[/?#]|$)', 1),'') AS dns_host
		FROM channel_entries
	), external AS (
		SELECT *, regexp_replace(dns_host, '^www\.', '') AS host,
			hk_external_referrer(coalesce(dns_host,ref), site_id) IS NOT NULL AS is_external FROM evidence
	)
	SELECT site_id, session_id, hk_default_channel(med, src,
		CASE WHEN src IN ('google','bing','duckduckgo','ecosia',` + searchDomains + `) THEN 'search'
			WHEN src IN ('facebook','instagram','linkedin','twitter','x','reddit','youtube',` + socialDomains + `) THEN 'social'
			WHEN is_external AND host IN (` + searchDomains + `) THEN 'search'
			WHEN is_external AND host IN (` + socialDomains + `) THEN 'social' END,
		paid, (is_external AND hk_ai_source_from_host(host, lower(ref)) IS NOT NULL) OR hk_ai_source_from_host(src, '') IS NOT NULL,
		is_external AND host IS NOT NULL, is_external AND ref IS NOT NULL, tagged) AS channel
	FROM external`
}

// Reports that already classify a session can filter its channel directly.
func splitChannelFilters(filters []api.Filter, channelExpr string) (hits []api.Filter, predicate string, args []any) {
	var sql strings.Builder
	for _, filter := range filters {
		if filter.Type == "channel" {
			sql.WriteString(" AND " + filterPredicate(channelExpr, filter.Operator))
			args = append(args, filter.Value)
		} else {
			hits = append(hits, filter)
		}
	}
	return hits, sql.String(), args
}
