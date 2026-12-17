package takeout

import (
	"context"
	"fmt"
	"strings"

	"github.com/google/uuid"
)

type qrScope struct {
	id     uuid.UUID
	shared bool
}

func (s *TakeoutService) ExportQRCodeData(ctx context.Context, siteID, qrCodeID uuid.UUID, format string) (string, error) {
	return s.exportQR(ctx, siteID, qrScope{id: qrCodeID}, format)
}

func (s *TakeoutService) ExportSharedQRCodeData(ctx context.Context, siteID, qrCodeID uuid.UUID, format string) (string, error) {
	return s.exportQR(ctx, siteID, qrScope{id: qrCodeID, shared: true}, format)
}

func (s *TakeoutService) exportQR(ctx context.Context, siteID uuid.UUID, scope qrScope, format string) (string, error) {
	plan, err := s.prepareTakeout(ctx, uuid.Nil, siteID)
	if err != nil {
		return "", err
	}
	for i := range plan.sources {
		plan.sources[i].Source.QR = &scope
	}
	return s.exportData(ctx, plan, format)
}

// The same explicit definition and link metadata are used in site, account
// and private campaign downloads. Redirect and share credentials stay local.
func qrCodeTakeoutSelect(where string) string {
	return `SELECT 'qr_code' AS record_type, id, site_id, name, destination_url,
		utm_source, utm_medium, utm_campaign, utm_term, utm_content,
		custom_params_json, style_json, created_at, updated_at, archived_at
		FROM qr_codes WHERE ` + where
}

func qrShareTakeoutSelect(where string) string {
	return `SELECT 'qr_code_share_link' AS record_type, qr_code_id, site_id,
		created_at, revoked_at FROM qr_code_share_links WHERE ` + where
}

func qrTakeoutSelect(source takeoutQuerySource) string {
	where := source.WhereClause
	definition := fmt.Sprintf("%s AND id = '%s'", where, source.QR.id)
	campaign := fmt.Sprintf("%s AND qr_code_id = '%s'", where, source.QR.id)
	var selects []string
	if source.IncludeControl {
		if source.QR.shared {
			selects = append(selects, `SELECT 'qr_code' AS record_type, name, destination_url,
				utm_source, utm_medium, utm_campaign, utm_term, utm_content
				FROM qr_codes WHERE `+definition)
		} else {
			selects = append(selects, qrCodeTakeoutSelect(definition), qrAssetTakeoutSelect(campaign), qrShareTakeoutSelect(campaign))
		}
	}
	if source.IncludeAnalytics {
		sessions := where + " AND session_id IN (SELECT session_id FROM hits WHERE " + campaign + ")"
		if source.QR.shared {
			// Explicit public columns protect internal identifiers even as tables evolve.
			selects = append(selects,
				`SELECT 'hit' AS record_type, timestamp, path, hostname, referrer, country_code,
					region, city, device_type, browser, language, is_unique, utm_source, utm_medium,
					utm_campaign, utm_term, utm_content, status_code, v.visible_ms
					FROM hits h LEFT JOIN page_visible_time v USING (site_id, page_id) WHERE `+campaign,
				`SELECT 'qr_code_open' AS record_type, timestamp, referrer, country_code, region, city
					FROM qr_code_opens WHERE `+campaign,
				"SELECT 'event' AS record_type, name, timestamp FROM events WHERE "+sessions,
				`SELECT 'web_vital' AS record_type, metric, value, rating, path, timestamp
					FROM web_vitals WHERE `+sessions,
			)
		} else {
			selects = append(selects,
				takeoutHitSelect+" WHERE "+campaign,
				"SELECT 'qr_code_open' AS record_type, * FROM qr_code_opens WHERE "+campaign,
				"SELECT 'event' AS record_type, * FROM events WHERE "+sessions,
				"SELECT 'web_vital' AS record_type, * FROM web_vitals WHERE "+sessions,
			)
		}
	}
	return strings.Join(selects, "\nUNION ALL BY NAME\n")
}
