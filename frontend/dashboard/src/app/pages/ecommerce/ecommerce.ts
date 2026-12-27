import { formatCompactComparisonPeriod, isIntradayPeriod } from '@core/analytics/comparison-period';
import { localeForLanguage } from '@core/i18n/duration-format';
import { ChartLoadError } from '@features/analytics/components/chart-load-error';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { injectRouteFilters } from '@core/analytics/route-filters';
import type { FilterRule } from '@core/analytics/filter-rules';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, linkedSignal, signal } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { finalize, forkJoin } from 'rxjs';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { toggleDimensionFilter } from '@core/analytics/filter-utils';
import { injectActiveLang } from '@core/i18n/active-lang';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { MessageModule } from '@openng/optimus-ui/message';
import { ChartToggle } from '@core/charts/chart-toggle';
import { resolveChartColor } from '@core/charts/hitkeep-chart-options';
import { AppTable, AppTableCell, AppTableColumn } from '@components/table/table';
import { TabsModule } from '@openng/optimus-ui/tabs';
import { SiteService } from '@features/sites/services/site.service';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ExportSplitButton, ExportStatusBanner, type ExportStatusState } from '@components/export-split-button/export-split-button';
import { buildTakeoutExportFilename, type TakeoutExportFormat } from '@core/export/export-formats';
import { EmbedService } from '@services/embed.service';
import { ShareService } from '@services/share.service';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { AnalyticsService, ecommerceReportParams } from '@core/services/analytics.service';
import { NoSiteSelected } from '@components/no-site-selected/no-site-selected';
import { SetupCallout } from '@components/setup-callout/setup-callout';
import { KPI_MONEY_FALLBACK_FORMAT, KPI_PERCENT_FORMAT, KpiCard, KpiCardModel } from '@features/analytics/components/kpi-card';
import { ReportFilterToolbar } from '@features/segments/report-filter-toolbar';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { MetricCardGroup, MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { EcommerceProductStat, EcommerceSeriesPoint, EcommerceSourceStat, EcommerceSummary, MetricStat, SiteStats } from '@models/analytics.types';
import { SiteFavicon } from '@features/sites/components/site-favicon';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_EVENT_KINDS } from '@services/realtime.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { SetupStateService } from '@services/setup-state.service';

type MetricFilterType = 'referrer' | 'device' | 'country' | 'city' | 'provider' | 'asn' | 'utm_source';
type EcommerceChartMetric = 'revenue' | 'orders';

type MetricFilter = FilterRule;

interface ProductFilter {
    itemId: string;
    itemName: string;
}

type DataLoadMode = 'blocking' | 'background';

