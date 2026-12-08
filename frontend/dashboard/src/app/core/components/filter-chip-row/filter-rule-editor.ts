import { ChangeDetectionStrategy, Component, computed, DOCUMENT, ElementRef, inject, input, output, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { FilterValueCombobox } from '@components/filter-value-combobox/filter-value-combobox';
import type { ReportWindow } from '@components/range-toolbar/range-options';
import { SelectModule } from '@openng/optimus-ui/select';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { injectActiveLang } from '@core/i18n/active-lang';
import { normalizeFilter, ACQUISITION_CHANNELS, FILTER_DIMENSIONS, filterOperators, type FilterDimension, type FilterOperator, type FilterRule } from '@core/analytics/filter-rules';
import { AI_CATEGORY_ORDER } from '@features/analytics/ai-category-labels';

@Component({
    selector: 'app-filter-rule-editor',
    imports: [ButtonModule, DialogShell, FormsModule, FilterValueCombobox, SelectModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: `
        <p-button severity="secondary" [outlined]="true" size="small" icon="pi pi-plus" [label]="'common.filters.add' | transloco" (onClick)="open()" />
        <app-dialog-shell
            [visible]="visible()"
            (visibleChange)="visible.set($event)"
            (closed)="restoreFocus()"
            [title]="(original ? 'common.actions.edit' : 'common.filters.add') | transloco"
            width="32rem"
            [primaryLabel]="'common.actions.apply' | transloco"
            [secondaryLabel]="'common.actions.cancel' | transloco"
            [primaryDisabled]="!draft()"
            (primaryAction)="apply()"
        >
            <form class="grid min-w-0 gap-4" (submit)="$event.preventDefault(); apply()">
                <div class="grid min-w-0 gap-1.5">
                    <label class="text-sm font-medium" id="filter-dimension-label" for="filter-dimension">{{ 'common.filters.dimension' | transloco }}</label>
                    <p-select
                        appendTo="body"
                        inputId="filter-dimension"
                        ariaLabelledBy="filter-dimension-label"
                        [autofocus]="true"
                        [options]="dimensions()"
                        optionLabel="label"
                        optionValue="value"
                        [ngModel]="dimension()"
                        name="dimension"
                        (ngModelChange)="changeDimension($event)"
                    />
                </div>
                <div class="grid min-w-0 gap-1.5">
                    <label class="text-sm font-medium" id="filter-operator-label" for="filter-operator">{{ 'common.filters.operator' | transloco }}</label>
                    <p-select appendTo="body" inputId="filter-operator" ariaLabelledBy="filter-operator-label" [options]="operators()" optionLabel="label" optionValue="value" [(ngModel)]="operator" name="operator" />
                </div>
                <div class="grid min-w-0 gap-1.5">
                    <label class="text-sm font-medium" id="filter-value-label" for="filter-value">{{ 'common.columns.value' | transloco }}</label>
                    <app-filter-value-combobox inputId="filter-value" [siteId]="siteId()" [window]="window()" [dimension]="dimension()" [options]="values()" [(ngModel)]="value" name="value" />
                </div>
                <button type="submit" hidden></button>
            </form>
        </app-dialog-shell>
    `
})
export class FilterRuleEditor {
    readonly siteId = input.required<string | null>();
    readonly window = input.required<ReportWindow | null>();
    readonly applied = output<{ original?: FilterRule; rule: FilterRule }>();
    protected readonly visible = signal(false);
    protected readonly dimension = signal<FilterDimension>('path');
    protected readonly operator = signal<FilterOperator>('eq');
    protected readonly value = signal('');
    protected original?: FilterRule;
    private readonly lang = injectActiveLang();
    private readonly i18n = inject(TranslocoService);
    protected readonly dimensions = computed(() => this.options(FILTER_DIMENSIONS, 'common.filters.dimensions'));
    protected readonly operators = computed(() => this.options(filterOperators(this.dimension()), 'common.filters.operators'));
    protected readonly values = computed(() => {
        if (this.dimension() === 'channel') return this.options(ACQUISITION_CHANNELS, 'common.channels');
        if (this.dimension() === 'device') return this.options(['Desktop', 'Tablet', 'Mobile'], 'common.devices', true);
        if (this.dimension() === 'ai_bot_category') return this.options(AI_CATEGORY_ORDER, 'common.aiCategories');
        return null;
    });
    protected readonly draft = computed(() => normalizeFilter(this.dimension(), this.operator(), this.value()));

    private readonly document = inject(DOCUMENT);
    private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
    private trigger: HTMLElement | null = null;

    protected restoreFocus() {
        const target = this.trigger?.isConnected ? this.trigger : this.host.nativeElement.querySelector('button');
        target?.focus();
    }

    open(rule?: FilterRule) {
        const active = this.document.activeElement;
        this.trigger = active instanceof HTMLElement ? active : null;
        this.original = rule;
        this.dimension.set(rule?.type ?? 'path');
        this.operator.set(rule?.operator ?? 'eq');
        this.value.set(rule?.value ?? '');
        this.visible.set(true);
    }
    close() {
        this.visible.set(false);
    }
    protected changeDimension(type: FilterDimension) {
        this.dimension.set(type);
        this.operator.set('eq');
        this.value.set('');
    }
    protected apply() {
        const rule = this.draft();
        if (!rule) return;
        this.applied.emit({ original: this.original, rule });
        this.visible.set(false);
    }
    private options(values: readonly string[], prefix: string, lowercase = false) {
        this.lang();
        return values.map((value) => ({ value, label: this.i18n.translate(prefix + '.' + (lowercase ? value.toLowerCase() : value)) }));
    }
}
