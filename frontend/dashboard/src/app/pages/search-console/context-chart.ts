import { ChangeDetectionStrategy, Component, computed, inject, Injectable, input, linkedSignal, output } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { defer, map, Observable, shareReplay, throwIfEmpty, timeout } from 'rxjs';
import type { ComparisonPeriod } from '@core/analytics/comparison-period';
import { HITKEEP_CHART_PALETTE, resolveChartColor } from '@core/charts/hitkeep-chart-options';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { KPI_DELTA_FORMAT, kpiDeltaClass } from '@features/analytics/components/kpi-comparison-metric';
import { ChartToggle } from '@core/charts/chart-toggle';
import { SeriesChart, SeriesDefinition } from '@features/analytics/components/series-chart';
import { PacificRange, SearchConsoleExploreService, SearchContext, SearchContextRange, WebMetrics, WebReport } from '@services/search-console-explore.service';
import { ThemeManagerService } from '@services/theme-manager.service';

type ContextDay = SearchContext['series'][number];
type ContextRequest = SearchContextRange & { site: string };
type NativeMetric = Exclude<keyof ContextDay, 'date'>;
type Metric = keyof WebMetrics | NativeMetric;
const web = ['clicks', 'impressions', 'ctr', 'average_position'] as const;
const native = ['sessions', 'ai_referrals', 'ai_requests'] as const;
const dayStart = 'T00:00:00.000Z';
const dayEnd = 'T23:59:59.999Z';
const labels = {
    clicks: 'searchConsole.kpis.clicks',
    impressions: 'searchConsole.kpis.impressions',
    ctr: 'searchConsole.kpis.ctr',
    average_position: 'searchConsole.kpis.position',
    sessions: 'searchConsole.overlay.sessions',
    ai_referrals: 'searchConsole.overlay.aiReferrals',
    ai_requests: 'searchConsole.overlay.aiRequests'
};

function sameRequest(a: ContextRequest, b: ContextRequest) {
    return a.site === b.site && a.from === b.from && a.to === b.to && a.mapping_revision === b.mapping_revision;
}

function contextDays(result: SearchContext, { mapping_revision, from, to }: SearchContextRange) {
    if (result?.mapping_revision !== mapping_revision || result.from !== from || result.to !== to || !Array.isArray(result.series)) {
        throw new Error('Unexpected Search Console context range or mapping');
    }
    const days = new Map<string, ContextDay>();
    for (const day of result.series) {
        if (!day?.date || !/^\d{4}-\d{2}-\d{2}$/.test(day.date) || day.date < from || day.date > to || days.has(day.date)) throw new Error('Unexpected context date');
        for (const key of native) {
            const value = day[key];
            if (value !== null && (!Number.isSafeInteger(value) || value < 0)) throw new Error('Invalid context count');
        }
        days.set(day.date, day);
    }
    return days;
}

// Scope this to Explore, which remounts the chart when a Search filter changes.
// Retain only the last completed range. Abandon in-flight reads on teardown.
@Injectable()
export class SearchContextSession {
    private readonly api = inject(SearchConsoleExploreService);
    private last?: { request: ContextRequest; response: Observable<Map<string, ContextDay>> };

    read(request: ContextRequest) {
        if (this.last && sameRequest(request, this.last.request)) return this.last.response;
        const { site, ...range } = request;
        const response = defer(() => this.api.context(site, range)).pipe(
            timeout(30000),
            throwIfEmpty(),
            map((result) => contextDays(result, range)),
            shareReplay({ bufferSize: 1, refCount: true })
        );
        this.last = { request, response };
        return response;
    }
}

// Keep every day on the x-axis. A zero-length, round-capped segment
// makes an isolated observation visible without joining across a gap.
function sparkline(values: (number | null)[]): string {
    const known = values.filter((value) => value !== null);
    if (!known.length) return '';
    const min = Math.min(...known);
    const span = Math.max(...known) - min;
    return values
        .map((value, index) => {
            if (value === null) return '';
            const x = values.length === 1 ? 50 : 2 + (96 * index) / (values.length - 1);
            const y = span ? 26 - (24 * (value - min)) / span : 14;
            const point = x.toFixed(2) + ',' + y.toFixed(2);
            return values[index - 1] == null ? 'M' + point + 'l0,0' : 'L' + point;
        })
        .join('');
}

