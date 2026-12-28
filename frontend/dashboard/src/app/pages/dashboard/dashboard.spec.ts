import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { FetchBackend, HttpBackend, HttpResponse, provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting, type TestRequest } from '@angular/common/http/testing';
import { inject } from '@angular/core';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { EMPTY, ReplaySubject, Subject, of, throwError } from 'rxjs';
import { vi } from 'vitest';

import { Dashboard } from '@pages/dashboard/dashboard';
import { SiteService } from '@features/sites/services/site.service';
import { MetricCardGroup } from '@features/analytics/components/metric-card-group';
import { StatsService } from '@features/analytics/services/stats.service';
import { AnalyticsService } from '@core/services/analytics.service';
import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { HitService } from '@features/hits/services/hit.service';
import { TrafficRecordsCard } from '@features/hits/components/traffic-records-card';
import { PermissionService } from '@services/permission.service';
import { EmbedService } from '@services/embed.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';
import { OnboardingService } from '@services/onboarding.service';
import { RealtimeEvent, RealtimeService } from '@services/realtime.service';
import { GoogleSearchConsoleService } from '@services/google-search-console.service';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
import { resolveDateRange } from '@components/range-toolbar/range-options';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { AccessService } from '@services/access.service';
import type { SiteStats } from '@models/analytics.types';
import { aiActivityStat, emptyAIActivityReport } from '@testing/empty-ai-activity-report';
import { emptySiteStats } from '@testing/empty-site-stats';
import en from '../../../../public/i18n/en.json';

