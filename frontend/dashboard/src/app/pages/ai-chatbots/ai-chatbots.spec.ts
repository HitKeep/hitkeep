import { ComponentFixture, TestBed } from '@angular/core/testing';
import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal, WritableSignal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { EMPTY, Observable, of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';

import { previousPeriod } from '@core/analytics/comparison-period';
import { SeriesChart } from '@features/analytics/components/series-chart';
import { AnalyticsService } from '@core/services/analytics.service';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { SiteService } from '@features/sites/services/site.service';
import type { EventSeriesPoint } from '@models/analytics.types';
import { AIChatbots } from '@pages/ai-chatbots/ai-chatbots';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
import type { SiteSetupState } from '@services/setup-state.service';
import { flushAnnotations } from '@testing/annotations';
import { flushSetupState } from '@testing/setup-state';

const CHAT_STARTED_EVENT = 'assistant.chat_started';
const SETUP_STATE_URL = '/api/sites/site-1/setup-state';

interface ChatbotSite {
    id: string;
    user_id: string;
    domain: string;
    created_at: string;
}

interface ChatbotInternals {
    topIntents: { set: (value: { name: string; value: number }[]) => void };
    topProviders: { set: (value: { name: string; value: number }[]) => void };
    topSurfaces: { set: (value: { name: string; value: number }[]) => void };
    audience: { set: (value: unknown) => void };
    metricCardTabs: () => { id: string; cards: { id: string; title: string; data: { name: string; value: number }[] }[] }[];
    refreshData: (mode?: 'blocking' | 'background') => void;
    isLoadingSeries: () => boolean;
    needsSetup: () => boolean;
}

describe('AIChatbots', () => {
    let component: AIChatbots;
    let fixture: ComponentFixture<AIChatbots>;
    let activeSite: WritableSignal<ChatbotSite | null>;
    let httpMock: HttpTestingController;
    let rangeFrom: string;
    let plan: {
        /** In-range `assistant.chat_started` series. */
        started: EventSeriesPoint[];
        /** While set, every in-range request stays pending so loading flags stay observable. */
        pending: Subject<EventSeriesPoint[]> | null;
        previousUnavailable?: boolean;
    };

    const inRange = <T>(value: T): Observable<T> => (plan.pending ? (plan.pending.asObservable() as unknown as Observable<T>) : of(value));

    const analyticsServiceStub = {
        getEventTimeseries: vi.fn((_siteId: string, from: string, _to: string, eventName: string) => {
            if (plan.previousUnavailable && from !== rangeFrom) return throwError(() => new Error('comparison'));
            return inRange(from === rangeFrom && eventName === CHAT_STARTED_EVENT ? plan.started : []);
        }),
        getEventPropertyBreakdown: vi.fn(() => inRange<{ name: string; value: number }[]>([])),
        getEventAudience: vi.fn(() => inRange(null))
    };

    const instance = () => component as AIChatbots & ChatbotInternals;
    const inRangeCalls = () => analyticsServiceStub.getEventTimeseries.mock.calls as unknown as string[][];
    const comparisonCalls = () => inRangeCalls().filter((call) => call[1] !== rangeFrom);
    const answerSetupState = (overrides: Partial<SiteSetupState> = {}) => flushSetupState(httpMock, 'site-1', overrides, fixture);

    const create = (siteId: string | null = 'site-1'): void => {
        activeSite.set(siteId ? { id: siteId, user_id: 'user-1', domain: 'assistant.test', created_at: '2026-05-01T00:00:00Z' } : null);
        fixture = TestBed.createComponent(AIChatbots);
        component = fixture.componentInstance;
        fixture.detectChanges();
    };

    beforeEach(async () => {
        localStorage.clear();
        analyticsServiceStub.getEventTimeseries.mockClear();
        analyticsServiceStub.getEventPropertyBreakdown.mockClear();
        analyticsServiceStub.getEventAudience.mockClear();
        plan = {
            started: [],
            pending: null
        };

        await TestBed.configureTestingModule({
            imports: [
                AIChatbots,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            comparison: { vsLabel: 'vs.' },
                            aiChatbots: {
                                title: 'AI Chatbots',
                                chart: { title: 'Chatbot activity', unavailable: 'Chatbot activity unavailable.' },
                                docsAction: 'Instrumentation guide',
                                setup: {
                                    title: 'Instrument your chatbot',
                                    description: 'Send assistant.* custom events from your chatbot to fill this page.',
                                    docsAction: 'Read the instrumentation guide'
                                },
                                filters: {
                                    provider: 'Provider',
                                    botId: 'Bot ID',
                                    surface: 'Surface',
                                    model: 'Model'
                                },
                                kpis: {
                                    conversations: 'Conversations',
                                    prompts: 'Prompts',
                                    responses: 'Responses',
                                    assistedConversions: 'Assisted conversions',
                                    handoffRate: 'Handoff rate',
                                    citationCtr: 'Citation CTR'
                                },
                                breakdowns: {
                                    coverage: 'Each session counts once per value. Imported totals are excluded.',
                                    unavailable: 'Breakdowns unavailable.',
                                    intents: 'Intents',
                                    providers: 'Chatbot providers',
                                    surfaces: 'Surfaces'
                                }
                            },
                            common: {
                                actions: { retry: 'Retry' },
                                report: { comparisonUnavailable: 'Comparison unavailable.', retained: 'Showing data for {{period}}.' },
                                metricGroups: {
                                    content: 'Content',
                                    acquisition: 'Acquisition',
                                    audience: 'Audience',
                                    location: 'Location',
                                    network: 'Network'
                                },
                                metrics: {
                                    topPages: 'Top pages',
                                    topSources: 'Top sources',
                                    devices: 'Devices',
                                    countries: 'Countries',
                                    cities: 'Cities',
                                    providers: 'Network providers',
                                    asns: 'ASNs'
                                },
                                filters: {
                                    page: 'Page: {{value}}',
                                    source: 'Source: {{value}}',
                                    device: 'Device: {{value}}',
                                    country: 'Country: {{value}}',
                                    city: 'City: {{value}}',
                                    provider: 'Provider: {{value}}',
                                    asn: 'ASN: {{value}}'
                                }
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
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([]),
                {
                    provide: SiteService,
                    useValue: {
                        activeSite: signal<ChatbotSite | null>(null),
                        isLoading: signal(false)
                    }
                },
                { provide: AnalyticsService, useValue: analyticsServiceStub },
                {
                    provide: TakeoutDownloadService,
                    useValue: {
                        downloadFromUrl: vi.fn(() => of(undefined))
                    }
                },
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US'
                    }
                })
            ]
        }).compileComponents();

        activeSite = TestBed.inject(SiteService).activeSite as unknown as WritableSignal<ChatbotSite | null>;
        httpMock = TestBed.inject(HttpTestingController);
        rangeFrom = TestBed.inject(ReportRangePreferencesService).currentDateRange()!.from;
    });

    afterEach(() => {
        // Drain the shared setup-state and chart-notes lookups for the tests that do not assert on them.
        flushSetupState(httpMock, 'site-1');
        flushAnnotations(httpMock);
        httpMock.verify();
    });

    it('keeps the current chart when a breakdown fails and retries without replacing it', () => {
        plan.started = [{ time: rangeFrom, count: 4 }];
        const intents = new Subject<{ name: string; value: number }[]>();
        analyticsServiceStub.getEventPropertyBreakdown.mockReturnValueOnce(of([])).mockReturnValueOnce(intents);
        create();

        const chart = fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        expect(chart.ariaLabelKey()).toBe('aiChatbots.chart.title');
        expect(component['isLoadingSeries']()).toBe(false);
        expect(component['totalStarted']()).toBe(4);
        intents.error(new Error('unavailable'));
        fixture.detectChanges();

        const error = fixture.nativeElement.querySelector('[data-testid="chatbots-load-error"]');
        expect(error.textContent).toContain('Breakdowns unavailable.');
        expect(fixture.nativeElement.textContent).not.toContain('Each session counts once per value. Imported totals are excluded.');
        expect(component['totalStarted']()).toBe(4);
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).toBeNull();
        error.querySelector('button').click();
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('[data-testid="chatbots-load-error"]')).toBeNull();
        expect(fixture.debugElement.query(By.directive(SeriesChart)).componentInstance).toBe(chart);
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).not.toBeNull();
        expect(fixture.nativeElement.textContent).toContain('Each session counts once per value. Imported totals are excluded.');
    });

    it('holds new breakdowns until the plotted window matches their dates', () => {
        plan.started = [{ time: rangeFrom, count: 4 }];
        create();
        const original = component['seriesRange']()!;
        const next = { ...original, to: new Date(Date.parse(original.to) + 1000).toISOString() };
        vi.spyOn(TestBed.inject(ReportRangePreferencesService), 'currentDateRange').mockReturnValue(next);
        const pending = new Subject<EventSeriesPoint[]>();
        analyticsServiceStub.getEventTimeseries.mockReturnValueOnce(pending);
        const rows = [{ name: 'pricing', value: 2 }];
        analyticsServiceStub.getEventPropertyBreakdown.mockReturnValueOnce(of([])).mockReturnValueOnce(of(rows));
        const intents = () =>
            instance()
                .metricCardTabs()[0]
                .cards.find((card) => card.id === 'intents')?.data;

        instance().refreshData('background');
        expect(component['seriesRange']()).toEqual(original);
        expect(intents()).toEqual([]);
        pending.next(plan.started);
        pending.complete();
        expect(component['seriesRange']()).toEqual(next);
        expect(intents()).toEqual(rows);
    });

    it('drops only the baseline after a comparison failure', () => {
        plan.started = [{ time: rangeFrom, count: 4 }];
        create();
        expect(component['comparisonRange']()).not.toBeNull();
        plan.previousUnavailable = true;
        plan.started = [{ time: rangeFrom, count: 6 }];
        instance().refreshData();
        fixture.detectChanges();

        expect(component['totalStarted']()).toBe(6);
        expect(component['comparisonRange']()).toBeNull();
        expect(component['kpiCards']()[0].previous).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="chatbots-load-error"]').textContent).toContain('Comparison unavailable.');
        expect(fixture.nativeElement.querySelector('app-series-chart')).not.toBeNull();
    });

    it('clears the previous site and its selector on a failed switch, without suggesting setup', () => {
        plan.started = [{ time: rangeFrom, count: 4 }];
        const oldScope = new Subject<{ name: string; value: number }[]>();
        analyticsServiceStub.getEventPropertyBreakdown.mockReturnValueOnce(oldScope);
        create();
        expect(component['totalStarted']()).toBe(4);
        expect(oldScope.observed).toBe(true);
        analyticsServiceStub.getEventTimeseries.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        activeSite.set({ ...activeSite()!, id: 'site-2' });
        fixture.detectChanges();

        expect(oldScope.observed).toBe(false);
        expect(component['seriesRange']()).toBeNull();
        expect(component['comparisonRange']()).toBeNull();
        expect(fixture.nativeElement.querySelector('app-series-chart')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-comparison-cards')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="chatbots-load-error"]').textContent).toContain('Chatbot activity unavailable.');
        httpMock.expectNone('/api/sites/site-2/setup-state');
    });

    it('does not reuse an unfiltered chart when a chatbot selection fails', () => {
        plan.started = [{ time: rangeFrom, count: 4 }];
        create();
        analyticsServiceStub.getEventTimeseries.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        component['selectedScopeValue'].set('assistant');
        fixture.detectChanges();

        expect(component['seriesRange']()).toBeNull();
        expect(component['comparisonRange']()).toBeNull();
        expect(fixture.nativeElement.querySelector('app-series-chart')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="chatbots-load-error"] button')).not.toBeNull();
        httpMock.expectNone(SETUP_STATE_URL);
    });

    it.each([401, 403, 'session ended'])('clears even a retained snapshot when access is lost (%s)', (status) => {
        plan.started = [{ time: rangeFrom, count: 4 }];
        create();
        const loaded = component['seriesRange']();
        analyticsServiceStub.getEventTimeseries.mockReturnValueOnce(throwError(() => new Error('unavailable')));
        instance().refreshData('background');
        fixture.detectChanges();
        expect(component['seriesRange']()).toEqual(loaded);
        expect(fixture.nativeElement.querySelector('[data-testid="chatbots-load-error"]').textContent).toContain(component['retainedPeriod']());

        analyticsServiceStub.getEventTimeseries.mockReturnValueOnce(typeof status === 'number' ? throwError(() => new HttpErrorResponse({ status })) : EMPTY);
        instance().refreshData('background');
        fixture.detectChanges();
        expect(component['seriesRange']()).toBeNull();
        expect(component['chartSeries']()).toEqual([]);
        expect(fixture.nativeElement.querySelector('app-series-chart')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-comparison-cards')).toBeNull();
        httpMock.expectNone(SETUP_STATE_URL);
    });

    it('keeps chatbot provider cards separate from network provider cards', () => {
        create();

        const chatbots = instance();

        chatbots.topIntents.set([{ name: 'pricing', value: 6 }]);
        chatbots.topProviders.set([{ name: 'OpenAI', value: 5 }]);
        chatbots.topSurfaces.set([{ name: 'docs-assistant', value: 4 }]);
        chatbots.audience.set({
            top_pages: [{ name: '/docs', value: 4 }],
            top_referrers: [{ name: 'https://example.com', value: 3 }],
            top_devices: [{ name: 'Desktop', value: 3 }],
            top_countries: [{ name: 'US', value: 3 }],
            top_cities: [{ name: 'Mountain View', value: 2 }],
            top_providers: [{ name: 'Google LLC', value: 2 }],
            top_asns: [{ name: 'AS15169 Google LLC', value: 2 }]
        });

        const tabs = chatbots.metricCardTabs();
        const contentCards = tabs.find((tab) => tab.id === 'content')?.cards ?? [];
        const locationCards = tabs.find((tab) => tab.id === 'location')?.cards ?? [];
        const chatbotProviderCard = contentCards.find((card) => card.id === 'chatbot-providers');
        const networkProviderCard = locationCards.find((card) => card.id === 'network-providers');

        expect(chatbotProviderCard?.title).toBe('Chatbot providers');
        expect(chatbotProviderCard?.data).toEqual([{ name: 'OpenAI', value: 5 }]);
        expect(networkProviderCard?.title).toBe('Network providers');
        expect(networkProviderCard?.data).toEqual([{ name: 'Google LLC', value: 2 }]);
        expect(locationCards.map((card) => card.id)).toEqual(['countries', 'cities', 'network-providers', 'asns']);
    });

    it('cancels the previous audience request when a route filter changes', async () => {
        const previous = new Subject<null>();
        analyticsServiceStub.getEventAudience.mockReturnValueOnce(previous);
        create();
        expect(previous.observed).toBe(true);
        await component['routeFilters'].set([{ type: 'path', operator: 'contains', value: '/docs' }]);
        fixture.detectChanges();
        expect(previous.observed).toBe(false);
        expect(analyticsServiceStub.getEventAudience.mock.lastCall?.at(-1)).toEqual([{ type: 'path', operator: 'contains', value: '/docs' }]);
    });

    it('should reload the report in blocking mode when the toolbar requests a refresh', () => {
        create();

        const callsBeforeRefresh = inRangeCalls().length;
        const breakdownsBeforeRefresh = analyticsServiceStub.getEventPropertyBreakdown.mock.calls.length;
        const audienceBeforeRefresh = analyticsServiceStub.getEventAudience.mock.calls.length;
        const pending = new Subject<EventSeriesPoint[]>();
        plan.pending = pending;

        fixture.debugElement.query(By.directive(ReportRangeToolbar)).componentInstance.refresh.emit();

        expect(inRangeCalls().length).toBeGreaterThan(callsBeforeRefresh);
        expect(analyticsServiceStub.getEventPropertyBreakdown.mock.calls.length).toBeGreaterThan(breakdownsBeforeRefresh);
        expect(analyticsServiceStub.getEventAudience.mock.calls.length).toBeGreaterThan(audienceBeforeRefresh);
        expect(instance().isLoadingSeries()).toBe(true);

        plan.pending = null;
        pending.next([]);
        pending.complete();

        expect(instance().isLoadingSeries()).toBe(false);
    });

    it('should reload the comparison series when the toolbar requests a refresh', () => {
        create();

        const comparisonCallsBefore = comparisonCalls().length;

        instance().refreshData();

        expect(comparisonCalls().length).toBeGreaterThan(comparisonCallsBefore);
    });

    it('reuses the comparison on a background refresh with identical bounds', () => {
        const range = TestBed.inject(ReportRangePreferencesService);
        vi.spyOn(range, 'currentDateRange').mockReturnValue(range.currentDateRange());
        create();

        const comparisonCallsBefore = comparisonCalls().length;

        instance().refreshData('background');

        expect(comparisonCalls().length).toBe(comparisonCallsBefore);
    });

    it('refreshes both periods when the selected window advances in the background', () => {
        const range = TestBed.inject(ReportRangePreferencesService);
        const initial = range.currentDateRange()!;
        const next = { ...initial, to: new Date(Date.parse(initial.to) + 1000).toISOString() };
        vi.spyOn(range, 'currentDateRange').mockReturnValue(initial);
        create();

        const count = comparisonCalls().length;
        vi.mocked(range.currentDateRange).mockReturnValue(next);
        instance().refreshData('background');

        const comparison = previousPeriod(next.from, next.to, 'today');
        const refreshed = comparisonCalls().slice(count);
        expect(refreshed).toHaveLength(6);
        expect(refreshed.every((call) => call[1] === comparison.from && call[2] === comparison.to)).toBe(true);
    });

    it('should ask for the shared setup state only when the selected range has no conversations', () => {
        create();

        expect(httpMock.expectOne(SETUP_STATE_URL).request.method).toBe('GET');
    });

    it('should skip the setup-state lookup when the selected range already has conversations', () => {
        plan.started = [{ time: '2026-07-25T00:00:00Z', count: 4 }];

        create();

        httpMock.expectNone(SETUP_STATE_URL);
    });

    it('should render a setup callout when the site never sent chatbot events', () => {
        create();
        answerSetupState({ has_chatbot_events: false });

        const callout = fixture.nativeElement.querySelector('[data-testid="ai-chatbots-setup-callout"]');
        expect(callout).not.toBeNull();
        expect(callout.textContent).toContain('Instrument your chatbot');
        expect(callout.querySelector('a[href="https://hitkeep.com/guides/analytics/ai-chatbot-analytics/"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-card')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-report-range-toolbar')).not.toBeNull();
    });

    it('should keep the regular empty states when chatbot events exist outside the selected range', () => {
        create();
        answerSetupState({ has_chatbot_events: true });

        expect(fixture.nativeElement.querySelector('[data-testid="ai-chatbots-setup-callout"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="chatbots-load-error"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-card')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-metric-card-group')).not.toBeNull();
    });

    it('should treat a failed setup-state lookup as an instrumented site', () => {
        create();
        httpMock.expectOne(SETUP_STATE_URL).flush(null, { status: 503, statusText: 'Service Unavailable' });
        fixture.detectChanges();

        expect(instance().needsSetup()).toBe(false);
        expect(fixture.nativeElement.querySelector('[data-testid="ai-chatbots-setup-callout"]')).toBeNull();
    });

    it('should reuse the cached setup state so refreshes do not ask again', () => {
        create();
        answerSetupState({ has_chatbot_events: false });
        instance().refreshData();

        httpMock.expectNone(SETUP_STATE_URL);
    });
});
