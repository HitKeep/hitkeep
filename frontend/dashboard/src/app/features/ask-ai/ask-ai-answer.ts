import { DOCUMENT, NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, inject, input, output, signal, untracked } from '@angular/core';
import type { EChartsInitOpts } from 'echarts/core';
import { NgxEchartsDirective } from 'ngx-echarts';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { ChartToolbar } from '@core/charts/chart-toolbar';
import { ChartLegend } from '@core/charts/chart-legend';
import { buildHitkeepChartOptions, HITKEEP_CHART_PALETTE, hitkeepChartTheme, resolveChartColor, type HitkeepChartDesign, type HitkeepChartSeries } from '@core/charts/hitkeep-chart-options';
import { provideHitkeepEcharts } from '@core/charts/hitkeep-echarts.provider';
import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { localeForLanguage } from '@core/i18n/duration-format';
import { injectActiveLang } from '@core/i18n/active-lang';
import { browserAppUrl } from '@core/interceptors/base-path.interceptor';
import type { AskAIAction, AskAIChart, AskAIChartSeries, AskAIResponse } from '@models/analytics.types';
import { PreferencesService } from '@services/preferences.service';
import { ThemeManagerService } from '@services/theme-manager.service';
import MarkdownIt from 'markdown-it';
import { askAIToolLabelKey } from './ask-ai-session';

// Verified keys determine the metric in both chart and table. A model can
// suggest a different unit even when it supplied the right numbers.
const metricLabels = new Map([
    ['pageviews', 'overview.metrics.pageviews'],
    ['visitors', 'overview.metrics.visitors'],
    ['sessions', 'dashboard.journeys.sessions'],
    ['unique_sessions', 'dashboard.kpis.uniqueSessions'],
    ['bounce_rate', 'dashboard.kpis.bounceRate'],
    ['pages_per_session', 'dashboard.kpis.pagesPerSession'],
    ['orders', 'ecommerce.chart.orders'],
    ['revenue', 'ecommerce.chart.revenue']
]);

const markdownConverter = new MarkdownIt({ html: false, linkify: false, typographer: false });

