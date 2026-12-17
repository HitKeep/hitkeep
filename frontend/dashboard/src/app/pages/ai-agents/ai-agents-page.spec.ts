import { previousPeriod } from '@core/analytics/comparison-period';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of, Subject } from 'rxjs';
import { vi } from 'vitest';

import { CopyControl } from '@components/copy-control/copy-control';
import type { FilterChipItem } from '@components/filter-chip-row/filter-chip-row';
import { kpiDelta, type KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';
import type { MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import type { SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { SiteService } from '@features/sites/services/site.service';
import type { AIActivityReport, AIFetchCorrelationReport } from '@models/analytics.types';
import { RealtimeEvent, RealtimeService } from '@services/realtime.service';
import { AccessService } from '@services/access.service';
import { DataForSEOCitations, DataForSEOService } from '@services/dataforseo.service';
import { TeamService } from '@services/team.service';
import { ShareService } from '@services/share.service';
import { aiActivityStat, emptyAIActivityComparison, emptyAIActivityReport, emptyAIFetchCorrelation } from '@testing/empty-ai-activity-report';
import { flushAnnotations } from '@testing/annotations';
import { flushSetupState } from '@testing/setup-state';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';
import { AIAgentsPage } from './ai-agents-page';

interface StatStrip {
    label: string;
    value: string;
    isLoading: boolean;
}

interface StatStripGroup {
    id: string;
    label: string;
    stats: StatStrip[];
}

interface PageInternals {
    kpiCards: () => KpiComparisonCard[];
    cardGroups: () => MetricCardGroupTab[];
    correlation: () => AIFetchCorrelationReport | null;
    fetchDepthGroups: () => StatStripGroup[];
    filterChips: () => FilterChipItem[];
    chartConfig: () => SeriesDefinition[];
    heroChartData: () => SeriesChartPoint[];
    agentName: () => string | null;
    pathName: () => string | null;
    showEnrichCallout: () => boolean;
    showHealthStrip: () => boolean;
    showFetchTools: () => boolean;
    exportUrl: () => string;
    onCardRowClick: (event: MetricCardGroupRowClick) => void;
    clearAllFilters: () => void;
}

const ACTIVITY_URL = '/api/sites/site-1/ai-activity';
const CORRELATION_URL = '/api/sites/site-1/ai-fetch/correlation';
const SETUP_STATE_URL = '/api/sites/site-1/setup-state';
const DOCS_URL = 'https://hitkeep.com/guides/tracking/ai-fetch-ingest/';

const BUCKET = '2026-07-10T00:00:00Z';

describe('AIAgentsPage', () => {
    let fixture: ComponentFixture<AIAgentsPage>;
    let httpMock: HttpTestingController;
    let realtimeEvents: Subject<RealtimeEvent>;

    const instance = () => fixture.componentInstance as AIAgentsPage & PageInternals;

    const selectSite = (siteId: string | null = 'site-1'): void => {
        TestBed.inject(SiteService).activeSite.set(siteId ? { id: siteId, user_id: 'user-1', domain: 'example.com', created_at: '2026-01-01T00:00:00Z' } : null);
    };

    const create = (): void => {
        fixture = TestBed.createComponent(AIAgentsPage);
        fixture.detectChanges();
    };

    const matching = (url: string) => httpMock.match((request) => request.url === url);

    /** Answers the pending AI activity request(s) and returns their `filter` params. */
    const flushActivity = (report: AIActivityReport = emptyAIActivityReport()): string[][] => {
        const requests = matching(ACTIVITY_URL);
        const filters = requests.map((request) => request.request.params.getAll('filter') ?? []);
        for (const request of requests) request.flush(report);
        fixture.detectChanges();
        return filters;
    };

    const flushCorrelation = (report: AIFetchCorrelationReport = emptyAIFetchCorrelation()): number => {
        const requests = matching(CORRELATION_URL);
        for (const request of requests) request.flush(report);
        fixture.detectChanges();
        return requests.length;
    };

    const answerSetupState = (hasAIFetches: boolean): void => flushSetupState(httpMock, 'site-1', { has_ai_fetches: hasAIFetches }, fixture);

    const clickRow = async (filterType: string, name: string, cardId = 'agents'): Promise<void> => {
        await instance().onCardRowClick({ tabId: 'ai-activity', cardId, filterType, metric: { name, value: 1 } });
        fixture.detectChanges();
    };

    beforeEach(async () => {
        localStorage.clear();
        realtimeEvents = new Subject<RealtimeEvent>();

        await TestBed.configureTestingModule({
            imports: [
                AIAgentsPage,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true },
                    preloadLangs: true
                })
            ],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([]),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: { en: 'en-US', 'en-US': 'en-US', de: 'de-DE' }
                }),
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

        httpMock = TestBed.inject(HttpTestingController);
        selectSite();
    });

    // The chart and icon requests also count towards fixture stability.
    function flushSupportingRequests(): void {
        for (const request of httpMock.match((candidate) => candidate.url === '/api/ai-agents')) {
            request.flush({ agents: [], ai_referrers: [] });
        }
        for (const request of httpMock.match((candidate) => candidate.url.endsWith('/dataforseo/citations'))) {
            if (!request.cancelled) request.flush({ snapshots: [], truncated: false });
        }
        for (const request of httpMock.match((candidate) => candidate.url.endsWith('/dataforseo/prompts'))) {
            if (!request.cancelled) request.flush({ prompts: [] });
        }
        flushSetupState(httpMock, 'site-1');
        flushAnnotations(httpMock);
    }

    afterEach(() => {
        flushSupportingRequests();
        httpMock.verify();
    });

    it('renders a single toolbar-driven surface without the routed tab shell', () => {
        create();
        flushActivity();

        expect(fixture.nativeElement.querySelector('[data-testid="ai-agents-nav-tabs"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('router-outlet')).toBeNull();
        expect(fixture.nativeElement.querySelectorAll('app-report-range-toolbar').length).toBe(1);
    });

    it('loads the range with exactly one ai-activity request carrying the comparison window', () => {
        create();

        const requests = matching(ACTIVITY_URL);
        expect(requests.length).toBe(1);
        expect(requests[0].request.method).toBe('GET');
        expect(requests[0].request.params.has('from')).toBe(true);
        expect(requests[0].request.params.has('to')).toBe(true);
        const params = requests[0].request.params;
        expect({ from: params.get('compare_from'), to: params.get('compare_to') }).toEqual(previousPeriod(params.get('from')!, params.get('to')!, 'today'));
        expect(requests[0].request.params.has('filter')).toBe(false);
        requests[0].flush(emptyAIActivityReport());
        fixture.detectChanges();

        httpMock.expectNone(CORRELATION_URL);
    });

    it('compares referral sessions, pageviews, requests and paths against their own baselines', () => {
        create();
        const [request] = matching(ACTIVITY_URL);
        const period = { from: request.request.params.get('compare_from'), to: request.request.params.get('compare_to') };
        request.flush(
            emptyAIActivityReport({
                ai_requests: 120,
                tracked_hits: 80,
                fetch_count: 40,
                referral_visits: 30,
                paths_crawled: 8,
                pageviews: 600,
                comparison: emptyAIActivityComparison({ ai_requests: 100, tracked_hits: 70, fetch_count: 30, referral_visits: 60, paths_crawled: 4, pageviews: 400 })
            })
        );
        fixture.detectChanges();

        answerSetupState(true);
        flushCorrelation();
        const cards = instance().kpiCards();
        expect(cards.map((card) => card.id)).toEqual(['referral_visits', 'pageviews', 'ai_requests', 'paths_crawled']);
        expect(cards.map((card) => card.label)).toEqual(['AI referral visits', 'Pageviews', 'AI requests', 'Pages crawled']);
        expect(cards.map((card) => card.value)).toEqual([30, 600, 120, 8]);
        expect(cards.map(kpiDelta)).toEqual([-50, 50, 20, 100]);
        expect(cards.map((card) => card.previous)).toEqual([60, 400, 100, 4].map((value) => ({ period, value })));
        expect(cards[2].description).toBe('tracked 80 · logs 40');
        expect(fixture.nativeElement.querySelectorAll('[data-testid="ai-agent-traffic-kpis"] app-kpi-card').length).toBe(4);
        expect(fixture.nativeElement.textContent).not.toContain(en.aiAgents.kpis.note);
    });

    it('leaves deltas empty without a comparison baseline', () => {
        create();
        flushActivity(emptyAIActivityReport({ ai_requests: 120, pageviews: 600 }));

        expect(
            instance()
                .kpiCards()
                .map((card) => card.previous)
        ).toEqual([null, null, null, null]);
    });

    const metricButtons = () => Array.from((fixture.nativeElement as HTMLElement).querySelectorAll<HTMLButtonElement>('button[aria-controls="ai-traffic-timeline"]'));

    it('defaults to actual traffic for a log-only site and never divides log requests by pageviews', () => {
        create();
        flushActivity(emptyAIActivityReport({ ai_requests: 5, fetch_count: 5, pageviews: 0 }));
        answerSetupState(true);
        flushCorrelation();

        expect(
            instance()
                .kpiCards()
                .map(({ value }) => value)
        ).toEqual([0, 0, 5, 0]);
        expect(
            instance()
                .chartConfig()
                .map(({ key }) => key)
        ).toContain('fetch_count');
        expect(fixture.nativeElement.textContent).not.toContain(en.aiAgents.kpis.shareOfPageviews);
    });

    it('offers only sessions and tracked agent hits without log data', () => {
        create();
        const point = { time: BUCKET, ai_requests: 12, tracked_hits: 12, fetch_count: 0, referral_visits: 0 };
        flushActivity(emptyAIActivityReport({ ai_requests: 12, tracked_hits: 12, series: [point] }));

        expect(instance().heroChartData()).toEqual([point]);
        expect(
            instance()
                .chartConfig()
                .map(({ key }) => key)
        ).toEqual(['referral_visits', 'tracked_hits']);
        expect(metricButtons().map((button) => button.getAttribute('aria-pressed'))).toEqual(['true', 'true']);
        expect(fixture.nativeElement.querySelector('[data-testid="ai-agents-hero-chart"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="ai-agents-page-chips"]')).not.toBeNull();
    });

    it('overlays distinct units, keeps the last series and preserves keyboard focus without reloading', async () => {
        create();
        const point = { time: BUCKET, ai_requests: 52, tracked_hits: 12, fetch_count: 40, referral_visits: 3 };
        flushActivity(emptyAIActivityReport({ ...point, series: [point] }));
        answerSetupState(true);
        flushCorrelation();
        flushSupportingRequests();
        await fixture.whenStable();

        const page: HTMLElement = fixture.nativeElement;
        const chart = page.querySelector('app-series-chart');
        const buttons = metricButtons();
        const keys = () =>
            instance()
                .chartConfig()
                .map((series) => series.key);
        expect(buttons.map((button) => button.getAttribute('aria-pressed'))).toEqual(['true', 'true', 'true']);
        expect(keys()).toEqual(['referral_visits', 'tracked_hits', 'fetch_count']);
        expect(
            instance()
                .chartConfig()
                .map((series) => series.label)
        ).toEqual(buttons.map((button) => button.textContent?.trim()));
        const toggle = (index: number) => {
            const button = buttons[index];
            button.focus();
            button.click();
            fixture.detectChanges();
            expect(document.activeElement).toBe(button);
            expect(page.querySelector('app-series-chart')).toBe(chart);
        };
        toggle(1);
        expect(keys()).toEqual(['referral_visits', 'fetch_count']);
        toggle(0);
        expect(buttons[2].getAttribute('aria-disabled')).toBe('true');
        toggle(2);
        expect(keys()).toEqual(['fetch_count']);
        toggle(1);
        expect(keys()).toEqual(['tracked_hits', 'fetch_count']);
        expect(buttons[2].getAttribute('aria-disabled')).toBe('false');

        const label = buttons[2].textContent;
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(buttons[2].textContent).not.toBe(label);
        expect(buttons[2].getAttribute('aria-pressed')).toBe('true');
        expect(instance().chartConfig()[1].label).toBe(buttons[2].textContent?.trim());
        expect(matching(ACTIVITY_URL)).toHaveLength(0);
        expect(matching(CORRELATION_URL)).toHaveLength(0);
    });

    it('builds the merged breakdowns as one filterable card group set', () => {
        create();
        const report = emptyAIActivityReport({
            top_agents: [aiActivityStat('GPTBot', 10, 40)],
            top_categories: [aiActivityStat('ai_training_crawler', 10, 40)],
            top_paths: [aiActivityStat('/docs', 2, 8)],
            top_sources: [aiActivityStat('chatgpt.com', 4, 0)]
        });
        flushActivity(report);

        const groups = instance().cardGroups();
        expect(groups.map((group) => group.id)).toEqual(['ai-activity', 'by-category', 'fetch-depth', 'correlation']);
        const activity = groups[0].cards;
        expect(activity.map((card) => card.id)).toEqual(['agents', 'categories', 'paths', 'sources']);
        expect(activity[0].data).toBe(report.top_agents);
        expect(activity[2].siteDomain).toBe('example.com');
        expect(activity.every((card) => card.showProvenance === true)).toBe(true);
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).not.toBeNull();
    });

    it('keeps activity and referral matches visible and discloses category and log lists on demand', () => {
        create();
        const agent = aiActivityStat('GPTBot', 2, 5);
        flushActivity(
            emptyAIActivityReport({
                ai_requests: 7,
                tracked_hits: 2,
                fetch_count: 5,
                top_agents: [agent],
                top_agents_by_category: { ai_training_crawler: [agent] },
                top_families: [aiActivityStat('OpenAI', 0, 5)]
            })
        );
        answerSetupState(true);
        flushCorrelation();

        const page: HTMLElement = fixture.nativeElement;
        const button = page.querySelector<HTMLButtonElement>('button[aria-controls="ai-traffic-details"]')!;
        const main = page.querySelector('[data-testid="metric-card-group-ai-activity"]');
        const details = page.querySelector('#ai-traffic-details')!;
        expect(main).not.toBeNull();
        expect(page.querySelector('[data-testid="metric-card-group-correlation"]')).not.toBeNull();
        expect(details.querySelector('app-metric-card-group')).toBeNull();
        expect(button.getAttribute('aria-expanded')).toBe('false');
        expect(button.textContent).toContain(en.aiAgents.groups.byCategory);
        expect(button.textContent).toContain(en.aiAgents.groups.fetchDepth);
        button.focus();
        button.click();
        fixture.detectChanges();
        expect(button.getAttribute('aria-expanded')).toBe('true');
        expect(document.activeElement).toBe(button);
        expect(details.querySelector('[data-testid="metric-card-group-by-category"]')).not.toBeNull();
        expect(details.querySelector('[data-testid="metric-card-group-fetch-depth"]')).not.toBeNull();
        expect(
            instance()
                .cardGroups()
                .flatMap(({ cards }) => cards)
                .every((card) => card.showShare === false)
        ).toBe(true);
        button.click();
        fixture.detectChanges();
        expect(details.querySelector('app-metric-card-group')).toBeNull();
        expect(page.querySelector('[data-testid="metric-card-group-ai-activity"]')).toBe(main);
        expect(matching(ACTIVITY_URL)).toHaveLength(0);
        expect(matching(CORRELATION_URL)).toHaveLength(0);
    });

    it('keeps filters and a retry action available instead of showing zero traffic on failure', () => {
        create();
        matching(ACTIVITY_URL)[0].flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();

        const page: HTMLElement = fixture.nativeElement;
        expect(page.textContent).toContain(en.trafficRecords.errorTitle);
        expect(page.querySelector('app-kpi-comparison-cards')).toBeNull();
        expect(page.querySelector('app-report-filter-toolbar')).not.toBeNull();
        page.querySelector<HTMLButtonElement>('p-message button')!.click();
        fixture.detectChanges();
        expect(flushActivity()).toHaveLength(1);
        expect(page.querySelector('app-kpi-comparison-cards')).not.toBeNull();
    });

    it('keeps real log stats and export available when visit matching fails', () => {
        create();
        flushActivity(emptyAIActivityReport({ ai_requests: 5, fetch_count: 5 }));
        answerSetupState(true);
        matching(CORRELATION_URL)[0].flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();

        const page: HTMLElement = fixture.nativeElement;
        expect(
            instance()
                .fetchDepthGroups()
                .map(({ id }) => id)
        ).toEqual(['volume', 'health']);
        expect(page.querySelector('[data-testid="metric-card-group-correlation"]')).toBeNull();
        expect(page.querySelector('app-export-split-button')).not.toBeNull();
        expect(page.querySelector('[data-testid="ai-visibility-fetch-depth"] p-message')).not.toBeNull();
        page.querySelector<HTMLButtonElement>('[data-testid="ai-visibility-fetch-depth"] p-message button')!.click();
        fixture.detectChanges();
        flushActivity(emptyAIActivityReport({ ai_requests: 5, fetch_count: 5 }));
        expect(flushCorrelation()).toBe(1);
        expect(page.querySelector('[data-testid="metric-card-group-correlation"]')).not.toBeNull();
    });

    it('labels the active AI report rules', async () => {
        create();
        flushActivity();

        await clickRow('ai_bot', 'GPTBot');
        flushActivity();
        await clickRow('ai_bot_category', 'ai_training_crawler', 'categories');
        flushActivity();
        await clickRow('path', '/docs', 'paths');
        flushActivity();
        await clickRow('ai_source', 'chatgpt.com', 'sources');
        flushActivity();

        expect(
            instance()
                .filterChips()
                .map((chip) => chip.label)
        ).toEqual(['AI agent is GPTBot', 'AI category is Training crawlers', 'Page path is /docs', 'AI source is chatgpt.com']);
    });

    it('re-requests the report exactly once per agent row click', async () => {
        create();
        flushActivity(emptyAIActivityReport({ top_agents: [aiActivityStat('GPTBot', 10, 40)] }));

        await clickRow('ai_bot', 'GPTBot');

        expect(instance().agentName()).toBe('GPTBot');
        expect(flushActivity()).toEqual([['ai_bot:GPTBot']]);
    });

    it('re-requests the report exactly once per path row click', async () => {
        create();
        flushActivity(emptyAIActivityReport({ top_paths: [aiActivityStat('/docs', 2, 8)] }));

        await clickRow('path', '/docs', 'paths');

        expect(instance().pathName()).toBe('/docs');
        expect(
            instance()
                .filterChips()
                .map((chip) => chip.key)
        ).toEqual(['path:/docs']);
        expect(flushActivity()).toEqual([['path:/docs']]);
    });

    it('toggles the same row off again and clears every chip at once', async () => {
        create();
        flushActivity();

        await clickRow('ai_bot', 'GPTBot');
        flushActivity();
        expect(instance().filterChips().length).toBe(1);

        await clickRow('ai_bot', 'GPTBot');
        flushActivity();
        expect(instance().filterChips()).toEqual([]);

        await clickRow('ai_source', 'chatgpt.com', 'sources');
        flushActivity();
        await clickRow('path', '/docs', 'paths');
        flushActivity();
        expect(instance().filterChips().length).toBe(2);

        await instance().clearAllFilters();
        fixture.detectChanges();
        flushActivity();
        expect(instance().filterChips()).toEqual([]);
        expect(instance().agentName()).toBeNull();
        expect(instance().pathName()).toBeNull();
    });

    it('pitches log ingest and asks for no ai-fetch data when the site never forwarded logs', () => {
        create();
        flushActivity(emptyAIActivityReport({ ai_requests: 12, fetch_count: 0 }));
        answerSetupState(false);

        expect(instance().showEnrichCallout()).toBe(true);
        const callout = fixture.nativeElement.querySelector('[data-testid="ai-agents-enrich-callout"]');
        expect(callout).not.toBeNull();
        expect(callout.textContent).toContain(en.aiAgents.enrich.title);
        expect(callout.textContent).not.toContain(en.aiAgents.enrich.description);
        expect(callout.querySelector('[data-testid="setup-callout-copy-agent-prompt"]')).not.toBeNull();
        expect(callout.querySelector('a').getAttribute('href')).toBe(DOCS_URL);
        expect(instance().showHealthStrip()).toBe(false);
        expect(instance().showFetchTools()).toBe(false);
        httpMock.expectNone(CORRELATION_URL);
    });

    it('copies the absolute AI fetch endpoint for each selected site', () => {
        selectSite(null);
        create();
        for (const siteId of ['site-1', 'site-2']) {
            selectSite(siteId);
            fixture.detectChanges();
            httpMock.expectOne((request) => request.url === `/api/sites/${siteId}/ai-activity`).flush(emptyAIActivityReport());
            fixture.detectChanges();
            flushSetupState(httpMock, siteId, { has_ai_fetches: false }, fixture);

            const copy = fixture.debugElement.query(By.css('[data-testid="setup-callout-copy-agent-prompt"]')).injector.get(CopyControl);
            expect(copy.value()).toContain(`${window.location.origin}/api/sites/${siteId}/ingest/ai-fetch`);
        }
    });

    it('keeps the pitch out of the page while the setup lookup is still pending', () => {
        create();
        flushActivity(emptyAIActivityReport({ fetch_count: 0 }));

        expect(instance().showEnrichCallout()).toBe(false);
        expect(fixture.nativeElement.querySelector('[data-testid="ai-agents-enrich-callout"]')).toBeNull();
    });

    it('renders normally without the pitch when fetches exist outside the selected range', () => {
        create();
        flushActivity(emptyAIActivityReport({ ai_requests: 12, fetch_count: 0 }));
        answerSetupState(true);

        expect(instance().showEnrichCallout()).toBe(false);
        expect(fixture.nativeElement.querySelector('[data-testid="ai-agents-enrich-callout"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).not.toBeNull();
        const guide = fixture.nativeElement.querySelector('[data-testid="ai-visibility-fetch-depth"]');
        expect(guide.querySelector('a').getAttribute('href')).toBe(DOCS_URL);
        expect(guide.querySelector('app-copy-control')).toBeNull();
        expect(guide.textContent).toContain(en.common.empty.noDataDescription);
        // Nothing to correlate in this range, so the fetch-only endpoints stay untouched.
        httpMock.expectNone(CORRELATION_URL);
    });

    it('splits the fetch-depth scalars into volume, correlation and delivery health strips', () => {
        create();
        flushActivity(
            emptyAIActivityReport({
                fetch_count: 12500,
                paths_crawled: 14,
                unique_agents: 3,
                error_rate_4xx: 2.5,
                error_rate_5xx: 0.5,
                median_response_ms: 842,
                total_bytes: 1024
            })
        );
        answerSetupState(true);
        flushCorrelation(emptyAIFetchCorrelation({ summary: { total_fetches: 12500, fetched_paths: 14, correlated_paths: 5, ai_referred_visits: 9, uncorrelated_fetches: 40 } }));

        expect(instance().showHealthStrip()).toBe(true);
        // Fetch volume, visit matches and delivery health — three
        // strips a reader can compare within. No merged number (paths_crawled,
        // unique_agents) sneaks in under the log-ingest heading.
        expect(instance().fetchDepthGroups()).toEqual([
            {
                id: 'volume',
                label: 'Fetch volume',
                isLoading: false,
                stats: [
                    { label: 'Total fetches', value: '12,500' },
                    { label: 'Bytes served', value: '1 KB' }
                ]
            },
            {
                id: 'correlation',
                label: 'Fetches and AI referrals',
                isLoading: false,
                stats: [
                    { label: 'Matched paths', value: '5' },
                    { label: 'Matched visits', value: '9' },
                    { label: 'Unmatched fetches', value: '40' }
                ]
            },
            {
                id: 'health',
                label: 'Delivery health',
                isLoading: false,
                stats: [
                    { label: '4xx rate', value: '2.5%' },
                    { label: '5xx rate', value: '0.5%' },
                    { label: 'Median response', value: '842 ms' }
                ]
            }
        ]);
        const strip = fixture.nativeElement.querySelector('[data-testid="ai-visibility-fetch-depth-strips"]');
        // The duplicated KPI row above the strips is gone for good.
        expect(fixture.nativeElement.querySelector('[data-testid="ai-visibility-headline-kpis"]')).toBeNull();
        expect(strip.textContent).not.toContain('Unique paths');
        expect(strip.textContent).not.toContain('14');
        // Three labelled strips, eight tiles, one card — and the export tools ride
        // in that card's header.
        expect([...strip.querySelectorAll('h3')].map((heading: HTMLElement) => heading.textContent?.trim())).toEqual(['Fetch volume', 'Fetches and AI referrals', 'Delivery health']);
        expect(strip.querySelectorAll('.stat-groups__tile').length).toBe(8);
        const card = fixture.nativeElement.querySelector('[data-testid="ai-visibility-fetch-depth"]');
        expect(card.querySelector('app-export-split-button')).not.toBeNull();
        expect(card.querySelector('a').getAttribute('href')).toBe(DOCS_URL);
    });

    it('skeletons only the correlation strip while its own request is in flight', () => {
        create();
        flushActivity(emptyAIActivityReport({ fetch_count: 120, error_rate_4xx: 1 }));
        answerSetupState(true);

        // The activity report has landed, the correlation request has not.
        expect(
            instance()
                .fetchDepthGroups()
                .map((group) => group.isLoading)
        ).toEqual([false, true, false]);
        expect(fixture.nativeElement.querySelectorAll('[data-testid="ai-visibility-stat-group-correlation"] p-skeleton').length).toBe(3);
        expect(fixture.nativeElement.querySelectorAll('[data-testid="ai-visibility-fetch-depth-strips"] p-skeleton').length).toBe(3);

        flushCorrelation();

        expect(
            instance()
                .fetchDepthGroups()
                .every((group) => group.isLoading === false)
        ).toBe(true);
        expect(fixture.nativeElement.querySelectorAll('[data-testid="ai-visibility-fetch-depth-strips"] p-skeleton').length).toBe(0);
    });

    it('only marks zero AI referrals for a measured path and clears stale prompt filters across sites', () => {
        create();
        flushActivity(emptyAIActivityReport({ fetch_count: 10 }));
        answerSetupState(true);
        const prompt = { captured_at: BUCKET, location_code: 2840, language_code: 'en', source_title: 'Guide', ai_search_volume: 650 };
        const google = { ...prompt, question: 'Which guide?', platform: 'google', cited_url: 'https://example.com/guide' };
        const chat = { ...prompt, question: 'What price?', platform: 'chat_gpt', cited_url: 'https://example.com/pricing' };
        const list = () => fixture.nativeElement.querySelector('[data-testid="ai-agents-cited-prompts"]') as HTMLElement;
        const first = httpMock.expectOne((req) => req.url.endsWith('/dataforseo/prompts'));
        expect(first.request.params.get('limit')).toBe('20');
        first.flush({ prompts: [google, chat] });
        fixture.detectChanges();
        expect(list().textContent).not.toContain(en.integration.dataforseo.prompts.zeroReferrals);
        flushCorrelation(emptyAIFetchCorrelation({ opportunity_pages: [{ path: '/guide', fetch_count: 10, ai_referred_visits: 0, error_requests: 0, error_rate_pct: 0 }] }));
        const rows = list().querySelectorAll('li');
        expect(rows[0].textContent).toContain(en.integration.dataforseo.prompts.zeroReferrals);
        expect(rows[1].textContent).not.toContain(en.integration.dataforseo.prompts.zeroReferrals);
        const card = fixture.nativeElement.querySelector('[data-testid="ai-agents-dataforseo-citations"]') as HTMLElement;
        card.querySelectorAll<HTMLButtonElement>('[role="group"] button')[1].click();
        fixture.detectChanges();
        expect(list().textContent).not.toContain(chat.question);
        selectSite('site-2');
        fixture.detectChanges();
        expect(list()).toBeNull();
        httpMock.expectOne((req) => req.url === '/api/sites/site-2/ai-activity').flush(emptyAIActivityReport());
        flushSetupState(httpMock, 'site-2', { has_ai_fetches: false }, fixture);
        httpMock.expectOne((req) => req.url.endsWith('/dataforseo/prompts')).flush({ prompts: [chat] });
        fixture.detectChanges();
        expect(list().textContent).toContain(chat.question);
    });

    it('requires a new paid review after a site switch and ignores the earlier response', () => {
        vi.spyOn(TestBed.inject(AccessService), 'canAdministerActiveTeam').mockReturnValue(true);
        TestBed.inject(TeamService).activeTeamId.set('team-1');
        const service = TestBed.inject(DataForSEOService);
        const status = vi.spyOn(service, 'getStatus').mockReturnValue(of({ team_id: 'team-1', revision: 'rev', available: true, connected: true, last_checked_at: BUCKET }));
        vi.spyOn(service, 'loadMarkets').mockReturnValue(of([{ location_code: 2840, location_name: 'United States', language_code: 'en', platforms: ['google'] }]));
        const response = new Subject<DataForSEOCitations>();
        const paid = vi.spyOn(service, 'checkCitations').mockReturnValue(response);
        const drawer = () => fixture.nativeElement.querySelector('[data-testid="ai-agents-check-drawer"]') as HTMLElement;
        const open = () => {
            fixture.nativeElement.querySelector('[data-testid="ai-agents-update-check"]').click();
            fixture.detectChanges();
            return Array.from(drawer().querySelectorAll('button')).find((button) => button.textContent.includes(en.integration.dataforseo.citations.confirm))!;
        };
        create();
        flushActivity();
        answerSetupState(false);
        open().click();
        fixture.detectChanges();
        expect(paid).toHaveBeenCalledTimes(1);
        expect(paid.mock.calls[0][1].id).toBe('site-1');
        selectSite('site-2');
        fixture.detectChanges();
        expect(drawer()).toBeNull();
        httpMock.expectOne((req) => req.url === '/api/sites/site-2/ai-activity').flush(emptyAIActivityReport());
        flushSetupState(httpMock, 'site-2', { has_ai_fetches: false }, fixture);
        expect(open().disabled).toBe(false);
        expect(status).toHaveBeenCalledTimes(2);
        response.next({ no_data: false, mentions: 2, ai_search_volume: 40, cost_usd: 0.101 });
        fixture.detectChanges();
        expect(drawer().querySelector('[role="status"]')).toBeNull();
        expect(paid).toHaveBeenCalledTimes(1);
    });

    it('loads the correlation report once logs contribute and merges it into the one grid', () => {
        create();
        flushActivity(emptyAIActivityReport({ fetch_count: 120, unique_agents: 3, error_rate_4xx: 1, error_rate_5xx: 1 }));
        answerSetupState(true);

        const requests = matching(CORRELATION_URL);
        expect(requests.length).toBe(1);
        // The guidance describes the endpoint's default 30-day window.
        expect(requests[0].request.params.has('window_days')).toBe(false);
        requests[0].flush(
            emptyAIFetchCorrelation({
                summary: { total_fetches: 120, fetched_paths: 14, correlated_paths: 5, ai_referred_visits: 9, uncorrelated_fetches: 40 },
                citation_yield: [{ path: '/docs', assistant_name: 'GPTBot', fetch_count: 40, ai_referred_visits: 6, citation_yield_pct: 15 }],
                citation_paths: [{ path: '/docs', fetch_count: 40, ai_referred_visits: 6 }],
                opportunity_pages: [{ path: '/pricing', fetch_count: 30, ai_referred_visits: 0, error_requests: 2, error_rate_pct: 6.6 }],
                failure_hotspots: [{ assistant_name: 'ClaudeBot', path_prefix: '/api', total_requests: 12, error_requests: 4, error_rate_pct: 33.3 }]
            })
        );
        fixture.detectChanges();

        expect(instance().showFetchTools()).toBe(true);
        const correlation = instance()
            .cardGroups()
            .find((group) => group.id === 'correlation');
        expect(correlation?.label).toBe('Correlation breakdowns');
        expect(correlation?.cards.map((card) => card.title)).toEqual(['AI referral visits by path', 'Opportunity pages', 'Failure hotspots']);
        // Share-of-total is meaningless for correlation rows, so the column is off.
        expect(correlation?.cards.map((card) => card.showShare)).toEqual([false, false, false]);
        // Correlation and activity share the primary grid.
        expect(fixture.nativeElement.querySelectorAll('app-metric-card-group').length).toBe(1);
        const headings = [...fixture.nativeElement.querySelectorAll('h2, h3')].map((heading: HTMLElement) => heading.textContent?.trim());
        expect(headings.filter((heading) => heading === 'Fetch-to-visit correlation').length).toBe(0);
        expect(headings).toContain('Crawler fetch depth');
        expect(headings).toContain('Correlation breakdowns');
        for (const testId of ['ai-visibility-fetch-depth', 'ai-visibility-fetch-depth-strips', 'metric-card-group-correlation']) {
            expect(fixture.nativeElement.querySelector(`[data-testid="${testId}"]`)).not.toBeNull();
        }
        for (const gone of ['ai-visibility-correlation-shot', 'ai-visibility-correlation-kpis', 'ai-visibility-correlation-summary']) {
            expect(fixture.nativeElement.querySelector(`[data-testid="${gone}"]`)).toBeNull();
        }
    });

    it('explains same-path matches and distinguishes per-path visits from distinct sessions across paths', async () => {
        create();
        flushActivity(emptyAIActivityReport({ fetch_count: 4, referral_visits: 8 }));
        answerSetupState(true);
        // One session matched both paths. The overall total is four even
        // though the per-path counts sum to five.
        flushCorrelation(
            emptyAIFetchCorrelation({
                summary: { total_fetches: 4, fetched_paths: 3, correlated_paths: 2, ai_referred_visits: 4, uncorrelated_fetches: 1 },
                citation_paths: [
                    { path: '/guide', fetch_count: 2, ai_referred_visits: 3 },
                    { path: '/docs', fetch_count: 1, ai_referred_visits: 2 },
                    { path: '/other', fetch_count: 1, ai_referred_visits: 0 }
                ]
            })
        );
        flushSupportingRequests();
        await fixture.whenStable();

        const page: HTMLElement = fixture.nativeElement;
        const card = page.querySelector('[data-testid="metric-card-group-correlation"]')!;
        const summary = page.querySelector('[data-testid="ai-visibility-stat-group-correlation"]')!;
        const guidance = page.querySelector('[data-testid="ai-visibility-fetch-depth"]')!;
        const values = (parent: Element, selector: string) => Array.from(parent.querySelectorAll(selector), (node) => node.textContent?.trim());
        expect(card.querySelector('[role="tab"]')?.textContent?.trim()).toBe('AI referral visits by path');
        expect(values(card, '.metric-list__label')).toEqual(['/guide', '/docs', '/other']);
        expect(values(card, '.metric-list__value')).toEqual(['3', '2', '0']);
        expect(card.querySelector('.metric-list__share')).toBeNull();
        expect(values(summary, 'dt')).toEqual(['Matched paths', 'Matched visits', 'Unmatched fetches']);
        expect(values(summary, 'dd')).toEqual(['2', '4', '1']);
        const definition = guidance.querySelector('details')!;
        expect(definition.open).toBe(false);
        definition.querySelector('summary')!.click();
        expect(definition.open).toBe(true);
        expect(definition.textContent).toContain('Within the selected range');
        expect(guidance.textContent).toContain('first AI-referred visit to the same path occurs at fetch time or up to 30 days later');
        expect(guidance.textContent).toContain('Any known AI referrer can match');
        expect(guidance.textContent).toContain('once per path and once overall');

        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(card.querySelector('[role="tab"]')?.textContent?.trim()).toBe('KI-Verweisbesuche je Pfad');
        expect(summary.textContent).toContain('Passende Besuche');
        expect(guidance.textContent).toContain(de.aiAgents.fetchDepth.note);
        expect(values(card, '.metric-list__value')).toEqual(['3', '2', '0']);
        httpMock.expectNone((request) => request.url === CORRELATION_URL);
    });

    it('takes the per-path visit counts from the server and names hotspots by agent and prefix', () => {
        create();
        flushActivity(emptyAIActivityReport({ fetch_count: 120 }));
        answerSetupState(true);
        flushCorrelation(
            emptyAIFetchCorrelation({
                // Per-pair rows are session-overlapping and capped by yield before
                // aggregation: summing them here would report 5 and 5 visits.
                citation_yield: [
                    { path: '/docs/configuration', assistant_name: 'GPTBot', fetch_count: 40, ai_referred_visits: 3, citation_yield_pct: 7.5 },
                    { path: '/docs/configuration', assistant_name: 'ClaudeBot', fetch_count: 10, ai_referred_visits: 2, citation_yield_pct: 20 },
                    { path: '/', assistant_name: 'GPTBot', fetch_count: 20, ai_referred_visits: 4, citation_yield_pct: 20 },
                    { path: '/', assistant_name: 'PerplexityBot', fetch_count: 5, ai_referred_visits: 1, citation_yield_pct: 20 }
                ],
                citation_paths: [
                    { path: '/', fetch_count: 25, ai_referred_visits: 4 },
                    { path: '/docs/configuration', fetch_count: 50, ai_referred_visits: 3 }
                ],
                opportunity_pages: [{ path: '/pricing', fetch_count: 30, ai_referred_visits: 0, error_requests: 2, error_rate_pct: 6.6 }],
                failure_hotspots: [
                    { assistant_name: 'ClaudeBot', path_prefix: '/api', total_requests: 12, error_requests: 4, error_rate_pct: 33.3 },
                    { assistant_name: 'ClaudeBot', path_prefix: '/docs', total_requests: 8, error_requests: 2, error_rate_pct: 25 }
                ]
            })
        );

        const cards =
            instance()
                .cardGroups()
                .find((group) => group.id === 'correlation')?.cards ?? [];
        // The distinct per-path counts and their server ranking pass through untouched.
        expect(cards[0].data).toEqual([
            { name: '/', value: 4 },
            { name: '/docs/configuration', value: 3 }
        ]);
        expect(cards[1].data).toEqual([{ name: '/pricing', value: 30 }]);
        // Hotspot rows are per agent and prefix, so the label says both.
        expect(cards[2].data).toEqual([
            { name: 'ClaudeBot · /api', value: 4 },
            { name: 'ClaudeBot · /docs', value: 2 }
        ]);
    });

    it('forwards the agent and path chips to the correlation request and the export url', async () => {
        create();
        flushActivity(emptyAIActivityReport({ fetch_count: 120 }));
        answerSetupState(true);
        flushCorrelation();

        await clickRow('ai_bot', 'GPTBot');
        flushActivity(emptyAIActivityReport({ fetch_count: 120 }));
        await clickRow('path', '/docs', 'paths');
        flushActivity(emptyAIActivityReport({ fetch_count: 120 }));

        const requests = matching(CORRELATION_URL);
        expect(requests.length).toBeGreaterThan(0);
        const last = requests[requests.length - 1].request;
        expect(last.params.get('assistant_name')).toBe('GPTBot');
        expect(last.params.get('path')).toBe('/docs');
        // Superseded correlation requests are cancelled, so only the live one answers.
        expect(requests.slice(0, -1).every((request) => request.cancelled)).toBe(true);
        requests[requests.length - 1].flush(emptyAIFetchCorrelation());
        fixture.detectChanges();

        const exportUrl = instance().exportUrl();
        expect(exportUrl).toContain('/api/sites/site-1/ai-fetch/export?');
        expect(exportUrl).toContain('assistant_name=GPTBot');
        expect(exportUrl).toContain('path=%2Fdocs');
        expect(fixture.nativeElement.querySelector('app-export-split-button')).not.toBeNull();
    });

    it('serves merged fetch counts in share mode without correlation or export', () => {
        TestBed.inject(ShareService).setToken('share-token');

        create();
        flushActivity(
            emptyAIActivityReport({
                ai_requests: 52,
                tracked_hits: 12,
                referral_visits: 3,
                fetch_count: 40,
                paths_crawled: 14,
                total_bytes: 1024,
                top_agents: [aiActivityStat('GPTBot', 12, 40)],
                series: [{ time: BUCKET, ai_requests: 52, tracked_hits: 12, fetch_count: 40, referral_visits: 3 }]
            })
        );

        expect(instance().kpiCards()[2].value).toBe(52);
        expect(metricButtons()).toHaveLength(3);
        expect(
            instance()
                .chartConfig()
                .map(({ key }) => key)
        ).toEqual(['referral_visits', 'tracked_hits', 'fetch_count']);
        expect(instance().showHealthStrip()).toBe(true);
        expect(instance().showFetchTools()).toBe(false);
        expect(instance().showEnrichCallout()).toBe(false);
        expect(fixture.nativeElement.querySelector('app-export-split-button')).toBeNull();
        // No correlation endpoint behind a share token, so the card keeps the two
        // fetch-only strips and the breakdown grid grows no correlation card.
        expect(
            instance()
                .fetchDepthGroups()
                .map((group) => group.id)
        ).toEqual(['volume', 'health']);
        expect(
            instance()
                .fetchDepthGroups()
                .flatMap((group) => group.stats.map((stat) => stat.label))
        ).toEqual(['Total fetches', 'Bytes served', '4xx rate', '5xx rate', 'Median response']);
        expect(fixture.nativeElement.querySelector('[data-testid="ai-visibility-stat-group-correlation"]')).toBeNull();
        expect(
            instance()
                .cardGroups()
                .find((group) => group.id === 'correlation')?.cards
        ).toEqual([]);
        expect(fixture.nativeElement.querySelector('[data-testid="metric-card-group-correlation"]')).toBeNull();
        // The footnote explains tiles this strip does not have.
        expect(fixture.nativeElement.querySelector('[data-testid="ai-visibility-fetch-depth"]').textContent).not.toContain(en.aiAgents.fetchDepth.note);
        httpMock.expectNone(SETUP_STATE_URL);
        httpMock.expectNone(CORRELATION_URL);
    });

    it('reloads the report in the background from one realtime registration', async () => {
        vi.useFakeTimers();
        try {
            create();
            flushActivity();
            answerSetupState(false);

            realtimeEvents.next({
                type: 'analytics.changed',
                site_id: 'site-1',
                kinds: ['hits'],
                changed_at: BUCKET,
                bucket_start: BUCKET,
                counts: { hits: 4 }
            });
            await vi.advanceTimersByTimeAsync(800);
            expect(matching(ACTIVITY_URL).length).toBe(1);

            realtimeEvents.next({
                type: 'analytics.changed',
                site_id: 'site-1',
                kinds: ['ai_fetch'],
                changed_at: BUCKET,
                bucket_start: BUCKET,
                counts: { ai_fetch: 2 }
            });
            await vi.advanceTimersByTimeAsync(800);
            expect(matching(ACTIVITY_URL).length).toBe(1);
        } finally {
            vi.useRealTimers();
        }
    });

    it('drops an in-flight correlation request when the fetch-only zone disappears', async () => {
        vi.useFakeTimers();
        try {
            create();
            flushActivity(emptyAIActivityReport({ fetch_count: 120 }));
            answerSetupState(true);
            flushCorrelation(emptyAIFetchCorrelation({ summary: { total_fetches: 120, fetched_paths: 4, correlated_paths: 2, ai_referred_visits: 3, uncorrelated_fetches: 1 } }));
            expect(instance().correlation()).not.toBeNull();

            metricButtons()[0].click();
            fixture.detectChanges();
            metricButtons()[1].click();
            fixture.detectChanges();
            expect(
                instance()
                    .chartConfig()
                    .map(({ key }) => key)
            ).toEqual(['fetch_count']);

            // A realtime refresh reissues both requests; the correlation one is left open.
            realtimeEvents.next({ type: 'analytics.changed', site_id: 'site-1', kinds: ['ai_fetch'], changed_at: BUCKET, bucket_start: BUCKET, counts: { ai_fetch: 2 } });
            await vi.advanceTimersByTimeAsync(800);
            const pending = matching(CORRELATION_URL);
            expect(pending.length).toBe(1);

            // The refreshed range has no fetches left, so the fetch-only zone goes
            // away while that correlation request is still in flight.
            flushActivity(emptyAIActivityReport({ fetch_count: 0 }));

            expect(instance().showFetchTools()).toBe(false);
            expect(pending[0].cancelled).toBe(true);
            expect(
                instance()
                    .chartConfig()
                    .map(({ key }) => key)
            ).toEqual(['referral_visits', 'tracked_hits']);
            expect(instance().correlation()).toBeNull();
        } finally {
            vi.useRealTimers();
        }
    });

    it('applies only the last of two rapid filter clicks', async () => {
        create();
        flushActivity();

        await clickRow('ai_bot', 'GPTBot');
        const stale = matching(ACTIVITY_URL);
        expect(stale.length).toBe(1);

        await clickRow('ai_bot', 'ClaudeBot');
        expect(stale[0].cancelled).toBe(true);

        const fresh = matching(ACTIVITY_URL);
        expect(fresh.length).toBe(1);
        expect(fresh[0].request.params.getAll('filter')).toEqual(['ai_bot:ClaudeBot']);
        fresh[0].flush(emptyAIActivityReport({ ai_requests: 222 }));
        fixture.detectChanges();

        expect(instance().kpiCards()[2].value).toBe(222);
        expect(instance().kpiCards()[1].description).toBe(TestBed.inject(TranslocoService).translate('aiAgents.views.pageviewScope'));
        expect(instance().agentName()).toBe('ClaudeBot');
    });

    it('shows the no-site placeholder and issues no requests at all', () => {
        selectSite(null);

        create();

        expect(fixture.nativeElement.querySelector('app-no-site-selected')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).toBeNull();
        expect(httpMock.match(() => true).length).toBe(0);
    });
});
