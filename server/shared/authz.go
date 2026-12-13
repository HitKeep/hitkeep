package shared

import (
	"context"
	"fmt"
	"net/http"
	"strings"

	"github.com/google/uuid"

	"hitkeep/auth"
	"hitkeep/database"
)

// PermissionContext carries the resolved roles of the authenticated caller,
// set by the permission middleware.
type PermissionContext struct {
	UserID       uuid.UUID
	InstanceRole auth.InstanceRole
	SiteRole     auth.SiteRole // Only set if checking site permission.
}

// RecheckSiteView protects the handoff after a long read or export. The
// authenticated request may carry an API client's original site grants.
// Refresh those grants before evaluating the current site permission.
func (c *Context) RecheckSiteView(next http.HandlerFunc) http.HandlerFunc {
	authorized := c.RequirePermission(auth.PermSiteView)(next)
	return func(w http.ResponseWriter, r *http.Request) {
		if client, ok := r.Context().Value(APIClientAuthKey).(*database.APIClientAuth); ok {
			current, err := c.Store.RevalidateAPIClientAuth(r.Context(), client)
			if err != nil || current == nil {
				http.Error(w, "Access denied", http.StatusForbidden)
				return
			}
			r = r.WithContext(context.WithValue(r.Context(), APIClientAuthKey, current))
		}
		authorized(w, r)
	}
}

// RequirePermission checks if user has the required permission.
func (c *Context) RequirePermission(perm auth.Permission) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if claims, ok := r.Context().Value(embedClaimsKey).(*auth.EmbedClaims); ok {
				if perm != auth.PermSiteView || claims.SiteID.String() != r.PathValue("id") {
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
				ctx := context.WithValue(r.Context(), PermissionKey, PermissionContext{UserID: GetUserIDFromContext(r), SiteRole: auth.SiteViewer})
				next(w, r.WithContext(ctx))
				return
			}
			if isSitePermission(perm) && !c.checkAgentSiteTeam(w, r) {
				return
			}
			if grant, _ := r.Context().Value(OAuthGrantKey).(*auth.OAuthGrant); grant != nil {
				c.requireOAuthSitePermission(perm, next, w, r, grant)
				return
			}
			userID := GetUserIDFromContext(r)
			apiClientAuth, _ := r.Context().Value(APIClientAuthKey).(*database.APIClientAuth)
			if userID == uuid.Nil && apiClientAuth == nil {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			if apiClientAuth != nil && apiClientAuth.IngestSiteID != uuid.Nil {
				siteID, err := siteIDFromRequest(r)
				if err != nil || perm != auth.PermSiteManageData || !apiClientAuth.CanIngest(siteID) {
					http.Error(w, "Access denied", http.StatusForbidden)
					return
				}
				ctx := context.WithValue(r.Context(), PermissionKey, PermissionContext{UserID: userID, InstanceRole: auth.InstanceUser, SiteRole: auth.SiteEditor})
				next(w, r.WithContext(ctx))
				return
			}
			instanceRole, err := c.resolveInstanceRole(r.Context(), userID, apiClientAuth)
			if err != nil {
				LoggerFromContext(r.Context()).Error("Failed to get instance role", "error", err)
				http.Error(w, "Internal error", http.StatusInternalServerError)
				return
			}

			// API clients need an explicit site grant for every site-scoped route.
			if isSitePermission(perm) && apiClientAuth != nil {
				siteID, err := siteIDFromRequest(r)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}

				siteRole, err := c.resolveSiteRole(r.Context(), userID, apiClientAuth, siteID)
				if err != nil {
					http.Error(w, "Access denied", http.StatusForbidden)
					return
				}

				if siteRole.HasPermission(perm) {
					ctx := context.WithValue(r.Context(), PermissionKey, PermissionContext{
						UserID:       userID,
						InstanceRole: instanceRole,
						SiteRole:     siteRole,
					})
					next(w, r.WithContext(ctx))
					return
				}
			}

			// Check instance-level permission for human sessions and instance-scoped API routes.
			if instanceRole.HasPermission(perm) {
				ctx := context.WithValue(r.Context(), PermissionKey, PermissionContext{
					UserID:       userID,
					InstanceRole: instanceRole,
				})
				next(w, r.WithContext(ctx))
				return
			}

			// For site-level human-session permissions, check site role after instance role.
			if isSitePermission(perm) {
				siteID, err := siteIDFromRequest(r)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}

				siteRole, err := c.resolveSiteRole(r.Context(), userID, apiClientAuth, siteID)
				if err != nil {
					http.Error(w, "Access denied", http.StatusForbidden)
					return
				}

				if siteRole.HasPermission(perm) {
					ctx := context.WithValue(r.Context(), PermissionKey, PermissionContext{
						UserID:       userID,
						InstanceRole: instanceRole,
						SiteRole:     siteRole,
					})
					next(w, r.WithContext(ctx))
					return
				}
			}

			http.Error(w, "Forbidden", http.StatusForbidden)
		}
	}
}

