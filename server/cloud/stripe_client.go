//go:build billing

package cloud

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"
	stripe "github.com/stripe/stripe-go/v87"
	"github.com/stripe/stripe-go/v87/webhook"

	json "hitkeep/jsonapi"
)

var errStripeAPIVersionMismatch = errors.New("unsupported Stripe event API version")

const kleinunternehmerInvoiceFooter = "Gemäß § 19 UStG wird keine Umsatzsteuer berechnet. · No VAT charged pursuant to § 19 UStG."

func invoiceLocale(locale string) string {
	if normalizeStripeLocale(locale) == "de" {
		return "de"
	}
	return "en"
}

func (c *stripeSDKClient) UpdateCustomerDefaults(ctx context.Context, id, locale string) error {
	params := &stripe.CustomerUpdateParams{
		PreferredLocales: []*string{new(invoiceLocale(locale))},
		InvoiceSettings:  &stripe.CustomerUpdateInvoiceSettingsParams{Footer: new(kleinunternehmerInvoiceFooter)},
	}
	setStripeVersionHeader(&params.Params)
	_, err := c.client.V1Customers.Update(ctx, id, params)
	return err
}

func (c *stripeSDKClient) CreateCustomer(ctx context.Context, input createCustomerInput) (string, error) {
	params := &stripe.CustomerCreateParams{
		Email:            stripe.String(input.Email),
		PreferredLocales: []*string{new(invoiceLocale(input.Locale))},
		InvoiceSettings:  &stripe.CustomerCreateInvoiceSettingsParams{Footer: new(kleinunternehmerInvoiceFooter)},
		Name:             stripe.String(strings.TrimSpace(input.Name)),
	}
	setStripeVersionHeader(&params.Params)
	setStripeIdempotencyKey(&params.Params, input.IdempotencyKey)
	params.AddMetadata("user_id", input.UserID.String())
	params.AddMetadata("tenant_id", input.TenantID.String())
	params.AddMetadata("plan_code", input.PlanCode)
	params.AddMetadata("billing_interval", input.BillingInterval)
	params.AddMetadata("jurisdiction", input.Jurisdiction)

	created, err := c.client.V1Customers.Create(ctx, params)
	if err != nil {
		return "", fmt.Errorf("create stripe customer: %w", err)
	}
	return created.ID, nil
}

