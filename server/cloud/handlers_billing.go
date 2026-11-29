//go:build billing

package cloud

import (
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/google/uuid"
	stripe "github.com/stripe/stripe-go/v87"

	"hitkeep/api"
	"hitkeep/appurl"
	authcore "hitkeep/auth"
	"hitkeep/database"
	"hitkeep/entitlements"
	json "hitkeep/jsonapi"
	"hitkeep/localization"
	"hitkeep/mailables"
	"hitkeep/mailer"
	serverauth "hitkeep/server/auth"
	"hitkeep/server/shared"
)

const (
	checkoutModeSubscription   = "subscription"
	subscriptionStatusActive   = database.CloudSubscriptionStatusActive
	subscriptionStatusPending  = database.CloudSubscriptionStatusPendingCheckout
	subscriptionStatusCanceled = database.CloudSubscriptionStatusCanceled
	stripeAPIVersion           = stripe.APIVersion
)

type stripeClient interface {
	UpdateCustomerDefaults(context.Context, string, string) error
	CreateCustomer(context.Context, createCustomerInput) (string, error)
	CreateCheckoutSession(context.Context, createCheckoutSessionInput) (*checkoutSessionOutput, error)
	GetCheckoutSession(context.Context, string) (*checkoutSessionOutput, error)
	ListCheckoutSessions(context.Context, string) ([]*checkoutSessionOutput, error)
	ExpireCheckoutSession(context.Context, string, string) (*checkoutSessionOutput, error)
	CreatePortalSession(context.Context, createPortalSessionInput) (*portalSessionOutput, error)
	GetCharge(context.Context, string) (*stripeChargeOutput, error)
	GetPromotionCoupon(context.Context, string) (*stripe.Coupon, error)
	CreateCustomerPromotion(context.Context, string, *billingPromotion) (*stripe.PromotionCode, error)
	CustomerPromotions(context.Context, *stripe.PromotionCodeListParams) ([]*stripe.PromotionCode, error)
	PromotionCustomer(context.Context, string) (*stripe.Customer, error)
	PromotionSubscription(context.Context, string) (*stripe.Subscription, error)
	ApplyPromotion(context.Context, string, string, *stripe.PromotionCode) error
	GetPrice(context.Context, string) (*stripePriceOutput, error)
}

type stripeWebhookVerifier interface {
	ConstructEvent(payload []byte, header string, secret string) (stripe.Event, error)
}

type handler struct {
	ctx          *shared.Context
	stripe       stripeClient
	webhooks     stripeWebhookVerifier
	clock        func() time.Time
	eventMu      sync.Mutex
	checkoutMu   sync.Mutex
	commerceMu   sync.Mutex
	profileCheck func(context.Context, string) (int, error)
}

type createCustomerInput struct {
	Locale          string
	Email           string
	Name            string
	UserID          uuid.UUID
	TenantID        uuid.UUID
	PlanCode        string
	BillingInterval string
	Jurisdiction    string
	IdempotencyKey  string
}

type createCheckoutSessionInput struct {
	PaymentMethodConfigurationID string
	AllowPromotionCodes          bool
	IdempotencyKey               string
	CustomerID                   string
	PriceID                      string
	SuccessURL                   string
	CancelURL                    string
	Locale                       string
	UserID                       uuid.UUID
	TenantID                     uuid.UUID
	PlanCode                     string
	PlanName                     string
	BillingInterval              string
	Jurisdiction                 string
}

type checkoutSessionOutput struct {
	Locale              string
	Jurisdiction        string
	AllowPromotionCodes bool
	PriceID             string
	ID                  string
	URL                 string
	Status              string
	PaymentStatus       string
	CustomerID          string
	SubscriptionID      string
	SubscriptionStatus  string
	TenantID            string
	PlanCode            string
	BillingInterval     string
	Currency            string
	AmountSubtotal      int64
	AmountTotal         int64
	ExpiresAt           int64
}

type createPortalSessionInput struct {
	CustomerID      string
	ConfigurationID string
	ReturnURL       string
	Locale          string
}

