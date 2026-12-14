package mcpserver

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"uuid"

	"hitkeep/auth"
	"hitkeep/oauth"
	"hitkeep/testutil/testdb"
)

func BenchmarkOAuthSiteAccess(b *testing.B) {
	ctx := b.Context()
	store := testdb.Shared(b)
	user, err := store.CreateUser(ctx, "bench@example.test", "hash")
	if err != nil {
		b.Fatal(err)
	}
	team, err := store.GetActiveTenantID(ctx, user)
	if err != nil {
		b.Fatal(err)
	}
	provider, err := oauth.New(store, oauth.Options{
		Issuer: "https://analytics.example", MCPPath: "/mcp", MCPEnabled: true,
		BrowserSigningKey: []byte(strings.Repeat("b", 32)), IsLeader: func() bool { return true },
	})
	if err != nil {
		b.Fatal(err)
	}
	svc := &service{store: store, oauthProvider: provider}
	grant := &auth.OAuthGrant{
		ID: uuid.NewV7(), UserID: uuid.UUID(user), TeamID: uuid.UUID(team),
		Scopes: []string{oauth.ScopeSitesRead, oauth.ScopeAnalyticsRead}, Audience: svc.oauthAudience(),
	}
	for range 100 {
		site, err := store.CreateSite(ctx, user, fmt.Sprintf("bench-%d.example.test", len(grant.SiteIDs)))
		if err != nil {
			b.Fatal(err)
		}
		grant.SiteIDs = append(grant.SiteIDs, uuid.UUID(site.ID))
	}
	b.Run("role", func(b *testing.B) {
		for b.Loop() {
			if err := svc.authorizeOAuthSite(ctx, grant, grant.SiteIDs[0]); err != nil {
				b.Fatal(err)
			}
		}
	})
	for _, count := range []int{1, 100} {
		g := *grant
		g.SiteIDs = grant.SiteIDs[:count]
		b.Run(fmt.Sprintf("list/%d", count), func(b *testing.B) {
			for b.Loop() {
				_, result, err := svc.listOAuthSites(ctx, &g)
				if err != nil || len(result.Sites) != count {
					b.Fatalf("got %d sites, want %d: %v", len(result.Sites), count, err)
				}
			}
		})
	}
}

func TestMCPPersonalClientLosesActorMembership(t *testing.T) {
	store, site, token := setupMCPStore(t)
	authz, err := store.GetAPIClientAuth(t.Context(), token)
	if err != nil || authz == nil {
		t.Fatalf("initial auth: %+v, %v", authz, err)
	}
	svc := &service{store: store}
	ctx := context.WithValue(t.Context(), authContextKey{}, authz)
	if _, err := svc.resolveSite(ctx, site.ID); err != nil {
		t.Fatal(err)
	}
	teamID, err := store.GetSiteTenantID(t.Context(), site.ID)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Exec(t.Context(), "DELETE FROM tenant_members WHERE tenant_id = ? AND user_id = ?", teamID, authz.UserID); err != nil {
		t.Fatal(err)
	}
	authz, err = store.GetAPIClientAuth(t.Context(), token)
	if err != nil || authz == nil {
		t.Fatalf("auth after membership removal: %+v, %v", authz, err)
	}
	ctx = context.WithValue(t.Context(), authContextKey{}, authz)
	if _, err := svc.resolveSite(ctx, site.ID); err == nil {
		t.Fatal("MCP read survived actor membership removal")
	}
	_, result, err := svc.listSites(ctx, nil, struct{}{})
	if err == nil && len(result.Sites) != 0 {
		t.Fatal("MCP discovery exposed sites after membership removal")
	}
}
