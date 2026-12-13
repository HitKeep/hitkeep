import { ChangeDetectionStrategy, Component, ElementRef, input, model, output, viewChild } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { ChartDesignToggle } from '@components/chart-design-toggle/chart-design-toggle';
import type { HitkeepChartDesign } from './hitkeep-chart-options';

@Component({
    selector: 'app-chart-toolbar',
    imports: [ChartDesignToggle, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    styles: [
        `
            :host {
                container-type: inline-size;
            }
            @container (max-width: 31rem) {
                app-chart-design-toggle {
                    width: 100%;
                }
                button {
                    margin-inline-start: 0;
                }
            }
        `
    ],
    host: { class: 'mt-2 flex min-w-0 flex-wrap items-center gap-x-3 gap-y-1 border-t border-surface pt-2' },
    template: `
        @if (showDesign()) {
            <app-chart-design-toggle [value]="design()" (valueChange)="designChange.emit($event)" />
        }
        <button
            #values
            type="button"
            class="ms-auto inline-flex min-h-11 items-center gap-2 rounded px-2 text-sm hover:bg-emphasis aria-expanded:bg-emphasis focus-visible:outline-2"
            [attr.aria-expanded]="expanded()"
            (keydown.escape)="expanded() && close($event)"
            (click)="expanded.set(!expanded())"
        >
            <i class="pi pi-list" aria-hidden="true"></i>
            {{ 'common.chartDesign.values' | transloco }}
            <i aria-hidden="true" class="pi text-xs" [class.pi-chevron-up]="expanded()" [class.pi-chevron-down]="!expanded()"></i>
        </button>
        <ng-content />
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
