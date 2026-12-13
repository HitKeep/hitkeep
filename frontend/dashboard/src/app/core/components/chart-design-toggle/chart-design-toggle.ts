import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import type { HitkeepChartDesign } from '@core/charts/hitkeep-chart-options';

@Component({
    selector: 'app-chart-design-toggle',
    imports: [TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    styles: [
        `
            :host {
                display: block;
                max-width: 100%;
                min-width: 0;
            }
            .styles {
                display: inline-flex;
                max-width: 100%;
                align-items: stretch;
                flex-wrap: wrap;
                padding: 0.1875rem;
                gap: 0.125rem;
                border-radius: var(--p-border-radius-lg);
                background: color-mix(in srgb, var(--p-content-hover-background) 65%, var(--p-content-background));
                border: 1px solid var(--p-content-border-color);
            }
            label {
                display: inline-flex;
                gap: 0.375rem;
                align-items: center;
                justify-content: center;
                min-height: 2.25rem;
                padding: 0.375rem 0.625rem;
                font-size: 0.8125rem;
                font-weight: 500;
                color: var(--p-text-muted-color);
                border-radius: var(--p-border-radius-md);
                cursor: pointer;
            }
            label:has(:checked) {
                background: var(--p-content-background);
                color: var(--p-text-color);
                box-shadow:
                    0 1px 3px rgb(0 0 0 / 0.12),
                    0 0 0 1px var(--p-content-border-color);
            }
            label:has(:checked) svg {
                color: var(--p-highlight-color);
            }
            label:hover {
                color: var(--p-text-color);
            }
            label:has(:focus-visible) {
                outline: 2px solid var(--p-primary-color);
                outline-offset: 1px;
            }
            @container (max-width: 31rem) {
                .styles {
                    display: flex;
                    width: 100%;
                }
                label {
                    flex: 1;
                    min-width: 0;
                    min-height: 2.75rem;
                    gap: 0.25rem;
                    padding: 0.375rem 0.25rem;
                    overflow-wrap: anywhere;
                }
                svg {
                    flex-shrink: 0;
                }
            }
            @media (pointer: coarse) {
                label {
                    min-height: 2.75rem;
                }
            }
            @media (forced-colors: active) {
                label:has(:checked) {
                    border: 2px solid Highlight;
                }
            }
        `
    ],
    template: `
        <div role="radiogroup" [attr.aria-label]="'common.chartDesign.label' | transloco" class="styles">
            @for (design of designs; track design) {
                <label>
                    <input type="radio" [name]="groupName" [value]="design" [checked]="value() === design" class="sr-only" (change)="valueChange.emit(design)" />
                    <svg aria-hidden="true" focusable="false" width="18" height="18" viewBox="0 0 20 20" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round">
                        @if (design === 'bar') {
                            <path d="M4 16V9M10 16V4M16 16v-5" stroke-width="3" />
                        } @else {
                            @if (design === 'area') {
                                <path d="M2 13 7 7l5 3 6-6v13H2Z" fill="currentColor" stroke="none" opacity=".3" />
                            }
                            <path d="M2 13 7 7l5 3 6-6" />
                        }
                    </svg>
                    {{ 'common.chartDesign.' + design | transloco }}
                </label>
            }
        </div>
    `
})
export class ChartDesignToggle {
    private static nextID = 0;
    protected readonly groupName = `chart-design-${ChartDesignToggle.nextID++}`;
    protected readonly designs: readonly HitkeepChartDesign[] = ['area', 'line', 'bar'];
    readonly value = input.required<HitkeepChartDesign>();
    readonly valueChange = output<HitkeepChartDesign>();
}
