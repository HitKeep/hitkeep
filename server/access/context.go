package access

import (
	"context"
	"fmt"
	stduuid "uuid"

	"github.com/google/uuid"

	"hitkeep/api"
	authcore "hitkeep/auth"
	"hitkeep/database"
	"hitkeep/entitlements"
)

type Builder struct {
	Store *database.Store
	// Limits derives plan-limit capabilities such as CanCreateTeams. A nil
	// Limits is permissive, matching deployments without managed-cloud limits.
	Limits *entitlements.Service
}

func (b Builder) ForUser(ctx context.Context, userID uuid.UUID) (api.PermissionContext, error) {
	sites, err := b.Store.GetSites(ctx, userID)
	if err != nil {
		return api.PermissionContext{}, fmt.Errorf("list sites: %w", err)
	}
	return b.ForUserSites(ctx, userID, sites)
}

func (b Builder) ForUserSites(ctx context.Context, userID uuid.UUID, sites []api.Site) (api.PermissionContext, error) {
	instanceRole, err := b.Store.GetInstanceRole(ctx, userID)
	if err != nil {
		return api.PermissionContext{}, fmt.Errorf("get instance role: %w", err)
	}

	activeTeamID, activeTeamRole := b.activeTeamContext(ctx, userID)
	siteRoles, siteCapabilities, err := b.siteAccess(ctx, userID, activeTeamID, sites, instanceRole)
	if err != nil {
		return api.PermissionContext{}, err
	}
	var activeTeamIDValue *uuid.UUID
	if activeTeamID != uuid.Nil {
		activeTeamIDValue = &activeTeamID
	}
	instanceCapabilities := authcore.InstanceCapabilities(instanceRole)

	return api.PermissionContext{
		InstanceRole:           string(instanceRole),
		Permissions:            siteRoles,
		InstancePermissions:    instanceCapabilities,
		InstanceCapabilities:   instanceCapabilities,
		SiteCapabilities:       siteCapabilities,
		ActiveTeamID:           activeTeamIDValue,
		ActiveTeamRole:         activeTeamRole,
		ActiveTeamCapabilities: authcore.TeamCapabilities(activeTeamRole),
		CanCreateTeams:         b.canCreateTeams(ctx, userID),
	}, nil
}

func (b Builder) canCreateTeams(ctx context.Context, userID uuid.UUID) bool {
	if b.Limits == nil {
		return true
	}
	return b.Limits.CanCreateTeam(ctx, userID) == nil
}

func (b Builder) siteAccess(ctx context.Context, userID, teamID uuid.UUID, sites []api.Site, instanceRole authcore.InstanceRole) (map[string]string, map[string][]string, error) {
	ids := make([]stduuid.UUID, len(sites))
	for i, site := range sites {
		ids[i] = stduuid.UUID(site.ID)
	}
	bindings, err := b.Store.ListSiteBindings(ctx, stduuid.UUID(userID), stduuid.UUID(teamID), ids)
	if err != nil {
		return nil, nil, fmt.Errorf("resolve site roles: %w", err)
	}

	siteRoles := make(map[string]string, len(bindings))
	siteCapabilities := make(map[string][]string, len(bindings))
	for _, binding := range bindings {
		id := binding.Site.ID.String()
		siteRoles[id] = string(binding.Role)
		siteCapabilities[id] = authcore.SiteCapabilities(binding.Role)
	}

	// Operators may see sites without a direct role. Never manufacture a
	// grant for them or silently accept a missing role for a regular user.
	if !instanceRole.HasPermission(authcore.PermInstanceViewAllSites) {
		for _, site := range sites {
			if _, ok := siteRoles[site.ID.String()]; !ok {
				return nil, nil, fmt.Errorf("resolve site role %s: %w", site.ID, database.ErrSiteAccessDenied)
			}
		}
	}
	return siteRoles, siteCapabilities, nil
}

func (b Builder) activeTeamContext(ctx context.Context, userID uuid.UUID) (uuid.UUID, string) {
	activeTeamID, err := b.Store.GetActiveTenantID(ctx, userID)
	if err != nil || activeTeamID == uuid.Nil {
		return uuid.Nil, ""
	}
	role, err := b.Store.GetTenantRole(ctx, activeTeamID, userID)
	if err != nil {
		return activeTeamID, ""
	}
	return activeTeamID, role
}
