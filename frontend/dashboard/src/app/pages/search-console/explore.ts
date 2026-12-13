import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, inject, linkedSignal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { FilterChipItem, FilterChipRow } from '@components/filter-chip-row/filter-chip-row';
import { HITKEEP_CHART_PALETTE } from '@core/charts/hitkeep-chart-options';
import { localeForLanguage } from '@core/i18n/duration-format';
import { KpiCard } from '@features/analytics/components/kpi-card';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from '@features/analytics/components/series-chart';
import { Breakdown, LandingSelection, ReportTable, WebMetrics } from '@services/search-console-explore.service';
import { ExploreLandings } from './explore-landings';
import { injectExploreRefresh } from './explore-refresh';
import { canFilter, injectExploreReport } from './explore-report';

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
    imports: [NgTemplateOutlet, TranslocoPipe, ButtonModule, InputTextModule, MessageModule, KpiCard, SeriesChart, FilterChipRow, DialogShell, ExploreLandings],
    templateUrl: './explore.html',
    styleUrl: './explore.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SearchConsoleExplore {
    private readonly i18n = inject(TranslocoService);
    private readonly language = toSignal(this.i18n.langChanges$, { initialValue: this.i18n.getActiveLang() });
    protected readonly view = injectExploreReport();
    protected readonly sync = injectExploreRefresh(this.view);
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
    protected readonly dimensions: Breakdown[] = ['queries', 'pages', 'countries', 'devices', 'appearance'];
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
        return page.rows.map((row) => {
            const filterable = canFilter(page.name, row.value);
            return { ...row, filterable, address: filterable && page.name === 'pages' ? pageLabel(row.value) : null };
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
            timestamp: new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short' })
        };
    });

    protected readonly points = computed<SeriesChartPoint[]>(() =>
        (this.view.report()?.series ?? []).map(({ date, metrics }) => ({
            time: date,
            clicks: metrics?.clicks ?? null,
            impressions: metrics?.impressions ?? null
        }))
    );
    protected readonly hasDailyMetrics = computed(() => this.view.report()?.series.some((day) => day.metrics !== null));
    protected readonly previous = computed(() => (this.view.error() || this.view.loading() ? null : this.view.report()?.previous));
    protected readonly series = computed<SeriesDefinition[]>(() => {
        this.language();
        return [
            { key: 'clicks', label: this.i18n.translate('searchConsole.kpis.clicks'), color: HITKEEP_CHART_PALETTE.primary },
            { key: 'impressions', label: this.i18n.translate('searchConsole.kpis.impressions'), color: HITKEEP_CHART_PALETTE.secondary }
        ];
    });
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
        const { sort, direction } = this.view.table();
        const ascending = sort === key ? direction === 'desc' : key === 'value';
        this.view.changeTable({ sort: key, direction: ascending ? 'asc' : 'desc' });
    }
}
