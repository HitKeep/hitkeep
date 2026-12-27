package database

import (
	"cmp"
	"context"
	"database/sql"
	"errors"
	"fmt"
	"math"
	"slices"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
	json "hitkeep/jsonapi"
)

type ecommerceEventRecord struct {
	sessionID   uuid.UUID
	name        string
	timestamp   time.Time
	properties  []byte
	utmSource   string
	utmMedium   string
	utmCampaign string
	referrer    string
	device      string
	country     string
	city        string
	provider    string
	asn         string
}

type ecommerceItem struct {
	itemID   string
	itemName string
	quantity int
	price    float64
}

type ecommercePurchase struct {
	sessionID   uuid.UUID
	hasValue    bool
	refundID    string
	refund      bool
	timestamp   time.Time
	transaction string
	value       float64
	currency    string
	coupon      string
	items       []ecommerceItem
	utmSource   string
	utmMedium   string
	utmCampaign string
	referrer    string
}

type ecommerceCheckout struct {
	sessionID uuid.UUID
	timestamp time.Time
	items     []ecommerceItem
	city      string
	provider  string
	asn       string
}

type ecommerceDataset struct {
	purchases []ecommercePurchase
	checkouts []ecommerceCheckout
}

type ecommerceProductAccumulator struct {
	itemID       string
	itemName     string
	revenue      float64
	orders       int
	quantity     int
	lastPurchase int
}

type ecommerceSourceAccumulator struct {
	utmSource   string
	utmMedium   string
	utmCampaign string
	referrer    string
	revenue     float64
	orders      int
}

// ecommerceSignalEventNames lists every raw event name the ecommerce reports
// consume, including the aliases normalizeEcommerceEventName folds in.
var ecommerceSignalEventNames = []string{"purchase", "order_completed", "refund", "begin_checkout", "checkout_started"}

var ErrMixedEcommerceCurrencies = errors.New("ecommerce report contains more than one currency")

func normalizeEcommerceEventName(name string) string {
	switch strings.TrimSpace(strings.ToLower(name)) {
	case "order_completed":
		return "purchase"
	case "checkout_started":
		return "begin_checkout"
	case "product_viewed":
		return "view_item"
	default:
		return strings.TrimSpace(strings.ToLower(name))
	}
}

func (s *Store) GetEcommerceSummary(ctx context.Context, params api.EcommerceParams) (*api.EcommerceSummary, error) {
	dataset, err := s.loadEcommerceDataset(ctx, params)
	if err != nil {
		return nil, err
	}

	summary := &api.EcommerceSummary{
		Currency: "",
	}

	currencyCounts := map[string]int{}
	cityCounts := map[string]int{}
	providerCounts := map[string]int{}
	asnCounts := map[string]int{}
	// Both sides are scoped to this site's report window and filters. Anonymous
	// server events receive independent session IDs. Never try to re-link them
	// by transaction, source or visitor attributes.
	type checkoutSession struct {
		started   time.Time
		completed bool
	}
	sessions := make(map[uuid.UUID]checkoutSession)
	for _, checkout := range dataset.checkouts {
		if !matchesEcommerceItemFilter(checkout.items, params.ItemID, params.ItemName) {
			continue
		}
		summary.CheckoutStarts++
		incrementMetricCount(cityCounts, checkout.city)
		incrementMetricCount(providerCounts, checkout.provider)
		incrementMetricCount(asnCounts, checkout.asn)
		if checkout.sessionID != uuid.Nil {
			if previous, ok := sessions[checkout.sessionID]; !ok || checkout.timestamp.Before(previous.started) {
				sessions[checkout.sessionID] = checkoutSession{started: checkout.timestamp}
			}
		}
	}
	summary.CheckoutSessions = len(sessions)
	for _, purchase := range dataset.purchases {
		if !purchase.refund {
			summary.Orders++
			// Tied timestamps cannot establish order. Repeated purchases count
			// towards linkage but complete a checkout session only once.
			if session, ok := sessions[purchase.sessionID]; ok && purchase.timestamp.After(session.started) {
				summary.LinkedOrders++
				if !session.completed {
					summary.CompletedCheckoutSessions++
					session.completed = true
					sessions[purchase.sessionID] = session
				}
			}
		}
		summary.Revenue += purchase.value
		if purchase.currency != "" {
			currencyCounts[purchase.currency]++
		}
	}
	if summary.Orders > 0 {
		summary.AverageOrderValue = summary.Revenue / float64(summary.Orders)
		summary.OrderLinkageRate = new(100 * float64(summary.LinkedOrders) / float64(summary.Orders))
	}
	if summary.CheckoutSessions > 0 {
		summary.CheckoutCompletionRate = new(100 * float64(summary.CompletedCheckoutSessions) / float64(summary.CheckoutSessions))
	}
	if summary.CheckoutStarts > 0 {
		summary.CheckoutConversionRate = (float64(summary.Orders) / float64(summary.CheckoutStarts)) * 100
	}
	bestCount := 0
	for currency, count := range currencyCounts {
		if count > bestCount {
			bestCount = count
			summary.Currency = currency
		}
	}
	summary.TopCities = ecommerceMetricStats(cityCounts, params.Limit)
	summary.TopProviders = ecommerceMetricStats(providerCounts, params.Limit)
	summary.TopASNs = ecommerceMetricStats(asnCounts, params.Limit)

	return summary, nil
}

