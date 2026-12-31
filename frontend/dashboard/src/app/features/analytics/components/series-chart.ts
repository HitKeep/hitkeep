import { ReportExport, type FullReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportCell, type ReportFileFormat } from '@core/export/report-file';
import { BreakpointObserver } from '@angular/cdk/layout';
import { ChartLegend } from '@core/charts/chart-legend';
import { ChangeDetectionStrategy, Component, DOCUMENT, ElementRef, DestroyRef, afterRenderEffect, computed, input, inject, linkedSignal, output, signal, untracked } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
import { NgxEchartsDirective } from 'ngx-echarts';
import type { ECharts, EChartsCoreOption, EChartsInitOpts } from 'echarts/core';
import { ChartToolbar } from '@core/charts/chart-toolbar';
import { formatCompactComparisonPeriod, formatComparisonPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { bindAnnotationInteractions, type AnnotationMarkerKind } from '@core/charts/annotation-interactions';
import { annotationMarkers } from '@core/charts/annotation-markers';
import { buildHitkeepChartMergeOptions, buildHitkeepChartOptions, chartZoomBrush, hitkeepChartTheme, resolveChartColor, type HitkeepChartAnnotations, type HitkeepChartDesign, type HitkeepChartSeries } from '@core/charts/hitkeep-chart-options';
import { provideHitkeepEcharts } from '@core/charts/hitkeep-echarts.provider';
import { AnnotationStrip } from '@features/annotations/annotation-strip';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { ChartDesignPreferencesService } from '@services/chart-design-preferences.service';
import { PreferencesService } from '@services/preferences.service';
import { ThemeManagerService } from '@services/theme-manager.service';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
import { ReportSubjectService, injectSkeletonGate } from '@services/report-subject.service';
import { localeForLanguage } from '@core/i18n/duration-format';

export type SeriesChartPoint = Record<string, number | string | null> & { time: string };

export interface SeriesDefinition {
    key: string;
    label: string;
    color: string;
    design?: HitkeepChartDesign;
    dashed?: boolean;
    smooth?: boolean;
    /** Set false for derived series (e.g. trend lines) that must not get a comparison twin. */
    includeInComparison?: boolean;
}

interface PointTooltipParam {
    dataIndex: number;
    seriesId: string;
}

interface InspectedPeriod {
    title: string;
    previous: boolean;
    rows: { label: string; value: string; color: string; trend: boolean }[];
}

@Component({
    selector: 'app-series-chart',
    changeDetection: ChangeDetectionStrategy.OnPush,
    imports: [ReportExport, ChartLegend, AnnotationStrip, ChartToolbar, NgxEchartsDirective, TranslocoPipe],
    providers: [provideHitkeepEcharts()],
    host: { '(document:keydown.escape)': 'clearBrush()' },
    styles: [
        `
            :host ::ng-deep .zoom-dragging .hk-echarts-tooltip {
                display: none !important;
            }
            :host ::ng-deep .zoom-plot canvas {
                cursor: crosshair !important;
            }
            .chart-key-help {
                display: flex;
                flex-wrap: wrap;
                gap: 0.25rem 0.75rem;
                padding: 0.5rem 0.75rem;
                color: var(--p-text-color);
                background: var(--p-content-hover-background);
                border-radius: var(--p-border-radius-md);
                font-size: 0.8125rem;
            }
            .zoom-preview {
                position: absolute;
                top: 0.25rem;
                inset-inline-start: 0;
                pointer-events: none;
                transform: translateX(clamp(0.25rem, calc(var(--preview-center) - 50%), calc(var(--chart-width) - 100% - 0.25rem)));
            }
        `
    ],
    template: `
        @let inspectable = hasData() && !showSkeleton();
        @if (inspectable) {
            <app-chart-legend [baseline]="explicitComparison()" [showControls]="showLegend()" [series]="renderedSeries()" [instance]="chartInstance()" [hidden]="hiddenSeries()" />
        }
        <div
            class="h-64 sm:h-72 min-w-0 w-full relative rounded focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-current"
            [attr.aria-busy]="isLoading()"
            [attr.role]="inspectable ? 'application' : 'group'"
            [attr.tabindex]="inspectable ? 0 : null"
            [attr.aria-label]="accessibilityLabel()"
            [attr.aria-description]="inspectable ? ('comparison.inspectChartHint' | transloco) + (zoomReady() ? ' ' + ('chartZoom.keyboard' | transloco) : '') + (canZoom() ? ' ' + ('chartZoom.hint' | transloco) : '') : null"
            [attr.aria-keyshortcuts]="inspectable ? (zoomReady() ? 'ArrowLeft ArrowRight Home End Escape Shift+ArrowLeft Shift+ArrowRight Enter' : 'ArrowLeft ArrowRight Home End Escape') : null"
            (pointerdown)="pointerFocusing = true; closeInspection()"
            (pointerup)="pointerFocusing = false"
            (pointercancel)="pointerFocusing = false"
            (focus)="!pointerFocusing && inspectionIndex.set(0)"
            (keydown)="inspectable ? onInspectionKey($event) : null"
            (blur)="closeInspection()"
        >
            @if (showSkeleton()) {
                <div class="flex items-center justify-center h-full" aria-live="polite">
                    <i class="pi pi-spin pi-spinner text-4xl text-[var(--p-primary-color)]" aria-hidden="true"></i>
                    <span class="sr-only">{{ 'common.loading' | transloco }}</span>
                </div>
            } @else if (hasData()) {
                <div echarts aria-hidden="true" class="h-full w-full" [options]="renderedFrame()" [initOpts]="chartInitOptions" [autoResize]="true" (chartInit)="onChartInit($event)"></div>
                @if (preview(); as selection) {
                    <span
                        class="zoom-preview z-2 max-w-[calc(100%-0.5rem)] truncate rounded-full border border-[var(--p-content-border-color)] bg-[var(--p-content-background)] px-2.5 py-1 text-xs font-medium tabular-nums text-[var(--p-text-color)] shadow-sm"
                        data-testid="chart-zoom-preview"
                        [style.--preview-center]="selection.center + 'px'"
                        [style.--chart-width]="selection.width + 'px'"
                        >{{ selection.label }}</span
                    >
                }
            } @else {
                <div class="absolute inset-0 flex flex-col items-center justify-center text-[var(--p-text-muted-color)] bg-[var(--p-surface-ground)]/50 rounded-lg border-2 border-dashed border-[var(--p-content-border-color)] p-6 text-center">
                    <h3 class="font-semibold text-[var(--p-text-color)] text-lg mb-1">{{ emptyTitle() || ('common.empty.noDataTitle' | transloco) }}</h3>
                    <p class="text-sm max-w-xs">{{ emptyDescription() || ('common.empty.noDataDescription' | transloco) }}</p>
                    <div class="mt-4 empty:hidden">
                        <ng-content select="[chart-empty-actions]" />
                    </div>
                </div>
            }
        </div>
        @if (inspectable) {
            <span class="sr-only" role="status">{{ inspectionAnnouncement() }}</span>
            @if (inspectionIndex() !== null) {
                <div class="chart-key-help" aria-hidden="true">
                    @if (keyboardLabel(); as dates) {
                        <strong>{{ dates }}</strong>
                        <span>{{ 'chartZoom.apply' | transloco }}</span>
                    } @else {
                        <span>{{ 'comparison.inspectChartHint' | transloco }}</span>
                        @if (zoomReady()) {
                            <span>{{ 'chartZoom.keyboard' | transloco }}</span>
                        }
                    }
                </div>
            }
            <app-chart-toolbar #tools [design]="effectiveDesign()" [showDesign]="showDesignSelector()" (designChange)="setSelectedDesign($event)" [expanded]="readerIndex() !== null" (expandedChange)="toggleReader()">
                @if (zoomEnabled() && (localZoom() ? canResetZoom() : reportRange.preZoom())) {
                    <button type="button" class="hk-chart-action" (click)="localZoom() ? zoomReset.emit() : reportRange.resetZoom()">
                        <i class="pi pi-undo" aria-hidden="true"></i>
                        {{ 'chartZoom.reset' | transloco }}
                    </button>
                }
                @if (exportable()) {
                    <app-report-export [label]="'common.reportExport.series' | transloco" [disabled]="isLoading()" [count]="data().length + comparisonData().length" [full]="fullExport()" [checkExport]="checkExport()" (local)="exportSeries($event)" />
                }
                @if (notes.canWrite()) {
                    <span class="chart-note-button">
                        <button type="button" class="hk-chart-action" (click)="addNote()">
                            <i class="pi pi-bookmark" aria-hidden="true"></i>
                            {{ 'annotations.add' | transloco }}
                        </button>
                    </span>
                }
            </app-chart-toolbar>
            @if (reader(); as page) {
                <div class="hk-chart-reader" tabindex="-1" (keydown.escape)="tools.close($event)">
                    <div class="flex items-center justify-between gap-2">
                        <button
                            type="button"
                            class="size-11 shrink-0 rounded hover:bg-emphasis aria-disabled:opacity-40"
                            [attr.aria-label]="'common.previous' | transloco"
                            [attr.aria-disabled]="page.index === 0"
                            (click)="readerIndex.set(Math.max(0, page.index - 1))"
                        >
                            <i class="pi pi-chevron-left" aria-hidden="true"></i>
                        </button>
                        @if (page.last > 0) {
                            <input
                                #cursor
                                type="range"
                                class="min-w-0 flex-1 h-11 cursor-pointer"
                                min="0"
                                [max]="page.last"
                                [value]="page.index"
                                [attr.aria-label]="'common.chartDesign.values' | transloco"
                                [attr.aria-valuetext]="page.date + ' · ' + page.position"
                                (input)="readerIndex.set(cursor.valueAsNumber)"
                            />
                        }
                        <span class="text-muted-color text-xs whitespace-nowrap">{{ page.position }}</span>
                        <button
                            type="button"
                            class="size-11 shrink-0 rounded hover:bg-emphasis aria-disabled:opacity-40"
                            [attr.aria-label]="'common.next' | transloco"
                            [attr.aria-disabled]="page.index === page.last"
                            (click)="readerIndex.set(Math.min(page.last, page.index + 1))"
                        >
                            <i class="pi pi-chevron-right" aria-hidden="true"></i>
                        </button>
                    </div>
                    <div role="status" aria-atomic="true" class="hk-chart-periods">
                        @for (period of page.periods; track $index) {
                            <div>
                                <strong class="hk-chart-period">{{ period.title }}</strong>
                                <dl class="m-0">
                                    @for (row of period.rows; track $index) {
                                        <div class="hk-chart-row">
                                            <dt>
                                                <span aria-hidden="true" class="hk-series-sample" [style.--series]="row.color" [class.previous]="period.previous" [class.trend]="row.trend"></span>
                                                {{ row.label }}
                                            </dt>
                                            <dd class="m-0 font-medium">{{ row.value }}</dd>
                                        </div>
                                    }
                                </dl>
                            </div>
                        } @empty {
                            <span>{{ page.date }} · {{ 'comparison.pointUnavailable' | transloco }}</span>
                        }
                    </div>
                </div>
            }
            @if (hasComparableSeries() && comparisonData().length && !pairedComparison().length) {
                <p class="mt-1 text-sm text-muted-color" role="status">{{ 'comparison.gridMismatch' | transloco }}</p>
            }
            <app-annotation-strip [annotations]="markers().visible" [granularity]="granularity()" (selected)="notes.openExisting($event, granularity())" />
        }
    `
})
export class SeriesChart {
    data = input.required<SeriesChartPoint[]>();
    series = input.required<SeriesDefinition[]>();
    explicitComparison = input(false);
    comparisonData = input<SeriesChartPoint[]>([]);
    isLoading = input<boolean>(false);
    minInterval = input(1);
    showZeroValues = input(false);
    valueFormatter = input<(value: number) => string>();
    isShortRange = input<boolean>(false);
    emptyTitle = input<string>('');
    emptyDescription = input<string>('');
    showLegend = input(true);
    zoomEnabled = input(false);
    // Search Console owns a Pacific-day calendar independent of the dashboard window.
    localZoom = input(false);
    canResetZoom = input(false);
    zoomReset = output<void>();
    rangeZoom = output<ComparisonPeriod>();
    currentPeriod = input<ComparisonPeriod | null>(null);
    previousPeriod = input<ComparisonPeriod | null>(null);
    design = input<HitkeepChartDesign>('area');
    showDesignSelector = input<boolean>(true);
    ariaLabelKey = input<string>('common.seriesChartAria');
    ariaMetric = input<string>('');

    readonly exportable = input(true);
    readonly checkExport = input<() => Promise<boolean>>();
    readonly fullExport = input<FullReportExport>();
    readonly exportContext = input<Record<string, ReportCell>>({});
    readonly exportFields = input<readonly string[]>([]);

    protected exportSeries(format: ReportFileFormat): void {
        if (!this.exportable() || this.isLoading()) return;
        const context = this.exportContext();
        const fields = this.exportFields();
        const columns = this.series();
        const periodRows = (period: string, range: ComparisonPeriod | null, points: SeriesChartPoint[]) =>
            points.map((point) => [...Object.values(context), period, range?.from, range?.to, point.time, ...columns.map(({ key }) => point[key]), ...fields.map((key) => point[key])]);
        // Use each period's original timestamps, including any unpaired buckets.
        downloadReport(this.ariaLabelKey().replaceAll('.', '-'), format, [
            [...Object.keys(context), 'period', 'from', 'to', 'time', ...columns.map(({ label }) => label), ...fields],
            ...periodRows('current', this.currentPeriod(), this.data()),
            ...periodRows('comparison', this.previousPeriod(), this.comparisonData())
        ]);
    }

    protected readonly chartInitOptions: EChartsInitOpts = { renderer: 'canvas' };
    protected readonly chartInstance = linkedSignal({ source: () => this.hasData() && !this.showSkeleton(), computation: (): ECharts | null => null });
    private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
    private readonly document = inject(DOCUMENT);
    protected pointerFocusing = false;
    protected readonly inspectionIndex = signal<number | null>(null);
    private readonly selection = signal<ReadonlyMap<string, boolean>>(new Map());
    private readonly hiddenSeries = computed(() => {
        const choice = this.selection();
        const current = this.hasCurrentData();
        const lines = this.renderedSeries();
        const hidden = new Set(lines.filter((item) => !(choice.get(item.id) ?? this.defaultVisible(item, current)) || !item.data.some((value) => value !== null)).map((item) => item.id));
        // A metric or comparison that was the only visible line can disappear on refresh.
        if (hidden.size === lines.length) {
            const available = lines.find((line) => !line.dashed && line.data.some((value) => value !== null)) ?? lines.find((line) => line.data.some((value) => value !== null));
            if (available) hidden.delete(available.id);
        }
        return hidden;
    });
    private prefs = inject(PreferencesService);
    private themeManager = inject(ThemeManagerService);
    private designPrefs = inject(ChartDesignPreferencesService);
    private localeService = inject(TranslocoLocaleService);
    private transloco = inject(TranslocoService);
    private activeLanguage = toSignal(this.transloco.langChanges$, { initialValue: this.transloco.getActiveLang() });
    protected readonly notes = inject(SiteAnnotationsService);
    private unbindNotes: (() => void) | null = null;

    protected readonly effectiveDesign = computed(() => this.designPrefs.design() ?? this.design());
    protected readonly granularity = computed(() => (this.isShortRange() ? 'hour' : 'day'));
    protected readonly markers = computed(() => annotationMarkers(this.data() || [], this.notes.annotations()));

    private readonly chartAnnotations = computed((): HitkeepChartAnnotations => {
        this.activeLanguage();
        const { lines, areas } = this.markers();
        return {
            lines: lines.map(({ index, annotations }) => ({
                index,
                label: annotations.length > 1 ? this.transloco.translate('annotations.chart.grouped', { count: annotations.length, body: annotations[0].body }) : annotations[0].body
            })),
            areas: areas.map(({ start, end, annotation }) => ({ start, end, label: annotation.body }))
        };
    });

    private readonly comparisonLabelKey = computed(() => (this.explicitComparison() ? 'comparison.baseline' : 'comparison.previousPeriod'));
    protected readonly pairedComparison = computed(() => {
        const current = this.data();
        const previous = this.comparisonData();
        if (!current.length || !previous.length) return [];

        const currentTimes = current.map((point) => Date.parse(point.time));
        const previousTimes = previous.map((point) => Date.parse(point.time));
        const offset = currentTimes[0] - previousTimes[0];
        if (!Number.isFinite(offset)) return [];

        if (current.length === previous.length && currentTimes.every((time, i) => time - previousTimes[i] === offset && (i === 0 || time > currentTimes[i - 1]))) return previous;
        if (isMonthlyGrid(currentTimes) && isMonthlyGrid(previousTimes)) return previous;

        const step = currentTimes[1] - currentTimes[0] || previousTimes[1] - previousTimes[0];
        // Explicit custom comparisons use the report's shared bucket size even when one period is a single bucket.
        if (Math.min(current.length, previous.length) === 1 && !this.explicitComparison()) return [];
        if (!(step > 0) || ![currentTimes, previousTimes].every((times) => times.every((time, i) => i === 0 || time - times[i - 1] === step))) return [];

        // A DST gap or fold can change the count between matching local clock boundaries.
        const localTime = (time: number) => time - new Date(time).getTimezoneOffset() * 60_000;
        const calendarOffset = localTime(currentTimes[0]) - localTime(previousTimes[0]);
        if (step < 86_400_000 && calendarOffset % 86_400_000 === 0 && localTime(currentTimes.at(-1)!) - localTime(previousTimes.at(-1)!) === calendarOffset) {
            const byClock = new Map(previous.map((point, i) => [localTime(previousTimes[i]) + calendarOffset, point] as const).reverse());
            return current.map(({ time }, i) => {
                const clock = localTime(currentTimes[i]);
                const point = byClock.get(clock);
                byClock.delete(clock);
                return point ?? { time };
            });
        }
        return previous;
    });

    private readonly axisPoints = computed(() => {
        const current = this.data(),
            previous = this.pairedComparison();
        return previous.length > current.length ? [...current, ...previous.slice(current.length)] : current;
    });

    protected readonly hasComparableSeries = computed(() => this.series().some((series) => series.includeInComparison !== false));
    protected readonly hasPairedComparison = computed(() => this.pairedComparison().length > 0 && this.hasComparableSeries());

    private readonly hasCurrentData = computed(() => this.containsData(this.data(), this.series()));
    protected readonly hasData = computed(
        () =>
            this.hasCurrentData() ||
            this.containsData(
                this.pairedComparison(),
                this.series().filter((item) => item.includeInComparison !== false)
            )
    );

    private containsData(points: SeriesChartPoint[], series: SeriesDefinition[]): boolean {
        const includeZero = this.showZeroValues();
        return points.some((point) =>
            series.some(({ key }) => {
                const value = pointValue(point[key]);
                return value !== null && (includeZero || value !== 0);
            })
        );
    }

    protected readonly showSkeleton = injectSkeletonGate(this.isLoading, this.hasData);

    protected accessibilityLabel = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        const count = this.axisPoints().length;
        const descriptions = [this.transloco.translate(this.ariaLabelKey(), { count, metric: this.ariaMetric() })];
        const current = this.currentPeriod();
        const previous = this.previousPeriod();
        if (current) descriptions.push(`${this.transloco.translate('comparison.currentPeriod')}, ${this.localZoom() ? formatCompactComparisonPeriod(current, locale, 'UTC') : formatComparisonPeriod(current, locale)}.`);
        if (previous && this.hasPairedComparison() && this.hasData()) {
            descriptions.push(`${this.transloco.translate(this.comparisonLabelKey())}, ${formatComparisonPeriod(previous, locale)}.`);
        } else if (this.hasComparableSeries() && this.comparisonData().length && !this.pairedComparison().length) {
            descriptions.push(this.transloco.translate('comparison.gridMismatch'));
        }
        const notes = this.markers().visible.length;
        if (notes > 0) descriptions.push(this.transloco.translate('annotations.chart.aria', { count: notes }));
        return descriptions.join(' ');
    });

    protected chartFrameOptions = computed((): EChartsCoreOption => {
        this.activeLanguage();
        this.themeManager.version();
        const series = this.chartSeries([], [], this.hasPairedComparison());
        const frame = buildHitkeepChartOptions({
            ariaLabel: this.transloco.translate(this.ariaLabelKey(), { count: 0, metric: this.ariaMetric() }),
            design: this.effectiveDesign(),
            labels: [],
            locale: this.transloco.getActiveLang(),
            series,
            valueFormatter: this.valueFormatter(),
            minInterval: this.minInterval(),
            theme: hitkeepChartTheme(this.prefs.isDarkMode())
        });
        const hidden = untracked(this.hiddenSeries);
        return {
            ...frame,
            legend: { ...frame.legend, selected: Object.fromEntries(series.map((item) => [item.label, !hidden.has(item.id)])) },
            tooltip: { ...frame.tooltip, formatter: this.formatPointTooltip, triggerOn: 'mousemove|click' }
        };
    });

    // Changing options before chartInit starts a second, uncancellable ngx-echarts
    // initialization. Keep the first frame stable, then pick up the latest options.
    protected readonly renderedFrame = computed(() => (this.chartInstance() ? this.chartFrameOptions() : untracked(this.chartFrameOptions)));

    protected chartMergeOptions = computed((): EChartsCoreOption => {
        this.activeLanguage();
        this.themeManager.version();
        const raw = this.data() || [];
        const bucketLabel = this.bucketLabelFormatter(raw);
        const start = this.currentPeriod()?.from;
        const clippedStart = start && raw.length && Date.parse(start) > Date.parse(raw[0].time) ? start : null;
        const labels = this.axisPoints().map((point, index) => {
            const label = bucketLabel.format(new Date(index === 0 && clippedStart ? clippedStart : point.time));
            return index < raw.length ? label : this.transloco.translate('comparison.vsLabel') + ' ' + label;
        });
        const repeatedFirstDay = clippedStart && !this.isShortRange() && labels[0] === labels[1];
        return buildHitkeepChartMergeOptions({
            ariaLabel: this.accessibilityLabel(),
            design: this.effectiveDesign(),
            labels,
            axisLabelFormatter: (label, index) => (repeatedFirstDay && index === 1 ? '' : label),
            locale: this.transloco.getActiveLang(),
            series: this.annotatedSeries(),
            theme: hitkeepChartTheme(this.prefs.isDarkMode())
        });
    });

    private readonly finePointer = toSignal(inject(BreakpointObserver).observe('(hover: hover) and (pointer: fine)'), { requireSync: true });
    protected readonly zoomReady = computed(() => this.zoomEnabled() && !this.isLoading() && !!this.currentPeriod() && this.hasCurrentData() && this.data().length > 2);
    protected readonly canZoom = computed(() => this.zoomReady() && this.finePointer().matches);
    private readonly anchor = linkedSignal({ source: () => [this.data(), this.currentPeriod(), this.zoomReady()], computation: (): number | null => null });
    private readonly keyboardRange = computed(() => {
        const first = this.anchor();
        const last = this.activeInspectionIndex();
        const period = this.currentPeriod();
        if (first === null || last === null || !this.zoomReady() || !period || last >= this.data().length) return null;
        return chartIntervalRange(this.data(), period, first, last);
    });
    protected readonly keyboardLabel = computed(() => {
        const range = this.keyboardRange();
        if (!range) return '';
        this.activeLanguage();
        return formatCompactComparisonPeriod(range, this.localeService.getLocale(), bucketTimeZone(this.data()));
    });
    private readonly subject = inject(ReportSubjectService);
    protected readonly reportRange = inject(ReportRangePreferencesService);
    protected readonly preview = signal<{ center: number; width: number; label: string } | null>(null);
    private armedChart: ECharts | null = null;

    protected clearBrush(): void {
        const chart = this.armedChart;
        this.armedChart = null;
        this.preview.set(null);
        if (!chart || chart.isDisposed()) return;
        chart.getDom().classList.remove('zoom-dragging');
        chart.dispatchAction({ type: 'takeGlobalCursor', key: 'brush', brushOption: { brushType: false } });
        // A live cover belongs to the controller until mouseup, even after clearing its areas.
        chart.setOption({ brush: [], tooltip: { show: true } }, { replaceMerge: ['brush'] });
    }

    constructor() {
        this.notes.load();
        afterRenderEffect((onCleanup) => {
            const chart = this.chartInstance();
            if (!chart || chart.isDisposed() || !this.canZoom()) return;
            const data = this.data();
            const period = this.currentPeriod()!;
            const timeZone = bucketTimeZone(data);
            this.subject.subject();
            this.chartFrameOptions();
            const brush = chartZoomBrush(this.prefs.isDarkMode());
            const dom = chart.getDom();
            const inPlot = (event: PointerEvent) => {
                const rect = dom.getBoundingClientRect();
                return chart.containPixel({ gridIndex: 0 }, [event.clientX - rect.left, event.clientY - rect.top]);
            };
            const hover = (event: PointerEvent) => dom.classList.toggle('zoom-plot', event.pointerType !== 'touch' && inPlot(event));
            const leave = () => dom.classList.remove('zoom-plot');
            // Arm before zrender receives a mouse press. Touch on a hybrid still scrolls the page.
            const start = (event: PointerEvent) => {
                if (event.pointerType === 'touch' || !event.isPrimary || event.button !== 0) {
                    this.clearBrush();
                    return;
                }
                if (this.armedChart === chart || !inPlot(event)) return;
                this.armedChart = chart;
                dom.classList.add('zoom-dragging');
                chart.dispatchAction({ type: 'hideTip' });
                chart.setOption({ brush, tooltip: { show: false } });
                chart.dispatchAction({ type: 'takeGlobalCursor', key: 'brush', brushOption: { brushType: 'lineX', brushMode: 'single', transformable: false } });
            };
            const cancel = () => this.clearBrush();
            const areaOf = (event: unknown) => (event as { areas?: { range: number[]; coordRange: number[] }[] }).areas?.[0];
            const update = (event: unknown) => {
                if (this.armedChart !== chart) return;
                const area = areaOf(event);
                const range = area && snapChartRange(data, period, area.coordRange, area.range);
                this.preview.set(
                    range && area
                        ? {
                              center: (area.range[0] + area.range[1]) / 2,
                              width: dom.clientWidth,
                              label: formatCompactComparisonPeriod(range, this.localeService.getLocale(), timeZone)
                          }
                        : null
                );
            };
            const finish = (event: unknown) => {
                if (this.armedChart !== chart || !this.canZoom()) return;
                const area = areaOf(event);
                const range = area && snapChartRange(data, period, area.coordRange, area.range);
                cancel();
                if (range) this.rangeZoom.emit(range);
            };
            const release = (event: PointerEvent) => {
                if (this.armedChart === chart && !inPlot(event)) cancel();
            };
            dom.addEventListener('pointerdown', start, true);
            dom.addEventListener('pointermove', hover);
            dom.addEventListener('pointerleave', leave);
            dom.addEventListener('pointercancel', cancel, true);
            this.document.addEventListener('pointerup', release, true);
            // zrender commits the brush on mouseup. A plain click may emit no brush event.
            this.document.addEventListener('mouseup', cancel);
            this.document.defaultView?.addEventListener('blur', cancel);
            chart.on('brush', update);
            chart.on('brushEnd', finish);
            onCleanup(() => {
                dom.removeEventListener('pointerdown', start, true);
                dom.removeEventListener('pointermove', hover);
                dom.removeEventListener('pointerleave', leave);
                dom.removeEventListener('pointercancel', cancel, true);
                this.document.removeEventListener('pointerup', release, true);
                this.document.removeEventListener('mouseup', cancel);
                this.document.defaultView?.removeEventListener('blur', cancel);
                if (!chart.isDisposed()) {
                    chart.off('brush', update);
                    chart.off('brushEnd', finish);
                }
                leave();
                cancel();
            });
        });
        inject(DestroyRef).onDestroy(() => this.unbindNotes?.());

        // ngx-echarts merges without `replaceMerge`, which only stayed invisible
        // while every reload tore the chart down. Now that a range switch keeps
        // the instance alive, a series the new data dropped — a comparison twin,
        // a conditional metric — would otherwise linger on screen forever.
        //
        // This runs after render on purpose: a theme, language or design change
        // makes the directive re-apply the frame with `notMerge`, and the data
        // patch has to land after that reset rather than before it.
        afterRenderEffect(() => {
            // Bail before reading the options: with no live chart there is
            // nothing to patch, and building them would relabel every bucket
            // for a spinner or an empty state. A new instance re-runs this.
            const chart = this.chartInstance();
            if (!chart || chart.isDisposed()) return;
            const hidden = this.hiddenSeries();
            const selected = Object.fromEntries(this.renderedSeries().map(({ id, label }) => [label, !hidden.has(id)]));
            const patch = this.chartMergeOptions();
            chart.setOption({ ...patch, legend: { selected } }, { replaceMerge: ['series'] });
        });
        afterRenderEffect(() => {
            const chart = this.chartInstance();
            const index = this.activeInspectionIndex();
            if (!chart || chart.isDisposed() || index === null) return;
            const first = this.renderedSeries().findIndex(({ id, data }) => data[index] != null && !this.hiddenSeries().has(id));
            if (first >= 0) chart.dispatchAction({ type: 'showTip', seriesIndex: first, dataIndex: index });
            else chart.dispatchAction({ type: 'hideTip' });
        });
    }

    protected onChartInit(chart: ECharts): void {
        this.chartInstance.set(chart);
        this.unbindNotes?.();
        const unbind = bindAnnotationInteractions(chart, (kind, index) => this.openMarker(kind, index));
        const legendChange = (event: unknown) => {
            const { name, selected } = event as { name: string; selected: Record<string, boolean> };
            const item = this.renderedSeries().find((series) => series.label === name);
            if (item) this.selection.update((choices) => new Map(choices).set(item.id, selected[name]));
        };
        chart.on('legendselectchanged', legendChange);
        this.unbindNotes = () => {
            unbind();
            if (chart.isDisposed()) return;
            chart.off('legendselectchanged', legendChange);
        };
    }

    private readonly activeInspectionIndex = computed(() => {
        const index = this.inspectionIndex();
        const length = this.axisPoints().length;
        return index === null || !length ? null : Math.min(index, length - 1);
    });

    protected readonly renderedSeries = computed(() => {
        this.activeLanguage();
        this.themeManager.version();
        return this.chartSeries(this.data(), this.pairedComparison());
    });

    private readonly annotatedSeries = computed(() => {
        const lines = this.renderedSeries();
        if (!lines[0]?.annotations || !this.hiddenSeries().has(lines[0].id)) return lines;
        // The strip remains available even when only a previous period is drawn.
        const anchor = lines.find((line) => !line.muted && !this.hiddenSeries().has(line.id));
        return lines.map((line) => (line === anchor ? { ...line, annotations: lines[0].annotations } : line === lines[0] ? { ...line, annotations: undefined } : line));
    });

    protected readonly inspectionAnnouncement = computed(() => {
        const index = this.activeInspectionIndex();
        if (index === null) return '';
        const dates = this.keyboardLabel();
        if (dates) return dates + '. ' + this.transloco.translate('chartZoom.apply');
        const visible = this.readableSeries(this.renderedSeries().map(({ id }) => id));
        const detail = this.pointDetails(index, visible)
            .flatMap(({ title, rows }) => [title, ...rows.map(({ label, value }) => `${label}: ${value}`)])
            .join('. ');
        return detail || `${this.formatPointTime(this.axisPoints()[index].time)}. ${this.transloco.translate('comparison.pointUnavailable')}`;
    });

    protected readonly Math = Math;
    // On touch screens the tooltip can obscure the plot. Reuse its precise units,
    // paired intervals and gap handling without mounting a row for every bucket.
    protected readonly readerIndex = linkedSignal({ source: this.data, computation: (): number | null => null });
    protected readonly reader = computed(() => {
        const requested = this.readerIndex();
        const points = this.axisPoints();
        if (requested === null || !points.length) return null;
        const last = points.length - 1;
        const index = Math.min(requested, last);
        const visible = this.readableSeries(this.renderedSeries().map(({ id }) => id));
        const count = new Intl.NumberFormat(localeForLanguage(this.activeLanguage()));
        return {
            index,
            last,
            position: count.format(index + 1) + ' / ' + count.format(points.length),
            date: this.formatPointTime(points[index].time),
            periods: this.pointDetails(index, visible)
        };
    });

    protected toggleReader(): void {
        this.readerIndex.set(this.readerIndex() === null ? Math.max(0, this.data().length - 1) : null);
    }

    private readonly pointFormatters = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        const options = { year: 'numeric', month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit', timeZoneName: 'shortOffset' } as const;
        return {
            day: new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeZone: 'UTC' }),
            minute: new Intl.DateTimeFormat(locale, options),
            second: new Intl.DateTimeFormat(locale, { ...options, second: '2-digit' }),
            millisecond: new Intl.DateTimeFormat(locale, { ...options, second: '2-digit', fractionalSecondDigits: 3 }),
            value: new Intl.NumberFormat(locale, { maximumFractionDigits: 2 })
        };
    });

    protected onInspectionKey(event: KeyboardEvent): void {
        if (event.target !== event.currentTarget || event.ctrlKey || event.metaKey || event.altKey) return;
        if (event.key === 'Enter' && this.keyboardRange()) {
            event.preventDefault();
            const range = this.keyboardRange()!;
            this.closeInspection();
            this.rangeZoom.emit(range);
            return;
        }
        if (event.key === 'Escape') {
            this.closeInspection();
            return;
        }
        const step = event.key === 'ArrowLeft' ? -1 : event.key === 'ArrowRight' ? 1 : 0;
        if (!step && event.key !== 'Home' && event.key !== 'End') return;
        event.preventDefault();
        const length = this.axisPoints().length;
        const index = this.activeInspectionIndex() ?? (step > 0 ? -1 : length);
        if (event.shiftKey && this.zoomReady()) {
            if (this.anchor() === null) this.anchor.set(Math.max(0, Math.min(index, this.data().length - 1)));
        } else {
            this.anchor.set(null);
        }
        const target = event.key === 'Home' ? 0 : event.key === 'End' ? length - 1 : index + step;
        this.inspectionIndex.set(Math.max(0, Math.min(target, length - 1)));
    }

    protected closeInspection(): void {
        this.anchor.set(null);
        if (this.inspectionIndex() === null) return;
        this.inspectionIndex.set(null);
        const chart = this.chartInstance();
        if (chart && !chart.isDisposed()) chart.dispatchAction({ type: 'hideTip' });
    }

    private defaultVisible(item: HitkeepChartSeries, hasCurrent: boolean): boolean {
        return item.muted ? this.explicitComparison() || !hasCurrent : !item.dashed;
    }

    // A matched prior value remains available on inspection before its overlay is drawn.
    private readableSeries(ids: string[]): Set<string> {
        const choices = this.selection();
        const visible = new Set(ids.filter((id) => !this.hiddenSeries().has(id)));
        for (const { key } of this.series()) {
            const prior = key + '-comparison';
            if (choices.get(prior) !== false && (visible.has(key) || (ids.includes(prior) && choices.get(key) !== false))) visible.add(prior);
        }
        return visible;
    }

    private pointDetails(index: number, seriesIds: ReadonlySet<string>): InspectedPeriod[] {
        const format = this.pointFormatters();
        const periods: InspectedPeriod[] = [];
        const colors = this.renderedSeries();
        for (const previous of [false, true]) {
            const point = (previous ? this.pairedComparison() : this.data())[index];
            if (!point) continue;
            const rows = this.series().flatMap((series, i) => {
                const id = previous ? `${series.key}-comparison` : series.key;
                const value = pointValue(point[series.key]);
                if (!seriesIds.has(id) || (previous && series.includeInComparison === false) || value === null) return [];
                return [{ label: series.label, color: colors[i]?.color ?? series.color, trend: !!series.dashed, value: (this.valueFormatter() ?? format.value.format)(value) }];
            });
            if (!rows.length) continue;
            const period = previous ? this.previousPeriod() : this.currentPeriod();
            const time = this.formatPointTime(point.time);
            let title = `${this.transloco.translate(previous ? this.comparisonLabelKey() : 'comparison.currentPeriod')} · ${time}`;
            if (period && Date.parse(point.time) < Date.parse(period.from)) {
                title += ` · ${this.transloco.translate('comparison.countedFrom', { time: this.formatPointTime(period.from) })}`;
            }
            periods.push({ title, previous, rows });
        }
        return periods;
    }

    private formatPointTime(time: string): string {
        const date = new Date(time);
        const format = this.pointFormatters();
        const formatter = time.length === 10 ? format.day : date.getMilliseconds() ? format.millisecond : date.getSeconds() ? format.second : format.minute;
        return formatter.format(date);
    }

    private readonly formatPointTooltip = (params: PointTooltipParam | PointTooltipParam[]): HTMLElement => {
        const items = Array.isArray(params) ? params : [params];
        const root = this.document.createElement('div');
        root.className = 'hk-chart-point-tooltip';
        root.setAttribute('aria-hidden', 'true');
        // Keep the tooltip inside small plots even when a long label wraps.
        const plot = this.chartInstance()?.getDom();
        if (plot?.clientWidth) root.style.maxWidth = Math.max(1, plot.clientWidth - 32) + 'px';
        if (plot?.clientHeight) root.style.maxHeight = Math.max(1, plot.clientHeight - 32) + 'px';
        const index = items[0]?.dataIndex;
        if (this.armedChart || index === undefined) return root;
        const ids = this.readableSeries(items.map(({ seriesId }) => seriesId));
        for (const { title, previous, rows } of this.pointDetails(index, ids)) {
            const section = this.document.createElement('div');

            const heading = this.document.createElement('strong');
            heading.className = 'hk-chart-period';
            heading.textContent = title;
            section.append(heading);
            for (const { label, value, color, trend } of rows) {
                const row = this.document.createElement('div');
                row.className = 'hk-chart-row';
                const sample = this.document.createElement('span');
                sample.className = 'hk-series-sample';
                sample.classList.toggle('previous', previous);
                sample.classList.toggle('trend', trend);
                sample.style.setProperty('--series', color);
                const name = this.document.createElement('span');
                name.append(sample, label + ': ');
                const number = this.document.createElement('span');
                number.textContent = value;
                row.append(name, number);
                section.append(row);
            }
            root.append(section);
        }
        return root;
    };

    /** The toolbar button: a point on the newest bucket, which the reader can move in the dialog. */
    protected addNote(): void {
        const latest = this.data().at(-1);
        if (latest) this.notes.open({ startsAt: new Date(latest.time), endsAt: null, body: '', granularity: this.granularity() }, this.noteTrigger());
    }

    private noteTrigger(): HTMLElement | null {
        return this.host.nativeElement.querySelector<HTMLElement>('.chart-note-button button') ?? this.host.nativeElement.querySelector<HTMLElement>('[aria-keyshortcuts]');
    }

    private openMarker(kind: AnnotationMarkerKind, index: number): void {
        const markers = this.markers();
        const annotation = kind === 'line' ? markers.lines[index]?.annotations[0] : markers.areas[index]?.annotation;
        if (annotation) {
            this.notes.openExisting(annotation, this.granularity(), this.noteTrigger());
        }
    }

    protected setSelectedDesign(value: HitkeepChartDesign): void {
        this.designPrefs.setDesign(value);
    }

    private chartSeries(raw: SeriesChartPoint[], cmp: SeriesChartPoint[], includeComparison = cmp.length > 0): HitkeepChartSeries[] {
        const series = this.series() || [];
        const chartSeries: HitkeepChartSeries[] = series.map((s) => ({
            id: s.key,
            label: s.label,
            data: raw.map((d) => pointValue(d[s.key])),
            color: resolveChartColor(s.color),
            design: s.design,
            dashed: s.dashed,
            smooth: s.smooth
        }));
        // Notes explain the current period, so they ride on its first series only.
        if (raw.length > 0 && chartSeries[0]) {
            chartSeries[0].annotations = this.chartAnnotations();
        }

        if (includeComparison) {
            for (const s of series) {
                if (s.includeInComparison === false) {
                    continue;
                }
                chartSeries.push({
                    id: `${s.key}-comparison`,
                    comparisonFor: s.key,
                    label: this.transloco.translate(this.explicitComparison() ? 'comparison.baselineSeries' : 'comparison.seriesLabel', { metric: s.label }),
                    data: cmp.map((d) => pointValue(d[s.key])),
                    color: resolveChartColor(s.color),
                    muted: true,
                    dashed: true
                });
            }
        }

        return chartSeries;
    }

    /**
     * One formatter for the whole axis. A year of daily buckets would otherwise
     * construct a few hundred `Intl.DateTimeFormat`s per rebuild, which is the
     * most expensive part of the range switch this chart animates through.
     */
    private bucketLabelFormatter(points: SeriesChartPoint[]): Intl.DateTimeFormat {
        const options: Intl.DateTimeFormatOptions = this.isShortRange() ? { hour: 'numeric', minute: '2-digit' } : { month: 'short', day: 'numeric' };
        options.timeZone = bucketTimeZone(points);
        return new Intl.DateTimeFormat(this.localeService.getLocale(), options);
    }
}

