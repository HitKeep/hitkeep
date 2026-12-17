package shared

import (
	"context"
	"net/http"
	"strings"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
	"hitkeep/oauth"
)

// ExtendSessionPattern owns its cookie writes, including when authentication
// falls back to a remembered session.
const ExtendSessionPattern = "POST /api/auth/session/extend"

// AuthSessionContext carries the authenticated session's lifetime, set by
// RequireAuth for handlers that report session state.
type AuthSessionContext struct {
	SSO       *auth.SSOProof
	ID        string
	ExpiresAt time.Time
	IssuedAt  time.Time
}

// RequireHumanAuth prevents a bearer credential from downgrading to browser cookies.
func (c *Context) RequireHumanAuth(next http.HandlerFunc) http.HandlerFunc {
	cookieHandler := c.RequireAuth(false, next)
	return func(w http.ResponseWriter, r *http.Request) {
		if extractAPIClientToken(r) != "" {
			c.writeOAuthAuthenticationError(w)
			return
		}
		cookieHandler(w, r)
	}
}

// Only these registered ServeMux patterns accept a provisioned ingest credential.
func (c *Context) requestAPIClientAuth(r *http.Request, token string) (*database.APIClientAuth, error) {
	switch r.Pattern {
	case "POST /api/sites/{id}/ingest/ai-fetch", "POST /api/ingest/server/pageview", "POST /api/ingest/server/event":
		return c.Store.GetIngestAPIClientAuth(r.Context(), token)
	default:
		return c.Store.GetAPIClientAuth(r.Context(), token)
	}
}

// RequireAPIClientAuth wraps a handler and accepts only API client tokens.
func (c *Context) RequireAPIClientAuth(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		token := extractAPIClientToken(r)
		if token == "" {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		apiClientAuth, err := c.requestAPIClientAuth(r, token)
		if err != nil {
			LoggerFromContext(r.Context()).Error("Failed to validate api client token", "error", err)
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		if apiClientAuth == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		ctx := context.WithValue(r.Context(), UserIDKey, apiClientAuth.UserID)
		ctx = context.WithValue(ctx, APIClientAuthKey, apiClientAuth)
		ctx = WithLoggerAttrs(ctx, "user_id", apiClientAuth.UserID.String())
		next(w, r.WithContext(ctx))
	}
}

// RequireAuth wraps a handler and ensures the user is authenticated.
// It sets the UserIDKey in the context.
func (c *Context) RequireAuth(allowAPIKey bool, next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		// Recognized delegated credentials never fall back to dashboard cookies.
		if auth.IsEmbedToken(extractAPIClientToken(r)) {
			c.RequireEmbedAuth(next)(w, r)
			return
		}
		if oauth.IsOAuthToken(extractAPIClientToken(r)) {
			c.writeOAuthAuthenticationError(w)
			return
		}
		var userID uuid.UUID
		var err error
		var apiClientAuth *database.APIClientAuth
		var sessionCtx *AuthSessionContext
		var restoreSession bool
		isSecure := c.Config != nil && auth.CookieSecure(c.Config.PublicURL)

		// 1. Try to validate the short-lived JWT.
		cookie, err := r.Cookie(auth.CookieName)
		if err == nil {
			var claims *auth.Claims
			claims, err = auth.ValidateTokenClaims(cookie.Value, c.Config.JWTSecret, c.Config.PublicURL)
			if err == nil {
				userID = claims.UserID
				sessionCtx = authSessionContextFromClaims(claims)
			}
		}

		// 2. If JWT is missing or invalid, try the Remember Me token.
		if err != nil || userID == uuid.Nil {
			rememberCookie, err := r.Cookie(auth.RememberMeCookieName)
			if err == nil {
				if c.Store == nil {
					http.Error(w, "Service not available", http.StatusServiceUnavailable)
					return
				}
				userID, err = c.Store.ValidateRememberMeToken(r.Context(), rememberCookie.Value)
				if err != nil {
					LoggerFromContext(r.Context()).Error("Failed to validate remember me token", "error", err)
					http.Error(w, "Service not available", http.StatusServiceUnavailable)
					return
				}
				restoreSession = userID != uuid.Nil
			}
		}

		if allowAPIKey && userID == uuid.Nil {
			token := extractAPIClientToken(r)
			if token != "" {
				apiClientAuth, err = c.requestAPIClientAuth(r, token)
				if err != nil {
					LoggerFromContext(r.Context()).Error("Failed to validate api client token", "error", err)
				} else if apiClientAuth != nil {
					userID = apiClientAuth.UserID
				}
			}
		}

		// A late failure must not clear cookies issued by another request.
		if userID == uuid.Nil && apiClientAuth == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}

		if apiClientAuth == nil {
			if c.Store == nil {
				http.Error(w, "Service not available", http.StatusServiceUnavailable)
				return
			}
			available, err := c.HumanSessionUserAvailable(r.Context(), userID)
			if err != nil {
				LoggerFromContext(r.Context()).Error("Failed to validate session user", "error", err)
				http.Error(w, "Service not available", http.StatusServiceUnavailable)
				return
			}
			if !available {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			r = c.dashboardRequest(w, r, userID, sessionCtx)
			if r == nil {
				return
			}
			if restoreSession && r.Pattern != ExtendSessionPattern {
				duration := c.Config.AuthSessionDuration()
				newToken, _, err := auth.GenerateTokenWithDuration(c.Config.JWTSecret, c.Config.PublicURL, userID, duration)
				if err == nil {
					auth.SetTokenCookieWithDuration(w, newToken, isSecure, duration)
					claims, validationErr := auth.ValidateTokenClaims(newToken, c.Config.JWTSecret, c.Config.PublicURL)
					if validationErr == nil {
						sessionCtx = authSessionContextFromClaims(claims)
					}
				}
			}
		}

		ctx := context.WithValue(r.Context(), UserIDKey, userID)
		if apiClientAuth != nil {
			ctx = context.WithValue(ctx, APIClientAuthKey, apiClientAuth)
		}
		if sessionCtx != nil {
			ctx = context.WithValue(ctx, AuthSessionKey, *sessionCtx)
		}
		ctx = WithLoggerAttrs(ctx, "user_id", userID.String())
		if (sessionCtx != nil || restoreSession) && len(r.Header.Values("X-Hitkeep-Agent")) > 0 {
			teamID, err := c.Store.GetActiveTenantID(ctx, userID)
			if err != nil {
				http.Error(w, "Unable to resolve active team", http.StatusBadRequest)
				return
			}
			if !CheckAgentTeam(w, r, teamID) {
				return
			}
		}
		next(w, r.WithContext(ctx))
	}
}

