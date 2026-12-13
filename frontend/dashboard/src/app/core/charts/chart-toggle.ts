import { Directive, input, output } from '@angular/core';

// Keep focus on the last selected metric. Native disabled is reserved for missing data.
@Directive({
    selector: 'button[appChartToggle]',
    host: {
        class: 'hk-chart-toggle',
        '[attr.aria-pressed]': 'appChartToggle()',
        '[attr.aria-disabled]': 'locked()',
        '[style.--series]': 'seriesColor()',
        '(click)': 'requestToggle()'
    }
})
export class ChartToggle {
    readonly appChartToggle = input.required<boolean>();
    readonly seriesColor = input.required<string>();
    readonly locked = input(false);
    readonly toggled = output<void>();

    protected requestToggle(): void {
        if (!this.locked()) this.toggled.emit();
    }
}
