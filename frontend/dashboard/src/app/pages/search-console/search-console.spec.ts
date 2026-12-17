import { provideHttpClient } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of, Subject } from 'rxjs';
import { vi } from 'vitest';
import { routes } from '../../app.routes';
import { RangeToolbar } from '@components/range-toolbar/range-toolbar';
import { SearchConsoleDrilldown } from '@features/analytics/components/search-console-drilldown';
import { SiteService } from '@features/sites/services/site.service';
import { GoogleSearchConsoleService } from '@services/google-search-console.service';
import { PermissionService } from '@services/permission.service';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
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
                            searchConsole: { performance: 'Performance', context: { calendarHint: 'Dates follow Pacific time.' }, explore: { title: 'Explore' }, states: { denied: 'Access denied', cancelled: 'Authorization cancelled' } },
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

    it('keeps dated links on Performance without management calls', async () => {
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

    it('refreshes the 28-day period at Pacific midnight and keeps a custom date fixed', async () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            vi.setSystemTime(new Date('2026-03-09T06:59:59Z'));
            const harness = await RouterTestingHarness.create('/search-console?tab=performance&range=28d&filter=path:%2Fdocs#report');
            await harness.fixture.whenStable();
            const report = harness.fixture.debugElement.query(By.directive(SearchConsoleDrilldown)).componentInstance as SearchConsoleDrilldown;
            const toolbar = harness.fixture.debugElement.query(By.directive(RangeToolbar)).componentInstance as RangeToolbar;
            const preferences = TestBed.inject(ReportRangePreferencesService);
            const save = vi.spyOn(preferences, 'saveSelection');
            expect([report.from(), report.to()]).toEqual(['2026-02-09T00:00:00.000Z', '2026-03-08T00:00:00.000Z']);
            expect(toolbar.dateOnly()).toBe(true);
            expect(toolbar.calendarHint()).toBe('Dates follow Pacific time.');
            expect(toolbar.timeRanges().some(({ value }) => value === '24h')).toBe(false);

            vi.setSystemTime(new Date('2026-03-09T07:00:00Z'));
            toolbar.refresh.emit();
            harness.detectChanges();
            expect([report.from(), report.to()]).toEqual(['2026-02-10T00:00:00.000Z', '2026-03-09T00:00:00.000Z']);

            toolbar.rangeChange.emit({ value: { value: 'custom' }, customRange: [new Date(2026, 2, 8), new Date(2026, 2, 8)] });
            await harness.fixture.whenStable();
            harness.detectChanges();
            const router = TestBed.inject(Router);
            expect(router.parseUrl(router.url).queryParams).toEqual({ tab: 'performance', filter: 'path:/docs', from: '2026-03-08', to: '2026-03-08' });
            expect(router.parseUrl(router.url).fragment).toBe('report');
            vi.setSystemTime(new Date('2026-03-10T07:00:00Z'));
            toolbar.refresh.emit();
            harness.detectChanges();
            expect([report.from(), report.to(), report.path()]).toEqual(['2026-03-08T00:00:00.000Z', '2026-03-08T00:00:00.000Z', '/docs']);

            // The command palette uses the registered toolbar too.
            preferences.toolbar()!.selectRange({ value: { value: '7d' } });
            await harness.fixture.whenStable();
            expect(router.parseUrl(router.url).queryParams).toEqual({ tab: 'performance', filter: 'path:/docs', range: '7d' });
            expect(save).not.toHaveBeenCalled();
        } finally {
            vi.useRealTimers();
        }
    });

    it('zooms Pacific days across a DST change and restores the original custom range without changing dashboard preferences', async () => {
        const harness = await RouterTestingHarness.create('/search-console?tab=performance&from=2026-03-01&to=2026-03-12&filter=path:%2Fdocs#report');
        await harness.fixture.whenStable();
        const report = harness.fixture.debugElement.query(By.directive(SearchConsoleDrilldown)).componentInstance as SearchConsoleDrilldown;
        const router = TestBed.inject(Router);
        const settings = TestBed.inject(ReportRangePreferencesService);
        const save = vi.spyOn(settings, 'saveSelection');
        const zoom = async (from: string, to: string) => {
            report.rangeZoom.emit({ from: from + 'T00:00:00.000Z', to: to + 'T23:59:59.999Z' });
            await harness.fixture.whenStable();
            harness.detectChanges();
            expect(router.parseUrl(router.url).queryParams).toEqual({ tab: 'performance', filter: 'path:/docs', from, to });
            expect(report.zoomed()).toBe(true);
        };
        await zoom('2026-03-06', '2026-03-10');
        await zoom('2026-03-08', '2026-03-09');
        report.zoomReset.emit();
        await harness.fixture.whenStable();
        harness.detectChanges();
        expect(report.zoomed()).toBe(false);
        expect(router.parseUrl(router.url).queryParams).toEqual({ tab: 'performance', filter: 'path:/docs', from: '2026-03-01', to: '2026-03-12' });
        expect(router.parseUrl(router.url).fragment).toBe('report');
        expect(save).not.toHaveBeenCalled();
        expect(settings.preZoom()).toBeNull();
    });

    it('shows the dates touched by a legacy hourly link as a calendar range', async () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            vi.setSystemTime(new Date('2026-11-02T08:15:00Z'));
            const harness = await RouterTestingHarness.create('/search-console?tab=performance&range=1h');
            await harness.fixture.whenStable();
            const toolbar = harness.fixture.debugElement.query(By.directive(RangeToolbar)).componentInstance as RangeToolbar;
            expect(toolbar.selectedRange().value).toBe('custom');
            expect(toolbar.customRangeDates()).toEqual([new Date(2026, 10, 1), new Date(2026, 10, 2)]);
            expect(toolbar['customRangeSummary']()).not.toContain(':');
        } finally {
            vi.useRealTimers();
        }
    });

    it('starts on Performance from the sidebar and preserves management boundaries', async () => {
        const harness = await RouterTestingHarness.create('/search-console');
        await harness.fixture.whenStable();
        expect(TestBed.inject(Router).url).toBe('/search-console?tab=performance');
        expect(harness.routeNativeElement?.querySelector('app-search-console-drilldown')).toBeTruthy();
        expect(harness.routeNativeElement?.querySelector('app-google-search-console-page')).toBeNull();
        expect(service.getStatus).not.toHaveBeenCalled();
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