func (c *stripeSDKClient) CreateCheckoutSession(ctx context.Context, input createCheckoutSessionInput) (*checkoutSessionOutput, error) {
	submit := "Final price — no VAT charged (§ 19 UStG). Instant access to paid features; cancel anytime at period end."
	terms := "I agree to the Terms of Service and request immediate start of the service before the withdrawal period ends, acknowledging that any statutory withdrawal right expires upon full performance (§ 356(5) BGB) and proportionate value compensation may apply for services already provided."
	if invoiceLocale(input.Locale) == "de" {
		submit = "Endpreis gemäß § 19 UStG (keine MwSt.). Sofortiger Zugang zu den Tarif-Funktionen; jederzeit zum Periodenende kündbar."
		terms = "Ich stimme den Nutzungsbedingungen zu und verlange den sofortigen Beginn der Dienstleistung vor Ablauf der Widerrufsfrist; mir ist bekannt, dass mein Widerrufsrecht bei vollständiger Vertragserfüllung vorzeitig erlischt (§ 356 Abs. 5 BGB) und bei Widerruf Wertersatz für bereits erbrachte Leistungen fällig sein kann."
	}
	params := &stripe.CheckoutSessionCreateParams{
		IntegrationIdentifier:    new("hitkeep_cloud_chk_a7k9m2p4"),
		BillingAddressCollection: new("required"),
		AdaptivePricing:          &stripe.CheckoutSessionCreateAdaptivePricingParams{Enabled: new(false)},
		ConsentCollection:        &stripe.CheckoutSessionCreateConsentCollectionParams{TermsOfService: new("required")},
		NameCollection:           &stripe.CheckoutSessionCreateNameCollectionParams{Business: &stripe.CheckoutSessionCreateNameCollectionBusinessParams{Enabled: new(true), Optional: new(true)}},
		CustomText:               &stripe.CheckoutSessionCreateCustomTextParams{Submit: &stripe.CheckoutSessionCreateCustomTextSubmitParams{Message: new(submit)}, TermsOfServiceAcceptance: &stripe.CheckoutSessionCreateCustomTextTermsOfServiceAcceptanceParams{Message: new(terms)}},
		Mode:                     stripe.String(checkoutModeSubscription),
		Customer:                 stripe.String(input.CustomerID),
		SuccessURL:               stripe.String(input.SuccessURL),
		CancelURL:                stripe.String(input.CancelURL),
		LineItems: []*stripe.CheckoutSessionCreateLineItemParams{
			{
				Price:    stripe.String(input.PriceID),
				Quantity: stripe.Int64(1),
			},
		},
		SubscriptionData: &stripe.CheckoutSessionCreateSubscriptionDataParams{
			Metadata: map[string]string{
				"checkout_payment_gate": "1",
				"user_id":               input.UserID.String(),
				"tenant_id":             input.TenantID.String(),
				"plan_code":             input.PlanCode,
				"plan_name":             input.PlanName,
				"billing_interval":      input.BillingInterval,
				"jurisdiction":          input.Jurisdiction,
			},
		},
		CustomerUpdate: &stripe.CheckoutSessionCreateCustomerUpdateParams{
			Name:    stripe.String("auto"),
			Address: stripe.String("auto"),
		},
	}
	setStripeVersionHeader(&params.Params)
	setStripeIdempotencyKey(&params.Params, input.IdempotencyKey)
	if input.CampaignClickID != "" {
		params.ClientReferenceID = new(input.CampaignClickID)
		params.SubscriptionData.Metadata["sc_click"] = input.CampaignClickID
	}
	if input.AllowPromotionCodes {
		params.AllowPromotionCodes = new(true)
	}
	if input.PaymentMethodConfigurationID != "" {
		params.PaymentMethodConfiguration = new(input.PaymentMethodConfigurationID)
	}
	params.Locale = stripe.String(input.Locale)
	params.AddMetadata("user_id", input.UserID.String())
	params.AddMetadata("tenant_id", input.TenantID.String())
	params.AddMetadata("plan_code", input.PlanCode)
	params.AddMetadata("plan_name", input.PlanName)
	params.AddMetadata("price_id", input.PriceID)
	params.AddMetadata("billing_interval", input.BillingInterval)
	params.AddMetadata("jurisdiction", input.Jurisdiction)

	created, err := c.client.V1CheckoutSessions.Create(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("create checkout session: %w", err)
	}
	return checkoutSessionFromStripe(created), nil
}

func (c *stripeSDKClient) CreatePortalSession(ctx context.Context, input createPortalSessionInput) (*portalSessionOutput, error) {
	params := &stripe.BillingPortalSessionCreateParams{
		Customer:  stripe.String(input.CustomerID),
		ReturnURL: stripe.String(input.ReturnURL),
	}
	setStripeVersionHeader(&params.Params)
	params.Locale = stripe.String(input.Locale)
	if strings.TrimSpace(input.ConfigurationID) != "" {
		params.Configuration = stripe.String(strings.TrimSpace(input.ConfigurationID))
	}

	created, err := c.client.V1BillingPortalSessions.Create(ctx, params)
	if err != nil {
		return nil, fmt.Errorf("create stripe billing portal session: %w", err)
	}
	return &portalSessionOutput{
		ID:  created.ID,
		URL: created.URL,
	}, nil
}

func (c *stripeSDKClient) GetPrice(ctx context.Context, priceID string) (*stripePriceOutput, error) {
	params := &stripe.PriceRetrieveParams{}
	setStripeVersionHeader(&params.Params)
	loaded, err := c.client.V1Prices.Retrieve(ctx, strings.TrimSpace(priceID), params)
	if err != nil {
		return nil, fmt.Errorf("get stripe price: %w", err)
	}
	if loaded == nil || loaded.Recurring == nil {
		return nil, nil
	}
	productID := ""
	if loaded.Product != nil {
		productID = loaded.Product.ID
	}
	return &stripePriceOutput{
		ProductID:     productID,
		IntervalCount: loaded.Recurring.IntervalCount,
		AmountMinor:   loaded.UnitAmount,
		Currency:      string(loaded.Currency),
		Interval:      string(loaded.Recurring.Interval),
		Active:        loaded.Active,
	}, nil
}

func (c *stripeSDKClient) GetCharge(ctx context.Context, chargeID string) (*stripeChargeOutput, error) {
	params := &stripe.ChargeRetrieveParams{}
	setStripeVersionHeader(&params.Params)

	loaded, err := c.client.V1Charges.Retrieve(ctx, strings.TrimSpace(chargeID), params)
	if err != nil {
		return nil, fmt.Errorf("get stripe charge: %w", err)
	}

	return &stripeChargeOutput{
		ID:         strings.TrimSpace(loaded.ID),
		CustomerID: stripeCustomerID(loaded.Customer),
	}, nil
}

