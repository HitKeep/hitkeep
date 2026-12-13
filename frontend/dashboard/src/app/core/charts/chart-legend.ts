import { TranslocoPipe } from '@jsverse/transloco';
import { ChangeDetectionStrategy, Component, computed, input, model } from '@angular/core';
import { ChartToggle } from './chart-toggle';
import type { ECharts } from 'echarts/core';
import type { HitkeepChartSeries } from './hitkeep-chart-options';

@Component({
    selector: 'app-chart-legend',
    changeDetection: ChangeDetectionStrategy.OnPush,
    imports: [ChartToggle, TranslocoPipe],
    styles: [
        `
            :host {
                display: block;
                container-type: inline-size;
            }
            @container (max-width: 30rem) {
                [role='group'] {
                    display: grid;
                    grid-template-columns: repeat(2, minmax(0, 1fr));
                    align-items: stretch;
                }
                button {
                    min-height: 2.75rem;
                    gap: 0.375rem;
                    padding: 0.375rem 0.5rem;
                    line-height: 1.2;
                }
                button:nth-child(odd):has(.dotted),
                [role='group']:not(:has(.dotted)) button:last-child:nth-child(odd) {
                    grid-column: span 2;
                }
            }
        `
    ],
    host: { '(document:keydown.escape)': 'dismissTooltip()' },
    template: `
        @if (showControls() && series().length > 1) {
            <div role="group" [attr.aria-label]="'common.chartDesign.series' | transloco" class="flex flex-wrap items-center gap-2 py-2">
                @for (item of series(); track item.id) {
                    <button
                        type="button"
                        [appChartToggle]="!hidden().has(item.id) && !missing().has(item.id)"
                        [disabled]="missing().has(item.id)"
                        [attr.title]="missing().has(item.id) ? ('comparison.unavailable' | transloco) : onlyVisible() === item.id ? ('common.chartDesign.last' | transloco) : null"
                        [seriesColor]="item.color"
                        [locked]="missing().has(item.id) || onlyVisible() === item.id"
                        (toggled)="toggle(item)"
                    >
                        <span aria-hidden="true" class="hk-chart-key" [class.dashed]="item.muted" [class.dotted]="item.dashed && !item.muted"></span>
                        {{ item.label }}
                    </button>
                }
            </div>
        }
    `
})
export class ChartLegend {
    readonly series = input.required<HitkeepChartSeries[]>();
    readonly showControls = input(true);
    readonly instance = model<ECharts | null>(null);
    readonly hidden = model<ReadonlySet<string>>(new Set());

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