func (s *Store) GetEcommerceTimeSeries(ctx context.Context, params api.EcommerceParams) ([]api.EcommerceSeriesPoint, error) {
	dataset, err := s.loadEcommerceDataset(ctx, params)
	if err != nil {
		return nil, err
	}

	truncUnit := ecommerceTruncUnit(params.Start, params.End)
	revenueByBucket := make(map[time.Time]float64)
	ordersByBucket := make(map[time.Time]int)

	for _, purchase := range dataset.purchases {
		bucket := truncToUnit(purchase.timestamp, truncUnit)
		revenueByBucket[bucket] += purchase.value
		if !purchase.refund {
			ordersByBucket[bucket]++
		}
	}

	buckets := buildSeriesBuckets(params.Start, params.End, truncUnit)
	series := make([]api.EcommerceSeriesPoint, 0, len(buckets))
	for _, bucket := range buckets {
		series = append(series, api.EcommerceSeriesPoint{
			Time:    bucket,
			Revenue: revenueByBucket[bucket],
			Orders:  ordersByBucket[bucket],
		})
	}

	return series, nil
}

func (s *Store) GetEcommerceTopProducts(ctx context.Context, params api.EcommerceParams) ([]api.EcommerceProductStat, error) {
	dataset, err := s.loadEcommerceDataset(ctx, params)
	if err != nil {
		return nil, err
	}

	accumulators := map[string]*ecommerceProductAccumulator{}
	for index, purchase := range dataset.purchases {
		if len(purchase.items) == 0 {
			continue
		}
		for _, item := range purchase.items {
			key := ecommerceProductKey(item.itemID, item.itemName)
			acc, ok := accumulators[key]
			if !ok {
				acc = &ecommerceProductAccumulator{
					itemID:       item.itemID,
					itemName:     item.itemName,
					lastPurchase: -1,
				}
				accumulators[key] = acc
			}
			acc.quantity += item.quantity
			// All lines contribute their own quantities and prices, but a
			// purchase contributes at most one order to each product.
			if !purchase.refund && acc.lastPurchase != index {
				acc.orders++
				acc.lastPurchase = index
			}
			acc.revenue += float64(item.quantity) * item.price
		}
	}

	stats := make([]api.EcommerceProductStat, 0, len(accumulators))
	for _, acc := range accumulators {
		stats = append(stats, api.EcommerceProductStat{
			ItemID:   acc.itemID,
			ItemName: acc.itemName,
			Revenue:  acc.revenue,
			Orders:   acc.orders,
			Quantity: acc.quantity,
		})
	}

	slices.SortFunc(stats, func(left, right api.EcommerceProductStat) int {
		if left.Revenue == right.Revenue {
			if left.Orders == right.Orders {
				return cmp.Compare(left.ItemName, right.ItemName)
			}
			return cmp.Compare(right.Orders, left.Orders)
		}
		return cmp.Compare(right.Revenue, left.Revenue)
	})

	limit := normalizeEcommerceLimit(params.Limit)
	if len(stats) > limit {
		stats = stats[:limit]
	}

	if stats == nil {
		return []api.EcommerceProductStat{}, nil
	}
	return stats, nil
}

