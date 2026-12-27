package database

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/api"
)

type testFloatNumber float64

func (n testFloatNumber) Float64() (float64, error) {
	return float64(n), nil
}

type testIntNumber int64

func (n testIntNumber) Int64() (int64, error) {
	return int64(n), nil
}

func TestEcommerceNumericHelpersUseCapabilities(t *testing.T) {
	t.Parallel()
	if got, ok := firstFloat(testFloatNumber(12.5)); !ok || got != 12.5 {
		t.Fatalf("firstFloat capability = (%v, %v), want (12.5, true)", got, ok)
	}
	if got, ok := firstInt(testIntNumber(7)); !ok || got != 7 {
		t.Fatalf("firstInt capability = (%v, %v), want (7, true)", got, ok)
	}
}

func TestCheckoutCompletionDistinguishesEqualEventRatios(t *testing.T) {
	t.Parallel()
	store := newSharedTestFixtureStore(t)
	ctx := t.Context()
	owner, err := store.CreateUser(ctx, "checkout@test.dev", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, owner, "checkout.test")
	if err != nil {
		t.Fatal(err)
	}
	day := time.Date(2026, 9, 1, 0, 0, 0, 0, time.UTC)
	var events []*api.Event
	add := func(session uuid.UUID, name string, at time.Time) {
		events = append(events, &api.Event{
			SiteID: site.ID, SessionID: session, Name: name, Timestamp: at,
			Properties: map[string]any{"currency": "EUR", "value": 10, "transaction_id": "same-id"},
		})
	}
	for cohort := range 2 {
		start := day.AddDate(0, 0, cohort)
		for index := range 40 {
			id := uuid.New()
			add(id, "begin_checkout", start)
			if index < 10 {
				if cohort == 1 {
					id = uuid.New()
				}
				add(id, "purchase", start.Add(time.Minute))
			}
		}
	}
	start := day.AddDate(0, 0, 2)
	id := uuid.New()
	add(id, "begin_checkout", start)
	add(id, "checkout_started", start.Add(2*time.Minute))
	add(id, "purchase", start.Add(time.Minute))
	add(id, "order_completed", start.Add(3*time.Minute))
	add(id, "purchase", start) // Simultaneous events have no known order.
	add(uuid.Nil, "begin_checkout", start)
	add(uuid.Nil, "purchase", start.Add(time.Minute))
	add(uuid.New(), "purchase", start.Add(time.Minute)) // Anonymous order.
	other := uuid.New()
	add(other, "purchase", start)
	add(other, "begin_checkout", start.Add(time.Minute))
	add(other, "purchase", start.Add(2*time.Hour))
	earlier := uuid.New()
	add(earlier, "begin_checkout", start.Add(-time.Minute))
	add(earlier, "purchase", start.Add(time.Minute))
	if err := store.CreateEventsBulk(ctx, events); err != nil {
		t.Fatal(err)
	}
	summary := func(from time.Time) *api.EcommerceSummary {
		t.Helper()
		s, err := store.GetEcommerceSummary(ctx, api.EcommerceParams{SiteID: site.ID, Start: from, End: from.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	for cohort, want := range []int{10, 0} {
		s := summary(day.AddDate(0, 0, cohort))
		if s.CheckoutStarts != 40 || s.Orders != 10 || s.CheckoutConversionRate != 25 || s.CheckoutSessions != 40 || s.CompletedCheckoutSessions != want || s.LinkedOrders != want ||
			s.CheckoutCompletionRate == nil || *s.CheckoutCompletionRate != float64(want)*2.5 || s.OrderLinkageRate == nil || *s.OrderLinkageRate != float64(want)*10 {
			t.Fatalf("cohort %d: %+v", cohort, s)
		}
	}
	s := summary(start)
	if s.CheckoutStarts != 4 || s.CheckoutSessions != 2 || s.CompletedCheckoutSessions != 1 || s.Orders != 7 || s.LinkedOrders != 2 || s.CheckoutConversionRate != 175 ||
		s.CheckoutCompletionRate == nil || *s.CheckoutCompletionRate != 50 || s.OrderLinkageRate == nil || *s.OrderLinkageRate != 200.0/7 {
		t.Fatalf("duplicates, reversed steps, missing IDs or cross-window orders: %+v", s)
	}
	s = summary(start.Add(2 * time.Hour))
	if s.CheckoutCompletionRate != nil || s.CheckoutConversionRate != 0 || s.OrderLinkageRate == nil || *s.OrderLinkageRate != 0 {
		t.Fatalf("orders without starts: %+v", s)
	}
	s = summary(start.Add(4 * time.Hour))
	if s.CheckoutCompletionRate != nil || s.OrderLinkageRate != nil {
		t.Fatalf("no observations: %+v", s)
	}
}

func TestGetEcommerceSummaryAndBreakdowns(t *testing.T) {
	t.Parallel()
	store := newSharedTestFixtureStore(t)

	ctx := context.Background()
	userID, err := store.CreateUser(ctx, "ecommerce@test.dev", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "shop.test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	firstSession := uuid.New()
	secondSession := uuid.New()
	firstDay := time.Date(2026, 3, 5, 10, 0, 0, 0, time.UTC)
	secondDay := firstDay.Add(24 * time.Hour)
	isUnique := true
	city := "Berlin"
	provider := "Hetzner Online GmbH"
	asn := 24940
	asnOrg := "Hetzner Online GmbH"

	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:        site.ID,
		SessionID:     firstSession,
		PageID:        uuid.New(),
		Path:          "/pricing",
		Timestamp:     firstDay,
		Referrer:      new("https://www.google.com"),
		ViewportWidth: new(1440),
		CountryCode:   new("US"),
		City:          &city,
		Provider:      &provider,
		ASN:           &asn,
		ASNOrg:        &asnOrg,
		UTMSource:     new("google"),
		UTMMedium:     new("cpc"),
		UTMCampaign:   new("spring-launch"),
		IsUnique:      &isUnique,
	}); err != nil {
		t.Fatalf("create first hit: %v", err)
	}

	if err := store.CreateHit(ctx, &api.Hit{
		SiteID:        site.ID,
		SessionID:     secondSession,
		PageID:        uuid.New(),
		Path:          "/checkout",
		Timestamp:     secondDay,
		ViewportWidth: new(390),
		CountryCode:   new("DE"),
		City:          &city,
		Provider:      &provider,
		ASN:           &asn,
		ASNOrg:        &asnOrg,
		UTMSource:     new("newsletter"),
		UTMMedium:     new("email"),
		UTMCampaign:   new("march-digest"),
		IsUnique:      &isUnique,
	}); err != nil {
		t.Fatalf("create second hit: %v", err)
	}

	if err := store.CreateEvent(ctx, &api.Event{
		SiteID:    site.ID,
		SessionID: firstSession,
		Name:      "begin_checkout",
		Timestamp: firstDay.Add(15 * time.Minute),
		Properties: map[string]any{
			"items": []map[string]any{
				{"item_id": "pro-plan", "item_name": "Pro Plan", "quantity": 1, "price": 120.0},
			},
		},
	}); err != nil {
		t.Fatalf("create checkout event: %v", err)
	}

	if err := store.CreateEvent(ctx, &api.Event{
		SiteID:    site.ID,
		SessionID: firstSession,
		Name:      "purchase",
		Timestamp: firstDay.Add(30 * time.Minute),
		Properties: map[string]any{
			"transaction_id": "ord_1001",
			"value":          120.0,
			"currency":       "USD",
			"coupon":         "SPRING25",
			"items": []map[string]any{
				{"item_id": "pro-plan", "item_name": "Pro Plan", "quantity": 1, "price": 120.0},
			},
		},
	}); err != nil {
		t.Fatalf("create purchase event: %v", err)
	}

	if err := store.CreateEvent(ctx, &api.Event{
		SiteID:    site.ID,
		SessionID: secondSession,
		Name:      "checkout_started",
		Timestamp: secondDay.Add(20 * time.Minute),
		Properties: map[string]any{
			"items": []map[string]any{
				{"product_id": "starter-plan", "product_name": "Starter Plan", "quantity": 2, "price": 30.0},
			},
		},
	}); err != nil {
		t.Fatalf("create alias checkout event: %v", err)
	}

	if err := store.CreateEvent(ctx, &api.Event{
		SiteID:    site.ID,
		SessionID: secondSession,
		Name:      "order_completed",
		Timestamp: secondDay.Add(40 * time.Minute),
		Properties: map[string]any{
			"order_id": "ord_1002",
			"amount":   60.0,
			"currency": "USD",
			"items": []map[string]any{
				{"product_id": "starter-plan", "product_name": "Starter Plan", "quantity": 2, "price": 30.0},
			},
		},
	}); err != nil {
		t.Fatalf("create alias purchase event: %v", err)
	}

	params := api.EcommerceParams{
		SiteID: site.ID,
		Start:  firstDay.Add(-24 * time.Hour),
		End:    secondDay.Add(24 * time.Hour),
		Limit:  10,
	}

	summary, err := store.GetEcommerceSummary(ctx, params)
	if err != nil {
		t.Fatalf("get ecommerce summary: %v", err)
	}
	if summary.Orders != 2 {
		t.Fatalf("expected 2 orders, got %d", summary.Orders)
	}
	if summary.CheckoutStarts != 2 {
		t.Fatalf("expected 2 checkout starts, got %d", summary.CheckoutStarts)
	}
	if summary.Revenue != 180 {
		t.Fatalf("expected revenue 180, got %f", summary.Revenue)
	}
	if summary.Currency != "USD" {
		t.Fatalf("expected USD currency, got %q", summary.Currency)
	}
	if len(summary.TopCities) != 1 || summary.TopCities[0].Name != "Berlin" || summary.TopCities[0].Value != 2 {
		t.Fatalf("expected Berlin checkout city aggregate, got %+v", summary.TopCities)
	}
	if len(summary.TopProviders) != 1 || summary.TopProviders[0].Name != "Hetzner Online GmbH" || summary.TopProviders[0].Value != 2 {
		t.Fatalf("expected Hetzner checkout provider aggregate, got %+v", summary.TopProviders)
	}
	if len(summary.TopASNs) != 1 || summary.TopASNs[0].Name != "AS24940 Hetzner Online GmbH" || summary.TopASNs[0].Value != 2 {
		t.Fatalf("expected Hetzner checkout ASN aggregate, got %+v", summary.TopASNs)
	}

	googleSummary, err := store.GetEcommerceSummary(ctx, api.EcommerceParams{
		SiteID:  site.ID,
		Start:   params.Start,
		End:     params.End,
		Filters: []api.Filter{{Type: "utm_source", Value: "google"}},
	})
	if err != nil {
		t.Fatalf("get filtered summary: %v", err)
	}
	if googleSummary.Orders != 1 || googleSummary.Revenue != 120 || googleSummary.CheckoutSessions != 1 || googleSummary.LinkedOrders != 1 {
		t.Fatalf("expected google filtered summary to be 1 order / 120 revenue, got %+v", googleSummary)
	}

	paramsWithRules := params
	paramsWithRules.Filters = []api.Filter{{Type: "utm_source", Operator: api.FilterContains, Value: "OOG"}, {Type: "utm_source", Operator: api.FilterNotContains, Value: "preview"}}
	scoped, err := store.GetEcommerceSummary(ctx, paramsWithRules)
	if err != nil || scoped.Orders != googleSummary.Orders || scoped.Revenue != googleSummary.Revenue {
		t.Fatalf("operator-scoped orders: %+v err=%v", scoped, err)
	}

	itemSummary, err := store.GetEcommerceSummary(ctx, api.EcommerceParams{
		SiteID:   site.ID,
		Start:    params.Start,
		End:      params.End,
		ItemID:   "starter-plan",
		ItemName: "",
	})
	if err != nil {
		t.Fatalf("get item filtered summary: %v", err)
	}
	if itemSummary.Orders != 1 || itemSummary.Revenue != 60 || itemSummary.CompletedCheckoutSessions != 1 || itemSummary.LinkedOrders != 1 {
		t.Fatalf("expected starter-plan summary to be 1 order / 60 revenue, got %+v", itemSummary)
	}

	series, err := store.GetEcommerceTimeSeries(ctx, params)
	if err != nil {
		t.Fatalf("get ecommerce timeseries: %v", err)
	}
	if len(series) < 2 {
		t.Fatalf("expected at least 2 series points, got %d", len(series))
	}
	var sawFirstDay, sawSecondDay bool
	for _, point := range series {
		switch point.Time.Format("2006-01-02") {
		case "2026-03-05":
			sawFirstDay = true
			if point.Orders != 1 || point.Revenue != 120 {
				t.Fatalf("expected first day 1 order / 120 revenue, got %+v", point)
			}
		case "2026-03-06":
			sawSecondDay = true
			if point.Orders != 1 || point.Revenue != 60 {
				t.Fatalf("expected second day 1 order / 60 revenue, got %+v", point)
			}
		}
	}
	if !sawFirstDay || !sawSecondDay {
		t.Fatalf("expected both days in series, got %+v", series)
	}

	products, err := store.GetEcommerceTopProducts(ctx, params)
	if err != nil {
		t.Fatalf("get top products: %v", err)
	}
	if len(products) != 2 {
		t.Fatalf("expected 2 products, got %d", len(products))
	}
	if products[0].ItemID != "pro-plan" || products[0].Revenue != 120 {
		t.Fatalf("expected pro-plan to lead, got %+v", products[0])
	}
	if products[1].ItemID != "starter-plan" || products[1].Quantity != 2 {
		t.Fatalf("expected starter-plan quantity 2, got %+v", products[1])
	}

	sources, err := store.GetEcommerceSources(ctx, params)
	if err != nil {
		t.Fatalf("get ecommerce sources: %v", err)
	}
	if len(sources) != 2 {
		t.Fatalf("expected 2 source rows, got %d", len(sources))
	}
	if sources[0].UTMSource != "google" || sources[0].Revenue != 120 {
		t.Fatalf("expected google source to lead, got %+v", sources[0])
	}
}

func TestEcommerceProductCountsOrderOnceAcrossLines(t *testing.T) {
	t.Parallel()
	store := newSharedTestFixtureStore(t)
	ctx := t.Context()
	user, err := store.CreateUser(ctx, "cart-lines@test.dev", "hash")
	if err != nil {
		t.Fatal(err)
	}
	site, err := store.CreateSite(ctx, user, "cart-lines.test")
	if err != nil {
		t.Fatal(err)
	}
	start := time.Date(2026, 10, 20, 10, 0, 0, 0, time.UTC)
	session := uuid.New()
	events := []*api.Event{
		{
			ID: uuid.New(), SiteID: site.ID, SessionID: session, Name: "purchase", Timestamp: start,
			Properties: map[string]any{
				"transaction_id": "order1", "currency": "EUR", "value": 45,
				"items": []map[string]any{
					{"item_id": "77", "quantity": 2, "price": 10},
					{"item_id": "77", "quantity": 1, "price": 25},
				},
			},
		},
		{
			ID: uuid.New(), SiteID: site.ID, SessionID: session, Name: "refund", Timestamp: start.Add(time.Hour),
			Properties: map[string]any{
				"transaction_id": "order1", "refund_id": "202", "currency": "EUR", "value": 10,
				"items": []map[string]any{{"item_id": "77", "quantity": 1, "price": 10}},
			},
		},
	}
	for _, want := range []int{2, 0} {
		inserted, err := store.CreateEventsBulkIdempotent(ctx, events)
		if err != nil || len(inserted) != want {
			t.Fatalf("ingest inserted %d events, want %d: %v", len(inserted), want, err)
		}
	}
	params := api.EcommerceParams{SiteID: site.ID, Start: start, End: start.Add(2 * time.Hour)}
	summary, err := store.GetEcommerceSummary(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if summary.Orders != 1 || summary.Revenue != 35 || summary.Currency != "EUR" {
		t.Fatalf("partially refunded order: %+v", summary)
	}
	products, err := store.GetEcommerceTopProducts(ctx, params)
	if err != nil {
		t.Fatal(err)
	}
	if len(products) != 1 || products[0].ItemID != "77" || products[0].Orders != 1 || products[0].Quantity != 2 || products[0].Revenue != 35 {
		t.Fatalf("partially refunded product: %+v", products)
	}
}

func TestGetEcommerceSummaryWithoutPurchasesLeavesCurrencyEmpty(t *testing.T) {
	t.Parallel()

	store := newSharedTestFixtureStore(t)

	ctx := context.Background()
	userID, err := store.CreateUser(ctx, "empty-ecommerce@test.dev", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}
	site, err := store.CreateSite(ctx, userID, "empty.shop.test")
	if err != nil {
		t.Fatalf("create site: %v", err)
	}

	now := time.Date(2026, 3, 8, 10, 0, 0, 0, time.UTC)
	summary, err := store.GetEcommerceSummary(ctx, api.EcommerceParams{
		SiteID: site.ID,
		Start:  now.Add(-24 * time.Hour),
		End:    now,
	})
	if err != nil {
		t.Fatalf("get ecommerce summary: %v", err)
	}

	if summary.Currency != "" {
		t.Fatalf("expected empty currency for no ecommerce purchases, got %q", summary.Currency)
	}
	if summary.Revenue != 0 || summary.Orders != 0 || summary.CheckoutStarts != 0 {
		t.Fatalf("expected zeroed summary, got %+v", summary)
	}
}
