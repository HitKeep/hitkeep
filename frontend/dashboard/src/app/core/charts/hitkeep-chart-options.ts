import type { EChartsCoreOption } from 'echarts/core';

export type HitkeepChartDesign = 'area' | 'line' | 'bar';

/**
 * Maps the series colors used across the dashboard to OptimusUI design
 * tokens, so charts follow the active theme. Unknown colors pass through
 * unchanged; an unset token falls back to the original hex.
 */
const CHART_TOKEN_COLORS: Record<string, string[]> = {
    '#10b981': ['--p-primary-500'],
    '#6366f1': ['--p-indigo-500'],
    '#14b8a6': ['--p-teal-600'],
    '#0ea5b7': ['--p-cyan-500'],
    '#2563eb': ['--p-blue-500'],
    '#0f9d58': ['--p-green-600'],
    '#059669': ['--p-emerald-600'],
    '#0f766e': ['--p-teal-700'],
    '#dc2626': ['--p-red-500'],
    '#a16207': ['--p-amber-600']
};

export function resolveChartColor(color: string): string {
    const tokens = CHART_TOKEN_COLORS[color.trim().toLowerCase()];
    if (!tokens || typeof window === 'undefined') {
        return color;
    }
    for (const token of tokens) {
        const value = getComputedStyle(document.documentElement).getPropertyValue(token).trim();
        if (value) {
            return value;
        }
    }
    return color;
}

export const HITKEEP_CHART_PALETTE = {
    get primary() {
        return resolveChartColor('#6366f1');
    },
    get secondary() {
        return resolveChartColor('#14b8a6');
    },
    get warning() {
        return resolveChartColor('#a16207');
    }
} as const;

export function chartZoomBrush(isDark: boolean) {
    const token = isDark ? '--p-primary-300' : '--p-primary-600';
    const edge = getComputedStyle(document.documentElement).getPropertyValue(token).trim() || (isDark ? '#a5b4fc' : '#4f46e5');
    return {
        xAxisIndex: 0,
        seriesIndex: [],
        brushType: 'lineX',
        brushMode: 'single',
        transformable: false,
        outOfBrush: {},
        brushStyle: { color: `color-mix(in srgb, ${edge} 12%, transparent)`, borderColor: edge, borderWidth: 1.5 }
    };
}

export interface HitkeepChartTheme {
    textColor: string;
    gridColor: string;
    tooltipBackgroundColor: string;
    tooltipTextColor: string;
    tooltipBorderColor: string;
    axisPointerColor: string;
}

export interface HitkeepChartSeries {
    id: string;
    label: string;
    color: string;
    data: (number | null)[];
    design?: HitkeepChartDesign;
    dashed?: boolean;
    muted?: boolean;
    comparisonFor?: string;
    smooth?: boolean;
    /** Team notes drawn on this series, by category index. */
    annotations?: HitkeepChartAnnotations;
}

export interface HitkeepChartAnnotations {
    lines: { index: number; label: string }[];
    areas: { start: number; end: number; label: string }[];
}

interface BuildHitkeepChartOptionsInput {
    ariaLabel: string;
    labels: string[];
    locale: string;
    series: HitkeepChartSeries[];
    theme: HitkeepChartTheme;
    design?: HitkeepChartDesign;
    yAxisTicks?: number;
    minInterval?: number;
    valueFormatter?: (value: number) => string;
    axisLabelFormatter?: (label: string, index: number) => string;
}

interface LinearGradientFill {
    type: 'linear';
    x: number;
    y: number;
    x2: number;
    y2: number;
    colorStops: { offset: number; color: string }[];
}

export function hitkeepChartTheme(isDark: boolean): HitkeepChartTheme {
    return {
        textColor: isDark ? '#94a3b8' : '#64748b',
        gridColor: isDark ? 'rgba(161, 161, 170, 0.18)' : 'rgba(100, 116, 139, 0.18)',
        tooltipBackgroundColor: isDark ? 'rgba(15, 23, 42, 0.94)' : 'rgba(255, 255, 255, 0.96)',
        tooltipTextColor: isDark ? '#f8fafc' : '#0f172a',
        tooltipBorderColor: isDark ? '#334155' : '#e2e8f0',
        axisPointerColor: isDark ? 'rgba(148, 163, 184, 0.38)' : 'rgba(100, 116, 139, 0.28)'
    };
}

/**
 * Charts morph between date ranges instead of being torn down, which makes the
 * animation itself the change indicator. Readers who asked for less motion get
 * the new shape immediately instead.
 */
function motionDuration(ms: number): number {
    const reduced = typeof window !== 'undefined' && !!window.matchMedia?.('(prefers-reduced-motion: reduce)').matches;
    return reduced ? 0 : ms;
}