func (s *Store) GetEcommerceSources(ctx context.Context, params api.EcommerceParams) ([]api.EcommerceSourceStat, error) {
	dataset, err := s.loadEcommerceDataset(ctx, params)
	if err != nil {
		return nil, err
	}

	accumulators := map[string]*ecommerceSourceAccumulator{}
	for _, purchase := range dataset.purchases {
		key := strings.Join([]string{purchase.utmSource, purchase.utmMedium, purchase.utmCampaign, purchase.referrer}, "\x1f")
		acc, ok := accumulators[key]
		if !ok {
			acc = &ecommerceSourceAccumulator{
				utmSource:   purchase.utmSource,
				utmMedium:   purchase.utmMedium,
				utmCampaign: purchase.utmCampaign,
				referrer:    purchase.referrer,
			}
			accumulators[key] = acc
		}
		if !purchase.refund {
			acc.orders++
		}
		acc.revenue += purchase.value
	}

	stats := make([]api.EcommerceSourceStat, 0, len(accumulators))
	for _, acc := range accumulators {
		stats = append(stats, api.EcommerceSourceStat{
			UTMSource:   acc.utmSource,
			UTMMedium:   acc.utmMedium,
			UTMCampaign: acc.utmCampaign,
			Referrer:    acc.referrer,
			Revenue:     acc.revenue,
			Orders:      acc.orders,
		})
	}

	slices.SortFunc(stats, func(left, right api.EcommerceSourceStat) int {
		if left.Revenue == right.Revenue {
			if left.Orders == right.Orders {
				if left.UTMSource == right.UTMSource {
					return cmp.Compare(left.UTMCampaign, right.UTMCampaign)
				}
				return cmp.Compare(left.UTMSource, right.UTMSource)
			}
			return cmp.Compare(right.Orders, left.Orders)
		}
		return cmp.Compare(right.Revenue, left.Revenue)
	})

	limit := normalizeEcommerceLimit(params.Limit)
	if len(stats) > limit {
		stats = stats[:limit]
	}

	if stats == nil {
		return []api.EcommerceSourceStat{}, nil
	}
	return stats, nil
}

func (s *Store) loadEcommerceDataset(ctx context.Context, params api.EcommerceParams) (*ecommerceDataset, error) {
	records, err := s.listEcommerceEvents(ctx, params)
	if err != nil {
		return nil, err
	}

	dataset := &ecommerceDataset{
		purchases: []ecommercePurchase{},
		checkouts: []ecommerceCheckout{},
	}

	refunds := make(map[string]bool)
	currency := ""
	for _, record := range records {
		props := map[string]any{}
		if len(record.properties) > 0 {
			if err := json.Unmarshal(record.properties, &props); err != nil {
				continue
			}
		}

		switch normalizeEcommerceEventName(record.name) {
		case "purchase", "refund":
			purchase, ok := normalizeEcommercePurchase(record.timestamp, record, props)
			if !ok {
				continue
			}
			if normalizeEcommerceEventName(record.name) == "refund" {
				refundID, _ := firstString(props["refund_id"])
				if purchase.transaction == "" || refundID == "" || purchase.currency == "" || purchase.value <= 0 || math.IsNaN(purchase.value) || math.IsInf(purchase.value, 0) {
					continue
				}
				key := purchase.transaction + "\x00" + refundID + "\x00" + purchase.currency
				if refunds[key] {
					continue
				}
				refunds[key] = true
				purchase.refund = true
				purchase.refundID = refundID
				purchase.value = -purchase.value
				purchase.items = normalizeEcommerceRefundItems(props)
				for index := range purchase.items {
					purchase.items[index].quantity = -purchase.items[index].quantity
				}
			}
			if !matchesEcommerceItemFilter(purchase.items, params.ItemID, params.ItemName) {
				continue
			}
			if purchase.currency != "" {
				if currency != "" && currency != purchase.currency {
					return nil, ErrMixedEcommerceCurrencies
				}
				currency = purchase.currency
			}
			dataset.purchases = append(dataset.purchases, purchase)
		case "begin_checkout":
			checkout := ecommerceCheckout{
				sessionID: record.sessionID,
				timestamp: record.timestamp,
				items:     normalizeEcommerceItems(props),
				city:      record.city,
				provider:  record.provider,
				asn:       record.asn,
			}
			dataset.checkouts = append(dataset.checkouts, checkout)
		}
	}

	return dataset, nil
}