@Component({
    selector: 'app-search-context-chart',
    imports: [ButtonModule, ChartToggle, SeriesChart, TranslocoPipe],
    templateUrl: './context-chart.html',
    styleUrl: './context-chart.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SearchContextChart {
    readonly report = input.required<WebReport>();
    readonly site = input.required<string>();
    readonly property = input<string>();
    readonly checkExport = input<() => Promise<boolean>>();
    readonly filtered = input(false);
    readonly stale = input(false);
    readonly zoomed = input(false);
    readonly zoomDisabled = input(false);
    readonly rangeZoom = output<PacificRange>();
    readonly zoomReset = output<void>();

    private readonly session = inject(SearchContextSession, { optional: true }) ?? new SearchContextSession();
    private readonly i18n = inject(TranslocoService);
    private readonly language = injectActiveLang();
    private readonly theme = inject(ThemeManagerService);

    // Sorting, filtering and changing the Search scope do not change site traffic.
    private readonly request = computed(
        () => {
            const { from, to, mapping_revision } = this.report();
            return { site: this.site(), from, to, mapping_revision };
        },
        { equal: sameRequest }
    );

    protected readonly context = rxResource({
        params: () => {
            const request = this.request();
            return !this.stale() && request.site && request.mapping_revision ? request : undefined;
        },
        stream: ({ params }) => this.session.read(params)
    });

    protected readonly points = computed(() => {
        const days = !this.stale() && this.context.hasValue() ? this.context.value() : null;
        const { series, scope } = this.report();
        return series.map(({ date, metrics, status }) => {
            const day = days?.get(date);
            const search = status === 'available' || status === 'empty' ? metrics : null;
            return {
                time: date,
                clicks: search?.clicks ?? null,
                impressions: search?.impressions ?? null,
                ctr: search?.ctr ?? null,
                average_position: scope === 'overall' ? (search?.average_position ?? null) : null,
                sessions: day?.sessions ?? null,
                ai_referrals: day?.ai_referrals ?? null,
                ai_requests: day?.ai_requests ?? null
            };
        });
    });

    // SeriesChart interprets date-only buckets on a UTC grid. These are Pacific
    // day labels, so never convert the brush instants to browser-local time.
    protected readonly chartPeriod = computed<ComparisonPeriod | null>(() => {
        const { from, to, series } = this.report();
        // The brush needs two buckets and cannot select the entire range.
        if (series.length < 3 || series[0].date !== from || series.at(-1)?.date !== to) return null;
        return { from: from + dayStart, to: to + dayEnd };
    });
    protected readonly canResetZoom = computed(() => this.zoomed() && !this.zoomDisabled() && !this.stale());
    protected readonly zoomEnabled = computed(() => this.canResetZoom() || (!this.zoomDisabled() && !this.stale() && !!this.chartPeriod() && !!this.series().length));

    protected zoom(period: ComparisonPeriod) {
        const bounds = this.chartPeriod();
        if (!this.zoomEnabled() || !bounds || period.from < bounds.from || period.to > bounds.to) return;
        const from = period.from.slice(0, 10);
        const to = period.to.slice(0, 10);
        if (period.from !== from + dayStart || period.to !== to + dayEnd || from >= to) return;
        const { series } = this.report();
        if (!series.some((day) => day.date === from) || !series.some((day) => day.date === to)) return;
        if (period.from !== bounds.from || period.to !== bounds.to) this.rangeZoom.emit({ from, to });
    }

    protected resetZoom() {
        if (this.canResetZoom()) this.zoomReset.emit();
    }

    protected readonly formats = computed(() => {
        const locale = localeForLanguage(this.language());
        return {
            date: new Intl.DateTimeFormat(locale, { timeZone: 'UTC', dateStyle: 'medium' }),
            count: new Intl.NumberFormat(locale),
            ctr: new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 2 }),
            average_position: new Intl.NumberFormat(locale, { maximumFractionDigits: 2 }),
            change: new Intl.NumberFormat(locale, { signDisplay: 'exceptZero', maximumFractionDigits: 2 }),
            relative: new Intl.NumberFormat(locale, KPI_DELTA_FORMAT)
        };
    });

    protected readonly colors = computed(() => {
        this.theme.version();
        return {
            clicks: HITKEEP_CHART_PALETTE.primary,
            impressions: HITKEEP_CHART_PALETTE.warning,
            ctr: resolveChartColor('#2563eb'),
            average_position: resolveChartColor('#059669'),
            sessions: HITKEEP_CHART_PALETTE.secondary,
            ai_referrals: resolveChartColor('#dc2626'),
            ai_requests: resolveChartColor('#2563eb')
        };
    });

    protected readonly previous = computed(() => {
        const { overview, previous } = this.report();
        if (this.stale() || !overview || !previous) return null;
        return { overview: previous.overview, dates: this.formats().date.formatRange(new Date(previous.from), new Date(previous.to)) };
    });

    protected readonly kpis = computed(() => {
        const report = this.report();
        const previous = this.previous();
        const formats = this.formats();
        return web
            .filter((key) => report.scope === 'overall' || key !== 'average_position')
            .map((key) => {
                const current = report.overview?.[key] ?? null;
                const prior = previous?.overview[key] ?? null;
                const format = key === 'ctr' || key === 'average_position' ? formats[key] : formats.count;
                const values = this.points().map((point) => point[key]);
                const difference = current !== null && prior !== null ? current - prior : null;
                let delta = '';
                if (difference !== null) {
                    if (key === 'ctr') delta = this.i18n.translate('comparison.percentagePoints', { value: formats.change.format(100 * difference) });
                    else if (key === 'average_position' || !prior) delta = formats.change.format(difference);
                    else delta = formats.relative.format(difference / prior);
                }
                return {
                    key,
                    label: labels[key],
                    path: sparkline(values),
                    value: current === null ? null : format.format(current),
                    prior: prior === null ? '—' : format.format(prior),
                    delta,
                    deltaClass: kpiDeltaClass(difference, key === 'average_position')
                };
            });
    });
    protected readonly hasSearch = computed(() => !!this.report().overview || this.kpis().some((metric) => metric.path));

    protected readonly totals = computed(() =>
        native.map((key) => {
            const values = this.points()
                .map((point) => point[key])
                .filter((value) => value !== null);
            return { key, label: labels[key], total: values.length ? values.reduce((sum, value) => sum + value, 0) : null, partial: values.length < this.points().length };
        })
    );
    protected readonly hasContext = computed(() => this.totals().some((metric) => metric.total !== null));
    protected readonly partial = computed(() => this.totals().some((metric) => metric.partial));

    protected date(day: string) {
        return this.formats().date.format(Date.parse(day));
    }

    private readonly selected = linkedSignal({ source: this.site, computation: (): Metric[] => ['clicks', 'sessions'] });
    protected readonly active = computed(() => {
        const available: Metric[] = [
            ...this.kpis()
                .filter((metric) => metric.path)
                .map((metric) => metric.key),
            ...this.totals()
                .filter((metric) => metric.total !== null)
                .map((metric) => metric.key)
        ];
        const selected = this.selected().filter((key) => available.includes(key));
        return selected.length ? selected : available.slice(0, 1);
    });

    protected toggle(key: Metric) {
        const selected = this.active();
        if (selected.includes(key)) {
            if (selected.length > 1) this.selected.set(selected.filter((metric) => metric !== key));
        } else if (key === 'ctr' || key === 'average_position' || this.solo()) {
            this.selected.set([key]);
        } else {
            this.selected.set([...selected, key]);
        }
    }

    protected readonly solo = computed(() => {
        const key = this.active()[0];
        return key === 'ctr' || key === 'average_position' ? key : null;
    });
    protected readonly valueFormatter = computed(() => {
        const key = this.solo();
        return key ? this.formats()[key].format : this.formats().count.format;
    });
    protected readonly series = computed<SeriesDefinition[]>(() => {
        this.language();
        return this.active().map((key) => {
            const name = this.i18n.translate(labels[key]);
            const label = native.some((metric) => metric === key) ? name + ' · ' + this.i18n.translate('searchConsole.overlay.siteWide') : name;
            return { key, label, color: this.colors()[key] };
        });
    });
}
