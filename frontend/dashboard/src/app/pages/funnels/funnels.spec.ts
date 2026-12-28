import { previousPeriod } from '@core/analytics/comparison-period';
import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ApplicationRef, signal } from '@angular/core';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { TRANSLOCO_LOCALE_CONFIG, TRANSLOCO_LOCALE_LANG_MAPPING, TranslocoLocaleService } from '@jsverse/transloco-locale';
import { of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';
import { ActivatedRoute, convertToParamMap, provideRouter, Router } from '@angular/router';

import { AnalyticsService } from '@services/analytics.service';
import { StatsService } from '@features/analytics/services/stats.service';
import { SiteService } from '@features/sites/services/site.service';
import { Funnels } from './funnels';
import { AccessService } from '@services/access.service';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { flushAnnotations } from '@testing/annotations';
import { Funnel, FunnelSeriesPoint, FunnelStats } from '@models/analytics.types';

import { ShareService } from '@services/share.service';
import en from '../../../../public/i18n/en.json';

describe('Funnels', () => {
    const stats = signal({
        live_visitors: 0,
        total_pageviews: 0,
        unique_sessions: 4,
        bounce_rate: 0,
        avg_session_duration: 0,
        pages_per_session: 0,
        chart_data: [],
        top_pages: [{ name: '/pricing', value: 8 }],
        top_landing_pages: [],
        top_exit_pages: [],
        top_referrers: [{ name: 'https://google.com', value: 5 }],
        top_devices: [{ name: 'Desktop', value: 7 }],
        top_countries: [{ name: 'US', value: 4 }],
        top_cities: [{ name: 'Berlin', value: 3 }],
        top_providers: [{ name: 'Hetzner Online GmbH', value: 2 }],
        top_asns: [{ name: 'AS24940 Hetzner Online GmbH', value: 2 }],
        top_languages: [],
        top_utm_campaigns: [],
        top_utm_contents: [],
        top_utm_mediums: [],
        top_utm_sources: [],
        top_utm_terms: [],
        utm_campaign_hits: 0,
        utm_content_hits: 0,
        utm_medium_hits: 0,
        utm_source_hits: 0,
        utm_term_hits: 0,
        goals: [],
        funnels: []
    });
    const statsServiceStub = {
        stats,
        isLoading: signal(false),
        currentComparisonRange: signal(null),
        comparisonRange: () => null,
        loadStats: vi.fn(),
        fetchStats: vi.fn(() => of(stats()))
    };
    const analyticsServiceStub = {
        getGoals: () => of([]),
        getEventNames: () => of([]),
        getFunnels: vi.fn<AnalyticsService['getFunnels']>(() => of([])),
        deleteFunnel: vi.fn<AnalyticsService['deleteFunnel']>(() => of(undefined)),
        getFunnelTimeseries: vi.fn<AnalyticsService['getFunnelTimeseries']>(() => of<FunnelSeriesPoint[]>([])),
        getFunnelStats: vi.fn<AnalyticsService['getFunnelStats']>()
    };

    const funnel: Funnel = { id: 'funnel-1', site_id: 'site-1', name: 'Signup', steps: [{ type: 'path', value: '/' }], created_at: '2026-01-01T00:00:00Z' };

    beforeEach(async () => {
        vi.clearAllMocks();
        analyticsServiceStub.getFunnelStats.mockReset().mockReturnValue(of({ ...funnel, funnel_id: funnel.id, steps: [], total_entries: 0, total_completions: 0, overall_conversion_rate: 0 }));
        analyticsServiceStub.getFunnels.mockReset();
        analyticsServiceStub.getFunnelTimeseries.mockReset();

        await TestBed.configureTestingModule({
            imports: [
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            ...en,
                            funnels: {
                                ...en.funnels,
                                steps: { ...en.funnels.steps, retainedFromPrevious: 'Retained from previous step', shareOfEntries: 'Share of entries' }
                            }
                        }
                    },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    }
                })
            ],
            providers: [
                {
                    provide: SiteService,
                    useValue: {
                        activeSite: signal({
                            id: 'site-1',
                            user_id: 'user-1',
                            domain: 'funnels.test',
                            created_at: '2026-05-01T00:00:00Z'
                        }),
                        isLoading: signal(false)
                    }
                },
                { provide: StatsService, useValue: statsServiceStub },
                { provide: AnalyticsService, useValue: analyticsServiceStub },
                { provide: AccessService, useValue: { canSite: () => true } },
                ConfirmationService,
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                {
                    provide: TranslocoLocaleService,
                    useValue: {
                        langChanges$: of('en'),
                        localeChanges$: of('en'),
                        getLocale: () => 'en-US',
                        localizeNumber: (value: number) => value.toString(),
                        localizeDate: (value: Date) => value.toISOString()
                    }
                },
                { provide: TRANSLOCO_LOCALE_CONFIG, useValue: {} },
                { provide: TRANSLOCO_LOCALE_LANG_MAPPING, useValue: { en: 'en-US' } }
            ]
        }).compileComponents();
    });

    it('opens the first funnel editor from setup without rendering an empty report', async () => {
        analyticsServiceStub.getFunnels.mockReturnValueOnce(of([]));
        const fixture = TestBed.createComponent(Funnels);
        await fixture.whenStable();

        const page: HTMLElement = fixture.nativeElement;
        const callout = page.querySelector('[data-testid="funnels-setup-callout"]')!;
        expect(page.querySelector('app-conversion-subject-card')).toBeNull();
        expect(page.querySelector('app-report-range-toolbar')).toBeNull();
        expect(callout.querySelector('[data-testid="setup-callout-copy-agent-prompt"]')).not.toBeNull();
        callout.querySelector<HTMLButtonElement>('[data-testid="setup-callout-primary-action"] button')!.click();
        expect(fixture.componentInstance['editorVisible']()).toBe(true);
    });

    it('presents one reporting subject and exactly three funnel KPIs', async () => {
        analyticsServiceStub.getFunnels.mockReturnValueOnce(
            of([
                { site_id: 'site-1', id: 'funnel-1', name: 'Signup', steps: [{ type: 'path', value: '/' }], created_at: '2026-01-01T00:00:00Z' },
                { site_id: 'site-1', id: 'funnel-2', name: 'Checkout', steps: [{ type: 'path', value: '/cart' }], created_at: '2026-01-01T00:00:00Z' }
            ])
        );
        const component = TestBed.runInInjectionContext(() => new Funnels()) as unknown as {
            kpis: () => { label: string }[];
            subjectOptions: () => { label: string; value: string | null }[];
            selectFunnel: (id: string | null) => void;
            selectedFunnelId: () => string | null;
            trafficFunnelIds: () => string[];
            trafficEnabled: () => boolean;
        };
        expect(component.kpis().length).toBe(3);
        expect(component.subjectOptions()[0].value).toBeNull();
        expect(component.trafficEnabled()).toBe(false);
        await TestBed.inject(ApplicationRef).whenStable();
        expect(component.trafficFunnelIds()).toEqual(['funnel-1', 'funnel-2']);
        component.selectFunnel('funnel-2');
        expect(component.trafficFunnelIds()).toEqual(['funnel-2']);
        component.selectFunnel(null);
        expect(component.selectedFunnelId()).toBeNull();
    });

    it('keeps the deep-linked funnel pending until Refresh retries its definitions', async () => {
        vi.spyOn(TestBed.inject(ActivatedRoute), 'queryParamMap', 'get').mockReturnValue(of(convertToParamMap({ funnel: funnel.id, filter: 'path[contains]:city' })));
        const analytics = TestBed.runInInjectionContext(() => new AnalyticsService());
        analyticsServiceStub.getFunnels.mockImplementation((siteId) => analytics.getFunnels(siteId));
        const http = TestBed.inject(HttpTestingController);
        const fixture = TestBed.createComponent(Funnels);
        const page = fixture.componentInstance;
        TestBed.tick();
        page['refresh']('background');
        expect(page['trafficEnabled']()).toBe(false);
        expect(analyticsServiceStub.getFunnelTimeseries).not.toHaveBeenCalled();

        flushAnnotations(http);
        http.expectNone((req) => req.url.endsWith('/hits'));
        http.expectOne('/api/sites/site-1/funnels').flush(null, { status: 503, statusText: 'Unavailable' });
        await vi.waitFor(() => expect(fixture.nativeElement.querySelector('app-page-state button')).not.toBeNull());
        page['refresh']('background');
        expect(page['loadError']()).toBeTruthy();
        expect(page['selectedFunnelId']()).toBe(funnel.id);
        expect(analyticsServiceStub.getFunnels).toHaveBeenCalledTimes(1);
        expect(analyticsServiceStub.getFunnelStats).not.toHaveBeenCalled();
        expect(statsServiceStub.fetchStats).not.toHaveBeenCalled();

        fixture.nativeElement.querySelector('app-page-state button').click();
        TestBed.tick();
        http.expectOne('/api/sites/site-1/funnels').flush([funnel]);
        await vi.waitFor(() => expect(page['selectedFunnel']()?.id).toBe(funnel.id));
        flushAnnotations(http);
        const hits = http.expectOne((req) => req.url.endsWith('/hits'));
        expect(hits.request.params.getAll('filter')).toEqual(['path[contains]:city']);
        expect(hits.request.params.getAll('funnel_id')).toEqual([funnel.id]);
        hits.flush({ data: [], total: 0 });
        http.verify();

        expect(analyticsServiceStub.getFunnels).toHaveBeenCalledTimes(2);
        expect(page['loadError']()).toBeFalsy();
        expect(fixture.nativeElement.querySelector('app-page-state')).toBeNull();
        expect(fixture.nativeElement.querySelectorAll('app-kpi-card').length).toBe(3);
        expect(page['subjectControl'].value).toBe(funnel.id);
        expect(page['trafficEnabled']()).toBe(true);
        expect(analyticsServiceStub.getFunnelTimeseries).toHaveBeenCalledTimes(2);
        const filters = [{ type: 'path', operator: 'contains', value: 'city' }];
        const [[, from, to], [, previousFrom, previousTo]] = analyticsServiceStub.getFunnelTimeseries.mock.calls;
        const comparison = previousPeriod(from!, to!, 'today');
        expect({ from: previousFrom, to: previousTo }).toEqual(comparison);
        expect(statsServiceStub.fetchStats).toHaveBeenCalledWith('site-1', from, to, filters, [], [funnel.id], undefined, comparison);
        expect(analyticsServiceStub.getFunnelTimeseries.mock.calls.map((args) => args[4])).toEqual([filters, filters]);
        expect(analyticsServiceStub.getFunnelStats).toHaveBeenCalledWith('site-1', funnel.id, expect.any(String), expect.any(String), { breakdown: '', filters });
    });

    it('exports the dates of the loaded steps and renews Today on refresh', async () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:steps');
            vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
            vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
            vi.setSystemTime(new Date(2026, 5, 30, 23, 59));
            vi.spyOn(TestBed.inject(ActivatedRoute), 'queryParamMap', 'get').mockReturnValue(of(convertToParamMap({ funnel: funnel.id, range: 'today' })));
            analyticsServiceStub.getFunnels.mockReturnValue(of([funnel]));
            analyticsServiceStub.getFunnelStats.mockReturnValue(
                of({
                    funnel_id: funnel.id,
                    name: funnel.name,
                    steps: [{ step_index: 0, name: '/start', visitors: 5, dropoff: 0, conversion_rate: 100 }],
                    total_entries: 5,
                    total_completions: 5,
                    overall_conversion_rate: 100
                })
            );
            const page = TestBed.runInInjectionContext(() => new Funnels());
            const app = TestBed.inject(ApplicationRef);
            await app.whenStable();
            const [, , from, to] = analyticsServiceStub.getFunnelStats.mock.lastCall!;
            vi.setSystemTime(new Date(2026, 6, 1, 0, 1));
            page['exportSteps']('tsv');
            const blob = create.mock.calls.at(-1)![0] as Blob;
            expect(await blob.text()).toContain(`"Signup"\t"${from}"\t"${to}"\t"1"\t"/start"`);
            page['refresh']();
            await app.whenStable();
            expect(analyticsServiceStub.getFunnelStats.mock.lastCall!.slice(2, 4)).toEqual([new Date(2026, 6, 1).toISOString(), new Date().toISOString()]);
        } finally {
            vi.useRealTimers();
            vi.restoreAllMocks();
        }
    });

    it('keeps step details available on failure and retries just the current and previous funnel timeseries', async () => {
        vi.spyOn(TestBed.inject(ActivatedRoute), 'queryParamMap', 'get').mockReturnValue(of(convertToParamMap({ funnel: funnel.id })));
        analyticsServiceStub.getFunnels.mockReturnValueOnce(of([funnel]));
        analyticsServiceStub.getFunnelTimeseries.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 503 })));
        const fixture = TestBed.createComponent(Funnels);
        const root: HTMLElement = fixture.nativeElement;
        await vi.waitFor(() => {
            TestBed.tick();
            expect(root.querySelector('[data-testid="series-error"] button')).not.toBeNull();
            expect(root.querySelector('#funnel-steps-heading')).not.toBeNull();
        });
        expect(root.querySelector('app-series-chart, app-kpi-comparison-cards')).toBeNull();
        analyticsServiceStub.getFunnelTimeseries.mockClear();
        root.querySelector<HTMLButtonElement>('[data-testid="series-error"] button')!.click();
        TestBed.tick();
        expect(analyticsServiceStub.getFunnelTimeseries).toHaveBeenCalledTimes(2);
        expect(analyticsServiceStub.getFunnelStats).toHaveBeenCalledTimes(1);
        expect(analyticsServiceStub.getFunnels).toHaveBeenCalledTimes(1);
        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(1);
        expect(fixture.componentInstance['trafficRefreshKey']()).toBe(0);
        expect(root.querySelector('app-series-chart')?.textContent).toContain(en.funnels.series.emptyTitle);
        expect(root.querySelector('app-series-chart [role="group"]')?.getAttribute('aria-label')).toContain(en.funnels.series.title);
        expect(root.querySelectorAll('app-kpi-card')).toHaveLength(3);
    });

    it('keeps current counts through a previous-only failure and isolates retained results by site', () => {
        const page = TestBed.runInInjectionContext(() => new Funnels());
        const time = '2026-07-01T00:00:00Z';
        const failure = throwError(() => new HttpErrorResponse({ status: 503 }));
        analyticsServiceStub.getFunnelTimeseries.mockReturnValueOnce(of([{ time, entries: 6, completions: 3 }])).mockReturnValue(failure);
        page['loadReporting']('site-1', time, time, []);
        expect(page['kpis']().map(({ value }) => value)).toEqual([6, 3, 50]);
        expect(page['comparisonRange']()).toBeNull();
        expect(page['seriesFailed']()).toBe(false);
        page['loadReporting']('site-1', time, time, [], 'background');
        expect(page['seriesFailed']()).toBe(true);
        expect(page['seriesRange']()).toEqual({ from: time, to: time });
        expect(page['kpis']()[0].value).toBe(6);
        page['loadReporting']('site-2', time, time, []);
        expect(page['seriesFailed']()).toBe(true);
        expect(page['seriesRange']()).toBeNull();
        expect(page['funnelSeries']()).toEqual([]);
    });

    it.each([{ range: '7d' }, { from: '2026-10-25T00:30:00.123Z', to: '2026-10-25T01:30:00.123Z' }])('shows measured timings, the largest loss and a segment link with %o', async (period) => {
        vi.spyOn(TestBed.inject(ActivatedRoute), 'queryParamMap', 'get').mockReturnValue(of(convertToParamMap({ funnel: funnel.id, breakdown: 'landing', filter: 'country:DE', ...period })));
        analyticsServiceStub.getFunnels.mockReturnValue(of([funnel]));
        const steps = [
            { step_index: 0, name: '/start', visitors: 20, dropoff: 0, conversion_rate: 100, median_seconds_from_previous: 999, median_dwell_seconds: 0 },
            { step_index: 1, name: '/cart', visitors: 10, dropoff: 10, conversion_rate: 50, median_seconds_from_previous: 42, median_dwell_seconds: null },
            { step_index: 2, name: 'purchase', visitors: 8, dropoff: 2, conversion_rate: 80, median_seconds_from_previous: null }
        ];
        const segment = { value: '/x:y', steps, total_entries: 10, total_completions: 3, overall_conversion_rate: 30, overall_median_seconds: 80 };
        const otherSteps = steps.map((step, i) => (i === 0 ? { ...step, visitors: 50 } : step));
        const stats: FunnelStats = {
            funnel_id: funnel.id,
            name: funnel.name,
            steps,
            total_entries: 20,
            total_completions: 8,
            overall_conversion_rate: 40,
            overall_median_seconds: 120,
            breakdown: { dimension: 'landing', limit: 10, segments: [{ ...segment, value: '', is_other: true, steps: otherSteps, total_entries: 50, overall_median_seconds: null }, segment] }
        };
        analyticsServiceStub.getFunnelStats.mockReturnValue(of(stats));
        const fixture = TestBed.createComponent(Funnels);
        const page = fixture.componentInstance;
        TestBed.tick();
        const element: HTMLElement = fixture.nativeElement;
        await vi.waitFor(() => expect(element.querySelectorAll('ol > li')).toHaveLength(3));
        const list = element.querySelector('ol')!;
        expect(list.children[0].textContent).not.toContain('Retained from previous step');
        expect(list.children[2].textContent).toMatch(/Retained from previous step\s*80%/);
        expect(list.children[2].textContent).toMatch(/Share of entries\s*40%/);
        expect(Array.from(list.querySelectorAll('[role="progressbar"]'), (bar) => bar.getAttribute('aria-valuenow'))).toEqual(['100', '50', '40']);
        const lastBar = list.children[2].querySelector('[role="progressbar"]')!;
        expect(lastBar.getAttribute('aria-label')).toBe('purchase · Share of entries');
        expect(lastBar.getAttribute('aria-valuetext')).toBe('40%');
        expect(list.textContent).toContain('Median time on page 0s');
        expect(list.textContent).toContain('42s median to next step');
        expect(list.textContent?.match(/median to next step/g)).toHaveLength(1);
        expect(list.children[1].textContent).toContain('Largest drop-off');
        expect(list.textContent?.match(/Largest drop-off/g)).toHaveLength(1);
        expect(element.textContent).toContain('Median completion time 2m');
        const table = element.querySelector('[data-testid="funnel-breakdown-table"]')!;
        const link = table.querySelector('a')!;
        expect(table.querySelectorAll('a')).toHaveLength(1);
        const url = new URL(link.href);
        expect(url.pathname).toBe('/dashboard');
        expect(TestBed.inject(Router).parseUrl(url.pathname + url.search).queryParams).toEqual({ funnel: funnel.id, filter: ['country:DE', 'landing:/x:y'], ...period });
        const rowKeys = Array.from(table.querySelectorAll('[data-row-key]')).map((el) => el.getAttribute('data-row-key'));
        expect(rowKeys).toEqual(['v:/x:y', '__other__']);
        expect(table.querySelector('[data-row-key="v:/x:y"]')?.textContent).toContain('42s');
        expect(table.textContent?.match(/-10.0 pp/g)).toHaveLength(1);
        expect(table.querySelector('[data-row-key="__other__"]')?.textContent).toContain('—');
        expect(analyticsServiceStub.getFunnelStats).toHaveBeenCalledWith('site-1', funnel.id, expect.any(String), expect.any(String), { breakdown: 'landing', filters: [{ type: 'country', value: 'DE' }] });

        TestBed.inject(ShareService).setToken('share');
        fixture.detectChanges();
        expect(table.querySelector('a')).toBeNull();
        const navigation = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        page['selectBreakdown'](null);
        expect(page['breakdown']()).toBe('');
        expect(navigation).toHaveBeenCalledWith([], expect.objectContaining({ queryParams: { breakdown: null } }));
    });

    it('distinguishes zero completions from missing denominators in the chart totals and steps', async () => {
        vi.spyOn(TestBed.inject(ActivatedRoute), 'queryParamMap', 'get').mockReturnValue(of(convertToParamMap({ funnel: funnel.id })));
        analyticsServiceStub.getFunnels.mockReturnValueOnce(of([funnel]));
        const steps = [
            { step_index: 0, name: 'start', visitors: 5, dropoff: 0, conversion_rate: 100 },
            { step_index: 1, name: 'cart', visitors: 0, dropoff: 5, conversion_rate: 0 },
            { step_index: 2, name: 'end', visitors: 0, dropoff: 0, conversion_rate: 0 }
        ];
        const stats = { funnel_id: funnel.id, name: funnel.name, steps, total_entries: 5, total_completions: 0, overall_conversion_rate: 0 };
        analyticsServiceStub.getFunnelStats.mockReturnValueOnce(of(stats));
        analyticsServiceStub.getFunnelTimeseries.mockReturnValueOnce(of([{ time: '2026-07-01', entries: 5, completions: 0 }]));
        const fixture = TestBed.createComponent(Funnels);
        const page = fixture.componentInstance;
        const root: HTMLElement = fixture.nativeElement;
        TestBed.tick();
        await vi.waitFor(() => expect(root.querySelectorAll('ol > li')).toHaveLength(3));
        const items = root.querySelectorAll('ol > li');
        expect(items[1].textContent).toMatch(/Retained from previous step\s*0%/);
        expect(items[2].textContent).toMatch(/Retained from previous step\s*Unavailable/);
        expect(items[2].textContent).toMatch(/Share of entries\s*0%/);
        expect(page['kpis']()[2]).toMatchObject({ value: 0, previous: null });

        analyticsServiceStub.getFunnelStats.mockReturnValueOnce(of({ ...stats, total_entries: 0, steps: steps.map((step) => ({ ...step, visitors: 0, dropoff: 0 })) }));
        page['refresh']();
        TestBed.tick();
        await vi.waitFor(() => expect(root.querySelector('ol > li')?.textContent).toMatch(/Share of entries\s*Unavailable/));
        expect(root.querySelector('ol p-progressbar')).toBeNull();
        expect(page['kpis']()[2].value).toBe(en.comparison.unavailable);
    });

    it('localizes channel segments for the table and export and keeps Other separate', () => {
        const page = TestBed.runInInjectionContext(() => new Funnels());
        page['breakdown'].set('channel');
        const segment = { value: 'unassigned', steps: [], total_entries: 1, total_completions: 0, overall_conversion_rate: 0 };
        expect(page['segmentLabel'](segment)).toBe('Unassigned');
        expect(page['breakdownColumns']()[0].exportValue?.(segment)).toBe('Unassigned');
        expect(page['segmentLabel']({ ...segment, is_other: true })).toBe('Other');
    });

    it('encodes optional stats parameters while preserving four-argument requests', () => {
        const service = TestBed.runInInjectionContext(() => new AnalyticsService());
        const http = TestBed.inject(HttpTestingController);
        service.getFunnelStats('s', 'f', 'from', 'to').subscribe();
        http.expectOne('/api/sites/s/funnels/f/stats?from=from&to=to').flush({});
        service
            .getFunnelStats('s', 'f', undefined, undefined, {
                breakdown: 'landing',
                breakdownLimit: 5,
                filters: [
                    { type: 'device', value: 'Mobile' },
                    { type: 'landing', value: '/x:y' }
                ]
            })
            .subscribe();
        const req = http.expectOne((request) => request.url.endsWith('/funnels/f/stats'));
        expect(req.request.params.get('breakdown')).toBe('landing');
        expect(req.request.params.get('breakdown_limit')).toBe('5');
        expect(req.request.params.getAll('filter')).toEqual(['device:Mobile', 'landing:/x:y']);
        req.flush({});
        http.verify();
    });

    it('cancels the previous site lookup and reloads definitions after create and delete', async () => {
        vi.spyOn(TestBed.inject(ActivatedRoute), 'queryParamMap', 'get').mockReturnValue(of(convertToParamMap({ funnel: funnel.id, breakdown: 'entry_source' })));
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        const old = new Subject<Funnel[]>();
        const created = { ...funnel, site_id: 'site-2' };
        analyticsServiceStub.getFunnels
            .mockReturnValueOnce(old)
            .mockReturnValueOnce(of([]))
            .mockReturnValueOnce(of([created]))
            .mockReturnValueOnce(of([]));
        const page = TestBed.runInInjectionContext(() => new Funnels());
        TestBed.tick();
        const site = TestBed.inject(SiteService).activeSite;
        site.set({ ...site()!, id: 'site-2' });
        await TestBed.inject(ApplicationRef).whenStable();
        expect(page['breakdown']()).toBe('');
        expect(navigate).toHaveBeenCalledWith([], expect.objectContaining({ queryParams: { funnel: null, breakdown: null } }));
        expect(old.observed).toBe(false);
        old.next([funnel]);
        expect(page['funnels']()).toEqual([]);

        page['onDefinitionsChanged']();
        await TestBed.inject(ApplicationRef).whenStable();
        expect(page['funnels']()).toEqual([created]);
        page['deleteFunnel'](created);
        await TestBed.inject(ApplicationRef).whenStable();
        expect(analyticsServiceStub.deleteFunnel).toHaveBeenCalledWith('site-2', created.id);
        expect(analyticsServiceStub.getFunnels.mock.calls.flat()).toEqual(['site-1', 'site-2', 'site-2', 'site-2']);
        expect(page['funnels']()).toEqual([]);
    });

    it('ignores a late funnel series response after the reporting scope changes', () => {
        const component = TestBed.runInInjectionContext(() => new Funnels()) as unknown as {
            loadReporting: (siteID: string, from: string, to: string, funnelIDs: string[]) => void;
            funnelSeries: () => { time: string; entries: number; completions: number }[];
        };
        const first = new Subject<FunnelSeriesPoint[]>();
        const second = new Subject<FunnelSeriesPoint[]>();
        analyticsServiceStub.getFunnelTimeseries.mockReset().mockReturnValue(of<FunnelSeriesPoint[]>([])).mockReturnValueOnce(first).mockReturnValueOnce(of([])).mockReturnValueOnce(second);

        component.loadReporting('site-1', '2026-07-01', '2026-07-02', ['funnel-1']);
        component.loadReporting('site-1', '2026-07-01', '2026-07-02', ['funnel-2']);
        first.next([{ time: '2026-07-01', entries: 1, completions: 1 }]);
        second.next([{ time: '2026-07-01', entries: 2, completions: 1 }]);
        second.complete();

        expect(component.funnelSeries()).toEqual([{ time: '2026-07-01', entries: 2, completions: 1 }]);
    });
});
