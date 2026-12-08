import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import type { FilterRule } from '@core/analytics/filter-rules';
import { ButtonModule } from '@openng/optimus-ui/button';
import { TranslocoPipe } from '@jsverse/transloco';

/** One active filter, rendered as a removable chip. */
export interface FilterChipItem {
    /** Stable identity for `@for` tracking. */
    key: string;
    /** Already translated chip caption, e.g. `City: Berlin`. */
    label: string;
    rule?: FilterRule;
    parts?: { dimension: string; operator: string; value: string };
    edit?: (event: MouseEvent) => void;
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
        @for (chip of chips(); track chip.key) {
            <span class="inline-flex min-w-0 max-w-full items-center rounded-lg border border-[var(--p-content-border-color)] bg-[var(--p-content-background)] text-sm">
                @if (chip.edit; as edit) {
                    <button
                        type="button"
                        class="min-w-0 cursor-pointer truncate rounded-s-lg px-2.5 py-1.5 text-start hover:bg-[var(--p-content-hover-background)]"
                        [title]="chip.label"
                        [attr.aria-label]="('common.actions.edit' | transloco) + ' ' + chip.label"
                        (click)="edit($event)"
                    >
                        @if (chip.parts; as parts) {
                            <span class="text-muted-color">{{ parts.dimension }} {{ parts.operator }} </span><span class="font-medium">{{ parts.value }}</span>
                        } @else {
                            {{ chip.label }}
                        }
                    </button>
                } @else {
                    <span class="truncate px-2.5 py-1.5 font-medium" [title]="chip.label">{{ chip.label }}</span>
                }
                <button pButton type="button" size="small" severity="secondary" [text]="true" class="size-8! shrink-0 p-0!" (click)="chip.remove()" [attr.aria-label]="'common.removeFilterAria' | transloco" [attr.aria-description]="chip.label">
                    <i pButtonIcon class="pi pi-times text-xs" aria-hidden="true"></i>
                </button>
            </span>
        }
        @if (chips().length >= 2) {
            <button pButton type="button" size="small" [text]="true" severity="secondary" (click)="clearAll.emit()">{{ 'common.actions.clearAll' | transloco }}</button>
        }
    `
})
export class FilterChipRow {
    chips = input.required<readonly FilterChipItem[]>();
    scopeChips = input<readonly FilterScopeChip[]>([]);
    clearAll = output<void>();
}