type portalSessionOutput struct {
	ID  string
	URL string
}

type stripeChargeOutput struct {
	ID         string
	CustomerID string
}

type stripePriceOutput struct {
	ProductID     string
	IntervalCount int64
	AmountMinor   int64
	Currency      string
	Interval      string
	Active        bool
}

type stripeSDKClient struct {
	client *stripe.Client
}

type stripeWebhookSDK struct{}

func Register(mux *http.ServeMux, ctx *shared.Context) {
	h := &handler{
		ctx:      ctx,
		stripe:   newStripeSDKClient(ctx.Config.StripeSecretKey),
		webhooks: stripeWebhookSDK{},
	}

	h.registerCommerce(mux)
	h.registerDPA(mux)

	mux.HandleFunc("POST /api/cloud/signup", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.AuthLimiter,
	}, h.handleSignup()))
	mux.HandleFunc("POST /api/cloud/signup/resend-verification", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.AuthLimiter,
	}, h.handleResendSignupVerification()))
	mux.HandleFunc("GET /api/cloud/signup/verify", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.AuthLimiter,
	}, h.handleVerifySignup()))
	mux.HandleFunc("POST /api/cloud/billing/portal", ctx.Handler(shared.HandlerConfig{
		RequireAuth:   true,
		ActiveTeamCap: authcore.CapTeamManageSettings,
		RateLimiter:   ctx.ApiLimiter,
	}, h.handleCreateBillingPortalSession()))
	mux.HandleFunc("POST /api/cloud/billing/checkout", ctx.Handler(shared.HandlerConfig{
		RequireAuth:   true,
		ActiveTeamCap: authcore.CapTeamManageSettings,
		RateLimiter:   ctx.ApiLimiter,
	}, h.handleCreateBillingCheckoutSession()))
	mux.HandleFunc("POST /api/cloud/billing/promotion", ctx.Handler(shared.HandlerConfig{
		RequireAuth: true, ActiveTeamCap: authcore.CapTeamManageSettings, RateLimiter: ctx.ApiLimiter,
	}, h.handleRedeemPromotion()))
	mux.HandleFunc("GET /api/cloud/billing/state", ctx.Handler(shared.HandlerConfig{
		RequireAuth:   true,
		ActiveTeamCap: authcore.CapTeamManageSettings,
		RateLimiter:   ctx.ApiLimiter,
	}, h.handleGetBillingState()))
	mux.HandleFunc("GET /api/cloud/plans", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.ApiLimiter,
	}, h.handleListCloudPlans()))
	mux.HandleFunc("POST /api/cloud/webhooks/stripe", ctx.Handler(shared.HandlerConfig{
		RateLimiter: ctx.WebhookLimiter,
	}, h.handleStripeWebhook()))
}

type signupRequest struct {
	ReturnURL       string `json:"return_url,omitempty"`
	Email           string `json:"email"`
	Password        string `json:"password"`
	GivenName       string `json:"given_name"`
	LastName        string `json:"last_name"`
	TeamName        string `json:"team_name"`
	PlanCode        string `json:"plan_code"`
	BillingInterval string `json:"billing"`
	Jurisdiction    string `json:"jurisdiction"`
	Locale          string `json:"locale"`
	AcceptedTos     bool   `json:"accepted_tos"`
}

type signupResponse struct {
	Status            string `json:"status"`
	PlanCode          string `json:"plan_code"`
	BillingInterval   string `json:"billing"`
	RetryAfterSeconds int    `json:"retry_after_seconds,omitempty"`
	RedirectURL       string `json:"redirect_url,omitempty"`
	CheckoutURL       string `json:"checkout_url,omitempty"`
}

type resendSignupVerificationRequest struct {
	Email string `json:"email"`
}

type resendSignupVerificationResponse struct {
	Status            string `json:"status"`
	RetryAfterSeconds int    `json:"retry_after_seconds"`
}

type billingPortalSessionResponse struct {
	URL string `json:"url"`
}

type billingPortalSessionRequest struct {
	Locale string `json:"locale"`
}

