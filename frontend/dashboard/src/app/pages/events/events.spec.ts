import { formatCompactComparisonPeriod, previousPeriod } from '@core/analytics/comparison-period';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { signal, WritableSignal } from '@angular/core';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { By } from '@angular/platform-browser';
import { NumberFlowComponent } from 'ng-number-flow';
import { EMPTY, of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';

import { Events } from '@pages/events/events';
import { MetricCardGroup } from '@features/analytics/components/metric-card-group';
import { AnalyticsService } from '@core/services/analytics.service';
import { ShareService } from '@services/share.service';
import { SiteService } from '@features/sites/services/site.service';
import type { EventAudience, MetricStat, Site } from '@models/analytics.types';
import type { SiteSetupState } from '@services/setup-state.service';
import { flushAnnotations } from '@testing/annotations';
import { flushSetupState } from '@testing/setup-state';

interface EventsReport {
    selectedEvent: WritableSignal<string | null>;
    selectedPropertyKey: WritableSignal<string | null>;
    realtimeRefreshKey: WritableSignal<number>;
    eventNames: () => string[];
    propertyKeys: () => string[];
    breakdown: () => MetricStat[];
    audience: () => EventAudience | null;
    isLoadingNames: () => boolean;
    isLoadingKeys: () => boolean;
    isLoadingBreakdown: () => boolean;
    isLoadingAudience: () => boolean;
}

describe('Events', () => {
    let component: Events;
    let fixture: ComponentFixture<Events>;
    let httpMock: HttpTestingController;
    /** Custom event names the site reported for the selected range. */
    let reportedEventNames: string[];
    const site: Site = {
        id: 'site-1',
        user_id: 'user-1',
        domain: 'acme-analytics.io',
        created_at: new Date().toISOString()
    };
    const siteServiceStub = { activeSite: signal<Site | null>(site) };
    const analyticsServiceStub = {
        getEventNames: () => of(reportedEventNames),
        getEventPropertyKeys: () => of(['target_host']),
        getEventPropertyBreakdown: () => of([{ name: 'external.example.com', value: 12 }]),
        getEventTimeseries: () => of([{ time: new Date().toISOString(), count: 12 }]),
        getEventAudience: () =>
            of({
                top_pages: [{ name: '/pricing', value: 8 }],
                top_referrers: [{ name: 'https://google.com', value: 5 }],
                top_devices: [{ name: 'Desktop', value: 7 }],
                top_countries: [{ name: 'US', value: 4 }]
            })
    };

    beforeEach(async () => {
        siteServiceStub.activeSite.set(site);
        reportedEventNames = ['outbound_click', 'newsletter_signup'];
        await TestBed.configureTestingModule({
            imports: [
                Events,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            events: {
                                title: 'Events',
                                docsAction: 'Auto-tracking guide',
                                noSiteDescription: 'Select or create a site to view event analytics.',
                                available: 'Event shortcuts',
                                eventNameLabel: 'Event',
                                eventNamePlaceholder: 'Select an event',
                                propertyKeyLabel: 'Break down by',
                                propertyKeyPlaceholder: 'Select a property',
                                automatic: {
                                    badge: 'Auto'
                                },
                                series: {
                                    title: 'Event activity',
                                    description: 'Event occurrences over the selected period.',
                                    emptyTitle: 'No event data',
                                    emptySelectedTitle: 'No activity for this event',
                                    emptySelectedDescription: 'There are no matching events in the selected period.',
                                    emptyDescription: 'Select an event to view activity over time.'
                                },
                                breakdown: {
                                    title: 'Property breakdown',
                                    coverage: 'Each session counts once per value. Imported totals are excluded.',
                                    selectEventFirst: 'Select an event to view a property breakdown.',
                                    selectPropertyFirst: 'Select a property to view the breakdown.'
                                },
                                kpis: {
                                    totalEvents: 'Total events'
                                },
                                setup: {
                                    title: 'Send your first custom event',
                                    description: 'Track custom events to fill this page.',
                                    docsAction: 'Read the custom events guide'
                                }
                            },
                            comparison: {
                                openMetric: 'Compare {{metric}}',
                                compare: 'Compare',
                                currentPeriod: 'Current period',
                                previousPeriod: 'Previous period',
                                absoluteChange: 'Absolute change',
                                relativeChange: 'Relative change'
                            },
                            dashboard: {
                                filteredBadge: 'Filtered'
                            },
                            common: {
                                loadingSiteData: 'Loading site data',
                                seriesLoadFailed: 'Could not load the chart and totals.',
                                report: { retained: 'Refresh failed. Showing data for {{period}}.' },
                                searchPlaceholder: 'Search...',
                                noSiteSelected: 'No site selected',
                                removeFilterAria: 'Remove filter',
                                actions: {
                                    clearAll: 'Clear all',
                                    retry: 'Retry',
                                    close: 'Close'
                                },
                                metrics: {
                                    topPages: 'Top Pages',
                                    topSources: 'Top Sources',
                                    devices: 'Devices',
                                    countries: 'Countries',
                                    cities: 'Cities',
                                    providers: 'Providers',
                                    asns: 'ASNs'
                                },
                                metricGroups: {
                                    content: 'Content',
                                    acquisition: 'Acquisition',
                                    audience: 'Audience',
                                    location: 'Location',
                                    network: 'Network'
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
                { provide: SiteService, useValue: siteServiceStub },
                { provide: AnalyticsService, useValue: analyticsServiceStub },
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US'
                    }
                })
            ]
        }).compileComponents();

        httpMock = TestBed.inject(HttpTestingController);
        fixture = TestBed.createComponent(Events);
        component = fixture.componentInstance;
        fixture.detectChanges();
        // An open notes request keeps the app unstable, which would stall whenStable().
        flushAnnotations(httpMock);
    });

    afterEach(() => {
        vi.restoreAllMocks();
        // Drain the shared setup-state and chart-notes lookups for the tests that do not assert on them.
        flushSetupState(httpMock, 'site-1');
        flushAnnotations(httpMock);
        httpMock.verify();
    });

    /** Recreates the page for a site that reported no custom events in range. */
    const createWithoutEvents = (): void => {
        reportedEventNames = [];
        fixture = TestBed.createComponent(Events);
        component = fixture.componentInstance;
        fixture.detectChanges();
    };

    const answerSetupState = (overrides: Partial<SiteSetupState> = {}) => flushSetupState(httpMock, 'site-1', overrides, fixture);

    it('renders a setup callout when the site never sent a custom event', () => {
        createWithoutEvents();
        answerSetupState({ has_custom_events: false });

        const callout = fixture.nativeElement.querySelector('[data-testid="events-setup-callout"]');
        expect(callout).not.toBeNull();
        expect(callout.textContent).toContain('Send your first custom event');
        expect(callout.textContent).toContain('Track custom events to fill this page.');
        expect(callout.querySelector('a[href="https://hitkeep.com/guides/tracking/custom-events/"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('#event-name-select')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-report-range-toolbar')).not.toBeNull();
    });

    it('keeps the regular empty states when custom events exist outside the selected range', () => {
        createWithoutEvents();
        answerSetupState({ has_custom_events: true });

        expect(fixture.nativeElement.querySelector('[data-testid="events-setup-callout"]')).toBeNull();
        expect(fixture.nativeElement.textContent).toContain('There are no matching events in the selected period.');
        expect(fixture.nativeElement.querySelector('app-series-chart')).toBeNull();
    });

    it('offers only events observed in the range until a selection opens the report', async () => {
        const page = fixture.nativeElement as HTMLElement;
        expect(page.textContent).not.toContain('No event data');
        expect(page.querySelector('#property-key-select')).toBeNull();
        const choices = Array.from(page.querySelectorAll<HTMLButtonElement>('section[aria-labelledby="available-events"] button'));
        expect(choices.map((b) => b.textContent.trim())).toEqual(['outbound_click', 'newsletter_signup']);
        choices[1].focus();
        choices[1].click();
        await fixture.whenStable();
        expect(page.querySelector('#property-key-select')).toBeTruthy();
        expect(page.querySelector('#available-events')).toBeNull();
        expect(document.activeElement).toBe(page.querySelector('#event-name-select'));
        expect(page.querySelector('#event-name-select')?.textContent).toContain('newsletter_signup');
    });

    it('offers a retry instead of showing zero activity when event discovery fails', () => {
        const names = vi.spyOn(analyticsServiceStub, 'getEventNames').mockReturnValueOnce(throwError(() => new Error('offline')));
        fixture = TestBed.createComponent(Events);
        fixture.detectChanges();
        const retry = fixture.nativeElement.querySelector('[data-testid="event-names-error"] button') as HTMLButtonElement;
        expect(retry).toBeTruthy();
        expect(fixture.nativeElement.querySelector('#available-events')).toBeNull();
        retry.click();
        fixture.detectChanges();
        expect(names).toHaveBeenCalledTimes(2);
        expect(fixture.nativeElement.querySelector('#available-events')).not.toBeNull();
    });

    it('never shows the callout while the setup state is still unknown', () => {
        createWithoutEvents();

        httpMock.expectOne('/api/sites/site-1/setup-state');
        expect(fixture.nativeElement.querySelector('[data-testid="events-setup-callout"]')).toBeNull();
    });

    it('skips the setup-state lookup while the selected range has custom events', () => {
        httpMock.expectNone('/api/sites/site-1/setup-state');
    });

    it('opens and closes the shared comparison for the inline event total', async () => {
        const report = component as unknown as EventsReport;
        report.selectedEvent.set('newsletter_signup');
        await fixture.whenStable();

        const current = component['seriesRange']()!;
        expect(component['comparisonRange']()).toEqual(previousPeriod(current.from, current.to, 'today'));
        const trigger = fixture.nativeElement.querySelector('button[aria-label="Compare Total events · 0.0%"]') as HTMLButtonElement;
        trigger.click();
        await fixture.whenStable();

        expect(fixture.nativeElement.querySelectorAll('app-kpi-comparison-dialog').length).toBe(1);
        const comparison = document.body.querySelector('[data-testid="kpi-comparison"]')!;
        const values = Array.from(comparison.querySelectorAll('dl:first-child dd, :scope > dl dd'), (cell) => cell.textContent?.trim());
        expect(values).toEqual(['12', '12', '0', '0.0%']);

        document.body.querySelector<HTMLButtonElement>('.dialog-shell-footer button')!.click();
        fixture.detectChanges();
        await vi.waitFor(() => expect(document.body.querySelector('[data-testid="kpi-comparison"]')).toBeNull());
        expect(document.activeElement).toBe(trigger);
    });

    it('retries only the failed event series and treats a successful empty response as zero', async () => {
        const timeseries = vi
            .spyOn(analyticsServiceStub, 'getEventTimeseries')
            .mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 503 })))
            .mockReturnValue(of([]));
        const audience = vi.spyOn(analyticsServiceStub, 'getEventAudience');
        const page: HTMLElement = fixture.nativeElement;
        component['selectEvent']('newsletter_signup');
        await fixture.whenStable();
        expect(page.querySelector('[data-testid="series-error"] [role="alert"]')?.textContent).toContain('Could not load the chart and totals.');
        expect(page.querySelector('app-series-chart')).toBeNull();
        expect(page.querySelector('[data-testid="event-total-label"]')).toBeNull();

        timeseries.mockClear();
        page.querySelector<HTMLButtonElement>('[data-testid="series-error"] button')!.click();
        await fixture.whenStable();
        expect(timeseries).toHaveBeenCalledTimes(2);
        expect(audience).toHaveBeenCalledTimes(1);
        expect(page.querySelector('[data-testid="series-error"] [role="alert"]')).toBeNull();
        expect(page.querySelector('app-series-chart')?.textContent).toContain('No activity for this event');
        expect(page.querySelector('[data-testid="event-total-label"]')).not.toBeNull();
        expect(component['totalEventCount']()).toBe(0);
    });

    it('labels a retained period and drops it on a property change even when the new request fails', () => {
        const timeseries = vi.spyOn(analyticsServiceStub, 'getEventTimeseries');
        component['selectEvent']('newsletter_signup');
        component['selectedPropertyKey'].set('target_host');
        TestBed.tick();
        const period = component['seriesRange']()!;
        timeseries.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 503 })));
        component['retrySeries']();
        TestBed.tick();
        expect(component['totalEventCount']()).toBe(12);
        expect(fixture.nativeElement.querySelector('[data-testid="series-error"] [role="alert"]').textContent).toContain(formatCompactComparisonPeriod(period, 'en-US'));

        component['togglePropertyValueFilter']('second.example');
        TestBed.tick();
        expect(component['seriesFailed']()).toBe(true);
        expect(component['seriesRange']()).toBeNull();
        expect(component['eventSeries']()).toEqual([]);
        expect(component['comparisonEventSeries']()).toEqual([]);
    });

    it('keeps the current event when comparison fails and clears on an interrupted login', () => {
        const timeseries = vi
            .spyOn(analyticsServiceStub, 'getEventTimeseries')
            .mockReturnValueOnce(of([{ time: '2026-07-01', count: 9 }]))
            .mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 503 })));
        component['selectEvent']('newsletter_signup');
        TestBed.tick();
        expect(component['totalEventCount']()).toBe(9);
        expect(component['comparisonRange']()).toBeNull();
        expect(component['seriesFailed']()).toBe(false);
        expect(fixture.nativeElement.querySelector('app-series-chart [role="application"]').getAttribute('aria-label')).toContain('Event activity');

        timeseries.mockReturnValueOnce(EMPTY);
        component['retrySeries']();
        TestBed.tick();
        expect(component['seriesFailed']()).toBe(true);
        expect(component['seriesRange']()).toBeNull();
        expect(component['isLoadingEventSeries']()).toBe(false);
    });

    it('marks automatic events in the event dropdown', async () => {
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const options = (component as unknown as { eventOptions: () => { value: string; isAutomatic: boolean; icon: string }[] }).eventOptions();
        const outboundOption = options.find((option) => option.value === 'outbound_click');

        expect(outboundOption?.isAutomatic).toBeTruthy();
        expect(outboundOption?.icon).toBe('pi pi-external-link');
    });

    it('resets the property breakdown and its filter when the event selector changes', async () => {
        await fixture.whenStable();
        const events = fixture.componentInstance;
        const bar = fixture.nativeElement.querySelector('.hk-report-filter-bar') as HTMLElement;
        const select = async (id: string, value: string) => {
            bar.querySelector<HTMLElement>(`#${id}`)!.click();
            await fixture.whenStable();
            document.querySelector<HTMLElement>(`[role="option"][aria-label="${value}"]`)!.click();
            await fixture.whenStable();
        };

        await select('event-name-select', 'outbound_click');
        await select('property-key-select', 'target_host');
        expect(fixture.nativeElement.textContent).toContain('Each session counts once per value. Imported totals are excluded.');
        events['togglePropertyValueFilter']('external.example.com');
        fixture.detectChanges();
        expect(bar.textContent).toContain('target_host: external.example.com');

        await select('event-name-select', 'newsletter_signup');
        expect(fixture.nativeElement.textContent).not.toContain('Each session counts once per value. Imported totals are excluded.');
        expect(events['selectedPropertyKey']()).toBeNull();
        expect(events['selectedPropertyValue']()).toBeNull();
        expect(bar.querySelector('#event-name-select')?.textContent).toContain('newsletter_signup');
        expect(bar.querySelector('#property-key-select')?.textContent).toContain('Select a property');
        expect(bar.textContent).not.toContain('target_host: external.example.com');
    });

    it('keeps automatic events available even without data in the selected range', async () => {
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const optionValues = (component as unknown as { eventOptions: () => { value: string }[] }).eventOptions().map((option) => option.value);

        expect(optionValues).toContain('outbound_click');
        expect(optionValues).toContain('file_download');
        expect(optionValues).toContain('tel_click');
        expect(optionValues).toContain('mailto_click');
        expect(optionValues).toContain('form_submit');
        expect(optionValues).toContain('newsletter_signup');
    });

    it('does not reload event names on event choice or property keys on property choice', () => {
        const names = vi.spyOn(analyticsServiceStub, 'getEventNames');
        const keys = vi.spyOn(analyticsServiceStub, 'getEventPropertyKeys');
        const breakdown = vi.spyOn(analyticsServiceStub, 'getEventPropertyBreakdown');
        const report = component as unknown as EventsReport;

        report.selectedEvent.set('newsletter_signup');
        TestBed.tick();
        expect(names).not.toHaveBeenCalled();
        expect(keys).toHaveBeenCalledTimes(1);

        report.selectedPropertyKey.set('target_host');
        TestBed.tick();
        expect(keys).toHaveBeenCalledTimes(1);
        expect(breakdown).toHaveBeenCalledTimes(1);
    });

    it('keeps the newer site options and panels when the previous site responds last', () => {
        const oldNames = new Subject<string[]>();
        const newNames = new Subject<string[]>();
        const oldKeys = new Subject<string[]>();
        const newKeys = new Subject<string[]>();
        const oldBreakdown = new Subject<MetricStat[]>();
        const newBreakdown = new Subject<MetricStat[]>();
        const oldAudience = new Subject<EventAudience>();
        const newAudience = new Subject<EventAudience>();
        vi.spyOn(analyticsServiceStub, 'getEventNames').mockReturnValueOnce(oldNames).mockReturnValueOnce(newNames);
        vi.spyOn(analyticsServiceStub, 'getEventPropertyKeys').mockReturnValueOnce(oldKeys).mockReturnValueOnce(newKeys);
        vi.spyOn(analyticsServiceStub, 'getEventPropertyBreakdown').mockReturnValueOnce(oldBreakdown).mockReturnValueOnce(newBreakdown);
        vi.spyOn(analyticsServiceStub, 'getEventAudience').mockReturnValueOnce(oldAudience).mockReturnValueOnce(newAudience);

        const report = component as unknown as EventsReport;
        report.selectedEvent.set('newsletter_signup');
        report.selectedPropertyKey.set('target_host');
        report.realtimeRefreshKey.update((key) => key + 1);
        TestBed.tick();
        const oldRequests = [oldNames, oldKeys, oldBreakdown, oldAudience];
        expect(oldRequests.map((request) => request.observed)).toEqual([true, true, true, true]);

        siteServiceStub.activeSite.set({ ...site, id: 'site-2', domain: 'second.example' });
        TestBed.tick();
        const oldSubscriptions = oldRequests.map((request) => request.observed);
        const latestValue = { name: 'second.example', value: 20 };
        const latestAudience = { top_pages: [{ name: '/second', value: 20 }], top_referrers: [], top_devices: [], top_countries: [] };
        newNames.next(['newsletter_signup', 'second_event']);
        newKeys.next(['target_host', 'second_key']);
        newBreakdown.next([latestValue]);
        newAudience.next(latestAudience);
        for (const request of [newNames, newKeys, newBreakdown, newAudience]) request.complete();

        oldNames.next(['first_event']);
        oldKeys.next(['first_key']);
        oldBreakdown.next([{ name: 'first.example', value: 12 }]);
        oldAudience.next({ ...latestAudience, top_pages: [{ name: '/first', value: 12 }] });
        for (const request of oldRequests) request.complete();
        TestBed.tick();

        expect(report.eventNames()).toContain('second_event');
        expect(report.eventNames()).not.toContain('first_event');
        expect(report.selectedEvent()).toBe('newsletter_signup');
        expect(report.propertyKeys()).toEqual(['target_host', 'second_key']);
        expect(report.selectedPropertyKey()).toBe('target_host');
        expect(report.breakdown()).toEqual([latestValue]);
        expect(report.audience()).toEqual(latestAudience);
        expect(oldSubscriptions).toEqual([false, false, false, false]);
    });

    it('clears loading flags when the site stops being applicable', () => {
        vi.spyOn(analyticsServiceStub, 'getEventNames').mockReturnValue(new Subject<string[]>());
        vi.spyOn(analyticsServiceStub, 'getEventPropertyKeys').mockReturnValue(new Subject<string[]>());
        vi.spyOn(analyticsServiceStub, 'getEventPropertyBreakdown').mockReturnValue(new Subject<MetricStat[]>());
        vi.spyOn(analyticsServiceStub, 'getEventAudience').mockReturnValue(new Subject<EventAudience>());
        const report = component as unknown as EventsReport;
        const loading = () => [report.isLoadingNames(), report.isLoadingKeys(), report.isLoadingBreakdown(), report.isLoadingAudience()];

        report.selectedEvent.set('newsletter_signup');
        report.selectedPropertyKey.set('target_host');
        report.realtimeRefreshKey.update((key) => key + 1);
        TestBed.tick();
        expect(loading()).toEqual([true, true, true, true]);

        siteServiceStub.activeSite.set(null);
        TestBed.tick();
        expect(loading()).toEqual([false, false, false, false]);
    });

    it('renders the chart total through the animated number facade', async () => {
        const events = component as unknown as {
            selectedEvent: { set: (value: string) => void };
        };
        events.selectedEvent.set('newsletter_signup');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('app-animated-number')).not.toBeNull();
        const flow = fixture.debugElement.query(By.directive(NumberFlowComponent)).componentInstance as NumberFlowComponent;
        expect(flow.value()).toBe(12);
    });

    it('exports each metric card with the dates that supplied its rows when the chart retains an earlier period', async () => {
        const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:events');
        vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
        vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
        const range = component['reportRange'];
        range.initialize(undefined, null, '2026-05-01T00:00:00Z', '2026-05-01T23:59:59Z');
        component['selectEvent']('newsletter_signup');
        component['selectedPropertyKey'].set('target_host');
        TestBed.tick();
        const previous = component['seriesRange']()!;
        const from = '2026-06-01T00:00:00.000Z';
        const to = '2026-06-01T12:00:00.000Z';
        vi.spyOn(analyticsServiceStub, 'getEventTimeseries').mockReturnValue(throwError(() => new HttpErrorResponse({ status: 503 })));
        range.initialize(undefined, null, from, to);
        TestBed.tick();
        expect(previous.from).toBe('2026-05-01T00:00:00.000Z');
        expect(component['seriesRange']()).toEqual(previous);
        const group = fixture.debugElement.query(By.directive(MetricCardGroup)).injector.get(MetricCardGroup);
        expect(group.fullExport()).toBeUndefined();
        const row = async (id: string, format: 'csv' | 'tsv') => {
            const card = group
                .tabs()
                .flatMap((tab) => tab.cards)
                .find((item) => item.id === id)!;
            await group['exportCard'](card, format);
            const blob = create.mock.calls.at(-1)![0] as Blob;
            return (await blob.text()).split('\r\n')[1];
        };
        expect(await row('top-pages', 'csv')).toContain(`"newsletter_signup","${from}","${to}","/pricing"`);

        // A value filter refreshes the audience, not the property breakdown.
        const later = '2026-06-01T12:05:00.000Z';
        vi.spyOn(range, 'currentDateRange').mockReturnValue({ from, to: later });
        component['togglePropertyValueFilter']('external.example.com');
        TestBed.tick();
        expect(await row('property-breakdown', 'tsv')).toContain(`"newsletter_signup"\t"${from}"\t"${to}"\t"external.example.com"`);
        expect(await row('top-pages', 'csv')).toContain(`"newsletter_signup","${from}","${later}","/pricing"`);
    });

    it('uses the selected event, property, filters and exact time range for native exports only outside share mode', async () => {
        component['selectedEvent'].set('outbound_click');
        fixture.detectChanges();
        component['selectedPropertyKey'].set('target_host');
        fixture.detectChanges();
        component['selectedPropertyValue'].set('external.example.com;fr');
        await component['toggleAudienceDimFilter']('path', { name: '/pricing', value: 8 });
        fixture.detectChanges();

        const report = component['eventExport']()!;
        expect(report.url).toContain('external.example.com%3Bfr');
        const url = new URL(report.url, 'https://example.test');
        expect(url.pathname).toBe('/api/sites/site-1/events/export');
        expect(Object.fromEntries(url.searchParams)).toEqual({
            ...component['seriesRange'](),
            event_name: 'outbound_click',
            property_key: 'target_host',
            property_value: 'external.example.com;fr',
            filter: 'path:/pricing'
        });

        TestBed.inject(ShareService).setToken('share');
        expect(component['eventExport']()).toBeUndefined();
    });

    it('keeps multiple audience dimension filters active together', async () => {
        const events = component as unknown as {
            toggleAudienceDimFilter: (type: 'path' | 'referrer' | 'device' | 'country' | 'city' | 'provider' | 'asn', item: { name: string; value: number }) => void;
            audienceDimFilters: () => { type: string; value: string }[];
            activeDimensionFilterValue: (type: 'path' | 'referrer' | 'device' | 'country' | 'city' | 'provider' | 'asn') => string | null;
        };

        await events.toggleAudienceDimFilter('path', { name: '/pricing', value: 8 });
        await events.toggleAudienceDimFilter('device', { name: 'Desktop', value: 7 });

        expect(events.audienceDimFilters()).toEqual([
            { type: 'path', value: '/pricing' },
            { type: 'device', value: 'Desktop' }
        ]);
        expect(events.activeDimensionFilterValue('path')).toBe('/pricing');
        expect(events.activeDimensionFilterValue('device')).toBe('Desktop');
    });

    it('replaces a filter value for the same audience dimension', async () => {
        const events = component as unknown as {
            toggleAudienceDimFilter: (type: 'path' | 'referrer' | 'device' | 'country' | 'city' | 'provider' | 'asn', item: { name: string; value: number }) => void;
            audienceDimFilters: () => { type: string; value: string }[];
        };

        await events.toggleAudienceDimFilter('path', { name: '/pricing', value: 8 });
        await events.toggleAudienceDimFilter('path', { name: '/docs', value: 4 });

        expect(events.audienceDimFilters()).toEqual([{ type: 'path', value: '/docs' }]);
    });

    it('groups event property and audience cards into the shared metric card surface', async () => {
        const events = component as unknown as {
            audience: { set: (value: unknown) => void };
            selectedEvent: { set: (value: string) => void };
            selectedPropertyKey: { set: (value: string) => void };
            breakdown: { set: (value: { name: string; value: number }[]) => void };
            metricCardTabs: () => { id: string; cards: { id: string; activeValue?: string | null; filterType?: string; data: { name: string; value: number }[] }[] }[];
            onMetricCardClick: (event: { tabId: string; cardId: string; filterType: string; metric: { name: string; value: number } }) => void;
            audienceDimFilters: () => { type: string; value: string }[];
            selectedPropertyValue: () => string | null;
            activeDimensionFilterValue: (type: 'provider') => string | null;
        };

        events.selectedEvent.set('outbound_click');
        events.selectedPropertyKey.set('target_host');
        events.breakdown.set([{ name: 'external.example.com', value: 12 }]);
        events.audience.set({
            top_pages: [{ name: '/pricing', value: 8 }],
            top_referrers: [{ name: 'https://google.com', value: 5 }],
            top_devices: [{ name: 'Desktop', value: 7 }],
            top_countries: [{ name: 'US', value: 4 }],
            top_cities: [{ name: 'Berlin', value: 3 }],
            top_providers: [{ name: 'Hetzner Online GmbH', value: 2 }],
            top_asns: [{ name: 'AS24940 Hetzner Online GmbH', value: 2 }]
        });

        const tabs = events.metricCardTabs();

        expect(tabs.map((tab) => tab.id)).toEqual(['content', 'acquisition', 'audience', 'location']);
        expect(tabs.find((tab) => tab.id === 'content')?.cards.map((card) => card.id)).toEqual(['property-breakdown', 'top-pages']);
        expect(tabs.find((tab) => tab.id === 'content')?.cards[0]?.filterType).toBe('propertyValue');
        expect(tabs.find((tab) => tab.id === 'location')?.cards.map((card) => card.id)).toEqual(['countries', 'cities', 'providers', 'asns']);

        events.onMetricCardClick({
            tabId: 'content',
            cardId: 'property-breakdown',
            filterType: 'propertyValue',
            metric: { name: 'external.example.com', value: 12 }
        });

        expect(events.selectedPropertyValue()).toBe('external.example.com');

        await events.onMetricCardClick({
            tabId: 'location',
            cardId: 'providers',
            filterType: 'provider',
            metric: { name: 'Hetzner Online GmbH', value: 2 }
        });

        expect(events.audienceDimFilters()).toEqual([{ type: 'provider', value: 'Hetzner Online GmbH' }]);
        expect(events.activeDimensionFilterValue('provider')).toBe('Hetzner Online GmbH');
    });
});
