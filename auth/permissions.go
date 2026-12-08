package auth

import "slices"

type InstanceRole string

const (
	InstanceOwner InstanceRole = "owner"
	InstanceAdmin InstanceRole = "admin"
	InstanceUser  InstanceRole = "user"
)

type SiteRole string

const (
	SiteOwner  SiteRole = "owner"
	SiteAdmin  SiteRole = "admin"
	SiteEditor SiteRole = "editor"
	SiteViewer SiteRole = "viewer"
)

// Permission matrix
type Permission string

const (
	// Instance permissions
	PermInstanceManageUsers          Permission = "instance.manage_users"
	PermInstanceViewAllSites         Permission = "instance.view_all_sites"
	PermInstanceManageSettings       Permission = "instance.manage_settings"
	PermInstanceViewSystem           Permission = "instance.view_system"
	PermInstanceViewActivation       Permission = "instance.view_activation"
	PermInstanceManageSystem         Permission = "instance.manage_system"
	PermInstanceRunMaintenance       Permission = "instance.run_maintenance"
	PermInstanceViewAudit            Permission = "instance.view_audit"
	PermInstanceExportAudit          Permission = "instance.export_audit"
	PermInstanceManageSiteExclusions Permission = "instance.manage_site_exclusions"
	PermInstanceManageImports        Permission = "instance.manage_imports"
	PermInstanceManageWebhooks       Permission = "instance.manage_webhooks"

	// Site permissions
	PermSiteView              Permission = "site.view"
	PermSiteManageData        Permission = "site.manage_data"
	PermSiteManageGoals       Permission = "site.manage_goals"
	PermSiteManageAnnotations Permission = "site.manage_annotations"
	PermSiteManageSegments    Permission = "site.manage_segments"
	PermSiteManageTeam        Permission = "site.manage_team"
	PermSiteDelete            Permission = "site.delete"
	PermSiteManageWebhooks    Permission = "site.manage_webhooks"
)

// Role to permissions mapping
var instancePermissions = map[InstanceRole][]Permission{
	InstanceOwner: {
		PermInstanceManageUsers,
		PermInstanceViewAllSites,
		PermInstanceManageSettings,
		PermInstanceViewSystem,
		PermInstanceViewActivation,
		PermInstanceManageSystem,
		PermInstanceRunMaintenance,
		PermInstanceViewAudit,
		PermInstanceExportAudit,
		PermInstanceManageSiteExclusions,
		PermInstanceManageImports,
		PermInstanceManageWebhooks,
		PermSiteView,
		PermSiteManageData,
		PermSiteManageGoals,
		PermSiteManageAnnotations,
		PermSiteManageSegments,
		PermSiteManageTeam,
		PermSiteDelete,
		PermSiteManageWebhooks,
	},
	InstanceAdmin: {
		PermInstanceViewAllSites,
		PermInstanceViewSystem,
		PermInstanceViewActivation,
		PermInstanceRunMaintenance,
		PermInstanceViewAudit,
		PermInstanceManageSiteExclusions,
		PermInstanceManageImports,
		PermInstanceManageWebhooks,
		PermSiteView,
		PermSiteManageWebhooks,
	},
	InstanceUser: {},
}

var sitePermissions = map[SiteRole][]Permission{
	SiteOwner: {
		PermSiteView,
		PermSiteManageData,
		PermSiteManageGoals,
		PermSiteManageAnnotations,
		PermSiteManageSegments,
		PermSiteManageTeam,
		PermSiteManageWebhooks,
		PermSiteDelete,
	},
	SiteAdmin: {
		PermSiteView,
		PermSiteManageData,
		PermSiteManageGoals,
		PermSiteManageAnnotations,
		PermSiteManageSegments,
		PermSiteManageTeam,
		PermSiteManageWebhooks,
	},
	SiteEditor: {
		PermSiteView,
		PermSiteManageGoals,
		PermSiteManageAnnotations,
		PermSiteManageSegments,
	},
	SiteViewer: {
		PermSiteView,
	},
}

func (r InstanceRole) HasPermission(perm Permission) bool {
	return roleAllows(ResourceInstance, string(r), Capability(perm))
}

func (r InstanceRole) Permissions() []Permission {
	return slices.Clone(instancePermissions[r])
}

func (r SiteRole) HasPermission(perm Permission) bool {
	return roleAllows(ResourceSite, string(r), Capability(perm))
}

func (r SiteRole) Permissions() []Permission {
	return slices.Clone(sitePermissions[r])
}

// BypassesCloudLimits reports whether the instance role is exempt from
// managed-cloud plan and account limitations. Instance admins and owners act
// without plan limits in any context.
func (r InstanceRole) BypassesCloudLimits() bool {
	return r == InstanceOwner || r == InstanceAdmin
}

func IsValidInstanceRole(role InstanceRole) bool {
	switch role {
	case InstanceOwner, InstanceAdmin, InstanceUser:
		return true
	default:
		return false
	}
}

func IsValidSiteRole(role SiteRole) bool {
	switch role {
	case SiteOwner, SiteAdmin, SiteEditor, SiteViewer:
		return true
	default:
		return false
	}
}

func MinInstanceRole(a, b InstanceRole) InstanceRole {
	if instanceRoleRank(a) >= instanceRoleRank(b) {
		return a
	}
	return b
}

func MinSiteRole(a, b SiteRole) SiteRole {
	if siteRoleRank(a) >= siteRoleRank(b) {
		return a
	}
	return b
}

func CanAssignInstanceRole(actor, requested InstanceRole) bool {
	if !IsValidInstanceRole(actor) || !IsValidInstanceRole(requested) {
		return false
	}
	return instanceRoleRank(requested) >= instanceRoleRank(actor)
}

func CanAssignSiteRole(actor, requested SiteRole) bool {
	if !IsValidSiteRole(actor) || !IsValidSiteRole(requested) {
		return false
	}
	return siteRoleRank(requested) >= siteRoleRank(actor)
}

func instanceRoleRank(role InstanceRole) int {
	switch role {
	case InstanceOwner:
		return 0
	case InstanceAdmin:
		return 1
	case InstanceUser:
		return 2
	default:
		return 99
	}
}

func siteRoleRank(role SiteRole) int {
	switch role {
	case SiteOwner:
		return 0
	case SiteAdmin:
		return 1
	case SiteEditor:
		return 2
	case SiteViewer:
		return 3
	default:
		return 99
	}
}
