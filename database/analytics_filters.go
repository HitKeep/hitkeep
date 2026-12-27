package database

import (
	"fmt"
	"strings"
	"uuid"

	"hitkeep/api"
)

const entrySourceSQL = `COALESCE(NULLIF(TRIM(h.utm_source), ''), hk_external_referrer(h.referrer, h.site_id), '(Direct)')`

func buildHitFilters(filters []api.Filter, alias string) (string, []any) {
	return buildReportHitFilters(filters, alias, false)
}

func buildReportHitFilters(filters []api.Filter, alias string, literalUTM bool) (string, []any) {
	if len(filters) == 0 {
		return "", nil
	}

	var sql strings.Builder
	var args []any
	for _, filter := range filters {
		clause, clauseArgs := buildHitFilter(filter, alias, literalUTM)
		if clause == "" {
			continue
		}
		sql.WriteString(clause)
		args = append(args, clauseArgs...)
	}

	return sql.String(), args
}

func filterPredicate(expr string, op api.FilterOperator) string {
	switch op.Effective() {
	case api.FilterEqual:
		return expr + " = ?"
	case api.FilterNotEqual:
		return expr + " IS DISTINCT FROM ?"
	case api.FilterContains:
		return "CONTAINS(LOWER(" + expr + "), LOWER(?))"
	case api.FilterNotContains:
		return "NOT COALESCE(CONTAINS(LOWER(" + expr + "), LOWER(?)), FALSE)"
	default:
		return "FALSE"
	}
}

func buildHitFilter(filter api.Filter, alias string, literalUTM bool) (string, []any) {
	filterType, filterValue := filter.Type, filter.Value
	op := filter.Operator.Effective()
	if filter.Operator != "" && !filter.Valid() {
		return " AND 1=0", nil
	}
	operand := func(normalized string) string {
		if op == api.FilterContains || op == api.FilterNotContains {
			return filterValue
		}
		return normalized
	}
	compare := func(expr, value string) (string, []any) {
		return " AND " + filterPredicate(expr, op), []any{operand(value)}
	}
	if filterType == "" || filterValue == "" {
		return "", nil
	}

	prefix := ""
	if alias != "" {
		prefix = alias + "."
	}

	switch filterType {
	case "channel":
		outer := alias
		if outer == "" {
			outer = "hits"
		}
		channels := sessionChannelsSQL("WHERE ch.site_id = " + outer + ".site_id AND ch.session_id = " + outer + ".session_id")
		return compare("(SELECT channel FROM ("+channels+"))", filterValue)
	case "landing":
		return fmt.Sprintf(` AND (%[1]ssite_id, %[1]ssession_id) IN (
			SELECT site_id, session_id FROM hits GROUP BY site_id, session_id
			HAVING %[2]s
		)`, prefix, filterPredicate("COALESCE(NULLIF(TRIM(arg_min(path, (timestamp, page_id, id, rowid))), ''), '(Unknown)')", op)), []any{operand(normalizeUnknown(filterValue))}
	case "entry_source":
		// The dashboard drill-down includes every hit from sessions acquired through this source.
		// Wrap nullable columns in a struct so arg_min preserves NULLs on the earliest hit
		// and DuckDB can hash-aggregate per site instead of globally sorting hits.
		return fmt.Sprintf(` AND (%[1]ssite_id, %[1]ssession_id) IN (
			SELECT h.site_id, h.session_id FROM (
				SELECT site_id, session_id, first_hit.referrer AS referrer, first_hit.utm_source AS utm_source
				FROM (
					SELECT site_id, session_id,
						arg_min({'referrer': referrer, 'utm_source': utm_source}, (timestamp, page_id, id, rowid)) AS first_hit
					FROM hits
					GROUP BY site_id, session_id
				)
			) h WHERE %[2]s
		)`, prefix, filterPredicate(entrySourceSQL, op)), []any{filterValue}
	case "path":
		return compare(prefix+"path", filterValue)
	case "hostname":
		expr := fmt.Sprintf("COALESCE(NULLIF(TRIM(%shostname), ''), '(Unknown Host)')", prefix)
		return compare(expr, normalizeUnknownHost(filterValue))
	case "referrer":
		normalized := filterValue
		if isDirectReferrer(filterValue) {
			normalized = "(Direct)"
		}
		expr := fmt.Sprintf("hk_external_referrer(%sreferrer, %ssite_id)", prefix, prefix)
		return compare(expr, normalized)
	case "referrer_host":
		expr := referrerHostExpr(prefix)
		return compare(expr, normalizeReferrerHostFilter(filterValue))
	case "device":
		if op == api.FilterNotEqual {
			return compare(fmt.Sprintf("COALESCE(%[1]sdevice_type, hk_device(%[1]suser_agent, %[1]sviewport_width))", prefix), filterValue)
		}
		return fmt.Sprintf(" AND (%[1]sdevice_type = ? OR (%[1]sdevice_type IS NULL AND hk_device(%[1]suser_agent, %[1]sviewport_width) = ?))", prefix), []any{filterValue, filterValue}
	case "country":
		normalized := filterValue
		if isUnknownCountry(filterValue) {
			normalized = "(Unknown)"
		}
		expr := fmt.Sprintf("hk_country(%scountry_code)", prefix)
		return compare(expr, normalized)
	case "city":
		expr := fmt.Sprintf("COALESCE(NULLIF(TRIM(%scity), ''), '(Unknown)')", prefix)
		return compare(expr, normalizeUnknown(filterValue))
	case "provider":
		expr := fmt.Sprintf("COALESCE(NULLIF(TRIM(%sprovider), ''), '(Unknown)')", prefix)
		return compare(expr, normalizeUnknown(filterValue))
	case "asn":
		expr := fmt.Sprintf("hk_asn(%sasn, %sasn_org)", prefix, prefix)
		return compare(expr, normalizeUnknown(filterValue))
	case "browser":
		if op == api.FilterNotEqual {
			return compare(fmt.Sprintf("COALESCE(%[1]sbrowser, hk_browser(%[1]suser_agent))", prefix), filterValue)
		}
		return fmt.Sprintf(" AND (%[1]sbrowser = ? OR (%[1]sbrowser IS NULL AND hk_browser(%[1]suser_agent) = ?))", prefix), []any{filterValue, filterValue}
	case "ai_bot":
		expr := fmt.Sprintf("hk_ai_bot(%suser_agent)", prefix)
		return compare(expr, filterValue)
	case "ai_bot_category":
		expr := fmt.Sprintf("hk_ai_bot_category(%suser_agent)", prefix)
		return compare(expr, filterValue)
	case "ai_source":
		switch strings.ToLower(strings.TrimSpace(filterValue)) {
		case "none", "(none)":
			if op == api.FilterNotEqual {
				return fmt.Sprintf(" AND hk_ai_source(%sreferrer) IS NOT NULL", prefix), nil
			}
			return fmt.Sprintf(" AND hk_ai_source(%sreferrer) IS NULL", prefix), nil
		}
		expr := fmt.Sprintf("hk_ai_source(%sreferrer)", prefix)
		return compare(expr, filterValue)
	case "language":
		expr := fmt.Sprintf("hk_language(%slanguage)", prefix)
		normalized := strings.ToLower(strings.TrimSpace(filterValue))
		if normalized != "" && normalized != "unspecified" && normalized != "(unspecified)" {
			if idx := strings.IndexAny(normalized, ",;_-"); idx >= 0 {
				normalized = normalized[:idx]
			}
			if normalized == "" || normalized == "*" {
				normalized = "(Unspecified)"
			}
		}
		return compare(expr, normalizeUnspecified(normalized))
	case "utm_campaign", "utm_content", "utm_medium", "utm_source", "utm_term":
		column := prefix + filterType
		if literalUTM {
			return compare(utmValueSQL(column), filterValue)
		}
		expr := fmt.Sprintf("COALESCE(NULLIF(TRIM(%s), ''), '(Unspecified)')", column)
		return compare(expr, normalizeUnspecified(filterValue))
	case "qr_code_id":
		id, err := uuid.Parse(strings.TrimSpace(filterValue))
		if err != nil {
			return " AND 1=0", nil
		}
		return compare(prefix+"qr_code_id", id.String())
	default:
		return "", nil
	}
}