@Component({
    selector: 'app-ask-ai-answer',
    standalone: true,
    imports: [ChartLegend, ChartToolbar, NgTemplateOutlet, ButtonModule, NgxEchartsDirective, TranslocoPipe],
    providers: [provideHitkeepEcharts()],
    templateUrl: './ask-ai-answer.html',
    styleUrl: './ask-ai-answer.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AskAIAnswer {
    private readonly document = inject(DOCUMENT);
    private readonly transloco = inject(TranslocoService);
    private readonly activeLanguage = injectActiveLang();
    private readonly prefs = inject(PreferencesService);
    private readonly themeManager = inject(ThemeManagerService);

    readonly answer = input<AskAIResponse | null>(null);
    readonly partialMarkdown = input('');
    readonly loading = input(false);
    readonly runningActionKey = input('');
    readonly actionRequested = output<AskAIAction>();
    protected readonly chartInitOptions: EChartsInitOpts = { renderer: 'canvas' };
    protected readonly hitkeepIconUrl = computed(() => browserAppUrl(this.document, '/favicon.svg'));
    protected readonly renderedMarkdown = computed(() => this.renderMarkdown(this.answer()?.answer_markdown ?? this.partialMarkdown(), this.answer()?.citations ?? []));

    protected actionIcon(action: AskAIAction): string {
        return action.type === 'download_export' ? 'pi pi-download' : 'pi pi-arrow-right';
    }
    protected isActionRunning(action: AskAIAction): boolean {
        return this.runningActionKey() === `${action.type}:${action.target}:${action.label}`;
    }
    protected isTable(chart: AskAIChart): boolean {
        return chart.type === 'table';
    }
    protected readonly tableColumns = computed(() => new Map((this.answer()?.charts ?? []).map((chart) => [chart, this.columnsFor(chart)] as const)));

    private columnsFor(chart: AskAIChart) {
        const columns = new Set<string>();
        const labels = new Map<string, string>();
        if (!this.isTable(chart)) {
            if (chart.x_key) columns.add(chart.x_key);
            for (const item of chart.series ?? []) {
                columns.add(item.key);
                labels.set(item.key, this.seriesLabel(chart, item));
            }
        }
        for (const row of chart.rows ?? []) for (const key of Object.keys(row)) columns.add(key);
        return Array.from(columns)
            .slice(0, 12)
            .map((key) => ({ key, label: labels.get(key) ?? this.formatColumnHeader(key) }));
    }
    private formatColumnHeader(key: string): string {
        const translation = metricLabels.get(key);
        if (translation) {
            this.activeLanguage();
            return this.transloco.translate(translation);
        }
        const value = key.trim();
        if (!value) return '—';
        return value
            .replace(/[_-]+/g, ' ')
            .replace(/([a-z0-9])([A-Z])/g, '$1 $2')
            .replace(/\s+/g, ' ')
            .replace(/\b\w/g, (letter) => letter.toUpperCase());
    }
    // An answer may mix categorical bars and time series, even under the same
    // title. Each plot starts in its supplied style and owns its controls.
    private readonly plots = computed(() => (this.answer()?.charts ?? []).flatMap((chart) => (chart.type === 'table' ? [] : [this.createPlot(chart, chart.type)])));
    protected readonly chartOptionCache = computed(() => {
        const plots = this.plots().map((read) => read());
        return new Map(plots.map((plot) => [plot.chart, plot] as const));
    });

    private createPlot(chart: AskAIChart, initialDesign: HitkeepChartDesign) {
        const design = signal(initialDesign);
        const hidden = signal<ReadonlySet<string>>(new Set());
        const rows = chart.rows ?? [];
        const frame = computed(() => {
            this.activeLanguage();
            this.themeManager.version();
            const series = this.chartSeries(chart, rows);
            const options = buildHitkeepChartOptions({
                ariaLabel: chart.title,
                design: design(),
                labels: rows.map((row) => this.formatCell(row[chart.x_key ?? ''], chart.x_key)),
                locale: this.transloco.getActiveLang(),
                series,
                theme: hitkeepChartTheme(this.prefs.isDarkMode()),
                yAxisTicks: 5
            });
            // ECharts owns the live toggle. Restore it on a fresh frame without
            // resetting the plot on every legend click.
            const excluded = untracked(hidden);
            const selected = Object.fromEntries(series.map(({ id, label }) => [label, !excluded.has(id)]));
            return { chart, design, hidden, series, options: { ...options, legend: { ...options.legend, selected } } };
        });
        // A new options object before chartInit starts another ngx-echarts initialization.
        // Keep the first frame stable without tying plot controls to design or locale changes.
        const initialOptions = untracked(frame).options;
        return computed(() => ({ ...frame(), initialOptions }));
    }
    private readonly numberFormat = computed(() => new Intl.NumberFormat(this.activeLanguage()));
    private readonly dateFormat = computed(() => new Intl.DateTimeFormat(this.activeLanguage(), { dateStyle: 'medium', timeZone: 'UTC' }));

    protected formatCell(value: string | number | boolean | null | undefined, key?: string): string {
        if (value === null || value === undefined || value === '') return '—';
        if (typeof value === 'number') return this.numberFormat().format(value);
        if ((key === 'date' || key === 'day' || key === 'time') && typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value)) {
            const date = new Date(`${value}T00:00:00Z`);
            if (!Number.isNaN(date.getTime()) && date.toISOString().slice(0, 10) === value) return this.dateFormat().format(date);
        }
        return String(value);
    }
    // ECharts selects by display name, so repeated labels need the source
    // column to remain independently selectable in the shared legend.
    private seriesLabel(chart: AskAIChart, item: AskAIChartSeries): string {
        const label = this.formatColumnHeader(item.key);
        return chart.series?.some((other) => other.key !== item.key && this.formatColumnHeader(other.key) === label) ? `${label} (${item.key})` : label;
    }

    private chartSeries(chart: AskAIChart, rows: AskAIChart['rows']): HitkeepChartSeries[] {
        const palette = [HITKEEP_CHART_PALETTE.primary, HITKEEP_CHART_PALETTE.secondary, HITKEEP_CHART_PALETTE.warning, resolveChartColor('#dc2626'), resolveChartColor('#2563eb')];
        return (chart.series ?? []).map((item, index) => {
            const color = palette[index % palette.length];
            return { id: item.key, label: this.seriesLabel(chart, item), data: rows.map((row) => this.numericCell(row[item.key])), color };
        });
    }
    private numericCell(value: string | number | boolean | null | undefined): number | null {
        if (typeof value !== 'number' && !(typeof value === 'string' && value.trim())) return null;
        const numberValue = Number(value);
        return Number.isFinite(numberValue) ? numberValue : null;
    }
    protected readonly readLabels = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        const result = this.answer();
        const labels = new Map<string, string>();
        if (!result) return labels;
        const period = (from?: string, to?: string) => {
            if (!from || !to || !(Date.parse(from) <= Date.parse(to))) return '';
            if (from.length === 10 && to.length === 10) return new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeZone: 'UTC' }).formatRange(new Date(from), new Date(to));
            return formatCompactComparisonPeriod({ from, to }, locale, 'UTC') + ' UTC';
        };
        for (const read of [...result.citations, ...(result.failed_reads ?? [])]) {
            const key = askAIToolLabelKey(read.tool_name ?? read.tool_call_id);
            const name = key ? this.transloco.translate(key) : read.label;
            const current = period(read.from, read.to);
            const previous = period(read.compare_from, read.compare_to);
            const dates = previous ? `${current} ${this.transloco.translate('comparison.vsLabel')} ${previous}` : current;
            labels.set(read.tool_call_id, dates ? `${name} · ${dates}` : name);
        }
        // Distinct reads can share the same report and dates. Link them by position in Sources.
        const sources = result.citations.map((read) => labels.get(read.tool_call_id)!);
        sources.forEach((label, index) => {
            if (sources.indexOf(label) !== sources.lastIndexOf(label)) {
                labels.set(result.citations[index].tool_call_id, `[${this.numberFormat().format(index + 1)}] ${label}`);
            }
        });
        return labels;
    });

    protected chartSource(id?: string): string | undefined {
        return id && this.answer()?.citations.some((read) => read.tool_call_id === id) ? this.readLabels().get(id) : undefined;
    }

    private renderMarkdown(markdown: string, citations: AskAIResponse['citations']): string {
        if (!markdown.trim()) return '';
        const template = this.document.createElement('template');
        template.innerHTML = markdownConverter.render(markdown);
        for (const image of Array.from(template.content.querySelectorAll('img'))) {
            image.replaceWith(this.document.createTextNode(image.getAttribute('alt') ?? ''));
        }
        for (const link of Array.from(template.content.querySelectorAll('a'))) {
            const href = link.getAttribute('href');
            if (!href || !/^https?:\/\//i.test(href)) {
                link.replaceWith(...Array.from(link.childNodes));
                continue;
            }
            try {
                const url = new URL(href);
                if (url.protocol !== 'http:' && url.protocol !== 'https:') throw new Error('Unsafe link');
                link.setAttribute('href', url.href);
                link.setAttribute('target', '_blank');
                link.setAttribute('rel', 'noopener noreferrer nofollow');
            } catch {
                link.replaceWith(...Array.from(link.childNodes));
            }
        }
        const citedCalls = new Set(citations.map((citation) => citation.tool_call_id));
        const textWalker = this.document.createTreeWalker(template.content, 4);
        const textNodes: Node[] = [];
        while (textWalker.nextNode()) textNodes.push(textWalker.currentNode);
        for (const node of textNodes) {
            if (node.parentElement?.closest('code, pre')) continue;
            node.textContent = (node.textContent ?? '').replace(/[ \t]*\[Source:\s*([^\]\n]+)\]/gi, (marker, id: string) => (citedCalls.has(id.trim()) ? '' : marker));
        }
        for (const paragraph of Array.from(template.content.querySelectorAll('p'))) {
            if (!paragraph.textContent?.trim()) paragraph.remove();
        }
        return template.content.textContent?.trim() ? template.innerHTML : '';
    }
}
