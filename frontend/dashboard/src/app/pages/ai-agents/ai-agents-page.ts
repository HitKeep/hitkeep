import { MessageModule } from '@openng/optimus-ui/message';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { type FilterRule } from '@core/analytics/filter-rules';
import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, linkedSignal, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoDatePipe, TranslocoDecimalPipe, TranslocoLocaleService } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { SelectModule } from '@openng/optimus-ui/select';
import { TagModule } from '@openng/optimus-ui/tag';
import { finalize, first, map, of, Subscription, switchMap } from 'rxjs';

import { ExportSplitButton, ExportStatusBanner } from '@components/export-split-button/export-split-button';
import type { FilterChipItem } from '@components/filter-chip-row/filter-chip-row';
import { ReportFilterToolbar } from '@features/segments/report-filter-toolbar';
import { NoSiteSelected } from '@components/no-site-selected/no-site-selected';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { CopyControl } from '@components/copy-control/copy-control';
import { StatGroup, StatGroups } from '@components/stat-groups/stat-groups';
import { toggleDimensionFilter } from '@core/analytics/filter-utils';
import { buildTakeoutExportFilename, DEFAULT_HITS_EXPORT_FORMAT, TakeoutExportFormat, withTakeoutExportFormat } from '@core/export/export-formats';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { browserAbsoluteAppUrl } from '@core/interceptors/base-path.interceptor';
import { AnalyticsService } from '@core/services/analytics.service';
import { AIActivityFilterType, buildAIActivityCardGroups, type AICorrelationRows } from '@features/analytics/ai-activity-cards';
import { aiCategoryLabel } from '@features/analytics/ai-category-labels';
import { KpiComparisonCards } from '@features/analytics/components/kpi-comparison-cards';
import { kpiBaseline, type KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';
import { MetricCardGroup, MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import { ChartToggle } from '@core/charts/chart-toggle';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { injectAIActivityQuery, type AIActivityQueryMode } from '@features/analytics/services/ai-activity-query';
import { isIntradayPeriod, previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { SiteService } from '@features/sites/services/site.service';
import type { AIFetchCorrelationReport } from '@models/analytics.types';
import { formatBytes, formatResponseMs } from '@pages/ai-agents/ai-agents-page.utils';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_KINDS } from '@services/realtime.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { injectSkeletonGate } from '@services/report-subject.service';
import { SetupStateService } from '@services/setup-state.service';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';
import { TEAM_CAPABILITIES } from '@core/access/capabilities';
import { citedUrlPath, formatDataForSEOMarketOptions, pickPreferredMarket, saveRememberedMarketKey } from '@core/analytics/dataforseo-ui.utils';
import { AccessService } from '@services/access.service';
import { DataForSEOCitationSnapshot, DataForSEOCitedPromptRow, DataForSEOMarket, DataForSEOService, DataForSEOStatus } from '@services/dataforseo.service';
import { TeamService } from '@services/team.service';
import { TakeoutDownloadService } from '@services/takeout-download.service';

type AIAgentKpiID = 'ai_requests' | 'referral_visits' | 'paths_crawled' | 'pageviews';
type TrafficMetric = 'referral_visits' | 'tracked_hits' | 'fetch_count';

interface TrafficSeries extends SeriesDefinition {
    key: TrafficMetric;
    swatch: string;
}

interface AIAgentKpiCard extends KpiComparisonCard {
    id: AIAgentKpiID;
}

/**
 * The one AI analytics surface. A single `ai-activity` request per site, range
 * and filter set carries the merged picture — tracked hits plus whatever
 * forwarded crawler logs add — so the KPI band, the hero chart and every
 * breakdown read from the same report and stay consistent behind a share token.
 *
 * Only the two fetch-only extras still talk to the `ai-fetch/*` endpoints: the
 * correlation report and the raw export. Both are hidden in share mode and stay
 * silent until the site actually forwards logs.
 */
@Component({
    selector: 'app-ai-agents-page',
    imports: [
        RouterLink,
        MessageModule,
        InvalidFilterNotice,
        TranslocoPipe,
        TranslocoDatePipe,
        TranslocoDecimalPipe,
        ButtonModule,
        CardModule,
        FormsModule,
        SelectModule,
        TagModule,
        StatGroups,
        ReportRangeToolbar,
        NoSiteSelected,
        CopyControl,
        ReportFilterToolbar,
        KpiComparisonCards,
        ChartToggle,
        SeriesChart,
        MetricCardGroup,
        ExportSplitButton,
        ExportStatusBanner
    ],
    templateUrl: './ai-agents-page.html',
    styleUrl: './ai-agents-page.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AIAgentsPage {
    protected readonly docsUrl = 'https://hitkeep.com/guides/tracking/ai-fetch-ingest/';
    private readonly document = inject(DOCUMENT);

    private readonly siteService = inject(SiteService);
    private readonly analyticsService = inject(AnalyticsService);
    private readonly transloco = inject(TranslocoService);
    private readonly localeService = inject(TranslocoLocaleService);
    private readonly takeoutDownloadService = inject(TakeoutDownloadService);
    private readonly share = inject(ShareService);
    private readonly access = inject(AccessService);
    private readonly teams = inject(TeamService);
    private readonly dataforseo = inject(DataForSEOService);
    private readonly setupState = inject(SetupStateService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly realtimeRefresh = inject(RealtimeRefreshCoordinator);
    protected readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();

    private readonly activityQuery = injectAIActivityQuery();

    protected readonly site = this.siteService.activeSite;
    protected readonly aiFetchIngestUrl = computed(() => {
        const site = this.site();
        return site ? browserAbsoluteAppUrl(this.document, `/api/sites/${site.id}/ingest/ai-fetch`) : '';
    });
    protected readonly noSite = computed(() => !this.site());
    private readonly embed = inject(EmbedService);
    protected readonly shareMode = computed(() => this.share.isShareMode() || this.embed.isEmbedMode());
    protected readonly report = this.activityQuery.report;
    protected readonly reportError = this.activityQuery.error;
    private readonly reportPeriods = signal<{ current: ComparisonPeriod; previous: ComparisonPeriod } | null>(null);
    protected readonly loadedPeriod = computed(() => (this.report() ? (this.reportPeriods()?.current ?? null) : null));
    protected readonly isLoading = this.activityQuery.isLoading;
    protected readonly isShortRange = computed(() => isIntradayPeriod(this.loadedPeriod()));
    protected readonly kpiUpdateKey = signal(0);

    /** Every filter narrows both sides of the report; the server decides what a dimension can scope. */
    protected readonly routeFilters = injectRouteFilters();
    protected readonly pageFilters = this.routeFilters.rules;
    /** The agent chip doubles as `assistant_name` for the fetch-only correlation and export. */
    protected readonly agentName = computed(() => this.activeFilterValue('ai_bot'));
    /** Same for the page chip, which the fetch-only endpoints know as `path`. */
    protected readonly pathName = computed(() => this.activeFilterValue('path'));

    protected readonly correlation = signal<AIFetchCorrelationReport | null>(null);
    protected readonly isLoadingCorrelation = signal(false);
    protected readonly correlationFailed = signal(false);
    private correlationRequest: Subscription | null = null;

    protected readonly citationSnapshots = signal<DataForSEOCitationSnapshot[] | null>(null);
    protected readonly citedPrompts = signal<DataForSEOCitedPromptRow[]>([]);
    protected readonly promptPlatformFilter = signal<'all' | 'google' | 'chat_gpt'>('all');
    protected readonly canManageDataForSEO = computed(() => !this.shareMode() && this.access.canAdministerActiveTeam(TEAM_CAPABILITIES.manageIntegrations));
    protected readonly latestCitations = computed<DataForSEOCitationSnapshot[]>(() => {
        const rows = this.citationSnapshots() ?? [];
        const byPlatform = new Map<'google' | 'chat_gpt', DataForSEOCitationSnapshot>();
        for (const row of rows) {
            if (!byPlatform.has(row.platform)) byPlatform.set(row.platform, row);
        }
        return Array.from(byPlatform.values());
    });
    protected readonly hasBothPromptPlatforms = computed(() => {
        const set = new Set(this.citedPrompts().map((p) => p.platform));
        return set.has('google') && set.has('chat_gpt');
    });
    protected readonly enrichedCitedPrompts = computed(() => {
        const platform = this.promptPlatformFilter();
        const activePath = this.pathName();
        const corr = this.correlation();
        const referralByPath = new Map<string, number>();
        const fetchByPath = new Map<string, number>();
        for (const row of corr?.citation_paths ?? []) {
            referralByPath.set(row.path, (referralByPath.get(row.path) ?? 0) + row.ai_referred_visits);
            fetchByPath.set(row.path, (fetchByPath.get(row.path) ?? 0) + row.fetch_count);
        }
        for (const row of corr?.opportunity_pages ?? []) {
            fetchByPath.set(row.path, Math.max(fetchByPath.get(row.path) ?? 0, row.fetch_count));
        }
        return this.citedPrompts()
            .filter((row) => platform === 'all' || row.platform === platform)
            .map((prompt) => {
                const path = citedUrlPath(prompt.cited_url);
                const referrals = path ? (referralByPath.get(path) ?? 0) : null;
                const fetches = path ? (fetchByPath.get(path) ?? 0) : null;
                const zeroClicks = referrals !== null && referrals === 0 && prompt.ai_search_volume >= 500;
                return { prompt, path, referrals, fetches, zeroClicks, active: !!path && path === activePath };
            });
    });

    // In-place DataForSEO check drawer state
    protected readonly checkDrawerOpen = linkedSignal({ source: () => this.teams.activeTeamId(), computation: () => false });
    protected readonly checkDrawerLoading = signal(false);
    protected readonly checkDrawerBusy = signal(false);
    protected readonly checkDrawerError = signal('');
    protected readonly checkDrawerFeedback = signal('');
    protected readonly checkStatus = linkedSignal<string | null, DataForSEOStatus | null>({ source: () => this.teams.activeTeamId(), computation: () => null });
    protected readonly checkMarkets = linkedSignal<string | null, DataForSEOMarket[]>({ source: () => this.teams.activeTeamId(), computation: () => [] });
    protected readonly checkMarketKey = linkedSignal<string | null, string | null>({ source: () => this.teams.activeTeamId(), computation: () => null });
    protected readonly checkPlatform = signal<'google' | 'chat_gpt'>('google');
    protected readonly checkKind = signal<'citations' | 'prompts'>('citations');
    protected readonly checkMarketOptions = computed(() => formatDataForSEOMarketOptions(this.checkMarkets(), this.activeLanguage()));
    protected readonly selectedCheckMarket = computed(() => {
        const key = this.checkMarketKey();
        return this.checkMarketOptions().find((opt) => opt.key === key)?.market ?? this.checkMarkets()[0] ?? null;
    });
    protected readonly usdFormatter = computed(() => new Intl.NumberFormat(this.localeTag(), { style: 'currency', currency: 'USD', currencyDisplay: 'code', minimumFractionDigits: 3, maximumFractionDigits: 6 }));

    private citationsRequest: Subscription | null = null;
    private promptsRequest: Subscription | null = null;
    private checkRequest: Subscription | null = null;

    // The fetch-depth strips are plain text, so they cannot tween like the KPI
    // cards. Gating them on the same rule at least keeps them from pulsing next
    // to numbers that stayed on screen.
    private readonly showReportSkeleton = injectSkeletonGate(this.isLoading, () => this.report() !== null);
    private readonly showCorrelationSkeleton = injectSkeletonGate(this.isLoadingCorrelation, () => this.correlation() !== null);

    protected readonly isExporting = signal(false);
    protected readonly exportState = signal<'idle' | 'success' | 'error'>('idle');

    /** Merged fetch volume in the selected range; zero means nothing log-derived to show. */
    private readonly fetchCount = computed(() => this.report()?.fetch_count ?? 0);
    /**
     * Tri-state: `null` while the shared setup lookup is pending, so neither the
     * pitch nor the fetch-only blocks commit to a decision on a guess. Share
     * links never ask — the lookup is not share-exposed.
     */
    private readonly hasAIFetches = computed(() => (this.shareMode() ? null : (this.setupState.state(this.site()?.id)?.has_ai_fetches ?? null)));

    protected readonly showEnrichCallout = computed(() => this.hasAIFetches() === false && this.report()?.fetch_count === 0);
    protected readonly showLogGuide = computed(() => this.hasAIFetches() !== null && this.report()?.fetch_count === 0);
    /** Fetch scalars come from the share-exposed report, so this survives a share token. */
    protected readonly showHealthStrip = computed(() => this.fetchCount() > 0);
    /** Correlation and export read the fetch-only endpoints, which share links cannot. */
    protected readonly supportsFetchTools = computed(() => {
        const rules = this.pageFilters();
        return !this.routeFilters.invalid().length && rules.every((f) => (f.operator ?? 'eq') === 'eq' && ['path', 'ai_bot'].includes(f.type)) && new Set(rules.map((f) => f.type)).size === rules.length;
    });
    protected readonly showFetchTools = computed(() => this.supportsFetchTools() && !this.shareMode() && this.hasAIFetches() === true && this.fetchCount() > 0);

    protected readonly showCorrelation = computed(() => this.showFetchTools() && !this.correlationFailed());

    protected readonly heroChartData = computed<SeriesChartPoint[]>(() =>
        (this.report()?.series ?? []).map((point) => ({
            time: point.time,
            ai_requests: point.ai_requests,
            tracked_hits: point.tracked_hits,
            fetch_count: point.fetch_count,
            referral_visits: point.referral_visits
        }))
    );

    // The merged KPI already counts both request sources. Plot its components
    // alongside distinct AI-referred sessions, which have a different unit.
    protected readonly trafficSeries = computed<TrafficSeries[]>(() => {
        this.activeLanguage();
        const options: TrafficSeries[] = [
            { key: 'referral_visits', label: this.transloco.translate('aiAgents.views.referralSessions'), color: '#14b8a6', swatch: 'var(--p-teal-600)' },
            { key: 'tracked_hits', label: this.transloco.translate('aiAgents.views.trackedHits'), color: '#6366f1', swatch: 'var(--p-indigo-500)' }
        ];
        if (this.showHealthStrip()) options.push({ key: 'fetch_count', label: this.transloco.translate('aiAgents.views.logRequests'), color: '#a16207', swatch: 'var(--p-amber-600)' });
        return options;
    });
    private readonly requestedMetrics = signal<readonly TrafficMetric[] | null>(null);
    protected readonly chartConfig = computed(() => {
        const requested = this.requestedMetrics();
        const available = this.trafficSeries();
        const selected = requested ? available.filter(({ key }) => requested.includes(key)) : available;
        // If the only selection was logs, a referral filter can remove it.
        return selected.length ? selected : available;
    });

    protected toggleMetric(metric: TrafficSeries): void {
        const selected = this.chartConfig();
        if (selected.length === 1 && selected.includes(metric)) return;
        const next = selected.includes(metric) ? selected.filter((item) => item !== metric) : [...selected, metric];
        this.requestedMetrics.set(next.map(({ key }) => key));
    }

    protected readonly kpiCards = computed<AIAgentKpiCard[]>(() => {
        this.activeLanguage();
        const report = this.report();
        const previous = report?.comparison;
        const period = this.reportPeriods()?.previous ?? null;
        const loading = this.isLoading();
        const updateKey = this.kpiUpdateKey();
        const hasAIFilter = this.pageFilters().some(({ type }) => ['ai_bot', 'ai_bot_category', 'ai_source'].includes(type));
        const card = (id: AIAgentKpiID, labelKey: string, description?: string): AIAgentKpiCard => ({
            id,
            label: this.transloco.translate(labelKey),
            value: report?.[id] ?? 0,
            loading,
            updateKey,
            previous: kpiBaseline(period, previous?.[id]),
            description
        });
        return [
            card('referral_visits', 'aiAgents.kpis.referralVisits'),
            card('pageviews', 'dashboard.kpis.pageviews', hasAIFilter ? this.transloco.translate('aiAgents.views.pageviewScope') : undefined),
            card(
                'ai_requests',
                'aiAgents.kpis.aiRequests',
                report?.fetch_count ? this.transloco.translate('aiAgents.provenance.hint', { tracked: this.localizeCount(report.tracked_hits), fetched: this.localizeCount(report.fetch_count) }) : undefined
            ),
            card('paths_crawled', 'aiAgents.kpis.pathsCrawled')
        ];
    });

    /**
     * Mapped once per correlation report, not once per card rebuild: the metric
     * list re-observes its scroll frame whenever `data` changes identity, and the
     * card models are rebuilt on every report, filter and language change.
     */
    private readonly correlationRows = computed<AICorrelationRows | null>(() => {
        const correlation = this.correlation();
        if (!correlation) return null;
        return {
            citationPaths: correlation.citation_paths.map((row) => ({ name: row.path, value: row.ai_referred_visits })),
            opportunityPages: correlation.opportunity_pages.map((row) => ({ name: row.path, value: row.fetch_count })),
            failureHotspots: correlation.failure_hotspots.map((row) => ({ name: `${row.assistant_name} · ${row.path_prefix}`, value: row.error_requests }))
        };
    });

    protected readonly cardGroups = computed<MetricCardGroupTab<AIActivityFilterType>[]>(() => {
        this.activeLanguage();
        return buildAIActivityCardGroups({
            transloco: this.transloco,
            report: this.report(),
            isLoading: this.isLoading(),
            activeValueFor: (type) => this.activeFilterValue(type),
            siteDomain: this.site()?.domain ?? null,
            correlation: this.showCorrelation() ? { rows: this.correlationRows(), isLoading: this.isLoadingCorrelation() } : null
        }).map((group) => ({
            ...group,
            // Top lists are capped and referral sessions may occur under several
            // sources. A share of the displayed rows is not a traffic share.
            cards: group.cards.map((card) => ({ ...card, showShare: false, showProvenance: group.id !== 'fetch-depth' && card.showProvenance }))
        }));
    });

    protected readonly mainGroups = computed(() => this.cardGroups().filter((group) => group.id === 'ai-activity' || group.id === 'correlation'));
    protected readonly detailGroups = computed(() => this.cardGroups().filter((group) => (group.id === 'by-category' || group.id === 'fetch-depth') && group.cards.length > 0));
    protected readonly detailsOpen = signal(false);

    protected readonly fetchDepthGroups = computed<StatGroup[]>(() => {
        this.activeLanguage();
        const report = this.report();
        const locale = this.localeTag();
        const isLoading = this.showReportSkeleton();
        const summary = this.correlation()?.summary;
        const kpi = (key: string) => this.transloco.translate(`aiAgents.fetchDepth.kpis.${key}`);
        const groupLabel = (key: string) => this.transloco.translate(`aiAgents.fetchDepth.groups.${key}`);

        return [
            {
                id: 'volume',
                label: groupLabel('volume'),
                isLoading,
                stats: [
                    { label: kpi('totalFetches'), value: this.localizeCount(report?.fetch_count ?? 0) },
                    { label: kpi('bytesServed'), value: formatBytes(report?.total_bytes ?? 0, locale) }
                ]
            },
            ...(this.showCorrelation()
                ? [
                      {
                          id: 'correlation',
                          label: groupLabel('correlation'),
                          isLoading: this.showCorrelationSkeleton(),
                          stats: [
                              { label: kpi('correlatedPaths'), value: this.localizeCount(summary?.correlated_paths ?? 0) },
                              { label: kpi('aiReferredVisits'), value: this.localizeCount(summary?.ai_referred_visits ?? 0) },
                              { label: kpi('uncorrelatedFetches'), value: this.localizeCount(summary?.uncorrelated_fetches ?? 0) }
                          ]
                      }
                  ]
                : []),
            {
                id: 'health',
                label: groupLabel('health'),
                isLoading,
                stats: [
                    { label: kpi('errorRate4xx'), value: this.localizeRate(report?.error_rate_4xx ?? 0) },
                    { label: kpi('errorRate5xx'), value: this.localizeRate(report?.error_rate_5xx ?? 0) },
                    { label: kpi('medianResponse'), value: formatResponseMs(report?.median_response_ms ?? 0, locale) }
                ]
            }
        ];
    });

    protected readonly filterChips = computed<FilterChipItem[]>(() => {
        this.activeLanguage();
        return this.pageFilters().map((filter) => this.routeFilters.chip(filter, filter.type === 'ai_bot_category' ? aiCategoryLabel(this.transloco, filter.value) : filter.value));
    });

    protected readonly exportUrl = computed(() => {
        const site = this.site();
        const dates = this.reportRange.currentDateRange();
        if (!site || !dates || this.shareMode() || !this.supportsFetchTools()) return '';

        const params = new URLSearchParams({ from: dates.from, to: dates.to });
        const agentName = this.agentName();
        const pathName = this.pathName();
        if (agentName) params.set('assistant_name', agentName);
        if (pathName) params.set('path', pathName);
        return `/api/sites/${site.id}/ai-fetch/export?${params.toString()}`;
    });

    constructor() {
        effect(() => {
            const site = this.site();
            const dates = this.reportRange.currentDateRange();
            if (!site || !dates || this.routeFilters.invalid().length) return;
            this.loadReport(site.id, dates.from, dates.to, this.pageFilters());
        });

        effect(() => {
            const site = this.site();
            const dates = this.reportRange.currentDateRange();
            const agentName = this.agentName();
            const pathName = this.pathName();
            if (!site || !dates || !this.showFetchTools()) {
                // A request still in flight would otherwise land after the zone is
                // gone and re-populate what this branch just cleared.
                this.correlationRequest?.unsubscribe();
                this.correlation.set(null);
                this.correlationFailed.set(false);
                return;
            }
            this.loadCorrelation(site.id, dates.from, dates.to, agentName, pathName);
        });

        // One registration for both kinds: every event reloads the same single
        // report, so splitting them would only refetch what the other half owns.
        effect((onCleanup) => {
            const site = this.site();
            if (!site || this.shareMode()) {
                this.citationsRequest?.unsubscribe();
                this.citationsRequest = null;
                this.citationSnapshots.set(null);
                this.promptsRequest?.unsubscribe();
                this.promptsRequest = null;
                this.citedPrompts.set([]);
                return;
            }
            this.citationsRequest?.unsubscribe();
            const sub = this.dataforseo
                .listCitations(site.id, 20)
                .pipe(first())
                .subscribe({
                    next: ({ snapshots }) => {
                        if (this.site()?.id === site.id) this.citationSnapshots.set(snapshots);
                    },
                    error: () => {
                        if (this.site()?.id === site.id) this.citationSnapshots.set([]);
                    }
                });
            this.citationsRequest = sub;
            this.promptsRequest?.unsubscribe();
            const pSub = this.dataforseo
                .listPrompts(site.id, 10)
                .pipe(first())
                .subscribe({
                    next: (rows) => {
                        if (this.site()?.id === site.id) this.citedPrompts.set(rows);
                    },
                    error: () => {
                        if (this.site()?.id === site.id) this.citedPrompts.set([]);
                    }
                });
            this.promptsRequest = pSub;
            onCleanup(() => {
                sub.unsubscribe();
                pSub.unsubscribe();
                if (this.citationsRequest === sub) this.citationsRequest = null;
                if (this.promptsRequest === pSub) this.promptsRequest = null;
            });
        });

        this.destroyRef.onDestroy(() => {
            this.checkRequest?.unsubscribe();
        });

        this.realtimeRefresh.registerUntilDestroyed(this.destroyRef, {
            siteId: () => this.site()?.id ?? null,
            kinds: [REALTIME_KINDS.hits, REALTIME_KINDS.aiFetch],
            enabled: () => !!this.site() && !!this.reportRange.currentDateRange(),
            refresh: () => this.refresh('background'),
            debounceMs: 700
        });
    }

    protected refresh(mode: AIActivityQueryMode = 'blocking'): void {
        const site = this.site();
        const dates = this.reportRange.currentDateRange();
        if (!site || !dates || this.routeFilters.invalid().length) return;
        this.loadReport(site.id, dates.from, dates.to, this.pageFilters(), mode);
        if (this.showFetchTools()) {
            this.loadCorrelation(site.id, dates.from, dates.to, this.agentName(), this.pathName());
        }
    }

    protected onCardRowClick(event: MetricCardGroupRowClick) {
        return this.applyFilter(event.filterType as AIActivityFilterType, event.metric.name);
    }

    protected filterByCitedPath(path: string): void {
        void this.applyFilter('path', path);
    }

    protected toggleCheckDrawer(): void {
        if (this.checkDrawerOpen()) {
            this.checkDrawerOpen.set(false);
            return;
        }
        this.checkDrawerOpen.set(true);
        this.checkDrawerError.set('');
        this.checkDrawerFeedback.set('');
        const teamId = this.teams.activeTeamId();
        if (!teamId) return;
        if (this.checkStatus()?.team_id === teamId && this.checkMarkets().length) return;
        this.checkRequest?.unsubscribe();
        this.checkDrawerLoading.set(true);
        this.checkRequest = this.dataforseo
            .getStatus(teamId)
            .pipe(
                first(),
                switchMap((status) => {
                    if (!status.connected || !status.available) {
                        return of({ status, markets: [] as DataForSEOMarket[] });
                    }
                    return this.dataforseo.loadMarkets(status).pipe(
                        first(),
                        map((markets) => ({ status, markets }))
                    );
                }),
                takeUntilDestroyed(this.destroyRef)
            )
            .subscribe({
                next: ({ status, markets }) => {
                    if (this.teams.activeTeamId() !== teamId) return;
                    this.checkStatus.set(status);
                    this.checkMarkets.set(markets);
                    const preferred = pickPreferredMarket(markets, this.site()?.id);
                    if (preferred) {
                        this.checkMarketKey.set(`${preferred.location_code}:${preferred.language_code}`);
                        if (!preferred.platforms.includes(this.checkPlatform())) {
                            this.checkPlatform.set(preferred.platforms[0]);
                        }
                    }
                    this.checkDrawerLoading.set(false);
                },
                error: () => {
                    if (this.teams.activeTeamId() !== teamId) return;
                    this.checkDrawerLoading.set(false);
                    this.checkDrawerError.set('integration.dataforseo.errors.unavailable');
                }
            });
    }

    protected onCheckMarketChange(key: string): void {
        this.checkMarketKey.set(key);
        const market = this.selectedCheckMarket();
        if (market) {
            saveRememberedMarketKey(this.site()?.id, market);
            if (!market.platforms.includes(this.checkPlatform())) {
                this.checkPlatform.set(market.platforms[0]);
            }
        }
    }

    protected confirmInlineCheck(): void {
        const status = this.checkStatus();
        const market = this.selectedCheckMarket();
        const site = this.site();
        const platform = this.checkPlatform();
        if (!status?.connected || !status.available || !market || !site?.domain || !market.platforms.includes(platform) || this.checkDrawerBusy()) return;
        saveRememberedMarketKey(site.id, market);
        this.checkDrawerBusy.set(true);
        this.checkDrawerError.set('');
        this.checkDrawerFeedback.set('');
        this.checkRequest?.unsubscribe();

        if (this.checkKind() === 'prompts') {
            this.checkRequest = this.dataforseo
                .checkPrompts(status, { id: site.id, domain: site.domain }, { market, platform }, 10)
                .pipe(first(), takeUntilDestroyed(this.destroyRef))
                .subscribe({
                    next: (res) => {
                        if (this.site()?.id !== site.id) return;
                        this.checkDrawerBusy.set(false);
                        this.checkDrawerFeedback.set(this.transloco.translate('integration.dataforseo.inline.promptsDone', { count: res.prompts.length, cost: this.usdFormatter().format(res.cost_usd) }));
                        this.reloadDataForSEOCache(site.id);
                    },
                    error: () => {
                        if (this.site()?.id !== site.id) return;
                        this.checkDrawerBusy.set(false);
                        this.checkDrawerError.set('integration.dataforseo.citations.failed');
                    }
                });
        } else {
            this.checkRequest = this.dataforseo
                .checkCitations(status, { id: site.id, domain: site.domain }, { market, platform })
                .pipe(first(), takeUntilDestroyed(this.destroyRef))
                .subscribe({
                    next: (res) => {
                        if (this.site()?.id !== site.id) return;
                        this.checkDrawerBusy.set(false);
                        this.checkDrawerFeedback.set(this.transloco.translate('integration.dataforseo.inline.citationsDone', { cost: this.usdFormatter().format(res.cost_usd) }));
                        this.reloadDataForSEOCache(site.id);
                    },
                    error: () => {
                        if (this.site()?.id !== site.id) return;
                        this.checkDrawerBusy.set(false);
                        this.checkDrawerError.set('integration.dataforseo.citations.failed');
                    }
                });
        }
    }

    private reloadDataForSEOCache(siteId: string): void {
        this.citationsRequest?.unsubscribe();
        this.citationsRequest = this.dataforseo
            .listCitations(siteId, 20)
            .pipe(first(), takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: ({ snapshots }) => {
                    if (this.site()?.id === siteId) this.citationSnapshots.set(snapshots);
                },
                error: () => undefined
            });
        this.promptsRequest?.unsubscribe();
        this.promptsRequest = this.dataforseo
            .listPrompts(siteId, 15)
            .pipe(first(), takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (rows) => {
                    if (this.site()?.id === siteId) this.citedPrompts.set(rows);
                },
                error: () => undefined
            });
    }

    protected clearAllFilters() {
        return this.routeFilters.set([]);
    }

    protected activeFilterValue(type: AIActivityFilterType): string | null {
        return this.pageFilters().find((filter) => (filter.operator ?? 'eq') === 'eq' && filter.type === type)?.value ?? null;
    }

    protected exportFiltered(format: TakeoutExportFormat = DEFAULT_HITS_EXPORT_FORMAT): void {
        const url = withTakeoutExportFormat(this.exportUrl(), format);
        if (!url || this.isExporting()) return;

        this.isExporting.set(true);
        this.exportState.set('idle');

        this.takeoutDownloadService
            .downloadFromUrl(url, buildTakeoutExportFilename(this.site()?.domain, 'ai-fetches', format))
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isExporting.set(false))
            )
            .subscribe({
                next: () => this.exportState.set('success'),
                error: () => this.exportState.set('error')
            });
    }

    /** Replaces an existing filter of the same dimension; the same value toggles off. */
    private applyFilter(type: AIActivityFilterType, value: string) {
        return this.routeFilters.set(toggleDimensionFilter(this.pageFilters(), type, value));
    }

    private loadReport(siteId: string, from: string, to: string, filters: FilterRule<string>[], mode: AIActivityQueryMode = 'blocking'): void {
        // Reading `report()` behind the `background` guard keeps the loading
        // effect from re-triggering itself on every committed result.
        const effectiveMode: AIActivityQueryMode = mode === 'background' && this.report() && !this.isLoading() ? 'background' : 'blocking';
        const previous = previousPeriod(from, to, this.reportRange.selectedRange().value);
        this.activityQuery.load(
            {
                siteId,
                from,
                to,
                filters,
                comparison: previous,
                onSuccess: () => {
                    this.reportPeriods.set({ current: { from, to }, previous });
                    if (effectiveMode === 'background') this.kpiUpdateKey.update((key) => key + 1);
                }
            },
            effectiveMode
        );
    }

    private loadCorrelation(siteId: string, from: string, to: string, agentName: string | null, pathName: string | null): void {
        this.correlationRequest?.unsubscribe();
        this.isLoadingCorrelation.set(true);
        this.correlationFailed.set(false);
        this.correlationRequest = this.analyticsService
            .getAIFetchCorrelation(siteId, from, to, { assistantName: agentName, path: pathName })
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isLoadingCorrelation.set(false))
            )
            .subscribe({
                next: (report) => this.correlation.set(report),
                error: () => {
                    this.correlation.set(null);
                    this.correlationFailed.set(true);
                }
            });
    }

    private localizeCount(value: number): string {
        return this.localeService.localizeNumber(value, 'decimal');
    }

    /** Error rates arrive pre-rounded to two decimals; the strip shows one. */
    private localizeRate(value: number): string {
        return `${this.localeService.localizeNumber(value, 'decimal', undefined, { minimumFractionDigits: 1, maximumFractionDigits: 1 })}%`;
    }

    /** Locale tag for the two `Intl`-based byte/duration formatters. */
    private localeTag(): string {
        const locale = this.localeService.getLocale();
        return typeof locale === 'string' && locale.trim() ? locale : localeForLanguage(this.activeLanguage());
    }
}
