import { ChangeDetectionStrategy, Component, ElementRef, input, model, output, viewChild } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { ChartDesignToggle } from '@components/chart-design-toggle/chart-design-toggle';
import type { HitkeepChartDesign } from './hitkeep-chart-options';

@Component({
    selector: 'app-chart-toolbar',
    imports: [ChartDesignToggle, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'hk-chart-toolbar' },
    template: `
        @if (showDesign()) {
            <app-chart-design-toggle [value]="design()" (valueChange)="designChange.emit($event)" />
        }
        <div class="hk-chart-actions">
            <button #values type="button" class="hk-chart-action" [attr.aria-expanded]="expanded()" (keydown.escape)="expanded() && close($event)" (click)="expanded.set(!expanded())">
                <i class="pi pi-list" aria-hidden="true"></i>
                {{ 'common.chartDesign.values' | transloco }}
                <i aria-hidden="true" class="pi text-xs" [class.pi-chevron-up]="expanded()" [class.pi-chevron-down]="!expanded()"></i>
            </button>
            <ng-content />
        </div>
    `
})
export class ChartToolbar {
    readonly design = input.required<HitkeepChartDesign>();
    readonly showDesign = input(true);
    readonly designChange = output<HitkeepChartDesign>();
    readonly expanded = model(false);
    private readonly values = viewChild.required<ElementRef<HTMLButtonElement>>('values');

    close(event: Event): void {
        event.stopPropagation();
        this.expanded.set(false);
        this.values().nativeElement.focus();
    }
}