type billingCheckoutSessionRequest struct {
	ExpectedTeamID    uuid.UUID `json:"team_id,omitzero"`
	ExpectedPromotion string    `json:"expected_promotion,omitempty"`
	teamID            uuid.UUID
	PlanCode          string `json:"plan_code"`
	BillingInterval   string `json:"billing"`
	Locale            string `json:"locale"`
}

type billingCheckoutSessionResponse struct {
	URL string `json:"url"`
}

func (h *handler) handleSignup() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.ctx.Config.CloudHosted || !h.ctx.Config.CloudSignupEnabled {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		var req signupRequest
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		req.Email = strings.TrimSpace(strings.ToLower(req.Email))
		req.GivenName = strings.TrimSpace(req.GivenName)
		req.LastName = strings.TrimSpace(req.LastName)
		req.TeamName = strings.TrimSpace(req.TeamName)
		requestedPlanCode := strings.TrimSpace(req.PlanCode)
		if requestedPlanCode == "" {
			requestedPlanCode = database.CloudPlanFree
		}
		req.PlanCode = normalizePlanCode(requestedPlanCode)
		req.BillingInterval = normalizeBillingInterval(req.BillingInterval)
		req.Jurisdiction = strings.TrimSpace(strings.ToUpper(req.Jurisdiction))
		req.Locale = normalizeStripeLocale(req.Locale)
		if req.TeamName == "" {
			req.TeamName = localization.DefaultTeamName(req.Locale, req.GivenName)
		}

		if req.Email == "" || len(req.Password) < 8 {
			http.Error(w, "Email required; Password must be at least 8 characters", http.StatusBadRequest)
			return
		}
		if req.PlanCode == "" {
			http.Error(w, "Valid plan code is required", http.StatusBadRequest)
			return
		}
		if !req.AcceptedTos {
			http.Error(w, "You must accept the Terms of Service and Privacy Policy", http.StatusBadRequest)
			return
		}
		if configuredJurisdiction := shared.NormalizeCloudJurisdiction(h.ctx.Config.CloudJurisdiction); configuredJurisdiction != "" && req.Jurisdiction != "" && shared.NormalizeCloudJurisdiction(req.Jurisdiction) != configuredJurisdiction {
			http.Error(w, "Jurisdiction mismatch", http.StatusBadRequest)
			return
		}

		hashedPassword, err := serverauth.HashPassword(req.Password)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to hash cloud signup password", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		existing, _ := h.ctx.Store.GetUserByEmail(r.Context(), req.Email)
		if existing != nil {
			http.Error(w, "Email already exists", http.StatusConflict)
			return
		}

		token, err := h.ctx.Store.CreatePendingSignup(r.Context(), database.PendingSignupEntry{
			Email:           req.Email,
			HashedPassword:  hashedPassword,
			GivenName:       req.GivenName,
			LastName:        req.LastName,
			TeamName:        req.TeamName,
			Jurisdiction:    req.Jurisdiction,
			Locale:          req.Locale,
			PlanCode:        req.PlanCode,
			BillingInterval: req.BillingInterval,
			AcceptedTosAt:   time.Now().UTC(),
		})
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to create pending signup token", "error", err)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		h.ctx.AuthState.SaveNativeEmailReturn(token, req.ReturnURL)
		verifyLink := signupVerificationLink(h.ctx.Config.PublicURL, token)
		if err := h.ctx.Mailer.Send(req.Email, mailables.NewEmailVerification(verifyLink, req.TeamName, req.Locale)); err != nil {
			details := mailer.DescribeError(err)
			shared.LoggerFromContext(r.Context()).Error("Failed to send verification email", "error_code", "smtp_send_failed", "error_stage", details.Stage, "error_kind", details.Kind, "error_message", details.Message, "smtp_code", details.SMTPCode)
			http.Error(w, "Internal server error", http.StatusInternalServerError)
			return
		}

		resp := signupResponse{
			Status:            "verification_sent",
			PlanCode:          req.PlanCode,
			BillingInterval:   req.BillingInterval,
			RetryAfterSeconds: int(database.PendingSignupVerificationResendCooldown / time.Second),
		}

		shared.WriteJSON(r.Context(), w, http.StatusCreated, resp)
	}
}

