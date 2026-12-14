import { ReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportFileFormat } from '@core/export/report-file';
import { AgentSetupPill } from '@components/agent-setup-pill/agent-setup-pill';
import { ChangeDetectionStrategy, Component, computed, inject, linkedSignal, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { rxResource } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { catchError, combineLatest, of, startWith } from 'rxjs';
import { ButtonModule } from '@openng/optimus-ui/button';
import { IconFieldModule } from '@openng/optimus-ui/iconfield';
import { InputIconModule } from '@openng/optimus-ui/inputicon';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { SelectModule } from '@openng/optimus-ui/select';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { TagModule } from '@openng/optimus-ui/tag';
import { formatCompactComparisonPeriod, previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { calcDelta } from '@core/analytics/delta-utils';
import { KPI_DELTA_FORMAT, kpiDeltaClass } from '@features/analytics/components/kpi-comparison-metric';
import { localeForLanguage } from '@core/i18n/duration-format';
import { injectActiveLang } from '@core/i18n/active-lang';
import { type ReportWindow, reportWindowBounds } from '@components/range-toolbar/range-options';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { SiteService } from '@features/sites/services/site.service';
import { StatsService } from '@features/analytics/services/stats.service';
import { ChartDataPoint, Site, SiteOverviewStats, SitesOverviewStatsResponse, TeamSites } from '@models/analytics.types';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { PreferenceStorage } from '@services/preference-storage';
import { TeamService } from '@services/team.service';
import { teamLogoUrl } from '@core/utils/team-avatar';
import { injectReportRange } from '@services/report-range-preferences.service';
import { OverviewSiteCard, OverviewSiteRow, OverviewSiteStatus, OverviewSparkline } from './overview-site-card';

type OverviewSortKey = 'domain' | 'pageviews' | 'visitors';

interface SiteStatsState {
    status: OverviewSiteStatus;
    stats: SiteOverviewStats | null;
    previous?: SiteOverviewStats;
}

interface OverviewSortOption {
    label: string;
    value: OverviewSortKey;
}

interface OverviewTeamGroup {
    id: string;
    name: string;
    avatarUrl: string;
    isActive: boolean;
    siteCountLabel: string;
    rows: OverviewSiteRow[];
}

interface OverviewLoadParams {
    scope: 'team' | 'teams';
    window: ReportWindow;
    teamsSignature: string;
    sitesRevision: string | number;
}

interface OverviewLoadResult {
    range: ComparisonPeriod;
    baseline: ComparisonPeriod;
    current: SitesOverviewStatsResponse;
    previous: SitesOverviewStatsResponse | null;
}

const SPARKLINE_WIDTH = 160;
const SPARKLINE_HEIGHT = 56;

const OVERVIEW_SORT_STORAGE_KEY = 'hitkeep.overviewSort';
const OVERVIEW_SORT_KEYS: readonly OverviewSortKey[] = ['domain', 'pageviews', 'visitors'];

@Component({
    selector: 'app-overview-page',
    imports: [ReportExport, AgentSetupPill, FormsModule, ButtonModule, IconFieldModule, InputIconModule, InputTextModule, OverviewSiteCard, ReportRangeToolbar, SelectModule, SkeletonModule, TagModule, TranslocoPipe],
    templateUrl: './overview.html',
    styleUrl: './overview.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class OverviewPage {
    protected readonly siteService = inject(SiteService);
    protected readonly teamService = inject(TeamService);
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
    protected readonly layoutContext = inject(MainLayoutContextService);
    private readonly preferenceStorage = inject(PreferenceStorage);
    private readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();

    protected readonly skeletonPlaceholders = [1, 2, 3] as const;
    protected readonly searchTerm = signal('');
    protected readonly sortValue = signal<OverviewSortKey>(this.initialSort());
    protected readonly openingSiteId = signal<string | null>(null);
    protected readonly isGroupedByTeam = this.teamService.hasMultipleTeams;
    protected readonly isSearching = computed(() => this.searchTerm().trim() !== '');

    /** Tracks site mutations within the active team without incrementing on team switches. */
    private readonly activeSitesRevision = linkedSignal<{ teamId: string; sitesKey: string }, number>({
        source: () => ({
            teamId: this.teamService.activeTeamId(),
            sitesKey: this.siteService
                .sites()
                .map((site) => `${site.id}:${site.domain}`)
                .join('|')
        }),
        computation: (current, previous) => {
            if (!previous || current.teamId !== previous.source.teamId) {
                return previous?.value ?? 0;
            }
            return current.sitesKey !== previous.source.sitesKey ? previous.value + 1 : previous.value;
        }
    });

    /** Holds the last stable load params during team switches so rxResource does not refetch on reorder. */
    private readonly loadParams = linkedSignal<{ pending: boolean; next: OverviewLoadParams | undefined }, OverviewLoadParams | undefined>({
        source: () => {
            if (this.layoutContext.isContextPending()) {
                return { pending: true, next: undefined };
            }
            const grouped = this.isGroupedByTeam();
            const window = this.reportRange.window();
            if (!window) {
                return { pending: false, next: undefined };
            }
            const sites = this.siteService.sites();
            if (!grouped && sites.length === 0) {
                return { pending: false, next: undefined };
            }
            const teamsSignature = this.teamService
                .teams()
                .map((team) => `${team.id}:${team.name}:${team.logo_url}`)
                .join('|');
            const sitesRevision = grouped ? this.activeSitesRevision() : sites.map((site) => `${site.id}:${site.domain}`).join('|');
            return {
                pending: false,
                next: {
                    scope: grouped ? 'teams' : 'team',
                    window,
                    teamsSignature,
                    sitesRevision
                }
            };
        },
        computation: (current, previous) => {
            if (current.pending) {
                return previous?.value;
            }
            const prev = previous?.value;
            const next = current.next;
            if (prev && next && prev.scope === next.scope && prev.window === next.window && prev.teamsSignature === next.teamsSignature && prev.sitesRevision === next.sitesRevision) {
                return prev;
            }
            return next;
        }
    });

    private readonly overviewResource = rxResource<OverviewLoadResult, OverviewLoadParams | undefined>({
        params: () => this.loadParams(),
        stream: ({ params }) => {
            const range = reportWindowBounds(params.window);
            const baseline = previousPeriod(range.from, range.to, this.reportRange.selectedRange().value);
            return combineLatest({
                range: of(range),
                baseline: of(baseline),
                current: this.statsService.fetchSitesOverviewStats(range.from, range.to, params.scope),
                previous: this.statsService.fetchSitesOverviewStats(baseline.from, baseline.to, params.scope).pipe(
                    startWith(null),
                    catchError(() => of(null))
                )
            });
        }
    });

    private readonly rangeLabel = computed(() => (this.overviewResource.hasValue() ? formatCompactComparisonPeriod(this.overviewResource.value().range, localeForLanguage(this.activeLanguage())) : null));
    private readonly baselineLabel = computed(() => (this.overviewResource.hasValue() ? formatCompactComparisonPeriod(this.overviewResource.value().baseline, localeForLanguage(this.activeLanguage())) : null));
    protected readonly isStatsLoading = computed(() => this.overviewResource.isLoading());

    /** Sites grouped by team, retained across reloads until the user switches back to single-team mode. */
    protected readonly teamGroups = linkedSignal<{ grouped: boolean; hasValue: boolean; teams: TeamSites[] | undefined }, TeamSites[] | null>({
        source: () => ({
            grouped: this.isGroupedByTeam(),
            hasValue: this.overviewResource.hasValue(),
            teams: this.overviewResource.hasValue() ? this.overviewResource.value().current.teams : undefined
        }),
        computation: (current, previous) => {
            if (!current.grouped) {
                return null;
            }
            if (current.hasValue) {
                return current.teams ?? [];
            }
            return previous?.value ?? null;
        }
    });

    /** Set when the grouped overview failed and there are no site cards to mark as errored. */
    protected readonly loadFailed = computed(() => {
        if (!this.isGroupedByTeam() || !this.overviewResource.error()) {
            return false;
        }
        const groups = this.teamGroups();
        return groups === null || groups.every((team) => team.sites.length === 0);
    });

    protected readonly siteStates = computed<Record<string, SiteStatsState>>(() => {
        if (this.overviewResource.isLoading()) {
            return {};
        }
        const grouped = this.isGroupedByTeam();
        if (this.overviewResource.error()) {
            const sites = grouped ? (this.teamGroups()?.flatMap((team) => team.sites) ?? []) : this.siteService.sites();
            return Object.fromEntries(sites.map((site) => [site.id, { status: 'error', stats: null } satisfies SiteStatsState]));
        }
        if (!this.overviewResource.hasValue()) {
            return {};
        }
        const { current, previous } = this.overviewResource.value();
        const statsBySite = new Map(current.sites.map((stats) => [stats.site_id, stats]));
        const previousBySite = new Map(previous?.sites.filter((stats) => stats.status === 'ready').map((stats) => [stats.site_id, stats]));
        const responseSites = grouped ? (current.teams ?? []).flatMap((team) => team.sites) : this.siteService.sites();
        return Object.fromEntries(
            responseSites.map((site) => {
                const stats = statsBySite.get(site.id);
                if (!stats || stats.status === 'error') {
                    return [site.id, { status: 'error', stats: null } satisfies SiteStatsState];
                }
                return [site.id, { status: 'ready', stats, previous: previousBySite.get(site.id) } satisfies SiteStatsState];
            })
        );
    });

    protected readonly sortOptions = computed<OverviewSortOption[]>(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('overview.sort.domain'), value: 'domain' },
            { label: this.transloco.translate('overview.sort.pageviews'), value: 'pageviews' },
            { label: this.transloco.translate('dashboard.kpis.uniqueSessions'), value: 'visitors' }
        ];
    });

    protected readonly siteRows = computed<OverviewSiteRow[]>(() => {
        const activeTeamId = this.teamService.activeTeamId();
        return this.filterAndSort(this.siteService.sites().map((site) => this.buildRowFromState(site, activeTeamId)));
    });

    protected readonly teamRows = computed<OverviewTeamGroup[]>(() => {
        const activeTeamId = this.teamService.activeTeamId();
        const groups = (this.teamGroups() ?? []).map((team) => {
            const rows = this.filterAndSort(team.sites.map((site) => this.buildRowFromState(site, team.id, team.name)));
            return {
                id: team.id,
                name: team.name,
                avatarUrl: teamLogoUrl(team),
                isActive: team.id === activeTeamId,
                siteCountLabel: this.siteCountLabel(rows.length),
                rows
            };
        });
        // The active team comes first; the rest keep the order of the team switcher.
        return [...groups.filter((group) => group.isActive), ...groups.filter((group) => !group.isActive)];
    });

    /** Grouped mode lists every team, empty ones included, unless a search hides the groups without matches. */
    protected readonly hasVisibleRows = computed(() => (this.isGroupedByTeam() ? this.teamRows().some((group) => group.rows.length > 0) || (!this.isSearching() && this.teamRows().length > 0) : this.siteRows().length > 0));

    protected readonly hasNoSites = computed(() => (this.isGroupedByTeam() ? this.teamGroups()?.length === 0 : this.siteService.sites().length === 0));

    protected readonly exportSites = computed(() => {
        const rows = this.isGroupedByTeam() ? this.teamRows().flatMap((group) => group.rows) : this.siteRows();
        return rows.filter((row) => row.status === 'ready' && !!this.siteStates()[row.site.id]?.stats?.chart_data?.length);
    });

    protected exportOverview(format: ReportFileFormat): void {
        if (!this.overviewResource.hasValue() || this.layoutContext.isContextPending()) return;
        const { range, baseline } = this.overviewResource.value();
        const rows = this.exportSites().flatMap(({ site }) => {
            const { stats, previous } = this.siteStates()[site.id];
            const points = (data: ChartDataPoint[], period: string, bounds: ComparisonPeriod) => data.map((point) => [site.domain, period, bounds.from, bounds.to, point.time, point.pageviews, point.visitors]);
            return [...points(stats?.chart_data ?? [], 'current', range), ...points(previous?.chart_data ?? [], 'comparison', baseline)];
        });
        downloadReport('overview', format, [['domain', 'period', 'from', 'to', 'time', 'pageviews', 'visitors'], ...rows]);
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
        this.overviewResource.reload();
    }

    protected switchToTeam(teamId: string): void {
        const team = this.teamService.teams().find((candidate) => candidate.id === teamId);
        if (team) this.layoutContext.onTeamSelected(team);
    }

    protected openAddSite(): void {
        this.layoutContext.openAddSite();
    }

    /** Opens a site's dashboard; a site from another team switches to that team first. */
    protected openDashboard(site: Site, teamId?: string): void {
        if (teamId && teamId !== this.teamService.activeTeamId()) {
            this.openingSiteId.set(site.id);
            this.layoutContext.openSiteInTeam(teamId, site);
            return;
        }
        this.openingSiteId.set(null);
        this.layoutContext.onSiteSelected(site);
    }

    protected isSitePending(siteId: string): boolean {
        return this.layoutContext.isContextPending() && this.openingSiteId() === siteId;
    }

    private siteCountLabel(count: number): string {
        this.activeLanguage();
        return count === 1 ? this.transloco.translate('overview.teams.siteCountOne') : this.transloco.translate('overview.teams.siteCountMany', { count });
    }

    private buildRowFromState(site: Site, teamId: string, teamName = ''): OverviewSiteRow {
        this.activeLanguage();
        return this.buildSiteRow(site, teamId, teamName, this.siteStates()[site.id] ?? { status: 'loading', stats: null });
    }

    private filterAndSort(rows: OverviewSiteRow[]): OverviewSiteRow[] {
        const term = this.searchTerm().trim().toLowerCase();
        return rows.filter((row) => !term || row.searchText.includes(term)).sort((left, right) => this.compareRows(left, right));
    }

    private buildSiteRow(site: Site, teamId: string, teamName: string, state: SiteStatsState): OverviewSiteRow {
        const { stats, previous } = state;
        const chartData = stats?.chart_data ?? [];
        const pageviews = stats?.total_pageviews ?? 0;
        const visitors = stats?.unique_sessions ?? 0;
        const pagesPerSession = stats && visitors > 0 ? pageviews / visitors : null;
        const previousPagesPerSession = previous?.unique_sessions ? previous.total_pageviews / previous.unique_sessions : null;
        const hasTraffic = pageviews > 0 || visitors > 0 || chartData.some((point) => point.pageviews > 0 || point.visitors > 0);
        return {
            site,
            teamId,
            status: state.status,
            pageviews,
            visitors,
            baselineNote: previous ? this.baselineLabel() : null,
            metrics: [
                this.metric('overview.metrics.pageviews', stats?.total_pageviews, previous?.total_pageviews),
                this.metric('dashboard.kpis.uniqueSessions', stats?.unique_sessions, previous?.unique_sessions),
                this.metric('dashboard.kpis.bounceRate', stats?.unique_sessions ? stats.bounce_rate : null, previous?.unique_sessions ? previous.bounce_rate : null, true),
                this.metric('dashboard.kpis.pagesPerSession', pagesPerSession, previousPagesPerSession)
            ],
            sparkline: hasTraffic ? this.buildSparkline(chartData) : null,
            sparklineAria: this.transloco.translate('overview.pageviewsChartAria', { site: site.domain, period: this.rangeLabel(), total: this.formats().number.format(pageviews) }),
            hasTraffic,
            // Keep the comparison visible when traffic has dropped to zero or the baseline failed.
            quiet:
                state.status === 'ready' &&
                stats?.total_pageviews === 0 &&
                stats.unique_sessions === 0 &&
                !hasTraffic &&
                previous?.total_pageviews === 0 &&
                previous.unique_sessions === 0 &&
                !previous.chart_data?.some((point) => point.pageviews > 0 || point.visitors > 0),
            searchText: teamName ? `${site.domain} ${teamName}`.toLowerCase() : site.domain.toLowerCase()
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
}
