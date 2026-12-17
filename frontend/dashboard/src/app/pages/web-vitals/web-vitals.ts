import { isIntradayPeriod } from '@core/analytics/comparison-period';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal } from '@angular/core';
import { rxResource, takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { finalize, forkJoin, Subscription } from 'rxjs';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { SelectModule } from '@openng/optimus-ui/select';
import { TabsModule } from '@openng/optimus-ui/tabs';
import { AppTable, AppTableCell, AppTableColumn } from '@components/table/table';
import { TagModule } from '@openng/optimus-ui/tag';
import { SiteService } from '@features/sites/services/site.service';
import { AnalyticsService } from '@core/services/analytics.service';
import { injectActiveLang } from '@core/i18n/active-lang';
import { browserIconUrl } from '@core/i18n/browser-utils';
import { countryFlagUrl, languageFlagUrl } from '@core/i18n/flag-utils';
import { FilterChipItem, FilterChipRow } from '@components/filter-chip-row/filter-chip-row';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { NoSiteSelected } from '@components/no-site-selected/no-site-selected';
import { SetupCallout } from '@components/setup-callout/setup-callout';
import { ChartToggle } from '@core/charts/chart-toggle';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { SiteFavicon } from '@features/sites/components/site-favicon';
import { WebVitalDimension, WebVitalDimensionRow, WebVitalMetric, WebVitalMetricBreakdown, WebVitalPageRow, WebVitalRating, WebVitalSeriesPoint, WebVitalSummaryMetric } from '@models/analytics.types';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_KINDS } from '@services/realtime.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { SetupStateService } from '@services/setup-state.service';

interface SelectOption<T> {
    label: string;
    value: T;
}

interface PathOption {
    label: string;
    value: string;
}

interface BreakdownTab {
    label: string;
    value: 'pages' | WebVitalDimension;
}

interface WebVitalPageTableRow {
    path: string;
    lcp: WebVitalMetricBreakdown | null;
    inp: WebVitalMetricBreakdown | null;
    cls: WebVitalMetricBreakdown | null;
    fcp: WebVitalMetricBreakdown | null;
    ttfb: WebVitalMetricBreakdown | null;
    samples: number;
    selectedMetricCell: WebVitalMetricBreakdown | null;
    rating: WebVitalRating | null;
    ratingSamples: number;
}

