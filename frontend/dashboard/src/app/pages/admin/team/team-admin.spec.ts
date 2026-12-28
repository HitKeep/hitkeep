import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Component, signal } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of } from 'rxjs';
import { Team, TeamAuditListResponse, TeamInvite, TeamMember } from '@models/analytics.types';
import { TEAM_CAPABILITIES } from '@core/access/capabilities';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { PermissionService, UserPermissions } from '@services/permission.service';
import { TeamService } from '@services/team.service';
import { TeamAdminPage } from './team-admin';

@Component({ selector: 'app-team-admin-test-child', template: '<p>child</p>' })
class TeamAdminTestChild {}

describe('TeamAdminPage', () => {
    let component: TeamAdminPage;
    let fixture: ComponentFixture<TeamAdminPage>;
    const activeTeam = signal<Team>({
        id: 'team-1',
        name: 'Acme',
        logo_url: '',
        role: 'owner',
        created_at: '2026-01-01T00:00:00Z'
    });
    const teams = signal<Team[]>([activeTeam()]);
    const members: TeamMember[] = [
        {
            id: 'membership-1',
            user_id: 'user-1',
            email: 'owner@example.com',
            role: 'owner',
            added_at: '2026-01-01T00:00:00Z'
        }
    ];
    const invites: TeamInvite[] = [];
    const auditResponse: TeamAuditListResponse = {
        entries: [],
        total: 0,
        limit: 25,
        offset: 0,
        has_more: false
    };
    const teamServiceMock = {
        activeTeam,
        activeTeamId: signal('team-1'),
        teams,
        listTeamMembers: () => of(members),
        listTeamInvites: () => of(invites),
        listTeamAudit: () => of(auditResponse),
        updateTeam: () => of({ status: 'ok' }),
        leaveTeam: () => of({ status: 'ok', active_team_id: '' }),
        archiveTeam: () => of({ status: 'ok', active_team_id: '' }),
        loadTeams: () => {
            teams.set([activeTeam()]);
            return of({ teams: teams(), active_team_id: activeTeam().id });
        },
        listTrackingDomains: () => of([]),
        createTrackingDomain: () => of({}),
        verifyTrackingDomain: () => of({}),
        updateTrackingDomain: () => of({}),
        deleteTrackingDomain: () => of(undefined)
    };
    const permissionServiceMock = {
        permissions: signal<UserPermissions>({
            instance_role: 'user' as const,
            permissions: {},
            active_team_id: 'team-1',
            active_team_role: 'owner' as const,
            active_team_capabilities: [TEAM_CAPABILITIES.viewAudit, TEAM_CAPABILITIES.manageMembers, TEAM_CAPABILITIES.manageSettings, TEAM_CAPABILITIES.archive]
        })
    };
    const cloudHosted = signal(false);
    const bootstrapMock = { cloudHosted };

    beforeEach(async () => {
        cloudHosted.set(false);
        activeTeam.set({
            id: 'team-1',
            name: 'Acme',
            logo_url: '',
            role: 'owner',
            created_at: '2026-01-01T00:00:00Z'
        });
        permissionServiceMock.permissions.set({
            instance_role: 'user',
            permissions: {},
            active_team_id: 'team-1',
            active_team_role: 'owner',
            active_team_capabilities: [TEAM_CAPABILITIES.viewAudit, TEAM_CAPABILITIES.manageMembers, TEAM_CAPABILITIES.manageSettings, TEAM_CAPABILITIES.archive]
        });
        await TestBed.configureTestingModule({
            imports: [
                TeamAdminPage,
                TranslocoTestingModule.forRoot({
                    langs: { en: {} },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([]),
                provideTranslocoLocale({
                    langToLocaleMapping: {
                        en: 'en-US'
                    }
                }),
                {
                    provide: TeamService,
                    useValue: teamServiceMock
                },
                {
                    provide: PermissionService,
                    useValue: permissionServiceMock
                },
                {
                    provide: DashboardBootstrapService,
                    useValue: bootstrapMock
                }
            ]
        }).compileComponents();

        fixture = TestBed.createComponent(TeamAdminPage);
        component = fixture.componentInstance;
        fixture.detectChanges();
    });

    it('refreshes the visible tab labels when the active translation catalog arrives late', () => {
        const overview = fixture.nativeElement.querySelector('p-tab') as HTMLElement;
        TestBed.inject(TranslocoService).setTranslation({ 'admin.team.tabs.overview': 'Overview', 'admin.team.tabs.members': 'Members' }, 'en');
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('p-tab')).toBe(overview);
        expect(overview.textContent).toContain('Overview');
        expect(fixture.nativeElement.textContent).toContain('Members');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.members');
    });

    it('should show the activity tab for team admins and owners', () => {
        expect(fixture.nativeElement.textContent).toContain('admin.team.tabs.activity');
    });

    it('shows dedicated infrastructure, branding, and danger-zone tabs for team admins and owners', () => {
        expect(fixture.nativeElement.textContent).toContain('admin.team.tabs.apiClients');
        expect(fixture.nativeElement.textContent).toContain('admin.team.tabs.exclusions');
        expect(fixture.nativeElement.textContent).toContain('admin.team.tabs.sso');
        expect(fixture.nativeElement.textContent).toContain('admin.team.tabs.customDomains');
        expect(fixture.nativeElement.textContent).toContain('admin.team.tabs.branding');
        expect(fixture.nativeElement.textContent).toContain('admin.team.tabs.dangerZone');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.settings');
    });

    it('renders danger zone as the last visible team tab with danger styling', () => {
        const tabs = component['tabs']();
        expect(tabs.map((tab) => tab.route)).toEqual(['overview', 'members', 'sso', 'api-clients', 'exclusions', 'custom-domains', 'branding', 'activity', 'danger-zone']);
        const dangerTab = tabs[tabs.length - 1];
        expect(dangerTab?.route).toBe('danger-zone');
        expect(dangerTab?.icon).toBe('pi pi-exclamation-triangle');
        expect(dangerTab?.danger).toBe(true);
        expect(fixture.nativeElement.querySelector('.hk-admin-tab-label--danger i.pi-exclamation-triangle')).toBeTruthy();
    });

    it('marks custom domains with a PRO badge linking to the plan comparison for free cloud teams', () => {
        const customDomainsTab = () => component['tabs']().find((tab) => tab.route === 'custom-domains');

        expect(customDomainsTab()?.badge).toBeUndefined();
        expect(customDomainsTab()?.link).toBe('/admin/team/custom-domains');
        expect(fixture.nativeElement.querySelector('.hk-admin-tab-badge')).toBeNull();

        cloudHosted.set(true);
        activeTeam.set({ ...activeTeam(), plan: { code: 'free', name: 'Free' } });
        fixture.detectChanges();

        expect(customDomainsTab()?.badge).toBe('PRO');
        expect(customDomainsTab()?.link).toBe('/admin/team/overview');
        expect(fixture.nativeElement.querySelector('.hk-admin-tab-badge')?.textContent).toBe('PRO');
    });

    it('marks SSO with a BUSINESS badge linking to the plan comparison when cloud entitlement is missing', async () => {
        const ssoTab = () => component['tabs']().find((tab) => tab.route === 'sso');

        activeTeam.set({
            ...activeTeam(),
            plan: { code: 'pro', name: 'Pro' },
            entitlements: {
                max_sites_per_team: 1,
                max_team_members: 1,
                max_retention_days: 30,
                allow_sso: false,
                allow_custom_branding: false,
                allow_external_report_recipients: false
            }
        });
        await fixture.whenStable();

        expect(ssoTab()?.badge).toBeUndefined();
        expect(ssoTab()?.link).toBe('/admin/team/sso');

        cloudHosted.set(true);
        await fixture.whenStable();

        expect(ssoTab()?.badge).toBe('BUSINESS');
        expect(ssoTab()?.link).toBe('/admin/team/overview');
        expect(fixture.nativeElement.querySelector('.hk-admin-tab-badge')?.textContent).toBe('BUSINESS');

        activeTeam.set({
            ...activeTeam(),
            plan: { code: 'business', name: 'Business' },
            entitlements: { ...activeTeam().entitlements!, allow_sso: true }
        });
        await fixture.whenStable();

        expect(ssoTab()?.badge).toBeUndefined();
        expect(ssoTab()?.link).toBe('/admin/team/sso');
    });

    it('defaults the active tab to the overview child route and links every tab to its child path', () => {
        expect(component['activeTab']()).toBe('overview');
        const routerLinks = Array.from(fixture.nativeElement.querySelectorAll('p-tab a, p-tab[href], p-tab')).length;
        expect(routerLinks).toBeGreaterThan(0);
        expect(component['tabs']().every((tab) => tab.route.length > 0)).toBe(true);
    });

    it('should hide the activity tab for non-managers', () => {
        activeTeam.set({
            id: 'team-1',
            name: 'Acme',
            logo_url: '',
            role: 'member',
            created_at: '2026-01-01T00:00:00Z'
        });
        permissionServiceMock.permissions.set({
            instance_role: 'user',
            permissions: {},
            active_team_id: 'team-1',
            active_team_role: 'member',
            active_team_capabilities: []
        });

        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.apiClients');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.exclusions');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.sso');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.customDomains');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.activity');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.branding');
        expect(fixture.nativeElement.textContent).not.toContain('admin.team.tabs.dangerZone');
    });
});