func (c *Context) RequireTeamCapability(capability auth.Capability) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			userID := GetUserIDFromContext(r)
			if userID == uuid.Nil || r.Context().Value(APIClientAuthKey) != nil || r.Context().Value(OAuthGrantKey) != nil {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			teamID, ok := teamIDFromRequest(r, w)
			if !ok {
				return
			}
			if !CheckAgentTeam(w, r, teamID) {
				return
			}

			if !c.userHasTeamCapability(r.Context(), teamID, userID, capability) {
				http.Error(w, "Access denied", http.StatusForbidden)
				return
			}

			next(w, r)
		}
	}
}

// RequireActiveTeamCapability checks the session's active team or the OAuth consent team.
func (c *Context) RequireActiveTeamCapability(capability auth.Capability) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if grant, _ := r.Context().Value(OAuthGrantKey).(*auth.OAuthGrant); grant != nil {
				scope, _ := r.Context().Value(oauthActionScopeKey).(string)
				if c.AuthorizeOAuthTeam(r.Context(), grant, grant.TeamID, scope, capability) != nil {
					http.Error(w, "Access denied", http.StatusForbidden)
					return
				}
				next(w, r)
				return
			}
			userID := GetUserIDFromContext(r)
			if userID == uuid.Nil || r.Context().Value(APIClientAuthKey) != nil || r.Context().Value(OAuthGrantKey) != nil {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}
			if c.Store == nil {
				http.Error(w, "Service not available", http.StatusServiceUnavailable)
				return
			}
			teamID, err := c.Store.GetActiveTenantID(r.Context(), userID)
			if err != nil {
				http.Error(w, "Unable to resolve active team", http.StatusBadRequest)
				return
			}
			if !CheckAgentTeam(w, r, teamID) {
				return
			}
			if !c.userHasTeamCapability(r.Context(), teamID, userID, capability) {
				http.Error(w, "Access denied", http.StatusForbidden)
				return
			}
			next(w, r)
		}
	}
}

func teamIDFromRequest(r *http.Request, w http.ResponseWriter) (uuid.UUID, bool) {
	return PathUUID(w, r, "id", "Invalid team ID")
}

func (c *Context) userHasTeamCapability(ctx context.Context, teamID, userID uuid.UUID, capability auth.Capability) bool {
	role, err := c.Store.GetTenantRole(ctx, teamID, userID)
	return err == nil && auth.TeamRoleHasCapability(role, capability)
}

func (c *Context) sitePermissionContext(
	ctx context.Context,
	userID uuid.UUID,
	apiClientAuth *database.APIClientAuth,
	instanceRole auth.InstanceRole,
	siteID uuid.UUID,
	perm auth.Permission,
) (context.Context, bool, error) {
	siteRole, err := c.resolveSiteRole(ctx, userID, apiClientAuth, siteID)
	if err != nil {
		return nil, false, err
	}
	if !siteRole.HasPermission(perm) {
		return nil, false, nil
	}
	return context.WithValue(ctx, PermissionKey, PermissionContext{
		UserID:       userID,
		InstanceRole: instanceRole,
		SiteRole:     siteRole,
	}), true, nil
}

