package shared

import (
	"context"
	"errors"
	"net/http"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
)

// HumanSessionUserAvailable is authoritative for cookie authentication and minting.
func (c *Context) HumanSessionUserAvailable(ctx context.Context, id uuid.UUID) (bool, error) {
	if c == nil || c.Store == nil {
		return false, errors.New("account store unavailable")
	}
	user, err := c.Store.GetUserByID(ctx, id)
	if err != nil || user == nil {
		return false, err
	}
	removing, err := c.Store.AccountRemovalStarted(ctx, id)
	return err == nil && !removing, err
}

type LoginSessionOptions struct {
	SSO              *auth.SSOProof
	RememberMe       bool
	Reauthentication bool
}

// IssueLoginSession applies the browser's persistence choice after login. The
// JWT and its ID are used by initial setup and verified proof flows respectively.
func (c *Context) IssueLoginSession(r *http.Request, w http.ResponseWriter, id uuid.UUID, opts LoginSessionOptions) (string, string, error) {
	available, err := c.HumanSessionUserAvailable(r.Context(), id)
	if err != nil {
		return "", "", err
	}
	if !available {
		return "", "", errors.New("account unavailable")
	}
	if opts.SSO == nil && !opts.Reauthentication {
		if err := c.Store.SelectLocalLoginTeam(r.Context(), id); err != nil {
			return "", "", err
		}
	}
	duration := c.Config.AuthSessionDuration()
	token, _, err := auth.GenerateSessionToken(c.Config.JWTSecret, c.Config.PublicURL, id, duration, opts.SSO)
	if err != nil {
		return "", "", err
	}
	claims, err := auth.ValidateTokenClaims(token, c.Config.JWTSecret, c.Config.PublicURL)
	if err != nil {
		return "", "", err
	}
	if err := c.applyLoginPersistence(r, w, id, opts); err != nil {
		return "", "", err
	}
	auth.SetTokenCookieWithDuration(w, token, auth.CookieSecure(c.Config.PublicURL), duration)
	return token, claims.ID, nil
}

func (c *Context) applyLoginPersistence(r *http.Request, w http.ResponseWriter, id uuid.UUID, opts LoginSessionOptions) error {
	var previous string
	if cookie, err := r.Cookie(auth.RememberMeCookieName); err == nil {
		previous = cookie.Value
	}
	secure := auth.CookieSecure(c.Config.PublicURL)
	if opts.RememberMe {
		duration := c.Config.AuthRememberMeDuration()
		token, _, err := c.Store.ReplaceRememberMeSession(r.Context(), id, previous, duration)
		if err != nil {
			return err
		}
		auth.SetRememberMeCookieWithDuration(w, token, secure, duration)
		return nil
	}
	if previous == "" {
		return nil
	}
	if opts.Reauthentication {
		// A same-account proof must not opt out an already remembered user.
		owner, err := c.Store.ValidateRememberMeToken(r.Context(), previous)
		if err != nil || owner == id {
			return err
		}
	}
	if err := c.Store.DeleteRememberMeToken(r.Context(), previous); err != nil {
		return err
	}
	http.SetCookie(w, &http.Cookie{ //nolint:gosec // Secure follows the configured public URL.
		Name:     auth.RememberMeCookieName,
		Path:     "/",
		Expires:  time.Unix(0, 0),
		MaxAge:   -1,
		HttpOnly: true,
		Secure:   secure,
		SameSite: http.SameSiteLaxMode,
	})
	return nil
}
