import { Routes } from '@angular/router';
import { setupGuard } from '@guards/setup-guard';
import { authGuard } from '@guards/auth-guard';
import { privateFrameGuard } from '@guards/private-frame-guard';
import { capabilityGuard } from '@guards/capability-guard';
import { cloudSignupGuard } from '@guards/cloud-signup-guard';
import { importExportDefaultGuard } from '@pages/import-export/import-export-default.guard';
import { overviewDefaultGuard } from '@pages/overview/overview-default.guard';
import { siteSettingsSectionGuard, siteSettingsSiteGuard } from '@pages/site-settings/site-settings.guard';
import { INSTANCE_CAPABILITIES, SITE_CAPABILITIES, TEAM_CAPABILITIES } from '@core/access/capabilities';
import type { DashboardTitleScope } from '@services/dashboard-title.service';

const titleData = (titleKey: string, titleScope: DashboardTitleScope = 'none') => ({ titleKey, titleScope });

export const routes: Routes = [
    { path: 'auth/native/manage', loadComponent: () => import('@pages/native-auth/native-manage').then((m) => m.NativeManagePage), canActivate: [setupGuard, authGuard], data: titleData('nativeAuth.management.title') },
    { path: 'auth/native/consent', loadComponent: () => import('@pages/native-auth/native-consent').then((m) => m.NativeConsentPage), canActivate: [setupGuard, authGuard], data: titleData('nativeAuth.title') },
    {
        path: 'account-deleted',
        loadComponent: () => import('@pages/account-deleted/account-deleted').then((m) => m.AccountDeleted),
        data: titleData('settings.user.deletion.completedTitle')
    },
    {
        path: 'embed/:siteId',
        loadComponent: () => import('@pages/embed/embed').then((m) => m.EmbedDashboard),
        children: [
            { path: 'dashboard', loadComponent: () => import('@pages/dashboard/dashboard').then((m) => m.Dashboard), data: titleData('nav.dashboard', 'site') },
            { path: 'events', loadComponent: () => import('@pages/events/events').then((m) => m.Events), data: titleData('nav.events', 'site') },
            { path: 'goals', loadComponent: () => import('@pages/goals/goals').then((m) => m.Goals), data: titleData('nav.goals', 'site') },
            { path: 'funnels', loadComponent: () => import('@pages/funnels/funnels').then((m) => m.Funnels), data: titleData('nav.funnels', 'site') },
            { path: 'ecommerce', loadComponent: () => import('@pages/ecommerce/ecommerce').then((m) => m.EcommercePage), data: titleData('nav.ecommerce', 'site') },
            { path: 'web-vitals', loadComponent: () => import('@pages/web-vitals/web-vitals').then((m) => m.WebVitalsPage), data: titleData('nav.webVitals', 'site') },
            { path: 'ai-agents', loadComponent: () => import('@pages/ai-agents/ai-agents-page').then((m) => m.AIAgentsPage), data: titleData('nav.aiAgents', 'site') },
            { path: 'ai-chatbots', loadComponent: () => import('@pages/ai-chatbots/ai-chatbots').then((m) => m.AIChatbots), data: titleData('nav.aiChatbots', 'site') },
            { path: 'utm', loadComponent: () => import('@pages/utm/utm-analytics').then((m) => m.UtmAnalytics), data: titleData('nav.utm', 'site') },
            { path: '', redirectTo: 'dashboard', pathMatch: 'full' }
        ]
    },
    {
        path: 'oauth/consent',
        loadComponent: () => import('@pages/oauth/oauth-consent').then((m) => m.OAuthConsentPage),
        canActivate: [setupGuard, authGuard],
        data: titleData('oauth.consentTitle')
    },
    {
        path: 'error',
        loadComponent: () => import('@pages/error/application-error-page').then((m) => m.ApplicationErrorPage),
        data: titleData('applicationError.generic.title')
    },
    {
        path: 'setup',
        loadComponent: () => import('@pages/setup/setup').then((m) => m.Setup),
        canActivate: [setupGuard],
        data: titleData('setup.createAdminAction')
    },
    {
        path: 'login',
        loadComponent: () => import('@pages/login/login').then((m) => m.Login),
        canActivate: [setupGuard],
        data: titleData('login.signIn')
    },
    {
        path: 'signup',
        loadComponent: () => import('@pages/signup/signup').then((m) => m.Signup),
        canActivate: [cloudSignupGuard],
        data: titleData('signup.pageTitle')
    },
    {
        path: 'signup/verified',
        loadComponent: () => import('@pages/signup/verified-signup').then((m) => m.VerifiedSignup),
        canActivate: [setupGuard, authGuard],
        data: titleData('signup.verified.title')
    },
    {
        path: 'signup/social/complete',
        loadComponent: () => import('@pages/signup/social-signup').then((m) => m.SocialSignup),
        canActivate: [cloudSignupGuard],
        data: titleData('social.completeSignupTitle')
    },
    {
        path: 'forgot-password',
        loadComponent: () => import('@pages/password/forgot-password').then((m) => m.ForgotPassword),
        data: titleData('password.forgot.title')
    },
    {
        path: 'reset-password',
        loadComponent: () => import('@pages/password/reset-password').then((m) => m.ResetPassword),
        data: titleData('password.reset.title')
    },
    {
        path: 'report-confirmation',
        loadComponent: () => import('@pages/report-confirmation/report-confirmation').then((m) => m.ReportConfirmation),
        data: titleData('reportConfirmation.title')
    },
    {
        path: 'accept-invite',
        loadComponent: () => import('@pages/invite/accept-invite').then((m) => m.AcceptInvite),
        data: titleData('invite.accept.title')
    },
    {
        path: 'qr-share/:token',
        loadComponent: () => import('@pages/qr-share/qr-share').then((m) => m.QRSharePage),
        canActivate: [setupGuard],
        data: titleData('qrCodes.share.title')
    },
    {
        path: '',
        loadComponent: () => import('@layout/main-layout').then((m) => m.MainLayout),
        canActivate: [setupGuard, authGuard],
        children: [
            {
                path: 'share/:token',
                loadComponent: () => import('@pages/share/share').then((m) => m.ShareDashboard),
                children: [
                    {
                        path: 'dashboard',
                        loadComponent: () => import('@pages/dashboard/dashboard').then((m) => m.Dashboard),
                        data: titleData('nav.dashboard', 'site')
                    },
                    {
                        path: 'opportunities',
                        loadComponent: () => import('@pages/opportunities/opportunities').then((m) => m.OpportunitiesPage),
                        data: titleData('nav.opportunities', 'site')
                    },
                    {
                        path: 'events',
                        loadComponent: () => import('@pages/events/events').then((m) => m.Events),
                        data: titleData('nav.events', 'site')
                    },
                    {
                        path: 'web-vitals',
                        loadComponent: () => import('@pages/web-vitals/web-vitals').then((m) => m.WebVitalsPage),
                        data: titleData('nav.webVitals', 'site')
                    },
                    {
                        path: 'ai-agents',
                        loadComponent: () => import('@pages/ai-agents/ai-agents-page').then((m) => m.AIAgentsPage),
                        data: titleData('nav.aiAgents', 'site')
                    },
                    // Legacy deep links from the two-tab era; relative so the
                    // share/:token prefix survives.
                    { path: 'ai-visibility', pathMatch: 'full', redirectTo: 'ai-agents' },
                    { path: 'ai-agents/crawlers', pathMatch: 'full', redirectTo: 'ai-agents' },
                    {
                        path: 'ai-chatbots',
                        loadComponent: () => import('@pages/ai-chatbots/ai-chatbots').then((m) => m.AIChatbots),
                        data: titleData('nav.aiChatbots', 'site')
                    },
                    {
                        path: 'ecommerce',
                        loadComponent: () => import('@pages/ecommerce/ecommerce').then((m) => m.EcommercePage),
                        data: titleData('nav.ecommerce', 'site')
                    },
                    {
                        path: 'goals',
                        loadComponent: () => import('@pages/goals/goals').then((m) => m.Goals),
                        data: titleData('nav.goals', 'site')
                    },
                    {
                        path: 'funnels',
                        loadComponent: () => import('@pages/funnels/funnels').then((m) => m.Funnels),
                        data: titleData('nav.funnels', 'site')
                    },
                    {
                        path: 'utm',
                        loadComponent: () => import('@pages/utm/utm').then((m) => m.UtmHub),
                        data: titleData('nav.utm', 'site'),
                        children: [
                            { path: '', pathMatch: 'full', loadComponent: () => import('@pages/utm/utm-analytics').then((m) => m.UtmAnalytics) },
                            {
                                path: 'qr-codes',
                                loadComponent: () => import('@pages/utm/qr-codes/qr-codes').then((m) => m.QRCodesPage),
                                data: titleData('nav.qrCodes', 'site')
                            },
                            {
                                path: 'qr-codes/:qrID',
                                loadComponent: () => import('@pages/utm/qr-codes/qr-codes').then((m) => m.QRCodesPage),
                                data: titleData('nav.qrCodes', 'site')
                            }
                        ]
                    },
                    { path: '', redirectTo: 'dashboard', pathMatch: 'full' }
                ]
            },
            {
                path: 'dashboard',
                loadComponent: () => import('@pages/dashboard/dashboard').then((m) => m.Dashboard),
                data: titleData('nav.dashboard', 'site')
            },
            {
                path: 'search-console',
                loadComponent: () => import('@pages/search-console/search-console').then((m) => m.SearchConsolePage),
                canActivate: [capabilityGuard],
                data: { ...titleData('nav.googleSearchConsole', 'site'), activeSiteCapability: SITE_CAPABILITIES.view }
            },
            {
                path: 'overview',
                loadComponent: () => import('@pages/overview/overview').then((m) => m.OverviewPage),
                data: titleData('nav.overview', 'team')
            },
            {
                path: 'opportunities',
                loadComponent: () => import('@pages/opportunities/opportunities').then((m) => m.OpportunitiesPage),
                data: titleData('nav.opportunities', 'site')
            },
            {
                path: 'goals',
                loadComponent: () => import('@pages/goals/goals').then((m) => m.Goals),
                data: titleData('nav.goals', 'site')
            },
            {
                path: 'funnels',
                loadComponent: () => import('@pages/funnels/funnels').then((m) => m.Funnels),
                data: titleData('nav.funnels', 'site')
            },
            {
                path: 'events',
                loadComponent: () => import('@pages/events/events').then((m) => m.Events),
                data: titleData('nav.events', 'site')
            },
            { path: 'broken-links', loadComponent: () => import('@pages/broken-links/broken-links').then((m) => m.BrokenLinksPage), data: titleData('nav.brokenLinks', 'site') },
            {
                path: 'web-vitals',
                loadComponent: () => import('@pages/web-vitals/web-vitals').then((m) => m.WebVitalsPage),
                data: titleData('nav.webVitals', 'site')
            },
            {
                path: 'ai-agents',
                loadComponent: () => import('@pages/ai-agents/ai-agents-page').then((m) => m.AIAgentsPage),
                data: titleData('nav.aiAgents', 'site')
            },
            // Legacy deep links from the two-tab era.
            { path: 'ai-visibility', pathMatch: 'full', redirectTo: 'ai-agents' },
            { path: 'ai-agents/crawlers', pathMatch: 'full', redirectTo: 'ai-agents' },
            {
                path: 'ai-chatbots',
                loadComponent: () => import('@pages/ai-chatbots/ai-chatbots').then((m) => m.AIChatbots),
                data: titleData('nav.aiChatbots', 'site')
            },
            {
                path: 'ecommerce',
                loadComponent: () => import('@pages/ecommerce/ecommerce').then((m) => m.EcommercePage),
                data: titleData('nav.ecommerce', 'site')
            },
            {
                path: 'utm',
                loadComponent: () => import('@pages/utm/utm').then((m) => m.UtmHub),
                data: titleData('nav.utm', 'site'),
                children: [
                    { path: '', pathMatch: 'full', loadComponent: () => import('@pages/utm/utm-analytics').then((m) => m.UtmAnalytics) },
                    {
                        path: 'builder',
                        loadComponent: () => import('@pages/utm/builder/utm-builder').then((m) => m.UtmBuilder),
                        data: titleData('nav.utmBuilder', 'site')
                    },
                    {
                        path: 'qr-codes',
                        loadComponent: () => import('@pages/utm/qr-codes/qr-codes').then((m) => m.QRCodesPage),
                        data: titleData('nav.qrCodes', 'site')
                    },
                    {
                        path: 'qr-codes/:qrID',
                        loadComponent: () => import('@pages/utm/qr-codes/qr-codes').then((m) => m.QRCodesPage),
                        data: titleData('nav.qrCodes', 'site')
                    }
                ]
            },
            {
                path: 'sites/:siteId/settings',
                canActivate: [siteSettingsSiteGuard],
                loadComponent: () => import('@pages/site-settings/site-settings').then((m) => m.SiteSettingsPage),
                children: [
                    { path: '', pathMatch: 'full', redirectTo: 'general' },
                    {
                        path: 'general',
                        loadComponent: () => import('@pages/site-settings/site-general-settings-page').then((m) => m.SiteGeneralSettingsPage),
                        data: titleData('sites.settings.tabs.general', 'site')
                    },
                    {
                        path: 'tracking',
                        loadComponent: () => import('@pages/site-settings/site-tracking-settings-page').then((m) => m.SiteTrackingSettingsPage),
                        data: titleData('sites.settings.tabs.tracking', 'site')
                    },
                    {
                        path: 'filtering',
                        loadComponent: () => import('@pages/site-settings/site-filtering-settings-page').then((m) => m.SiteFilteringSettingsPage),
                        canActivate: [siteSettingsSectionGuard],
                        data: {
                            ...titleData('sites.settings.tabs.filtering', 'site'),
                            siteSettingsSection: 'filtering'
                        }
                    },
                    {
                        path: 'alerts',
                        loadComponent: () => import('@features/sites/components/site-alerts-settings').then((m) => m.SiteAlertsSettings),
                        canActivate: [siteSettingsSectionGuard],
                        data: { ...titleData('sites.settings.tabs.alerts', 'site'), siteSettingsSection: 'alerts' }
                    },
                    {
                        path: 'retention',
                        loadComponent: () => import('@pages/site-settings/site-retention-settings-page').then((m) => m.SiteRetentionSettingsPage),
                        canActivate: [siteSettingsSectionGuard],
                        data: {
                            ...titleData('sites.settings.tabs.retention', 'site'),
                            siteSettingsSection: 'retention'
                        }
                    },
                    {
                        path: 'access',
                        loadComponent: () => import('@pages/site-settings/site-access-settings-page').then((m) => m.SiteAccessSettingsPage),
                        canActivate: [siteSettingsSectionGuard],
                        data: {
                            ...titleData('sites.settings.tabs.access', 'site'),
                            siteSettingsSection: 'access'
                        }
                    },
                    {
                        path: 'share',
                        loadComponent: () => import('@pages/site-settings/site-share-settings-page').then((m) => m.SiteShareSettingsPage),
                        canActivate: [siteSettingsSectionGuard],
                        data: {
                            ...titleData('sites.settings.tabs.share', 'site'),
                            siteSettingsSection: 'share'
                        }
                    },
                    {
                        path: 'danger-zone',
                        loadComponent: () => import('@pages/site-settings/site-danger-zone-page').then((m) => m.SiteDangerZonePage),
                        canActivate: [siteSettingsSectionGuard],
                        data: {
                            ...titleData('sites.settings.tabs.dangerZone', 'site'),
                            siteSettingsSection: 'danger-zone'
                        }
                    }
                ]
            },
            {
                path: 'settings',
                loadChildren: () => import('@pages/settings/settings.routes').then((m) => m.SETTINGS_ROUTES)
            },
            {
                path: 'integration/assistants',
                loadComponent: () => import('@pages/integration/assistants/assistants').then((m) => m.AssistantsPage),
                data: titleData('assistants.title')
            },
            {
                path: 'integration/dataforseo',
                loadComponent: () => import('@pages/integration/dataforseo/dataforseo').then((m) => m.DataForSEOPage),
                canActivate: [capabilityGuard],
                data: { ...titleData('integration.dataforseo.title', 'team'), activeTeamCapability: TEAM_CAPABILITIES.manageIntegrations, requireTeamAdmin: true }
            },
            {
                path: 'integration/api-clients',
                loadComponent: () => import('@pages/integration/api-clients/api-clients-hub').then((m) => m.ApiClientsHub),
                data: titleData('nav.apiClients', 'team'),
                children: [
                    { path: '', pathMatch: 'full', redirectTo: 'clients' },
                    {
                        path: 'clients',
                        loadComponent: () => import('@pages/integration/api-clients/api-clients').then((m) => m.APIClientsPage),
                        data: titleData('nav.apiClients', 'team')
                    },
                    {
                        path: 'reference',
                        loadComponent: () => import('@pages/integration/api-reference/api-reference').then((m) => m.APIReferencePage),
                        data: titleData('nav.apiReference')
                    }
                ]
            },
            {
                path: 'integration/oauth-clients',
                loadComponent: () => import('@pages/integration/oauth-clients/oauth-clients').then((m) => m.OAuthClientsPage),
                canActivate: [capabilityGuard],
                data: { ...titleData('oauthClients.title', 'team'), activeTeamCapability: TEAM_CAPABILITIES.manageApiClients }
            },
            {
                path: 'integration/api-reference',
                pathMatch: 'full',
                redirectTo: '/integration/api-clients/reference'
            },
            {
                path: 'integration/webhooks',
                loadComponent: () => import('@pages/integration/webhooks/webhooks').then((m) => m.WebhooksPage),
                data: titleData('nav.webhooks', 'site')
            },
            {
                path: 'integration/google-search-console',
                pathMatch: 'full',
                redirectTo: '/search-console?tab=connection'
            },
            {
                path: 'import-export',
                loadComponent: () => import('@pages/import-export/import-export').then((m) => m.ImportExportPage),
                data: titleData('nav.importExport', 'site'),
                children: [
                    {
                        path: '',
                        pathMatch: 'full',
                        canActivate: [importExportDefaultGuard],
                        children: []
                    },
                    {
                        path: 'import',
                        loadComponent: () => import('@pages/import-export/import/import').then((m) => m.ImportPage),
                        data: titleData('importExport.title', 'site')
                    },
                    {
                        path: 'export',
                        loadComponent: () => import('@pages/import-export/import-export-export').then((m) => m.ImportExportExportPage),
                        data: titleData('importExport.title', 'site')
                    },
                    {
                        path: 'migration',
                        loadComponent: () => import('@pages/import-export/migration/migration').then((m) => m.MigrationPage),
                        data: titleData('importExport.title', 'team')
                    },
                    {
                        path: 'activity',
                        loadComponent: () => import('@pages/import-export/activity/activity').then((m) => m.ActivityPage),
                        data: titleData('importExport.title', 'team')
                    }
                ]
            },
            {
                path: 'admin',
                children: [
                    {
                        path: 'status',
                        loadComponent: () => import('@pages/admin/admin-settings').then((m) => m.AdminSettings),
                        canActivate: [capabilityGuard],
                        data: {
                            ...titleData('nav.systemStatus'),
                            adminPage: 'status',
                            instanceCapability: INSTANCE_CAPABILITIES.viewSystem
                        }
                    },
                    {
                        path: 'exclusions',
                        loadComponent: () => import('@pages/admin/components/admin-global-exclusion-settings').then((m) => m.AdminGlobalExclusionSettings),
                        canActivate: [capabilityGuard],
                        data: { ...titleData('admin.exclusions.title'), instanceCapability: INSTANCE_CAPABILITIES.manageSiteExclusions }
                    },
                    {
                        path: 'system',
                        loadComponent: () => import('@pages/admin/admin-settings').then((m) => m.AdminSettings),
                        canActivate: [capabilityGuard],
                        data: {
                            ...titleData('nav.systemSettings'),
                            adminPage: 'settings',
                            instanceCapability: INSTANCE_CAPABILITIES.manageUsers
                        }
                    },
                    {
                        path: 'team',
                        loadComponent: () => import('@pages/admin/team/team-admin').then((m) => m.TeamAdminPage),
                        canActivate: [capabilityGuard],
                        data: { activeTeamCapability: TEAM_CAPABILITIES.manageSettings },
                        children: [
                            { path: '', pathMatch: 'full', redirectTo: 'overview' },
                            {
                                path: 'overview',
                                loadComponent: () => import('@pages/admin/team/team-overview').then((m) => m.TeamOverviewPage),
                                data: titleData('admin.team.tabs.overview', 'team')
                            },
                            {
                                path: 'members',
                                children: [
                                    {
                                        path: '',
                                        loadComponent: () => import('@pages/admin/team/team-members').then((m) => m.TeamMembersPage),
                                        data: titleData('admin.team.tabs.members', 'team')
                                    },
                                    {
                                        path: 'invite',
                                        loadComponent: () => import('@pages/admin/team/team-members').then((m) => m.TeamMembersPage),
                                        data: {
                                            ...titleData('admin.team.tabs.members', 'team'),
                                            openInvite: true
                                        }
                                    }
                                ]
                            },
                            {
                                path: 'api-clients',
                                loadComponent: () => import('@pages/admin/team/team-api-clients').then((m) => m.TeamAPIClientsPage),
                                data: titleData('admin.team.tabs.apiClients', 'team')
                            },
                            {
                                path: 'exclusions',
                                loadComponent: () => import('@pages/admin/team/team-exclusions').then((m) => m.TeamExclusionsPage),
                                data: titleData('admin.team.tabs.exclusions', 'team')
                            },
                            {
                                path: 'sso',
                                loadComponent: () => import('@pages/admin/team/team-sso').then((m) => m.TeamSSOPage),
                                data: titleData('admin.team.tabs.sso', 'team')
                            },
                            {
                                path: 'custom-domains',
                                loadComponent: () => import('@pages/admin/team/team-custom-domains').then((m) => m.TeamCustomDomainsPage),
                                data: titleData('admin.team.tabs.customDomains', 'team')
                            },
                            {
                                path: 'branding',
                                loadComponent: () => import('@pages/admin/team/team-branding').then((m) => m.TeamBrandingPage),
                                data: titleData('admin.team.tabs.branding', 'team')
                            },
                            {
                                path: 'activity',
                                loadComponent: () => import('@pages/admin/team/team-audit').then((m) => m.TeamAuditPage),
                                canActivate: [capabilityGuard],
                                data: {
                                    ...titleData('admin.team.tabs.activity', 'team'),
                                    activeTeamCapability: TEAM_CAPABILITIES.viewAudit
                                }
                            },
                            {
                                path: 'danger-zone',
                                loadComponent: () => import('@pages/admin/team/team-danger-zone').then((m) => m.TeamDangerZonePage),
                                data: titleData('admin.team.tabs.dangerZone', 'team')
                            },
                            {
                                path: 'settings',
                                pathMatch: 'full',
                                redirectTo: 'api-clients'
                            },
                            {
                                path: 'tracking-domains',
                                pathMatch: 'full',
                                redirectTo: 'custom-domains'
                            }
                        ]
                    },
                    { path: '', redirectTo: 'team', pathMatch: 'full' }
                ]
            },
            {
                path: '',
                pathMatch: 'full',
                canActivate: [overviewDefaultGuard],
                children: []
            }
        ]
    },
    {
        path: '**',
        loadComponent: () => import('@pages/error/application-error-page').then((m) => m.ApplicationErrorPage),
        data: {
            ...titleData('applicationError.notFound.title'),
            applicationErrorKind: 'not-found'
        }
    }
];

for (const route of routes) {
    route.canActivate = [privateFrameGuard, ...(route.canActivate ?? [])];
    route.canActivateChild = [privateFrameGuard, ...(route.canActivateChild ?? [])];
}