export function buildHitkeepChartOptions(input: BuildHitkeepChartOptionsInput) {
    const design = input.design ?? 'area';
    const hasBarSeries = input.series.some((series) => resolveSeriesDesign(series, design) === 'bar');
    const option = {
        textStyle: { fontFamily: '"Lexend Variable", system-ui, sans-serif', fontSize: 11 },
        animationDuration: motionDuration(260),
        animationDurationUpdate: motionDuration(240),
        animationEasingUpdate: 'cubicOut' as const,
        aria: {
            enabled: true,
            decal: { show: hasBarSeries },
            label: {
                description: input.ariaLabel
            }
        },
        color: input.series.map((series) => series.color),
        grid: {
            left: 8,
            right: 12,
            top: 16,
            bottom: 12,
            containLabel: true
        },
        legend: { show: false },
        tooltip: {
            trigger: 'axis',
            confine: true,
            className: 'hk-echarts-tooltip',
            enterable: true,
            hideDelay: 150,
            appendToBody: false,
            backgroundColor: input.theme.tooltipBackgroundColor,
            borderColor: input.theme.tooltipBorderColor,
            borderWidth: 1,
            padding: [10, 12],
            extraCssText: 'border-radius: 10px; box-shadow: 0 5px 18px rgba(15,23,42,.12);',
            textStyle: {
                color: input.theme.tooltipTextColor,
                fontSize: 12
            },
            axisPointer: {
                type: hasBarSeries ? 'shadow' : 'line',
                snap: true,
                lineStyle: {
                    color: input.theme.axisPointerColor,
                    width: 1
                },
                shadowStyle: {
                    color: input.theme.axisPointerColor
                }
            },
            valueFormatter: (value: unknown) => formatChartValue(value, input.locale)
        },
        xAxis: {
            type: 'category',
            boundaryGap: hasBarSeries,
            data: input.labels,
            axisLabel: {
                color: input.theme.textColor,
                formatter: input.axisLabelFormatter,
                alignMaxLabel: 'right',
                showMaxLabel: true,
                hideOverlap: true,
                margin: 12
            },
            axisLine: { show: false },
            axisTick: { show: false },
            splitLine: { show: false }
        },
        yAxis: {
            type: 'value',
            minInterval: input.minInterval,
            splitNumber: input.yAxisTicks ?? 5,
            axisLabel: {
                color: input.theme.textColor,
                formatter: input.valueFormatter ?? ((value: number) => formatChartValue(value, input.locale))
            },
            axisLine: { show: false },
            axisTick: { show: false },
            splitLine: {
                lineStyle: {
                    type: [3, 4],
                    color: input.theme.gridColor
                }
            }
        },
        series: input.series.map((series) => buildSeriesOption(series, design, input.theme))
    };
    return option;
}

export function buildHitkeepChartMergeOptions(input: BuildHitkeepChartOptionsInput): EChartsCoreOption {
    const design = input.design ?? 'area';
    const hasBarSeries = input.series.some((series) => resolveSeriesDesign(series, design) === 'bar');
    return {
        animationDurationUpdate: motionDuration(240),
        animationEasingUpdate: 'cubicOut',
        aria: {
            label: {
                description: input.ariaLabel
            }
        },
        color: input.series.map((series) => series.color),
        tooltip: {
            axisPointer: {
                type: hasBarSeries ? 'shadow' : 'line',
                snap: true,
                lineStyle: {
                    color: input.theme.axisPointerColor,
                    width: 1
                },
                shadowStyle: {
                    color: input.theme.axisPointerColor
                }
            },
            valueFormatter: (value: unknown) => formatChartValue(value, input.locale)
        },
        xAxis: {
            boundaryGap: hasBarSeries,
            data: input.labels,
            axisLabel: { formatter: input.axisLabelFormatter }
        },
        series: input.series.map((series) => buildSeriesOption(series, design, input.theme))
    } as EChartsCoreOption;
}

export function formatChartValue(value: unknown, locale: string): string {
    const numberValue = typeof value === 'number' ? value : typeof value === 'string' && value.trim() !== '' ? Number(value) : Number.NaN;
    if (!Number.isFinite(numberValue)) {
        return value === null || value === undefined ? '' : String(value);
    }
    return new Intl.NumberFormat(locale, {
        maximumFractionDigits: Number.isInteger(numberValue) ? 0 : 2
    }).format(numberValue);
}

export function withChartAlpha(color: string, alpha: number): string {
    const boundedAlpha = Math.min(1, Math.max(0, alpha));
    const hex = /^#?([a-f\d]{3}|[a-f\d]{6})$/i.exec(color.trim());
    if (hex?.[1]) {
        const raw =
            hex[1].length === 3
                ? hex[1]
                      .split('')
                      .map((part) => part + part)
                      .join('')
                : hex[1];
        const r = parseInt(raw.slice(0, 2), 16);
        const g = parseInt(raw.slice(2, 4), 16);
        const b = parseInt(raw.slice(4, 6), 16);
        return `rgba(${r}, ${g}, ${b}, ${boundedAlpha})`;
    }

    const rgb = /^rgba?\(\s*([.\d]+)\s*,\s*([.\d]+)\s*,\s*([.\d]+)(?:\s*,\s*([.\d]+))?\s*\)$/i.exec(color.trim());
    if (rgb?.[1] && rgb[2] && rgb[3]) {
        return `rgba(${rgb[1]}, ${rgb[2]}, ${rgb[3]}, ${boundedAlpha})`;
    }
    return color;
}

