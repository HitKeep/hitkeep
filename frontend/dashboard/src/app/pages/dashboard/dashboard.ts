import { Component, DOCUMENT, effect, inject, signal, computed, ChangeDetectionStrategy, DestroyRef, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { toggleDimensionFilter } from '@core/analytics/filter-utils';
import { injectActiveLang } from '@core/i18n/active-lang';
import { finalize } from 'rxjs';
import { TranslocoService } from '@jsverse/transloco';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
// OptimusUI
import { CardModule } from '@openng/optimus-ui/card';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { ProgressBarModule } from '@openng/optimus-ui/progressbar';
import { TooltipModule } from '@openng/optimus-ui/tooltip';
// Features
import { SiteService } from '@features/sites/services/site.service';
import { injectStatsQuery, type StatsQueryMode } from '@features/analytics/services/stats-query';
import { injectAIActivityQuery, type AIActivityQueryMode } from '@features/analytics/services/ai-activity-query';
import { TrafficRecordsCard } from '@features/hits/components/traffic-records-card';
import { RealtimeRefreshCoordinator, refreshWhenIdle } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_ALL_ANALYTICS_KINDS } from '@services/realtime.service';
import { TrafficChart } from '@features/analytics/components/traffic-chart';
import { MetricCardGroup, MetricCardGroupAction, MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import { SearchConsoleDrilldown } from '@features/analytics/components/search-console-drilldown';
import { FUNNEL_BREAKDOWN_DIMENSIONS, type Funnel, type GoalStats, type MetricStat, type SiteStats } from '@models/analytics.types';
import type { ConversionSubject } from '@features/analytics/models/conversion-subject';
import { WorkflowProgress, type WorkflowProgressStep } from '@components/workflow-progress/workflow-progress';
import { ExportSplitButton, ExportStatusBanner } from '@components/export-split-button/export-split-button';
import { FilterChipItem, FilterChipRow, type FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { KPI_PERCENT_FORMAT, KPI_SHORT_DECIMAL_FORMAT } from '@features/analytics/components/kpi-card';
import { KpiComparisonCards } from '@features/analytics/components/kpi-comparison-cards';
import { kpiBaseline, type KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { buildTakeoutExportFilename, DEFAULT_HITS_EXPORT_FORMAT, TakeoutExportFormat, withTakeoutExportFormat } from '@core/export/export-formats';
import { isIntradayPeriod, isPreviousPeriod, resolveComparison } from '@core/analytics/comparison-period';
import { aiFilterChipLabel } from '@features/analytics/ai-category-labels';
import { buildAIMetricCardTabs } from '@features/analytics/ai-metric-cards';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { AddSiteDialog } from '@features/sites/components/add-site-dialog';
import { TeamService } from '@services/team.service';
import { OnboardingService, OnboardingStep } from '@services/onboarding.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { translateRangeLabel } from '@components/range-toolbar/range-labels';
import { type ReportWindow, reportWindowBounds } from '@components/range-toolbar/range-options';
import { AccessService } from '@services/access.service';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { NavigationNoticeService } from '@services/navigation-notice.service';

import { EntryJourneysCard } from '@features/analytics/components/entry-journeys-card';
import { EarlyWarningStrip } from '@features/analytics/components/early-warning-strip';
const DASHBOARD_FILTER_TYPES = [...FUNNEL_BREAKDOWN_DIMENSIONS, 'path', 'referrer', 'city', 'provider', 'asn', 'language', 'ai_bot', 'ai_bot_category'] as const;
type MetricFilterType = (typeof DASHBOARD_FILTER_TYPES)[number];
type DashboardMetricAction = MetricFilterType | ConversionSubject['kind'];
interface MetricFilter {
    type: MetricFilterType;
    value: string;
}
interface DashboardReportRequest {
    siteId: string;
    window: ReportWindow;
    filters: MetricFilter[];
    subject: { kind: ConversionSubject['kind']; id: string } | null;
}
type KpiMetricID = 'live_visitors' | 'total_pageviews' | 'unique_sessions' | 'bounce_rate' | 'avg_session_duration' | 'pages_per_session';
interface KpiCardData extends KpiComparisonCard {
    id: KpiMetricID;
    valueClass: string;
}
@Component({
    selector: 'app-dashboard',
    imports: [
        TranslocoPipe,
        CardModule,
        ButtonModule,
        MessageModule,
        ProgressBarModule,
        TooltipModule,
        WorkflowProgress,
        ReportRangeToolbar,
        ExportSplitButton,
        ExportStatusBanner,
        FilterChipRow,
        KpiComparisonCards,
        TrafficChart,
        MetricCardGroup,
        SearchConsoleDrilldown,
        EntryJourneysCard,
        EarlyWarningStrip,
        AddSiteDialog,
        TrafficRecordsCard
    ],
    templateUrl: './dashboard.html',
    styleUrl: './dashboard.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class Dashboard {
    protected siteService = inject(SiteService);
    private shareService = inject(ShareService);
    protected readonly embed = inject(EmbedService);
    private teamService = inject(TeamService);
    private takeoutDownloadService = inject(TakeoutDownloadService);
    private localeService = inject(TranslocoLocaleService);
    private transloco = inject(TranslocoService);
    private destroyRef = inject(DestroyRef);
    private router = inject(Router);
    private route = inject(ActivatedRoute);
    protected onboarding = inject(OnboardingService);
    private realtimeRefresh = inject(RealtimeRefreshCoordinator);
    private access = inject(AccessService);
    private navigationNotice = inject(NavigationNoticeService);
    protected readonly reportRange = injectReportRange();
    private readonly document = inject(DOCUMENT);
    protected readonly liveMonitor = signal(false);
    protected readonly dashboardWindow = computed<ReportWindow | null>(() => (this.liveMonitor() ? '5m' : this.reportRange.window()));
    private reportLinkApplied = false;
    private readonly activeLanguage = injectActiveLang();
    private statsQuery = injectStatsQuery();
    protected readonly breakdownRequest = this.statsQuery.reportRequest;
    private aiActivityQuery = injectAIActivityQuery();
    private validationRequestKey: string | null = null;
    private validationAfterResultSequence = 0;
    protected isShareMode = computed(() => this.shareService.isShareMode() || this.embed.isEmbedMode());
    protected trafficShareToken = computed(() => this.shareService.token());
    protected stats = this.statsQuery.stats;
    protected isStatsLoading = this.statsQuery.isLoading;
    protected aiActivity = this.aiActivityQuery.report;
    protected isAIActivityLoading = this.aiActivityQuery.isLoading;
    protected readonly seriesRange = this.statsQuery.currentRange;
    protected readonly comparisonRange = this.statsQuery.comparisonRange;
    protected readonly explicitComparison = computed(() => !!this.comparisonRange() && !isPreviousPeriod(this.seriesRange(), this.comparisonRange()));
    protected readonly kpiUpdateKey = signal(0);
    protected selectedConversion = signal<ConversionSubject | null>(null, {
        equal: (a, b) => a?.kind === b?.kind && a?.id === b?.id && a?.name === b?.name
    });
    private requestedConversion = signal<{ kind: ConversionSubject['kind']; id: string } | null>(null, {
        equal: (a, b) => a?.kind === b?.kind && a?.id === b?.id
    });
    private conversionSiteId: string | null = null;
    protected searchConsoleRefreshKey = signal(0);
    protected isAddSiteVisible = signal(false);
    protected searchConsoleDateRange = computed(() => (this.liveMonitor() ? null : this.getCurrentDateRange()));
    protected searchConsoleFilters = computed(() => ({
        path: this.activeFilterValue('path'),
        country: this.activeFilterValue('country'),
        device: this.activeFilterValue('device')
    }));
    protected siteDomain = computed(() => this.siteService.activeSite()?.domain ?? null);
    protected emptyTeamName = computed(() => this.teamService.activeTeam()?.name ?? null);
    protected activeFilters = signal<MetricFilter[]>([]);
    protected trafficRefreshKey = signal(0);
    private readonly realtimeRefreshKey = signal(0);
    protected trafficGoalIds = computed(() => {
        const subject = this.requestedConversion();
        return subject?.kind === 'goal' ? [subject.id] : [];
    });
    protected trafficFunnelIds = computed(() => {
        const subject = this.requestedConversion();
        return subject?.kind === 'funnel' ? [subject.id] : [];
    });
    protected readonly reportRequest = computed<DashboardReportRequest | null>(
        () => {
            const site = this.siteService.activeSite();
            const window = this.dashboardWindow();
            if (!site || !window) return null;
            return {
                siteId: site.id,
                window,
                filters: this.activeFilters(),
                subject: this.requestedConversion()
            };
        },
        { equal: (a, b) => JSON.stringify(a) === JSON.stringify(b) }
    );
    protected hasFilters = computed(() => this.activeFilters().length > 0 || this.selectedConversion() !== null);
    protected canManageConversions = computed(() => {
        const site = this.siteService.activeSite();
        return !this.isShareMode() && !!site && this.access.canSite(site.id, SITE_CAPABILITIES.manageGoals);
    });
    protected isExportingFiltered = signal(false);
    protected filteredExportState = signal<'idle' | 'success' | 'error'>('idle');
    protected scopeChips = computed<FilterScopeChip[]>(() => {
        this.activeLanguage();
        if (this.liveMonitor()) {
            return [{ key: 'window:live', label: this.transloco.translate('dashboard.liveWindow'), live: true }];
        }
        const chips: FilterScopeChip[] = [];
        const selected = this.reportRange.selectedRange();
        const customDates = this.reportRange.customRangeDates();
        let rangeLabel: string;
        if (selected.value === 'custom' && customDates?.[0] && customDates?.[1]) {
            const formatter = new Intl.DateTimeFormat(this.localeService.getLocale(), { month: 'short', day: 'numeric' });
            rangeLabel = formatter.formatRange(customDates[0], customDates[1]);
        } else {
            rangeLabel = translateRangeLabel(this.transloco, selected.value);
        }
        chips.push({ key: 'window:range', label: rangeLabel, icon: 'pi-calendar' });
        const cmp = this.reportRange.comparison();
        if (cmp.mode === 'same_weekday') {
            chips.push({ key: 'window:compare', label: `${this.transloco.translate('comparison.vsLabel')} ${this.transloco.translate('comparison.same_weekday')}`, icon: 'pi-arrow-right-arrow-left' });
        } else if (cmp.mode === 'custom' && cmp.customCompareDates?.[0]) {
            const formatter = new Intl.DateTimeFormat(this.localeService.getLocale(), { month: 'short', day: 'numeric' });
            const range = formatter.formatRange(cmp.customCompareDates[0], cmp.customCompareDates[1] ?? cmp.customCompareDates[0]);
            chips.push({ key: 'window:compare', label: `${this.transloco.translate('comparison.vsLabel')} ${range}`, icon: 'pi-arrow-right-arrow-left' });
        }
        return chips;
    });
    protected filterChips = computed<FilterChipItem[]>(() => {
        this.activeLanguage();
        const chips = this.activeFilters().map((filter) => ({
            key: `${filter.type}:${filter.value}`,
            label: this.filterLabel(filter),
            remove: () => this.removeFilter(filter.type, filter.value)
        }));
        const subject = this.selectedConversion();
        if (subject) {
            chips.unshift({
                key: `${subject.kind}:${subject.id}`,
                label: this.scopedAIHitLabel(this.transloco.translate(`dashboard.conversions.filters.${subject.kind}`, { name: subject.name }), true),
                remove: () => this.clearConversionSubject()
            });
        }
        return chips;
    });
    protected readonly metricCardTabs = computed<MetricCardGroupTab<DashboardMetricAction>[]>(() => {
        this.activeLanguage();
        const stats = this.stats();
        const loading = this.isStatsLoading();
        const siteDomain = this.siteDomain();
        return [
            {
                id: 'content',
                label: this.transloco.translate('common.metricGroups.content'),
                icon: 'pi-file',
                cards: [
                    {
                        id: 'top-pages',
                        title: this.transloco.translate('common.metrics.topPages'),
                        icon: 'pi-file',
                        data: stats?.top_pages ?? [],
                        linkMode: 'path',
                        siteDomain,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('path'),
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'page',
                        filterType: 'path'
                    },
                    {
                        id: 'landing-pages',
                        title: this.transloco.translate('common.metrics.landingPages'),
                        icon: 'pi-sign-in',
                        data: stats?.top_landing_pages ?? [],
                        linkMode: 'path',
                        siteDomain,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('path'),
                        breakdownTotal: stats?.unique_sessions,
                        dimension: 'landing',
                        filterType: 'path'
                    },
                    {
                        id: 'exit-pages',
                        title: this.transloco.translate('common.metrics.exitPages'),
                        icon: 'pi-sign-out',
                        data: stats?.top_exit_pages ?? [],
                        linkMode: 'path',
                        siteDomain,
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('path'),
                        breakdownTotal: stats?.unique_sessions,
                        dimension: 'exit',
                        filterType: 'path'
                    },
                    ...this.visibleTimeCards(stats, loading)
                ]
            },
            {
                id: 'acquisition',
                label: this.transloco.translate('common.metricGroups.acquisition'),
                icon: 'pi-link',
                cards: [
                    {
                        id: 'sources',
                        title: this.transloco.translate('common.metrics.topSources'),
                        icon: 'pi-link',
                        data: stats?.top_referrers ?? [],
                        linkMode: 'url',
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('referrer'),
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'referrer',
                        filterType: 'referrer'
                    }
                ]
            },
            ...buildAIMetricCardTabs(this.transloco, stats, this.aiActivity(), loading, this.isAIActivityLoading(), (type) => this.activeFilterValue(type)),
            {
                id: 'audience',
                label: this.transloco.translate('common.metricGroups.audience'),
                icon: 'pi-users',
                cards: [
                    {
                        id: 'devices',
                        title: this.transloco.translate('common.metrics.devices'),
                        icon: 'pi-mobile',
                        data: stats?.top_devices ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('device'),
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'device',
                        filterType: 'device'
                    },
                    {
                        id: 'browsers',
                        title: this.transloco.translate('common.metrics.browsers'),
                        icon: 'pi-globe',
                        data: stats?.top_browsers ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('browser'),
                        showBrowserIcons: true,
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'browser',
                        filterType: 'browser'
                    },
                    {
                        id: 'languages',
                        title: this.transloco.translate('common.metrics.languages'),
                        icon: 'pi-language',
                        data: stats?.top_languages ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('language'),
                        showLanguageFlags: true,
                        showLanguageNames: true,
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'language',
                        filterType: 'language'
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
                        title: this.transloco.translate('common.metrics.countries'),
                        icon: 'pi-map',
                        data: stats?.top_countries ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('country'),
                        showCountryFlags: true,
                        showCountryNames: true,
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'country',
                        filterType: 'country'
                    },
                    {
                        id: 'cities',
                        title: this.transloco.translate('common.metrics.cities'),
                        icon: 'pi-map-marker',
                        data: stats?.top_cities ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('city'),
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'city',
                        filterType: 'city'
                    },
                    {
                        id: 'providers',
                        title: this.transloco.translate('common.metrics.providers'),
                        icon: 'pi-server',
                        data: stats?.top_providers ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('provider'),
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'provider',
                        filterType: 'provider'
                    },
                    {
                        id: 'asns',
                        title: this.transloco.translate('common.metrics.asns'),
                        icon: 'pi-sitemap',
                        data: stats?.top_asns ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeFilterValue('asn'),
                        breakdownTotal: stats?.total_pageviews,
                        dimension: 'asn',
                        filterType: 'asn'
                    }
                ]
            },
            {
                id: 'conversions',
                label: this.transloco.translate('dashboard.conversions.title'),
                icon: 'pi-chart-line',
                cards: [
                    {
                        id: 'goals',
                        title: this.transloco.translate('goals.list.title'),
                        data:
                            stats?.goals.map((goal) => ({
                                key: goal.goal_id,
                                name: goal.name,
                                value: goal.conversions,
                                shareLabel: `${this.localeService.localizeNumber(goal.conversion_rate, 'decimal', undefined, { maximumFractionDigits: 1 })}%`,
                                detailsHref: `/goals?goal=${encodeURIComponent(goal.goal_id)}`,
                                detailsAriaLabel: this.transloco.translate('goals.list.detailsAria', { name: goal.name })
                            })) ?? [],
                        linkMode: 'details',
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.selectedConversion()?.kind === 'goal' ? this.selectedConversion()?.id : null,
                        filterType: 'goal',
                        actionId: this.canManageConversions() ? 'goal' : undefined,
                        actionLabel: this.canManageConversions() ? this.transloco.translate('goals.list.createAction') : undefined
                    },
                    {
                        id: 'funnels',
                        title: this.transloco.translate('funnels.list.title'),
                        data:
                            stats?.funnels.map((funnel) => ({
                                key: funnel.id,
                                name: funnel.name,
                                value: funnel.steps.length,
                                valueLabel: this.transloco.translate('funnels.list.stepsCount', { count: funnel.steps.length }),
                                detailsHref: `/funnels?funnel=${encodeURIComponent(funnel.id)}`,
                                detailsAriaLabel: this.transloco.translate('funnels.list.detailsAria', { name: funnel.name })
                            })) ?? [],
                        linkMode: 'details',
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.selectedConversion()?.kind === 'funnel' ? this.selectedConversion()?.id : null,
                        showShare: false,
                        filterType: 'funnel',
                        actionId: this.canManageConversions() ? 'funnel' : undefined,
                        actionLabel: this.canManageConversions() ? this.transloco.translate('funnels.list.createAction') : undefined
                    }
                ]
            }
        ];
    });
    protected readonly showOnboarding = computed(() => {
        const onboarding = this.onboarding.onboarding();
        return !this.isShareMode() && !!onboarding && !onboarding.dismissed && !onboarding.complete;
    });
    protected readonly checklistExpanded = signal(false);
    protected readonly onboardingSteps = computed(() => this.onboarding.onboarding()?.steps ?? []);
    protected readonly onboardingRailSteps = computed<WorkflowProgressStep[]>(() => {
        this.activeLanguage();
        const steps = this.onboardingSteps();
        const activeIndex = steps.findIndex((step) => !step.complete);
        return steps.map((step, index) => {
            const state: WorkflowProgressStep['state'] = step.complete ? 'complete' : index === activeIndex ? 'current' : 'pending';
            return {
                id: step.key,
                label: this.onboardingStepLabel(step),
                state
            };
        });
    });
    protected readonly currentOnboardingStep = computed(() => this.onboardingSteps().find((step) => !step.complete) ?? null);
    protected readonly onboardingProgress = computed(() => {
        const steps = this.onboardingSteps();
        return {
            complete: steps.filter((step) => step.complete).length,
            total: steps.length
        };
    });
    protected exportUrl(): string {
        const request = this.reportRequest();
        if (!request) return '';
        const params = new URLSearchParams({ ...reportWindowBounds(request.window) });
        for (const filter of request.filters) {
            params.append('filter', `${filter.type}:${filter.value}`);
        }
        const subject = request.subject;
        if (subject) params.append(`${subject.kind}_id`, subject.id);
        const shareToken = this.shareService.token();
        if (this.isShareMode() && shareToken) {
            return `/api/share/${encodeURIComponent(shareToken)}/sites/${request.siteId}/hits/export?${params.toString()}`;
        }
        return `/api/sites/${request.siteId}/hits/export?${params.toString()}`;
    }
    protected readonly kpiCards = computed<KpiCardData[]>(() => {
        this.activeLanguage();
        const stats = this.stats();
        const loading = this.isStatsLoading();
        const updateKey = this.kpiUpdateKey();
        const cmp = stats?.comparison;
        const previousPeriod = this.comparisonRange();
        const baseClass = 'text-2xl xl:text-3xl font-bold';
        const liveVisitors = stats?.live_visitors ?? 0;
        return [
            {
                id: 'live_visitors',
                toggle: { pressed: this.liveMonitor(), activate: () => this.liveMonitor.update((active) => !active) },
                label: this.transloco.translate('dashboard.kpis.liveVisitors'),
                value: stats ? liveVisitors : '—',
                loading,
                updateKey,
                valueClass: liveVisitors > 0 ? `${baseClass} text-green-600 dark:text-green-400` : baseClass
            },
            {
                id: 'total_pageviews',
                label: this.transloco.translate('dashboard.kpis.pageviews'),
                value: stats?.total_pageviews ?? '—',
                previous: kpiBaseline(previousPeriod, cmp?.total_pageviews),
                loading,
                updateKey,
                valueClass: baseClass
            },
            {
                id: 'unique_sessions',
                label: this.transloco.translate('dashboard.kpis.uniqueSessions'),
                value: stats?.unique_sessions ?? '—',
                previous: kpiBaseline(previousPeriod, cmp?.unique_sessions),
                loading,
                updateKey,
                valueClass: baseClass
            },
            {
                id: 'bounce_rate',
                label: this.transloco.translate('dashboard.kpis.bounceRate'),
                value: stats?.bounce_rate ?? '—',
                previous: kpiBaseline(previousPeriod, cmp?.bounce_rate),
                loading,
                updateKey,
                valueClass: baseClass,
                format: KPI_PERCENT_FORMAT,
                suffix: '%',
                invertDelta: true
            },
            {
                id: 'avg_session_duration',
                label: this.transloco.translate('dashboard.kpis.avgDuration'),
                value: stats?.avg_session_duration ?? '—',
                previous: kpiBaseline(previousPeriod, cmp?.avg_session_duration),
                loading,
                updateKey,
                valueClass: baseClass,
                duration: true
            },
            {
                id: 'pages_per_session',
                label: this.transloco.translate('dashboard.kpis.pagesPerSession'),
                value: stats?.pages_per_session ?? '—',
                previous: kpiBaseline(previousPeriod, cmp?.pages_per_session),
                loading,
                updateKey,
                valueClass: baseClass,
                format: KPI_SHORT_DECIMAL_FORMAT
            }
        ];
    });

    protected readonly isShortRange = computed(() => isIntradayPeriod(this.statsQuery.currentRange()) && (!this.comparisonRange() || isIntradayPeriod(this.comparisonRange())));

    private visibleTimeCards(stats: SiteStats | null, loading: boolean) {
        if (this.isShareMode()) return [];
        const data = [];
        if (stats?.median_visible_ms != null) {
            data.push(this.visibleDurationRow(this.transloco.translate('common.metrics.allMatchingPages'), stats.median_visible_ms));
            for (const page of stats.top_visible_time_pages ?? []) {
                if (page.median_visible_ms != null) data.push(this.visibleDurationRow(page.path, page.median_visible_ms));
            }
        }
        return [{ id: 'visible-time', title: this.transloco.translate('common.metrics.medianVisibleTime'), data, showShare: false, isLoading: loading }];
    }

    private visibleDurationRow(name: string, milliseconds: number) {
        const value = Math.round(milliseconds / 1000);
        const minutes = Math.floor(value / 60);
        const valueLabel = this.transloco.translate(minutes > 0 ? 'common.durationMinutesSeconds' : 'common.durationSeconds', { minutes, seconds: value % 60 });
        return { name, value, valueLabel };
    }
    constructor() {
        let previousFilters: string[] = [];
        this.route.queryParamMap.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((params) => {
            const rawFilters = params.getAll('filter');
            if (rawFilters.length !== previousFilters.length || rawFilters.some((item, i) => item !== previousFilters[i])) {
                const filters = new Map<MetricFilterType, string>();
                for (const raw of rawFilters) {
                    const separator = raw.indexOf(':');
                    if (separator < 1) continue;
                    const type = DASHBOARD_FILTER_TYPES.find((allowed) => allowed === raw.slice(0, separator));
                    const value = raw.slice(separator + 1);
                    if (type && value.trim()) filters.set(type, value);
                }
                this.activeFilters.set(Array.from(filters, ([type, value]) => ({ type, value })));
                previousFilters = rawFilters;
            }
            const goalId = params.get('goal');
            const funnelId = params.get('funnel');
            this.requestedConversion.set(goalId ? { kind: 'goal', id: goalId } : funnelId ? { kind: 'funnel', id: funnelId } : null);
            if (goalId && funnelId) {
                void this.router.navigate([], { relativeTo: this.route, queryParams: { funnel: null }, queryParamsHandling: 'merge', replaceUrl: true });
            }
        });

        effect(() => {
            this.teamService.activeTeamId();
            if (!this.isShareMode()) untracked(() => this.refreshOnboarding());
        });

        effect(() => {
            if (this.reportLinkApplied) return;
            const siteID = this.route.snapshot.queryParamMap.get('site');
            const from = this.route.snapshot.queryParamMap.get('from');
            const to = this.route.snapshot.queryParamMap.get('to');
            const sites = this.siteService.sites();
            if (siteID && sites.length > 0) {
                const site = sites.find((candidate) => candidate.id === siteID);
                if (site) this.siteService.selectSite(site);
            }
            if (from && to) {
                const start = new Date(`${from}T00:00:00`);
                const end = new Date(`${to}T23:59:59.999`);
                if (!Number.isNaN(start.getTime()) && !Number.isNaN(end.getTime()) && start <= end) {
                    this.reportRange.selectRange({ value: { value: 'custom' }, customRange: [start, end] });
                }
            }
            if ((!siteID || sites.length > 0) && (!from || !to || this.reportRange.selectedRange().value === 'custom')) {
                this.reportLinkApplied = true;
            }
        });

        effect(() => {
            const site = this.siteService.activeSite();
            const request = this.reportRequest();
            this.reportRange.comparison();
            const siteId = site?.id ?? null;
            if (this.conversionSiteId && siteId !== this.conversionSiteId) {
                const hadConversion = this.requestedConversion() !== null;
                untracked(() => {
                    this.aiActivityQuery.clear();
                    this.clearConversionSubject();
                    // If there is no conversion chip to clear, no signal would
                    // cause this effect to run again for the new site. Start
                    // the activity and report requests here so a site switch
                    // cannot leave the previous site's report visible or skip
                    // the new site's cards.
                    if (!hadConversion) {
                        this.loadAIActivityForCurrentRange();
                        this.loadStatsForCurrentRange();
                    }
                });
                this.conversionSiteId = siteId;
                return;
            }
            this.conversionSiteId = siteId;
            if (request) {
                untracked(() => {
                    this.loadStats(request);
                    this.loadAIActivity(request);
                });
            } else {
                untracked(() => this.aiActivityQuery.clear());
            }
        });

        effect(() => {
            const request = this.requestedConversion();
            const stats = this.stats();
            const result = this.statsQuery.lastResult();
            const requestKey = request ? `${request.kind}:${request.id}` : null;
            if (!request || !stats || this.isStatsLoading() || this.validationRequestKey !== requestKey || !result || result.sequence <= this.validationAfterResultSequence) return;
            const subject = request.kind === 'goal' ? stats.goals.find((goal) => goal.goal_id === request.id) : stats.funnels.find((funnel) => funnel.id === request.id);
            if (!subject) {
                this.selectedConversion.set(null);
                this.requestedConversion.set(null);
                this.navigationNotice.show('dashboard.conversions.invalidSubject', { preserveNextNavigation: true });
                void this.router.navigate([], { relativeTo: this.route, queryParams: { goal: null, funnel: null }, queryParamsHandling: 'merge', replaceUrl: true });
                return;
            }
            const selected = this.selectedConversion();
            if (selected?.kind !== request.kind || selected.id !== request.id || selected.name !== subject.name) {
                this.selectedConversion.set({ kind: request.kind, id: request.id, name: subject.name });
            }
        });

        effect((onCleanup) => {
            if (!this.liveMonitor() || !this.siteService.activeSite()) return;
            const tick = setInterval(() => {
                if (this.document.visibilityState !== 'hidden') this.refreshRealtimeData();
            }, 15_000);
            onCleanup(() => clearInterval(tick));
        });

        refreshWhenIdle(
            this.realtimeRefreshKey,
            () => this.statsQuery.isLoading() || this.statsQuery.isBackgroundRefreshing(),
            () => this.loadStatsForCurrentRange('background')
        );
        refreshWhenIdle(
            this.realtimeRefreshKey,
            () => this.aiActivityQuery.isFetching(),
            () => this.loadAIActivityForCurrentRange('background')
        );
        this.realtimeRefresh.registerUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: REALTIME_ALL_ANALYTICS_KINDS,
            enabled: () => !!this.siteService.activeSite() && !!this.getCurrentDateRange(),
            refresh: () => this.refreshRealtimeData(),
            refreshDuringBursts: true,
            debounceMs: 600
        });
    }

    refreshAll() {
        this.loadStatsForCurrentRange();
        this.loadAIActivityForCurrentRange();
        this.trafficRefreshKey.update((key) => key + 1);
        this.refreshOnboarding();
        this.searchConsoleRefreshKey.update((key) => key + 1);
    }

    private refreshOnboarding() {
        if (this.isShareMode()) {
            return;
        }
        this.onboarding
            .load()
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({ error: () => undefined });
    }

    protected dismissOnboarding() {
        this.onboarding
            .dismiss()
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({ error: () => undefined });
    }

    protected onboardingStepLabel(step: OnboardingStep): string {
        this.activeLanguage();
        return this.transloco.translate(`dashboard.onboarding.steps.${step.key}`);
    }

    protected onboardingStepAction(step: OnboardingStep): string {
        this.activeLanguage();
        const key = `dashboard.onboarding.actions.${step.key}`;
        const label = this.transloco.translate(key);
        return label === key ? this.transloco.translate('common.actions.open') : label;
    }

    protected readonly intents = ['referrals', 'conversions', 'portfolio', 'plausible_migration'];
    protected readonly savingIntent = signal(false);
    protected chooseIntent(intent: string) {
        this.savingIntent.set(true);
        this.onboarding
            .chooseIntent(this.onboarding.onboarding()?.intent === intent ? '' : intent)
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.savingIntent.set(false))
            )
            .subscribe({ next: () => this.refreshOnboarding(), error: () => this.intentFailed.set(true) });
        this.intentFailed.set(false);
    }
    protected readonly intentFailed = signal(false);

    protected selectOnboardingStep(id: string) {
        const step = this.onboardingSteps().find((candidate) => candidate.key === id && !candidate.complete);
        if (step) this.runOnboardingAction(step);
    }

    protected runOnboardingAction(step: OnboardingStep) {
        switch (step.key) {
            case 'create_site':
                this.isAddSiteVisible.set(true);
                break;
            case 'connect_agent':
                void this.router.navigate(['/integration/assistants']);
                break;
            case 'verify_tracking':
            case 'automatic_events': {
                const site = this.siteService.sites().find((candidate) => candidate.id === step.site_id);
                if (site) this.siteService.selectSite(site);
                const siteID = step.site_id ?? this.siteService.activeSite()?.id;
                if (siteID) {
                    void this.router.navigate(['/sites', siteID, 'settings', 'tracking']);
                } else {
                    this.isAddSiteVisible.set(true);
                }
                break;
            }
            case 'import_plausible':
            case 'create_goal': {
                const site = this.siteService.sites().find((item) => item.id === step.site_id);
                if (site) this.siteService.selectSite(site);
                void this.router.navigate([step.key === 'create_goal' ? '/goals' : '/import-export/import']);
                break;
            }
            case 'invite_teammate':
                void this.router.navigate(['/admin/team/members/invite']);
                break;
            case 'schedule_report':
                void this.router.navigate(['/settings/reports']);
                break;
        }
    }

    protected onRecentHitFilter({ type, value }: MetricFilter) {
        this.activeFilters.update((filters) => toggleDimensionFilter(filters, type, value));
    }

    protected onMetricCardClick(event: MetricCardGroupRowClick): void {
        if (event.filterType === 'goal') {
            const goal = this.stats()?.goals.find((candidate) => candidate.goal_id === event.metric.key);
            if (goal) this.toggleGoal(goal);
            return;
        }
        if (event.filterType === 'funnel') {
            const funnel = this.stats()?.funnels.find((candidate) => candidate.id === event.metric.key);
            if (funnel) this.toggleFunnel(funnel);
            return;
        }
        this.applyMetricFilter(event.filterType as MetricFilterType, event.metric);
    }

    protected onMetricCardAction(event: MetricCardGroupAction): void {
        if (event.actionId === 'goal' || event.actionId === 'funnel') {
            this.openConversionCreate(event.actionId);
        }
    }

    private refreshRealtimeData() {
        this.realtimeRefreshKey.update((key) => key + 1);
        this.trafficRefreshKey.update((key) => key + 1);
        if (!this.liveMonitor() && (this.onboarding.onboarding() === null || this.showOnboarding())) {
            this.refreshOnboarding();
        }
    }

    private loadStatsForCurrentRange(mode: StatsQueryMode = 'blocking') {
        const request = this.reportRequest();
        if (!request) return;
        this.loadStats(request, mode);
    }

    private loadAIActivityForCurrentRange(mode: AIActivityQueryMode = 'blocking') {
        const request = this.reportRequest();
        if (!request) {
            this.aiActivityQuery.clear();
            return;
        }
        this.loadAIActivity(request, mode);
    }

    private loadStats(request: DashboardReportRequest, mode: StatsQueryMode = 'blocking') {
        this.validationRequestKey = request.subject ? `${request.subject.kind}:${request.subject.id}` : null;
        this.validationAfterResultSequence = this.statsQuery.lastResult()?.sequence ?? 0;
        const effectiveMode = mode === 'background' && this.stats() && !this.isStatsLoading() ? 'background' : 'blocking';
        const period = reportWindowBounds(request.window);
        this.statsQuery.load({
            siteId: request.siteId,
            ...period,
            comparison: request.window === '5m' ? null : resolveComparison(period, this.reportRange.comparison(), request.window === 'today'),
            filters: request.filters,
            goalIds: request.subject?.kind === 'goal' ? [request.subject.id] : [],
            funnelIds: request.subject?.kind === 'funnel' ? [request.subject.id] : [],
            mode: effectiveMode,
            onSuccess: effectiveMode === 'background' ? () => this.kpiUpdateKey.update((key) => key + 1) : undefined
        });
    }

    private loadAIActivity(request: DashboardReportRequest, mode: AIActivityQueryMode = 'blocking') {
        const effectiveMode: AIActivityQueryMode = mode === 'background' && this.aiActivity() && !this.isAIActivityLoading() ? 'background' : 'blocking';
        this.aiActivityQuery.load(
            {
                siteId: request.siteId,
                ...reportWindowBounds(request.window),
                filters: request.filters,
                goalIds: request.subject?.kind === 'goal' ? [request.subject.id] : [],
                funnelIds: request.subject?.kind === 'funnel' ? [request.subject.id] : []
            },
            effectiveMode
        );
    }

    protected getCurrentDateRange() {
        const window = this.dashboardWindow();
        return window && reportWindowBounds(window);
    }

    protected toggleGoal(goal: GoalStats) {
        this.setConversionSubject({ kind: 'goal', id: goal.goal_id, name: goal.name });
    }

    protected toggleFunnel(funnel: Funnel) {
        this.setConversionSubject({ kind: 'funnel', id: funnel.id, name: funnel.name });
    }

    protected openConversionCreate(kind: ConversionSubject['kind']) {
        void this.router.navigate([kind === 'goal' ? '/goals' : '/funnels'], { queryParams: { create: '1' } });
    }

    private setConversionSubject(subject: ConversionSubject) {
        const current = this.requestedConversion();
        if (current?.kind === subject.kind && current.id === subject.id) {
            this.clearConversionSubject();
            return;
        }
        this.selectedConversion.set(subject);
        this.requestedConversion.set({ kind: subject.kind, id: subject.id });
        void this.router.navigate([], {
            relativeTo: this.route,
            queryParams: { goal: subject.kind === 'goal' ? subject.id : null, funnel: subject.kind === 'funnel' ? subject.id : null },
            queryParamsHandling: 'merge',
            replaceUrl: true
        });
    }

    protected clearConversionSubject(clearRouteFilters = false) {
        if (this.selectedConversion()) this.selectedConversion.set(null);
        if (this.requestedConversion()) this.requestedConversion.set(null);
        const queryParams: Record<string, null> = { goal: null, funnel: null };
        if (clearRouteFilters && this.route.snapshot.queryParamMap.has('filter')) queryParams['filter'] = null;
        void this.router.navigate([], { relativeTo: this.route, queryParams, queryParamsHandling: 'merge', replaceUrl: true });
    }

    protected filterDimension(type: MetricFilterType, value: string) {
        this.activeFilters.update((filters) => toggleDimensionFilter(filters, type, value));
    }
    protected applyMetricFilter(type: MetricFilterType, metric: MetricStat) {
        this.filterDimension(type, metric.name);
    }

    protected clearFilter() {
        this.activeFilters.set([]);
        this.clearConversionSubject(true);
    }

    protected removeFilter(type: MetricFilterType, value: string) {
        const next = this.activeFilters().filter((filter) => !(filter.type === type && filter.value === value));
        this.activeFilters.set(next);
        if (!this.route.snapshot.queryParamMap.has('filter')) return;
        const encoded = next.map((filter) => `${filter.type}:${filter.value}`);
        void this.router.navigate([], {
            relativeTo: this.route,
            queryParams: { filter: encoded.length ? encoded : null },
            queryParamsHandling: 'merge',
            replaceUrl: true
        });
    }

    protected activeFilterValue(type: MetricFilterType): string | null {
        return this.activeFilters().find((filter) => filter.type === type)?.value ?? null;
    }

    private filterLabel(filter: MetricFilter): string {
        let label: string;
        switch (filter.type) {
            case 'landing':
                label = this.transloco.translate('common.filters.landing', { value: filter.value });
                break;
            case 'utm_source':
                label = this.transloco.translate('ecommerce.filters.utmSource', { value: filter.value });
                break;
            case 'utm_campaign':
                label = this.transloco.translate('utm.filters.campaign', { value: filter.value });
                break;
            case 'path':
                label = this.transloco.translate('common.filters.page', {
                    value: filter.value
                });
                break;
            case 'entry_source':
            case 'referrer':
                label = this.transloco.translate('common.filters.source', {
                    value: filter.value
                });
                break;
            case 'device':
                label = this.transloco.translate('common.filters.device', {
                    value: filter.value
                });
                break;
            case 'country':
                label = this.transloco.translate('common.filters.country', {
                    value: filter.value
                });
                break;
            case 'city':
                label = this.transloco.translate('common.filters.city', {
                    value: filter.value
                });
                break;
            case 'provider':
                label = this.transloco.translate('common.filters.provider', {
                    value: filter.value
                });
                break;
            case 'asn':
                label = this.transloco.translate('common.filters.asn', {
                    value: filter.value
                });
                break;
            case 'browser':
                label = this.transloco.translate('common.filters.browser', {
                    value: filter.value
                });
                break;
            case 'language':
                label = this.transloco.translate('common.filters.language', {
                    value: this.displayLanguageLabel(filter.value)
                });
                break;
            case 'ai_bot':
            case 'ai_bot_category':
            case 'ai_source':
                label = aiFilterChipLabel(this.transloco, filter.type, filter.value);
                break;
            default:
                label = `${filter.type}: ${filter.value}`;
                break;
        }
        return this.scopedAIHitLabel(label, !['path', 'ai_bot', 'ai_bot_category'].includes(filter.type));
    }

    private scopedAIHitLabel(label: string, hitOnly: boolean): string {
        if (!hitOnly) return label;
        return `${label} · ${this.transloco.translate('aiAgents.filters.scopeHits')}`;
    }

    protected exportFiltered(format: TakeoutExportFormat = DEFAULT_HITS_EXPORT_FORMAT) {
        const url = withTakeoutExportFormat(this.exportUrl(), format);
        if (!url || this.isExportingFiltered()) return;

        this.isExportingFiltered.set(true);
        this.filteredExportState.set('idle');

        this.takeoutDownloadService
            .downloadFromUrl(url, buildTakeoutExportFilename(this.siteService.activeSite()?.domain, 'hits', format))
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isExportingFiltered.set(false))
            )
            .subscribe({
                next: () => this.filteredExportState.set('success'),
                error: () => this.filteredExportState.set('error')
            });
    }

    private displayLanguageLabel(value: string): string {
        const code = value.trim().toLowerCase();
        if (!/^[a-z]{2,3}$/.test(code)) {
            return value;
        }
        try {
            const displayNames = new Intl.DisplayNames([this.transloco.getActiveLang()], { type: 'language' });
            return displayNames.of(code) ?? value;
        } catch {
            return value;
        }
    }
}