func authSessionContextFromClaims(claims *auth.Claims) *AuthSessionContext {
	if claims == nil || claims.ExpiresAt == nil {
		return nil
	}

	session := &AuthSessionContext{ID: claims.ID, SSO: claims.SSO, ExpiresAt: claims.ExpiresAt.UTC()}
	if claims.IssuedAt != nil {
		session.IssuedAt = claims.IssuedAt.UTC()
	}
	return session
}

// BearerToken reads a single Authorization credential without falling back to an API key or cookie.
func BearerToken(r *http.Request) string {
	values := r.Header.Values("Authorization")
	if len(values) != 1 {
		return ""
	}
	scheme, token, ok := strings.Cut(strings.TrimSpace(values[0]), " ")
	token = strings.TrimSpace(token)
	if !ok || !strings.EqualFold(scheme, "Bearer") || strings.ContainsAny(token, " \t,") {
		return ""
	}
	return token
}

func extractAPIClientToken(r *http.Request) string {
	authorization := strings.TrimSpace(r.Header.Get("Authorization"))
	if authorization != "" {
		parts := strings.SplitN(authorization, " ", 2)
		if len(parts) == 2 && strings.EqualFold(parts[0], "Bearer") {
			token := strings.TrimSpace(parts[1])
			if token != "" {
				return token
			}
		}
	}

	return strings.TrimSpace(r.Header.Get("X-Api-Key"))
}

// CurrentHumanSession validates only the current ordinary JWT, without cookie restoration or issuance.
func (c *Context) CurrentHumanSession(r *http.Request) (uuid.UUID, *AuthSessionContext, error) {
	if c == nil || c.Config == nil || len(r.Header.Values("Authorization")) > 0 || len(r.Header.Values("X-Api-Key")) > 0 || len(r.Header.Values("X-Hitkeep-Agent")) > 0 {
		return uuid.Nil, nil, nil
	}
	cookie, err := r.Cookie(auth.CookieName)
	if err != nil {
		return uuid.Nil, nil, nil
	}
	claims, err := auth.ValidateTokenClaims(cookie.Value, c.Config.JWTSecret, c.Config.PublicURL)
	if err != nil {
		return uuid.Nil, nil, nil
	}
	available, err := c.HumanSessionUserAvailable(r.Context(), claims.UserID)
	if err != nil || !available {
		return uuid.Nil, nil, err
	}
	return claims.UserID, authSessionContextFromClaims(claims), nil
}

func (c *Context) RequireCurrentHumanSession(next http.HandlerFunc) http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		id, session, err := c.CurrentHumanSession(r)
		if err != nil {
			WriteJSON(r.Context(), w, http.StatusServiceUnavailable, map[string]string{"error": "temporarily_unavailable"})
			return
		}
		if id == uuid.Nil || session == nil {
			http.Error(w, "Unauthorized", http.StatusUnauthorized)
			return
		}
		r = c.dashboardRequest(w, r, id, session)
		if r == nil {
			return
		}
		ctx := context.WithValue(r.Context(), UserIDKey, id)
		ctx = context.WithValue(ctx, AuthSessionKey, *session)
		next(w, r.WithContext(ctx))
	}
}

// dashboardRequest also checks the active team, since legacy dashboard routes
// may resolve that team implicitly instead of taking an explicit resource ID.
func (c *Context) dashboardRequest(w http.ResponseWriter, r *http.Request, id uuid.UUID, session *AuthSessionContext) *http.Request {
	var proof *auth.SSOProof
	if session != nil {
		proof = session.SSO
	}
	ctx, err := c.Store.DashboardSSO(r.Context(), id, proof)
	if err != nil {
		http.Error(w, "Service not available", http.StatusServiceUnavailable)
		return nil
	}
	if !database.HasSSORestrictions(ctx) {
		return r
	}
	active, err := c.Store.GetActiveTenantID(r.Context(), id)
	if err != nil {
		http.Error(w, "Service not available", http.StatusServiceUnavailable)
		return nil
	}
	if database.TeamSSOBlocked(ctx, active) && r.Pattern != "PUT /api/user/teams/active" {
		WriteSSORequired(w, r)
		return nil
	}
	return r.WithContext(ctx)
}

func WriteSSORequired(w http.ResponseWriter, r *http.Request) {
	WriteJSON(r.Context(), w, http.StatusUnauthorized, map[string]string{"code": "sso_required"})
}