@Component({
    selector: 'app-ecommerce',
    imports: [
        ExportSplitButton,
        ExportStatusBanner,
        InvalidFilterNotice,
        SiteFavicon,
        TranslocoPipe,
        ButtonModule,
        CardModule,
        MessageModule,
        ChartToggle,
        ChartLoadError,
        AppTable,
        AppTableCell,
        TabsModule,
        ReportRangeToolbar,
        ReportFilterToolbar,
        KpiCard,
        MetricCardGroup,
        SeriesChart,
        NoSiteSelected,
        SetupCallout
    ],
    templateUrl: './ecommerce.html',
    styleUrl: './ecommerce.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class EcommercePage {
    protected readonly ecommerceDocsUrl = 'https://hitkeep.com/guides/analytics/ecommerce/';
    protected siteService = inject(SiteService);
    private analyticsService = inject(AnalyticsService);
    private localeService = inject(TranslocoLocaleService);
    private transloco = inject(TranslocoService);
    private destroyRef = inject(DestroyRef);
    private realtimeRefresh = inject(RealtimeRefreshCoordinator);
    private readonly setupState = inject(SetupStateService);
    protected readonly loadedPeriod = signal<{ from: string; to: string } | null>(null);
    protected readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();

    protected readonly summary = signal<EcommerceSummary | null>(null);
    protected readonly series = signal<EcommerceSeriesPoint[]>([]);
    protected readonly products = signal<EcommerceProductStat[]>([]);
    protected readonly sources = signal<EcommerceSourceStat[]>([]);
    protected readonly productColumns: AppTableColumn<EcommerceProductStat>[] = [
        { field: 'item_name', headerKey: 'ecommerce.columns.product', frozen: true, exportValue: (row) => [row.item_name, row.item_id].filter(Boolean).join(' · ') },
        { field: 'quantity', headerKey: 'ecommerce.columns.quantity', type: 'number', align: 'end', total: true },
        // One order can contain several products, so these counts are not additive.
        { field: 'orders', headerKey: 'ecommerce.columns.orders', type: 'number', align: 'end' },
        { field: 'revenue', headerKey: 'ecommerce.columns.revenue', type: 'number', align: 'end', total: true }
    ];
    protected readonly sourceColumns: AppTableColumn<EcommerceSourceStat>[] = [
        { field: 'utm_source', headerKey: 'ecommerce.columns.source', frozen: true, groupable: true, exportValue: (row) => [row.utm_source, row.utm_medium].filter(Boolean).join(' · ') },
        { field: 'utm_campaign', headerKey: 'ecommerce.columns.campaign', groupable: true },
        { field: 'referrer', headerKey: 'ecommerce.columns.referrer' },
        { field: 'orders', headerKey: 'ecommerce.columns.orders', type: 'number', align: 'end', total: true },
        { field: 'revenue', headerKey: 'ecommerce.columns.revenue', type: 'number', align: 'end', total: true }
    ];
    protected readonly productRowActive = (product: EcommerceProductStat) => this.isProductFilterActive(product);
    protected readonly sourceRowActive = (source: EcommerceSourceStat) => this.isSourceFilterActive(source);
    protected readonly filterStats = signal<SiteStats | null>(null);
    protected readonly isLoading = signal(false);
    protected readonly reportError = signal<'mixedCurrency' | 'load' | null>(null);
    protected readonly retainedPeriod = computed(() => {
        const period = this.loadedPeriod();
        return period && formatCompactComparisonPeriod(period, localeForLanguage(this.activeLanguage()));
    });
    protected readonly kpiUpdateKey = signal(0);
    private requestSequence = 0;

    protected readonly isShortRange = computed(() => isIntradayPeriod(this.loadedPeriod()));

    /**
     * True only once the shared setup state confirms the site never sent an
     * ecommerce event. Empty ranges on an instrumented shop keep the regular
     * empty states.
     */
    protected readonly needsSetup = computed(() => {
        const summary = this.summary();
        return this.setupState.needsSetup(this.siteService.activeSite()?.id, 'has_ecommerce_events', summary ? summary.orders + summary.checkout_starts : null, this.isLoading());
    });

    protected readonly routeFilters = injectRouteFilters();
    protected readonly activeFilters = this.routeFilters.rules;
    protected readonly selectedProduct = linkedSignal<string | undefined, ProductFilter | null>({
        source: computed(() => this.siteService.activeSite()?.id),
        computation: () => null
    });
    protected readonly summaryCurrency = computed(() => this.resolveCurrency(this.summary()?.currency));
    protected readonly selectedChartMetric = signal<EcommerceChartMetric>('revenue');

    protected readonly kpiCards = computed<(KpiCardModel & { description?: string })[]>(() => {
        this.activeLanguage();
        const summary = this.summary();
        const loading = this.isLoading();
        const updateKey = this.kpiUpdateKey();
        const currency = this.resolveCurrency(summary?.currency);
        const moneyFormat: Intl.NumberFormatOptions = currency
            ? {
                  style: 'currency',
                  currency,
                  maximumFractionDigits: 2
              }
            : KPI_MONEY_FALLBACK_FORMAT;

        const checkoutCard = (key: string, value: number | null | undefined, count: number | undefined, total: number | undefined) => ({
            label: this.transloco.translate(`ecommerce.kpis.${key}`),
            value: value ?? '—',
            format: KPI_PERCENT_FORMAT,
            suffix: '%',
            loading,
            updateKey,
            valueClass: 'text-2xl xl:text-3xl font-bold',
            description:
                value == null || count == null || total == null ? this.transloco.translate('ecommerce.kpis.unavailable') : this.transloco.translate(`ecommerce.kpis.${key}Detail`, { count: this.formatNumber(count), total: this.formatNumber(total) })
        });

        return [
            {
                label: this.transloco.translate('ecommerce.kpis.revenue'),
                value: summary?.revenue ?? 0,
                format: moneyFormat,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold'
            },
            {
                label: this.transloco.translate('ecommerce.kpis.orders'),
                value: summary?.orders ?? 0,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold'
            },
            {
                label: this.transloco.translate('ecommerce.kpis.averageOrderValue'),
                value: summary?.average_order_value ?? 0,
                format: moneyFormat,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold'
            },
            checkoutCard('checkoutConversion', summary?.checkout_starts ? summary.checkout_conversion_rate : null, summary?.orders, summary?.checkout_starts),
            checkoutCard('checkoutCompletion', summary?.checkout_completion_rate, summary?.completed_checkout_sessions, summary?.checkout_sessions),
            checkoutCard('orderLinkage', summary?.order_linkage_rate, summary?.linked_orders, summary?.orders)
        ];
    });
    protected readonly chartData = computed<SeriesChartPoint[]>(() => {
        const metric = this.selectedChartMetric();
        return this.series().map((point) => ({ time: point.time, [metric]: point[metric] }));
    });
    protected readonly chartColor = resolveChartColor;
    protected readonly chartMetrics = computed<(SeriesDefinition & { key: EcommerceChartMetric })[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'revenue',
                label: this.transloco.translate('ecommerce.chart.revenue'),
                color: '#0f9d58'
            },
            {
                key: 'orders',
                label: this.transloco.translate('ecommerce.chart.orders'),
                color: '#2563eb'
            }
        ];
    });
    protected readonly chartConfig = computed(() => this.chartMetrics().filter((series) => series.key === this.selectedChartMetric()));
    protected readonly hasChartActivity = computed(() => this.series().some((point) => point.revenue !== 0 || point.orders > 0));
    protected readonly chartValueFormatter = computed(() => {
        this.activeLanguage();
        const metric = this.selectedChartMetric();
        const currency = this.summaryCurrency();
        return (value: number) => (metric === 'revenue' ? this.formatMoney(value, currency) : this.formatNumber(value));
    });
    protected readonly filterChips = computed(() => {
        this.activeLanguage();
        const chips = [...this.routeFilters.chips()];
        const product = this.selectedProduct();
        if (product) {
            chips.push({
                key: `item:${product.itemId || product.itemName}`,
                label: this.transloco.translate('ecommerce.filters.product', {
                    value: product.itemName || product.itemId
                }),
                remove: () => this.selectedProduct.set(null)
            });
        }
        return chips;
    });
    protected readonly metricCardTabs = computed<MetricCardGroupTab<MetricFilterType>[]>(() => {
        this.activeLanguage();
        const stats = this.filterStats();
        const summary = this.summary();
        const loading = this.isLoading();
        return [
            {
                id: 'acquisition',
                label: this.transloco.translate('common.metricGroups.acquisition'),
                icon: 'pi-link',
                cards: [
                    {
                        id: 'utm-sources',
                        title: this.transloco.translate('ecommerce.filtersPanels.sources'),
                        icon: 'pi-link',
                        data: stats?.top_utm_sources ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('utm_source'),
                        filterType: 'utm_source'
                    },
                    {
                        id: 'referrers',
                        title: this.transloco.translate('ecommerce.filtersPanels.referrers'),
                        icon: 'pi-share-alt',
                        data: stats?.top_referrers ?? [],
                        linkMode: 'url',
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('referrer'),
                        filterType: 'referrer'
                    }
                ]
            },
            {
                id: 'audience',
                label: this.transloco.translate('common.metricGroups.audience'),
                icon: 'pi-users',
                cards: [
                    {
                        id: 'devices',
                        title: this.transloco.translate('ecommerce.filtersPanels.devices'),
                        icon: 'pi-mobile',
                        data: stats?.top_devices ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('device'),
                        filterType: 'device'
                    }
                ]
            },
            {
                id: 'location',
                label: this.transloco.translate('common.metricGroups.location'),
                icon: 'pi-map',
                cards: [
                    {
                        id: 'countries',
                        title: this.transloco.translate('ecommerce.filtersPanels.countries'),
                        icon: 'pi-globe',
                        data: stats?.top_countries ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('country'),
                        showCountryFlags: true,
                        showCountryNames: true,
                        filterType: 'country'
                    },
                    {
                        id: 'cities',
                        title: this.transloco.translate('common.metrics.cities'),
                        icon: 'pi-map-marker',
                        data: summary?.top_cities ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('city'),
                        filterType: 'city'
                    },
                    {
                        id: 'providers',
                        title: this.transloco.translate('common.metrics.providers'),
                        icon: 'pi-server',
                        data: summary?.top_providers ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('provider'),
                        filterType: 'provider'
                    },
                    {
                        id: 'asns',
                        title: this.transloco.translate('common.metrics.asns'),
                        icon: 'pi-sitemap',
                        data: summary?.top_asns ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('asn'),
                        filterType: 'asn'
                    }
                ]
            }
        ];
    });

    constructor() {
        let previousSiteId: string | undefined;
        effect(() => {
            const site = this.siteService.activeSite();
            const dates = this.getCurrentDateRange();
            const filters = this.activeFilters();
            const product = this.selectedProduct();
            const ready = !!site && !!dates && !this.routeFilters.invalid().length;
            if (!ready || previousSiteId !== site?.id) {
                previousSiteId = site?.id;
                this.loadedPeriod.set(null);
                this.reportError.set(null);
                this.summary.set(null);
                this.series.set([]);
                this.products.set([]);
                this.sources.set([]);
                this.filterStats.set(null);
            }
            if (!ready) {
                this.requestSequence++;
                this.isLoading.set(false);
                return;
            }
            this.loadData(site.id, dates.from, dates.to, filters, product);
        });
        this.realtimeRefresh.registerUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: REALTIME_EVENT_KINDS,
            enabled: () => !!this.siteService.activeSite() && !!this.getCurrentDateRange(),
            refresh: () => this.refreshData('background'),
            debounceMs: 700
        });
    }

    protected refreshData(mode: DataLoadMode = 'blocking') {
        const site = this.siteService.activeSite();
        const dates = this.getCurrentDateRange();
        if (!site || !dates || this.routeFilters.invalid().length) {
            return;
        }
        this.loadData(site.id, dates.from, dates.to, this.activeFilters(), this.selectedProduct(), mode);
    }

    protected applyMetricFilter(type: MetricFilterType, metric: MetricStat) {
        return this.routeFilters.set(toggleDimensionFilter(this.activeFilters(), type, metric.name));
    }

    protected onMetricCardClick(event: MetricCardGroupRowClick) {
        return this.applyMetricFilter(event.filterType as MetricFilterType, event.metric);
    }

    protected activeFilterValue(type: MetricFilterType): string | null {
        return this.activeFilters().find((filter) => (filter.operator ?? 'eq') === 'eq' && filter.type === type)?.value ?? null;
    }

    protected clearAllFilters() {
        this.routeFilters.set([]);
        this.selectedProduct.set(null);
    }

    protected toggleProductFilter(product: EcommerceProductStat) {
        const current = this.selectedProduct();
        if (current && current.itemId === product.item_id && current.itemName === product.item_name) {
            this.selectedProduct.set(null);
            return;
        }
        this.selectedProduct.set({
            itemId: product.item_id,
            itemName: product.item_name
        });
    }

    protected isProductFilterActive(product: EcommerceProductStat): boolean {
        const current = this.selectedProduct();
        return current?.itemId === product.item_id && current?.itemName === product.item_name;
    }

    protected toggleSourceFilter(source: EcommerceSourceStat): void {
        const sourceValue = source.utm_source?.trim();
        if (!sourceValue) {
            return;
        }
        this.applyMetricFilter('utm_source', {
            name: sourceValue,
            value: source.orders
        });
    }

    protected isSourceFilterActive(source: EcommerceSourceStat): boolean {
        const sourceValue = source.utm_source?.trim();
        return !!sourceValue && this.activeFilterValue('utm_source') === sourceValue;
    }

    protected sourceLinkUrl(value: string | null | undefined): string | null {
        const url = this.normalizeUrl(value);
        return url ? url.href : null;
    }

    protected sourceDomain(value: string | null | undefined): string | null {
        const url = this.normalizeUrl(value);
        return url ? url.hostname : null;
    }

    protected sourceDisplayUrl(value: string | null | undefined): string {
        if (!value) return '';
        return value.replace(/^https?:\/\//, '').replace(/^www\./, '');
    }

    protected formatCurrency(value: number, currency: string): string {
        return new Intl.NumberFormat(this.activeLanguage(), {
            style: 'currency',
            currency,
            maximumFractionDigits: 2
        }).format(value);
    }

    protected formatMoney(value: number, currency: string | null): string {
        if (currency) {
            return this.formatCurrency(value, currency);
        }

        return this.localeService.localizeNumber(value, 'decimal', undefined, {
            minimumFractionDigits: 2,
            maximumFractionDigits: 2
        });
    }

    protected formatNumber(value: number): string {
        return this.localeService.localizeNumber(value, 'decimal');
    }

    protected formatPercent(value: number): string {
        return this.localeService.localizeNumber(value, 'decimal', undefined, {
            minimumFractionDigits: 1,
            maximumFractionDigits: 1
        });
    }

    protected resolveCurrency(currency: string | null | undefined): string | null {
        const normalized = (currency ?? '').trim().toUpperCase();
        if (/^[A-Z]{3}$/.test(normalized)) {
            return normalized;
        }
        return null;
    }

    private readonly files = inject(TakeoutDownloadService);
    private readonly share = inject(ShareService);
    private readonly embed = inject(EmbedService);
    protected readonly transactionFormats = ['csv', 'tsv', 'csv.gz'] as const;
    protected readonly exporting = signal(false);
    protected readonly exportState = signal<ExportStatusState>('idle');
    protected readonly canExportTransactions = computed(() => !this.share.isShareMode() && !this.embed.isEmbedMode() && !!this.summary() && this.reportError() !== 'mixedCurrency');

    protected exportTransactions(format: TakeoutExportFormat): void {
        const site = this.siteService.activeSite();
        const period = this.loadedPeriod();
        if (!this.canExportTransactions() || this.exporting() || this.isLoading() || !site || !period || this.routeFilters.invalid().length) return;
        const product = this.selectedProduct();
        const params = ecommerceReportParams(period.from, period.to, this.activeFilters(), product?.itemId, product?.itemName).set('format', format);
        this.exporting.set(true);
        this.exportState.set('idle');
        this.files
            .downloadFromUrl(`/api/sites/${site.id}/ecommerce/transactions/export?${params.toString()}`, buildTakeoutExportFilename(site.domain, 'transactions', format))
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.exporting.set(false))
            )
            .subscribe({ next: () => this.exportState.set('success'), error: () => this.exportState.set('error') });
    }

    private loadData(siteId: string, from: string, to: string, filters: MetricFilter[], product: ProductFilter | null, mode: DataLoadMode = 'blocking') {
        const sequence = ++this.requestSequence;
        const blocking = mode === 'blocking' || this.isLoading() || !this.summary();
        if (blocking) {
            this.isLoading.set(true);
            this.exportState.set('idle');
        }
        forkJoin({
            summary: this.analyticsService.getEcommerceSummary(siteId, from, to, filters, product?.itemId, product?.itemName),
            series: this.analyticsService.getEcommerceTimeseries(siteId, from, to, filters, product?.itemId, product?.itemName),
            products: this.analyticsService.getEcommerceProducts(siteId, from, to, filters, product?.itemId, product?.itemName),
            sources: this.analyticsService.getEcommerceSources(siteId, from, to, filters, product?.itemId, product?.itemName),
            stats: this.analyticsService.getSiteStats(siteId, from, to, undefined, undefined, filters)
        })
            .pipe(
                finalize(() => {
                    if (sequence === this.requestSequence && blocking) this.isLoading.set(false);
                })
            )
            .subscribe({
                next: ({ summary, series, products, sources, stats }) => {
                    if (sequence !== this.requestSequence) return;
                    this.reportError.set(null);
                    this.loadedPeriod.set({ from, to });
                    this.summary.set(summary);
                    this.series.set(series);
                    this.products.set(products);
                    this.sources.set(sources);
                    this.filterStats.set(stats);
                    if (!blocking) this.kpiUpdateKey.update((key) => key + 1);
                },
                error: (error: unknown) => {
                    if (sequence !== this.requestSequence) return;
                    if (blocking || (error instanceof HttpErrorResponse && [401, 403, 422].includes(error.status))) {
                        this.loadedPeriod.set(null);
                        this.summary.set(null);
                        this.series.set([]);
                        this.products.set([]);
                        this.sources.set([]);
                        this.filterStats.set(null);
                    }
                    if (error instanceof HttpErrorResponse && error.status === 422) {
                        this.reportError.set('mixedCurrency');
                        return;
                    }
                    this.reportError.set('load');
                    console.error(error);
                }
            });
    }

    private getCurrentDateRange() {
        return this.reportRange.currentDateRange();
    }

    private normalizeUrl(raw: string | null | undefined): URL | null {
        if (!raw) return null;
        const trimmed = raw.trim();
        if (!trimmed || trimmed.toLowerCase() === 'direct' || trimmed.startsWith('(')) return null;
        const normalized = /^https?:\/\//i.test(trimmed) ? trimmed : `https://${trimmed}`;
        try {
            return new URL(normalized);
        } catch {
            return null;
        }
    }
}