func (h *handler) handleResendSignupVerification() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.ctx.Config.CloudHosted || !h.ctx.Config.CloudSignupEnabled {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		var req resendSignupVerificationRequest
		if err := json.UnmarshalRead(r.Body, &req); err != nil {
			http.Error(w, "Invalid request body", http.StatusBadRequest)
			return
		}

		if h.ctx.Mailer == nil {
			writeResendSignupVerificationAccepted(r.Context(), w)
			return
		}

		prepared, err := h.ctx.Store.PreparePendingSignupVerificationResend(r.Context(), req.Email, time.Now().UTC())
		if err != nil {
			if !errors.Is(err, database.ErrPendingSignupResendUnavailable) {
				shared.LoggerFromContext(r.Context()).Warn("Unable to prepare signup verification resend", "error_code", "store_unavailable")
			}
			writeResendSignupVerificationAccepted(r.Context(), w)
			return
		}

		verifyLink := signupVerificationLink(h.ctx.Config.PublicURL, prepared.Token)
		if err := h.ctx.Mailer.Send(prepared.Email, mailables.NewEmailVerification(verifyLink, prepared.TeamName, prepared.Locale)); err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Unable to resend signup verification email", "error_code", "mail_send_failed")
		}

		writeResendSignupVerificationAccepted(r.Context(), w)
	}
}

func signupVerificationLink(publicURL, token string) string {
	return appurl.Path(publicURL, "/api/cloud/signup/verify?token="+token)
}

func writeResendSignupVerificationAccepted(ctx context.Context, w http.ResponseWriter) {
	shared.WriteJSON(ctx, w, http.StatusAccepted, resendSignupVerificationResponse{
		Status:            "accepted",
		RetryAfterSeconds: int(database.PendingSignupVerificationResendCooldown / time.Second),
	})
}

