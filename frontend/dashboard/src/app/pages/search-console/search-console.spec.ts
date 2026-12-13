import { provideHttpClient } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of, Subject } from 'rxjs';
import { vi } from 'vitest';
import { routes } from '../../app.routes';
import { SiteService } from '@features/sites/services/site.service';
import { GoogleSearchConsoleService } from '@services/google-search-console.service';
import { PermissionService } from '@services/permission.service';
import { TeamService } from '@services/team.service';
import { SearchConsolePage } from './search-console';

describe('Search Console routing', () => {
    const mapping = { site_id: 'site', team_id: 'team', mapped: false, can_manage: false };
    const service = {
        getSiteMapping: vi.fn(() => of(mapping)),
        getStatus: vi.fn(() => of({ connected: true, status: 'connected', can_manage: true })),
        listProperties: vi.fn(() => of({ properties: [] }))
    };

    beforeEach(() => {
        vi.clearAllMocks();
        const children = routes.find((route) => route.path === '')!.children!;
        TestBed.configureTestingModule({
            imports: [
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            searchConsole: { performance: 'Performance', explore: { title: 'Explore' }, states: { denied: 'Access denied', cancelled: 'Authorization cancelled' } },
                            integration: { googleSearchConsole: { labels: { connection: 'Connection' } } }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }
                })
            ],
            providers: [
                provideHttpClient(),
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US' } }),
                provideRouter([...children.filter((route) => route.path === 'search-console' || route.path === 'integration/google-search-console'), { path: 'dashboard', children: [] }]),
                { provide: GoogleSearchConsoleService, useValue: service }
            ]
        });
        TestBed.inject(TeamService).activeTeamId.set('team');
        TestBed.inject(SiteService).activeSite.set({ id: 'site', user_id: 'user', domain: 'example.test', created_at: '2026-01-01T00:00:00Z' });
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'member', permissions: { site: 'viewer' } });
    });

    it('opens Performance by default and never calls management APIs on a viewer deep link', async () => {
        const harness = await RouterTestingHarness.create();
        await harness.navigateByUrl('/search-console?range=7d', SearchConsolePage);
        await harness.fixture.whenStable();
        const router = TestBed.inject(Router);
        expect(router.parseUrl(router.url).queryParams).toMatchObject({ tab: 'performance', range: '7d' });
        expect(harness.routeNativeElement?.querySelector('[data-testid="search-console-setup-prompt"]')).toBeTruthy();
        await harness.navigateByUrl('/search-console?tab=connection&oauth=private', SearchConsolePage);
        await harness.fixture.whenStable();
        expect(harness.routeNativeElement?.textContent).not.toContain('private');
        expect(harness.routeNativeElement?.textContent).toContain('Access denied');
        expect(harness.routeNativeElement?.querySelector('app-google-search-console-page')).toBeNull();
        expect(router.url).toBe('/search-console?tab=performance');
        expect(service.getStatus).not.toHaveBeenCalled();
        expect(service.listProperties).not.toHaveBeenCalled();
    });

    it('allows a viewer to open Explore directly without mounting Connection', async () => {
        const harness = await RouterTestingHarness.create();
        await harness.navigateByUrl('/search-console?tab=explore', SearchConsolePage);
        await harness.fixture.whenStable();
        expect(harness.routeNativeElement?.querySelector('app-search-console-explore')).toBeTruthy();
        expect(harness.routeNativeElement?.querySelector('app-google-search-console-page')).toBeNull();
        expect(service.getSiteMapping).toHaveBeenCalledTimes(1);
        expect(service.getStatus).not.toHaveBeenCalled();
        expect(service.listProperties).not.toHaveBeenCalled();
    });

    it('redirects legacy links and cancels management requests on a site switch', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'owner', permissions: { site: 'admin' } });
        const status = new Subject<{ connected: boolean; status: string; can_manage: boolean }>();
        service.getStatus.mockReturnValueOnce(status);
        const harness = await RouterTestingHarness.create();
        await harness.navigateByUrl('/integration/google-search-console?tab=properties', SearchConsolePage);
        await harness.fixture.whenStable();
        expect(TestBed.inject(Router).url).toBe('/search-console?tab=connection');
        expect(status.observed).toBe(true);
        TestBed.inject(SiteService).activeSite.set({ id: 'other', user_id: 'user', domain: 'other.test', created_at: '2026-01-01T00:00:00Z' });
        await harness.fixture.whenStable();
        expect(status.observed).toBe(false);
        expect(harness.routeNativeElement?.querySelector('app-google-search-console-page, app-search-console-drilldown')).toBeNull();
    });

    it('consumes allowlisted callback codes without accepting query strings as account state', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'owner', permissions: { site: 'admin' } });
        const harness = await RouterTestingHarness.create();
        await harness.navigateByUrl('/search-console?tab=connection&oauth=cancelled', SearchConsolePage);
        await harness.fixture.whenStable();
        expect(harness.routeNativeElement?.textContent).toContain('Authorization cancelled');
        expect(TestBed.inject(Router).url).toBe('/search-console?tab=connection');
        await harness.navigateByUrl('/search-console?tab=connection&oauth=private-provider-error', SearchConsolePage);
        await harness.fixture.whenStable();
        expect(harness.routeNativeElement?.textContent).not.toContain('private-provider-error');
        expect(service.getStatus).toHaveBeenCalledWith('team');
    });

    it('requires site access even for a team integration manager', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'owner', permissions: {} });
        await RouterTestingHarness.create('/search-console?tab=connection');
        expect(TestBed.inject(Router).url).toBe('/dashboard');
        expect(service.getSiteMapping).not.toHaveBeenCalled();
        expect(service.getStatus).not.toHaveBeenCalled();
    });
});
