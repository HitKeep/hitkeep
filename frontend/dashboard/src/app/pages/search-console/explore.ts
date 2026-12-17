import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, input, linkedSignal, output, signal } from '@angular/core';
import { takeUntilDestroyed, toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { SelectModule } from '@openng/optimus-ui/select';
import { TagModule } from '@openng/optimus-ui/tag';
import { first, map, of, Subscription, switchMap } from 'rxjs';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { FilterChipItem, FilterChipRow } from '@components/filter-chip-row/filter-chip-row';
import { TEAM_CAPABILITIES } from '@core/access/capabilities';
import { buildSparkline, formatDataForSEOMarketOptions, isAiSqueeze, loadRememberedMarketKey, pickPreferredMarket, saveRememberedMarketKey, type DataForSEOSparkline } from '@core/analytics/dataforseo-ui.utils';
import { localeForLanguage } from '@core/i18n/duration-format';
import { SiteService } from '@features/sites/services/site.service';
import { AccessService } from '@services/access.service';
import { DataForSEOKeywordVolumeRow, DataForSEOMarket, DataForSEOService, DataForSEOStatus } from '@services/dataforseo.service';
import { Breakdown, LandingSelection, ReportTable, WebMetrics } from '@services/search-console-explore.service';
import { TeamService } from '@services/team.service';
import { SearchContextChart, SearchContextSession } from './context-chart';
import { ExploreLandings } from './explore-landings';
import { injectExploreRefresh } from './explore-refresh';
import { canFilter, injectExploreReport, settledWeek } from './explore-report';

// Split only validated page values for display. URL serialization can change
// paths, empty query delimiters and ports that distinguish exact filters.
function pageLabel(value: string) {
    const parts = /^https?:\/\/([^/?#\\]+)([/?#].*)?$/i.exec(value);
    if (!parts) return null;
    const [, host, suffix = ''] = parts;
    return { host, path: suffix.startsWith('/') ? suffix : '/' + suffix };
}

@Component({
    selector: 'app-search-console-explore',
    imports: [NgTemplateOutlet, FormsModule, RouterLink, TranslocoPipe, ButtonModule, InputTextModule, MessageModule, SelectModule, TagModule, SearchContextChart, FilterChipRow, DialogShell, ExploreLandings],
    providers: [SearchContextSession],
    templateUrl: './explore.html',
    styleUrl: './explore.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SearchConsoleExplore {
    readonly canConfigure = input(false);
    readonly navigateTo = output<'connection' | 'performance'>();
    protected readonly spans = [7, 28, 90];

    private readonly i18n = inject(TranslocoService);
    private readonly dataforseo = inject(DataForSEOService);
    private readonly access = inject(AccessService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly teams = inject(TeamService);
    private readonly sites = inject(SiteService);
    private readonly language = toSignal(this.i18n.langChanges$, { initialValue: this.i18n.getActiveLang() });
    protected readonly view = injectExploreReport();
    protected readonly sync = injectExploreRefresh(this.view);

    private keywordVolumesRequest?: Subscription;
    private enrichRequest?: Subscription;
    private readonly reportSite = computed(() => this.view.target()?.site);
    protected readonly keywordVolumes = linkedSignal({ source: this.reportSite, computation: (): DataForSEOKeywordVolumeRow[] => [] });
    protected readonly enrichOpen = linkedSignal({ source: this.reportSite, computation: () => false });
    protected readonly enrichLoading = signal(false);
    protected readonly enrichBusy = linkedSignal({ source: this.reportSite, computation: () => false });
    protected readonly enrichError = signal('');
    protected readonly enrichCost = signal<number | null>(null);
    protected readonly dataforseoStatus = linkedSignal<string | null, DataForSEOStatus | null>({ source: () => this.teams.activeTeamId(), computation: () => null });
    protected readonly dataforseoMarkets = linkedSignal<string | null, DataForSEOMarket[]>({ source: () => this.teams.activeTeamId(), computation: () => [] });
    protected readonly selectedMarketKey = linkedSignal({ source: this.reportSite, computation: (site) => loadRememberedMarketKey(site) });
    protected readonly volumeMarket = computed(() => {
        const rows = this.keywordVolumes();
        const key = this.selectedMarketKey();
        const match = rows.find((row) => `${row.location_code}:${row.language_code}` === key);
        return match ?? (this.enrichOpen() && key ? null : rows[0]);
    });
    protected readonly sortByAiVolume = signal(false);
    protected readonly filterAiSqueezeOnly = signal(false);

    protected readonly canEnrichQueries = computed(() => this.view.table().table === 'queries' && !this.ai() && !!this.view.target()?.manager && this.access.canAdministerActiveTeam(TEAM_CAPABILITIES.manageIntegrations) && this.rows().length > 0);
    protected readonly showAiVolumeColumn = computed(() => this.view.table().table === 'queries' && !this.ai() && !!this.volumeMarket());
    protected readonly keywordVolumeMap = computed(() => {
        const map = new Map<string, DataForSEOKeywordVolumeRow>();
        const market = this.volumeMarket();
        for (const row of this.keywordVolumes()) {
            if (row.location_code !== market?.location_code || row.language_code !== market.language_code) continue;
            const key = row.keyword.toLowerCase();
            if (!map.has(key)) map.set(key, row);
        }
        return map;
    });
    protected readonly enrichableKeywords = computed(() =>
        Array.from(
            new Set(
                this.rows()
                    .map((row) => row.value.trim().toLowerCase())
                    .filter(Boolean)
            )
        ).slice(0, 50)
    );
    protected readonly marketOptions = computed(() => formatDataForSEOMarketOptions(this.dataforseoMarkets(), this.language()));
    protected readonly selectedMarket = computed(() => {
        const key = this.selectedMarketKey();
        return this.marketOptions().find((opt) => opt.key === key)?.market ?? this.dataforseoMarkets()[0] ?? null;
    });
    protected readonly estimatedEnrichCost = computed(() => {
        // DataForSEO doubles both rates on 13 January 2027.
        const rate = Date.now() < Date.UTC(2027, 0, 13) ? 0.0001 : 0.0002;
        return (100 + this.enrichableKeywords().length) * rate;
    });

    constructor() {
        this.destroyRef.onDestroy(() => {
            this.enrichRequest?.unsubscribe();
            this.keywordVolumesRequest?.unsubscribe();
        });
        effect((onCleanup) => {
            const siteId = this.view.target()?.site;
            const queriesActive = this.view.table().table === 'queries' && !this.ai();
            if (!siteId || !queriesActive) {
                this.keywordVolumesRequest?.unsubscribe();
                this.keywordVolumesRequest = undefined;
                if (!siteId) this.keywordVolumes.set([]);
                this.enrichOpen.set(false);
                return;
            }
            this.loadKeywordVolumes(siteId);
            onCleanup(() => {
                this.keywordVolumesRequest?.unsubscribe();
                this.keywordVolumesRequest = undefined;
            });
        });
    }
    protected readonly landing = computed<LandingSelection | null>(() => {
        const report = this.view.report();
        const target = this.view.target();
        const page = this.view.activeFilters().find((filter) => filter.dimension === 'pages')?.value;
        if (!target || !report || !page || this.view.loading() || this.view.error() || report.mapping_revision !== target.revision) return null;
        return { site: target.site, page, from: report.from, to: report.to, mapping_revision: report.mapping_revision };
    });
    protected readonly landingOpen = linkedSignal({ source: this.landing, computation: () => false });
    protected readonly landingNotice = linkedSignal({ source: this.view.state.error, computation: (): string => 'integration.googleSearchConsole.errors.mapping' });
    protected readonly ai = computed(() => this.view.scope() === 'generativeAi');
    protected readonly scopes = ['overall', 'generativeAi'] as const;
    protected readonly dimensions = computed<Breakdown[]>(() => (this.ai() ? ['pages', 'countries', 'devices'] : ['queries', 'pages', 'countries', 'devices', 'appearance']));
    protected readonly sizes = [25, 50, 100] as const;
    protected readonly chips = computed<FilterChipItem[]>(() => {
        this.language();
        return this.view.activeFilters().map(({ dimension, value }) => ({
            key: dimension,
            label: this.i18n.translate('searchConsole.explore.' + dimension) + ' · ' + value,
            remove: () => this.view.filter(dimension)
        }));
    });
    protected readonly rows = computed(() => {
        const page = this.view.page();
        if (!page) return [];
        const showAi = this.showAiVolumeColumn();
        const volumeMap = showAi ? this.keywordVolumeMap() : null;
        const countFormat = showAi ? this.formats().count : null;
        let mapped = page.rows.map((row) => {
            const filterable = canFilter(page.name, row.value);
            const entry = volumeMap?.get(row.value.trim().toLowerCase()) ?? null;
            const aiVolume = entry ? entry.ai_search_volume : null;
            const aiSqueeze = entry ? isAiSqueeze(row.impressions, row.ctr, aiVolume) : false;
            const aiVol = showAi ? this.formatAiVolume(entry, countFormat!) : null;
            return { ...row, filterable, address: filterable && page.name === 'pages' ? pageLabel(row.value) : null, aiVolume, aiSqueeze, aiVol };
        });
        if (showAi && this.filterAiSqueezeOnly()) {
            mapped = mapped.filter((row) => row.aiSqueeze);
        }
        if (showAi && this.sortByAiVolume()) {
            mapped = [...mapped].sort((a, b) => (b.aiVolume ?? -1) - (a.aiVolume ?? -1));
        }
        return mapped;
    });
    protected readonly hasAiSqueezeRows = computed(() => {
        const page = this.view.page();
        if (!page || !this.showAiVolumeColumn()) return false;
        const map = this.keywordVolumeMap();
        return page.rows.some((row) => {
            const entry = map.get(row.value.trim().toLowerCase());
            return !!entry && isAiSqueeze(row.impressions, row.ctr, entry.ai_search_volume);
        });
    });
    protected readonly metrics = computed(() => {
        const columns: { key: keyof WebMetrics; label: string }[] = [
            { key: 'clicks', label: 'searchConsole.kpis.clicks' },
            { key: 'impressions', label: 'searchConsole.kpis.impressions' },
            { key: 'ctr', label: 'searchConsole.kpis.ctr' }
        ];
        if (!this.ai()) columns.push({ key: 'average_position', label: 'searchConsole.kpis.position' });
        return columns;
    });

    protected readonly headers = computed(() => [{ key: 'value' as const, label: 'searchConsole.explore.' + this.view.table().table }, ...this.metrics()]);

    protected readonly formats = computed(() => {
        const locale = localeForLanguage(this.language());
        return {
            count: new Intl.NumberFormat(locale),
            ctr: new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 2 }),
            position: new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }),
            date: new Intl.DateTimeFormat(locale, { timeZone: 'UTC', dateStyle: 'medium' }),
            timestamp: new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' }),
            usd: new Intl.NumberFormat(locale, { style: 'currency', currency: 'USD', currencyDisplay: 'code', minimumFractionDigits: 3, maximumFractionDigits: 6 })
        };
    });

    protected readonly hasDailyMetrics = computed(() => this.view.report()?.series.some((day) => day.metrics !== null));
    protected readonly zoomDisabled = computed(() => this.sync.running() || this.view.loading() || this.landingOpen());
    protected readonly showingPriorRange = computed(() => {
        const report = this.view.report();
        const range = this.view.range();
        return !!report && (report.from !== range.from || report.to !== range.to);
    });
    protected readonly span = computed(() => {
        const { from, to } = this.view.range();
        return to === this.view.latestDay() ? (Date.parse(to) - Date.parse(from)) / 86400000 + 1 : 0;
    });

    protected chooseSpan(days: number) {
        const to = settledWeek().to;
        const from = new Date(Date.parse(to) - (days - 1) * 86400000).toISOString().slice(0, 10);
        this.view.setRange({ from, to });
    }

    protected readonly unmatched = computed(() => this.view.report()?.series.some((day) => day.status === 'no_match'));

    protected invalidateLanding(selection: LandingSelection, reason: 'changed' | 'denied') {
        if (selection !== this.landing() || !this.landingOpen()) return;
        this.view.state.reject();
        this.landingNotice.set(reason === 'changed' ? 'searchConsole.landings.changed' : 'searchConsole.states.denied');
    }

    protected metric(values: WebMetrics, key: keyof WebMetrics): string {
        const value = values[key];
        if (value === null) return '—';
        const formats = this.formats();
        return (key === 'ctr' ? formats.ctr : key === 'average_position' ? formats.position : formats.count).format(value);
    }

    protected date(value: string): string {
        return this.formats().date.format(Date.parse(value));
    }

    protected timestamp(value: string): string {
        return this.formats().timestamp.format(Date.parse(value));
    }

    protected sort(key: ReportTable['sort']) {
        this.sortByAiVolume.set(false);
        const { sort, direction } = this.view.table();
        const ascending = sort === key ? direction === 'desc' : key === 'value';
        this.view.changeTable({ sort: key, direction: ascending ? 'asc' : 'desc' });
    }

    private formatAiVolume(entry: DataForSEOKeywordVolumeRow | null, countFormat: Intl.NumberFormat): { label: string; trend: string | null; positive: boolean; sparkline: DataForSEOSparkline | null; title: string | null } {
        if (!entry) return { label: '—', trend: null, positive: false, sparkline: null, title: null };
        const label = countFormat.format(entry.ai_search_volume);
        const sparkline = buildSparkline(entry.monthly);
        let trend: string | null = null;
        let positive = false;
        let title: string | null = null;
        if (sparkline) {
            if (sparkline.deltaPct !== null) {
                positive = sparkline.deltaPct >= 0;
                trend = `${sparkline.deltaPct >= 0 ? '+' : ''}${sparkline.deltaPct}%`;
            }
            const firstFmt = countFormat.format(sparkline.first);
            const lastFmt = countFormat.format(sparkline.last);
            title = `${sparkline.firstPeriod}: ${firstFmt} → ${sparkline.lastPeriod}: ${lastFmt}${trend ? ` (${trend})` : ''}`;
        }
        return { label, trend, positive, sparkline, title };
    }

    protected selectEnrichMarket(key: string): void {
        this.selectedMarketKey.set(key);
        const market = this.selectedMarket();
        if (market) saveRememberedMarketKey(this.view.target()?.site, market);
    }

    protected toggleEnrich(): void {
        if (this.enrichOpen()) {
            this.enrichOpen.set(false);
            return;
        }
        this.enrichOpen.set(true);
        this.enrichError.set('');
        this.enrichCost.set(null);
        const teamId = this.teams.activeTeamId();
        if (!teamId) return;
        if (this.dataforseoStatus()?.team_id === teamId && this.dataforseoMarkets().length) {
            const preferred = pickPreferredMarket(this.dataforseoMarkets(), this.reportSite());
            if (preferred) this.selectedMarketKey.set(`${preferred.location_code}:${preferred.language_code}`);
            return;
        }
        this.enrichRequest?.unsubscribe();
        this.enrichLoading.set(true);
        this.enrichRequest = this.dataforseo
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
                    this.dataforseoStatus.set(status);
                    this.dataforseoMarkets.set(markets);
                    const preferred = pickPreferredMarket(markets, this.view.target()?.site);
                    if (preferred) this.selectedMarketKey.set(`${preferred.location_code}:${preferred.language_code}`);
                    this.enrichLoading.set(false);
                },
                error: () => {
                    if (this.teams.activeTeamId() !== teamId) return;
                    this.enrichLoading.set(false);
                    this.enrichError.set('integration.dataforseo.errors.unavailable');
                }
            });
    }

    protected confirmEnrich(): void {
        const status = this.dataforseoStatus();
        const market = this.selectedMarket();
        const site = this.sites.activeSite();
        const keywords = this.enrichableKeywords();
        if (
            !this.canEnrichQueries() ||
            !this.enrichOpen() ||
            !status?.connected ||
            !status.available ||
            status.team_id !== this.teams.activeTeamId() ||
            !market ||
            !site?.domain ||
            site.id !== this.reportSite() ||
            !keywords.length ||
            this.enrichBusy()
        )
            return;
        saveRememberedMarketKey(site.id, market);
        this.enrichBusy.set(true);
        this.enrichError.set('');
        this.enrichCost.set(null);
        this.enrichRequest?.unsubscribe();
        this.enrichRequest = this.dataforseo
            .checkKeywordVolume(status, { id: site.id, domain: site.domain }, market, keywords)
            .pipe(first(), takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (res) => {
                    if (this.sites.activeSite()?.id !== site.id) return;
                    this.enrichBusy.set(false);
                    this.enrichCost.set(res.cost_usd);
                    this.loadKeywordVolumes(site.id);
                },
                error: () => {
                    if (this.sites.activeSite()?.id !== site.id) return;
                    this.enrichBusy.set(false);
                    this.enrichError.set('integration.dataforseo.errors.provider');
                }
            });
    }

    private loadKeywordVolumes(siteId: string): void {
        this.keywordVolumesRequest?.unsubscribe();
        this.keywordVolumesRequest = this.dataforseo
            .listKeywordVolumes(siteId, 250)
            .pipe(first(), takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (items) => {
                    if (this.view.target()?.site === siteId) this.keywordVolumes.set(items);
                },
                error: () => {
                    if (this.view.target()?.site === siteId) this.keywordVolumes.set([]);
                }
            });
    }
}
