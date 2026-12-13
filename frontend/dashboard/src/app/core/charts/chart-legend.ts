import { TranslocoPipe } from '@jsverse/transloco';
import { ChangeDetectionStrategy, Component, computed, input, model } from '@angular/core';
import { ChartToggle } from './chart-toggle';
import type { ECharts } from 'echarts/core';
import type { HitkeepChartSeries } from './hitkeep-chart-options';

@Component({
    selector: 'app-chart-legend',
    changeDetection: ChangeDetectionStrategy.OnPush,
    imports: [ChartToggle, TranslocoPipe],
    styleUrl: './chart-legend.css',
    host: { '(document:keydown.escape)': 'dismissTooltip()' },
    template: `
        @if (showControls() && series().length > 1) {
            <div role="group" [attr.aria-label]="'common.chartDesign.series' | transloco" class="hk-chart-metrics">
                @for (group of groups(); track group[0].id) {
                    <div class="metric" [class.paired]="group.length > 1">
                        @for (item of group; track item.id) {
                            @let paired = group.length > 1 && item.muted;
                            @let caption = paired ? ((baseline() ? 'common.chartDesign.baseline' : 'common.chartDesign.previous') | transloco) : item.label;
                            <button
                                type="button"
                                [appChartToggle]="!hidden().has(item.id) && !missing().has(item.id)"
                                [disabled]="missing().has(item.id)"
                                [attr.aria-label]="paired ? group[0].label + ' · ' + caption : null"
                                [attr.title]="missing().has(item.id) ? ('comparison.unavailable' | transloco) : onlyVisible() === item.id ? ('common.chartDesign.last' | transloco) : paired ? item.label : null"
                                [seriesColor]="item.color"
                                [locked]="missing().has(item.id) || onlyVisible() === item.id"
                                (toggled)="toggle(item)"
                            >
                                <span aria-hidden="true" class="hk-chart-key" [class.dashed]="item.muted" [class.dotted]="item.dashed && !item.muted"></span>
                                {{ caption }}
                            </button>
                        }
                    </div>
                }
            </div>
        }
    `
})
export class ChartLegend {
    readonly series = input.required<HitkeepChartSeries[]>();
    readonly baseline = input(false);
    readonly showControls = input(true);
    readonly instance = model<ECharts | null>(null);
    readonly hidden = model<ReadonlySet<string>>(new Set());

    // Pair by source ID. Labels change with locale and need not be unique.
    protected readonly groups = computed(() => {
        const series = this.series();
        const peers = new Map(series.filter((item) => item.comparisonFor).map((item) => [item.comparisonFor, item]));
        const ids = new Set(series.map((item) => item.id));
        return series
            .filter((item) => !item.comparisonFor || !ids.has(item.comparisonFor))
            .map((item) => {
                const peer = peers.get(item.id);
                return peer ? [item, peer] : [item];
            });
    });

    protected readonly missing = computed(
        () =>
            new Set(
                this.series()
                    .filter((item) => !item.data.some((value) => value !== null))
                    .map(({ id }) => id)
            )
    );
    protected readonly onlyVisible = computed(() => {
        const visible = this.series().filter(({ id }) => !this.hidden().has(id) && !this.missing().has(id));
        return visible.length === 1 ? visible[0].id : null;
    });

    protected toggle(item: HitkeepChartSeries): void {
        const chart = this.instance();
        if (!chart || chart.isDisposed()) return;
        chart.dispatchAction({ type: 'legendToggleSelect', name: item.label });
    }

    syncSelection(selected: Record<string, boolean>): void {
        this.hidden.set(
            new Set(
                this.series()
                    .filter(({ label }) => selected[label] === false)
                    .map(({ id }) => id)
            )
        );
    }

    protected dismissTooltip(): void {
        const chart = this.instance();
        if (!chart || chart.isDisposed()) return;
        // ECharts ignores hideTip while its enterable HTML content is hovered.
        const tooltip = chart.getDom().querySelector<HTMLElement>('.hk-echarts-tooltip:hover');
        if (tooltip) tooltip.dispatchEvent(new MouseEvent('mouseleave'));
        chart.dispatchAction({ type: 'hideTip' });
    }
}
