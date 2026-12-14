package database

import (
	"context"
	"testing"
	"time"

	"github.com/google/uuid"

	"hitkeep/auth"
)

func TestGetInstanceRoleCacheInvalidatedOnUpdate(t *testing.T) {
	t.Parallel()
	store := setupTenantStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "role-cache@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	role, err := store.GetInstanceRole(ctx, userID)
	if err != nil {
		t.Fatalf("get initial instance role: %v", err)
	}
	if role != auth.InstanceOwner {
		t.Fatalf("expected initial instance role %q, got %q", auth.InstanceOwner, role)
	}
	otherOwner, err := store.CreateUserWithoutDefaultTenant(ctx, "other-owner@example.test", "hash")
	if err != nil {
		t.Fatal(err)
	}
	if err := store.UpdateInstanceRole(ctx, otherOwner, auth.InstanceOwner, userID); err != nil {
		t.Fatal(err)
	}

	if err := store.UpdateInstanceRole(ctx, userID, auth.InstanceAdmin, userID); err != nil {
		t.Fatalf("update instance role: %v", err)
	}

	role, err = store.GetInstanceRole(ctx, userID)
	if err != nil {
		t.Fatalf("get updated instance role: %v", err)
	}
	if role != auth.InstanceAdmin {
		t.Fatalf("expected updated instance role %q, got %q", auth.InstanceAdmin, role)
	}
}

func TestGetSiteRoleFollowsActiveTenantSwitch(t *testing.T) {
	t.Parallel()
	store := setupTenantStore(t)
	ctx := context.Background()

	userID, err := store.CreateUser(ctx, "site-role-cache@example.com", "hash")
	if err != nil {
		t.Fatalf("create user: %v", err)
	}

	defaultSite, err := store.CreateSite(ctx, userID, "default-role-cache.test")
	if err != nil {
		t.Fatalf("create default site: %v", err)
	}

	role, err := store.GetSiteRole(ctx, userID, defaultSite.ID)
	if err != nil {
		t.Fatalf("get default site role: %v", err)
	}
	if role != auth.SiteOwner {
		t.Fatalf("expected default site owner role, got %q", role)
	}

	customTenantID := uuid.New()
	now := time.Now().UTC()
	if _, err := store.DB().ExecContext(ctx,
		"INSERT INTO tenants (id, name, created_at) VALUES (?, ?, ?)",
		customTenantID, "Role Cache Team", now,
	); err != nil {
		t.Fatalf("create custom tenant: %v", err)
	}
	if _, err := store.DB().ExecContext(ctx,
		"INSERT INTO tenant_members (tenant_id, user_id, role, added_by) VALUES (?, ?, ?, ?)",
		customTenantID, userID, TenantRoleOwner, userID,
	); err != nil {
		t.Fatalf("add user to custom tenant: %v", err)
	}

	if err := store.SetActiveTenantID(ctx, userID, customTenantID); err != nil {
		t.Fatalf("set active tenant: %v", err)
	}

	customSite, err := store.CreateSite(ctx, userID, "custom-role-cache.test")
	if err != nil {
		t.Fatalf("create custom site: %v", err)
	}

	if _, err := store.GetSiteRole(ctx, userID, defaultSite.ID); err == nil {
		t.Fatal("expected default tenant site access to be invalid after tenant switch")
	}

	role, err = store.GetSiteRole(ctx, userID, customSite.ID)
	if err != nil {
		t.Fatalf("get custom tenant site role: %v", err)
	}
	if role != auth.SiteOwner {
		t.Fatalf("expected custom tenant site owner role, got %q", role)
	}
}
