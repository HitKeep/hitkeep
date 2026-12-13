import { ChangeDetectionStrategy, Component, computed, input, output, signal } from '@angular/core';
import { OpportunityFilter, OpportunityFilterItem, StatusFilter } from './opportunity-view';

@Component({
    selector: 'app-opportunity-filter-rail',
    template: `
        <button type="button" class="filter-toggle" [attr.aria-expanded]="expanded()" aria-controls="opportunity-filters" (click)="expanded.set(!expanded())">
            <i class="pi pi-filter" aria-hidden="true"></i>
            {{ ariaLabel() }}
            @if (selection(); as labels) {
                <span>{{ labels }}</span>
            }
            <i class="pi" [class.pi-chevron-down]="!expanded()" [class.pi-chevron-up]="expanded()" aria-hidden="true"></i>
        </button>
        <aside id="opportunity-filters" class="opportunities-sidebar" [attr.aria-label]="ariaLabel()">
            <section>
                <h2>{{ typeTitle() }}</h2>
                <div class="opportunities-filter-list">
                    @for (filter of typeItems(); track filter.value) {
                        <button type="button" [attr.aria-pressed]="filter.active" [class]="filter.active ? 'opportunities-filter opportunities-filter--active' : 'opportunities-filter'" (click)="typeSelected.emit(filter.value)">
                            <span>{{ filter.label }}</span>
                            <strong>{{ filter.count }}</strong>
                        </button>
                    }
                </div>
            </section>

            <section>
                <h2>{{ statusTitle() }}</h2>
                <div class="opportunities-filter-list">
                    @for (filter of statusItems(); track filter.value) {
                        <button type="button" [attr.aria-pressed]="filter.active" [class]="filter.active ? 'opportunities-filter opportunities-filter--active' : 'opportunities-filter'" (click)="statusSelected.emit(filter.value)">
                            <span>{{ filter.label }}</span>
                            <strong>{{ filter.count }}</strong>
                        </button>
                    }
                </div>
            </section>
        </aside>
    `,
    styleUrl: './opportunity-filter-rail.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class OpportunityFilterRail {
    ariaLabel = input.required<string>();
    typeTitle = input.required<string>();
    statusTitle = input.required<string>();
    typeItems = input.required<OpportunityFilterItem<OpportunityFilter>[]>();
    statusItems = input.required<OpportunityFilterItem<StatusFilter>[]>();

    protected readonly expanded = signal(false);
    protected readonly selection = computed(() =>
        [...this.typeItems(), ...this.statusItems()]
            .filter((item) => item.active && item.value !== 'all')
            .map((item) => item.label)
            .join(' · ')
    );

    typeSelected = output<OpportunityFilter>();
    statusSelected = output<StatusFilter>();
}