function pointValue(value: number | string | null | undefined): number | null {
    if (value == null || (typeof value === 'string' && !value.trim())) return null;
    const numeric = Number(value);
    return Number.isFinite(numeric) ? numeric : null;
}

// Calendar dates stay fixed. Timestamped buckets use the viewer's time zone, even at UTC midnight.
function bucketTimeZone(points: readonly SeriesChartPoint[]): 'UTC' | undefined {
    return points[0]?.time.length === 10 ? 'UTC' : undefined;
}

// UTC month buckets are consecutive calendar months and can differ in elapsed days.
function isMonthlyGrid(times: number[]): boolean {
    const start = new Date(times[0]);
    if (start.getUTCDate() !== 1 || times[0] % 86_400_000 !== 0) return false;
    return times.every((time, index) => {
        const month = new Date(start);
        month.setUTCMonth(start.getUTCMonth() + index);
        return month.getTime() === time;
    });
}

export function snapChartRange(data: readonly SeriesChartPoint[], period: ComparisonPeriod, indices: number[], pixels: number[]): ComparisonPeriod | null {
    if (pixels.length !== 2 || Math.abs(pixels[0] - pixels[1]) <= 6 || indices.length !== 2) return null;
    return chartIntervalRange(data, period, indices[0], indices[1]);
}

function chartIntervalRange(data: readonly SeriesChartPoint[], period: ComparisonPeriod, first: number, last: number): ComparisonPeriod | null {
    const i = Math.min(first, last),
        j = Math.min(data.length - 1, Math.max(first, last));
    if (i >= j || !data[i] || !data[j]) return null;
    const start = Date.parse(period.from),
        end = Date.parse(period.to);
    const from = Math.max(start, Date.parse(data[i].time));
    const to = data[j + 1] ? Math.min(end, Date.parse(data[j + 1].time) - 1) : end;
    if (!(from <= to) || (from === start && to === end)) return null;
    return { from: new Date(from).toISOString(), to: new Date(to).toISOString() };
}