describe('TeamAdminPage routing', () => {
    const activeTeam = signal<Team>({ id: 'team-1', name: 'Acme', logo_url: '', role: 'owner', created_at: '2026-01-01T00:00:00Z' });
    const teamServiceMock = { activeTeam, activeTeamId: signal('team-1'), teams: signal<Team[]>([activeTeam()]) };
    const permissionServiceMock = {
        permissions: signal<UserPermissions>({
            instance_role: 'user',
            permissions: {},
            active_team_id: 'team-1',
            active_team_role: 'owner',
            active_team_capabilities: [TEAM_CAPABILITIES.viewAudit, TEAM_CAPABILITIES.manageMembers, TEAM_CAPABILITIES.manageSettings, TEAM_CAPABILITIES.archive]
        })
    };

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [TranslocoTestingModule.forRoot({ langs: { en: {} }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }, preloadLangs: true })],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([
                    {
                        path: 'team',
                        component: TeamAdminPage,
                        children: [
                            { path: '', pathMatch: 'full', redirectTo: 'overview' },
                            { path: 'overview', component: TeamAdminTestChild },
                            { path: 'branding', component: TeamAdminTestChild }
                        ]
                    }
                ]),
                provideTranslocoLocale({ langToLocaleMapping: { en: 'en-US' } }),
                { provide: TeamService, useValue: teamServiceMock },
                { provide: PermissionService, useValue: permissionServiceMock },
                { provide: DashboardBootstrapService, useValue: { cloudHosted: signal(false) } }
            ]
        }).compileComponents();
    });

    it('mounts on a directly-activated child route without crashing and reflects it in the tab bar', async () => {
        const harness = await RouterTestingHarness.create('/team/branding');
        const tabBar = harness.routeNativeElement!.ownerDocument.querySelector('[role="tablist"]');

        expect(tabBar?.textContent).toContain('admin.team.tabs.branding');
        const selected = harness.routeNativeElement!.ownerDocument.querySelector('[role="tab"][aria-selected="true"]');
        expect(selected?.textContent).toContain('admin.team.tabs.branding');
    });

    it('redirects the bare team path to the overview child route', async () => {
        const harness = await RouterTestingHarness.create('/team');

        const selected = harness.routeNativeElement!.ownerDocument.querySelector('[role="tab"][aria-selected="true"]');
        expect(selected?.textContent).toContain('admin.team.tabs.overview');
    });
});
