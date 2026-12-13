import { ChartLoadError } from '@features/analytics/components/chart-load-error';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { HttpErrorResponse } from '@angular/common/http';
import { isTransientReportError } from '@core/analytics/transient-report-error';
import { ReportFilterToolbar } from '@features/segments/report-filter-toolbar';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormControl } from '@angular/forms';
import { ActivatedRoute, Router } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoDecimalPipe } from '@jsverse/transloco-locale';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { ConfirmDialogModule } from '@openng/optimus-ui/confirmdialog';
import { MessageModule } from '@openng/optimus-ui/message';
import { catchError, EMPTY, finalize, forkJoin, of, Subscription, throwError, throwIfEmpty } from 'rxjs';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { formatCompactComparisonPeriod, isIntradayPeriod, previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { localeForLanguage } from '@core/i18n/duration-format';
import { safeRate } from '@core/analytics/delta-utils';
import { HITKEEP_CHART_PALETTE } from '@core/charts/hitkeep-chart-options';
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
import { type StatsQueryMode } from '@features/analytics/services/stats-query';
import { StatsService } from '@features/analytics/services/stats.service';
import { SiteService } from '@features/sites/services/site.service';
import { GoalManager } from '@features/goals/components/goal-manager';
import { Goal, GoalSeriesPoint, GoalStats, SiteStats } from '@models/analytics.types';
import { AccessService } from '@services/access.service';
import { AnalyticsService } from '@services/analytics.service';
import { NavigationNoticeService } from '@services/navigation-notice.service';
import { REALTIME_GOAL_KINDS } from '@services/realtime.service';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';
import { injectActiveLang } from '@core/i18n/active-lang';

@Component({
    selector: 'app-goals',
    imports: [
        ChartLoadError,
        InvalidFilterNotice,
        ReportFilterToolbar,
        ButtonModule,
        CardModule,
        ConfirmDialogModule,
        ConversionSubjectCard,
        CopyControl,
        GoalManager,
        KpiComparisonCards,
        MessageModule,
        PageState,
        SetupCallout,
        ReportRangeToolbar,
        SeriesChart,
        AppTable,
        AppTableCell,
        TrafficRecordsCard,
        TranslocoDecimalPipe,
        TranslocoPipe
    ],
    providers: [ConfirmationService],
    templateUrl: './goals.html',
    styleUrl: './goals.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class Goals {
    protected readonly embed = inject(EmbedService);
    protected siteService = inject(SiteService);
    private analytics = inject(AnalyticsService);
    private statsService = inject(StatsService);
    private access = inject(AccessService);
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
    private activeLanguage = injectActiveLang();
    private lastSiteId: string | null = null;
    private createRequested = false;
    private reportingRequest: Subscription | null = null;
    private seriesScope = '';
    protected readonly seriesFailed = signal(false);

    private readonly definitions = injectConversionDefinitions((siteId) => this.analytics.getGoals(siteId));
    protected readonly goals = this.definitions.items;
    protected readonly goalsLoading = this.definitions.loading;
    protected readonly goalsError = this.definitions.error;
    protected selectedGoalId = signal<string | null>(null);
    protected selectedGoal = computed(() => this.goals().find((goal) => goal.id === this.selectedGoalId()) ?? null);
    protected readonly goalRows = computed(() =>
        this.goals().map((goal) => {
            const stats = this.conversionStats(goal);
            return { ...goal, conversions: stats?.conversions ?? 0, conversion_rate: stats?.conversion_rate ?? 0 };
        })
    );
    protected readonly goalColumns: AppTableColumn<Goal & { conversions: number; conversion_rate: number }>[] = [
        { field: 'name', headerKey: 'common.columns.name', frozen: true },
        {
            field: 'type',
            headerKey: 'common.columns.type',
            type: 'enum',
            groupable: true,
            options: [
                { value: 'path', labelKey: 'goals.types.path' },
                { value: 'event', labelKey: 'goals.types.event' }
            ]
        },
        { field: 'value', headerKey: 'common.columns.value' },
        { field: 'conversions', headerKey: 'goals.kpis.conversions', type: 'number', align: 'end', total: true },
        { field: 'conversion_rate', headerKey: 'common.kpis.conversionRate', type: 'number', align: 'end' }
    ];
    protected readonly definitionColumns = this.goalColumns.filter(({ field }) => field !== 'conversions' && field !== 'conversion_rate');
    protected readonly isSelectedGoal = (goal: Goal) => goal.id === this.selectedGoalId();
    protected readonly goalActionLoading = (goal: Goal) => this.deletingGoalId() === goal.id;
    protected subjectControl = new FormControl<string | null>(null);
    protected editorVisible = signal(false);
    protected editingGoal = signal<Goal | null>(null);
    protected deletingGoalId = signal<string | null>(null);
    protected stats = signal<SiteStats | null>(null);
    protected baselineStats = signal<SiteStats | null>(null);
    protected goalSeries = signal<GoalSeriesPoint[]>([]);
    protected comparisonGoalSeries = signal<GoalSeriesPoint[]>([]);
    protected seriesLoading = signal(false);
    protected trafficRefreshKey = signal(0);
    protected isRefreshing = computed(() => this.goalsLoading() || this.seriesLoading());
    protected readonly seriesRange = signal<ComparisonPeriod | null>(null);
    protected readonly retainedPeriod = computed(() => {
        const range = this.seriesRange();
        return range ? formatCompactComparisonPeriod(range, localeForLanguage(this.activeLanguage())) : null;
    });
    private readonly statsComparisonRange = signal<ComparisonPeriod | null>(null);
    protected readonly comparisonRange = signal<ComparisonPeriod | null>(null);
    protected readonly isShortRange = computed(() => isIntradayPeriod(this.seriesRange()));
    protected readonly setupSite = computed(() =>
        !this.siteService.isLoading() && !this.goalsLoading() && !this.goalsError() && this.goals().length === 0 && !this.share.isShareMode() && !this.embed.isEmbedMode() ? this.siteService.activeSite() : null
    );
    protected canManage = computed(() => {
        const site = this.siteService.activeSite();
        return !!site && this.access.canSite(site.id, SITE_CAPABILITIES.manageGoals);
    });
    protected trafficGoalIds = computed(() => {
        const selected = this.selectedGoalId();
        return this.goals()
            .filter((goal) => !selected || goal.id === selected)
            .map((goal) => goal.id);
    });
    protected trafficEnabled = computed(() => this.trafficGoalIds().length > 0);
    protected trafficDescriptionKey = computed(() => (this.selectedGoalId() ? 'goals.traffic.selectedDescription' : 'goals.traffic.allDescription'));
    protected trafficShareToken = computed(() => this.share.token());
    protected subjectOptions = computed(() => {
        this.activeLanguage();
        return [{ label: this.transloco.translate('goals.subject.all'), value: null }, ...this.goals().map((goal) => ({ label: goal.name, value: goal.id }))];
    });
    protected subjectDescription = computed(() => {
        this.activeLanguage();
        const goal = this.selectedGoal();
        if (!goal)
            return this.transloco.translate('goals.definitions.count', {
                count: this.goals().length
            });
        return `${this.transloco.translate(`goals.types.${goal.type}`)} · ${goal.value}`;
    });
    protected goalSeriesChart = computed<SeriesChartPoint[]>(() =>
        this.goalSeries().map((point) => ({
            time: point.time,
            conversions: point.conversions
        }))
    );
    protected comparisonGoalSeriesChart = computed<SeriesChartPoint[]>(() =>
        this.comparisonGoalSeries().map((point) => ({
            time: point.time,
            conversions: point.conversions
        }))
    );
    protected seriesConfig = computed<SeriesDefinition[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'conversions',
                label: this.transloco.translate('goals.kpis.conversions'),
                color: HITKEEP_CHART_PALETTE.primary
            }
        ];
    });
    protected kpis = computed<KpiComparisonCard[]>(() => {
        this.activeLanguage();
        const conversions = this.goalSeries().reduce((sum, point) => sum + point.conversions, 0);
        const comparisonConversions = this.comparisonGoalSeries().reduce((sum, point) => sum + point.conversions, 0);
        const convertingSessions = this.stats()?.unique_sessions ?? 0;
        const comparisonConvertingSessions = this.stats()?.comparison?.unique_sessions;
        const allSessions = this.baselineStats()?.unique_sessions ?? 0;
        const comparisonAllSessions = this.baselineStats()?.comparison?.unique_sessions;
        const rate = safeRate(convertingSessions, allSessions);
        const comparisonRate = comparisonConvertingSessions == null || comparisonAllSessions == null ? null : safeRate(comparisonConvertingSessions, comparisonAllSessions);
        const seriesPeriod = this.comparisonRange();
        const statsPeriod = this.statsComparisonRange();
        const loading = this.seriesLoading();
        return [
            {
                id: 'conversions',
                label: this.transloco.translate('goals.kpis.conversions'),
                value: conversions,
                loading,
                previous: kpiBaseline(seriesPeriod, comparisonConversions)
            },
            {
                id: 'converting_sessions',
                label: this.transloco.translate('goals.kpis.convertingSessions'),
                value: convertingSessions,
                loading,
                previous: kpiBaseline(statsPeriod, comparisonConvertingSessions)
            },
            {
                id: 'conversion_rate',
                label: this.transloco.translate('common.kpis.conversionRate'),
                value: rate,
                loading,
                format: KPI_PERCENT_FORMAT,
                suffix: '%',
                previous: kpiBaseline(statsPeriod, comparisonRate)
            }
        ];
    });
    protected tableStats = computed(() => new Map((this.baselineStats()?.goals ?? []).map((item) => [item.goal_id, item])));
    protected eventSuggestions = computed(() =>
        this.goals()
            .filter((goal) => goal.type === 'event')
            .map((goal) => goal.value)
    );

    constructor() {
        this.destroyRef.onDestroy(() => this.reportingRequest?.unsubscribe());
        this.route.queryParamMap.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((params) => {
            const id = params.get('goal');
            this.selectedGoalId.set(id);
            this.subjectControl.setValue(id, { emitEvent: false });
            this.createRequested = params.get('create') === '1';
        });
        effect(() => {
            const site = this.siteService.activeSite();
            if (this.lastSiteId && site?.id !== this.lastSiteId) {
                this.selectedGoalId.set(null);
                this.subjectControl.setValue(null, { emitEvent: false });
                void this.router.navigate([], {
                    relativeTo: this.route,
                    queryParams: { goal: null },
                    queryParamsHandling: 'merge',
                    replaceUrl: true
                });
            }
            this.lastSiteId = site?.id ?? null;
        });
        effect(() => {
            const site = this.siteService.activeSite();
            const dates = this.reportRange.currentDateRange();
            const goals = this.goals();
            const selected = this.selectedGoalId();
            if (!site || !dates || this.goalsLoading() || this.goalsError() || this.routeFilters.invalid().length) {
                this.reportingRequest?.unsubscribe();
                this.clearReport();
                return;
            }
            if (this.createRequested && this.canManage()) {
                this.createRequested = false;
                this.openCreate();
            }
            if (selected && !goals.some((goal) => goal.id === selected)) {
                this.notice.show('goals.notices.unavailable', {
                    preserveNextNavigation: true
                });
                this.selectGoal(null);
                return;
            }
            const cohortIds = selected ? [selected] : goals.map((goal) => goal.id);
            const seriesIds = selected ? [selected] : [];
            this.loadReporting(site.id, dates.from, dates.to, cohortIds, seriesIds);
        });
        this.realtime.registerUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: REALTIME_GOAL_KINDS,
            enabled: () => !!this.siteService.activeSite(),
            refresh: () => this.refresh('background'),
            debounceMs: 700
        });
    }

    protected selectGoal(id: string | null) {
        this.selectedGoalId.set(id);
        this.subjectControl.setValue(id, { emitEvent: false });
        void this.router.navigate([], {
            relativeTo: this.route,
            queryParams: { goal: id, create: null },
            queryParamsHandling: 'merge',
            replaceUrl: true
        });
    }
    protected openCreate() {
        if (!this.canManage()) return;
        this.editingGoal.set(null);
        this.editorVisible.set(true);
    }
    protected openEdit(goal: Goal) {
        this.editingGoal.set(goal);
        this.editorVisible.set(true);
    }
    protected readonly goalActions = (goal: Goal): TableRowActionItem[] => {
        return [
            {
                label: this.transloco.translate('common.actions.edit'),
                icon: 'pi pi-pencil',
                command: () => this.openEdit(goal)
            },
            {
                label: this.transloco.translate('common.actions.delete'),
                icon: 'pi pi-trash',
                danger: true,
                command: () => this.confirmDelete(goal)
            }
        ];
    };
    private confirmDelete(goal: Goal) {
        this.confirmation.confirm({
            message: this.transloco.translate('goals.manager.confirmDelete', {
                name: goal.name
            }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('common.actions.delete')),
            accept: () => this.deleteGoal(goal)
        });
    }
    private deleteGoal(goal: Goal) {
        const site = this.siteService.activeSite();
        if (!site) return;
        this.deletingGoalId.set(goal.id);
        this.analytics
            .deleteGoal(site.id, goal.id)
            .pipe(finalize(() => this.deletingGoalId.set(null)))
            .subscribe({
                next: () => {
                    if (site.id !== this.siteService.activeSite()?.id) return;
                    if (this.selectedGoalId() === goal.id) this.selectGoal(null);
                    this.definitions.reload();
                }
            });
    }
    protected readonly onDefinitionsChanged = this.definitions.reload;
    protected refresh(mode: StatsQueryMode | 'retry' = 'blocking') {
        const site = this.siteService.activeSite();
        if (!site || this.goalsLoading()) return;
        if (this.goalsError()) {
            if (mode === 'blocking') this.definitions.reload();
            return;
        }
        const dates = this.reportRange.currentDateRange();
        if (!dates) return;
        if (mode !== 'retry') this.trafficRefreshKey.update((key) => key + 1);
        const selected = this.selectedGoalId();
        this.loadReporting(site.id, dates.from, dates.to, selected ? [selected] : this.goals().map((goal) => goal.id), selected ? [selected] : [], mode === 'retry' ? 'blocking' : mode);
    }
    private clearReport(): void {
        this.statsComparisonRange.set(null);
        this.stats.set(null);
        this.baselineStats.set(null);
        this.goalSeries.set([]);
        this.comparisonGoalSeries.set([]);
        this.seriesRange.set(null);
        this.comparisonRange.set(null);
        this.seriesFailed.set(false);
    }
    private loadReporting(siteId: string, from: string, to: string, cohortIds: string[], seriesIds: string[], mode: StatsQueryMode = 'blocking') {
        this.reportingRequest?.unsubscribe();
        if (this.routeFilters.invalid().length) return;
        const filters = this.routeFilters.rules();
        const scope = JSON.stringify([siteId, cohortIds, seriesIds, filters]);
        if (scope !== this.seriesScope) this.clearReport();
        this.seriesScope = scope;
        this.seriesLoading.set(mode === 'blocking');
        const comparison = previousPeriod(from, to, this.reportRange.selectedRange().value);
        if (cohortIds.length === 0) {
            this.reportingRequest = this.statsService
                .fetchStats(siteId, from, to, filters, [], [], undefined, comparison)
                .pipe(
                    throwIfEmpty(),
                    catchError(() => {
                        this.baselineStats.set(null);
                        return EMPTY;
                    }),
                    finalize(() => this.seriesLoading.set(false))
                )
                .subscribe((baseline) => this.baselineStats.set(baseline));
            return;
        }
        this.reportingRequest = forkJoin({
            cohort: this.statsService.fetchStats(siteId, from, to, filters, cohortIds, [], undefined, comparison),
            baseline: this.statsService.fetchStats(siteId, from, to, filters, [], [], undefined, comparison),
            current: this.analytics.getGoalTimeseries(siteId, from, to, seriesIds, filters),
            previous: this.analytics
                .getGoalTimeseries(siteId, comparison.from, comparison.to, seriesIds, filters)
                .pipe(catchError((error) => (error instanceof HttpErrorResponse && (error.status === 401 || error.status === 403) ? throwError(() => error) : of(null))))
        })
            .pipe(
                throwIfEmpty(),
                finalize(() => this.seriesLoading.set(false))
            )
            .subscribe({
                next: ({ cohort, baseline, current, previous }) => {
                    this.seriesFailed.set(false);
                    this.statsComparisonRange.set(comparison);
                    this.stats.set(cohort);
                    this.baselineStats.set(baseline);
                    this.goalSeries.set(current ?? []);
                    this.comparisonGoalSeries.set(previous ?? []);
                    this.seriesRange.set({ from, to });
                    this.comparisonRange.set(previous ? comparison : null);
                },
                error: (error) => {
                    if (!isTransientReportError(error)) this.clearReport();
                    this.seriesFailed.set(true);
                }
            });
    }
    protected conversionStats(goal: Goal): GoalStats | undefined {
        return this.tableStats().get(goal.id);
    }
}