describe('Dashboard', () => {
    let component: Dashboard;
    let fixture: ComponentFixture<Dashboard>;
    let realtimeEvents: Subject<RealtimeEvent>;
    let http: HttpTestingController;
    let initialOnboarding: TestRequest;

    const onboardingRequest = { method: 'GET', url: '/api/user/onboarding' };
    const onboardingSection = () => (fixture.nativeElement as HTMLElement).querySelector('section[aria-labelledby="dashboard-onboarding-title"]');
    const startTrackingSite = () => {
        vi.spyOn(TestBed.inject(HitService), 'loadHits').mockImplementation(() => undefined);
        TestBed.inject(SiteService).activeSite.set({ id: 'site-1', user_id: 'user-1', domain: 'example.com', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();
    };
    const deliverHit = async () => {
        realtimeEvents.next({
            type: 'analytics.changed',
            site_id: 'site-1',
            kinds: ['hits'],
            changed_at: '2026-07-10T08:00:00Z',
            bucket_start: '2026-07-10T08:00:00Z',
            counts: { hits: 1 }
        });
        await vi.advanceTimersByTimeAsync(600);
        fixture.detectChanges();
    };

    const emptyStats = () => emptySiteStats();

    const setDashboardStats = (value: unknown): void => {
        const dashboard = component as unknown as {
            statsQuery: { loaded: { set: (value: unknown) => void } };
            isStatsLoading: { set: (value: boolean) => void };
        };

        const period = { from: '2026-02-01T00:00:00.000Z', to: '2026-02-07T23:59:59.999Z' };
        dashboard.statsQuery.loaded.set({ cohort: JSON.stringify(['site-1', undefined, [], [], []]), stats: value, period });
        dashboard.isStatsLoading.set(false);
    };

    const clickTab = (label: string): void => {
        const tab = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('[role="tab"]')).find((element) => element.textContent?.includes(label));
        expect(tab).toBeTruthy();
        tab?.click();
        fixture.detectChanges();
    };

    beforeEach(async () => {
        localStorage.clear();
        realtimeEvents = new Subject<RealtimeEvent>();

        await TestBed.configureTestingModule({
            imports: [
                Dashboard,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: {
                                channels: { organic_search: 'Organic search', direct: 'Direct' },
                                metrics: { channels: 'Channels', sources: 'Sources', allMatchingPages: 'All matching pages', medianVisibleTime: 'Visible time (median)' },
                                filters: { dimensions: { channel: 'Channel', landing: 'Landing page', path: 'Page path' }, operators: { eq: 'is', contains: 'contains' }, ruleLabel: '{{dimension}} {{operator}} {{value}}' },
                                loadingSiteData: 'Loading site data',
                                actions: { close: 'Close', retry: 'Retry' },
                                report: { retained: 'Showing data for {{period}}.' },
                                durationMinutesSeconds: '{{minutes}}m {{seconds}}s',
                                durationSeconds: '{{seconds}}s'
                            },
                            dashboard: { kpis: { pageviews: 'Pageviews', bounceRate: 'Bounce rate', avgDuration: 'Avg. duration' } },
                            annotations: en.annotations,
                            comparison: {
                                vsLabel: 'vs.',
                                reviewSiteNotes: en.comparison.reviewSiteNotes,
                                betweenPeriods: en.comparison.betweenPeriods,
                                openMetric: 'Compare {{metric}}',
                                compare: 'Compare',
                                absoluteChange: 'Absolute change',
                                percentagePoints: '{{value}} pp',
                                unavailable: 'Unavailable',
                                zeroBaseline: 'Percentage change is unavailable when the previous value is zero.',
                                relativeChange: 'Change',
                                liveOnly: 'The live visitor count covers the last five minutes',
                                exactTimes: 'Exact times',
                                sameTimeYesterday: 'The comparison covers the same local times on the previous day.',
                                previousPeriod: 'Previous period',
                                sameElapsedTime: 'The previous period ends just before the current period and covers the same elapsed time.'
                            }
                        }
                    },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideHttpClient(withInterceptors([(request, next) => (request.url.startsWith(onboardingRequest.url) ? next(request) : inject(FetchBackend).handle(request))])),
                provideHttpClientTesting(),
                provideRouter([]),
                {
                    provide: AnalyticsService,
                    useValue: {
                        getAIActivity: vi.fn(() => EMPTY)
                    }
                },
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US'
                    }
                }),
                {
                    provide: GoogleSearchConsoleService,
                    useValue: {
                        getSiteMapping: vi.fn(() =>
                            of({
                                site_id: 'site-1',
                                team_id: 'team-1',
                                mapped: false,
                                can_manage: false
                            })
                        ),
                        getOverview: vi.fn(),
                        getSeries: vi.fn(),
                        getQueries: vi.fn(),
                        getPages: vi.fn(),
                        getBreakdown: vi.fn()
                    }
                },
                {
                    provide: RealtimeService,
                    useValue: {
                        events$: realtimeEvents.asObservable(),
                        isOpen: () => false,
                        activeSiteId: () => null
                    }
                }
            ]
        }).compileComponents();

        http = TestBed.inject(HttpTestingController);
        TestBed.inject(TeamService).activeTeamId.set('team-1');
        fixture = TestBed.createComponent(Dashboard);
        component = fixture.componentInstance;
        vi.spyOn(TestBed.inject(StatsService), 'fetchBreakdown').mockReturnValue(of({ total: 0, items: [] }));
        vi.spyOn(TestBed.inject(StatsService), 'fetchStats').mockReturnValue(of(emptyStats()));
        fixture.detectChanges();
        initialOnboarding = http.expectOne(onboardingRequest);
    });

    it('shows tracked session shares and filters by the stable channel ID from the keyboard', async () => {
        const data = {
            total: 2,
            items: [
                { name: 'organic_search', visitors: 3, pageviews: 10 },
                { name: 'direct', visitors: 1, pageviews: 9 }
            ]
        };
        const fetch = vi.mocked(TestBed.inject(StatsService).fetchBreakdown).mockReturnValue(of(data));
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate');
        startTrackingSite();
        const card = () => (fixture.nativeElement as HTMLElement).querySelector('[data-testid="metric-card-group-acquisition"]')!;
        await fixture.whenStable();
        expect(Array.from(card().querySelectorAll('[role="tab"]'), (tab) => tab.textContent?.trim())).toEqual(['Sources', 'Channels']);
        expect(card().querySelector('[role="tab"][aria-selected="true"]')?.textContent?.trim()).toBe('Sources');
        clickTab('Channels');
        await vi.waitFor(() => expect(card()?.textContent).toContain('Organic search'));
        expect(fetch).toHaveBeenCalledWith(expect.objectContaining({ siteId: 'site-1' }), 'channel', '', 0, 11, 'visitors', 'desc');
        const row = card().querySelector<HTMLElement>('li[role="button"]')!;
        expect(row.textContent).toMatch(/75\s*%/);
        expect(row.querySelector<HTMLElement>('.metric-list__row-fill')?.style.width).toBe('75%');
        expect(card().querySelector('[role="tablist"]')?.getAttribute('aria-label')).toBe(component['metricCardTabs']().find((group) => group.id === 'acquisition')?.label);
        row.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
        fixture.detectChanges();
        expect(navigate).toHaveBeenCalledWith([], expect.objectContaining({ queryParams: { filter: ['channel:organic_search'] } }));
        await vi.waitFor(() => expect(component['filterChips']()[0]?.label).toContain('Organic search'));
        component['filterChips']()[0].remove();
        await vi.waitFor(() => expect(component['activeFilters']()).toEqual([]));
    });

    it('carries report filters and the exact zoom or reset preset into both conversion links', async () => {
        const router = TestBed.inject(Router);
        const ranges = TestBed.inject(ReportRangePreferencesService);
        const stats = emptySiteStats({
            goals: [{ goal_id: 'goal-1', name: 'Signup', conversions: 4, conversion_rate: 20 }],
            funnels: [{ id: 'funnel-1', site_id: 'site-1', name: 'Checkout', steps: [], created_at: '2026-01-01T00:00:00Z' }]
        });
        vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(stats));
        await router.navigate([], { queryParams: { range: '7d', filter: 'path:/offers' } });
        startTrackingSite();
        await fixture.whenStable();
        const links = () =>
            component['metricCardTabs']()
                .find((tab) => tab.id === 'conversions')!
                .cards.map((card) => router.parseUrl(card.data![0].detailsHref!).queryParams);
        const zoom = { from: '2026-10-25T00:30:00.123Z', to: '2026-10-25T01:30:00.123Z' };
        ranges.zoom(zoom);
        await fixture.whenStable();
        expect(links()).toEqual([
            { goal: 'goal-1', filter: 'path:/offers', ...zoom },
            { funnel: 'funnel-1', filter: 'path:/offers', ...zoom }
        ]);
        ranges.resetZoom();
        await fixture.whenStable();
        expect(links()).toEqual([
            { goal: 'goal-1', filter: 'path:/offers', range: '7d' },
            { funnel: 'funnel-1', filter: 'path:/offers', range: '7d' }
        ]);
    });

    it('keeps a linked report on the chosen site across switches and history navigation', async () => {
        const router = TestBed.inject(Router);
        const sites = TestBed.inject(SiteService);
        const first = { id: 'site-1', user_id: 'user-1', domain: 'one.example', created_at: '2026-01-01T00:00:00Z' };
        const second = { ...first, id: 'site-2', domain: 'two.example' };
        const report = { report: 'true', from: '2026-03-29', to: '2026-03-30', filter: ['country:DE', 'path:/offers'] };
        const params = () => router.parseUrl(router.url).queryParams;
        vi.spyOn(TestBed.inject(HitService), 'loadHits').mockImplementation(() => undefined);
        vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(emptySiteStats({ goals: [{ goal_id: 'goal-1', name: 'Signup', conversions: 4, conversion_rate: 20 }] })));

        await router.navigate([], { queryParams: { ...report, site: first.id } });
        sites.applySites([second, first]);
        fixture.detectChanges();
        await fixture.whenStable();
        expect(sites.activeSite()?.id).toBe(first.id);

        sites.selectSite(second);
        fixture.detectChanges();
        await fixture.whenStable();
        expect(params()).toEqual({ ...report, site: second.id });
        expect(component['reportRequest']()?.siteId).toBe(second.id);

        await router.navigate([], { queryParams: { ...report, site: first.id, goal: 'goal-1' } });
        fixture.detectChanges();
        await fixture.whenStable();
        expect(sites.activeSite()?.id).toBe(first.id);
        expect(component['trafficGoalIds']()).toEqual(['goal-1']);

        sites.selectSite(second);
        fixture.detectChanges();
        await fixture.whenStable();
        expect(params()).toEqual({ ...report, site: second.id });
        expect(component['trafficGoalIds']()).toEqual([]);
    });

    it.each(['share', 'embed'])('keeps the conversion links in the read-only %s dashboard', async (mode) => {
        fixture.destroy();
        const router = TestBed.inject(Router);
        const embedded = mode === 'embed';
        const prefix = embedded ? '/embed/site-1' : '/share/public-example';
        router.resetConfig([{ path: embedded ? 'embed/:siteId' : 'share/:token', children: [{ path: 'dashboard', component: Dashboard }] }]);
        if (embedded) vi.spyOn(TestBed.inject(EmbedService), 'isEmbedMode').mockReturnValue(true);
        else TestBed.inject(ShareService).setToken('public-example');
        vi.spyOn(TestBed.inject(HitService), 'loadHits').mockImplementation(() => undefined);
        const stats = emptySiteStats({
            goals: [{ goal_id: 'goal-1', name: 'Signup', conversions: 4, conversion_rate: 20 }],
            funnels: [{ id: 'funnel-1', site_id: 'site-1', name: 'Checkout', steps: [], created_at: '2026-01-01T00:00:00Z' }]
        });
        vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(stats));
        const sites = TestBed.inject(SiteService);
        sites.applySites([{ id: 'site-1', user_id: 'user-1', domain: 'example.com', created_at: '2026-01-01T00:00:00Z' }]);
        const select = vi.spyOn(sites, 'selectSite');
        const harness = await RouterTestingHarness.create();
        const page = await harness.navigateByUrl(`${prefix}/dashboard?site=site-1&range=7d&filter=path:%2Foffers&launch=example&unused=drop`, Dashboard);
        expect(select).not.toHaveBeenCalled();
        const zoom = { from: '2026-10-25T00:30:00.123Z', to: '2026-10-25T01:30:00.123Z' };
        page['reportRange'].zoom(zoom);
        await harness.fixture.whenStable();
        const cards = page['metricCardTabs']().find((tab) => tab.id === 'conversions')!.cards;
        const params = { ...zoom, filter: 'path:/offers', ...(embedded ? { launch: 'example' } : {}) };
        expect(cards.map((card) => card.actionId)).toEqual([undefined, undefined]);
        expect(cards.map((card) => router.parseUrl(card.data![0].detailsHref!).toString())).toEqual([
            router.createUrlTree([`${prefix}/goals`], { queryParams: { goal: 'goal-1', ...params } }).toString(),
            router.createUrlTree([`${prefix}/funnels`], { queryParams: { funnel: 'funnel-1', ...params } }).toString()
        ]);
    });

    it('shows a selected same-weekday overlay even when this week has the same automatic baseline', async () => {
        const ranges = TestBed.inject(ReportRangePreferencesService);
        ranges.selectRange({ value: { value: 'thisWeek' } });
        vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(emptySiteStats({ comparison: { ...emptyStats(), total_conversions: 0 } })));
        startTrackingSite();
        await fixture.whenStable();
        expect(component['explicitComparison']()).toBe(false);
        ranges.comparison.set({ mode: 'same_weekday', customCompareDates: null });
        fixture.detectChanges();
        await fixture.whenStable();
        expect(component['explicitComparison']()).toBe(true);
    });

    it('keeps both loaded periods and their comparison mode when a new baseline fails', async () => {
        const ranges = TestBed.inject(ReportRangePreferencesService);
        ranges.selectRange({ value: { value: 'thisWeek' } });
        const fetch = vi.mocked(TestBed.inject(StatsService).fetchStats);
        fetch.mockReturnValue(of(emptySiteStats({ comparison: { ...emptyStats(), total_conversions: 0 } })));
        startTrackingSite();
        await fixture.whenStable();
        const current = formatCompactComparisonPeriod(component['seriesRange']()!, 'en-US');
        const baseline = formatCompactComparisonPeriod(component['comparisonRange']()!, 'en-US');
        const chart = fixture.nativeElement.querySelector('app-traffic-chart');
        const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
        fetch.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        ranges.comparison.set({ mode: 'custom', customCompareDates: [new Date(2020, 2, 5)] });
        await fixture.whenStable();

        expect(component['explicitComparison']()).toBe(false);
        expect(fixture.nativeElement.querySelector('app-traffic-chart')).toBe(chart);
        expect(fixture.nativeElement.querySelector('[data-testid="stats-load-error"]').textContent).toContain(`${current} vs. ${baseline}`);
        log.mockRestore();
    });

    it('shows one note hint for a loaded custom comparison and removes it while loading or without a baseline', async () => {
        initialOnboarding.flush({ complete: true, steps: [] });
        const ranges = TestBed.inject(ReportRangePreferencesService);
        ranges.initialize({ value: 'custom' }, null, new Date(2026, 0, 10, 12).toISOString(), new Date(2026, 0, 10, 13).toISOString());
        ranges.comparison.set({ mode: 'custom', customCompareDates: [new Date(2026, 0, 2)] });
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer' } });
        const date = new Date(2026, 0, 5).toISOString();
        const note = { id: 'gap', site_id: 'site-1', starts_at: date, body: 'Team note', created_at: date };
        const reports: Record<string, unknown> = {
            '/api/sites/site-1/annotations': [note],
            '/api/sites/site-1/hits': { data: [], total: 0 },
            '/api/sites/site-1/entry-journeys': { rows: [] }
        };
        const backend = vi.spyOn(TestBed.inject(FetchBackend), 'handle').mockImplementation((request) => of(new HttpResponse({ body: reports[request.url] })));
        const both = emptySiteStats({ comparison: { ...emptyStats(), total_conversions: 0 } });
        const fetch = vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(both));
        const hints = () => (fixture.nativeElement as HTMLElement).querySelectorAll('app-dashboard-comparison-notes summary');
        startTrackingSite();
        await fixture.whenStable();
        expect(hints()).toHaveLength(1);
        expect(hints()[0].textContent).toContain(en.comparison.betweenPeriods);
        expect(fixture.nativeElement.querySelectorAll('app-kpi-card button[aria-haspopup="dialog"]').length).toBeGreaterThan(1);

        const pending = new ReplaySubject<SiteStats>(1);
        fetch.mockReturnValue(pending);
        ranges.comparison.set({ mode: 'custom', customCompareDates: [new Date(2026, 0, 3)] });
        TestBed.tick();
        expect(hints()).toHaveLength(0);
        pending.next(emptyStats());
        pending.complete();
        await fixture.whenStable();
        expect(hints()).toHaveLength(0);

        fetch.mockReturnValue(of(both));
        component['liveMonitor'].set(true);
        await fixture.whenStable();
        expect(hints()).toHaveLength(0);
        expect(backend.mock.calls.filter(([request]) => request.url.endsWith('/annotations'))).toHaveLength(1);
    });

    it('opens one KPI at a time and distinguishes signed changes, zero and missing values', async () => {
        const stats = new ReplaySubject<SiteStats>(1);
        const fetchStats = vi.mocked(TestBed.inject(StatsService).fetchStats);
        fetchStats.mockReturnValue(stats);
        startTrackingSite();
        const buttons = () => Array.from((fixture.nativeElement as HTMLElement).querySelectorAll<HTMLButtonElement>('app-kpi-card button[aria-haspopup="dialog"]'));
        const details = () => document.body.querySelector<HTMLElement>('[data-testid="kpi-comparison"]')!;
        const values = () => Array.from(details().querySelectorAll('dl:first-child dd, :scope > dl dd'), (cell) => cell.textContent?.trim());
        const close = async () => {
            document.body.querySelector<HTMLButtonElement>('.dialog-shell-footer button')!.click();
            fixture.detectChanges();
            await vi.waitFor(() => expect(details()).toBeNull());
        };
        expect(buttons()).toHaveLength(0);

        const previous = { ...emptySiteStats({ bounce_rate: 40, avg_session_duration: 89 }), total_conversions: 0 };
        const bothPeriods = emptySiteStats({ bounce_rate: 50, avg_session_duration: 83, total_pageviews: 12, comparison: previous });
        stats.next(bothPeriods);
        stats.complete();
        await fixture.whenStable();

        expect(buttons()).toHaveLength(5);
        expect(buttons()[0].textContent).toContain('Compare');
        buttons()[0].click();
        await fixture.whenStable();
        expect(details().closest('[role="dialog"]')?.getAttribute('aria-modal')).toBe('true');
        expect(values()).toEqual(['12', '0', '+12', 'Unavailable']);
        expect(details().textContent).toContain('Percentage change is unavailable when the previous value is zero.');
        const exact = details().querySelector('details')!;
        expect(exact.open).toBe(false);
        exact.querySelector('summary')!.click();
        expect(exact.open).toBe(true);
        expect(exact.textContent).toContain('Previous period');
        expect(exact.textContent).toContain('same local times on the previous day');
        expect(exact.textContent).not.toContain('ends just before');

        fetchStats.mockReturnValue(of(emptySiteStats({ total_pageviews: 12 })));
        component.refreshAll();
        fixture.detectChanges();
        await fixture.whenStable();
        expect(values()).toEqual(['12', 'Unavailable', 'Unavailable', 'Unavailable']);
        expect(details().textContent).not.toContain('same local times on the previous day');
        expect(details().textContent).not.toContain('the previous value is zero.');
        await close();
        expect(document.activeElement).toBe(buttons()[0]);

        fetchStats.mockReturnValue(of(bothPeriods));
        component.refreshAll();
        fixture.detectChanges();
        await fixture.whenStable();
        expect(buttons()[2].getAttribute('aria-label')).toContain('Compare Bounce rate · +25.0%');
        buttons()[2].click();
        await fixture.whenStable();
        expect(values()).toEqual(['50.0%', '40.0%', '+10.0 pp', '+25.0%']);
        await close();

        buttons()[3].click();
        await fixture.whenStable();
        expect(values()).toEqual(['1m 23s', '1m 29s', '-6 sec', '-6.7%']);
        await close();
    });

    it('presents dashboard conversions as one card with goal and funnel tabs', () => {
        const siteService = TestBed.inject(SiteService);
        vi.spyOn(TestBed.inject(StatsService), 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(TestBed.inject(HitService), 'loadHits').mockImplementation(() => undefined);
        siteService.activeSite.set({ id: 'site-1', user_id: 'user-1', domain: 'example.com', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();

        const conversionCard = fixture.debugElement.query(By.css('[data-testid="metric-card-group-conversions"]'));

        expect(conversionCard).toBeTruthy();
        expect(conversionCard.queryAll(By.css('[role="tab"]')).length).toBe(2);
        const cardIds = fixture.debugElement.queryAll(By.css('[data-testid^="metric-card-group-"]')).map((el) => el.nativeElement.getAttribute('data-testid'));
        expect(cardIds.indexOf('metric-card-group-conversions')).toBeGreaterThan(cardIds.indexOf('metric-card-group-location'));
        expect(cardIds.indexOf('metric-card-group-latest-hits')).toBeGreaterThan(cardIds.indexOf('metric-card-group-conversions'));
        expect(fixture.debugElement.query(By.css('app-conversion-card'))).toBeNull();
        expect(fixture.debugElement.query(By.css('section[aria-labelledby="conversions-heading"]'))).toBeNull();
    });

    it('keeps headline values numeric with formatting metadata and no permanent live pulse', () => {
        setDashboardStats({
            ...emptyStats(),
            live_visitors: 3,
            bounce_rate: 41.25,
            avg_session_duration: 83,
            pages_per_session: 2.75
        });

        const cards = (
            component as unknown as {
                kpiCards: () => {
                    id: string;
                    value: string | number;
                    valueClass: string;
                    format?: Intl.NumberFormatOptions;
                    suffix?: string;
                    duration?: boolean;
                }[];
            }
        ).kpiCards();
        const live = cards.find((card) => card.id === 'live_visitors');
        const bounce = cards.find((card) => card.id === 'bounce_rate');
        const duration = cards.find((card) => card.id === 'avg_session_duration');
        const pages = cards.find((card) => card.id === 'pages_per_session');

        expect(cards[0]?.id).toBe('live_visitors');
        expect(live?.value).toBe(3);
        expect(live?.valueClass).not.toContain('animate-pulse');
        expect(bounce?.value).toBe(41.25);
        expect(bounce?.format).toEqual({
            minimumFractionDigits: 1,
            maximumFractionDigits: 1
        });
        expect(bounce?.suffix).toBe('%');
        expect(duration?.value).toBe(83);
        expect(duration?.duration).toBe(true);
        expect(pages?.value).toBe(2.75);
        expect(pages?.format).toEqual({
            minimumFractionDigits: 1,
            maximumFractionDigits: 2
        });
    });

    it('defaults the report range to today', () => {
        const reportRange = TestBed.inject(ReportRangePreferencesService);

        expect(reportRange.selectedRange().value).toBe('today');
    });

    it('updates the shared report range state', () => {
        const reportRange = TestBed.inject(ReportRangePreferencesService);

        reportRange.selectRange({ value: { value: '7d' } });

        expect(reportRange.selectedRange().value).toBe('7d');
    });

    it('should show team onboarding copy when the active team has no sites', () => {
        const siteService = TestBed.inject(SiteService);
        const teamService = TestBed.inject(TeamService);

        siteService.sites.set([]);
        siteService.activeSite.set(null);
        teamService.teams.set([
            {
                id: 'team-1',
                name: 'Acme Growth',
                logo_url: '',
                role: 'owner',
                created_at: '2026-01-01T00:00:00Z'
            }
        ]);
        teamService.activeTeamId.set('team-1');

        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('dashboard.empty.teamTitle');
    });

    it('offers tracking on an empty second site only after its own report loads and while access lasts', async () => {
        const sites = TestBed.inject(SiteService);
        const permissions = TestBed.inject(PermissionService);
        const pending = new Subject<SiteStats>();
        const link = () => fixture.nativeElement.querySelector('app-traffic-chart a');
        initialOnboarding.flush({ dismissed: false, complete: true, steps: [] });
        permissions.applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer', 'site-2': 'viewer' } });
        startTrackingSite();
        const first = sites.activeSite()!;
        const second = { ...first, id: 'site-2', domain: 'second.example' };
        sites.sites.set([first, second]);
        await fixture.whenStable();
        expect(link()?.getAttribute('href')).toBe('/sites/site-1/settings/tracking');
        expect(link()?.textContent).toContain('dashboard.onboarding.actions.verify_tracking');

        vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValueOnce(pending);
        sites.selectSite(second);
        expect(component['emptyTraffic']()).toBeNull();
        fixture.detectChanges();
        expect(link()).toBeNull();
        pending.next(emptyStats());
        pending.complete();
        await fixture.whenStable();
        expect(link()?.getAttribute('href')).toBe('/sites/site-2/settings/tracking');

        TestBed.inject(OnboardingService).onboarding.set({ dismissed: false, complete: false, steps: [{ key: 'verify_tracking', complete: false }] });
        fixture.detectChanges();
        expect(link()).toBeNull();
        expect(onboardingSection()?.querySelector('[data-testid="onboarding-primary-action"]')).toBeTruthy();
        TestBed.inject(OnboardingService).onboarding.set({ dismissed: true, complete: false, steps: [] });
        permissions.applyPermissions({ instance_role: 'user', permissions: {} });
        fixture.detectChanges();
        expect(link()).toBeNull();
    });

    it('clears filters from an empty chart while keeping focus, the active site and the chosen dates', async () => {
        const router = TestBed.inject(Router);
        const sites = TestBed.inject(SiteService);
        const report = { site: 'site-1', from: '2026-03-29', to: '2026-03-30', region: 'eu' };
        initialOnboarding.flush({ dismissed: true, complete: false, steps: [] });
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer' } });
        vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(emptySiteStats({ goals: [{ goal_id: 'goal-1', name: 'Signup', conversions: 0, conversion_rate: 0 }] })));
        await router.navigate([], { queryParams: { ...report, goal: 'goal-1', filter: 'path:/offers' } });
        startTrackingSite();
        sites.sites.set([sites.activeSite()!]);
        await fixture.whenStable();

        const chart = fixture.nativeElement.querySelector('app-traffic-chart') as HTMLElement;
        expect(chart.querySelector('a')).toBeNull();
        expect(chart.textContent).toContain('dashboard.empty.filteredDescription');
        const clear = chart.querySelector<HTMLButtonElement>('[role="group"] button')!;
        expect(clear.textContent).toContain('table.clearFilters');
        clear.focus();
        for (const key of ['Enter', ' ', 'Tab']) {
            expect(clear.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }))).toBe(true);
        }
        clear.click();
        await fixture.whenStable();
        expect(router.parseUrl(router.url).queryParams).toEqual(report);
        expect(sites.activeSite()?.id).toBe(report.site);
        expect(document.activeElement).toBe(fixture.nativeElement.querySelector('.hk-chart-heading h3[tabindex="-1"]'));
        expect(chart.querySelector('a')?.getAttribute('href')).toBe('/sites/site-1/settings/tracking');
        expect(chart.querySelector('a')!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true }))).toBe(true);
        expect(chart.textContent).toContain('dashboard.empty.noTrafficDescription');
    });

    it('expands the checklist and opens tracking while connecting an assistant is still the current step', () => {
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        startTrackingSite();
        const sites = TestBed.inject(SiteService);
        sites.sites.set([sites.activeSite()!]);
        TestBed.inject(OnboardingService).onboarding.set({
            dismissed: false,
            complete: false,
            steps: [
                { key: 'create_site', complete: true },
                { key: 'connect_agent', complete: false },
                { key: 'verify_tracking', complete: false },
                { key: 'schedule_report', complete: false }
            ]
        });
        fixture.detectChanges();

        const section = onboardingSection()!;
        expect(section.querySelector('h2')?.textContent).toContain('dashboard.onboarding.progress');
        expect(section.querySelector('#dashboard-onboarding-intent-prompt')).toBeNull();
        expect(section.querySelector('[data-testid="onboarding-dismiss"] button')?.getAttribute('aria-label')).toBe('dashboard.onboarding.dismiss');
        expect(section.querySelector('[data-testid="onboarding-primary-action"]')?.textContent).toContain('dashboard.onboarding.steps.connect_agent');
        expect(section.querySelector('app-workflow-progress')).toBeNull();
        const toggle = section.querySelector<HTMLButtonElement>('button[aria-expanded="false"]')!;
        toggle.click();
        fixture.detectChanges();

        expect(toggle.getAttribute('aria-expanded')).toBe('true');
        expect(section.querySelector('#dashboard-onboarding-intent-prompt')).toBeTruthy();
        const rail = section.querySelector('app-workflow-progress')!;
        expect(rail.querySelectorAll('button')).toHaveLength(3);
        expect(section.querySelector('app-agent-setup-pill button')).toBeTruthy();
        expect(rail.querySelector('[aria-current="step"]')?.textContent).toContain('dashboard.onboarding.steps.connect_agent');
        Array.from(rail.querySelectorAll('button'))
            .find((button) => button.textContent.includes('dashboard.onboarding.steps.verify_tracking'))!
            .click();
        expect(navigate).toHaveBeenCalledWith(['/sites', 'site-1', 'settings', 'tracking']);

        toggle.click();
        fixture.detectChanges();
        expect(section.querySelector('app-workflow-progress')).toBeNull();
    });

    it('opens the add-site dialog when tracking needs a first site', () => {
        TestBed.inject(OnboardingService).onboarding.set({
            dismissed: false,
            complete: false,
            steps: [
                { key: 'create_site', complete: false },
                { key: 'verify_tracking', complete: false }
            ]
        });
        fixture.detectChanges();
        const section = onboardingSection()!;
        section.querySelector<HTMLButtonElement>('button[aria-expanded="false"]')!.click();
        fixture.detectChanges();
        const actions = section.querySelectorAll('app-workflow-progress button');
        (actions[1] as HTMLButtonElement).click();
        expect(component['isAddSiteVisible']()).toBe(true);
    });

    it('routes the teammate onboarding action to the team invitation flow', () => {
        TestBed.inject(PermissionService).permissions.set({ instance_role: 'user', permissions: {}, active_team_id: 'team-1', active_team_role: 'admin' });
        const onboardingService = TestBed.inject(OnboardingService);
        const router = TestBed.inject(Router);
        const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);
        onboardingService.onboarding.set({
            dismissed: false,
            complete: false,
            steps: [
                { key: 'create_site', complete: true },
                { key: 'verify_tracking', complete: true },
                { key: 'automatic_events', complete: true },
                { key: 'invite_teammate', complete: false },
                { key: 'schedule_report', complete: false }
            ]
        });
        fixture.detectChanges();

        const action = onboardingSection()?.querySelector<HTMLButtonElement>('[data-testid="onboarding-primary-action"] button');
        expect(action).toBeTruthy();
        action?.click();

        expect(navigate).toHaveBeenCalledWith(['/admin/team/members/invite']);
    });

    it('offers only eligible sites, requires a deliberate switch and ignores a stale choice', async () => {
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        const sites = TestBed.inject(SiteService);
        const first = { id: 'site-1', user_id: 'user-1', domain: 'first.example', created_at: '2026-01-01T00:00:00Z' };
        const second = { ...first, id: 'site-2', domain: 'second.example' };
        sites.applySites([first, second]);
        TestBed.inject(PermissionService).permissions.set({
            instance_role: 'user',
            permissions: { 'site-1': 'viewer', 'site-2': 'editor' },
            active_team_id: 'team-1',
            active_team_role: 'member'
        });
        initialOnboarding.flush({
            dismissed: false,
            complete: false,
            steps: [
                { key: 'verify_tracking', complete: true, site_id: 'site-2' },
                { key: 'invite_teammate', complete: false },
                { key: 'import_plausible', complete: false },
                { key: 'create_goal', complete: false, site_id: 'site-1' },
                { key: 'automatic_events', complete: false }
            ]
        });
        fixture.detectChanges();
        expect(component['currentOnboardingStep']()?.key).toBe('create_goal');
        component['selectOnboardingStep']('invite_teammate');
        component['selectOnboardingStep']('import_plausible');
        expect(navigate).not.toHaveBeenCalled();
        component['selectOnboardingStep']('automatic_events');
        await fixture.whenStable();
        const choices = () => Array.from(document.querySelectorAll<HTMLButtonElement>('[data-testid="onboarding-sites"] button'));
        expect(choices().map((button) => button.textContent?.trim())).toEqual(['first.example', 'second.example']);
        const pending = component['siteActionStep']()!;
        TestBed.inject(TeamService).isSwitching.set(true);
        component['runOnboardingAction'](pending, second.id);
        fixture.detectChanges();
        TestBed.inject(TeamService).isSwitching.set(false);
        expect(sites.activeSite()?.id).toBe(first.id);
        expect(navigate).not.toHaveBeenCalled();
        component['selectOnboardingStep']('create_goal');
        await fixture.whenStable();
        expect(choices().map((button) => button.textContent?.trim())).toEqual(['second.example']);
        expect(sites.activeSite()?.id).toBe(first.id);
        choices()[0].click();
        expect(sites.activeSite()?.id).toBe(second.id);
        expect(navigate).toHaveBeenCalledWith(['/goals']);
    });

    it('offers a read retry after the first checklist fails without waiting for a pageview', () => {
        const error = () => fixture.nativeElement.querySelector('[data-testid="onboarding-load-error"][role="alert"]') as HTMLElement | null;
        const unavailable = { status: 503, statusText: 'Unavailable' };
        initialOnboarding.flush(null, unavailable);
        fixture.detectChanges();
        expect(error()?.textContent).toContain('dashboard.onboarding.loadFailed');
        const retry = error()!.querySelector('button')!;
        retry.focus();
        retry.click();
        retry.click();
        fixture.detectChanges();
        expect(document.activeElement).toBe(fixture.nativeElement.firstElementChild);
        expect(error()).toBeNull();
        http.expectOne(onboardingRequest).flush(null, unavailable);
        fixture.detectChanges();
        error()!.querySelector('button')!.click();
        http.expectOne(onboardingRequest).flush({ dismissed: false, complete: false, steps: [{ key: 'create_site', complete: false }] });
        fixture.detectChanges();
        expect(error()).toBeNull();
        onboardingSection()!.querySelector<HTMLButtonElement>('[data-testid="onboarding-primary-action"] button')!.click();
        expect(component['isAddSiteVisible']()).toBe(true);
    });

    it('ignores an old team’s failed checklist read after the new team loads', () => {
        TestBed.inject(TeamService).activeTeamId.set('team-2');
        fixture.detectChanges();
        http.expectOne(onboardingRequest).flush({ dismissed: false, complete: true, steps: [] });
        initialOnboarding.flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('[data-testid="onboarding-load-error"]')).toBeNull();
    });

    it('announces a rejected dismissal, prevents duplicates and keeps the checklist available for retry', () => {
        initialOnboarding.flush({ dismissed: false, complete: false, steps: [{ key: 'create_site', complete: false }] });
        fixture.detectChanges();
        const dismiss = onboardingSection()!.querySelector<HTMLButtonElement>('[data-testid="onboarding-dismiss"] button')!;
        dismiss.focus();
        dismiss.click();
        dismiss.click();
        const request = { method: 'POST', url: '/api/user/onboarding/dismiss' };
        http.expectOne(request).flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();
        expect(document.activeElement).toBe(dismiss);
        const error = onboardingSection()!.querySelector('[data-testid="onboarding-dismiss-error"][role="alert"]')!;
        expect(error.textContent).toContain('dashboard.onboarding.dismissFailed');
        error.querySelector('button')!.click();
        http.expectOne(request).flush(null);
        fixture.detectChanges();
        expect(onboardingSection()).toBeNull();
        expect(document.activeElement).toBe(fixture.nativeElement.firstElementChild);
    });

    it('routes the connect_agent onboarding action to the assistants setup page', () => {
        const onboardingService = TestBed.inject(OnboardingService);
        const router = TestBed.inject(Router);
        const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);
        onboardingService.onboarding.set({
            dismissed: false,
            complete: false,
            steps: [
                { key: 'create_site', complete: true },
                { key: 'connect_agent', complete: false },
                { key: 'verify_tracking', complete: false }
            ]
        });
        fixture.detectChanges();

        const action = onboardingSection()?.querySelector<HTMLButtonElement>('[data-testid="onboarding-primary-action"] button');
        expect(action).toBeTruthy();
        action?.click();

        expect(navigate).toHaveBeenCalledWith(['/integration/assistants']);
    });

    it('advances the accessible onboarding checklist on the first realtime hit', async () => {
        vi.useFakeTimers();
        try {
            initialOnboarding.flush({
                dismissed: false,
                complete: false,
                steps: [
                    { key: 'verify_tracking', complete: false },
                    { key: 'automatic_events', complete: false }
                ]
            });
            startTrackingSite();
            onboardingSection()?.querySelector<HTMLButtonElement>('button[aria-expanded="false"]')?.click();
            fixture.detectChanges();
            expect(onboardingSection()?.querySelector('[aria-current="step"]')?.textContent).toContain('dashboard.onboarding.steps.verify_tracking');

            await deliverHit();
            http.expectOne(onboardingRequest).flush({
                dismissed: false,
                complete: false,
                steps: [
                    { key: 'verify_tracking', complete: true },
                    { key: 'automatic_events', complete: false }
                ]
            });
            fixture.detectChanges();
            expect(onboardingSection()?.querySelector('[aria-current="step"]')?.textContent).toContain('dashboard.onboarding.steps.automatic_events');
            expect(onboardingSection()?.querySelectorAll('[aria-current="step"]')).toHaveLength(1);

            const dismiss = onboardingSection()?.querySelector<HTMLButtonElement>('[data-testid="onboarding-dismiss"] button');
            expect(dismiss).toBeTruthy();
            dismiss?.click();
            http.expectOne({ method: 'POST', url: '/api/user/onboarding/dismiss' }).flush(null);
            fixture.detectChanges();

            await deliverHit();
            http.expectNone(onboardingRequest);
            expect(onboardingSection()).toBeNull();
        } finally {
            vi.useRealTimers();
        }
    });

    it('skips realtime onboarding requests after completion and still loads on manual refresh', async () => {
        vi.useFakeTimers();
        try {
            const complete = { dismissed: false, complete: true, steps: [] };
            initialOnboarding.flush(complete);
            startTrackingSite();
            expect(onboardingSection()).toBeNull();

            await deliverHit();
            await deliverHit();
            http.expectNone(onboardingRequest);

            component.refreshAll();
            http.expectOne(onboardingRequest).flush(complete);
            expect(onboardingSection()).toBeNull();
        } finally {
            vi.useRealTimers();
        }
    });

    it('invalidates onboarding on team switches and retries an unknown checklist on realtime activity', async () => {
        vi.useFakeTimers();
        try {
            initialOnboarding.flush({ dismissed: false, complete: true, steps: [] });
            startTrackingSite();

            component.refreshAll();
            const previousTeam = http.expectOne(onboardingRequest);
            TestBed.inject(TeamService).activeTeamId.set('team-2');
            TestBed.inject(PermissionService).permissions.set({ instance_role: 'user', permissions: {}, active_team_id: 'team-2', active_team_role: 'admin' });
            const incomplete = { dismissed: false, complete: false, steps: [{ key: 'invite_teammate', complete: false }] };
            previousTeam.flush(incomplete);
            fixture.detectChanges();
            expect(onboardingSection()).toBeNull();
            http.expectOne(onboardingRequest).flush(null, { status: 503, statusText: 'Unavailable' });

            await deliverHit();
            http.expectOne(onboardingRequest).flush(incomplete);
            fixture.detectChanges();
            onboardingSection()?.querySelector<HTMLButtonElement>('button[aria-expanded="false"]')?.click();
            fixture.detectChanges();
            expect(onboardingSection()?.querySelector('[aria-current="step"]')?.textContent).toContain('dashboard.onboarding.steps.invite_teammate');
        } finally {
            vi.useRealTimers();
        }
    });

    it('commits StatsQuery realtime results without remounting KPI values and advances the page update key', async () => {
        vi.useFakeTimers();
        try {
            const siteService = TestBed.inject(SiteService);
            const statsService = TestBed.inject(StatsService);
            vi.spyOn(TestBed.inject(HitService), 'loadHits').mockImplementation(() => undefined);

            const baseline = {
                ...emptyStats(),
                total_pageviews: 10,
                unique_sessions: 5
            };
            const updated = { ...baseline, total_pageviews: 28, unique_sessions: 23 };
            vi.mocked(statsService.fetchStats).mockReturnValueOnce(of(baseline)).mockReturnValueOnce(of(updated));

            siteService.activeSite.set({
                id: 'site-1',
                user_id: 'user-1',
                domain: 'example.com',
                created_at: '2026-01-01T00:00:00Z'
            });
            fixture.detectChanges();

            realtimeEvents.next({
                type: 'analytics.changed',
                site_id: 'site-1',
                kinds: ['hits'],
                changed_at: '2026-07-10T08:00:00Z',
                bucket_start: '2026-07-10T08:00:00Z',
                counts: { hits: 18 }
            });
            vi.advanceTimersByTime(600);
            fixture.detectChanges();

            const dashboard = component as unknown as {
                kpiCards: () => {
                    id: string;
                    value: string | number;
                    loading: boolean;
                    updateKey?: number;
                }[];
            };
            const cards = dashboard.kpiCards();
            const pageviews = cards.find((card) => card.id === 'total_pageviews');
            const sessions = cards.find((card) => card.id === 'unique_sessions');

            expect(pageviews?.value).toBe(28);
            expect(pageviews?.loading).toBe(false);
            expect(pageviews?.updateKey).toBe(1);
            expect(sessions?.value).toBe(23);
            expect(sessions?.loading).toBe(false);
            expect(sessions?.updateKey).toBe(1);
            expect(fixture.nativeElement.querySelectorAll('app-kpi-card p-skeleton').length).toBe(0);
        } finally {
            vi.useRealTimers();
        }
    });

    it('opens a rolling five-minute monitor, filters and refreshes it, then restores both periods', async () => {
        vi.useFakeTimers();
        try {
            vi.setSystemTime(new Date(2026, 5, 15, 12));
            initialOnboarding.flush({ complete: true, steps: [] });
            const ranges = TestBed.inject(ReportRangePreferencesService);
            ranges.selectRange({ value: { value: 'yesterday' } });
            ranges.comparison.set({ mode: 'same_weekday', customCompareDates: null });
            const fetch = vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(emptyStats()));
            startTrackingSite();
            const saved = fetch.mock.lastCall!;
            const live = fixture.nativeElement.querySelector('app-kpi-comparison-cards button[aria-pressed]') as HTMLButtonElement;
            expect(live.getAttribute('aria-pressed')).toBe('false');
            live.click();
            fixture.detectChanges();
            expect(live.getAttribute('aria-pressed')).toBe('true');
            expect(component['reportRequest']()?.window).toBe('5m');
            const verifyLive = () => {
                const call = fetch.mock.lastCall!;
                expect(Date.parse(call[2]) - Date.parse(call[1])).toBe(300_000);
                expect(Date.parse(call[2])).toBe(Date.now());
                expect(call[7]).toBeNull();
            };
            verifyLive();
            component['filterDimension']('path', '/pricing');
            fixture.detectChanges();
            await vi.advanceTimersByTimeAsync(15_000);
            fixture.detectChanges();
            verifyLive();
            expect(fetch.mock.lastCall![3]).toEqual([{ type: 'path', value: '/pricing' }]);
            await deliverHit();
            fixture.detectChanges();
            verifyLive();
            fixture.nativeElement.querySelector('[data-testid="exit-live-monitor"] button').click();
            fixture.detectChanges();
            expect(component['liveMonitor']()).toBe(false);
            expect(fetch.mock.lastCall!.slice(1, 3)).toEqual(saved.slice(1, 3));
            expect(fetch.mock.lastCall![7]).toEqual(saved[7]);
        } finally {
            vi.useRealTimers();
        }
    });

    it.each(['today', '24h', 'yesterday', 'custom'] as const)('refreshes the selected %s bounds for every dashboard report without resetting pagination', async (preset) => {
        vi.useFakeTimers();
        try {
            const start = new Date(2026, 5, 15, 10);
            const later = new Date(2026, 5, 16, 11);
            vi.setSystemTime(start);
            const ranges = TestBed.inject(ReportRangePreferencesService);
            ranges.selectRange({ value: { value: preset }, customRange: [new Date(2025, 0, 1), new Date(2025, 0, 2)] });
            const initial = ranges.currentDateRange()!;
            const backend = TestBed.inject(HttpBackend);
            vi.spyOn(TestBed.inject(FetchBackend), 'handle').mockImplementation((req) => backend.handle(req));
            vi.spyOn(TestBed.inject(AccessService), 'canSite').mockReturnValue(true);
            const download = vi.spyOn(TestBed.inject(TakeoutDownloadService), 'downloadFromUrl').mockReturnValue(of('hits.csv'));
            await TestBed.inject(Router).navigate([], { queryParams: { filter: 'path:/first' } });
            initialOnboarding.flush({ complete: true, steps: [] });
            startTrackingSite();
            const take = (report: string) => http.expectOne((req) => req.url === '/api/sites/site-1/' + report);
            const page = { data: [{ id: 'one', path: '/first' }], total: 25 };
            take('hits').flush(page);
            await Promise.resolve();
            fixture.detectChanges();
            fixture.nativeElement.querySelector('app-traffic-records-card .p-paginator-next').click();
            take('hits').flush(page);
            fixture.detectChanges();

            vi.setSystemTime(later);
            if (preset === '24h' || preset === 'yesterday') await deliverHit();
            else component.refreshAll();
            fixture.detectChanges();
            const expected = preset === 'today' || preset === '24h' ? resolveDateRange({ value: preset })! : initial;
            const hits = take('hits');
            expect(hits.request.params.get('offset')).toBe('10');
            expect.soft([hits.request.params.get('from'), hits.request.params.get('to')]).toEqual([expected.from, expected.to]);
            expect.soft(vi.mocked(TestBed.inject(StatsService).fetchStats).mock.lastCall?.slice(1, 3)).toEqual([expected.from, expected.to]);
            expect.soft(vi.mocked(TestBed.inject(AnalyticsService).getAIActivity).mock.lastCall?.slice(1, 3)).toEqual([expected.from, expected.to]);
            component['exportFiltered']('csv');
            const exported = new URL(download.mock.lastCall![0], location.origin);
            expect(exported.pathname).toBe('/api/sites/site-1/hits/export');
            expect(exported.searchParams.getAll('filter')).toEqual(['path:/first']);
            expect([exported.searchParams.get('from'), exported.searchParams.get('to')]).toEqual([expected.from, expected.to]);
            hits.flush(page);
        } finally {
            vi.useRealTimers();
        }
    });

    it('refreshes only affected reads and still resyncs all families after missed events', async () => {
        vi.useFakeTimers();
        try {
            initialOnboarding.flush({ complete: true, steps: [] });
            startTrackingSite();
            const stats = vi.mocked(TestBed.inject(StatsService).fetchStats);
            const channels = vi.mocked(TestBed.inject(StatsService).fetchBreakdown);
            const ai = vi.mocked(TestBed.inject(AnalyticsService).getAIActivity);
            const counts = () => [stats.mock.calls.length, channels.mock.calls.length, ai.mock.calls.length, component['trafficRefreshKey']()];
            const emit = (kinds: RealtimeEvent['kinds'], type: RealtimeEvent['type'] = 'analytics.changed') => {
                realtimeEvents.next({ type, site_id: 'site-1', kinds, changed_at: new Date().toISOString(), bucket_start: '2000-01-01T00:00:00Z', counts: {} });
            };
            for (let second = 0; second < 4; second++) {
                emit(['web_vitals']);
                await vi.advanceTimersByTimeAsync(1000);
            }
            emit(['opportunities']);
            await vi.advanceTimersByTimeAsync(1000);
            expect(counts()).toEqual([1, 1, 1, 0]);
            emit(['ai_fetch']);
            await vi.advanceTimersByTimeAsync(1000);
            expect(counts()).toEqual([1, 1, 2, 0]);
            emit(['events', 'ecommerce']);
            await vi.advanceTimersByTimeAsync(1000);
            expect(counts()).toEqual([2, 1, 2, 0]);
            emit(['goals']);
            emit(['hits']);
            await vi.advanceTimersByTimeAsync(1000);
            expect(counts()).toEqual([3, 2, 3, 1]);
            emit([], 'analytics.resync');
            await vi.advanceTimersByTimeAsync(1000);
            expect(counts()).toEqual([4, 3, 4, 2]);
        } finally {
            vi.useRealTimers();
        }
    });

    it('exports the loaded dates when AI and page cards refresh independently across midnight', async () => {
        vi.useFakeTimers();
        try {
            const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:cards');
            vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
            vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
            vi.setSystemTime(new Date(2026, 5, 30, 23, 59));
            TestBed.inject(ReportRangePreferencesService).initialize(undefined, 'today');
            initialOnboarding.flush({ complete: true, steps: [] });
            const pending = new Subject<SiteStats>();
            const stats = vi
                .mocked(TestBed.inject(StatsService).fetchStats)
                .mockReturnValueOnce(of(emptySiteStats({ total_pageviews: 5, top_pages: [{ name: '/before', value: 5 }] })))
                .mockReturnValueOnce(pending);
            const ai = vi.mocked(TestBed.inject(AnalyticsService).getAIActivity).mockReturnValue(of(emptyAIActivityReport({ top_sources: [aiActivityStat('Claude', 2, 0)] })));
            startTrackingSite();
            const group = fixture.debugElement.query(By.directive(MetricCardGroup)).injector.get(MetricCardGroup);
            const row = async (tab: string, id: string) => {
                const panel = group.tabs().find((item) => item.id === tab)!;
                group['setActiveCard'](tab, id);
                create.mockClear();
                await group['exportCard'](group['activeCard'](panel)!, 'csv');
                return (await (create.mock.calls.at(-1)![0] as Blob).text()).split('\r\n')[1];
            };
            const [, from, to] = stats.mock.calls[0];
            vi.setSystemTime(new Date(2026, 6, 1, 0, 1));
            realtimeEvents.next({ type: 'analytics.changed', site_id: 'site-1', kinds: ['ai_fetch'], changed_at: '', bucket_start: '', counts: {} });
            await vi.advanceTimersByTimeAsync(1000);
            fixture.detectChanges();
            const [, aiFrom, aiTo] = ai.mock.lastCall!;
            expect(aiFrom).not.toBe(from);
            expect(stats).toHaveBeenCalledTimes(1);
            expect(await row('ai', 'ai-sources')).toContain(`"${aiFrom}","${aiTo}","Claude"`);
            realtimeEvents.next({ type: 'analytics.changed', site_id: 'site-1', kinds: ['events'], changed_at: '', bucket_start: '', counts: {} });
            await vi.advanceTimersByTimeAsync(1000);
            fixture.detectChanges();
            expect(pending.observed).toBe(true);
            expect(await row('content', 'top-pages')).toContain(`"${from}","${to}","/before"`);
            pending.next(emptySiteStats());
            pending.complete();
            fixture.detectChanges();
            expect(await row('ai', 'ai-sources')).toContain(`"${aiFrom}","${aiTo}","Claude"`);
        } finally {
            vi.useRealTimers();
            vi.restoreAllMocks();
        }
    });

    it('finishes slow initial and background page statistics during sustained realtime activity', async () => {
        vi.useFakeTimers();
        try {
            initialOnboarding.flush({ complete: true, steps: [] });
            const initial = new Subject<SiteStats>();
            const refresh = new Subject<SiteStats>();
            const stats = vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValueOnce(initial).mockReturnValueOnce(refresh);
            startTrackingSite();
            await deliverHit();
            await deliverHit();
            expect(stats).toHaveBeenCalledTimes(1);

            initial.next(emptySiteStats({ top_pages: [{ name: '/before', value: 1 }] }));
            initial.complete();
            fixture.detectChanges();
            expect(stats).toHaveBeenCalledTimes(2);
            await deliverHit();
            await deliverHit();
            expect(stats).toHaveBeenCalledTimes(2);
            expect(fixture.nativeElement.textContent).toContain('/before');

            refresh.next(emptySiteStats({ top_pages: [{ name: '/after', value: 2 }] }));
            fixture.detectChanges();
            expect(fixture.nativeElement.textContent).toContain('/after');
            refresh.complete();
            fixture.detectChanges();
            expect(stats).toHaveBeenCalledTimes(3);
        } finally {
            vi.useRealTimers();
        }
    });

    it('should group top, landing, and exit pages under the content metric tab', () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);

        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });
        fixture.detectChanges();

        setDashboardStats({
            live_visitors: 0,
            total_pageviews: 10,
            unique_sessions: 5,
            bounce_rate: 40,
            avg_session_duration: 12,
            pages_per_session: 2,
            chart_data: [],
            top_pages: [{ name: '/pricing', value: 4 }],
            top_landing_pages: [{ name: '/blog', value: 3 }],
            top_exit_pages: [{ name: '/signup', value: 2 }],
            median_visible_ms: 42000,
            top_visible_time_pages: [{ path: '/pricing', median_visible_ms: 72000 }],
            top_referrers: [],
            top_devices: [],
            top_countries: [],
            top_browsers: [],
            top_ai_bots: [],
            top_ai_bot_categories: [],
            top_ai_sources: [],
            top_languages: [{ name: 'de', value: 4 }],
            top_cities: [],
            top_providers: [],
            top_asns: [],
            top_utm_campaigns: [],
            top_utm_contents: [],
            top_utm_mediums: [],
            top_utm_sources: [],
            top_utm_terms: [],
            ai_bot_hits: 0,
            ai_source_visits: 0,
            utm_campaign_hits: 0,
            utm_content_hits: 0,
            utm_medium_hits: 0,
            utm_source_hits: 0,
            utm_term_hits: 0,
            goals: [],
            funnels: []
        });

        const tabs = (
            component as unknown as {
                metricCardTabs: () => {
                    id: string;
                    cards: { id: string; data: { name: string; value: number }[] }[];
                }[];
            }
        ).metricCardTabs();
        const content = tabs.find((tab) => tab.id === 'content');

        expect(content?.cards.map((card) => card.id)).toEqual(['top-pages', 'landing-pages', 'exit-pages', 'visible-time']);
        expect(content?.cards.find((card) => card.id === 'top-pages')?.data).toEqual([{ name: '/pricing', value: 4 }]);
        expect(content?.cards.find((card) => card.id === 'landing-pages')?.data).toEqual([{ name: '/blog', value: 3 }]);
        expect(content?.cards.find((card) => card.id === 'exit-pages')?.data).toEqual([{ name: '/signup', value: 2 }]);
        expect(content?.cards.find((card) => card.id === 'visible-time')?.data).toEqual([
            { name: 'All matching pages', value: 42, valueLabel: '42s' },
            { name: '/pricing', value: 72, valueLabel: '1m 12s' }
        ]);
        setDashboardStats(emptyStats());
        expect(
            component['metricCardTabs']()
                .find((tab) => tab.id === 'content')
                ?.cards.find((card) => card.id === 'visible-time')?.data
        ).toEqual([]);
    });

    it('should condense AI agents, categories, and sources into one AI card group', () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);

        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });
        fixture.detectChanges();

        setDashboardStats(
            emptySiteStats({
                total_pageviews: 10,
                unique_sessions: 5,
                bounce_rate: 40,
                avg_session_duration: 12,
                pages_per_session: 2,
                top_ai_bots: [
                    { name: 'GPTBot', value: 4 },
                    { name: 'ChatGPT-User', value: 2 }
                ],
                top_ai_bot_categories: [
                    { name: 'ai_training_crawler', value: 4 },
                    { name: 'ai_assistant', value: 2 }
                ],
                top_ai_sources: [{ name: 'ChatGPT', value: 3 }],
                top_ai_bots_by_category: {
                    ai_training_crawler: [{ name: 'GPTBot', value: 4 }],
                    ai_assistant: [{ name: 'ChatGPT-User', value: 2 }]
                },
                ai_bot_hits: 6
            })
        );

        const tabs = (
            component as unknown as {
                metricCardTabs: () => {
                    id: string;
                    cards: { id: string; data: { name: string; value: number }[] }[];
                }[];
            }
        ).metricCardTabs();
        const ai = tabs.find((tab) => tab.id === 'ai');

        expect(tabs.find((tab) => tab.id === 'bots')).toBeUndefined();
        expect(ai?.cards.map((card) => card.id)).toEqual(['ai-bots', 'ai-bot-categories', 'ai-sources']);
        expect(ai?.cards.find((card) => card.id === 'ai-bots')?.data).toEqual([
            { name: 'GPTBot', value: 4 },
            { name: 'ChatGPT-User', value: 2 }
        ]);
        expect(ai?.cards.find((card) => card.id === 'ai-bot-categories')?.data).toEqual([
            { name: 'ai_training_crawler', value: 4 },
            { name: 'ai_assistant', value: 2 }
        ]);
        expect(ai?.cards.find((card) => card.id === 'ai-sources')?.data).toEqual([{ name: 'ChatGPT', value: 3 }]);
    });

    it('groups countries, cities, providers and ASNs under Location', () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);

        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });
        fixture.detectChanges();

        setDashboardStats({
            live_visitors: 0,
            total_pageviews: 10,
            unique_sessions: 5,
            bounce_rate: 40,
            avg_session_duration: 12,
            pages_per_session: 2,
            chart_data: [],
            top_pages: [],
            top_landing_pages: [],
            top_exit_pages: [],
            top_referrers: [],
            top_devices: [],
            top_countries: [{ name: 'DE', value: 4 }],
            top_browsers: [],
            top_ai_bots: [],
            top_ai_bot_categories: [],
            top_ai_sources: [],
            top_languages: [],
            top_cities: [{ name: 'Berlin', value: 3 }],
            top_providers: [{ name: 'Hetzner Online GmbH', value: 2 }],
            top_asns: [{ name: 'AS24940 Hetzner Online GmbH', value: 2 }],
            top_utm_campaigns: [],
            top_utm_contents: [],
            top_utm_mediums: [],
            top_utm_sources: [],
            top_utm_terms: [],
            ai_bot_hits: 0,
            ai_source_visits: 0,
            utm_campaign_hits: 0,
            utm_content_hits: 0,
            utm_medium_hits: 0,
            utm_source_hits: 0,
            utm_term_hits: 0,
            goals: [],
            funnels: []
        });

        const tabs = (
            component as unknown as {
                metricCardTabs: () => { id: string; cards: { id: string }[] }[];
            }
        ).metricCardTabs();

        expect(tabs.find((tab) => tab.id === 'location')?.cards.map((card) => card.id)).toEqual(['countries', 'cities', 'providers', 'asns']);
    });

    it('should expose countries and languages from stats as separate data sources', () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);

        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });

        setDashboardStats({
            live_visitors: 0,
            total_pageviews: 10,
            unique_sessions: 5,
            bounce_rate: 40,
            avg_session_duration: 12,
            pages_per_session: 2,
            chart_data: [],
            top_pages: [],
            top_landing_pages: [],
            top_exit_pages: [],
            top_referrers: [],
            top_devices: [],
            top_browsers: [],
            top_countries: [{ name: 'DE', value: 4 }],
            top_ai_bots: [],
            top_ai_bot_categories: [],
            top_ai_sources: [],
            top_languages: [{ name: 'de', value: 3 }],
            top_cities: [],
            top_providers: [],
            top_asns: [],
            top_utm_campaigns: [],
            top_utm_contents: [],
            top_utm_mediums: [],
            top_utm_sources: [],
            top_utm_terms: [],
            ai_bot_hits: 0,
            ai_source_visits: 0,
            utm_campaign_hits: 0,
            utm_content_hits: 0,
            utm_medium_hits: 0,
            utm_source_hits: 0,
            utm_term_hits: 0,
            goals: [],
            funnels: []
        });

        const dashboardStats = (
            component as unknown as {
                stats: () => {
                    top_countries: unknown[];
                    top_languages: unknown[];
                } | null;
            }
        ).stats();
        expect(dashboardStats?.top_countries).toEqual([{ name: 'DE', value: 4 }]);
        expect(dashboardStats?.top_languages).toEqual([{ name: 'de', value: 3 }]);
    });

    it('loads a funnel and repeated dimension filters from the URL and preserves colons in values', async () => {
        const router = TestBed.inject(Router);
        await router.navigate([], { queryParams: { funnel: 'signup', filter: ['landing:/offers:a', 'utm_campaign:launch', 'landing[contains]:/offers', 'invalid'] } });
        expect(component['requestedConversion']()).toEqual({ kind: 'funnel', id: 'signup' });
        expect(component['activeFilters']()).toEqual([
            { type: 'landing', value: '/offers:a' },
            { type: 'utm_campaign', value: 'launch' },
            { type: 'landing', operator: 'contains', value: '/offers' }
        ]);
        expect(component['filterChips']()[0].label).toContain('Landing page is /offers:a');
        expect(component['invalidFilters']()).toEqual(['invalid']);
        expect(component['reportRequest']()).toBeNull();
        fixture.detectChanges();
        fixture.nativeElement.querySelector('app-invalid-filter-notice button').click();
        await fixture.whenStable();
        component['filterChips']()
            .find((chip) => chip.key === 'landing:/offers:a')!
            .remove();
        await fixture.whenStable();
        expect(router.parseUrl(router.url).queryParamMap.getAll('filter')).toEqual(['utm_campaign:launch', 'landing[contains]:/offers']);
        await router.navigate([], { queryParams: { funnel: 'different' }, queryParamsHandling: 'merge' });
        expect(component['activeFilters']()).toEqual([
            { type: 'utm_campaign', value: 'launch' },
            { type: 'landing', operator: 'contains', value: '/offers' }
        ]);
        component['clearFilter']();
        await fixture.whenStable();
        expect(router.parseUrl(router.url).queryParamMap.getAll('filter')).toEqual([]);
        expect(router.parseUrl(router.url).queryParamMap.get('funnel')).toBeNull();
        expect(component['activeFilters']()).toEqual([]);
    });

    it('renders active filters and the takeout export through the shared toolbar atoms', async () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);
        siteService.activeSite.set({ id: 'site-1', user_id: 'user-1', domain: 'example.com', created_at: '2026-01-01T00:00:00Z' });
        setDashboardStats(emptyStats());

        const dashboard = component as unknown as {
            activeFilters: { set: (value: { type: string; value: string }[]) => void };
            filterChips: () => { key: string; label: string; remove: () => void }[];
        };
        await TestBed.inject(Router).navigate([], { queryParams: { filter: 'path:/pricing' } });
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('app-filter-chip-row')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-export-split-button')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-export-status-banner')).not.toBeNull();
        expect(fixture.nativeElement.textContent).not.toContain('common.actions.clearAll');

        const chips = dashboard.filterChips();
        expect(chips.map((chip) => chip.key)).toEqual(['path:/pricing']);
        chips[0]?.remove();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(dashboard.filterChips()).toEqual([]);
    });

    it('clears unified activity when switching sites', () => {
        const siteService = TestBed.inject(SiteService);
        const dashboard = component as unknown as {
            aiActivityQuery: { report: { set: (value: unknown) => void } };
            aiActivity: () => unknown;
        };
        siteService.activeSite.set({ id: 'site-1', user_id: 'user-1', domain: 'one.example', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();
        dashboard.aiActivityQuery.report.set({ ai_requests: 4 });
        siteService.activeSite.set({ id: 'site-2', user_id: 'user-1', domain: 'two.example', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();

        expect(dashboard.aiActivity()).toBeNull();
    });

    it('replaces the previous site report with a retry action when the next site fails to load', () => {
        const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
        const fetch = vi.mocked(TestBed.inject(StatsService).fetchStats);
        fetch.mockReturnValueOnce(of(emptySiteStats({ total_pageviews: 42 })));
        startTrackingSite();
        expect(component['stats']()?.total_pageviews).toBe(42);

        fetch.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        TestBed.inject(SiteService).activeSite.set({ id: 'site-2', user_id: 'user-1', domain: 'two.example', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();
        expect(component['seriesRange']()).toBeNull();
        expect(fixture.nativeElement.querySelector('app-traffic-chart')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-comparison-cards')).toBeNull();
        const retry = fixture.nativeElement.querySelector('[data-testid="stats-load-error"] button');
        expect(retry.textContent).toContain('Retry');
        retry.click();
        fixture.detectChanges();
        expect(fetch.mock.lastCall?.[0]).toBe('site-2');
        expect(fixture.nativeElement.querySelector('[data-testid="stats-load-error"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-traffic-chart')).not.toBeNull();
        log.mockRestore();
    });

    it('reloads the report from the new site when the active site changes', () => {
        const siteService = TestBed.inject(SiteService);
        const fetchStats = TestBed.inject(StatsService).fetchStats as unknown as ReturnType<typeof vi.fn>;

        siteService.activeSite.set({ id: 'site-1', user_id: 'user-1', domain: 'one.example', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();
        expect(fetchStats.mock.calls.some((call) => call[0] === 'site-1')).toBe(true);

        siteService.activeSite.set({ id: 'site-2', user_id: 'user-1', domain: 'two.example', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();

        expect(fetchStats.mock.calls.some((call) => call[0] === 'site-2')).toBe(true);
    });

    it('should render configured funnels from dashboard stats', () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);

        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });
        fixture.detectChanges();

        setDashboardStats({
            live_visitors: 0,
            total_pageviews: 10,
            unique_sessions: 5,
            bounce_rate: 40,
            avg_session_duration: 12,
            pages_per_session: 2,
            chart_data: [],
            top_pages: [],
            top_landing_pages: [],
            top_exit_pages: [],
            top_referrers: [],
            top_devices: [],
            top_browsers: [],
            top_countries: [],
            top_ai_bots: [],
            top_ai_bot_categories: [],
            top_ai_sources: [],
            top_languages: [],
            top_cities: [],
            top_providers: [],
            top_asns: [],
            top_utm_campaigns: [],
            top_utm_contents: [],
            top_utm_mediums: [],
            top_utm_sources: [],
            top_utm_terms: [],
            ai_bot_hits: 0,
            ai_source_visits: 0,
            utm_campaign_hits: 0,
            utm_content_hits: 0,
            utm_medium_hits: 0,
            utm_source_hits: 0,
            utm_term_hits: 0,
            goals: [],
            funnels: [
                {
                    id: 'funnel-1',
                    site_id: 'site-1',
                    name: 'Checkout funnel',
                    steps: [
                        { type: 'path', value: '/pricing' },
                        { type: 'event', value: 'signup_completed' }
                    ],
                    created_at: '2026-01-01T00:00:00Z'
                }
            ]
        });

        fixture.detectChanges();

        const conversionCard = fixture.debugElement.query(By.css('[data-testid="metric-card-group-conversions"]'));
        const funnelTab = conversionCard.queryAll(By.css('[role="tab"]')).find((tab) => tab.nativeElement.textContent.includes('funnels.list.title'));
        funnelTab?.nativeElement.click();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Checkout funnel');
        expect(fixture.nativeElement.textContent).toContain('funnels.list.stepsCount');
        expect(fixture.nativeElement.textContent).not.toContain('funnels.list.emptyTitle');
    });

    it('applies an event-based goal cohort to raw hits and exports, then clears it from the shared chip row', () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        siteService.activeSite.set({ id: 'site-1', user_id: 'user-1', domain: 'example.com', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();
        vi.mocked(statsService.fetchStats).mockReturnValue(
            of({
                ...emptyStats(),
                goals: [{ goal_id: 'event-goal-1', name: 'Signup completed', conversions: 4, conversion_rate: 20 }]
            })
        );

        const dashboard = component as unknown as {
            toggleGoal: (goal: { goal_id: string; name: string; conversions: number; conversion_rate: number }) => void;
            selectedConversion: () => { kind: string; id: string; name: string } | null;
            trafficGoalIds: () => string[];
            trafficFunnelIds: () => string[];
            filterChips: () => { key: string; remove: () => void }[];
            exportUrl: () => string;
        };
        dashboard.toggleGoal({ goal_id: 'event-goal-1', name: 'Signup completed', conversions: 4, conversion_rate: 20 });
        fixture.detectChanges();

        expect(dashboard.selectedConversion()).toEqual({ kind: 'goal', id: 'event-goal-1', name: 'Signup completed' });
        expect(dashboard.trafficGoalIds()).toEqual(['event-goal-1']);
        expect(dashboard.trafficFunnelIds()).toEqual([]);
        expect(fixture.debugElement.query(By.directive(TrafficRecordsCard)).componentInstance.goalIds()).toEqual(['event-goal-1']);
        expect(dashboard.exportUrl()).toContain('goal_id=event-goal-1');
        expect(dashboard.filterChips()[0].key).toBe('goal:event-goal-1');

        dashboard.filterChips()[0].remove();
        expect(dashboard.selectedConversion()).toBeNull();
    });

    it('settles a goal cohort after one request and does not reload when the response reconciles its name', () => {
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        siteService.activeSite.set({ id: 'site-1', user_id: 'user-1', domain: 'example.com', created_at: '2026-01-01T00:00:00Z' });
        fixture.detectChanges();

        const response = new Subject<ReturnType<typeof emptyStats>>();
        vi.mocked(statsService.fetchStats).mockClear();
        vi.mocked(statsService.fetchStats).mockReturnValue(response);
        const dashboard = component as unknown as {
            toggleGoal: (goal: { goal_id: string; name: string; conversions: number; conversion_rate: number }) => void;
        };

        dashboard.toggleGoal({ goal_id: 'goal-1', name: 'Signup', conversions: 4, conversion_rate: 20 });
        fixture.detectChanges();

        expect(statsService.fetchStats).toHaveBeenCalledTimes(1);
        expect(vi.mocked(statsService.fetchStats).mock.calls[0][4]).toEqual(['goal-1']);

        response.next({
            ...emptyStats(),
            goals: [{ goal_id: 'goal-1', name: 'Signup', conversions: 4, conversion_rate: 20 }]
        });
        response.complete();
        fixture.detectChanges();

        expect(statsService.fetchStats).toHaveBeenCalledTimes(1);
    });

    it('refreshes the compact Search Console dates across Pacific midnight without changing the dashboard window', () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            vi.setSystemTime(new Date('2026-11-02T07:59:59Z'));
            const ranges = TestBed.inject(ReportRangePreferencesService);
            ranges.initialize(undefined, '7d');
            expect(component['searchConsoleDateRange']()).toEqual({ from: '2026-10-26T00:00:00.000Z', to: '2026-11-01T00:00:00.000Z' });
            vi.setSystemTime(new Date('2026-11-02T08:00:00Z'));
            component.refreshAll();
            expect(component['searchConsoleDateRange']()).toEqual({ from: '2026-10-27T00:00:00.000Z', to: '2026-11-02T00:00:00.000Z' });
            expect(component['getCurrentDateRange']()).toEqual(resolveDateRange({ value: '7d' }));
            ranges.initialize(undefined, null, '2026-11-01', '2026-11-01');
            expect(component['searchConsoleDateRange']()).toEqual({ from: '2026-11-01T00:00:00.000Z', to: '2026-11-01T00:00:00.000Z' });
            expect(component['getCurrentDateRange']()).toEqual({ from: new Date(2026, 10, 1).toISOString(), to: new Date(2026, 10, 1, 23, 59, 59, 999).toISOString() });
        } finally {
            vi.useRealTimers();
        }
    });

    it('should refresh Search Console summary data from the shared dashboard refresh action', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer' } });
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);
        const searchConsoleService = TestBed.inject(GoogleSearchConsoleService) as unknown as {
            getSiteMapping: ReturnType<typeof vi.fn>;
            getOverview: ReturnType<typeof vi.fn>;
            getSeries: ReturnType<typeof vi.fn>;
            getQueries: ReturnType<typeof vi.fn>;
            getPages: ReturnType<typeof vi.fn>;
            getBreakdown: ReturnType<typeof vi.fn>;
        };

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);
        searchConsoleService.getSiteMapping.mockReturnValue(
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                can_manage: true
            })
        );
        searchConsoleService.getOverview.mockReturnValue(
            of({
                data_source: 'google_search_console',
                clicks: 1,
                impressions: 10,
                ctr: 0.1,
                average_position: 2
            })
        );
        searchConsoleService.getSeries.mockReturnValue(of({ data_source: 'google_search_console', series: [] }));
        searchConsoleService.getQueries.mockReturnValue(of({ data_source: 'google_search_console', rows: [] }));
        searchConsoleService.getPages.mockReturnValue(of({ data_source: 'google_search_console', rows: [] }));
        searchConsoleService.getBreakdown.mockReturnValue(of({ data_source: 'google_search_console', rows: [] }));

        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });
        fixture.detectChanges();
        await fixture.whenStable();

        searchConsoleService.getSiteMapping.mockClear();
        searchConsoleService.getOverview.mockClear();
        component.refreshAll();
        fixture.detectChanges();
        await fixture.whenStable();

        expect(searchConsoleService.getSiteMapping).toHaveBeenCalledTimes(1);
        expect(searchConsoleService.getOverview).toHaveBeenCalledTimes(1);
    });

    it('should render Search Console data for a mapped site even when HitKeep has no hits', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer' } });
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);
        const searchConsoleService = TestBed.inject(GoogleSearchConsoleService) as unknown as {
            getSiteMapping: ReturnType<typeof vi.fn>;
            getOverview: ReturnType<typeof vi.fn>;
            getSeries: ReturnType<typeof vi.fn>;
            getQueries: ReturnType<typeof vi.fn>;
            getPages: ReturnType<typeof vi.fn>;
            getBreakdown: ReturnType<typeof vi.fn>;
        };

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);
        setDashboardStats({
            live_visitors: 0,
            total_pageviews: 0,
            unique_sessions: 0,
            bounce_rate: 0,
            avg_session_duration: 0,
            pages_per_session: 0,
            chart_data: [],
            top_pages: [],
            top_landing_pages: [],
            top_exit_pages: [],
            top_referrers: [],
            top_devices: [],
            top_countries: [],
            top_browsers: [],
            top_ai_bots: [],
            top_ai_bot_categories: [],
            top_ai_sources: [],
            top_languages: [],
            top_utm_campaigns: [],
            top_utm_contents: [],
            top_utm_mediums: [],
            top_utm_sources: [],
            top_utm_terms: [],
            ai_bot_hits: 0,
            ai_source_visits: 0,
            utm_campaign_hits: 0,
            utm_content_hits: 0,
            utm_medium_hits: 0,
            utm_source_hits: 0,
            utm_term_hits: 0,
            goals: [],
            funnels: []
        });
        hitService.hits.set([]);
        hitService.total.set(0);
        searchConsoleService.getSiteMapping.mockReturnValue(
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                can_manage: true
            })
        );
        searchConsoleService.getOverview.mockReturnValue(
            of({
                data_source: 'google_search_console',
                clicks: 24,
                impressions: 180,
                ctr: 0.1333,
                average_position: 3.4
            })
        );
        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const summary = fixture.nativeElement.querySelector('[data-testid="search-console-summary"]');
        expect(summary.textContent).toContain('24');
        expect(summary.textContent).toContain('180');
        expect(summary.querySelector('a')?.getAttribute('href')).toContain('/search-console?tab=performance');
        expect(summary.querySelector('app-series-chart, app-metric-card-group')).toBeNull();
        expect(searchConsoleService.getSeries).not.toHaveBeenCalled();
        expect(searchConsoleService.getQueries).not.toHaveBeenCalled();
        expect(searchConsoleService.getPages).not.toHaveBeenCalled();
        expect(searchConsoleService.getBreakdown).not.toHaveBeenCalled();
        expect(searchConsoleService.getOverview).toHaveBeenCalled();
        expect(hitService.hits()).toEqual([]);
    });

    it('should render Search Console after the primary dashboard sections', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer' } });
        const siteService = TestBed.inject(SiteService);
        const statsService = TestBed.inject(StatsService);
        const hitService = TestBed.inject(HitService);

        vi.spyOn(statsService, 'loadStats').mockImplementation(() => undefined);
        vi.spyOn(hitService, 'loadHits').mockImplementation(() => undefined);

        siteService.activeSite.set({
            id: 'site-1',
            user_id: 'user-1',
            domain: 'example.com',
            created_at: '2026-01-01T00:00:00Z'
        });
        fixture.detectChanges();
        await fixture.whenStable();

        const trafficRecordsCard = fixture.nativeElement.querySelector('app-traffic-records-card') as HTMLElement | null;
        const searchConsoleDrilldown = fixture.nativeElement.querySelector('app-search-console-drilldown') as HTMLElement | null;

        expect(trafficRecordsCard).toBeTruthy();
        expect(searchConsoleDrilldown).toBeTruthy();
        expect(trafficRecordsCard!.compareDocumentPosition(searchConsoleDrilldown!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it('reveals the Entry journeys Bento card once entry-journeys rows load', async () => {
        initialOnboarding.flush({ complete: true, steps: [] });
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'viewer' } });
        vi.spyOn(TestBed.inject(FetchBackend), 'handle').mockImplementation((request) => {
            if (request.url.endsWith('/annotations')) {
                return of(new HttpResponse({ body: [] }));
            }
            if (request.url.endsWith('/entry-journeys')) {
                return of(
                    new HttpResponse({
                        body: {
                            rows: [{ entry_source: 'google.com', landing_path: '/docs', next_path: '/pricing', sessions: 12, completions: 2, conversion_rate: 16.7, median_duration_seconds: 90 }]
                        }
                    })
                );
            }
            return of(new HttpResponse({ body: { data: [], total: 0, snapshots: [], prompts: [], keywords: [] } }));
        });
        vi.mocked(TestBed.inject(StatsService).fetchStats).mockReturnValue(of(emptySiteStats()));
        startTrackingSite();
        await fixture.whenStable();
        fixture.detectChanges();

        const journeyCard = fixture.nativeElement.querySelector('[data-testid="metric-card-group-entry-journeys"]') as HTMLElement | null;
        expect(journeyCard).not.toBeNull();
        expect(journeyCard!.closest('.metric-card-group__item')?.hasAttribute('hidden')).toBe(false);
        expect(journeyCard!.textContent).toContain('google.com');
        expect(journeyCard!.textContent).toContain('/docs');
    });
});