func (h *handler) handleVerifySignup() http.HandlerFunc {
	signupURL := func(errorCode string) string {
		return appurl.Path(h.ctx.Config.PublicURL, "/signup?error="+errorCode)
	}

	return func(w http.ResponseWriter, r *http.Request) {
		if !h.ctx.Config.CloudHosted || !h.ctx.Config.CloudSignupEnabled {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}
		if h.ctx.Store == nil {
			http.Error(w, "Service not available on this node", http.StatusServiceUnavailable)
			return
		}

		token := strings.TrimSpace(r.URL.Query().Get("token"))
		if token == "" {
			http.Redirect(w, r, signupURL("expired"), http.StatusFound)
			return
		}

		// Validate before consuming the one-time email link so an OAuth outage can be retried.
		continueOAuth, err := h.ctx.OAuthProvider.HasContinuation(r.Context(), r)
		if err != nil {
			w.Header().Set("Retry-After", "5")
			http.Error(w, "Service unavailable", http.StatusServiceUnavailable)
			return
		}

		entry, err := h.ctx.Store.CompletePendingSignup(r.Context(), token)
		if err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Signup verification failed", "error", err)
			http.Redirect(w, r, signupURL("expired"), http.StatusFound)
			return
		}

		teamName := strings.TrimSpace(entry.TeamName)
		if teamName == "" {
			teamName = localization.DefaultTeamName(entry.Locale, entry.GivenName)
		}

		account, err := h.ctx.Store.CreateManagedCloudAccount(r.Context(), database.CreateManagedCloudAccountInput{
			Email:          entry.Email,
			HashedPassword: entry.HashedPassword,
			GivenName:      entry.GivenName,
			LastName:       entry.LastName,
			TeamName:       teamName,
			Locale:         entry.Locale,
		})
		if errors.Is(err, database.ErrUserEmailAlreadyExists) {
			http.Redirect(w, r, signupURL("exists"), http.StatusFound)
			return
		}
		if err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to create managed cloud account during verification", "error", err)
			http.Redirect(w, r, signupURL("expired"), http.StatusFound)
			return
		}

		if err := h.ctx.Store.UpsertCloudBillingAccount(r.Context(), database.CloudBillingAccount{
			TenantID:           account.TenantID,
			PlanCode:           database.CloudPlanFree,
			PlanName:           planNameForCode(database.CloudPlanFree),
			BillingInterval:    normalizeBillingInterval(entry.BillingInterval),
			SubscriptionStatus: database.CloudSubscriptionStatusFree,
		}); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to initialize cloud billing account", "error", err, "team_id", account.TenantID)
			http.Redirect(w, r, signupURL("expired"), http.StatusFound)
			return
		}
		if _, err := h.ctx.Store.RecordCloudConversionEvent(r.Context(), database.CloudConversionEvent{
			TenantID:        account.TenantID,
			EventName:       database.CloudConversionSignupVerified,
			PlanCode:        entry.PlanCode,
			BillingInterval: entry.BillingInterval,
		}); err != nil {
			shared.LoggerFromContext(r.Context()).Warn("Failed to record verified signup conversion", "error", err, "team_id", account.TenantID)
		}

		nativeReturn := h.ctx.AuthState.NativeEmailReturn(token)
		if nativeReturn != "" && (!h.ctx.NativeAuthReady() || !h.ctx.AuthState.BindNativeReturnPath(nativeReturn, account.UserID)) {
			http.Error(w, "Native sign-in expired; restart in the app", http.StatusConflict)
			return
		}
		if err := issueLoginSession(r.Context(), w, h.ctx, account.UserID); err != nil {
			shared.LoggerFromContext(r.Context()).Error("Failed to issue cloud signup login session", "error", err, "user_id", account.UserID)
			http.Redirect(w, r, signupURL("expired"), http.StatusFound)
			return
		}

		if nativeReturn != "" {
			http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, nativeReturn), http.StatusSeeOther)
			return
		}
		if entry.PlanCode == database.CloudPlanPro || entry.PlanCode == database.CloudPlanBusiness {
			query := url.Values{}
			query.Set("plan", entry.PlanCode)
			query.Set("billing", normalizeBillingInterval(entry.BillingInterval))
			verifiedURL := appurl.Path(h.ctx.Config.PublicURL, "/signup/verified") + "?" + query.Encode()
			http.Redirect(w, r, verifiedURL, http.StatusFound)
			return
		}

		destination := "/dashboard"
		if continueOAuth {
			destination = "/oauth/consent"
		}
		http.Redirect(w, r, appurl.Path(h.ctx.Config.PublicURL, destination), http.StatusFound)
	}
}