func (stripeWebhookSDK) ConstructEvent(payload []byte, header string, secret string) (stripe.Event, error) {
	event, err := webhook.ConstructEventWithOptions(payload, header, secret, webhook.ConstructEventOptions{
		IgnoreAPIVersionMismatch: true,
	})
	if err != nil {
		return event, err
	}
	version := strings.TrimSpace(event.APIVersion)
	switch version {
	case stripeAPIVersion, "2026-11-18.endive", "2026-10-28.endive", "2026-09-30.endive":
		// Existing destinations can continue to send these compatible Endive versions.
		return event, nil
	default:
		// Shared-account manual invoices need no version-specific billing processing.
		if event.Type == "invoice.payment_failed" && event.Data != nil {
			if invoice, err := parseStripeInvoiceEvent(event.Data.Raw); err == nil && invoice.isManualInvoice() {
				return event, nil
			}
		}
		return event, errStripeAPIVersionMismatch
	}
}

func stripeCustomerID(customer *stripe.Customer) string {
	if customer == nil {
		return ""
	}
	return strings.TrimSpace(customer.ID)
}

func newStripeSDKClient(secretKey string) *stripeSDKClient {
	return &stripeSDKClient{
		client: stripe.NewClient(strings.TrimSpace(secretKey)),
	}
}

func setStripeVersionHeader(params *stripe.Params) {
	if params == nil {
		return
	}
	if params.Headers == nil {
		params.Headers = make(http.Header)
	}
	params.Headers.Set("Stripe-Version", stripeAPIVersion)
}

func setStripeIdempotencyKey(params *stripe.Params, key string) {
	if params == nil {
		return
	}
	if trimmed := strings.TrimSpace(key); trimmed != "" {
		params.SetIdempotencyKey(trimmed)
	}
}

func stripeCustomerCreateIdempotencyKey(userID uuid.UUID, tenantID uuid.UUID, email string) string {
	return stripeIdempotencyKey("customer-create", tenantID.String(), userID.String(), strings.ToLower(strings.TrimSpace(email)))
}

func stripeIdempotencyKey(operation string, parts ...string) string {
	normalized := make([]string, 0, len(parts)+2)
	normalized = append(normalized, "hitkeep", strings.TrimSpace(operation))
	for _, part := range parts {
		trimmed := strings.TrimSpace(part)
		if trimmed == "" {
			continue
		}
		normalized = append(normalized, trimmed)
	}
	return strings.Join(normalized, ":")
}

func supportedStripeLocale(tag string) (string, bool) {
	switch tag {
	case "auto", "bg", "cs", "da", "de", "el", "en", "en-GB", "es", "es-419", "et", "fi", "fil", "fr", "fr-CA", "hr", "hu", "id", "it", "ja", "ko", "lt", "lv", "ms", "mt", "nb", "nl", "pl", "pt", "pt-BR", "ro", "ru", "sk", "sl", "sv", "th", "tr", "vi", "zh", "zh-HK", "zh-TW":
		return tag, true
	default:
		return "", false
	}
}

func jurisdictionFromStripeEvent(event stripe.Event) (string, error) {
	switch string(event.Type) {
	case "checkout.session.completed", "checkout.session.async_payment_succeeded", "checkout.session.async_payment_failed":
		var session stripe.CheckoutSession
		if err := json.Unmarshal(event.Data.Raw, &session); err != nil {
			return "", fmt.Errorf("decode checkout.session.completed: %w", err)
		}
		return strings.TrimSpace(strings.ToUpper(session.Metadata["jurisdiction"])), nil
	case "customer.subscription.created", "customer.subscription.updated", "customer.subscription.deleted":
		var subscription stripe.Subscription
		if err := json.Unmarshal(event.Data.Raw, &subscription); err != nil {
			return "", fmt.Errorf("decode subscription event: %w", err)
		}
		return strings.TrimSpace(strings.ToUpper(subscription.Metadata["jurisdiction"])), nil
	case "invoice.payment_failed":
		invoice, err := parseStripeInvoiceEvent(event.Data.Raw)
		if err != nil {
			return "", fmt.Errorf("decode invoice.payment_failed: %w", err)
		}
		return strings.TrimSpace(strings.ToUpper(invoice.Metadata["jurisdiction"])), nil
	default:
		return "", nil
	}
}