const METRICS: WebVitalMetric[] = ['LCP', 'INP', 'CLS', 'FCP', 'TTFB'];
const DEFAULT_WEB_VITAL_PATH = '/';
const WEB_VITAL_THRESHOLDS: Record<WebVitalMetric, { good: number; poor: number }> = {
    LCP: { good: 2500, poor: 4000 },
    INP: { good: 200, poor: 500 },
    CLS: { good: 0.1, poor: 0.25 },
    FCP: { good: 1800, poor: 3000 },
    TTFB: { good: 800, poor: 1800 }
};
@Component({
    selector: 'app-web-vitals',
    imports: [
        ChartToggle,
        InvalidFilterNotice,
        SiteFavicon,
        FormsModule,
        TranslocoPipe,
        ButtonModule,
        CardModule,
        SelectModule,
        TabsModule,
        AppTable,
        AppTableCell,
        TagModule,
        FilterChipRow,
        ReportRangeToolbar,
        SeriesChart,
        NoSiteSelected,
        SetupCallout
    ],
    templateUrl: './web-vitals.html',
    styleUrl: './web-vitals.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class WebVitalsPage {
    protected readonly docsUrl = 'https://hitkeep.com/guides/analytics/web-vitals/';
    protected readonly siteService = inject(SiteService);
    private readonly analyticsService = inject(AnalyticsService);
    private readonly localeService = inject(TranslocoLocaleService);
    private readonly transloco = inject(TranslocoService);
    private readonly activeLanguage = injectActiveLang();
    private readonly destroyRef = inject(DestroyRef);
    private readonly realtimeRefresh = inject(RealtimeRefreshCoordinator);
    private readonly setupState = inject(SetupStateService);
    protected readonly loadedPeriod = signal<{ from: string; to: string } | null>(null);
    protected readonly reportRange = injectReportRange();
    private reportRequest: Subscription | null = null;

    protected readonly summary = signal<WebVitalSummaryMetric[]>([]);
    private readonly metricSeries = signal<{ metric: WebVitalMetric; points: WebVitalSeriesPoint[] } | null>(null);
    protected readonly pages = signal<WebVitalPageRow[]>([]);
    protected readonly isLoading = signal(false);
    protected readonly errorKey = signal<string | null>(null);
    /** Set once a report arrived so the setup callout never fires on a pristine page. */
    private readonly reportLoaded = signal(false);
    private readonly inRangeSamples = computed(() => this.summary().reduce((total, row) => total + row.samples, 0));

    /**
     * True only once the shared setup state confirms the site never reported a
     * Web Vital. Empty ranges on an instrumented site keep the regular empty
     * states.
     */
    protected readonly needsSetup = computed(() => this.setupState.needsSetup(this.siteService.activeSite()?.id, 'has_web_vitals', this.reportLoaded() ? this.inRangeSamples() : null, this.isLoading()));

    protected readonly selectedMetric = signal<WebVitalMetric>('LCP');
    protected readonly selectedRating = signal<WebVitalRating | null>(null);
    protected readonly pathFilter = signal(DEFAULT_WEB_VITAL_PATH);
    protected readonly activeBreakdownTab = signal<'pages' | WebVitalDimension>('pages');
    protected readonly siteDomain = computed(() => this.siteService.activeSite()?.domain ?? null);

    protected readonly isShortRange = computed(() => isIntradayPeriod(this.loadedPeriod()));

    protected readonly ratingOptions = computed<SelectOption<WebVitalRating | null>[]>(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('webVitals.filters.allRatings'), value: null },
            { label: this.transloco.translate('webVitals.ratings.good'), value: 'good' },
            { label: this.transloco.translate('webVitals.ratings.needs_improvement'), value: 'needs_improvement' },
            { label: this.transloco.translate('webVitals.ratings.poor'), value: 'poor' }
        ];
    });
    protected readonly pathOptions = computed<PathOption[]>(() => {
        const options = new Map<string, PathOption>();
        options.set(DEFAULT_WEB_VITAL_PATH, { label: DEFAULT_WEB_VITAL_PATH, value: DEFAULT_WEB_VITAL_PATH });
        for (const row of this.pages()) {
            options.set(row.path, { label: row.path, value: row.path });
        }
        return [...options.values()].sort((a, b) => (a.value === DEFAULT_WEB_VITAL_PATH ? -1 : b.value === DEFAULT_WEB_VITAL_PATH ? 1 : a.value.localeCompare(b.value)));
    });
    protected readonly breakdownTabs = computed<BreakdownTab[]>(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('webVitals.breakdown.tabs.pages'), value: 'pages' },
            { label: this.transloco.translate('webVitals.breakdown.tabs.devices'), value: 'device' },
            { label: this.transloco.translate('webVitals.breakdown.tabs.browsers'), value: 'browser' },
            { label: this.transloco.translate('webVitals.breakdown.tabs.languages'), value: 'language' },
            { label: this.transloco.translate('webVitals.breakdown.tabs.countries'), value: 'country' },
            { label: this.transloco.translate('webVitals.breakdown.tabs.cities'), value: 'city' },
            { label: this.transloco.translate('webVitals.breakdown.tabs.providers'), value: 'provider' },
            { label: this.transloco.translate('webVitals.breakdown.tabs.asns'), value: 'asn' }
        ];
    });
    protected readonly metricCards = computed(() => {
        this.activeLanguage();
        const rows = this.summary();
        return METRICS.map((metric) => {
            const row = rows.find((item) => item.metric === metric);
            return {
                metric,
                label: this.metricLabel(metric),
                value: row && row.samples > 0 ? this.formatMetricValue(metric, row.p75) : '-',
                thresholdPosition: row ? this.thresholdPosition(metric, row.p75) : 0,
                goodThreshold: this.formatMetricValue(metric, WEB_VITAL_THRESHOLDS[metric].good),
                poorThreshold: this.formatMetricValue(metric, WEB_VITAL_THRESHOLDS[metric].poor),
                samples: row?.samples ?? 0,
                rating: row?.rating ?? null,
                selected: this.selectedMetric() === metric
            };
        });
    });
    protected readonly selectedCard = computed(() => this.metricCards().find((card) => card.selected));
    protected readonly selectedSummary = computed(() => this.summary().find((item) => item.metric === this.selectedMetric()) ?? null);
    protected readonly pageRows = computed<WebVitalPageTableRow[]>(() => {
        const metric = this.selectedMetric();
        const rating = this.selectedRating();
        return this.pages().map((row) => {
            const selectedMetricCell = this.metricBreakdownForMetric(row, metric);
            return {
                path: row.path,
                lcp: row.metrics?.LCP ?? null,
                inp: row.metrics?.INP ?? null,
                cls: row.metrics?.CLS ?? null,
                fcp: row.metrics?.FCP ?? null,
                ttfb: row.metrics?.TTFB ?? null,
                samples: row.samples,
                selectedMetricCell,
                rating: selectedMetricCell?.rating ?? null,
                ratingSamples: rating ? this.ratingCountForBreakdown(selectedMetricCell, rating) : row.samples
            };
        });
    });
    protected readonly pageTableSortField = computed(() => (this.selectedRating() ? 'ratingSamples' : 'samples'));
    protected readonly pageColumns = computed<AppTableColumn<WebVitalPageTableRow>[]>(() => [
        { field: 'path', headerKey: 'webVitals.columns.path', frozen: true },
        ...METRICS.map((metric): AppTableColumn<WebVitalPageTableRow> => ({ field: `${metric.toLowerCase()}.p75`, header: metric, type: 'number', align: 'end' })),
        { field: 'rating', headerKey: 'webVitals.columns.rating', type: 'enum', groupable: true, labelKeyPrefix: 'webVitals.ratings.' },
        ...(this.selectedRating() ? [{ field: 'ratingSamples', header: this.ratingCountColumnLabel(), type: 'number', align: 'end', total: true } satisfies AppTableColumn<WebVitalPageTableRow>] : []),
        { field: 'samples', headerKey: 'webVitals.columns.samples', type: 'number', align: 'end', total: true }
    ]);
    protected readonly dimensionColumns = computed(
        () =>
            new Map(
                this.breakdownTabs().map((tab): [string, AppTableColumn<WebVitalDimensionRow>[]] => [
                    tab.value,
                    [
                        { field: 'name', header: tab.label, frozen: true },
                        { field: 'p75', headerKey: 'webVitals.columns.p75', type: 'number', align: 'end' },
                        { field: 'samples', headerKey: 'webVitals.columns.samples', type: 'number', align: 'end', total: true },
                        { field: 'rating', headerKey: 'webVitals.columns.rating', type: 'enum', groupable: true, labelKeyPrefix: 'webVitals.ratings.' }
                    ]
                ])
            )
    );
    protected readonly pageRowActive = (row: WebVitalPageTableRow) => row.path === this.pathFilter();
    protected readonly selectedRatingLabel = computed(() => {
        this.activeLanguage();
        const rating = this.selectedRating();
        return rating ? this.transloco.translate(`webVitals.ratings.${rating}`) : '';
    });
    protected readonly pageBreakdownTitle = computed(() => {
        this.activeLanguage();
        const rating = this.selectedRating();
        if (!rating) return this.transloco.translate('webVitals.pages.title');
        return this.transloco.translate('webVitals.pages.filteredTitle', {
            rating: this.selectedRatingLabel(),
            metric: this.selectedMetric()
        });
    });
    protected readonly pageBreakdownDescription = computed(() => {
        this.activeLanguage();
        const rating = this.selectedRating();
        if (!rating) {
            return this.transloco.translate('webVitals.pages.description', { metric: this.selectedMetric() });
        }
        return this.transloco.translate('webVitals.pages.filteredDescription', {
            rating: this.selectedRatingLabel(),
            metric: this.selectedMetric()
        });
    });
    protected readonly ratingCountColumnLabel = computed(() => {
        this.activeLanguage();
        return this.transloco.translate('webVitals.columns.ratingSamples', {
            rating: this.selectedRatingLabel()
        });
    });
    protected readonly chartData = computed<SeriesChartPoint[]>(() => {
        const series = this.metricSeries();
        if (series?.metric !== this.selectedMetric()) return [];
        return series.points.map((point) => ({
            time: point.time,
            p75: point.samples > 0 ? point.p75 : null,
            samples: point.samples
        }));
    });
    protected readonly chartConfig = computed<SeriesDefinition[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'p75',
                label: this.transloco.translate('webVitals.chart.p75', { metric: this.selectedMetric() }),
                color: '#2563eb'
            }
        ];
    });
    protected readonly chartValueFormatter = computed(() => {
        this.activeLanguage();
        const metric = this.selectedMetric();
        return (value: number) => this.formatMetricValue(metric, value);
    });
    protected readonly pathChip = computed(() => {
        this.activeLanguage();
        return { key: 'path', label: this.transloco.translate('webVitals.filters.pathChip', { path: this.pathFilter() }) };
    });
    protected readonly filterChips = computed<FilterChipItem[]>(() => {
        this.activeLanguage();
        const chips: FilterChipItem[] = [];
        if (this.pathFilter() !== DEFAULT_WEB_VITAL_PATH) {
            chips.push({ ...this.pathChip(), remove: () => this.clearPathFilter() });
        }
        const rating = this.selectedRating();
        if (rating) {
            chips.push({
                key: 'rating',
                label: this.transloco.translate('webVitals.filters.ratingChip', { rating: this.transloco.translate(`webVitals.ratings.${rating}`) }),
                remove: () => this.clearRatingFilter()
            });
        }
        return chips;
    });
    protected readonly defaultScope = computed(() => (this.pathFilter() === DEFAULT_WEB_VITAL_PATH ? [this.pathChip()] : []));
    protected readonly hasCustomFilters = computed(() => this.filterChips().length > 0);
    protected readonly routeFilters = injectRouteFilters();
    protected readonly hasInlineFilters = computed(() => !!(this.routeFilters.rules().length || this.routeFilters.invalid().length));
    private readonly refreshKey = signal(0);
    private readonly reportParams = computed(() => {
        this.refreshKey();
        const site = this.siteService.activeSite();
        const range = this.reportRange.currentDateRange();
        return site && range && !this.hasInlineFilters() ? { siteId: site.id, ...range, metric: this.selectedMetric(), rating: this.selectedRating(), path: this.pathFilter() } : undefined;
    });

    protected readonly breakdown = rxResource({
        params: () => {
            const dimension = this.activeBreakdownTab();
            const report = this.reportParams();
            return dimension !== 'pages' && report ? { ...report, dimension } : undefined;
        },
        stream: ({ params }) => this.analyticsService.getWebVitalsBreakdown(params.siteId, params.from, params.to, params.metric, params.dimension, params.path, params.rating, 25)
    });

    constructor() {
        effect(() => {
            const params = this.reportParams();
            if (!params) {
                this.reportRequest?.unsubscribe();
                this.summary.set([]);
                this.metricSeries.set(null);
                this.pages.set([]);
                return;
            }
            this.loadData(params.siteId, params.from, params.to, params.metric, params.path, params.rating);
        });
        this.realtimeRefresh.registerSignalUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: [REALTIME_KINDS.webVitals],
            enabled: () => !!this.siteService.activeSite() && !!this.reportRange.currentDateRange(),
            signal: this.refreshKey,
            debounceMs: 700
        });
    }

    protected readonly browserIconUrl = browserIconUrl;
    protected readonly countryFlagUrl = countryFlagUrl;
    protected readonly languageFlagUrl = languageFlagUrl;

    protected refreshData() {
        this.refreshKey.update((key) => key + 1);
    }

    protected selectMetric(metric: WebVitalMetric) {
        this.selectedMetric.set(metric);
    }

    protected clearPathFilter() {
        this.pathFilter.set(DEFAULT_WEB_VITAL_PATH);
    }

    protected clearRatingFilter() {
        this.selectedRating.set(null);
    }

    protected clearAllFilters() {
        this.clearRatingFilter();
        this.clearPathFilter();
    }

    protected toggleRatingFilter(rating: WebVitalRating) {
        this.selectRatingFilter(this.selectedRating() === rating ? null : rating);
    }

    protected selectRatingFilter(rating: WebVitalRating | null) {
        this.selectedRating.set(rating);
        if (rating) this.activeBreakdownTab.set('pages');
    }

    protected setPathFromRow(path: string) {
        const value = this.normalizePathFilter(path);
        this.pathFilter.set(value);
    }

    protected selectPathFilter(path: string | null) {
        this.pathFilter.set(this.normalizePathFilter(path ?? DEFAULT_WEB_VITAL_PATH));
    }

    protected setBreakdownTab(value: string | number | undefined) {
        if (value === 'pages' || value === 'browser' || value === 'country' || value === 'language' || value === 'device' || value === 'city' || value === 'provider' || value === 'asn') {
            this.activeBreakdownTab.set(value);
        }
    }

    protected ratingSeverity(rating: WebVitalRating | null): 'success' | 'warn' | 'danger' | 'secondary' {
        switch (rating) {
            case 'good':
                return 'success';
            case 'needs_improvement':
                return 'warn';
            case 'poor':
                return 'danger';
            default:
                return 'secondary';
        }
    }

    protected ratingPercent(count: number, total: number): number {
        if (total <= 0) return 0;
        return (count / total) * 100;
    }

    protected formatMetricValue(metric: WebVitalMetric, value: number): string {
        if (metric === 'CLS') {
            return this.localeService.localizeNumber(value, 'decimal', undefined, { maximumFractionDigits: 3 });
        }
        if ((metric === 'LCP' || metric === 'FCP') && value >= 1000) {
            return `${this.localeService.localizeNumber(value / 1000, 'decimal', undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })} s`;
        }
        return `${this.localeService.localizeNumber(value, 'decimal', undefined, { maximumFractionDigits: 0 })} ms`;
    }

    protected metricCell(row: WebVitalPageTableRow, metric: WebVitalMetric): WebVitalMetricBreakdown | null {
        switch (metric) {
            case 'LCP':
                return row.lcp;
            case 'INP':
                return row.inp;
            case 'CLS':
                return row.cls;
            case 'FCP':
                return row.fcp;
            case 'TTFB':
                return row.ttfb;
        }
    }

    protected dimensionLabel(row: WebVitalDimensionRow): string {
        if (row.name === '(Unknown)' || row.name === '(Unspecified)') {
            return this.transloco.translate('webVitals.breakdown.unknown');
        }
        return row.name;
    }

    protected formatNumber(value: number): string {
        return this.localeService.localizeNumber(value, 'decimal');
    }

    protected metricLabel(metric: WebVitalMetric): string {
        return this.transloco.translate(`webVitals.metrics.${metric}`);
    }

    protected buildSiteUrl(path: string | null | undefined): string | null {
        const domain = this.siteDomain();
        if (!domain || !path) return null;
        const normalized = path.startsWith('/') ? path : `/${path}`;
        return `https://${domain}${normalized}`;
    }

    private thresholdPosition(metric: WebVitalMetric, value: number): number {
        const max = WEB_VITAL_THRESHOLDS[metric].poor;
        return Math.round(Math.min(100, Math.max(0, (value / max) * 100)));
    }

    private normalizePathFilter(value: string): string {
        const path = value.trim().split(/[?#]/, 1)[0]?.trim() || DEFAULT_WEB_VITAL_PATH;
        return path.startsWith('/') ? path : `/${path}`;
    }

    private metricBreakdownForMetric(row: WebVitalPageRow, metric: WebVitalMetric): WebVitalMetricBreakdown | null {
        return row.metrics?.[metric] ?? null;
    }

    private ratingCountForBreakdown(row: WebVitalMetricBreakdown | null, rating: WebVitalRating): number {
        if (!row) return 0;
        switch (rating) {
            case 'good':
                return row.good;
            case 'needs_improvement':
                return row.needs_improvement;
            case 'poor':
                return row.poor;
        }
    }

    private loadData(siteId: string, from: string, to: string, metric: WebVitalMetric, path: string | null, rating: WebVitalRating | null) {
        this.reportRequest?.unsubscribe();
        this.isLoading.set(true);
        this.errorKey.set(null);
        this.reportRequest = forkJoin({
            summary: this.analyticsService.getWebVitalsSummary(siteId, from, to, null, null, null),
            series: this.analyticsService.getWebVitalsTimeseries(siteId, from, to, metric, path, rating),
            pages: this.analyticsService.getWebVitalsPages(siteId, from, to, metric, null, rating, 100)
        })
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isLoading.set(false))
            )
            .subscribe({
                next: ({ summary, series, pages }) => {
                    this.reportLoaded.set(true);
                    this.loadedPeriod.set({ from, to });
                    this.summary.set(summary);
                    this.metricSeries.set({ metric, points: series });
                    this.pages.set(pages);
                },
                error: (error) => {
                    console.error(error);
                    this.errorKey.set('webVitals.error');
                    this.summary.set([]);
                    this.metricSeries.set(null);
                    this.pages.set([]);
                }
            });
    }
}
