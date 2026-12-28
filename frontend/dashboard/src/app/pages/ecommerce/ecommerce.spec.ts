import { ComponentFixture, TestBed } from '@angular/core/testing';
import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { TRANSLOCO_LOCALE_CONFIG, TRANSLOCO_LOCALE_LANG_MAPPING, TranslocoLocaleService } from '@jsverse/transloco-locale';
import { EcommercePage } from './ecommerce';
import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { SiteService } from '@features/sites/services/site.service';
import { AnalyticsService } from '@core/services/analytics.service';
import { SeriesChart } from '@features/analytics/components/series-chart';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import type { SiteSetupState } from '@services/setup-state.service';
import { flushAnnotations } from '@testing/annotations';
import { flushSetupState } from '@testing/setup-state';
import en from '../../../../public/i18n/en.json';

type EcommercePageTestAccess = EcommercePage & {
    activeFilters(): { type: string; value: string }[];
    selectedProduct(): { itemId: string; itemName: string } | null;
};

describe('EcommercePage', () => {
    let fixture: ComponentFixture<EcommercePage>;
    let httpMock: HttpTestingController;
    let analyticsServiceMock: {
        getEcommerceSummary: ReturnType<typeof vi.fn>;
        getEcommerceTimeseries: ReturnType<typeof vi.fn>;
        getEcommerceProducts: ReturnType<typeof vi.fn>;
        getEcommerceSources: ReturnType<typeof vi.fn>;
        getSiteStats: ReturnType<typeof vi.fn>;
    };
    let realtimeRefresh: (() => void) | undefined;

    const clickTab = (label: string): void => {
        const tab = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('[role="tab"]')).find((element) => element.textContent?.includes(label));
        expect(tab).toBeTruthy();
        tab?.click();
        fixture.detectChanges();
    };

    beforeEach(async () => {
        realtimeRefresh = undefined;
        analyticsServiceMock = {
            getEcommerceSummary: vi.fn(() =>
                of({
                    revenue: 180,
                    orders: 2,
                    average_order_value: 90,
                    checkout_starts: 3,
                    checkout_conversion_rate: 66.7,
                    checkout_sessions: 2,
                    completed_checkout_sessions: 1,
                    linked_orders: 1,
                    checkout_completion_rate: 50,
                    order_linkage_rate: 50,
                    currency: 'USD',
                    top_cities: [{ name: 'Berlin', value: 2 }],
                    top_providers: [{ name: 'Hetzner Online GmbH', value: 2 }],
                    top_asns: [{ name: 'AS24940 Hetzner Online GmbH', value: 2 }]
                })
            ),
            getEcommerceTimeseries: vi.fn(() =>
                of([
                    { time: '2026-03-07T00:00:00Z', revenue: 120, orders: 1 },
                    { time: '2026-03-08T00:00:00Z', revenue: 60, orders: 1 }
                ])
            ),
            getEcommerceProducts: vi.fn(() =>
                of([
                    {
                        item_id: 'pro',
                        item_name: 'Pro',
                        revenue: 120,
                        orders: 1,
                        quantity: 1
                    },
                    {
                        item_id: 'starter',
                        item_name: 'Starter',
                        revenue: 60,
                        orders: 1,
                        quantity: 2
                    }
                ])
            ),
            getEcommerceSources: vi.fn(() =>
                of([
                    {
                        utm_source: 'google.com',
                        utm_medium: 'cpc',
                        utm_campaign: 'launch',
                        referrer: 'https://google.com/search',
                        revenue: 120,
                        orders: 1
                    }
                ])
            ),
            getSiteStats: vi.fn(() =>
                of({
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
                    top_referrers: [{ name: 'https://google.com/search', value: 1 }],
                    top_devices: [{ name: 'Desktop', value: 1 }],
                    top_countries: [{ name: 'United States', value: 1 }],
                    top_cities: [{ name: 'Mountain View', value: 99 }],
                    top_providers: [{ name: 'Google LLC', value: 99 }],
                    top_asns: [{ name: 'AS15169 Google LLC', value: 99 }],
                    top_languages: [],
                    top_utm_campaigns: [],
                    top_utm_contents: [],
                    top_utm_mediums: [],
                    top_utm_sources: [{ name: 'google.com', value: 1 }],
                    top_utm_terms: [],
                    utm_campaign_hits: 0,
                    utm_content_hits: 0,
                    utm_medium_hits: 0,
                    utm_source_hits: 0,
                    utm_term_hits: 0,
                    goals: [],
                    funnels: []
                })
            )
        };

        await TestBed.configureTestingModule({
            imports: [
                EcommercePage,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            nav: { ecommerce: 'Ecommerce' },
                            common: {
                                report: en.common.report,
                                seriesLoadFailed: en.common.seriesLoadFailed,
                                loadingSiteData: 'Loading site data...',
                                noSiteSelected: 'No site selected',
                                filters: { dimensions: { utm_source: 'UTM source' }, operators: { eq: 'is' }, ruleLabel: '{{dimension}} {{operator}} {{value}}' },
                                removeFilterAria: 'Remove filter',
                                selectDateRange: 'Select date range',
                                searchPlaceholder: 'Search...',
                                actions: {
                                    retry: en.common.actions.retry,
                                    apply: 'Apply',
                                    cancel: 'Cancel',
                                    clearAll: 'Clear all',
                                    more: 'More actions'
                                },
                                columns: { actions: 'Actions' },
                                timeRanges: {
                                    today: 'Today',
                                    todayShort: 'Today',
                                    yesterday: 'Yesterday',
                                    yesterdayShort: 'Yesterday',
                                    lastMinute: 'Last minute',
                                    lastMinutes: 'Last {{count}} minutes',
                                    lastHour: 'Last hour',
                                    lastHours: 'Last {{count}} hours',
                                    lastDay: 'Last day',
                                    lastDays: 'Last {{count}} days',
                                    lastYear: 'Last year',
                                    lastYearShort: '1y',
                                    allRanges: 'All ranges',
                                    customRange: 'Custom range',
                                    customShort: 'Custom',
                                    customRangeSummary: '{{start}} - {{end}}'
                                }
                            },
                            ecommerce: {
                                mixedCurrency: 'This report contains more than one currency. Use one reporting currency per site; HitKeep does not convert currencies.',
                                kpis: {
                                    ...en.ecommerce.kpis,
                                    revenue: 'Revenue',
                                    orders: 'Orders',
                                    averageOrderValue: 'Avg. order value'
                                },
                                chart: {
                                    title: 'Revenue over time',
                                    description: 'Track revenue and completed purchases for the active date range.',
                                    revenue: 'Revenue',
                                    orders: 'Orders'
                                },
                                filtersPanels: {
                                    sources: 'Top sources',
                                    referrers: 'Top referrers',
                                    devices: 'Top devices',
                                    countries: 'Top countries'
                                },
                                filters: {
                                    product: 'Product: {{value}}',
                                    utmSource: 'UTM source: {{value}}'
                                },
                                breakdowns: {
                                    title: 'Revenue breakdown',
                                    description: 'Compare product performance and revenue attribution in one place.'
                                },
                                products: {
                                    title: 'Top products',
                                    description: 'See which products drive the most revenue and completed orders.',
                                    empty: 'No purchase items matched the current filters.'
                                },
                                sources: {
                                    title: 'Revenue sources',
                                    description: 'Attribute revenue to source, medium, campaign, and referrer.',
                                    empty: 'No revenue sources matched the current filters.'
                                },
                                columns: {
                                    product: 'Product',
                                    quantity: 'Quantity',
                                    orders: 'Orders',
                                    revenue: 'Revenue',
                                    source: 'Source',
                                    campaign: 'Campaign',
                                    referrer: 'Referrer'
                                },
                                actions: {
                                    filterProduct: 'Filter',
                                    clearProductFilter: 'Clear',
                                    filterSource: 'Filter',
                                    clearSourceFilter: 'Clear'
                                },
                                empty: {
                                    title: 'No ecommerce data yet',
                                    description: 'Track purchase events.'
                                },
                                noSiteDescription: 'Select a site to view ecommerce analytics.',
                                docsAction: 'Set up ecommerce',
                                setup: {
                                    title: 'Send purchase events',
                                    description: 'Track ecommerce events to fill this page.',
                                    docsAction: 'Read the ecommerce guide'
                                }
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
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([]),
                {
                    provide: SiteService,
                    useValue: {
                        activeSite: signal({
                            id: 'site-1',
                            user_id: 'user-1',
                            domain: 'shop.test',
                            created_at: '2026-03-08T00:00:00Z'
                        }),
                        isLoading: signal(false)
                    }
                },
                {
                    provide: AnalyticsService,
                    useValue: analyticsServiceMock
                },
                {
                    provide: RealtimeRefreshCoordinator,
                    useValue: {
                        registerUntilDestroyed: vi.fn((_destroyRef: unknown, options: { refresh: () => void }) => {
                            realtimeRefresh = options.refresh;
                        })
                    }
                },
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
                {
                    provide: TRANSLOCO_LOCALE_CONFIG,
                    useValue: {}
                },
                {
                    provide: TRANSLOCO_LOCALE_LANG_MAPPING,
                    useValue: { en: 'en-US' }
                }
            ]
        }).compileComponents();

        httpMock = TestBed.inject(HttpTestingController);
        fixture = TestBed.createComponent(EcommercePage);
        fixture.detectChanges();
    });

    afterEach(() => {
        // Drain the shared setup-state and chart-notes lookups for the tests that do not assert on them.
        flushSetupState(httpMock, 'site-1');
        flushAnnotations(httpMock);
        httpMock.verify();
    });

    /** Recreates the page on a range without a single ecommerce event. */
    const createWithoutRevenue = (): void => {
        analyticsServiceMock.getEcommerceSummary.mockReturnValue(of({ revenue: 0, orders: 0, average_order_value: 0, checkout_starts: 0, checkout_conversion_rate: 0, currency: 'USD' }));
        analyticsServiceMock.getEcommerceProducts.mockReturnValue(of([]));
        analyticsServiceMock.getEcommerceSources.mockReturnValue(of([]));
        analyticsServiceMock.getEcommerceTimeseries.mockReturnValue(of([]));
        fixture = TestBed.createComponent(EcommercePage);
        fixture.detectChanges();
    };

    const answerSetupState = (overrides: Partial<SiteSetupState> = {}) => flushSetupState(httpMock, 'site-1', overrides, fixture);

    it('renders a setup callout when the site never sent an ecommerce event', () => {
        createWithoutRevenue();
        answerSetupState({ has_ecommerce_events: false });

        const callout = fixture.nativeElement.querySelector('[data-testid="ecommerce-setup-callout"]');
        expect(callout).not.toBeNull();
        expect(callout.textContent).toContain('Send purchase events');
        expect(callout.textContent).toContain('Track ecommerce events to fill this page.');
        expect(callout.querySelector('a[href="https://hitkeep.com/guides/analytics/ecommerce/"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-card')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-report-range-toolbar')).not.toBeNull();
    });

    it('keeps the regular empty states when ecommerce events exist outside the selected range', () => {
        createWithoutRevenue();
        answerSetupState({ has_ecommerce_events: true });

        expect(fixture.nativeElement.querySelector('[data-testid="ecommerce-setup-callout"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-card')).not.toBeNull();
    });

    it('never shows the callout while the setup state is still unknown', () => {
        createWithoutRevenue();

        httpMock.expectOne('/api/sites/site-1/setup-state');
        expect(fixture.nativeElement.querySelector('[data-testid="ecommerce-setup-callout"]')).toBeNull();
    });

    it('skips the setup-state lookup while the selected range has revenue', () => {
        httpMock.expectNone('/api/sites/site-1/setup-state');
    });

    it('labels retained results on refresh failure and retries a failed site switch without showing zero sales', () => {
        const log = vi.spyOn(console, 'error').mockImplementation(() => undefined);
        const page = fixture.nativeElement as HTMLElement;
        const period = formatCompactComparisonPeriod(fixture.componentInstance['loadedPeriod']()!, 'en-US');
        const failure = throwError(() => new HttpErrorResponse({ status: 503 }));
        analyticsServiceMock.getEcommerceSummary.mockReturnValueOnce(failure).mockReturnValueOnce(failure);
        realtimeRefresh?.();
        fixture.detectChanges();
        expect(page.querySelector('app-chart-load-error')?.textContent).toContain(period);
        expect(page.querySelector('app-kpi-card')).not.toBeNull();

        flushAnnotations(httpMock);
        const sites = TestBed.inject(SiteService);
        sites.activeSite.set({ ...sites.activeSite()!, id: 'site-2', domain: 'second.test' });
        fixture.detectChanges();
        log.mockRestore();
        const error = page.querySelector('app-chart-load-error')!;
        expect(error.textContent).toContain(en.common.seriesLoadFailed);
        expect(page.querySelector('app-kpi-card, app-series-chart, app-table, app-setup-callout')).toBeNull();
        expect(page.querySelector('app-report-filter-toolbar')).not.toBeNull();

        error.querySelector('button')!.click();
        fixture.detectChanges();
        expect(analyticsServiceMock.getEcommerceSummary).toHaveBeenLastCalledWith('site-2', expect.any(String), expect.any(String), [], undefined, undefined);
        expect(page.querySelector('app-chart-load-error')).toBeNull();
        expect(page.querySelector('app-kpi-card')).not.toBeNull();
    });

    it('renders revenue-focused ecommerce analytics', () => {
        const text = fixture.nativeElement.textContent;
        expect(text).toContain('Revenue over time');
        expect(text).toContain('Revenue breakdown');
        expect(text).toContain('Top products');
        expect(text).toContain('Revenue sources');
        expect(text).toContain('Pro');
    });

    it('plots only the selected unit and formats currency and order counts separately', () => {
        const chart: SeriesChart = fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        expect(chart.series().map(({ key }) => key)).toEqual(['revenue']);
        expect(chart.data()[0]).toEqual({ time: '2026-03-07T00:00:00Z', revenue: 120 });
        expect(chart.valueFormatter()?.(120)).toBe('$120.00');

        const options = fixture.nativeElement.querySelectorAll('[data-testid="ecommerce-chart-metric"] button') as NodeListOf<HTMLElement>;
        const orders = Array.from(options).find((option) => option.textContent?.trim() === 'Orders');
        expect(options[0].getAttribute('aria-pressed')).toBe('true');
        expect(orders?.getAttribute('aria-pressed')).toBe('false');
        orders?.click();
        fixture.detectChanges();
        expect(orders?.getAttribute('aria-pressed')).toBe('true');
        expect(options[0].getAttribute('aria-pressed')).toBe('false');

        expect(chart.series().map(({ key }) => key)).toEqual(['orders']);
        expect(chart.data()[0]).toEqual({ time: '2026-03-07T00:00:00Z', orders: 1 });
        expect(chart.valueFormatter()?.(1)).toBe('1');
        expect(fixture.nativeElement.querySelector('#ecommerce-chart-heading').textContent.trim()).toBe('Orders');
    });

    it.each(['getEcommerceSummary', 'getEcommerceTimeseries', 'getEcommerceProducts', 'getEcommerceSources'] as const)('clears stale revenue and warns when %s rejects a mixed-currency report', (method) => {
        const component = fixture.componentInstance as unknown as {
            summary: () => unknown;
            series: () => unknown[];
            products: () => unknown[];
            sources: () => unknown[];
            filterStats: () => unknown;
        };
        expect(fixture.nativeElement.querySelector('app-kpi-card')).not.toBeNull();
        analyticsServiceMock[method].mockReturnValue(throwError(() => new HttpErrorResponse({ status: 422, error: { error: 'private backend details' } })));
        realtimeRefresh?.();
        fixture.detectChanges();

        const warning = fixture.nativeElement.querySelector('[data-testid="ecommerce-mixed-currency"]');
        expect(warning?.textContent).toContain('This report contains more than one currency.');
        expect(warning?.textContent).toContain('HitKeep does not convert currencies.');
        expect(fixture.nativeElement.textContent).not.toContain('private backend details');
        expect(fixture.nativeElement.querySelector('app-kpi-card')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-series-chart')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-table')).toBeNull();
        expect(component.summary()).toBeNull();
        expect(component.series()).toEqual([]);
        expect(component.products()).toEqual([]);
        expect(component.sources()).toEqual([]);
        expect(component.filterStats()).toBeNull();
    });

    it('keeps a newer mixed-currency warning when an older revenue request finishes, and recovers after a valid report', () => {
        const older = new Subject<unknown>();
        const valid = { revenue: 180, orders: 2, average_order_value: 90, checkout_starts: 3, checkout_conversion_rate: 66.7, currency: 'USD' };
        analyticsServiceMock.getEcommerceSummary.mockReturnValueOnce(older).mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 422 })));
        realtimeRefresh?.();
        realtimeRefresh?.();
        older.next(valid);
        older.complete();
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('[data-testid="ecommerce-mixed-currency"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-card')).toBeNull();

        analyticsServiceMock.getEcommerceSummary.mockReturnValue(of(valid));
        realtimeRefresh?.();
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('[data-testid="ecommerce-mixed-currency"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('app-kpi-card')).not.toBeNull();
    });

    it('separates the event ratio, ordered completion and linkage coverage with locale-aware formatting', () => {
        const cards = (
            fixture.componentInstance as unknown as {
                kpiCards: () => {
                    value: string | number;
                    format?: Intl.NumberFormatOptions;
                    suffix?: string;
                }[];
            }
        ).kpiCards();

        expect(cards.map((card) => card.value)).toEqual([180, 2, 90, 66.7, 50, 50]);
        for (const label of [en.ecommerce.kpis.checkoutConversion, en.ecommerce.kpis.checkoutCompletion, en.ecommerce.kpis.orderLinkage, en.ecommerce.kpis.checkoutScope]) {
            expect(fixture.nativeElement.textContent).toContain(label);
        }
        expect(fixture.nativeElement.textContent).toContain('1 / 2');
        expect(cards[0]?.format).toEqual({
            style: 'currency',
            currency: 'USD',
            maximumFractionDigits: 2
        });
        expect(cards[2]?.format).toEqual({
            style: 'currency',
            currency: 'USD',
            maximumFractionDigits: 2
        });
        expect(cards[3]?.format).toEqual({
            minimumFractionDigits: 1,
            maximumFractionDigits: 1
        });
        expect(cards[3]?.suffix).toBe('%');
    });

    it('keeps the event ratio when no orders link to checkout sessions', () => {
        analyticsServiceMock.getEcommerceSummary.mockReturnValue(
            of({
                revenue: 900,
                orders: 10,
                average_order_value: 90,
                currency: 'USD',
                checkout_starts: 40,
                checkout_conversion_rate: 25,
                checkout_sessions: 40,
                completed_checkout_sessions: 0,
                checkout_completion_rate: 0,
                linked_orders: 0,
                order_linkage_rate: 0
            })
        );
        realtimeRefresh?.();
        fixture.detectChanges();

        const cards = fixture.componentInstance['kpiCards']().slice(3);
        expect(cards.map((card) => card.value)).toEqual([25, 0, 0]);
        expect(cards.map((card) => card.description?.split(' · ')[0])).toEqual(['10 / 40', '0 / 40', '0 / 10']);
    });

    it('commits custom-loader realtime results in the background and advances the KPI update key', () => {
        analyticsServiceMock.getEcommerceSummary.mockReturnValue(
            of({
                revenue: 450,
                orders: 5,
                average_order_value: 90,
                checkout_starts: 6,
                checkout_conversion_rate: 83.3,
                currency: 'USD',
                top_cities: [],
                top_providers: [],
                top_asns: []
            })
        );

        expect(typeof realtimeRefresh).toBe('function');
        realtimeRefresh?.();
        fixture.detectChanges();

        const component = fixture.componentInstance as unknown as {
            isLoading: () => boolean;
            kpiCards: () => { value: string | number; updateKey?: number }[];
        };
        const cards = component.kpiCards();

        expect(component.isLoading()).toBe(false);
        expect(cards.map((card) => card.value)).toEqual([450, 5, 90, 83.3, '—', '—']);
        expect(cards.every((card) => card.updateKey === 1)).toBe(true);
        expect(fixture.nativeElement.querySelectorAll('app-kpi-card p-skeleton').length).toBe(0);
    });

    it('keeps per-product order counts without adding the same order twice in the footer', () => {
        // One checkout bought both Pro and Starter. The two product rows each count this order.
        analyticsServiceMock.getEcommerceSummary.mockReturnValue(of({ revenue: 180, orders: 1, average_order_value: 180, checkout_starts: 1, checkout_conversion_rate: 100, currency: 'USD' }));
        realtimeRefresh?.();
        fixture.detectChanges();

        const table = fixture.nativeElement.querySelector('[data-testid="ecommerce-products-table"]') as HTMLElement;
        const rows = Array.from(table.querySelectorAll<HTMLTableRowElement>('tr.app-table__row--selectable'));
        expect(rows.map((row) => row.cells[2].textContent?.trim())).toEqual(['1', '1']);
        const footer = table.querySelector<HTMLTableRowElement>('tr.app-table__total')!;
        expect(footer.cells[1].textContent?.trim()).toBe('3');
        expect(footer.cells[2].textContent?.trim()).toBe('');
        expect(footer.cells[3].textContent).toContain('180');

        clickTab('Revenue sources');
        const sourceFooter = fixture.nativeElement.querySelector('[data-testid="ecommerce-sources-table"] tr.app-table__total') as HTMLTableRowElement;
        expect(sourceFooter.cells[3].textContent?.trim()).toBe('1');
    });

    it('keeps revenue tables searchable, sortable, and paginated', () => {
        const searches = Array.from<HTMLInputElement>(fixture.nativeElement.querySelectorAll('input[placeholder="Search..."]'));
        const tables = fixture.debugElement.queryAll(By.css('p-table'));
        const sortIcons = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('p-sorticon'));

        expect(searches.length).toBeGreaterThanOrEqual(2);
        expect(tables.length).toBeGreaterThanOrEqual(2);
        expect(tables.every((table) => table.componentInstance.paginator === true)).toBe(true);
        expect(sortIcons.length).toBeGreaterThanOrEqual(9);
    });

    it('renders source and referrer URLs with favicons and hover links', () => {
        const component = fixture.componentInstance as unknown as {
            metricCardTabs: () => {
                id: string;
                cards: { id: string; linkMode?: string }[];
            }[];
        };
        const acquisitionCards = component.metricCardTabs().find((tab) => tab.id === 'acquisition')?.cards ?? [];
        expect(acquisitionCards.find((card) => card.id === 'utm-sources')?.linkMode).toBeUndefined();
        expect(acquisitionCards.find((card) => card.id === 'referrers')?.linkMode).toBe('url');

        clickTab('Revenue sources');

        const links = Array.from<HTMLAnchorElement>(fixture.nativeElement.querySelectorAll('.ecommerce-source-cell__link'));
        const favicons = Array.from<HTMLImageElement>(fixture.nativeElement.querySelectorAll('.ecommerce-source-cell app-site-favicon img'));

        expect(links.map((link) => link.href)).toContain('https://google.com/search');
        expect(links.map((link) => link.href)).not.toContain('https://google.com/');
        expect(favicons.length).toBeGreaterThanOrEqual(1);
        expect(favicons.some((img) => (img.getAttribute('ngsrc') ?? img.getAttribute('src') ?? '').includes('/api/favicon/google.com'))).toBe(true);
    });

    it('toggles product filters from table rows like metric cards', () => {
        const component = fixture.componentInstance as EcommercePageTestAccess;
        const productRow = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('tr.app-table__row--selectable')).find((row) => row.textContent?.includes('Pro'));
        expect(productRow).toBeTruthy();

        productRow?.click();
        fixture.detectChanges();

        expect(component.selectedProduct()).toEqual({
            itemId: 'pro',
            itemName: 'Pro'
        });
        expect(fixture.nativeElement.textContent).toContain('Product: Pro');
        expect(fixture.nativeElement.querySelector('tr.app-table__row--selected')?.textContent).toContain('Pro');

        fixture.nativeElement.querySelector('tr.app-table__row--selected')?.click();
        fixture.detectChanges();

        expect(component.selectedProduct()).toBeNull();
    });

    it('clears the product on a site change before loading the new shop or exporting its transactions', () => {
        const sites = TestBed.inject(SiteService);
        const download = vi.spyOn(TestBed.inject(TakeoutDownloadService), 'downloadFromUrl').mockReturnValue(of('transactions.csv'));
        const row = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('tr.app-table__row--selectable')).find((entry) => entry.textContent?.includes('Pro'));
        expect(row).toBeTruthy();
        row!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Product: Pro');

        const shop = sites.activeSite()!;
        sites.activeSite.set({ ...shop, domain: 'renamed.test' });
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Product: Pro');
        const previous = new Subject<unknown>();
        analyticsServiceMock.getEcommerceSummary.mockReturnValueOnce(previous);
        realtimeRefresh?.();
        expect(analyticsServiceMock.getEcommerceSummary).toHaveBeenLastCalledWith(shop.id, expect.any(String), expect.any(String), [], 'pro', 'Pro');

        flushAnnotations(httpMock);
        const next = new Subject<unknown>();
        analyticsServiceMock.getEcommerceSummary.mockReturnValueOnce(next);
        sites.activeSite.set({ ...shop, id: 'site-2', domain: 'second.test' });
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).not.toContain('Product: Pro');
        expect(fixture.nativeElement.querySelector('[data-testid="ecommerce-products-table"] tr.app-table__row--selectable')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="ecommerce-sources-table"] tr.app-table__row--selectable')).toBeNull();
        next.next({ revenue: 90, orders: 1, average_order_value: 90, checkout_starts: 1, checkout_conversion_rate: 100, currency: 'USD' });
        next.complete();
        previous.error(new HttpErrorResponse({ status: 422 }));
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).not.toContain('Product: Pro');
        expect(fixture.nativeElement.querySelector('[data-testid="ecommerce-mixed-currency"]')).toBeNull();
        for (const read of [analyticsServiceMock.getEcommerceSummary, analyticsServiceMock.getEcommerceTimeseries, analyticsServiceMock.getEcommerceProducts, analyticsServiceMock.getEcommerceSources]) {
            const calls = read.mock.calls.filter(([id]) => id === 'site-2');
            expect(calls).toHaveLength(1);
            expect(calls[0].slice(4)).toEqual([undefined, undefined]);
        }

        (fixture.componentInstance as unknown as { exportTransactions(format: 'csv'): void }).exportTransactions('csv');
        expect(download).toHaveBeenCalledOnce();
        const url = new URL(download.mock.calls[0][0], 'https://second.test');
        expect(url.pathname).toBe('/api/sites/site-2/ecommerce/transactions/export');
        expect(url.searchParams.has('item_id')).toBe(false);
        expect(url.searchParams.has('item_name')).toBe(false);
    });

    it('toggles revenue source filters from table rows like metric cards', async () => {
        const component = fixture.componentInstance as EcommercePageTestAccess;

        clickTab('Revenue sources');
        const sourceRow = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('tr.app-table__row--selectable')).find((row) => row.textContent?.includes('google'));
        expect(sourceRow).toBeTruthy();

        sourceRow?.click();
        await vi.waitFor(() => expect(component.activeFilters()).toEqual([{ type: 'utm_source', value: 'google.com' }]));
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('UTM source is google.com');
        expect(fixture.nativeElement.querySelector('tr.app-table__row--selected')?.textContent).toContain('google.com');
    });

    it('renders ecommerce-specific geo and network aggregates', () => {
        clickTab('common.metrics.providers');
        expect(fixture.nativeElement.textContent).toContain('Hetzner Online GmbH');
        expect(fixture.nativeElement.textContent).not.toContain('Google LLC');

        clickTab('common.metrics.cities');
        expect(fixture.nativeElement.textContent).toContain('Berlin');
        expect(fixture.nativeElement.textContent).not.toContain('Mountain View');

        clickTab('common.metrics.asns');
        expect(fixture.nativeElement.textContent).toContain('AS24940 Hetzner Online GmbH');
        expect(fixture.nativeElement.textContent).not.toContain('AS15169 Google LLC');
    });

    it('does not crash when ecommerce currency is unspecified', () => {
        analyticsServiceMock.getEcommerceSummary.mockReturnValue(
            of({
                revenue: 0,
                orders: 0,
                average_order_value: 0,
                checkout_starts: 0,
                checkout_conversion_rate: 0,
                currency: '(Unspecified)'
            })
        );
        analyticsServiceMock.getEcommerceTimeseries.mockReturnValue(of([]));
        analyticsServiceMock.getEcommerceProducts.mockReturnValue(of([]));
        analyticsServiceMock.getEcommerceSources.mockReturnValue(of([]));

        fixture = TestBed.createComponent(EcommercePage);
        expect(() => fixture.detectChanges()).not.toThrow();

        const text = fixture.nativeElement.textContent;
        expect(text).toContain('Revenue');
        expect(text).toContain('Avg. order value');
        expect(text).toContain('No ecommerce data yet');

        const cards = (
            fixture.componentInstance as unknown as {
                kpiCards: () => {
                    value: string | number;
                    format?: Intl.NumberFormatOptions;
                }[];
            }
        ).kpiCards();
        expect(cards[0]?.value).toBe(0);
        expect(cards.slice(3).map((card) => card.value)).toEqual(['—', '—', '—']);
        expect(cards[0]?.format).toEqual({
            minimumFractionDigits: 2,
            maximumFractionDigits: 2
        });
    });
});
