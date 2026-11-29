import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal } from '@angular/core';
import { toggleDimensionFilter } from '@core/analytics/filter-utils';
import { injectActiveLang } from '@core/i18n/active-lang';
import { isIntradayPeriod } from '@core/analytics/comparison-period';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoDecimalPipe, TranslocoLocaleService } from '@jsverse/transloco-locale';
import { CardModule } from '@openng/optimus-ui/card';
import { SiteService } from '@features/sites/services/site.service';
import { injectStatsQuery, type StatsQueryMode } from '@features/analytics/services/stats-query';
import { FilterChipItem, FilterChipRow, type FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { PageState } from '@components/page-state/page-state';
import { translateRangeLabel } from '@components/range-toolbar/range-labels';
import { KpiComparisonCards } from '@features/analytics/components/kpi-comparison-cards';
import { kpiBaseline, type KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { MetricCardGroup, MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { RealtimeRefreshCoordinator, refreshWhenIdle } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_TRAFFIC_KINDS } from '@services/realtime.service';
import { injectReportRange } from '@services/report-range-preferences.service';

type MetricFilterType = 'utm_campaign' | 'utm_content' | 'utm_medium' | 'utm_source' | 'utm_term';
interface MetricFilter {
    type: MetricFilterType;
    value: string;
}

@Component({
    selector: 'app-utm-analytics',
    standalone: true,
    imports: [TranslocoPipe, TranslocoDecimalPipe, CardModule, FilterChipRow, PageState, ReportRangeToolbar, KpiComparisonCards, MetricCardGroup, SeriesChart],
    templateUrl: './utm-analytics.html',
    styleUrl: './utm-analytics.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class UtmAnalytics {
    protected siteService = inject(SiteService);
    private transloco = inject(TranslocoService);
    private localeService = inject(TranslocoLocaleService);
    private destroyRef = inject(DestroyRef);
    private realtimeRefresh = inject(RealtimeRefreshCoordinator);
    private readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();
    private statsQuery = injectStatsQuery();
    protected readonly breakdownRequest = this.statsQuery.reportRequest;

    protected stats = this.statsQuery.stats;
    protected isStatsLoading = this.statsQuery.isLoading;
    protected readonly paidSignals = computed(() => {
        const stats = this.stats();
        const measured = stats?.paid_signal_measured_sessions;
        const observed = stats?.paid_signal_sessions;
        if (this.statsQuery.blockingFailed() || measured == null || observed == null) return null;
        return { measured, observed, unobserved: measured - observed };
    });
    protected readonly seriesRange = this.statsQuery.currentRange;
    protected readonly comparisonRange = this.statsQuery.comparisonRange;
    protected readonly kpiUpdateKey = signal(0);
    protected isRefreshing = computed(() => this.isStatsLoading());
    protected readonly isShortRange = computed(() => isIntradayPeriod(this.statsQuery.currentRange()));
    protected activeFilters = signal<MetricFilter[]>([]);
    protected readonly scopeChips = computed<FilterScopeChip[]>(() => {
        this.activeLanguage();
        const selected = this.reportRange.selectedRange();
        const customDates = this.reportRange.customRangeDates();
        const label =
            selected.value === 'custom' && customDates?.[0] && customDates?.[1]
                ? new Intl.DateTimeFormat(this.localeService.getLocale(), { month: 'short', day: 'numeric' }).formatRange(customDates[0], customDates[1])
                : translateRangeLabel(this.transloco, selected.value);
        return [{ key: 'window:range', label, icon: 'pi-calendar' }];
    });
    protected readonly filterChips = computed<FilterChipItem[]>(() => {
        this.activeLanguage();
        return this.activeFilters().map((filter) => ({
            key: `${filter.type}:${filter.value}`,
            label: this.filterLabel(filter),
            remove: () => this.removeFilter(filter.type, filter.value)
        }));
    });

    protected readonly utmSeriesData = computed<SeriesChartPoint[]>(() => {
        const chartData = this.stats()?.chart_data ?? [];
        return chartData.map((point) => ({
            time: point.time,
            pageviews: point.pageviews,
            visitors: point.visitors
        }));
    });
    protected readonly utmComparisonSeriesData = computed<SeriesChartPoint[]>(() => {
        const chartData = this.stats()?.comparison?.chart_data ?? [];
        return chartData.map((point) => ({
            time: point.time,
            pageviews: point.pageviews,
            visitors: point.visitors
        }));
    });
    protected readonly utmSeriesConfig = computed<SeriesDefinition[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'pageviews',
                label: this.transloco.translate('dashboard.kpis.pageviews'),
                color: '#6366f1',
                gradientFrom: 'rgba(99, 102, 241, 0.5)',
                gradientTo: 'rgba(99, 102, 241, 0.0)'
            },
            {
                key: 'visitors',
                label: this.transloco.translate('dashboard.traffic.visitors'),
                color: '#14b8a6',
                gradientFrom: 'rgba(20, 184, 166, 0.5)',
                gradientTo: 'rgba(20, 184, 166, 0.0)'
            }
        ];
    });
    protected readonly utmKpis = computed<KpiComparisonCard[]>(() => {
        this.activeLanguage();
        const stats = this.stats();
        const cmp = stats?.comparison;
        const period = this.comparisonRange();
        const loading = this.isStatsLoading();
        const updateKey = this.kpiUpdateKey();

        return [
            {
                id: 'campaign',
                label: this.transloco.translate('utm.kpis.campaign'),
                value: stats?.utm_campaign_hits ?? 0,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold',
                previous: kpiBaseline(period, cmp?.utm_campaign_hits)
            },
            {
                id: 'content',
                label: this.transloco.translate('utm.kpis.content'),
                value: stats?.utm_content_hits ?? 0,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold',
                previous: kpiBaseline(period, cmp?.utm_content_hits)
            },
            {
                id: 'medium',
                label: this.transloco.translate('utm.kpis.medium'),
                value: stats?.utm_medium_hits ?? 0,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold',
                previous: kpiBaseline(period, cmp?.utm_medium_hits)
            },
            {
                id: 'source',
                label: this.transloco.translate('utm.kpis.source'),
                value: stats?.utm_source_hits ?? 0,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold',
                previous: kpiBaseline(period, cmp?.utm_source_hits)
            },
            {
                id: 'term',
                label: this.transloco.translate('utm.kpis.term'),
                value: stats?.utm_term_hits ?? 0,
                loading,
                updateKey,
                valueClass: 'text-2xl xl:text-3xl font-bold',
                previous: kpiBaseline(period, cmp?.utm_term_hits)
            }
        ];
    });
    protected readonly metricCardTabs = computed<MetricCardGroupTab<MetricFilterType>[]>(() => {
        this.activeLanguage();
        const stats = this.stats();
        const loading = this.isStatsLoading();
        return [
            {
                id: 'acquisition',
                label: this.transloco.translate('common.metricGroups.acquisition'),
                icon: 'pi-link',
                cards: [
                    {
                        id: 'campaigns',
                        title: this.transloco.translate('utm.metrics.topCampaigns'),
                        icon: 'pi-tag',
                        data: stats?.top_utm_campaigns ?? [],
                        shareTotal: stats?.utm_campaign_hits,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('utm_campaign'),
                        dimension: 'utm_campaign',
                        filterType: 'utm_campaign'
                    },
                    {
                        id: 'sources',
                        title: this.transloco.translate('utm.metrics.topSources'),
                        icon: 'pi-link',
                        data: stats?.top_utm_sources ?? [],
                        shareTotal: stats?.utm_source_hits,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('utm_source'),
                        dimension: 'utm_source',
                        filterType: 'utm_source'
                    },
                    {
                        id: 'mediums',
                        title: this.transloco.translate('utm.metrics.topMediums'),
                        icon: 'pi-send',
                        data: stats?.top_utm_mediums ?? [],
                        shareTotal: stats?.utm_medium_hits,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('utm_medium'),
                        dimension: 'utm_medium',
                        filterType: 'utm_medium'
                    },
                    {
                        id: 'contents',
                        title: this.transloco.translate('utm.metrics.topContents'),
                        icon: 'pi-file',
                        data: stats?.top_utm_contents ?? [],
                        shareTotal: stats?.utm_content_hits,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('utm_content'),
                        dimension: 'utm_content',
                        filterType: 'utm_content'
                    },
                    {
                        id: 'terms',
                        title: this.transloco.translate('utm.metrics.topTerms'),
                        icon: 'pi-search',
                        data: stats?.top_utm_terms ?? [],
                        shareTotal: stats?.utm_term_hits,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('utm_term'),
                        dimension: 'utm_term',
                        filterType: 'utm_term'
                    }
                ]
            }
        ];
    });

    constructor() {
        effect(() => {
            const site = this.siteService.activeSite();
            const dates = this.getCurrentDateRange();
            const filters = this.activeFilters();
            if (!site || !dates) {
                return;
            }
            this.loadStats(site.id, dates.from, dates.to, filters);
        });
        const refreshKey = signal(0);
        refreshWhenIdle(
            refreshKey,
            () => this.statsQuery.isLoading() || this.statsQuery.isBackgroundRefreshing(),
            () => this.refreshStats('background')
        );
        this.realtimeRefresh.registerSignalUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: REALTIME_TRAFFIC_KINDS,
            enabled: () => !!this.siteService.activeSite() && !!this.getCurrentDateRange(),
            signal: refreshKey,
            refreshDuringBursts: true,
            debounceMs: 700
        });
    }

    protected refreshStats(mode: StatsQueryMode = 'blocking') {
        const site = this.siteService.activeSite();
        const dates = this.getCurrentDateRange();
        if (!site || !dates) {
            return;
        }
        this.loadStats(site.id, dates.from, dates.to, this.activeFilters(), mode);
    }

    private loadStats(siteId: string, from: string, to: string, filters: MetricFilter[], mode: StatsQueryMode = 'blocking') {
        const effectiveMode = mode === 'background' && this.stats() && !this.isStatsLoading() ? 'background' : 'blocking';
        this.statsQuery.load({
            siteId,
            from,
            to,
            filters,
            view: 'utm',
            mode: effectiveMode,
            onSuccess: effectiveMode === 'background' ? () => this.kpiUpdateKey.update((key) => key + 1) : undefined
        });
    }

    protected applyMetricFilter(type: MetricFilterType, metric: { name: string }) {
        this.activeFilters.update((filters) => toggleDimensionFilter(filters, type, metric.name));
    }

    protected onMetricCardClick(event: MetricCardGroupRowClick): void {
        this.applyMetricFilter(event.filterType as MetricFilterType, event.metric);
    }

    protected clearFilter() {
        this.activeFilters.set([]);
    }

    protected removeFilter(type: MetricFilterType, value: string) {
        this.activeFilters.update((filters) => filters.filter((filter) => !(filter.type === type && filter.value === value)));
    }

    protected activeFilterValue(type: MetricFilterType): string | null {
        return this.activeFilters().find((filter) => filter.type === type)?.value ?? null;
    }

    private filterLabel(filter: MetricFilter): string {
        switch (filter.type) {
            case 'utm_campaign':
                return this.transloco.translate('utm.filters.campaign', {
                    value: filter.value
                });
            case 'utm_content':
                return this.transloco.translate('utm.filters.content', {
                    value: filter.value
                });
            case 'utm_medium':
                return this.transloco.translate('utm.filters.medium', {
                    value: filter.value
                });
            case 'utm_source':
                return this.transloco.translate('utm.filters.source', {
                    value: filter.value
                });
            case 'utm_term':
                return this.transloco.translate('utm.filters.term', {
                    value: filter.value
                });
            default:
                return `${filter.type}: ${filter.value}`;
        }
    }

    private getCurrentDateRange() {
        return this.reportRange.currentDateRange();
    }
}
