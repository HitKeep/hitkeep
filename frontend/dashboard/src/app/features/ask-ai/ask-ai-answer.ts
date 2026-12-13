import { DOCUMENT, NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, inject, input, output, signal, untracked } from '@angular/core';
import type { EChartsInitOpts } from 'echarts/core';
import { NgxEchartsDirective } from 'ngx-echarts';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { ChartDesignToggle } from '@components/chart-design-toggle/chart-design-toggle';
import { ChartLegend } from '@core/charts/chart-legend';
import { buildHitkeepChartOptions, HITKEEP_CHART_PALETTE, hitkeepChartTheme, resolveChartColor, type HitkeepChartDesign, type HitkeepChartSeries } from '@core/charts/hitkeep-chart-options';
import { provideHitkeepEcharts } from '@core/charts/hitkeep-echarts.provider';
import { injectActiveLang } from '@core/i18n/active-lang';
import { browserAppUrl } from '@core/interceptors/base-path.interceptor';
import type { AskAIAction, AskAIChart, AskAIChartSeries, AskAIResponse } from '@models/analytics.types';
import { PreferencesService } from '@services/preferences.service';
import { ThemeManagerService } from '@services/theme-manager.service';
import MarkdownIt from 'markdown-it';
import { askAIToolLabelKey } from './ask-ai-session';

const markdownConverter = new MarkdownIt({ html: false, linkify: false, typographer: false });

@Component({
    selector: 'app-ask-ai-answer',
    standalone: true,
    imports: [ChartLegend, ChartDesignToggle, NgTemplateOutlet, ButtonModule, NgxEchartsDirective, TranslocoPipe],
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
        return Array.from(columns).slice(0, 12).map((key) => ({ key, label: labels.get(key) ?? this.formatColumnHeader(key) }));
    }
    private formatColumnHeader(key: string): string {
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
        return computed(() => {
            this.activeLanguage();
            this.themeManager.version();
            const series = this.chartSeries(chart, rows);
            const options = buildHitkeepChartOptions({
                ariaLabel: chart.title,
                design: design(),
                labels: rows.map((row) => this.formatCell(row[chart.x_key ?? ''])),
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
    }
    private readonly numberFormat = computed(() => new Intl.NumberFormat(this.activeLanguage()));
    private readonly dateFormat = computed(() => new Intl.DateTimeFormat(this.activeLanguage(), { dateStyle: 'medium', timeZone: 'UTC' }));

    protected formatCell(value: string | number | boolean | null | undefined): string {
        if (value === null || value === undefined || value === '') return '—';
        if (typeof value === 'number') return this.numberFormat().format(value);
        if (typeof value === 'string' && /^\d{4}-\d{2}-\d{2}$/.test(value)) {
            const date = new Date(`${value}T00:00:00Z`);
            if (!Number.isNaN(date.getTime())) return this.dateFormat().format(date);
        }
        return String(value);
    }
    // ECharts selects by display name, so repeated labels need the source
    // column to remain independently selectable in the shared legend.
    private seriesLabel(chart: AskAIChart, item: AskAIChartSeries): string {
        return chart.series?.some((other) => other.label === item.label && other.key !== item.key) ? `${item.label} (${item.key})` : item.label;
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
    /** Labels a source by its tool in the active language; unknown tools keep the server's label. */
    protected citationLabel(citation: AskAIResponse['citations'][number]): string {
        this.activeLanguage();
        const key = askAIToolLabelKey(citation.tool_call_id);
        return key ? this.transloco.translate(key) : citation.label;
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
        return template.innerHTML;
    }
}
