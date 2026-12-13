import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { RouterLink, provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of, Subject, throwError } from 'rxjs';
import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { PermissionService } from '@services/permission.service';
import { SiteService } from '@features/sites/services/site.service';
import { TeamService } from '@services/team.service';
import { vi } from 'vitest';

import { GoogleSearchConsoleService } from '@services/google-search-console.service';
import { SearchConsoleDrilldown } from './search-console-drilldown';

describe('SearchConsoleDrilldown', () => {
    let fixture: ComponentFixture<SearchConsoleDrilldown>;
    let service: {
        getSiteMapping: ReturnType<typeof vi.fn>;
        getOverview: ReturnType<typeof vi.fn>;
        getSeries: ReturnType<typeof vi.fn>;
        getQueries: ReturnType<typeof vi.fn>;
        getPages: ReturnType<typeof vi.fn>;
        getBreakdown: ReturnType<typeof vi.fn>;
    };

    const clickTab = (label: string): void => {
        const tab = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('p-tab')).find((element) => element.textContent?.includes(label));
        expect(tab).toBeTruthy();
        tab?.click();
        fixture.detectChanges();
    };

    beforeEach(async () => {
        service = {
            getSiteMapping: vi.fn(() =>
                of({
                    site_id: 'site-1',
                    team_id: 'team-1',
                    mapped: true,
                    property_uri: 'sc-domain:example.com',
                    can_manage: true,
                    sync_status: { state: 'succeeded', manual: false }
                })
            ),
            getOverview: vi.fn(() => of({ data_source: 'google_search_console', clicks: 42, impressions: 420, ctr: 0.1, average_position: 3.2 })),
            getSeries: vi.fn(() => of({ data_source: 'google_search_console', series: [{ date: '2026-05-01', clicks: 12, impressions: 120, ctr: 0.1, average_position: 3.4 }] })),
            getQueries: vi.fn(() => of({ data_source: 'google_search_console', rows: [{ value: 'hitkeep analytics', clicks: 20, impressions: 200, ctr: 0.1, average_position: 2.8 }] })),
            getPages: vi.fn(() => of({ data_source: 'google_search_console', rows: [{ value: 'https://example.com/docs', clicks: 11, impressions: 90, ctr: 0.12, average_position: 4.1 }] })),
            getBreakdown: vi.fn((_siteID: string, dimension: 'country' | 'device') =>
                of({
                    data_source: 'google_search_console',
                    rows: [{ value: dimension === 'country' ? 'usa' : 'desktop', clicks: 9, impressions: 80, ctr: 0.11, average_position: 5 }]
                })
            )
        };

        await TestBed.configureTestingModule({
            imports: [
                SearchConsoleDrilldown,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            nav: { overview: 'Overview' },
                            common: {
                                empty: {
                                    noDataTitle: 'No data',
                                    noDataDescription: 'No data for this range'
                                },
                                openInNewTabAria: 'Open in new tab',
                                seriesChartAria: 'Series chart with {{count}} points',
                                metricGroups: {
                                    content: 'Content',
                                    audience: 'Audience',
                                    location: 'Location'
                                },
                                filters: {
                                    country: 'Country: {{value}}',
                                    device: 'Device: {{value}}',
                                    page: 'Page: {{value}}'
                                }
                            },
                            comparison: {
                                vsLabel: 'vs.'
                            },
                            searchConsole: {
                                title: 'Search Console',
                                description: 'Delayed, aggregated Search Console data.',
                                kpis: {
                                    clicks: 'Clicks',
                                    impressions: 'Impressions',
                                    ctr: 'CTR',
                                    position: 'Avg. position'
                                },
                                sections: {
                                    trend: 'Trend',
                                    topQueries: 'Top queries',
                                    topPages: 'Top pages',
                                    countries: 'Countries',
                                    devices: 'Devices'
                                },
                                context: {
                                    label: 'Search Console scope',
                                    range: 'Range: {{value}}'
                                },
                                states: {
                                    pending: 'Search Console data is being imported.',
                                    loading: 'Loading Search Console data',
                                    partial: 'Some data could not be refreshed.',
                                    empty: 'No Search Console rows match this range.',
                                    error: 'Could not load Search Console data.'
                                },
                                setup: {
                                    title: 'Connect Search Console',
                                    manageText: 'Connect or map Search Console to add search query data here.',
                                    readonlyText: 'Ask your team or site operator to connect Search Console.',
                                    action: 'Set up Search Console'
                                }
                            }
                        },
                        de: { searchConsole: { kpis: { clicks: 'Klicks', impressions: 'Impressionen' }, title: 'Search Console', open: 'Search Console öffnen' } }
                    },
                    translocoConfig: {
                        availableLangs: ['en', 'de'],
                        reRenderOnLangChange: true,
                        defaultLang: 'en'
                    }
                })
            ],
            providers: [
                { provide: GoogleSearchConsoleService, useValue: service },
                provideRouter([]),
                provideHttpClient(),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US'
                    }
                })
            ]
        }).compileComponents();
        TestBed.inject(TeamService).activeTeamId.set('team-1');
        TestBed.inject(SiteService).activeSite.set({ id: 'site-1', domain: 'example.com', user_id: 'user-1', created_at: '2026-01-01T00:00:00Z' });
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer' } });
    });

    it('renders Search Console KPIs and top rows for a mapped site', async () => {
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Search Console');
        expect(fixture.nativeElement.textContent).toContain('hitkeep analytics');

        const cards = (
            fixture.componentInstance as unknown as {
                kpiCards: () => { value: string | number; format?: Intl.NumberFormatOptions; suffix?: string }[];
            }
        ).kpiCards();
        expect(cards.map((card) => card.value)).toEqual([42, 420, 10, 3.2]);
        expect(cards[2]?.format).toEqual({ minimumFractionDigits: 1, maximumFractionDigits: 1 });
        expect(cards[2]?.suffix).toBe('%');
        expect(cards[3]?.format).toEqual({ minimumFractionDigits: 1, maximumFractionDigits: 1 });

        const accessibleKpiValues = Array.from<HTMLElement & { _internals?: ElementInternals }>(fixture.nativeElement.querySelectorAll('number-flow-ng')).map((element) => element._internals?.ariaLabel);
        expect(accessibleKpiValues).toContain('42');

        clickTab('Top pages');
        expect(fixture.nativeElement.textContent).toContain('/docs');
        const pageLink = fixture.nativeElement.querySelector('a[href="https://example.com/docs"]') as HTMLAnchorElement | null;
        expect(pageLink).not.toBeNull();
        expect(fixture.nativeElement.textContent).toContain('United States');
        expect(fixture.nativeElement.textContent).toContain('Range:');
        expect(fixture.nativeElement.textContent).not.toContain('2026-05-01');
        expect(service.getOverview).toHaveBeenCalledWith('site-1', {
            from: '2026-05-01T00:00:00Z',
            to: '2026-05-05T00:00:00Z',
            path: null,
            country: null,
            device: null
        });
    });

    it('keeps four headline values and the date range when all report rows are empty', async () => {
        service.getOverview.mockReturnValue(of({ clicks: 0, impressions: 0, ctr: 0, average_position: 0 }));
        service.getSeries.mockReturnValue(of({ series: [] }));
        service.getQueries.mockReturnValue(of({ rows: [] }));
        service.getPages.mockReturnValue(of({ rows: [] }));
        service.getBreakdown.mockReturnValue(of({ rows: [] }));
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T23:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T22:59:59Z');
        fixture.detectChanges();
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelectorAll('app-kpi-card')).toHaveLength(4);
        expect(fixture.nativeElement.querySelector('[data-testid="search-console-empty"]').getAttribute('role')).toBe('status');
        expect(fixture.nativeElement.querySelector('app-series-chart, app-metric-card-group')).toBeNull();
        expect(fixture.nativeElement.textContent).toContain('UTC');

        service.getQueries.mockReturnValue(of({ rows: [{ value: 'document', clicks: 0, impressions: 2 }] }));
        fixture.componentRef.setInput('refreshKey', 1);
        fixture.detectChanges();
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('[data-testid="search-console-empty"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).toBeTruthy();
    });

    it('keeps unavailable Search Console headline values as static placeholders', () => {
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.detectChanges();

        const cards = (
            fixture.componentInstance as unknown as {
                kpiCards: () => { value: string | number }[];
            }
        ).kpiCards();

        expect(cards.map((card) => card.value)).toEqual(['-', '-', '-', '-']);
    });

    it('uses the shared metric card pattern without unsupported Search Console groups', async () => {
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const component = fixture.componentInstance as unknown as {
            metricCardTabs: () => { id: string; cards: { id: string }[] }[];
        };
        const tabs = component.metricCardTabs();

        expect(tabs.map((tab) => tab.id)).toEqual(['content', 'audience', 'location']);
        expect(tabs.find((tab) => tab.id === 'content')?.cards.map((card) => card.id)).toEqual(['queries', 'pages']);
        expect(tabs.find((tab) => tab.id === 'audience')?.cards.map((card) => card.id)).toEqual(['devices']);
        expect(tabs.find((tab) => tab.id === 'location')?.cards.map((card) => card.id)).toEqual(['countries']);
    });

    it('shows the dashboard date range and Search Console-supported filters', async () => {
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        fixture.componentRef.setInput('path', '/docs');
        fixture.componentRef.setInput('country', 'usa');
        fixture.componentRef.setInput('device', 'desktop');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Range:');
        expect(fixture.nativeElement.textContent).toContain('May 1');
        expect(fixture.nativeElement.textContent).toContain('May 5, 2026');
        expect(fixture.nativeElement.textContent).toContain('Page: /docs');
        expect(fixture.nativeElement.textContent).toContain('Country: United States');
        expect(fixture.nativeElement.textContent).toContain('Device: Desktop');
        expect(service.getOverview).toHaveBeenCalledWith('site-1', {
            from: '2026-05-01T00:00:00Z',
            to: '2026-05-05T00:00:00Z',
            path: '/docs',
            country: 'usa',
            device: 'desktop'
        });
    });

    it('reloads reports when the dashboard refresh token changes', async () => {
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        fixture.componentRef.setInput('refreshKey', 0);
        fixture.detectChanges();
        await fixture.whenStable();

        expect(service.getOverview).toHaveBeenCalledTimes(1);
        expect(service.getSiteMapping).toHaveBeenCalledTimes(1);

        fixture.componentRef.setInput('refreshKey', 1);
        fixture.detectChanges();
        await fixture.whenStable();

        expect(service.getOverview).toHaveBeenCalledTimes(2);
        expect(service.getSiteMapping).toHaveBeenCalledTimes(2);
    });

    it('revalidates the mapping before applying filters', async () => {
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        fixture.detectChanges();
        await fixture.whenStable();

        service.getOverview.mockClear();
        service.getSiteMapping.mockClear();

        fixture.componentRef.setInput('path', '/docs');
        fixture.detectChanges();
        await fixture.whenStable();

        expect(service.getSiteMapping).toHaveBeenCalledTimes(1);
        expect(service.getOverview).toHaveBeenCalledWith('site-1', {
            from: '2026-05-01T00:00:00Z',
            to: '2026-05-05T00:00:00Z',
            path: '/docs',
            country: null,
            device: null
        });
    });

    it('shows an operator note for readonly unmapped sites without calling report APIs', async () => {
        service.getSiteMapping.mockReturnValueOnce(of({ site_id: 'site-1', team_id: 'team-1', mapped: false, can_manage: false }));
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Connect Search Console');
        expect(fixture.nativeElement.textContent).toContain('Ask your team or site operator');
        expect(fixture.nativeElement.textContent).not.toContain('Set up Search Console');
        expect(fixture.debugElement.query(By.css('[data-testid="search-console-setup-action"]'))).toBeNull();
        expect(service.getOverview).not.toHaveBeenCalled();
    });

    it('shows a setup link for managers when the site is not mapped', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'admin' } });
        service.getSiteMapping.mockReturnValueOnce(of({ site_id: 'site-1', team_id: 'team-1', mapped: false, can_manage: true }));
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Set up Search Console');
        const action = fixture.debugElement.query(By.css('[data-testid="search-console-setup-action"]'));
        expect(action).not.toBeNull();
        const routerLink = action.injector.get(RouterLink);
        expect(routerLink.urlTree?.toString()).toBe('/search-console?tab=connection');
        expect(service.getOverview).not.toHaveBeenCalled();
    });

    function openReport() {
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        return fixture.whenStable();
    }

    it('localizes compact values without loading the detail panels or fetching again on language change', async () => {
        service.getOverview.mockReturnValue(of({ clicks: 12345, impressions: 50000, ctr: 0.2469, average_position: 8 }));
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('compact', true);
        fixture.componentRef.setInput('from', '2026-05-01T00:00:00Z');
        fixture.componentRef.setInput('to', '2026-05-05T00:00:00Z');
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).toContain('12,345');
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).toContain('12.345');
        expect(fixture.nativeElement.textContent).toContain('Klicks');
        expect(service.getOverview).toHaveBeenCalledTimes(1);
        expect(service.getSeries).not.toHaveBeenCalled();
    });

    it('keeps only the same property and filter results while independent panels refresh or fail', async () => {
        await openReport();
        const pending = new Subject();
        service.getQueries.mockReturnValueOnce(pending);
        service.getPages.mockReturnValue(throwError(() => new Error('private provider text')));
        fixture.componentRef.setInput('refreshKey', 1);
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).toContain('hitkeep analytics');
        expect(fixture.nativeElement.querySelector('[aria-busy="true"]')).toBeTruthy();
        expect(fixture.nativeElement.querySelector('[role="status"]')?.textContent).toContain('Loading Search Console data');
        pending.error(new Error('private provider text'));
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).toContain('hitkeep analytics');
        expect(fixture.nativeElement.textContent).not.toContain('private provider text');
        expect(fixture.nativeElement.querySelector('[data-testid="search-console-partial"]').textContent).toContain('Top pages');

        service.getQueries.mockReturnValue(throwError(() => new Error('unavailable')));
        fixture.componentRef.setInput('path', '/new');
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
        expect(fixture.nativeElement.querySelector('app-series-chart')).toBeTruthy();

        service.getSiteMapping.mockReturnValueOnce(of({ site_id: 'site-1', team_id: 'team-1', mapped: true, property_uri: 'https://example.com/new/' }));
        service.getOverview.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        fixture.componentRef.setInput('refreshKey', 2);
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('app-kpi-card')?.textContent).not.toContain('42');
    });

    it('rechecks the mapping after a tab switch, retaining results during a failed sync only for that property', async () => {
        await openReport();
        fixture.componentRef.setInput('active', false);
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
        const recheck = new Subject();
        service.getSiteMapping.mockReturnValueOnce(recheck);
        service.getQueries.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        fixture.componentRef.setInput('active', true);
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
        recheck.next({
            site_id: 'site-1',
            team_id: 'team-1',
            mapped: true,
            can_manage: true,
            property_uri: 'sc-domain:example.com',
            sync_status: { state: 'failed', last_error_category: 'quota_limited', last_error_message: 'private error', manual: true }
        });
        recheck.complete();
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).toContain('hitkeep analytics');
        expect(fixture.nativeElement.textContent).not.toContain('private error');

        service.getSiteMapping.mockReturnValueOnce(of({ site_id: 'site-1', team_id: 'team-1', mapped: false, can_manage: true }));
        fixture.componentRef.setInput('refreshKey', 1);
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
        expect(fixture.nativeElement.querySelector('[data-testid="search-console-setup-prompt"]')).toBeTruthy();
    });

    it('suspends reads between team and permission updates and never reuses the previous site’s rows', async () => {
        const permissions = TestBed.inject(PermissionService);
        permissions.applyPermissions({ instance_role: 'user', active_team_id: 'team-1', permissions: { 'site-1': 'viewer' } });
        const previous = new Subject();
        service.getSeries.mockReturnValueOnce(previous);
        await openReport();
        expect(previous.observed).toBe(true);
        expect(fixture.nativeElement.textContent).toContain('hitkeep analytics');

        TestBed.inject(TeamService).activeTeamId.set('team-2');
        TestBed.inject(SiteService).activeSite.set({ id: 'site-2', domain: 'other.example.com', user_id: 'user-1', created_at: '2026-01-01T00:00:00Z' });
        await fixture.whenStable();
        expect(previous.observed).toBe(false);
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
        expect(service.getSiteMapping).toHaveBeenCalledTimes(1);

        // Even a matching domain property must start fresh for the new site.
        service.getSiteMapping.mockReturnValueOnce(
            of({
                site_id: 'site-2',
                team_id: 'team-2',
                mapped: true,
                can_manage: true,
                property_uri: 'sc-domain:example.com',
                sync_status: { state: 'succeeded', manual: false }
            })
        );
        service.getQueries.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        permissions.applyPermissions({ instance_role: 'user', active_team_id: 'team-2', permissions: { 'site-2': 'viewer' } });
        await fixture.whenStable();
        expect(service.getSiteMapping).toHaveBeenLastCalledWith('site-2');
        expect(fixture.nativeElement.querySelector('[data-testid="search-console-partial"]')).toBeTruthy();
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
    });

    it('cancels old requests and discards all results on permission loss', async () => {
        const pending = new Subject();
        service.getSeries.mockReturnValue(pending);
        await openReport();
        expect(pending.observed).toBe(true);
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: {} });
        await fixture.whenStable();
        expect(pending.observed).toBe(false);
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
        expect(fixture.nativeElement.querySelector('app-kpi-card')).toBeNull();
    });

    it('clears the whole report when a panel signals revoked access or unmapping', async () => {
        await openReport();
        service.getSeries.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 403 })));
        fixture.componentRef.setInput('refreshKey', 1);
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).not.toContain('hitkeep analytics');
        expect(fixture.nativeElement.querySelector('app-kpi-card')).toBeNull();
    });

    it('does not show Search Console setup in share mode', async () => {
        service.getSiteMapping.mockReturnValueOnce(of({ site_id: 'site-1', team_id: 'team-1', mapped: false, can_manage: true }));
        fixture = TestBed.createComponent(SearchConsoleDrilldown);
        fixture.componentRef.setInput('shareMode', true);
        fixture.detectChanges();
        await fixture.whenStable();

        expect(fixture.nativeElement.textContent).not.toContain('Connect Search Console');
        expect(service.getSiteMapping).not.toHaveBeenCalled();

        service.getSiteMapping.mockClear();
        fixture.componentRef.setInput('shareMode', true);
        fixture.detectChanges();
        await fixture.whenStable();

        expect(service.getSiteMapping).not.toHaveBeenCalled();
        expect(service.getOverview).not.toHaveBeenCalled();
    });
});
