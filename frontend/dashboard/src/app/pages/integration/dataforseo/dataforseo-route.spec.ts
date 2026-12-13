import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Component } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { TEAM_CAPABILITIES, TeamRole } from '@core/access/capabilities';
import { authGuard } from '@guards/auth-guard';
import { SidebarMenuService } from '@layout/sidebar-menu.service';
import { PermissionService, UserPermissions } from '@services/permission.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';
import { routes } from '../../../app.routes';
import en from '../../../../../public/i18n/en.json';

@Component({ template: '' })
class Destination {}

describe('DataForSEO navigation', () => {
    const path = 'integration/dataforseo';
    const layout = routes.find((route) => route.path === '')!;
    const route = layout.children!.find((child) => child.path === path)!;
    const grant: UserPermissions = { instance_role: 'user', permissions: {}, active_team_id: 'a', active_team_role: 'admin', active_team_capabilities: [TEAM_CAPABILITIES.manageIntegrations] };
    let permissions: PermissionService;
    let teams: TeamService;
    let menu: SidebarMenuService;

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [TranslocoTestingModule.forRoot({ langs: { en }, translocoConfig: { defaultLang: 'en', availableLangs: ['en'] }, preloadLangs: true })],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                SidebarMenuService,
                provideRouter([
                    { path, canActivate: route.canActivate, data: route.data, component: Destination },
                    { path: 'dashboard', component: Destination }
                ])
            ]
        });
        permissions = TestBed.inject(PermissionService);
        teams = TestBed.inject(TeamService);
        menu = TestBed.inject(SidebarMenuService);
        select('admin');
        permissions.applyPermissions(grant);
    });

    afterEach(() => TestBed.inject(HttpTestingController).verify());

    function select(role: TeamRole) {
        teams.applyTeams({ active_team_id: 'a', teams: [{ id: 'a', name: 'Alpha', logo_url: '', role, created_at: '' }] });
    }

    function expectVisible(visible: boolean) {
        for (const items of [menu.desktopItems(), menu.mobileItems(() => undefined)]) {
            const section = items.find((item) => item.label === en.nav.integration);
            expect(section?.items?.some((item) => item.routerLink === '/' + path && item.label === 'DataForSEO') ?? false).toBe(visible);
        }
        expect(menu.searchableItems().some((item) => item.routerLink === '/' + path)).toBe(visible);
    }

    it('is a private team page without a site requirement', () => {
        expect(layout.canActivate).toContain(authGuard);
        expect(route.loadComponent).toBeDefined();
        expect(route.data).toMatchObject({ titleKey: 'integration.dataforseo.title', titleScope: 'team', activeTeamCapability: TEAM_CAPABILITIES.manageIntegrations });
        expect(route.data?.['activeSiteCapability']).toBeUndefined();
        for (const parent of [layout.children?.find((child) => child.path === 'share/:token'), routes.find((child) => child.path === 'embed/:siteId')]) {
            expect(parent?.children?.some((child) => child.path === path)).toBe(false);
        }
    });

    it.each(['owner', 'admin'] as const)('allows a team %s with the explicit grant and no site', async (role) => {
        select(role);
        permissions.applyPermissions({ ...grant, active_team_role: role });
        expectVisible(true);
        await RouterTestingHarness.create('/' + path);
        expect(TestBed.inject(Router).url).toBe('/' + path);
    });

    it.each([
        { active_team_id: 'b' },
        { active_team_id: undefined },
        { active_team_capabilities: undefined },
        { active_team_capabilities: [TEAM_CAPABILITIES.manageSettings] },
        { active_team_role: 'member' },
        { active_team_role: undefined }
    ] satisfies Partial<UserPermissions>[])('denies stale or incomplete team authority %o even to an instance owner', async (context) => {
        permissions.applyPermissions({ ...grant, ...context, instance_role: 'owner', permissions: { site: 'owner' } });
        expectVisible(false);
        await RouterTestingHarness.create('/' + path);
        expect(TestBed.inject(Router).url).toBe('/dashboard');
    });

    it('immediately removes access while switching, on role loss and in shared mode', async () => {
        expectVisible(true);
        teams.isSwitching.set(true);
        expectVisible(false);
        teams.isSwitching.set(false);
        select('member');
        expectVisible(false);
        await RouterTestingHarness.create('/' + path);
        expect(TestBed.inject(Router).url).toBe('/dashboard');
        select('admin');
        expectVisible(true);
        TestBed.inject(ShareService).setToken('public');
        expectVisible(false);
    });
});
