import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { ButtonModule } from '@openng/optimus-ui/button';
import { TranslocoPipe } from '@jsverse/transloco';

/** One active filter, rendered as a removable chip. */
export interface FilterChipItem {
    /** Stable identity for `@for` tracking. */
    key: string;
    /** Already translated chip caption, e.g. `City: Berlin`. */
    label: string;
    edit?: () => void;
    remove: () => void;
}

/** Read-only report constraint shown alongside removable filter chips, e.g. date range or live window. */
export interface FilterScopeChip {
    key: string;
    label: string;
    icon?: string;
    live?: boolean;
}

/** Row of active filter chips with optional scope chips and a trailing "clear all" action. */
@Component({
    selector: 'app-filter-chip-row',
    imports: [ButtonModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'flex min-w-0 max-w-full flex-wrap items-center gap-2' },
    template: `
        @for (scope of scopeChips(); track scope.key) {
            <span class="inline-flex max-w-full items-center gap-1.5 rounded-full border border-[var(--p-content-border-color)] bg-[var(--p-content-background)] px-3 py-1 text-sm text-[var(--p-text-color)]">
                @if (scope.live) {
                    <span aria-hidden="true" class="size-2 rounded-full bg-[var(--p-tag-success-color)] motion-safe:animate-pulse"></span>
                } @else if (scope.icon) {
                    <i [class]="'pi ' + scope.icon + ' text-xs text-muted-color'" aria-hidden="true"></i>
                }
                <span class="truncate font-medium" [title]="scope.label">{{ scope.label }}</span>
            </span>
        }
        @if (chips().length > 0) {
            @for (chip of chips(); track chip.key) {
                <span class="inline-flex max-w-full items-center gap-2 rounded-full border border-[var(--p-primary-color)] bg-[var(--p-content-background)] px-3 py-1 text-sm">
                    <span class="truncate font-medium text-[var(--p-text-color)]" [title]="chip.label">{{ chip.label }}</span>
                    @if (chip.edit) {
                        <button pButton type="button" size="small" severity="secondary" [text]="true" [rounded]="true" class="size-7! shrink-0 p-0!" (click)="chip.edit()" [attr.aria-label]="('common.actions.edit' | transloco) + ' ' + chip.label">
                            <i pButtonIcon class="pi pi-pencil" aria-hidden="true"></i>
                        </button>
                    }
                    <button
                        pButton
                        type="button"
                        size="small"
                        severity="secondary"
                        [text]="true"
                        [rounded]="true"
                        class="size-7! shrink-0 p-0!"
                        (click)="chip.remove()"
                        [attr.aria-label]="'common.removeFilterAria' | transloco"
                        [attr.aria-description]="chip.label"
                    >
                        <i pButtonIcon class="pi pi-times" aria-hidden="true"></i>
                    </button>
                </span>
            }
            <button type="button" class="cursor-pointer text-xs text-muted-color underline hover:text-[var(--p-text-color)]" (click)="clearAll.emit()">{{ 'common.actions.clearAll' | transloco }}</button>
        } @else {
            <span class="text-sm text-[var(--p-text-muted-color)]">{{ 'common.noActiveFilter' | transloco }}</span>
        }
    `
})
export class FilterChipRow {
    chips = input.required<readonly FilterChipItem[]>();
    scopeChips = input<readonly FilterScopeChip[]>([]);
    clearAll = output<void>();
}
