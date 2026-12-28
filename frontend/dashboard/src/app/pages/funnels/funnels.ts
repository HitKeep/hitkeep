import { ReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportFileFormat } from '@core/export/report-file';
import { ChartLoadError } from '@features/analytics/components/chart-load-error';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { HttpErrorResponse } from '@angular/common/http';
import { isTransientReportError } from '@core/analytics/transient-report-error';
import { ReportFilterToolbar } from '@features/segments/report-filter-toolbar';
import { encodeFilter } from '@core/analytics/filter-rules';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal } from '@angular/core';
import { rxResource, takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormControl, FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoDecimalPipe } from '@jsverse/transloco-locale';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { ConfirmDialogModule } from '@openng/optimus-ui/confirmdialog';
import { ProgressBarModule } from '@openng/optimus-ui/progressbar';
import { SelectModule } from '@openng/optimus-ui/select';
import { TagModule } from '@openng/optimus-ui/tag';
import { TooltipModule } from '@openng/optimus-ui/tooltip';
import { catchError, finalize, forkJoin, map, of, Subscription, throwError, throwIfEmpty } from 'rxjs';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { formatCompactComparisonPeriod, isIntradayPeriod, previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { HITKEEP_CHART_PALETTE } from '@core/charts/hitkeep-chart-options';
import { CompactDurationPipe } from '@core/i18n/compact-duration.pipe';
import { formatCompactDuration, localeForLanguage } from '@core/i18n/duration-format';
import { injectActiveLang } from '@core/i18n/active-lang';
import { browserIconUrl } from '@core/i18n/browser-utils';
import { countryFlagUrl } from '@core/i18n/flag-utils';
import { SiteFavicon } from '@features/sites/components/site-favicon';
import { AIAgentIconsService } from '@services/ai-agent-icons.service';
import { CopyControl } from '@components/copy-control/copy-control';
import { dialogCancelButton, dialogDangerButton } from '@components/dialog-actions/dialog-actions';
import { SetupCallout } from '@components/setup-callout/setup-callout';
import { PageState } from '@components/page-state/page-state';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { AppTable, AppTableCell, AppTableColumn } from '@components/table/table';
import { TableRowActionItem } from '@components/table-row-actions/table-row-actions';
import { KPI_PERCENT_FORMAT } from '@features/analytics/components/kpi-card';
import { KpiComparisonCards } from '@features/analytics/components/kpi-comparison-cards';
import { kpiBaseline, type KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';
import { injectConversionDefinitions } from '@features/analytics/services/conversion-definitions';
import { ConversionSubjectCard } from '@features/analytics/components/conversion-subject-card';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { TrafficRecordsCard } from '@features/hits/components/traffic-records-card';
import { injectStatsQuery, StatsQueryMode } from '@features/analytics/services/stats-query';
import { FunnelManager } from '@features/funnels/components/funnel-manager';
import { SiteService } from '@features/sites/services/site.service';
import { FUNNEL_BREAKDOWN_DIMENSIONS, type Funnel, type FunnelBreakdownDimension, type FunnelBreakdownSegment, type FunnelSeriesPoint } from '@models/analytics.types';
import { AccessService } from '@services/access.service';
import { AnalyticsService } from '@services/analytics.service';
import { NavigationNoticeService } from '@services/navigation-notice.service';
import { REALTIME_FUNNEL_KINDS } from '@services/realtime.service';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { reportWindowBounds } from '@components/range-toolbar/range-options';
import { injectReportRange } from '@services/report-range-preferences.service';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';

@Component({
    selector: 'app-funnels',
    imports: [
        ReportExport,
        ChartLoadError,
        InvalidFilterNotice,
        ReportFilterToolbar,
        ButtonModule,
        CardModule,
        CompactDurationPipe,
        ConfirmDialogModule,
        ConversionSubjectCard,
        CopyControl,
        FunnelManager,
        FormsModule,
        ProgressBarModule,
        RouterLink,
        SelectModule,
        SiteFavicon,
        KpiComparisonCards,
        PageState,
        SetupCallout,
        ReportRangeToolbar,
        SeriesChart,
        AppTable,
        AppTableCell,
        TagModule,
        TooltipModule,
        TrafficRecordsCard,
        TranslocoDecimalPipe,
        TranslocoPipe
    ],
    providers: [ConfirmationService],
    templateUrl: './funnels.html',
    styleUrl: './funnels.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class Funnels {
    protected readonly embed = inject(EmbedService);
    protected siteService = inject(SiteService);
    private analytics = inject(AnalyticsService);
    private access = inject(AccessService);
    protected breakdownParams(type: string, value: string) {
        const filter = [...new Set([...this.routeFilters.rules().map(encodeFilter), encodeFilter({ type, value })])];
        return { funnel: this.selectedFunnelId(), filter, ...this.reportRange.linkParams() };
    }
    protected readonly routeFilters = injectRouteFilters();
    private route = inject(ActivatedRoute);
    private router = inject(Router);
    private transloco = inject(TranslocoService);
    private confirmation = inject(ConfirmationService);
    private destroyRef = inject(DestroyRef);
    private realtime = inject(RealtimeRefreshCoordinator);
    private notice = inject(NavigationNoticeService);
    private share = inject(ShareService);
    protected reportRange = injectReportRange();
    protected activeLanguage = injectActiveLang();
    private statsQuery = injectStatsQuery();
    private lastSiteId: string | null = null;
    private createRequested = false;
    private reportingRequest: Subscription | null = null;
    private seriesScope = '';
    protected readonly seriesFailed = signal(false);

    private readonly definitions = injectConversionDefinitions((siteId) => this.analytics.getFunnels(siteId));
    protected readonly funnels = this.definitions.items;
    protected readonly loading = this.definitions.loading;
    protected readonly loadError = this.definitions.error;
    protected selectedFunnelId = signal<string | null>(null);
    protected selectedFunnel = computed(() => this.funnels().find((funnel) => funnel.id === this.selectedFunnelId()) ?? null);
    protected subjectControl = new FormControl<string | null>(null);
    protected editorVisible = signal(false);
    protected editingFunnel = signal<Funnel | null>(null);
    protected deletingFunnelId = signal<string | null>(null);
    protected readonly funnelRows = computed(() => this.funnels().map((funnel) => ({ ...funnel, step_path: funnel.steps.map((step) => step.value).join(' → ') })));
    protected readonly funnelColumns: AppTableColumn<Funnel & { step_path: string }>[] = [
        { field: 'name', headerKey: 'common.columns.name', frozen: true },
        { field: 'step_path', headerKey: 'funnels.definitions.steps', sortable: false },
        { field: 'created_at', headerKey: 'common.columns.created', type: 'date', hidden: true }
    ];
    protected readonly isSelectedFunnel = (funnel: Funnel) => funnel.id === this.selectedFunnelId();
    protected readonly funnelActionLoading = (funnel: Funnel) => this.deletingFunnelId() === funnel.id;
    protected funnelSeries = signal<FunnelSeriesPoint[]>([]);
    protected comparisonFunnelSeries = signal<FunnelSeriesPoint[]>([]);
    protected seriesLoading = signal(false);
    protected readonly breakdown = signal<FunnelBreakdownDimension | ''>('');
    protected readonly breakdownOptions = computed(() => {
        this.activeLanguage();
        return [{ value: '', label: this.transloco.translate('funnels.breakdown.none') }, ...FUNNEL_BREAKDOWN_DIMENSIONS.map((value) => ({ value, label: this.transloco.translate(`funnels.breakdown.dimensions.${value}`) }))];
    });
    protected readonly stepReport = rxResource({
        params: () => {
            const funnel = this.selectedFunnel();
            const window = this.reportRange.window();
            return funnel && window && !this.routeFilters.invalid().length ? { siteId: funnel.site_id, funnelId: funnel.id, window, breakdown: this.breakdown(), filters: this.routeFilters.rules() } : undefined;
        },
        stream: ({ params: { siteId, funnelId, window, breakdown, filters } }) => {
            const range = reportWindowBounds(window);
            return this.analytics.getFunnelStats(siteId, funnelId, range.from, range.to, filters.length ? { breakdown, filters } : breakdown ? { breakdown } : undefined).pipe(map((stats) => ({ stats, range })));
        }
    });
    protected readonly funnelStats = computed(() => (this.stepReport.hasValue() ? this.stepReport.value().stats : null));
    protected exportSteps(format: ReportFileFormat): void {
        if (!this.stepReport.hasValue() || this.stepReport.isLoading()) return;
        const { stats, range } = this.stepReport.value();
        downloadReport('funnel-steps', format, [
            ['funnel', 'from', 'to', 'step', 'name', 'visitors', 'previous_visitors', 'dropoff', 'conversion_percent', 'median_seconds_from_previous', 'median_dwell_seconds'],
            ...stats.steps.map((step, index) => {
                const previous = stats.steps[index - 1]?.visitors;
                return [stats.name, range.from, range.to, index + 1, step.name, step.visitors, previous, step.dropoff, previous ? step.conversion_rate : null, step.median_seconds_from_previous, step.median_dwell_seconds];
            })
        ]);
    }

    protected readonly breakdownMatrix = computed(() => {
        const active = this.breakdown();
        const matrix = this.funnelStats()?.breakdown;
        return active && matrix?.dimension === active ? matrix : null;
    });
    protected readonly breakdownRows = computed(() =>
        (this.breakdownMatrix()?.segments ?? []).map((segment) => ({
            ...segment,
            id: segment.is_other ? '__other__' : `v:${segment.value}`
        }))
    );
    protected readonly breakdownStateKey = computed(() => `funnel-breakdown-${this.funnelStats()?.steps.length ?? 0}`);
    protected readonly isOtherSegment = (row: FunnelBreakdownSegment) => Boolean(row.is_other);
    protected readonly largestDropoff = computed(() => {
        const steps = this.funnelStats()?.steps;
        if (!steps || steps.length < 2) return null;
        const largest = steps.reduce((max, step) => (step.dropoff > max.dropoff ? step : max));
        return largest.dropoff > 0 ? largest.step_index : null;
    });
    protected readonly canOpenSegment = computed(() => !this.share.isShareMode() && !this.embed.isEmbedMode());
    protected readonly deltaFormatter = computed(
        () =>
            new Intl.NumberFormat(localeForLanguage(this.activeLanguage()), {
                signDisplay: 'exceptZero',
                minimumFractionDigits: 1,
                maximumFractionDigits: 1
            })
    );
    protected readonly rateFormatter = computed(() => new Intl.NumberFormat(localeForLanguage(this.activeLanguage()), { style: 'percent', maximumFractionDigits: 1 }));
    protected segmentLabel(row: FunnelBreakdownSegment): string {
        if (row.is_other) return this.transloco.translate('funnels.breakdown.other');
        return this.breakdown() === 'channel' ? this.transloco.translate(`common.channels.${row.value}`) : row.value;
    }
    protected readonly breakdownColumns = computed<AppTableColumn<FunnelBreakdownSegment>[]>(() => {
        this.activeLanguage();
        return [
            { field: 'value', headerKey: 'funnels.breakdown.segment', frozen: true, exportValue: (row) => this.segmentLabel(row) },
            ...(this.funnelStats()?.steps ?? []).map((_, index): AppTableColumn<FunnelBreakdownSegment> => ({
                field: `steps.${index}.visitors`,
                header: this.transloco.translate('funnels.breakdown.step', { index: index + 1 }),
                type: 'number',
                align: 'end',
                filterable: false,
                exportValue: (row) => {
                    const step = row.steps[index];
                    if (!step) return '—';
                    const values = [step.visitors, this.rateFormatter().format(step.conversion_rate / 100)];
                    if (index > 0 && step.median_seconds_from_previous != null) values.push(formatCompactDuration(step.median_seconds_from_previous, this.activeLanguage()));
                    return values.join(' · ');
                }
            })),
            { field: 'overall_conversion_rate', headerKey: 'funnels.kpis.completionRate', type: 'number', align: 'end', filterable: false, exportValue: (row) => this.rateFormatter().format(row.overall_conversion_rate / 100) },
            {
                field: 'overall_median_seconds',
                headerKey: 'funnels.breakdown.medianTime',
                type: 'number',
                align: 'end',
                filterable: false,
                exportValue: (row) => (row.overall_median_seconds == null ? '—' : formatCompactDuration(row.overall_median_seconds, this.activeLanguage()))
            }
        ];
    });
    protected trafficRefreshKey = signal(0);
    protected readonly seriesRange = signal<ComparisonPeriod | null>(null);
    protected readonly retainedPeriod = computed(() => {
        const range = this.seriesRange();
        return range ? formatCompactComparisonPeriod(range, localeForLanguage(this.activeLanguage())) : null;
    });
    protected readonly comparisonRange = signal<ComparisonPeriod | null>(null);
    protected readonly isShortRange = computed(() => isIntradayPeriod(this.seriesRange()));
    protected stats = this.statsQuery.stats;
    protected isStatsLoading = this.statsQuery.isLoading;
    protected isRefreshing = computed(() => this.loading() || this.seriesLoading() || this.stepReport.isLoading());
    protected readonly setupSite = computed(() =>
        !this.siteService.isLoading() && !this.loading() && !this.loadError() && this.funnels().length === 0 && !this.share.isShareMode() && !this.embed.isEmbedMode() ? this.siteService.activeSite() : null
    );
    protected canManage = computed(() => {
        const site = this.siteService.activeSite();
        return !!site && this.access.canSite(site.id, SITE_CAPABILITIES.manageGoals);
    });
    protected trafficFunnelIds = computed(() => {
        const selected = this.selectedFunnelId();
        return this.funnels()
            .filter((funnel) => !selected || funnel.id === selected)
            .map((funnel) => funnel.id);
    });
    protected trafficEnabled = computed(() => this.trafficFunnelIds().length > 0);
    protected trafficDescriptionKey = computed(() => (this.selectedFunnelId() ? 'funnels.traffic.selectedDescription' : 'funnels.traffic.allDescription'));
    protected trafficShareToken = computed(() => this.share.token());
    protected subjectOptions = computed(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('funnels.subject.all'), value: null },
            ...this.funnels().map((funnel) => ({
                label: funnel.name,
                value: funnel.id
            }))
        ];
    });
    protected subjectDescription = computed(() => {
        this.activeLanguage();
        const funnel = this.selectedFunnel();
        if (!funnel)
            return this.transloco.translate('funnels.definitions.count', {
                count: this.funnels().length
            });
        const steps = funnel.steps.map((step) => step.value).join(' → ');
        return `${this.transloco.translate('funnels.list.stepsCount', { count: funnel.steps.length })} · ${steps}`;
    });
    protected seriesData = computed<SeriesChartPoint[]>(() =>
        this.funnelSeries().map((point) => ({
            time: point.time,
            entries: point.entries,
            completions: point.completions,
            conversion_percent: point.entries ? (100 * point.completions) / point.entries : null
        }))
    );
    protected comparisonSeriesData = computed<SeriesChartPoint[]>(() =>
        this.comparisonFunnelSeries().map((point) => ({
            time: point.time,
            entries: point.entries,
            completions: point.completions,
            conversion_percent: point.entries ? (100 * point.completions) / point.entries : null
        }))
    );
    protected seriesConfig = computed<SeriesDefinition[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'entries',
                label: this.transloco.translate('funnels.kpis.entries'),
                color: HITKEEP_CHART_PALETTE.primary
            },
            {
                key: 'completions',
                label: this.transloco.translate('funnels.kpis.completions'),
                color: HITKEEP_CHART_PALETTE.secondary
            }
        ];
    });
    protected kpis = computed<KpiComparisonCard[]>(() => {
        this.activeLanguage();
        const entries = this.funnelSeries().reduce((sum, point) => sum + point.entries, 0);
        const completions = this.funnelSeries().reduce((sum, point) => sum + point.completions, 0);
        const comparisonEntries = this.comparisonFunnelSeries().reduce((sum, point) => sum + point.entries, 0);
        const comparisonCompletions = this.comparisonFunnelSeries().reduce((sum, point) => sum + point.completions, 0);
        const rate = entries > 0 ? (completions / entries) * 100 : null;
        const comparisonRate = comparisonEntries > 0 ? (comparisonCompletions / comparisonEntries) * 100 : null;
        const period = this.comparisonRange();
        return [
            {
                id: 'entries',
                label: this.transloco.translate('funnels.kpis.entries'),
                value: entries,
                loading: this.seriesLoading(),
                previous: kpiBaseline(period, comparisonEntries)
            },
            {
                id: 'completions',
                label: this.transloco.translate('funnels.kpis.completions'),
                value: completions,
                loading: this.seriesLoading(),
                previous: kpiBaseline(period, comparisonCompletions)
            },
            {
                id: 'completion_rate',
                label: this.transloco.translate('funnels.kpis.completionRate'),
                value: rate ?? this.transloco.translate('comparison.unavailable'),
                valueClass: rate === null ? 'text-sm font-medium text-muted-color break-words' : '',
                loading: this.seriesLoading(),
                format: KPI_PERCENT_FORMAT,
                suffix: '%',
                previous: kpiBaseline(period, comparisonRate)
            }
        ];
    });
    protected pathSuggestions = computed(() => (this.stats()?.top_pages ?? []).map((item) => item.name).filter(Boolean));
    protected readonly starterSuggestions = rxResource({
        params: () => {
            const site = this.siteService.activeSite();
            const range = this.reportRange.currentDateRange();
            return this.editorVisible() && !this.editingFunnel() && site && range ? { siteId: site.id, ...range } : undefined;
        },
        stream: ({ params }) =>
            forkJoin({
                goals: this.analytics.getGoals(params.siteId).pipe(catchError(() => of([]))),
                events: this.analytics.getEventNames(params.siteId, params.from, params.to).pipe(catchError(() => of([])))
            })
    });
    protected eventSuggestions = computed(() => [...new Set([...(this.starterSuggestions.value()?.events ?? []), ...this.funnels().flatMap((funnel) => funnel.steps.filter((step) => step.type === 'event').map((step) => step.value))])]);

    constructor() {
        this.destroyRef.onDestroy(() => {
            this.reportingRequest?.unsubscribe();
        });
        this.route.queryParamMap.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((params) => {
            const id = params.get('funnel');
            this.breakdown.set(FUNNEL_BREAKDOWN_DIMENSIONS.find((dimension) => dimension === params.get('breakdown')) ?? '');
            this.selectedFunnelId.set(id);
            this.subjectControl.setValue(id, { emitEvent: false });
            this.createRequested = params.get('create') === '1';
        });
        effect(() => {
            const site = this.siteService.activeSite();
            if (this.lastSiteId && site?.id !== this.lastSiteId) {
                this.selectedFunnelId.set(null);
                this.breakdown.set('');
                this.subjectControl.setValue(null, { emitEvent: false });
                void this.router.navigate([], {
                    relativeTo: this.route,
                    queryParams: { funnel: null, breakdown: null },
                    queryParamsHandling: 'merge',
                    replaceUrl: true
                });
            }
            this.lastSiteId = site?.id ?? null;
        });
        effect(() => {
            const site = this.siteService.activeSite();
            const dates = this.reportRange.currentDateRange();
            const funnels = this.funnels();
            const selected = this.selectedFunnelId();
            if (!site || !dates || this.loading() || this.loadError() || this.routeFilters.invalid().length) {
                this.reportingRequest?.unsubscribe();
                this.clearSeries();
                return;
            }
            if (this.createRequested && this.canManage()) {
                this.createRequested = false;
                this.openCreate();
            }
            if (selected && !funnels.some((funnel) => funnel.id === selected)) {
                this.notice.show('funnels.notices.unavailable', {
                    preserveNextNavigation: true
                });
                this.selectFunnel(null);
                return;
            }
            this.loadReporting(site.id, dates.from, dates.to, selected ? [selected] : []);
        });
        this.realtime.registerUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: REALTIME_FUNNEL_KINDS,
            enabled: () => !!this.siteService.activeSite(),
            refresh: () => this.refresh('background'),
            debounceMs: 700
        });
    }

    protected selectFunnel(id: string | null) {
        this.selectedFunnelId.set(id);
        this.subjectControl.setValue(id, { emitEvent: false });
        void this.router.navigate([], {
            relativeTo: this.route,
            queryParams: { funnel: id, create: null },
            queryParamsHandling: 'merge',
            replaceUrl: true
        });
    }
    protected openCreate() {
        if (!this.canManage()) return;
        this.editingFunnel.set(null);
        this.editorVisible.set(true);
    }
    protected openEdit(funnel: Funnel) {
        this.editingFunnel.set(funnel);
        this.editorVisible.set(true);
    }
    protected readonly funnelActions = (funnel: Funnel): TableRowActionItem[] => {
        return [
            {
                label: this.transloco.translate('common.actions.edit'),
                icon: 'pi pi-pencil',
                command: () => this.openEdit(funnel)
            },
            {
                label: this.transloco.translate('common.actions.delete'),
                icon: 'pi pi-trash',
                danger: true,
                command: () => this.confirmDelete(funnel)
            }
        ];
    };
    private confirmDelete(funnel: Funnel) {
        this.confirmation.confirm({
            message: this.transloco.translate('funnels.manager.confirmDelete', {
                name: funnel.name
            }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('common.actions.delete')),
            accept: () => this.deleteFunnel(funnel)
        });
    }
    private deleteFunnel(funnel: Funnel) {
        const site = this.siteService.activeSite();
        if (!site) return;
        this.deletingFunnelId.set(funnel.id);
        this.analytics
            .deleteFunnel(site.id, funnel.id)
            .pipe(finalize(() => this.deletingFunnelId.set(null)))
            .subscribe({
                next: () => {
                    if (site.id !== this.siteService.activeSite()?.id) return;
                    if (this.selectedFunnelId() === funnel.id) this.selectFunnel(null);
                    this.definitions.reload();
                }
            });
    }
    protected readonly onDefinitionsChanged = this.definitions.reload;
    protected refresh(mode: StatsQueryMode | 'retry' = 'blocking') {
        const site = this.siteService.activeSite();
        if (!site || this.loading()) return;
        if (this.loadError()) {
            if (mode === 'blocking') this.definitions.reload();
            return;
        }
        const dates = this.reportRange.currentDateRange();
        if (!dates) return;
        if (mode !== 'retry') this.trafficRefreshKey.update((key) => key + 1);
        const selected = this.selectedFunnelId();
        this.loadReporting(site.id, dates.from, dates.to, selected ? [selected] : [], mode);
        if (selected && mode !== 'retry') this.stepReport.reload();
    }
    private clearSeries(): void {
        this.funnelSeries.set([]);
        this.comparisonFunnelSeries.set([]);
        this.seriesRange.set(null);
        this.comparisonRange.set(null);
        this.seriesFailed.set(false);
    }
    private loadReporting(siteId: string, from: string, to: string, funnelIds: string[], mode: StatsQueryMode | 'retry' = 'blocking') {
        this.reportingRequest?.unsubscribe();
        if (this.routeFilters.invalid().length) return;
        const filters = this.routeFilters.rules();
        const scope = JSON.stringify([siteId, funnelIds, filters]);
        if (scope !== this.seriesScope) this.clearSeries();
        this.seriesScope = scope;
        const comparison = previousPeriod(from, to, this.reportRange.selectedRange().value);
        if (mode !== 'retry') this.statsQuery.load({ siteId, from, to, comparison, funnelIds, filters, mode });
        this.seriesLoading.set(mode !== 'background');
        this.reportingRequest = forkJoin({
            current: this.analytics.getFunnelTimeseries(siteId, from, to, funnelIds, filters),
            previous: this.analytics
                .getFunnelTimeseries(siteId, comparison.from, comparison.to, funnelIds, filters)
                .pipe(catchError((error) => (error instanceof HttpErrorResponse && (error.status === 401 || error.status === 403) ? throwError(() => error) : of(null))))
        })
            .pipe(
                throwIfEmpty(),
                finalize(() => this.seriesLoading.set(false))
            )
            .subscribe({
                next: ({ current, previous }) => {
                    this.seriesFailed.set(false);
                    this.funnelSeries.set(current ?? []);
                    this.comparisonFunnelSeries.set(previous ?? []);
                    this.seriesRange.set({ from, to });
                    this.comparisonRange.set(previous ? comparison : null);
                },
                error: (error) => {
                    if (!isTransientReportError(error)) this.clearSeries();
                    this.seriesFailed.set(true);
                }
            });
    }
    private readonly aiAgentIcons = inject(AIAgentIconsService);
    protected readonly browserIconUrl = browserIconUrl;
    protected readonly countryFlagUrl = countryFlagUrl;

    protected segmentFaviconDomain(dimension: FunnelBreakdownDimension | '' | undefined, value: string): string | null {
        if (!value) return null;
        if (dimension === 'ai_source') return this.aiAgentIcons.referrerIconHost(value);
        if (dimension === 'entry_source') {
            const trimmed = value.trim();
            if (!trimmed || trimmed.toLowerCase() === 'direct' || trimmed.toLowerCase() === '(direct)' || /\s/.test(trimmed)) return null;
            try {
                const host = new URL(trimmed.includes('://') ? trimmed : `https://${trimmed}`).hostname;
                return host.includes('.') ? host : null;
            } catch {
                return null;
            }
        }
        return null;
    }

    protected selectBreakdown(dimension: FunnelBreakdownDimension | '' | null) {
        const next = dimension ?? '';
        this.breakdown.set(next);
        void this.router.navigate([], {
            relativeTo: this.route,
            queryParams: { breakdown: next || null },
            queryParamsHandling: 'merge',
            replaceUrl: true
        });
    }
}
