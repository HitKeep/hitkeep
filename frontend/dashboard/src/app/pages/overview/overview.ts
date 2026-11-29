import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { catchError, combineLatest, finalize, of, startWith, Subscription } from 'rxjs';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { IconFieldModule } from '@openng/optimus-ui/iconfield';
import { InputIconModule } from '@openng/optimus-ui/inputicon';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { SelectModule } from '@openng/optimus-ui/select';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { previousPeriod } from '@core/analytics/comparison-period';
import { calcDelta } from '@core/analytics/delta-utils';
import { KPI_DELTA_FORMAT, kpiDeltaClass } from '@features/analytics/components/kpi-comparison-metric';
import { localeForLanguage } from '@core/i18n/duration-format';
import { injectActiveLang } from '@core/i18n/active-lang';
import { DateRange } from '@components/range-toolbar/range-toolbar';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { SiteFavicon } from '@features/sites/components/site-favicon';
import { SiteService } from '@features/sites/services/site.service';
import { StatsService } from '@features/analytics/services/stats.service';
import { ChartDataPoint, Site, SiteOverviewStats } from '@models/analytics.types';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { PreferenceStorage } from '@services/preference-storage';
import { injectReportRange } from '@services/report-range-preferences.service';

type OverviewSortKey = 'domain' | 'pageviews' | 'visitors';
type OverviewSiteStatus = 'loading' | 'ready' | 'error';

interface SiteStatsState {
    status: OverviewSiteStatus;
    stats: SiteOverviewStats | null;
    previous?: SiteOverviewStats;
}

interface OverviewSortOption {
    label: string;
    value: OverviewSortKey;
}

type OverviewSparkline = { kind: 'dot'; y: number } | { kind: 'line'; points: string; areaPoints: string };

interface OverviewSiteRow {
    site: Site;
    status: OverviewSiteStatus;
    pageviews: number;
    visitors: number;
    hasBaseline: boolean;
    metrics: { label: string; value: string; delta: string | null; deltaClass: string }[];
    sparkline: OverviewSparkline | null;
    sparklineAria: string;
    hasTraffic: boolean;
    searchText: string;
}

const SPARKLINE_WIDTH = 160;
const SPARKLINE_HEIGHT = 56;

const OVERVIEW_SORT_STORAGE_KEY = 'hitkeep.overviewSort';
const OVERVIEW_SORT_KEYS: readonly OverviewSortKey[] = ['domain', 'pageviews', 'visitors'];

