import { MessageModule } from '@openng/optimus-ui/message';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { encodeFilter } from '@core/analytics/filter-rules';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { catchError, finalize, forkJoin, map, of, Subscription, throwIfEmpty } from 'rxjs';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { SelectModule } from '@openng/optimus-ui/select';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { SiteService } from '@features/sites/services/site.service';
import { formatStatsPeriods, isStatsAccessFailure } from '@features/analytics/services/stats-query';
import { toggleDimensionFilter } from '@core/analytics/filter-utils';
import { AnalyticsService, EventDimensionFilter } from '@core/services/analytics.service';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { ExportSplitButton, ExportStatusBanner } from '@components/export-split-button/export-split-button';
import type { FilterChipItem } from '@components/filter-chip-row/filter-chip-row';
import { ReportFilterToolbar } from '@features/segments/report-filter-toolbar';
import { NoSiteSelected } from '@components/no-site-selected/no-site-selected';
import { SetupCallout } from '@components/setup-callout/setup-callout';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { KPI_PERCENT_FORMAT } from '@features/analytics/components/kpi-card';
import { KpiComparisonCards } from '@features/analytics/components/kpi-comparison-cards';
import { kpiBaseline, type KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';
import { MetricCardGroup, MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import { EventAudience, MetricStat } from '@models/analytics.types';
import { injectActiveLang } from '@core/i18n/active-lang';
import { isIntradayPeriod, previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { safeRate } from '@core/analytics/delta-utils';
import { buildTakeoutExportFilename, DEFAULT_HITS_EXPORT_FORMAT, TakeoutExportFormat, withTakeoutExportFormat } from '@core/export/export-formats';
import { SetupStateService } from '@services/setup-state.service';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { EmbedService } from '@services/embed.service';
import { ChatbotMetricKey, ChatbotSeriesState, createEmptySeries, mergeChatbotChartSeries, totalFor } from '@pages/ai-chatbots/ai-chatbots.utils';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_KINDS } from '@services/realtime.service';
import { injectReportRange } from '@services/report-range-preferences.service';

type ScopeKey = 'provider' | 'bot_id' | 'surface' | 'model';
interface ScopeFilter {
    key: ScopeKey;
    value: string;
}

type AudienceDimensionFilterType = 'path' | 'referrer' | 'device' | 'country' | 'city' | 'provider' | 'asn';
type DataLoadMode = 'blocking' | 'background';

const CHATBOT_EVENTS: Record<ChatbotMetricKey, string> = {
    started: 'assistant.chat_started',
    sent: 'assistant.message_sent',
    rendered: 'assistant.response_rendered',
    clicked: 'assistant.citation_clicked',
    handoff: 'assistant.handoff_requested',
    assisted: 'assistant.goal_assisted'
};

@Component({
    selector: 'app-ai-chatbots',
    imports: [
        MessageModule,
        InvalidFilterNotice,
        FormsModule,
        TranslocoPipe,
        SelectModule,
        ButtonModule,
        CardModule,
        ReportRangeToolbar,
        ExportSplitButton,
        ExportStatusBanner,
        ReportFilterToolbar,
        NoSiteSelected,
        SetupCallout,
        SeriesChart,
        KpiComparisonCards,
        MetricCardGroup
    ],
    templateUrl: './ai-chatbots.html',
    styleUrl: './ai-chatbots.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AIChatbots {
    protected readonly embed = inject(EmbedService);
    protected readonly docsUrl = 'https://hitkeep.com/guides/analytics/ai-chatbot-analytics/';
    private readonly siteService = inject(SiteService);
    private readonly analyticsService = inject(AnalyticsService);
    private readonly transloco = inject(TranslocoService);
    private readonly takeoutDownloadService = inject(TakeoutDownloadService);
    private readonly setupState = inject(SetupStateService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly realtimeRefresh = inject(RealtimeRefreshCoordinator);
    protected readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();

    private seriesRequest?: Subscription;
    private detailsRequest?: Subscription;
    private scopeRequest?: Subscription;
    private loadedSubject: string | null = null;
    private accessLost = false;
    protected readonly seriesFailed = signal(false);
    protected readonly comparisonFailed = signal(false);
    protected readonly detailsFailed = signal(false);
    protected readonly scopeFailed = signal(false);
    protected readonly failed = computed(() => this.seriesFailed() || this.comparisonFailed() || this.detailsFailed() || this.scopeFailed());
    protected readonly seriesRange = signal<ComparisonPeriod | null>(null);
    protected readonly comparisonRange = signal<ComparisonPeriod | null>(null);
    private readonly detailsRange = signal<ComparisonPeriod | null>(null);
    protected readonly retainedPeriod = computed(() => formatStatsPeriods(this.seriesRange(), this.comparisonRange(), this.activeLanguage(), this.transloco.translate('comparison.vsLabel')));
    protected readonly kpiUpdateKey = signal(0);

    protected readonly selectedScopeKey = signal<ScopeKey>('provider');
    protected readonly selectedScopeValue = signal<string | null>(null);
    protected readonly activeScopeFilter = computed<ScopeFilter | null>(() => {
        const value = this.selectedScopeValue();
        if (!value) return null;
        return { key: this.selectedScopeKey(), value };
    });
    protected readonly scopeValues = signal<MetricStat[]>([]);
    protected readonly topIntents = signal<MetricStat[]>([]);
    protected readonly topProviders = signal<MetricStat[]>([]);
    protected readonly topSurfaces = signal<MetricStat[]>([]);
    protected readonly audience = signal<EventAudience | null>(null);
    protected readonly routeFilters = injectRouteFilters();
    protected readonly audienceDimFilters = this.routeFilters.rules;

    protected readonly series = signal<ChatbotSeriesState>(createEmptySeries());
    protected readonly comparisonSeries = signal<ChatbotSeriesState>(createEmptySeries());

    protected readonly isLoadingBreakdowns = signal(false);
    protected readonly isLoadingSeries = signal(false);
    protected readonly isLoadingScope = signal(false);
    protected readonly isExporting = signal(false);
    protected readonly exportState = signal<'idle' | 'success' | 'error'>('idle');

    protected readonly activeSite = computed(() => this.siteService.activeSite());
    protected readonly noSite = computed(() => !this.activeSite());
    protected readonly isLoading = computed(() => this.isLoadingSeries() || this.isLoadingBreakdowns() || this.isLoadingScope());

    /**
     * True only once the shared setup state confirms the site never sent a
     * chatbot event. Zeros inside the range with data elsewhere stay on the
     * regular empty states.
     */
    protected readonly needsSetup = computed(() => !this.failed() && this.setupState.needsSetup(this.activeSite()?.id, 'has_chatbot_events', this.seriesRange() ? this.totalStarted() : null, this.isLoading()));

    protected readonly scopeKeyOptions = computed(() => {
        this.activeLanguage();
        return [
            {
                label: this.transloco.translate('aiChatbots.filters.provider'),
                value: 'provider'
            },
            {
                label: this.transloco.translate('aiChatbots.filters.botId'),
                value: 'bot_id'
            },
            {
                label: this.transloco.translate('aiChatbots.filters.surface'),
                value: 'surface'
            },
            {
                label: this.transloco.translate('aiChatbots.filters.model'),
                value: 'model'
            }
        ] satisfies { label: string; value: ScopeKey }[];
    });
    protected readonly scopeValueOptions = computed(() => this.scopeValues().map((item) => ({ label: item.name, value: item.name })));

    protected readonly isShortRange = computed(() => isIntradayPeriod(this.seriesRange()));

    protected readonly chartSeries = computed<SeriesChartPoint[]>(() => mergeChatbotChartSeries(this.series()));

    protected readonly comparisonChartSeries = computed<SeriesChartPoint[]>(() => mergeChatbotChartSeries(this.comparisonSeries()));

    protected readonly chartConfig = computed<SeriesDefinition[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'started',
                label: this.transloco.translate('aiChatbots.kpis.conversations'),
                color: '#0f766e',
                gradientFrom: 'rgba(15, 118, 110, 0.4)',
                gradientTo: 'rgba(15, 118, 110, 0.0)'
            },
            {
                key: 'rendered',
                label: this.transloco.translate('aiChatbots.kpis.responses'),
                color: '#2563eb',
                gradientFrom: 'rgba(37, 99, 235, 0.35)',
                gradientTo: 'rgba(37, 99, 235, 0.0)'
            },
            {
                key: 'handoff',
                label: this.transloco.translate('aiChatbots.kpis.handoffs'),
                color: '#dc2626',
                gradientFrom: 'rgba(220, 38, 38, 0.3)',
                gradientTo: 'rgba(220, 38, 38, 0.0)'
            },
            {
                key: 'assisted',
                label: this.transloco.translate('aiChatbots.kpis.assistedConversions'),
                color: '#a16207',
                gradientFrom: 'rgba(161, 98, 7, 0.3)',
                gradientTo: 'rgba(161, 98, 7, 0.0)'
            }
        ];
    });

    protected readonly filterChips = computed<FilterChipItem[]>(() => {
        this.activeLanguage();
        const chips: FilterChipItem[] = [];
        const value = this.selectedScopeValue();
        if (value) {
            const scopeKey = this.selectedScopeKey();
            const keyLabel = this.scopeKeyOptions().find((item) => item.value === scopeKey)?.label ?? scopeKey;
            chips.push({
                key: `scope:${scopeKey}:${value}`,
                label: `${keyLabel}: ${value}`,
                remove: () => this.selectedScopeValue.set(null)
            });
        }
        return [...chips, ...this.routeFilters.chips()];
    });

    protected readonly exportUrl = computed(() => {
        const site = this.activeSite();
        const dates = this.getCurrentDateRange();
        if (!site || !dates || this.routeFilters.invalid().length) return '';

        const params = new URLSearchParams({ from: dates.from, to: dates.to });
        const scopeFilter = this.activeScopeFilter();
        if (scopeFilter) {
            params.set('scope_key', scopeFilter.key);
            params.set('scope_value', scopeFilter.value);
        }
        for (const filter of this.audienceDimFilters()) {
            params.append('filter', encodeFilter(filter));
        }

        return `/api/sites/${site.id}/ai-chatbots/export?${params.toString()}`;
    });

    protected readonly totalStarted = computed(() => this.totalFor('started', this.series()));
    protected readonly totalSent = computed(() => this.totalFor('sent', this.series()));
    protected readonly totalRendered = computed(() => this.totalFor('rendered', this.series()));
    protected readonly totalClicked = computed(() => this.totalFor('clicked', this.series()));
    protected readonly totalHandoff = computed(() => this.totalFor('handoff', this.series()));
    protected readonly totalAssisted = computed(() => this.totalFor('assisted', this.series()));

    protected readonly comparisonStarted = computed(() => this.totalFor('started', this.comparisonSeries()));
    protected readonly comparisonSent = computed(() => this.totalFor('sent', this.comparisonSeries()));
    protected readonly comparisonRendered = computed(() => this.totalFor('rendered', this.comparisonSeries()));
    protected readonly comparisonClicked = computed(() => this.totalFor('clicked', this.comparisonSeries()));
    protected readonly comparisonHandoff = computed(() => this.totalFor('handoff', this.comparisonSeries()));
    protected readonly comparisonAssisted = computed(() => this.totalFor('assisted', this.comparisonSeries()));

    protected readonly handoffRate = computed(() => this.safeRate(this.totalHandoff(), this.totalStarted()));
    protected readonly comparisonHandoffRate = computed(() => this.safeRate(this.comparisonHandoff(), this.comparisonStarted()));
    protected readonly citationCtr = computed(() => this.safeRate(this.totalClicked(), this.totalRendered()));
    protected readonly comparisonCitationCtr = computed(() => this.safeRate(this.comparisonClicked(), this.comparisonRendered()));

    protected readonly kpiCards = computed<KpiComparisonCard[]>(() => {
        this.activeLanguage();
        return [
            this.kpi('conversations', this.totalStarted(), this.comparisonStarted()),
            this.kpi('prompts', this.totalSent(), this.comparisonSent()),
            this.kpi('responses', this.totalRendered(), this.comparisonRendered()),
            this.kpi('assistedConversions', this.totalAssisted(), this.comparisonAssisted()),
            this.kpi('handoffRate', this.handoffRate(), this.comparisonHandoffRate(), KPI_PERCENT_FORMAT, '%'),
            this.kpi('citationCtr', this.citationCtr(), this.comparisonCitationCtr(), KPI_PERCENT_FORMAT, '%')
        ];
    });
    protected readonly metricCardTabs = computed<MetricCardGroupTab<AudienceDimensionFilterType>[]>(() => {
        this.activeLanguage();
        // Either request can finish first. Only show rows for the plotted window.
        const period = this.seriesRange();
        const details = this.detailsRange();
        const aligned = period && details && period.from === details.from && period.to === details.to;
        const audience = aligned ? this.audience() : null;
        const loadingBreakdowns = !aligned || this.isLoadingBreakdowns();
        return [
            {
                id: 'content',
                label: this.transloco.translate('common.metricGroups.content'),
                icon: 'pi-window-maximize',
                cards: [
                    ...(this.audienceDimFilters().length
                        ? []
                        : [
                              {
                                  id: 'intents',
                                  title: this.transloco.translate('aiChatbots.breakdowns.intents'),
                                  icon: 'pi-send',
                                  data: aligned ? this.topIntents() : [],
                                  isLoading: loadingBreakdowns
                              },
                              {
                                  id: 'chatbot-providers',
                                  title: this.transloco.translate('aiChatbots.breakdowns.providers'),
                                  icon: 'pi-globe',
                                  data: aligned ? this.topProviders() : [],
                                  isLoading: loadingBreakdowns
                              },
                              {
                                  id: 'surfaces',
                                  title: this.transloco.translate('aiChatbots.breakdowns.surfaces'),
                                  icon: 'pi-window-maximize',
                                  data: aligned ? this.topSurfaces() : [],
                                  isLoading: loadingBreakdowns
                              }
                          ]),
                    {
                        id: 'top-pages',
                        title: this.transloco.translate('common.metrics.topPages'),
                        icon: 'pi-file',
                        data: audience?.top_pages ?? [],
                        linkMode: 'path',
                        siteDomain: this.activeSite()?.domain ?? null,
                        isLoading: loadingBreakdowns,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('path'),
                        filterType: 'path'
                    }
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
                        data: audience?.top_referrers ?? [],
                        linkMode: 'url',
                        isLoading: loadingBreakdowns,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('referrer'),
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
                        title: this.transloco.translate('common.metrics.devices'),
                        icon: 'pi-mobile',
                        data: audience?.top_devices ?? [],
                        isLoading: loadingBreakdowns,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('device'),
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
                        title: this.transloco.translate('common.metrics.countries'),
                        icon: 'pi-globe',
                        data: audience?.top_countries ?? [],
                        isLoading: loadingBreakdowns,
                        showCountryFlags: true,
                        showCountryNames: true,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('country'),
                        filterType: 'country'
                    },
                    {
                        id: 'cities',
                        title: this.transloco.translate('common.metrics.cities'),
                        icon: 'pi-map-marker',
                        data: audience?.top_cities ?? [],
                        isLoading: loadingBreakdowns,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('city'),
                        filterType: 'city'
                    },
                    {
                        id: 'network-providers',
                        title: this.transloco.translate('common.metrics.providers'),
                        icon: 'pi-server',
                        data: audience?.top_providers ?? [],
                        isLoading: loadingBreakdowns,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('provider'),
                        filterType: 'provider'
                    },
                    {
                        id: 'asns',
                        title: this.transloco.translate('common.metrics.asns'),
                        icon: 'pi-sitemap',
                        data: audience?.top_asns ?? [],
                        isLoading: loadingBreakdowns,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('asn'),
                        filterType: 'asn'
                    }
                ]
            }
        ];
    });

    constructor() {
        const siteId = computed(() => this.activeSite()?.id);
        effect(() => {
            siteId();
            this.selectedScopeKey();
            untracked(() => {
                if (this.selectedScopeValue() !== null) {
                    this.selectedScopeValue.set(null);
                }
            });
        });

        effect(() => {
            const site = this.activeSite();
            this.reportRange.selectedRange();
            const dates = this.getCurrentDateRange();
            if (!site || !dates || this.routeFilters.invalid().length) {
                this.scopeRequest?.unsubscribe();
                this.scopeValues.set([]);
                this.scopeFailed.set(false);
                return;
            }
            const key = this.selectedScopeKey();
            untracked(() => this.loadScopeValues(site.id, dates.from, dates.to, key));
        });

        effect(() => {
            const site = this.activeSite();
            this.reportRange.selectedRange();
            const scopeFilter = this.activeScopeFilter();
            const dimFilters = this.audienceDimFilters();
            const dates = this.getCurrentDateRange();
            if (!site || !dates || this.routeFilters.invalid().length) {
                this.clearReport();
                return;
            }
            untracked(() => this.loadPrimaryData(site.id, dates.from, dates.to, scopeFilter, dimFilters));
        });
        this.realtimeRefresh.registerUntilDestroyed(this.destroyRef, {
            siteId: () => this.activeSite()?.id ?? null,
            kinds: [REALTIME_KINDS.events],
            enabled: () => !!this.activeSite() && !!this.getCurrentDateRange(),
            refresh: () => this.refreshData('background'),
            debounceMs: 700
        });
    }

    protected clearFilters() {
        this.selectedScopeValue.set(null);
        this.routeFilters.set([]);
    }

    protected toggleAudienceDimFilter(type: AudienceDimensionFilterType, item: MetricStat) {
        return this.routeFilters.set(toggleDimensionFilter(this.audienceDimFilters(), type, item.name));
    }

    protected onMetricCardClick(event: MetricCardGroupRowClick) {
        return this.toggleAudienceDimFilter(event.filterType as AudienceDimensionFilterType, event.metric);
    }

    protected activeDimensionFilterValue(type: AudienceDimensionFilterType): string | null {
        return this.audienceDimFilters().find((filter) => (filter.operator ?? 'eq') === 'eq' && filter.type === type)?.value ?? null;
    }

    protected exportFiltered(format: TakeoutExportFormat = DEFAULT_HITS_EXPORT_FORMAT) {
        const url = withTakeoutExportFormat(this.exportUrl(), format);
        if (!url || this.isExporting()) return;

        this.isExporting.set(true);
        this.exportState.set('idle');

        this.takeoutDownloadService
            .downloadFromUrl(url, buildTakeoutExportFilename(this.activeSite()?.domain, 'ai-chatbots', format))
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isExporting.set(false))
            )
            .subscribe({
                next: () => this.exportState.set('success'),
                error: () => this.exportState.set('error')
            });
    }

    /** Re-runs every request behind the page; the toolbar refresh uses the blocking mode, realtime nudges the background one. */
    protected refreshData(mode: DataLoadMode = 'blocking'): void {
        const site = this.activeSite();
        const dates = this.getCurrentDateRange();
        if (!site || !dates || this.routeFilters.invalid().length) return;

        const scopeFilter = this.activeScopeFilter();
        const dimFilters = this.audienceDimFilters();
        this.loadScopeValues(site.id, dates.from, dates.to, this.selectedScopeKey(), mode);
        this.loadPrimaryData(site.id, dates.from, dates.to, scopeFilter, dimFilters, mode);
    }

    private clearDetails() {
        this.detailsRange.set(null);
        this.topIntents.set([]);
        this.topProviders.set([]);
        this.topSurfaces.set([]);
        this.audience.set(null);
    }

    private clearReport() {
        this.seriesRequest?.unsubscribe();
        this.detailsRequest?.unsubscribe();
        this.loadedSubject = null;
        this.seriesRange.set(null);
        this.comparisonRange.set(null);
        this.series.set(createEmptySeries());
        this.comparisonSeries.set(createEmptySeries());
        this.clearDetails();
        this.seriesFailed.set(false);
        this.comparisonFailed.set(false);
        this.detailsFailed.set(false);
    }

    private clearIfAccessLost(error: unknown) {
        if (!isStatsAccessFailure(error)) return;
        this.accessLost = true;
        this.scopeRequest?.unsubscribe();
        this.scopeValues.set([]);
        this.selectedScopeValue.set(null);
        this.clearReport();
        this.seriesFailed.set(true);
    }

    private loadPrimaryData(siteId: string, from: string, to: string, scopeFilter: ScopeFilter | null, filters: EventDimensionFilter[], mode: DataLoadMode = 'blocking') {
        if (this.accessLost) return;
        const subject = JSON.stringify([siteId, scopeFilter, filters]);
        if (this.loadedSubject !== subject) this.clearReport();
        const blocking = mode === 'blocking' || this.isLoadingSeries() || !this.seriesRange();
        this.seriesRequest?.unsubscribe();
        this.detailsRequest?.unsubscribe();
        this.isLoadingSeries.set(blocking);

        const comparison = previousPeriod(from, to, this.reportRange.selectedRange().value);
        const loadedComparison = this.comparisonRange();
        const reuseComparison = !blocking && loadedComparison?.from === comparison.from && loadedComparison.to === comparison.to;
        const loadSeries = (period: ComparisonPeriod) => {
            const timeseries = (event: string) =>
                this.analyticsService.getEventTimeseries(siteId, period.from, period.to, event, scopeFilter?.key, scopeFilter?.value, filters).pipe(
                    throwIfEmpty(),
                    map((data) => data ?? [])
                );
            return forkJoin({
                started: timeseries(CHATBOT_EVENTS.started),
                sent: timeseries(CHATBOT_EVENTS.sent),
                rendered: timeseries(CHATBOT_EVENTS.rendered),
                clicked: timeseries(CHATBOT_EVENTS.clicked),
                handoff: timeseries(CHATBOT_EVENTS.handoff),
                assisted: timeseries(CHATBOT_EVENTS.assisted)
            });
        };
        const current = loadSeries({ from, to });
        const previous = reuseComparison
            ? of(this.comparisonSeries())
            : loadSeries(comparison).pipe(
                  catchError((error) => {
                      if (isStatsAccessFailure(error)) throw error;
                      return of(null);
                  })
              );
        this.seriesRequest = forkJoin({ current, previous })
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isLoadingSeries.set(false))
            )
            .subscribe({
                next: ({ current, previous }) => {
                    this.loadedSubject = subject;
                    this.seriesFailed.set(false);
                    this.comparisonFailed.set(!previous);
                    this.series.set(current);
                    this.comparisonSeries.set(previous ?? createEmptySeries());
                    this.seriesRange.set({ from, to });
                    this.comparisonRange.set(previous ? comparison : null);
                    if (!blocking) this.kpiUpdateKey.update((key) => key + 1);
                },
                error: (error) => {
                    this.clearIfAccessLost(error);
                    this.seriesFailed.set(true);
                }
            });

        // A failed or slow breakdown must not prevent the timeline from settling.
        if (!this.accessLost) this.loadDetails(siteId, from, to, scopeFilter, filters, blocking);
    }

    private loadScopeValues(siteId: string, from: string, to: string, key: ScopeKey, mode: DataLoadMode = 'blocking') {
        // A full refresh or site switch starts here. A filter change alone cannot resume a denied report.
        this.accessLost = false;
        const blocking = mode === 'blocking' || this.isLoadingScope();
        this.scopeRequest?.unsubscribe();
        this.isLoadingScope.set(blocking);
        if (blocking) this.scopeValues.set([]);
        this.scopeRequest = this.analyticsService
            .getEventPropertyBreakdown(siteId, from, to, CHATBOT_EVENTS.started, key)
            .pipe(
                throwIfEmpty(),
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isLoadingScope.set(false))
            )
            .subscribe({
                next: (data) => {
                    this.scopeValues.set(data ?? []);
                    this.scopeFailed.set(false);
                },
                error: (error) => {
                    this.scopeValues.set([]);
                    this.scopeFailed.set(true);
                    this.clearIfAccessLost(error);
                }
            });
    }

    private loadDetails(siteId: string, from: string, to: string, scopeFilter: ScopeFilter | null, filters: EventDimensionFilter[], blocking: boolean) {
        this.isLoadingBreakdowns.set(blocking);
        const breakdown = (event: string, key: string) => (filters.length ? of([]) : this.analyticsService.getEventPropertyBreakdown(siteId, from, to, event, key).pipe(throwIfEmpty()));
        this.detailsRequest = forkJoin({
            intents: breakdown(CHATBOT_EVENTS.sent, 'intent'),
            providers: breakdown(CHATBOT_EVENTS.started, 'provider'),
            surfaces: breakdown(CHATBOT_EVENTS.started, 'surface'),
            audience: this.analyticsService.getEventAudience(siteId, from, to, CHATBOT_EVENTS.started, scopeFilter?.key, scopeFilter?.value, filters).pipe(throwIfEmpty())
        })
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isLoadingBreakdowns.set(false))
            )
            .subscribe({
                next: ({ intents, providers, surfaces, audience }) => {
                    this.detailsFailed.set(false);
                    this.detailsRange.set({ from, to });
                    this.topIntents.set(intents ?? []);
                    this.topProviders.set(providers ?? []);
                    this.topSurfaces.set(surfaces ?? []);
                    this.audience.set(audience);
                },
                error: (error) => {
                    this.clearDetails();
                    this.detailsFailed.set(true);
                    this.clearIfAccessLost(error);
                }
            });
    }

    protected getCurrentDateRange(): { from: string; to: string } | null {
        return this.reportRange.currentDateRange();
    }

    private totalFor(key: ChatbotMetricKey, state: ChatbotSeriesState): number {
        return totalFor(key, state);
    }

    private safeRate(numerator: number, denominator: number): number {
        return safeRate(numerator, denominator);
    }

    private kpi(id: string, value: number, previous: number, format?: Intl.NumberFormatOptions, suffix?: string): KpiComparisonCard {
        return {
            id,
            label: this.transloco.translate(`aiChatbots.kpis.${id}`),
            value,
            previous: kpiBaseline(this.comparisonRange(), previous),
            format,
            suffix,
            loading: this.isLoadingSeries(),
            updateKey: this.kpiUpdateKey()
        };
    }
}
