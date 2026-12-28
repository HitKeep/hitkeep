import { ChartLoadError } from '@features/analytics/components/chart-load-error';
import { AgentSetupPill } from '@components/agent-setup-pill/agent-setup-pill';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { encodeFilter, type FilterDimension, type FilterRule } from '@core/analytics/filter-rules';
import { Component, DOCUMENT, effect, inject, linkedSignal, signal, computed, ChangeDetectionStrategy, DestroyRef, ElementRef, TemplateRef, viewChild, untracked } from '@angular/core';
import { rxResource, takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { toggleDimensionFilter } from '@core/analytics/filter-utils';
import { injectActiveLang } from '@core/i18n/active-lang';
import { finalize, first } from 'rxjs';
import { TranslocoService } from '@jsverse/transloco';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
// OptimusUI
import { CardModule } from '@openng/optimus-ui/card';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { TooltipModule } from '@openng/optimus-ui/tooltip';
// Features
import { SiteService } from '@features/sites/services/site.service';
import { formatStatsPeriods, injectStatsQuery, type StatsQueryMode } from '@features/analytics/services/stats-query';
import { injectAIActivityQuery, type AIActivityQueryMode } from '@features/analytics/services/ai-activity-query';
import { TrafficRecordsCard } from '@features/hits/components/traffic-records-card';
import { RealtimeRefreshCoordinator, refreshWhenIdle } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_DASHBOARD_KINDS, REALTIME_KINDS, type RealtimeKind } from '@services/realtime.service';
import { TrafficChart } from '@features/analytics/components/traffic-chart';
import { StatsService } from '@features/analytics/services/stats.service';
import { MetricList } from '@features/analytics/components/metric-list';
import { MetricCardGroup, MetricCardGroupAction, MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import { supportsSearchConsoleFilters } from '@services/search-console-state';
import { searchConsoleRange } from '@core/analytics/search-console-calendar';
import { DataForSEODashboardIsland } from '@features/analytics/components/dataforseo-dashboard-island';
import { DataForSEOService } from '@services/dataforseo.service';
import { SearchConsoleDrilldown } from '@features/analytics/components/search-console-drilldown';
import { type Funnel, type GoalStats, type MetricStat, type SiteStats } from '@models/analytics.types';
import type { ConversionSubject } from '@features/analytics/models/conversion-subject';
import { WorkflowProgress, type WorkflowProgressStep } from '@components/workflow-progress/workflow-progress';
import { ExportSplitButton, ExportStatusBanner } from '@components/export-split-button/export-split-button';
import type { FilterChipItem, FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { ReportFilterToolbar } from '@features/segments/report-filter-toolbar';
import { KPI_PERCENT_FORMAT, KPI_SHORT_DECIMAL_FORMAT } from '@features/analytics/components/kpi-card';
import { KpiComparisonCards } from '@features/analytics/components/kpi-comparison-cards';
import { kpiBaseline, type KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { buildTakeoutExportFilename, DEFAULT_HITS_EXPORT_FORMAT, TakeoutExportFormat, withTakeoutExportFormat } from '@core/export/export-formats';
import { formatCompactComparisonPeriod, isIntradayPeriod, isPreviousPeriod, resolveComparison } from '@core/analytics/comparison-period';
import { aiCategoryLabel } from '@features/analytics/ai-category-labels';
import { buildAIMetricCardTabs } from '@features/analytics/ai-metric-cards';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { AddSiteDialog } from '@features/sites/components/add-site-dialog';
import { TeamService } from '@services/team.service';
import { OnboardingService, OnboardingStep } from '@services/onboarding.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { translateRangeLabel } from '@components/range-toolbar/range-labels';
import { type ReportWindow, reportWindowBounds } from '@components/range-toolbar/range-options';
import { AccessService } from '@services/access.service';
import { SITE_CAPABILITIES, TEAM_CAPABILITIES } from '@core/access/capabilities';
import { NavigationNoticeService } from '@services/navigation-notice.service';

import { EntryJourneysCard } from '@features/analytics/components/entry-journeys-card';
import { EarlyWarningStrip } from '@features/analytics/components/early-warning-strip';
import { DashboardComparisonNotes } from './comparison-notes';
type MetricFilterType = FilterDimension;
type DashboardMetricAction = MetricFilterType | ConversionSubject['kind'];
type MetricFilter = FilterRule;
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
        ChartLoadError,
        AgentSetupPill,
        InvalidFilterNotice,
        RouterLink,
        TranslocoPipe,
        CardModule,
        DialogShell,
        ButtonModule,
        MessageModule,
        TooltipModule,
        WorkflowProgress,
        ReportRangeToolbar,
        ExportSplitButton,
        ExportStatusBanner,
        ReportFilterToolbar,
        KpiComparisonCards,
        DashboardComparisonNotes,
        TrafficChart,
        MetricCardGroup,
        MetricList,
        DataForSEODashboardIsland,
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
    private readonly activeLanguage = injectActiveLang();
    private statsQuery = injectStatsQuery();
    protected readonly breakdownRequest = this.statsQuery.reportRequest;
    private readonly statsService = inject(StatsService);
    private readonly channelsTemplate = viewChild<TemplateRef<unknown>>('channelsTemplate');
    private readonly latestHitsTemplate = viewChild<TemplateRef<unknown>>('latestHitsTemplate');
    private readonly entryJourneysTemplate = viewChild<TemplateRef<unknown>>('entryJourneysTemplate');
    private readonly searchConsoleTemplate = viewChild<TemplateRef<unknown>>('searchConsoleTemplate');
    private readonly dataforseoCitationsTemplate = viewChild<TemplateRef<unknown>>('dataforseoCitationsTemplate');
    private readonly dataforseoQueriesTemplate = viewChild<TemplateRef<unknown>>('dataforseoQueriesTemplate');
    private readonly dataforseoService = inject(DataForSEOService);
    protected readonly dataforseoConnected = signal(false);
    protected readonly dataforseoCitationsHasData = linkedSignal({
        source: () => this.siteService.activeSite()?.id ?? null,
        computation: () => false
    });
    protected readonly dataforseoQueriesHasData = linkedSignal({
        source: () => this.siteService.activeSite()?.id ?? null,
        computation: () => false
    });
    protected readonly channelRows = computed(() => {
        this.activeLanguage();
        return this.channels.hasValue() ? this.channels.value().items.map(({ name, visitors }) => ({ key: name, name: this.transloco.translate(`common.channels.${name}`), value: visitors })) : [];
    });
    private readonly aiExportRange = signal<{ from: string; to: string } | undefined>(undefined);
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
    protected readonly statsFailed = this.statsQuery.failed;
    protected readonly retainedPeriod = computed(() => formatStatsPeriods(this.seriesRange(), this.comparisonRange(), this.activeLanguage(), this.transloco.translate('comparison.vsLabel')));
    protected readonly comparisonPeriods = computed(() => {
        if (this.isShareMode() || this.liveMonitor() || this.isStatsLoading() || this.statsFailed()) return null;
        // StatsQuery clears the loaded periods on a site change. Also cover the
        // interval before the dashboard effect has submitted the new request.
        const siteId = this.reportRequest()?.siteId;
        if (!siteId || siteId !== this.breakdownRequest()?.siteId) return null;
        const current = this.seriesRange();
        const baseline = this.comparisonRange();
        return current && baseline ? { siteId, current, baseline } : null;
    });
    private readonly loadedExplicitComparison = signal(false);
    protected readonly explicitComparison = computed(() => !!this.comparisonRange() && (this.loadedExplicitComparison() || !isPreviousPeriod(this.seriesRange(), this.comparisonRange())));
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
    protected readonly searchConsoleDateRange = computed(() => {
        this.searchConsoleRefreshKey();
        return this.liveMonitor() ? null : searchConsoleRange(this.reportRange.selectedRange(), this.reportRange.customRangeDates());
    });
    protected searchConsoleFilters = computed(() => ({
        path: this.activeFilterValue('path'),
        country: this.activeFilterValue('country'),
        device: this.activeFilterValue('device')
    }));
    protected siteDomain = computed(() => this.siteService.activeSite()?.domain ?? null);
    protected emptyTeamName = computed(() => this.teamService.activeTeam()?.name ?? null);
    protected readonly routeFilters = injectRouteFilters();
    protected readonly activeFilters = this.routeFilters.rules;
    private readonly toolbar = viewChild(ReportFilterToolbar);
    protected readonly invalidFilters = this.routeFilters.invalid;
    protected readonly canViewSearchConsole = computed(() => !this.isShareMode() && this.access.canActiveSite(SITE_CAPABILITIES.view));
    protected readonly supportsSearchConsole = computed(() => !this.invalidFilters().length && supportsSearchConsoleFilters(this.activeFilters()) && !this.requestedConversion());
    protected trafficRefreshKey = signal(0);
    protected readonly journeyGoalRefreshKey = signal(0);
    private readonly statsRefreshKey = signal(0);
    private readonly aiRefreshKey = signal(0);
    private readonly onboardingRefreshKey = signal(0);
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
            if (!site || !window || this.invalidFilters().length) return null;
            return {
                siteId: site.id,
                window,
                filters: this.activeFilters(),
                subject: this.requestedConversion()
            };
        },
        { equal: (a, b) => JSON.stringify(a) === JSON.stringify(b) }
    );
    protected readonly channels = rxResource({
        params: () => this.reportRequest() ?? undefined,
        stream: ({ params }) => this.statsService.fetchBreakdown(this.analyticsParams(params), 'channel', '', 0, 11, 'visitors', 'desc')
    });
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
            rangeLabel = formatCompactComparisonPeriod({ from: customDates[0].toISOString(), to: customDates[1].toISOString() }, this.localeService.getLocale());
        } else {
            rangeLabel = translateRangeLabel(this.transloco, selected.value);
        }
        chips.push({ key: 'window:range', label: rangeLabel, icon: 'pi-calendar' });
        const cmp = this.reportRange.comparison();
        if (cmp.mode === 'same_weekday') {
            chips.push({ key: 'window:compare', label: `${this.transloco.translate('comparison.vsLabel')} ${this.transloco.translate('comparison.same_weekday')}`, icon: 'pi-arrow-right-arrow-left' });
        } else if (cmp.mode === 'custom' && cmp.customCompareDates?.[0]) {
            const formatter = new Intl.DateTimeFormat(this.localeService.getLocale(), { year: 'numeric', month: 'short', day: 'numeric' });
            const range = formatter.formatRange(cmp.customCompareDates[0], cmp.customCompareDates[1] ?? cmp.customCompareDates[0]);
            chips.push({ key: 'window:compare', label: `${this.transloco.translate('comparison.vsLabel')} ${range}`, icon: 'pi-arrow-right-arrow-left' });
        }
        return chips;
    });
    protected filterChips = computed<FilterChipItem[]>(() => {
        this.activeLanguage();
        const chips: FilterChipItem[] = this.activeFilters().map((filter) => ({
            ...this.routeFilters.chip(filter, this.filterValue(filter)),
            edit: (event) => this.toolbar()?.editor().open(filter, event)
        }));
        const subject = this.selectedConversion();
        if (subject) {
            chips.unshift({
                key: `${subject.kind}:${subject.id}`,
                label: this.transloco.translate(`dashboard.conversions.filters.${subject.kind}`, { name: subject.name }),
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
        const period = this.liveMonitor() ? this.seriesRange() : this.reportRange.linkParams();
        const launch = this.embed.isEmbedMode() ? this.route.snapshot.queryParamMap.get('launch') : null;
        const detailParams = { ...period, filter: this.activeFilters().map(encodeFilter), launch };
        const groups: MetricCardGroupTab<DashboardMetricAction>[] = this.statsFailed()
            ? []
            : [
                  {
                      id: 'content',
                      label: this.transloco.translate('common.metricGroups.content'),
                      icon: 'pi-file',
                      cards: [
                          {
                              id: 'top-pages',
                              actionId: this.isShareMode() ? undefined : 'broken-links',
                              actionLabel: this.transloco.translate('nav.brokenLinks'),
                              actionIcon: 'pi pi-link',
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
                              title: this.transloco.translate('common.metrics.sources'),
                              icon: 'pi-link',
                              data: stats?.top_referrers ?? [],
                              linkMode: 'url',
                              isLoading: loading,
                              isRowClickable: true,
                              activeValue: this.activeFilterValue('referrer'),
                              breakdownTotal: stats?.total_pageviews,
                              dimension: 'referrer',
                              filterType: 'referrer'
                          },
                          {
                              id: 'channels',
                              title: this.transloco.translate('common.metrics.channels'),
                              body: this.channelsTemplate(),
                              data: []
                          }
                      ]
                  },
                  ...buildAIMetricCardTabs(this.transloco, stats, this.aiActivity(), loading, this.isAIActivityLoading(), (type) => this.activeFilterValue(type), this.aiExportRange()),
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
                                      detailsHref: this.router.serializeUrl(this.router.createUrlTree(['goals'], { relativeTo: this.route.parent, queryParams: { goal: goal.goal_id, ...detailParams } })),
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
                                      detailsHref: this.router.serializeUrl(this.router.createUrlTree(['funnels'], { relativeTo: this.route.parent, queryParams: { funnel: funnel.id, ...detailParams } })),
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

        const latestHits = this.latestHitsTemplate();
        if (!this.embed.isEmbedMode() && latestHits) {
            const title = this.transloco.translate('dashboard.rawHitsTitle');
            groups.push({
                id: 'latest-hits',
                label: title,
                cards: [{ id: 'latest-hits', title, body: latestHits, data: [] }],
                defaultSpan: 6,
                minSpan: 3,
                autoHeight: true
            });
        }

        const entryJourneys = this.entryJourneysTemplate();
        if (this.reportRequest() && entryJourneys) {
            const title = this.transloco.translate('dashboard.journeys.title');
            groups.push({
                id: 'entry-journeys',
                label: title,
                cards: [{ id: 'entry-journeys', title, body: entryJourneys, data: [] }],
                defaultSpan: 6,
                minSpan: 4,
                autoHeight: true
            });
        }

        const searchConsole = this.searchConsoleTemplate();
        if (this.canViewSearchConsole() && this.searchConsoleDateRange() && this.supportsSearchConsole() && searchConsole) {
            const title = this.transloco.translate('searchConsole.title');
            groups.push({
                id: 'search-console',
                label: title,
                cards: [{ id: 'search-console', title, body: searchConsole, data: [] }],
                defaultSpan: 6,
                minSpan: 3,
                autoHeight: true
            });
        }

        const dataforseoCitations = this.dataforseoCitationsTemplate();
        if (!this.isShareMode() && this.siteService.activeSite() && dataforseoCitations) {
            const title = this.transloco.translate('integration.dataforseo.island.citationsTitle');
            groups.push({
                id: 'dataforseo-citations',
                label: title,
                cards: [{ id: 'dataforseo-citations', title, body: dataforseoCitations, data: [] }],
                defaultSpan: 3,
                minSpan: 2,
                autoHeight: true,
                hidden: !this.dataforseoCitationsHasData() && !this.dataforseoConnected()
            });
        }

        const dataforseoQueries = this.dataforseoQueriesTemplate();
        if (!this.isShareMode() && this.siteService.activeSite() && dataforseoQueries) {
            const title = this.transloco.translate('integration.dataforseo.island.queriesTitle');
            groups.push({
                id: 'dataforseo-queries',
                label: title,
                cards: [{ id: 'dataforseo-queries', title, body: dataforseoQueries, data: [] }],
                defaultSpan: 3,
                minSpan: 2,
                autoHeight: true,
                hidden: !this.dataforseoQueriesHasData() && !this.dataforseoConnected()
            });
        }

        return groups;
    });
    protected readonly showOnboarding = computed(() => {
        const onboarding = this.onboarding.onboarding();
        return !this.isShareMode() && !!onboarding && !onboarding.dismissed && !onboarding.complete;
    });
    protected readonly emptyTraffic = computed(() => {
        const request = this.reportRequest();
        if (!request || request.siteId !== this.breakdownRequest()?.siteId || this.stats()?.total_pageviews !== 0 || this.isStatsLoading() || this.statsFailed()) return null;
        if (this.liveMonitor() || this.isShareMode() || this.siteService.isLoading() || this.teamService.isSwitching()) return null;
        const teamId = this.access.context()?.active_team_id;
        if (teamId && teamId !== this.teamService.activeTeamId()) return null;
        if (!this.access.canSite(request.siteId, SITE_CAPABILITIES.view) || !this.siteService.sites().some((site) => site.id === request.siteId)) return null;

        const filtered = request.filters.length > 0 || !!request.subject;
        if (!filtered && this.onboarding.isLoading() && !this.onboarding.onboarding()) return null;
        if (!filtered && this.showOnboarding() && this.currentOnboardingStep()?.key === 'verify_tracking') return null;
        return { siteId: request.siteId, filtered };
    });
    protected readonly checklistExpanded = signal(false);
    private readonly dashboardContent = viewChild.required<ElementRef<HTMLElement>>('dashboardContent');
    protected readonly dismissing = signal(false);
    protected readonly dismissFailed = signal(false);
    protected readonly siteAction = linkedSignal<string, OnboardingStep['key'] | null>({
        source: () => JSON.stringify([this.teamService.activeTeamId(), this.teamService.isSwitching(), this.siteService.activeSite()?.id]),
        computation: () => null
    });
    protected readonly siteActionStep = computed(() => this.onboardingSteps().find((step) => step.key === this.siteAction() && !step.complete && this.canRunStep(step)) ?? null);
    protected readonly onboardingSteps = computed(() => this.onboarding.onboarding()?.steps ?? []);
    protected readonly onboardingRailSteps = computed<WorkflowProgressStep[]>(() => {
        this.activeLanguage();
        const steps = this.onboardingSteps();
        const activeIndex = steps.findIndex((step) => step === this.currentOnboardingStep());
        return steps.map((step, index) => {
            const state: WorkflowProgressStep['state'] = step.complete ? 'complete' : index === activeIndex ? 'current' : 'pending';
            return {
                id: step.key,
                label: this.onboardingStepLabel(step),
                state,
                disabled: !step.complete && !this.canRunStep(step)
            };
        });
    });
    protected readonly currentOnboardingStep = computed(() => this.onboardingSteps().find((step) => !step.complete && this.canRunStep(step)) ?? null);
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
            params.append('filter', encodeFilter(filter));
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
        const reportSite = signal<string | null>(null);
        // Consume a linked site once. Changing only dates or filters must not undo a manual switch.
        const pendingReportSite = linkedSignal(reportSite);
        this.route.queryParamMap.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((params) => {
            reportSite.set(params.get('site'));
            const goalId = params.get('goal');
            const funnelId = params.get('funnel');
            this.requestedConversion.set(goalId ? { kind: 'goal', id: goalId } : funnelId ? { kind: 'funnel', id: funnelId } : null);
            if (goalId && funnelId) {
                void this.router.navigate([], { relativeTo: this.route, queryParams: { funnel: null }, queryParamsHandling: 'merge', replaceUrl: true });
            }
        });

        effect(() => {
            this.teamService.activeTeamId();
            this.dismissFailed.set(false);
            this.failedIntent.set(null);
            if (!this.isShareMode()) untracked(() => this.refreshOnboarding());
        });

        effect((onCleanup) => {
            const teamId = this.teamService.activeTeamId();
            const shareMode = this.isShareMode();
            const hasSite = !!this.siteService.activeSite();
            this.dataforseoConnected.set(false);
            if (shareMode || !teamId || !hasSite) return;
            const sub = this.dataforseoService
                .getStatus(teamId)
                .pipe(first())
                .subscribe({
                    next: (status) => {
                        if (this.teamService.activeTeamId() === teamId) this.dataforseoConnected.set(status.connected);
                    },
                    error: () => {
                        if (this.teamService.activeTeamId() === teamId) this.dataforseoConnected.set(false);
                    }
                });
            onCleanup(() => sub.unsubscribe());
        });

        effect(() => {
            const siteID = pendingReportSite();
            if (!siteID || this.isShareMode()) return;
            const sites = this.siteService.sites();
            if (!sites.length) return;
            pendingReportSite.set(null);
            const site = sites.find((candidate) => candidate.id === siteID);
            if (site && untracked(this.siteService.activeSite)?.id !== siteID) this.siteService.selectSite(site);
        });

        effect(() => {
            const site = this.siteService.activeSite();
            const request = this.reportRequest();
            this.reportRange.comparison();
            const siteId = site?.id ?? null;
            if (this.conversionSiteId && siteId !== this.conversionSiteId) {
                const linkedSite = this.isShareMode() ? null : this.route.snapshot.queryParamMap.get('site');
                const fromLink = !!linkedSite && linkedSite === siteId;
                const hadConversion = !fromLink && this.requestedConversion() !== null;
                untracked(() => {
                    this.statsQuery.clear();
                    this.aiActivityQuery.clear();
                    // A history entry owns its conversion. A manual switch drops the previous site's conversion.
                    if (fromLink) this.selectedConversion.set(null);
                    else this.clearConversionSubject(false, linkedSite ? siteId : null);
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
                untracked(() => {
                    this.statsQuery.clear();
                    this.aiActivityQuery.clear();
                });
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
            this.statsRefreshKey,
            () => this.statsQuery.isLoading() || this.statsQuery.isBackgroundRefreshing(),
            () => this.loadStatsForCurrentRange('background')
        );
        refreshWhenIdle(
            this.aiRefreshKey,
            () => this.aiActivityQuery.isFetching(),
            () => this.loadAIActivityForCurrentRange('background')
        );
        refreshWhenIdle(
            this.trafficRefreshKey,
            () => this.channels.isLoading(),
            () => this.channels.reload()
        );
        refreshWhenIdle(
            this.onboardingRefreshKey,
            () => this.onboarding.isLoading(),
            () => {
                if (!this.liveMonitor() && (this.onboarding.onboarding() === null || this.showOnboarding())) this.refreshOnboarding();
            }
        );
        this.realtimeRefresh.registerUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: REALTIME_DASHBOARD_KINDS,
            enabled: () => !!this.siteService.activeSite() && !!this.getCurrentDateRange(),
            refresh: (kinds) => this.refreshRealtimeData(kinds),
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

    protected retryOnboarding() {
        if (!this.onboarding.loadFailed()) return;
        this.dashboardContent().nativeElement.focus({ preventScroll: true });
        this.refreshOnboarding();
    }

    protected dismissOnboarding() {
        if (this.dismissing()) return;
        const teamID = this.teamService.activeTeamId();
        this.dismissing.set(true);
        this.onboarding
            .dismiss()
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.dismissing.set(false))
            )
            .subscribe({
                next: () => {
                    if (this.teamService.activeTeamId() !== teamID) return;
                    this.dismissFailed.set(false);
                    this.dashboardContent().nativeElement.focus({ preventScroll: true });
                },
                error: () => {
                    if (this.teamService.activeTeamId() === teamID) this.dismissFailed.set(true);
                }
            });
    }

    protected onboardingStepLabel(step: OnboardingStep): string {
        this.activeLanguage();
        return this.transloco.translate(`dashboard.onboarding.steps.${step.key}`);
    }

    protected onboardingStepAction(step: OnboardingStep): string {
        if (step.key !== 'verify_tracking') return this.onboardingStepLabel(step);
        this.activeLanguage();
        return this.transloco.translate('dashboard.onboarding.actions.verify_tracking');
    }

    protected readonly intents = ['referrals', 'conversions', 'portfolio', 'plausible_migration'];
    protected readonly savingIntent = signal(false);
    protected readonly failedIntent = signal<string | null>(null);
    protected chooseIntent(intent: string) {
        if (this.savingIntent()) return;
        const teamID = this.teamService.activeTeamId();
        this.savingIntent.set(true);
        this.onboarding
            .chooseIntent(this.onboarding.onboarding()?.intent === intent ? '' : intent)
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.savingIntent.set(false))
            )
            .subscribe({
                next: () => {
                    if (this.teamService.activeTeamId() !== teamID) return;
                    if (this.document.activeElement?.closest('#dashboard-intent-error')) {
                        const choice = this.document.getElementById('dashboard-intent-' + intent);
                        (choice ?? this.document.querySelector<HTMLButtonElement>('[aria-controls="dashboard-onboarding-checklist"]'))?.focus();
                    }
                    this.failedIntent.set(null);
                    this.refreshOnboarding();
                },
                error: () => {
                    if (this.teamService.activeTeamId() === teamID) this.failedIntent.set(intent);
                }
            });
    }

    protected selectOnboardingStep(id: string) {
        const step = this.onboardingSteps().find((candidate) => candidate.key === id && !candidate.complete);
        if (step) this.runOnboardingAction(step);
    }

    protected eligibleSites(step: OnboardingStep) {
        const sites = this.siteService.sites();
        if (step.key === 'create_goal') return sites.filter((site) => this.access.canSite(site.id, SITE_CAPABILITIES.manageGoals));
        if (step.key === 'import_plausible') return sites.filter((site) => this.access.canManageImports(site.id));
        return sites;
    }

    private canRunStep(step: OnboardingStep): boolean {
        const teamID = this.access.context()?.active_team_id;
        if (this.teamService.isSwitching() || (teamID && teamID !== this.teamService.activeTeamId())) return false;
        switch (step.key) {
            case 'invite_teammate':
                return this.access.canActiveTeam(TEAM_CAPABILITIES.manageMembers);
            case 'create_goal':
            case 'import_plausible':
                return !this.siteService.isLoading() && this.eligibleSites(step).length > 0;
            case 'verify_tracking':
            case 'automatic_events':
                return !this.siteService.isLoading();
            default:
                return true;
        }
    }

    protected runOnboardingAction(step: OnboardingStep, selectedID?: string) {
        if (step.complete || !this.canRunStep(step)) return;
        if (selectedID && this.siteActionStep()?.key !== step.key) return;
        switch (step.key) {
            case 'create_site':
                this.isAddSiteVisible.set(true);
                break;
            case 'connect_agent':
                void this.router.navigate(['/integration/assistants']);
                break;
            case 'verify_tracking':
            case 'automatic_events':
            case 'import_plausible':
            case 'create_goal': {
                const sites = this.eligibleSites(step);
                const activeID = this.siteService.activeSite()?.id;
                if (!sites.length) {
                    if (!activeID && !selectedID) this.isAddSiteVisible.set(true);
                    return;
                }
                if (!selectedID && (sites.length > 1 || sites[0].id !== activeID)) {
                    this.siteAction.set(step.key);
                    return;
                }
                const target = sites.find((site) => site.id === (selectedID ?? activeID));
                if (!target) return;
                this.siteAction.set(null);
                if (target.id !== activeID) this.siteService.selectSite(target);
                if (step.key === 'verify_tracking' || step.key === 'automatic_events') void this.router.navigate(['/sites', target.id, 'settings', 'tracking']);
                else void this.router.navigate([step.key === 'create_goal' ? '/goals' : '/import-export/import']);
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
        if (event.actionId === 'broken-links' && !this.isShareMode()) {
            void this.router.navigate(['/broken-links']);
            return;
        }
        if (event.actionId === 'goal' || event.actionId === 'funnel') {
            this.openConversionCreate(event.actionId);
        }
    }

    private refreshRealtimeData(kinds?: ReadonlySet<RealtimeKind>) {
        // A batch can contain both late and current records. Its first bucket cannot exclude the selected period.
        const changed = (kind: RealtimeKind) => !kinds || kinds.has(kind);
        const { hits, events, ecommerce, goals, funnels, aiFetch, imports } = REALTIME_KINDS;
        const eventChanged = changed(events) || changed(ecommerce);
        const cohort = this.requestedConversion();
        const trafficChanged = changed(hits) || (cohort && (eventChanged || changed(cohort.kind === 'goal' ? goals : funnels)));
        if (changed(hits) || eventChanged || changed(goals) || changed(funnels)) this.statsRefreshKey.update((key) => key + 1);
        if (trafficChanged || changed(aiFetch)) this.aiRefreshKey.update((key) => key + 1);
        if (trafficChanged) this.trafficRefreshKey.update((key) => key + 1);
        else if (eventChanged || changed(goals)) this.journeyGoalRefreshKey.update((key) => key + 1);
        if (changed(hits) || eventChanged || changed(goals) || changed(imports)) this.onboardingRefreshKey.update((key) => key + 1);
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
        const selection = this.reportRange.comparison();
        this.statsQuery.load({
            siteId: request.siteId,
            ...period,
            comparison: request.window === '5m' ? null : resolveComparison(period, selection, this.reportRange.selectedRange().value),
            filters: request.filters,
            goalIds: request.subject?.kind === 'goal' ? [request.subject.id] : [],
            funnelIds: request.subject?.kind === 'funnel' ? [request.subject.id] : [],
            mode: effectiveMode,
            onSuccess: () => {
                this.loadedExplicitComparison.set(selection.mode !== 'previous');
                if (effectiveMode === 'background') this.kpiUpdateKey.update((key) => key + 1);
            }
        });
    }

    private loadAIActivity(request: DashboardReportRequest, mode: AIActivityQueryMode = 'blocking') {
        const effectiveMode: AIActivityQueryMode = mode === 'background' && this.aiActivity() && !this.isAIActivityLoading() ? 'background' : 'blocking';
        const params = this.analyticsParams(request);
        this.aiActivityQuery.load({ ...params, onSuccess: () => this.aiExportRange.set({ from: params.from, to: params.to }) }, effectiveMode);
    }

    private analyticsParams(request: DashboardReportRequest) {
        return {
            siteId: request.siteId,
            ...reportWindowBounds(request.window),
            filters: request.filters,
            goalIds: request.subject?.kind === 'goal' ? [request.subject.id] : [],
            funnelIds: request.subject?.kind === 'funnel' ? [request.subject.id] : []
        };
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

    protected clearConversionSubject(clearRouteFilters = false, linkedSite: string | null = null) {
        if (this.selectedConversion()) this.selectedConversion.set(null);
        if (this.requestedConversion()) this.requestedConversion.set(null);
        const queryParams: Record<string, string | null> = { goal: null, funnel: null };
        if (linkedSite) queryParams['site'] = linkedSite;
        if (clearRouteFilters && this.route.snapshot.queryParamMap.has('filter')) queryParams['filter'] = null;
        void this.router.navigate([], { relativeTo: this.route, queryParams, queryParamsHandling: 'merge', replaceUrl: !clearRouteFilters });
    }

    protected filterDimension(type: MetricFilterType, value: string) {
        this.routeFilters.set(toggleDimensionFilter(this.activeFilters(), type, value));
    }
    protected applyMetricFilter(type: MetricFilterType, metric: MetricStat) {
        this.filterDimension(type, metric.name);
    }

    protected clearFilter() {
        this.clearConversionSubject(true);
    }

    protected activeFilterValue(type: MetricFilterType): string | null {
        return this.activeFilters().find((filter) => filter.type === type && (filter.operator ?? 'eq') === 'eq')?.value ?? null;
    }

    private filterValue(filter: MetricFilter) {
        return filter.type === 'language' ? this.displayLanguageLabel(filter.value) : filter.type === 'ai_bot_category' ? aiCategoryLabel(this.transloco, filter.value) : filter.value;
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