func (h *handler) handleListCloudPlans() http.HandlerFunc {
	planCodes := []string{database.CloudPlanFree, database.CloudPlanPro, database.CloudPlanBusiness}
	plans := make([]api.CloudPlanTier, 0, len(planCodes))
	for _, code := range planCodes {
		ent := entitlements.CloudPlanEntitlements(code)
		plans = append(plans, api.CloudPlanTier{
			Code: code,
			Name: entitlements.CloudPlanName(code),
			Entitlements: api.TeamEntitlements{
				MaxMonthlyHits:                ent.MaxMonthlyHits,
				MaxAskAIAnswersPerDay:         ent.MaxAskAIAnswersPerDay,
				MaxSitesPerTeam:               ent.MaxSitesPerTeam,
				MaxTeamMembers:                ent.MaxTeamMembers,
				MaxRetentionDays:              ent.MaxRetentionDays,
				AllowSSO:                      ent.AllowSSO,
				AllowCustomBranding:           ent.AllowCustomBranding,
				AllowExternalReportRecipients: ent.AllowExternalReportRecipients,
			},
		})
	}

	var mu sync.Mutex
	var cachedPrices map[string]map[string]api.CloudPlanPrice
	var cacheUntil time.Time
	return func(w http.ResponseWriter, r *http.Request) {
		if !h.ctx.Config.CloudHosted {
			http.Error(w, "Not found", http.StatusNotFound)
			return
		}

		// ponytail: one lock covers four Stripe reads on cache expiry; split per price if catalog traffic needs it.
		mu.Lock()
		if time.Now().After(cacheUntil) {
			cachedPrices = make(map[string]map[string]api.CloudPlanPrice)
			if strings.TrimSpace(h.ctx.Config.StripeSecretKey) != "" && h.stripe != nil {
				currency := "EUR"
				if shared.NormalizeCloudJurisdiction(h.ctx.Config.CloudJurisdiction) == "US" {
					currency = "USD"
				}
				for _, code := range planCodes[1:] {
					for _, interval := range []string{database.CloudBillingIntervalMonthly, database.CloudBillingIntervalAnnual} {
						priceID := priceIDForPlan(h.ctx.Config, code, interval)
						if priceID == "" {
							continue
						}
						price, err := h.stripe.GetPrice(r.Context(), priceID)
						if err != nil || price == nil || !price.Active || price.AmountMinor <= 0 || !strings.EqualFold(price.Currency, currency) || price.Interval != map[string]string{database.CloudBillingIntervalMonthly: "month", database.CloudBillingIntervalAnnual: "year"}[interval] {
							continue
						}
						if cachedPrices[code] == nil {
							cachedPrices[code] = make(map[string]api.CloudPlanPrice)
						}
						cachedPrices[code][interval] = api.CloudPlanPrice{AmountMinor: price.AmountMinor, Currency: currency, PurchaseReviewURL: cloudPurchaseReviewURL(h.ctx.Config.PublicURL, code, interval)}
					}
				}
			}
			cacheUntil = time.Now().Add(5 * time.Minute)
		}
		response := make([]api.CloudPlanTier, len(plans))
		copy(response, plans)
		for i := range response {
			response[i].Prices = cachedPrices[response[i].Code]
		}
		mu.Unlock()

		w.Header().Add("Vary", "Accept")
		if h.ctx.Config.AIEnabled && strings.Contains(r.Header.Get("Accept"), "text/markdown") {
			w.Header().Set("Content-Type", "text/markdown; charset=utf-8")
			var body strings.Builder
			body.WriteString("# HitKeep Cloud plans\n\nPrices are recurring in the displayed currency. A billing administrator reviews and approves the subscription and payment in Checkout.\n\n")
			for _, plan := range response {
				fmt.Fprintf(&body, "## %s\n\n", plan.Name)
				if plan.Code == database.CloudPlanFree {
					body.WriteString("Free plan.\n\n")
				}
				for _, interval := range []string{database.CloudBillingIntervalMonthly, database.CloudBillingIntervalAnnual} {
					if price, ok := plan.Prices[interval]; ok {
						fmt.Fprintf(&body, "- %s: %d %s minor units; item `%s:%s`; [review purchase](%s).\n", interval, price.AmountMinor, price.Currency, plan.Code, interval, price.PurchaseReviewURL)
					}
				}
				body.WriteString("\n")
			}
			_, _ = io.WriteString(w, body.String())
			return
		}
		shared.WriteJSON(r.Context(), w, http.StatusOK, response)
	}
}

func cloudPurchaseReviewURL(rawBase, code, interval string) string {
	base, err := url.Parse(strings.TrimSpace(rawBase))
	if err != nil || base.User != nil || base.Hostname() == "" || (base.Scheme != "https" && base.Scheme != "http") || base.RawQuery != "" || base.ForceQuery || strings.Contains(rawBase, "#") || strings.HasSuffix(base.Host, ":") {
		return ""
	}
	if strings.Contains(base.Hostname(), ":") && !strings.HasPrefix(base.Host, "[") {
		return ""
	}
	if port := base.Port(); port != "" {
		value, err := strconv.ParseUint(port, 10, 16)
		if err != nil || value == 0 {
			return ""
		}
	}
	return appurl.Path(base.String(), "/admin/team") + "?" + url.Values{"purchase": {"review"}, "plan": {code}, "billing": {interval}}.Encode()
}