// Matches ecommerceSignalEventNames — view_item/add_to_cart/product_viewed are
// never consumed by loadEcommerceDataset, so excluding them avoids fetching and
// JSON-unmarshaling high-volume browsing events.
const ecommerceEventsFilterSQL = `('purchase', 'order_completed', 'refund', 'begin_checkout', 'checkout_started')`

func (s *Store) listEcommerceEvents(ctx context.Context, params api.EcommerceParams) ([]ecommerceEventRecord, error) {
	filterSQL, filterArgs := buildHitFilters(params.Filters, "h")

	withParts := []string{
		`scoped_events AS MATERIALIZED (
			SELECT session_id, name, timestamp, properties
			FROM events
			WHERE site_id = ? AND timestamp >= ? AND timestamp <= ?
				AND name IN ` + ecommerceEventsFilterSQL + `
		)`,
		`event_scope AS MATERIALIZED (
			SELECT DISTINCT session_id FROM scoped_events
		)`,
	}
	args := []any{params.SiteID, params.Start, params.End}

	hitScopeCTE := "event_scope"
	joinScope := ""
	if len(params.Filters) > 0 {
		withParts = append(withParts, fmt.Sprintf(`
		session_scope AS MATERIALIZED (
			SELECT DISTINCT h.session_id
			FROM hits h
			SEMI JOIN event_scope es ON es.session_id = h.session_id
			WHERE h.site_id = ? AND h.timestamp <= ?%s
		)`, filterSQL))
		args = append(args, params.SiteID, params.End)
		args = append(args, filterArgs...)
		hitScopeCTE = "session_scope"
		joinScope = "SEMI JOIN session_scope ss ON ss.session_id = e.session_id"
	}

	withParts = append(withParts, fmt.Sprintf(`
		scoped_hits AS MATERIALIZED (
			SELECT
				h.site_id,
				h.session_id,
				h.timestamp,
				h.utm_source,
				h.utm_medium,
				h.utm_campaign,
				h.referrer,
				COALESCE(h.device_type, hk_device(h.user_agent, h.viewport_width)) AS device_type,
				h.country_code,
				h.city,
				h.provider,
				h.asn,
				h.asn_org
			FROM hits h
			SEMI JOIN %s hs ON hs.session_id = h.session_id
			WHERE h.site_id = ? AND h.timestamp <= ?
		),
		hit_referrers AS MATERIALIZED (
			SELECT referrer, hk_external_referrer(referrer, site_id) AS referrer_name
			FROM (SELECT DISTINCT referrer, site_id FROM scoped_hits)
		),
		session_attrs AS (
			SELECT
				h.session_id,
				arg_min(COALESCE(NULLIF(TRIM(h.utm_source), ''), '(Unspecified)'), h.timestamp) AS utm_source,
				arg_min(COALESCE(NULLIF(TRIM(h.utm_medium), ''), '(Unspecified)'), h.timestamp) AS utm_medium,
				arg_min(COALESCE(NULLIF(TRIM(h.utm_campaign), ''), '(Unspecified)'), h.timestamp) AS utm_campaign,
				arg_min(r.referrer_name, h.timestamp) AS referrer,
				arg_min(h.device_type, h.timestamp) AS device,
				arg_min(hk_country(h.country_code), h.timestamp) AS country,
				arg_min(COALESCE(NULLIF(TRIM(h.city), ''), '(Unknown)'), h.timestamp) AS city,
				arg_min(COALESCE(NULLIF(TRIM(h.provider), ''), '(Unknown)'), h.timestamp) AS provider,
				arg_min(hk_asn(h.asn, h.asn_org), h.timestamp) AS asn
			FROM scoped_hits h
			LEFT JOIN hit_referrers r ON r.referrer IS NOT DISTINCT FROM h.referrer
			GROUP BY h.session_id
		)`, hitScopeCTE))
	args = append(args, params.SiteID, params.End)

	// #nosec G201 -- query fragments are assembled from fixed internal SQL templates plus parameterized filter clauses.
	query := fmt.Sprintf(`
		WITH %s
		SELECT
			e.session_id,
			e.name,
			e.timestamp,
			e.properties,
			sa.utm_source,
			sa.utm_medium,
			sa.utm_campaign,
			sa.referrer,
			sa.device,
			sa.country,
			sa.city,
			sa.provider,
			sa.asn
		FROM scoped_events e
		%s
		LEFT JOIN session_attrs sa ON sa.session_id = e.session_id
		ORDER BY e.timestamp
	`, strings.Join(withParts, ","), joinScope)

	rows, err := s.db.QueryContext(ctx, query, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()

	records := []ecommerceEventRecord{}
	for rows.Next() {
		var (
			record                ecommerceEventRecord
			rawProps              any
			utmSource, utmMedium  sql.NullString
			utmCampaign, referrer sql.NullString
			device, country       sql.NullString
			city, provider, asn   sql.NullString
		)
		if err := rows.Scan(
			&record.sessionID,
			&record.name,
			&record.timestamp,
			&rawProps,
			&utmSource,
			&utmMedium,
			&utmCampaign,
			&referrer,
			&device,
			&country,
			&city,
			&provider,
			&asn,
		); err != nil {
			return nil, err
		}
		properties, err := normalizeJSONScanValue(rawProps)
		if err != nil {
			return nil, err
		}
		record.properties = properties
		record.utmSource = nullStringOrDefault(utmSource, "(Unspecified)")
		record.utmMedium = nullStringOrDefault(utmMedium, "(Unspecified)")
		record.utmCampaign = nullStringOrDefault(utmCampaign, "(Unspecified)")
		record.referrer = nullStringOrDefault(referrer, "(Direct)")
		record.device = nullStringOrDefault(device, "(Unknown)")
		record.country = nullStringOrDefault(country, "(Unknown)")
		record.city = nullStringOrDefault(city, "(Unknown)")
		record.provider = nullStringOrDefault(provider, "(Unknown)")
		record.asn = nullStringOrDefault(asn, "(Unknown)")
		records = append(records, record)
	}

	if err := rows.Err(); err != nil {
		return nil, err
	}

	return records, nil
}

func normalizeJSONScanValue(value any) ([]byte, error) {
	switch typed := value.(type) {
	case nil:
		return nil, nil
	case []byte:
		return typed, nil
	case string:
		return []byte(typed), nil
	default:
		encoded, err := json.Marshal(typed)
		if err != nil {
			return nil, fmt.Errorf("marshal scanned json value: %w", err)
		}
		return encoded, nil
	}
}

func normalizeEcommercePurchase(timestamp time.Time, record ecommerceEventRecord, props map[string]any) (ecommercePurchase, bool) {
	items := normalizeEcommerceItems(props)
	value, ok := firstFloat(props["value"], props["amount"])
	if !ok {
		value = 0
	}
	transaction, _ := firstString(props["transaction_id"], props["order_id"])
	currency, _ := firstString(props["currency"])
	coupon, _ := firstString(props["coupon"])

	return ecommercePurchase{
		sessionID:   record.sessionID,
		hasValue:    ok,
		timestamp:   timestamp,
		transaction: transaction,
		value:       value,
		currency:    strings.ToUpper(currency),
		coupon:      coupon,
		items:       items,
		utmSource:   record.utmSource,
		utmMedium:   record.utmMedium,
		utmCampaign: record.utmCampaign,
		referrer:    record.referrer,
	}, true
}

func normalizeEcommerceItems(props map[string]any) []ecommerceItem {
	items := make([]ecommerceItem, 0, 4)
	if rawItems, ok := props["items"].([]any); ok {
		for _, rawItem := range rawItems {
			itemMap, ok := rawItem.(map[string]any)
			if !ok {
				continue
			}
			item := normalizeEcommerceItem(itemMap)
			if item.itemID == "" && item.itemName == "" {
				continue
			}
			items = append(items, item)
		}
	}
	if len(items) > 0 {
		return items
	}

	item := normalizeEcommerceItem(props)
	if item.itemID == "" && item.itemName == "" {
		return []ecommerceItem{}
	}
	return []ecommerceItem{item}
}

func normalizeEcommerceRefundItems(props map[string]any) []ecommerceItem {
	items := []ecommerceItem{}
	rawItems, _ := props["items"].([]any)
	for _, raw := range rawItems {
		item, ok := raw.(map[string]any)
		if !ok {
			continue
		}
		quantity, ok := firstInt(item["quantity"])
		if !ok || quantity <= 0 {
			continue
		}
		normalized := normalizeEcommerceItem(item)
		if normalized.itemID != "" || normalized.itemName != "" {
			items = append(items, normalized)
		}
	}
	return items
}

func normalizeEcommerceItem(props map[string]any) ecommerceItem {
	itemID, _ := firstString(props["item_id"], props["product_id"])
	itemName, _ := firstString(props["item_name"], props["product_name"])
	price, _ := firstFloat(props["price"], props["value"], props["amount"])
	quantity, ok := firstInt(props["quantity"])
	if !ok || quantity < 1 {
		quantity = 1
	}

	return ecommerceItem{
		itemID:   itemID,
		itemName: itemName,
		quantity: quantity,
		price:    price,
	}
}

func matchesEcommerceItemFilter(items []ecommerceItem, itemID, itemName string) bool {
	normalizedItemID := strings.TrimSpace(strings.ToLower(itemID))
	normalizedItemName := strings.TrimSpace(strings.ToLower(itemName))
	if normalizedItemID == "" && normalizedItemName == "" {
		return true
	}

	for _, item := range items {
		if normalizedItemID != "" && strings.TrimSpace(strings.ToLower(item.itemID)) == normalizedItemID {
			return true
		}
		if normalizedItemName != "" && strings.TrimSpace(strings.ToLower(item.itemName)) == normalizedItemName {
			return true
		}
	}

	return false
}

func ecommerceTruncUnit(start, end time.Time) string {
	return truncUnitForRange(start, end)
}

func normalizeEcommerceLimit(limit int) int {
	switch {
	case limit <= 0:
		return 10
	case limit > 50:
		return 50
	default:
		return limit
	}
}

func incrementMetricCount(counts map[string]int, name string) {
	name = strings.TrimSpace(name)
	if name == "" {
		name = "(Unknown)"
	}
	counts[name]++
}

func ecommerceMetricStats(counts map[string]int, limit int) []api.MetricStat {
	stats := make([]api.MetricStat, 0, len(counts))
	for name, value := range counts {
		stats = append(stats, api.MetricStat{Name: name, Value: value})
	}
	slices.SortFunc(stats, func(left, right api.MetricStat) int {
		if left.Value == right.Value {
			return cmp.Compare(left.Name, right.Name)
		}
		return cmp.Compare(right.Value, left.Value)
	})
	limit = normalizeEcommerceLimit(limit)
	if len(stats) > limit {
		stats = stats[:limit]
	}
	if stats == nil {
		return []api.MetricStat{}
	}
	return stats
}

func ecommerceProductKey(itemID, itemName string) string {
	switch {
	case itemID != "":
		return "id:" + itemID
	case itemName != "":
		return "name:" + itemName
	default:
		return "unknown"
	}
}

func nullStringOrDefault(value sql.NullString, fallback string) string {
	if value.Valid && strings.TrimSpace(value.String) != "" {
		return value.String
	}
	return fallback
}

func firstString(values ...any) (string, bool) {
	for _, value := range values {
		switch typed := value.(type) {
		case string:
			trimmed := strings.TrimSpace(typed)
			if trimmed != "" {
				return trimmed, true
			}
		}
	}
	return "", false
}

type float64Provider interface {
	Float64() (float64, error)
}

type int64Provider interface {
	Int64() (int64, error)
}

func firstFloat(values ...any) (float64, bool) {
	for _, value := range values {
		switch typed := value.(type) {
		case float64:
			return typed, true
		case float32:
			return float64(typed), true
		case int:
			return float64(typed), true
		case int64:
			return float64(typed), true
		case int32:
			return float64(typed), true
		case float64Provider:
			parsed, err := typed.Float64()
			if err == nil {
				return parsed, true
			}
		}
	}
	return 0, false
}

func firstInt(values ...any) (int, bool) {
	for _, value := range values {
		switch typed := value.(type) {
		case int:
			return typed, true
		case int64:
			return int(typed), true
		case int32:
			return int(typed), true
		case float64:
			return int(typed), true
		case float32:
			return int(typed), true
		case int64Provider:
			parsed, err := typed.Int64()
			if err == nil {
				return int(parsed), true
			}
		}
	}
	return 0, false
}