@Component({
    selector: 'app-overview-page',
    imports: [FormsModule, ButtonModule, CardModule, IconFieldModule, InputIconModule, InputTextModule, MessageModule, ReportRangeToolbar, SelectModule, SiteFavicon, SkeletonModule, TranslocoPipe],
    templateUrl: './overview.html',
    styleUrl: './overview.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class OverviewPage {
    protected readonly siteService = inject(SiteService);
    private readonly transloco = inject(TranslocoService);
    private readonly formats = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        return {
            number: new Intl.NumberFormat(locale, { maximumFractionDigits: 1 }),
            percent: new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 1 }),
            relative: new Intl.NumberFormat(locale, KPI_DELTA_FORMAT),
            signed: new Intl.NumberFormat(locale, { signDisplay: 'exceptZero', maximumFractionDigits: 1 })
        };
    });
    private readonly statsService = inject(StatsService);
    private readonly destroyRef = inject(DestroyRef);
    protected readonly layoutContext = inject(MainLayoutContextService);
    private readonly preferenceStorage = inject(PreferenceStorage);
    private readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();
    private statsRequest: Subscription | null = null;
    private loadSequence = 0;

    protected readonly searchTerm = signal('');
    protected readonly sortValue = signal<OverviewSortKey>(this.initialSort());
    protected readonly siteStates = signal<Record<string, SiteStatsState>>({});
    protected readonly isStatsLoading = signal(false);

    protected readonly sortOptions = computed<OverviewSortOption[]>(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('overview.sort.domain'), value: 'domain' },
            { label: this.transloco.translate('overview.sort.pageviews'), value: 'pageviews' },
            { label: this.transloco.translate('dashboard.kpis.uniqueSessions'), value: 'visitors' }
        ];
    });

    protected readonly siteRows = computed<OverviewSiteRow[]>(() => {
        this.activeLanguage();
        const term = this.searchTerm().trim().toLowerCase();
        const states = this.siteStates();
        const rows = this.siteService.sites().map((site) => this.buildSiteRow(site, states[site.id] ?? { status: 'loading', stats: null }));
        return rows.filter((row) => !term || row.searchText.includes(term)).sort((left, right) => this.compareRows(left, right));
    });

    constructor() {
        effect(() => {
            this.loadSiteStats(this.siteService.sites(), this.currentDateRange());
        });

        this.destroyRef.onDestroy(() => this.statsRequest?.unsubscribe());
    }

    protected onSearch(event: Event): void {
        this.searchTerm.set((event.target as HTMLInputElement | null)?.value ?? '');
    }

    protected setSort(value: OverviewSortKey | null): void {
        if (value === 'domain' || value === 'pageviews' || value === 'visitors') {
            this.sortValue.set(value);
            this.preferenceStorage.write(OVERVIEW_SORT_STORAGE_KEY, value);
        }
    }

    protected refreshOverview(): void {
        this.loadSiteStats(this.siteService.sites(), this.currentDateRange());
    }

    protected openAddSite(): void {
        this.layoutContext.openAddSite();
    }

    protected openDashboard(site: Site): void {
        this.layoutContext.onSiteSelected(site);
    }

    protected openDashboardFromKeyboard(event: KeyboardEvent, site: Site): void {
        if (event.key !== 'Enter' && event.key !== ' ') {
            return;
        }

        event.preventDefault();
        this.openDashboard(site);
    }

    private loadSiteStats(sites: Site[], range: DateRange | null): void {
        const sequence = ++this.loadSequence;
        this.statsRequest?.unsubscribe();

        if (!range || sites.length === 0) {
            this.siteStates.set({});
            this.isStatsLoading.set(false);
            return;
        }

        this.isStatsLoading.set(true);
        this.siteStates.set(
            Object.fromEntries(
                sites.map((site) => [
                    site.id,
                    {
                        status: 'loading',
                        stats: null
                    } satisfies SiteStatsState
                ])
            )
        );

        const baseline = previousPeriod(range.from, range.to);
        this.statsRequest = combineLatest({
            current: this.statsService.fetchSitesOverviewStats(range.from, range.to),
            previous: this.statsService.fetchSitesOverviewStats(baseline.from, baseline.to).pipe(
                startWith(null),
                catchError(() => of(null))
            )
        })
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => {
                    if (this.loadSequence === sequence) {
                        this.isStatsLoading.set(false);
                    }
                })
            )
            .subscribe({
                next: ({ current, previous }) => {
                    if (this.loadSequence !== sequence) {
                        return;
                    }

                    const statsBySite = new Map(current.sites.map((stats) => [stats.site_id, stats]));
                    const previousBySite = new Map(previous?.sites.filter((stats) => stats.status === 'ready').map((stats) => [stats.site_id, stats]));
                    this.siteStates.set(
                        Object.fromEntries(
                            sites.map((site) => {
                                const stats = statsBySite.get(site.id);
                                if (!stats || stats.status === 'error') {
                                    return [site.id, { status: 'error', stats: null } satisfies SiteStatsState];
                                }
                                return [site.id, { status: 'ready', stats, previous: previousBySite.get(site.id) } satisfies SiteStatsState];
                            })
                        )
                    );
                },
                error: () => {
                    if (this.loadSequence !== sequence) {
                        return;
                    }
                    this.siteStates.set(Object.fromEntries(sites.map((site) => [site.id, { status: 'error', stats: null } satisfies SiteStatsState])));
                }
            });
    }

    private buildSiteRow(site: Site, state: SiteStatsState): OverviewSiteRow {
        const { stats, previous } = state;
        const chartData = stats?.chart_data ?? [];
        const pageviews = stats?.total_pageviews ?? 0;
        const visitors = stats?.unique_sessions ?? 0;
        const pagesPerSession = stats && visitors > 0 ? pageviews / visitors : null;
        const previousPagesPerSession = previous?.unique_sessions ? previous.total_pageviews / previous.unique_sessions : null;
        const hasTraffic = pageviews > 0 || visitors > 0 || chartData.some((point) => point.pageviews > 0 || point.visitors > 0);
        return {
            site,
            status: state.status,
            pageviews,
            visitors,
            hasBaseline: !!previous,
            metrics: [
                this.metric('overview.metrics.pageviews', stats?.total_pageviews, previous?.total_pageviews),
                this.metric('dashboard.kpis.uniqueSessions', stats?.unique_sessions, previous?.unique_sessions),
                this.metric('dashboard.kpis.bounceRate', stats?.unique_sessions ? stats.bounce_rate : null, previous?.unique_sessions ? previous.bounce_rate : null, true),
                this.metric('dashboard.kpis.pagesPerSession', pagesPerSession, previousPagesPerSession)
            ],
            sparkline: hasTraffic ? this.buildSparkline(chartData) : null,
            sparklineAria: this.transloco.translate('overview.chartAria', { site: site.domain }),
            hasTraffic,
            searchText: site.domain.toLowerCase()
        };
    }

    private metric(label: string, current: number | null | undefined, previous: number | null | undefined, bounceRate = false) {
        const format = this.formats();
        const value = current == null ? '—' : bounceRate ? format.percent.format(current / 100) : format.number.format(current);
        if (current == null || previous == null) return { label, value, delta: null, deltaClass: '' };

        if (bounceRate) {
            const points = current - previous;
            return { label, value, delta: this.transloco.translate('comparison.percentagePoints', { value: format.signed.format(points) }), deltaClass: kpiDeltaClass(points, true) };
        }
        const change = calcDelta(current, previous);
        // A zero baseline supports an absolute change only.
        const delta = change === null ? format.signed.format(current - previous) : format.relative.format(change / 100);
        return { label, value, delta, deltaClass: kpiDeltaClass(change ?? current - previous, false) };
    }

    private compareRows(left: OverviewSiteRow, right: OverviewSiteRow): number {
        switch (this.sortValue()) {
            case 'pageviews':
                return right.pageviews - left.pageviews || left.site.domain.localeCompare(right.site.domain);
            case 'visitors':
                return right.visitors - left.visitors || left.site.domain.localeCompare(right.site.domain);
            default:
                return left.site.domain.localeCompare(right.site.domain);
        }
    }

    private buildSparkline(data: ChartDataPoint[]): OverviewSparkline | null {
        if (!data.length) return null;
        const values = data.map((point) => point.pageviews);
        const max = Math.max(...values, 1);
        const yForValue = (value: number) => SPARKLINE_HEIGHT - (value / max) * (SPARKLINE_HEIGHT - 4) - 2;
        if (values.length === 1) return { kind: 'dot', y: yForValue(values[0]) };
        const points = values
            .map((value, index) => {
                const x = (index / (values.length - 1)) * SPARKLINE_WIDTH;
                const y = yForValue(value);
                return `${x.toFixed(1)},${y.toFixed(1)}`;
            })
            .join(' ');
        return { kind: 'line', points, areaPoints: `0,${SPARKLINE_HEIGHT} ${points} ${SPARKLINE_WIDTH},${SPARKLINE_HEIGHT}` };
    }

    private initialSort(): OverviewSortKey {
        const stored = this.preferenceStorage.read<OverviewSortKey>(OVERVIEW_SORT_STORAGE_KEY);
        return stored !== null && OVERVIEW_SORT_KEYS.includes(stored) ? stored : 'domain';
    }

    private currentDateRange(): DateRange | null {
        return this.reportRange.currentDateRange();
    }
}
