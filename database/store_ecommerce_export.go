package database

import (
	"context"
	"encoding/csv"
	"io"
	"strconv"
	"time"

	"hitkeep/api"
	"hitkeep/exportfmt"
)

// EcommerceTransactions holds the same filtered purchases and deduplicated
// refunds that contributed to the revenue series.
type EcommerceTransactions []ecommercePurchase

func (s *Store) GetEcommerceTransactions(ctx context.Context, params api.EcommerceParams) (EcommerceTransactions, error) {
	data, err := s.loadEcommerceDataset(ctx, params)
	if err != nil {
		return nil, err
	}
	return data.purchases, nil
}

func (rows EcommerceTransactions) WriteDelimited(ctx context.Context, w io.Writer, delimiter rune) error {
	writer := csv.NewWriter(w)
	writer.Comma = delimiter
	if err := writer.Write([]string{"timestamp", "transaction_id", "type", "refund_id", "amount", "currency", "utm_source", "utm_medium", "utm_campaign", "referrer"}); err != nil {
		return err
	}
	for _, row := range rows {
		if err := ctx.Err(); err != nil {
			return err
		}
		kind := "purchase"
		if row.refund {
			kind = "refund"
		}
		amount := ""
		if row.hasValue {
			amount = strconv.FormatFloat(row.value, 'f', -1, 64)
		}
		if err := writer.Write([]string{
			row.timestamp.UTC().Format(time.RFC3339Nano),
			exportfmt.SpreadsheetText(row.transaction), kind, exportfmt.SpreadsheetText(row.refundID), amount,
			exportfmt.SpreadsheetText(row.currency), exportfmt.SpreadsheetText(row.utmSource), exportfmt.SpreadsheetText(row.utmMedium),
			exportfmt.SpreadsheetText(row.utmCampaign), exportfmt.SpreadsheetText(row.referrer),
		}); err != nil {
			return err
		}
	}
	writer.Flush()
	return writer.Error()
}