// RequireSiteOrInstancePermission allows route-specific exceptions where a site
// permission can also be satisfied by a narrow instance-level permission.
func (c *Context) RequireSiteOrInstancePermission(sitePerm, instancePerm auth.Permission) func(http.HandlerFunc) http.HandlerFunc {
	return func(next http.HandlerFunc) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			if sitePerm != "" && !c.checkAgentSiteTeam(w, r) {
				return
			}
			if grant, _ := r.Context().Value(OAuthGrantKey).(*auth.OAuthGrant); grant != nil {
				c.requireOAuthSitePermission(sitePerm, next, w, r, grant)
				return
			}
			userID := GetUserIDFromContext(r)
			apiClientAuth, _ := r.Context().Value(APIClientAuthKey).(*database.APIClientAuth)
			if userID == uuid.Nil && apiClientAuth == nil {
				http.Error(w, "Unauthorized", http.StatusUnauthorized)
				return
			}

			instanceRole, err := c.resolveInstanceRole(r.Context(), userID, apiClientAuth)
			if err != nil {
				LoggerFromContext(r.Context()).Error("Failed to get instance role", "error", err)
				http.Error(w, "Internal error", http.StatusInternalServerError)
				return
			}

			if sitePerm != "" {
				siteID, err := siteIDFromRequest(r)
				if err != nil {
					http.Error(w, err.Error(), http.StatusBadRequest)
					return
				}

				siteCtx, ok, err := c.sitePermissionContext(r.Context(), userID, apiClientAuth, instanceRole, siteID, sitePerm)
				if err != nil {
					if apiClientAuth != nil {
						http.Error(w, "Access denied", http.StatusForbidden)
						return
					}
				}
				if ok {
					next(w, r.WithContext(siteCtx))
					return
				}
				if apiClientAuth != nil {
					http.Error(w, "Forbidden", http.StatusForbidden)
					return
				}
			}

			if instancePerm != "" && instanceRole.HasPermission(instancePerm) {
				ctx := context.WithValue(r.Context(), PermissionKey, PermissionContext{
					UserID:       userID,
					InstanceRole: instanceRole,
				})
				next(w, r.WithContext(ctx))
				return
			}

			http.Error(w, "Forbidden", http.StatusForbidden)
		}
	}
}

// CheckAgentTeam binds browser-agent approval to the actual resource team; it grants no authority.
func CheckAgentTeam(w http.ResponseWriter, r *http.Request, teamID uuid.UUID) bool {
	if len(r.Header.Values("X-Hitkeep-Agent")) == 0 {
		return true
	}
	expected, err := uuid.Parse(r.Header.Get("X-Hitkeep-Agent-Team"))
	if len(r.Header.Values("X-Hitkeep-Agent-Team")) != 1 || err != nil || expected != teamID {
		http.Error(w, "Team changed; refresh agent context", http.StatusConflict)
		return false
	}
	return true
}

func (c *Context) checkAgentSiteTeam(w http.ResponseWriter, r *http.Request) bool {
	if len(r.Header.Values("X-Hitkeep-Agent")) == 0 {
		return true
	}
	id, err := siteIDFromRequest(r)
	if err != nil {
		http.Error(w, err.Error(), http.StatusBadRequest)
		return false
	}
	team, err := c.Store.GetSiteTenantID(r.Context(), id)
	if err != nil {
		http.Error(w, "Access denied", http.StatusForbidden)
		return false
	}
	return CheckAgentTeam(w, r, team)
}

func isSitePermission(perm auth.Permission) bool {
	return strings.HasPrefix(string(perm), "site.")
}

func (c *Context) resolveInstanceRole(ctx context.Context, userID uuid.UUID, apiClientAuth *database.APIClientAuth) (auth.InstanceRole, error) {
	instanceRole := auth.InstanceUser
	if userID != uuid.Nil {
		var err error
		instanceRole, err = c.Store.GetInstanceRole(ctx, userID)
		if err != nil {
			return auth.InstanceUser, err
		}
	}
	if apiClientAuth != nil {
		instanceRole = auth.MinInstanceRole(instanceRole, apiClientAuth.InstanceRole)
	}
	return instanceRole, nil
}

func (c *Context) resolveSiteRole(ctx context.Context, userID uuid.UUID, apiClientAuth *database.APIClientAuth, siteID uuid.UUID) (auth.SiteRole, error) {
	var siteRole auth.SiteRole
	if userID != uuid.Nil {
		var err error
		siteRole, err = c.Store.GetSiteRole(ctx, userID, siteID)
		if err != nil {
			return "", err
		}
	}

	if apiClientAuth != nil {
		delegatedRole, ok := apiClientAuth.SiteRoles[siteID]
		if !ok {
			return "", fmt.Errorf("api client is not allowed for site %s", siteID)
		}
		if userID == uuid.Nil {
			siteRole = delegatedRole
		} else {
			siteRole = auth.MinSiteRole(siteRole, delegatedRole)
		}
	}

	return siteRole, nil
}

func siteIDFromRequest(r *http.Request) (uuid.UUID, error) {
	siteIDStr := r.PathValue("id")
	if siteIDStr == "" {
		return uuid.Nil, fmt.Errorf("site ID required")
	}

	siteID, err := uuid.Parse(siteIDStr)
	if err != nil {
		return uuid.Nil, fmt.Errorf("invalid site ID")
	}

	return siteID, nil
}