func isDirectReferrer(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	return normalized == "direct" || normalized == "(direct)"
}

func isUnknownCountry(value string) bool {
	normalized := strings.ToLower(strings.TrimSpace(value))
	return normalized == "unknown" || normalized == "(unknown)"
}

func normalizeUnknown(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "unknown" || normalized == "(unknown)" {
		return "(Unknown)"
	}
	return value
}

func normalizeUnspecified(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "unspecified" || normalized == "(unspecified)" {
		return "(Unspecified)"
	}
	return value
}

func normalizeUnknownHost(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "unknown host" || normalized == "(unknown host)" {
		return "(Unknown Host)"
	}
	return value
}

func normalizeReferrerHostFilter(value string) string {
	normalized := strings.ToLower(strings.TrimSpace(value))
	if normalized == "direct" || normalized == "(direct)" {
		return "(Direct)"
	}
	return strings.TrimPrefix(normalized, "www.")
}

func referrerHostExpr(prefix string) string {
	return fmt.Sprintf(`CASE
		WHEN hk_external_referrer(%sreferrer, %ssite_id) IS NULL THEN NULL
		WHEN %sreferrer IS NULL OR NULLIF(TRIM(%sreferrer), '') IS NULL THEN '(Direct)'
		WHEN lower(%sreferrer) LIKE 'http%%' THEN regexp_replace(regexp_extract(lower(%sreferrer), 'https?://([^/:?#]+)', 1), '^www\.', '')
		ELSE regexp_replace(lower(TRIM(%sreferrer)), '^www\.', '')
	END`, prefix, prefix, prefix, prefix, prefix, prefix, prefix)
}