function buildSeriesOption(series: HitkeepChartSeries, defaultDesign: HitkeepChartDesign, theme: HitkeepChartTheme): object {
    const design = resolveSeriesDesign(series, defaultDesign);
    const annotations = buildAnnotationOptions(series.annotations, theme);
    if (design === 'bar') {
        return {
            ...annotations,
            id: series.id,
            name: series.label,
            type: 'bar',
            data: series.data,
            barMaxWidth: 30,
            itemStyle: {
                color: series.muted ? withChartAlpha(series.color, 0.38) : series.color,
                borderRadius: [4, 4, 0, 0]
            },
            emphasis: {
                focus: 'series',
                itemStyle: {
                    color: series.color
                }
            }
        };
    }

    const hasGaps = series.data.includes(null);
    const areaStyle = design === 'area' && !series.muted && !series.dashed ? { color: gradientFill(series) } : undefined;
    return {
        ...annotations,
        id: series.id,
        name: series.label,
        type: 'line',
        data: series.data,
        smooth: series.smooth ?? false,
        showSymbol: series.data.length === 1 || hasGaps,
        showAllSymbol: true,
        symbol: 'circle',
        symbolSize: !hasGaps ? 6 : (_value: unknown, { dataIndex }: { dataIndex: number }) => (series.data[dataIndex - 1] == null && series.data[dataIndex + 1] == null ? 6 : 0),
        connectNulls: false,
        sampling: 'lttb',
        lineStyle: {
            color: series.color,
            cap: 'round',
            join: 'round',
            width: series.muted ? 1.5 : 2.25,
            type: series.muted ? 'dashed' : series.dashed ? 'dotted' : 'solid'
        },
        itemStyle: {
            color: series.color
        },
        areaStyle,
        emphasis: {
            focus: 'series',
            scale: 1.35
        }
    };
}

/**
 * Notes are ECharts markers on the series that carries them: a dashed line
 * with a pin for a point, a tinted band for a range. Labels stay out of the
 * way until hover; range labels are short enough to show inline.
 */
function buildAnnotationOptions(annotations: HitkeepChartAnnotations | undefined, theme: HitkeepChartTheme): object {
    if (!annotations || (annotations.lines.length === 0 && annotations.areas.length === 0)) {
        return {};
    }
    // One accent for every note marker, so notes read as one layer across charts.
    const accent = HITKEEP_CHART_PALETTE.warning;
    const animation = motionDuration(1) > 0;
    const lanes = rangeLabelLanes(annotations.areas);
    const hoverLabel = {
        show: true,
        color: theme.tooltipTextColor,
        backgroundColor: theme.tooltipBackgroundColor,
        borderColor: theme.tooltipBorderColor,
        borderWidth: 1,
        borderRadius: 6,
        padding: [5, 8],
        fontSize: 12,
        width: 220,
        overflow: 'truncate',
        formatter: '{b}'
    };
    return {
        markLine: {
            silent: false,
            animation,
            symbol: ['none', 'circle'],
            symbolSize: 8,
            itemStyle: { color: accent },
            lineStyle: { color: accent, type: 'dashed', width: 1.25 },
            label: { ...hoverLabel, show: false, position: 'end' },
            emphasis: { lineStyle: { width: 2, type: 'solid' }, label: hoverLabel },
            data: annotations.lines.map((line) => ({ xAxis: line.index, name: line.label }))
        },
        markArea: {
            silent: false,
            animation,
            itemStyle: { color: withChartAlpha(accent, 0.1), borderColor: withChartAlpha(accent, 0.45), borderWidth: 1, borderType: 'dashed' },
            label: { show: true, position: 'insideTop', distance: 6, color: theme.textColor, fontSize: 11, width: 140, overflow: 'truncate', formatter: '{b}' },
            emphasis: { itemStyle: { color: withChartAlpha(accent, 0.2) }, label: hoverLabel },
            data: annotations.areas.map((area, i) => [{ xAxis: area.start, name: area.label, label: { distance: 6 + lanes[i] * 16 } }, { xAxis: area.end }])
        }
    };
}

/** Overlapping ranges put their inline labels on separate rows so the text never collides. */
function rangeLabelLanes(areas: HitkeepChartAnnotations['areas']): number[] {
    const laneEnds: number[] = [];
    return areas.map((area) => {
        let lane = laneEnds.findIndex((end) => end < area.start);
        if (lane === -1) {
            lane = laneEnds.length;
        }
        laneEnds[lane] = area.end;
        return lane;
    });
}

function resolveSeriesDesign(series: HitkeepChartSeries, defaultDesign: HitkeepChartDesign): HitkeepChartDesign {
    if (series.muted || series.dashed) {
        return 'line';
    }
    return series.design ?? defaultDesign;
}

function gradientFill(series: HitkeepChartSeries): string | LinearGradientFill {
    const start = withChartAlpha(series.color, 0.32);
    const end = withChartAlpha(series.color, 0.015);
    return {
        type: 'linear',
        x: 0,
        y: 0,
        x2: 0,
        y2: 1,
        colorStops: [
            { offset: 0, color: start },
            { offset: 1, color: end }
        ]
    };
}
