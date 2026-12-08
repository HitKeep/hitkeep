import { ChangeDetectionStrategy, Component, computed, DOCUMENT, ElementRef, inject, input, output, signal, viewChild } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { Popover } from '@openng/optimus-ui/popover';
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
    imports: [Popover, NgTemplateOutlet, ButtonModule, DialogShell, FormsModule, FilterValueCombobox, SelectModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: `
        <button pButton type="button" severity="secondary" [outlined]="true" size="small" aria-haspopup="dialog" [attr.aria-expanded]="visible()" (click)="open(undefined, $event)">
            <i pButtonIcon class="pi pi-plus" aria-hidden="true"></i><span pButtonLabel>{{ 'common.filters.trigger' | transloco }}</span>
        </button>
        <p-popover #panel appendTo="body" [ariaLabel]="title() | transloco" (onHide)="onPopoverHide()">
            <ng-template #content>
                <div class="grid w-[min(20rem,calc(100vw-3rem))] gap-4">
                    <ng-container *ngTemplateOutlet="fields" />
                    <p-button class="justify-self-end" size="small" [label]="'common.actions.apply' | transloco" [disabled]="!draft()" (onClick)="apply()" />
                </div>
            </ng-template>
        </p-popover>
        <app-dialog-shell
            [visible]="mobile() && visible()"
            (visibleChange)="close()"
            (closed)="restoreFocus()"
            [title]="title() | transloco"
            width="26rem"
            [primaryLabel]="'common.actions.apply' | transloco"
            [secondaryLabel]="'common.actions.cancel' | transloco"
            [primaryDisabled]="!draft()"
            (primaryAction)="apply()"
        >
            @if (mobile() && visible()) {
                <ng-container *ngTemplateOutlet="fields" />
            }
        </app-dialog-shell>
        <ng-template #fields>
            <form class="grid min-w-0 gap-4" (submit)="$event.preventDefault(); apply()">
                <div class="grid min-w-0 gap-1.5">
                    <label class="text-sm font-medium" id="filter-dimension-label" for="filter-dimension">{{ 'common.filters.dimension' | transloco }}</label>
                    <p-select
                        fluid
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
                    <p-select fluid appendTo="body" inputId="filter-operator" ariaLabelledBy="filter-operator-label" [options]="operators()" optionLabel="label" optionValue="value" [(ngModel)]="operator" name="operator" />
                </div>
                <div class="grid min-w-0 gap-1.5">
                    <label class="text-sm font-medium" id="filter-value-label" for="filter-value">{{ 'common.columns.value' | transloco }}</label>
                    <app-filter-value-combobox inputId="filter-value" [siteId]="siteId()" [window]="window()" [dimension]="dimension()" [options]="values()" [(ngModel)]="value" name="value" (keydown.enter)="applyFromValue($event)" />
                </div>
                <button type="submit" hidden></button>
            </form>
        </ng-template>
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
    protected readonly original = signal<FilterRule | undefined>(undefined);
    protected readonly title = computed(() => (this.original() ? 'common.actions.edit' : 'common.filters.add'));
    protected readonly mobile = signal(false);
    private readonly panel = viewChild.required(Popover);
    private readonly valueInput = viewChild(FilterValueCombobox);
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

    open(rule?: FilterRule, event?: MouseEvent) {
        const target = event?.currentTarget;
        this.trigger = target instanceof HTMLElement ? target : this.host.nativeElement.querySelector('button');
        if (!this.trigger) return;
        this.original.set(rule);
        this.dimension.set(rule?.type ?? 'path');
        this.operator.set(rule?.operator ?? 'eq');
        this.value.set(rule?.value ?? '');
        this.mobile.set(!!this.document.defaultView?.matchMedia('(max-width: 640px)').matches || !!this.trigger.closest('[aria-modal="true"]'));
        this.visible.set(true);
        if (!this.mobile()) this.panel().show(event, this.trigger);
    }
    close() {
        this.visible.set(false);
        if (!this.mobile()) this.panel().hide();
    }
    protected onPopoverHide() {
        this.visible.set(false);
        const focused = this.document.activeElement;
        if (focused === this.document.body || this.panel().container?.contains(focused)) this.restoreFocus();
    }
    protected applyFromValue(event: Event) {
        if ((event as KeyboardEvent).isComposing) return;
        event.preventDefault();
        this.apply();
    }
    protected changeDimension(type: FilterDimension) {
        this.dimension.set(type);
        this.operator.set('eq');
        this.value.set('');
        queueMicrotask(() => this.valueInput()?.focus());
    }
    protected apply() {
        const rule = this.draft();
        if (!rule) return;
        this.applied.emit({ original: this.original(), rule });
        this.close();
        this.restoreFocus();
    }
    private options(values: readonly string[], prefix: string, lowercase = false) {
        this.lang();
        return values.map((value) => ({ value, label: this.i18n.translate(prefix + '.' + (lowercase ? value.toLowerCase() : value)) }));
    }
}
