import { ChangeDetectionStrategy, Component, computed, effect, forwardRef, inject, input, linkedSignal, signal, viewChild } from '@angular/core';
import { ControlValueAccessor, FormsModule, NG_VALUE_ACCESSOR } from '@angular/forms';
import { TranslocoPipe } from '@jsverse/transloco';
import { AutoComplete } from '@openng/optimus-ui/autocomplete';
import { catchError, map, of } from 'rxjs';
import { reportWindowBounds, type ReportWindow } from '@components/range-toolbar/range-options';
import type { FilterDimension } from '@core/analytics/filter-rules';
import { StatsService } from '@features/analytics/services/stats.service';

interface ValueOption {
    label: string;
    value: string;
}

@Component({
    selector: 'app-filter-value-combobox',
    imports: [AutoComplete, FormsModule, TranslocoPipe],
    providers: [{ provide: NG_VALUE_ACCESSOR, useExisting: forwardRef(() => FilterValueCombobox), multi: true }],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'block min-w-0' },
    template: `
        <p-autocomplete
            #combobox
            fluid
            appendTo="body"
            [inputId]="inputId()"
            [ariaLabel]="ariaLabel()"
            [placeholder]="placeholder()"
            [dropdown]="true"
            [dropdownAriaLabel]="'common.filters.showSuggestions' | transloco"
            [forceSelection]="false"
            [delay]="200"
            [disabled]="disabled()"
            [showEmptyMessage]="false"
            [ngModel]="displayValue()"
            [ngModelOptions]="{ standalone: true }"
            (ngModelChange)="change($event)"
            (onBlur)="onTouched(); !combobox.overlayVisible && query.set(null)"
            [suggestions]="suggestions()"
            (completeMethod)="combobox.focused ? query.set($event.query) : suggestions.set([])"
            (onHide)="query.set(null)"
        />
    `
})
export class FilterValueCombobox implements ControlValueAccessor {
    readonly siteId = input.required<string | null>();
    readonly window = input.required<ReportWindow | null>();
    readonly dimension = input<FilterDimension>('path');
    readonly options = input<ValueOption[] | null>(null);
    readonly inputId = input<string>();
    readonly ariaLabel = input<string>();
    readonly placeholder = input<string>();
    private readonly stats = inject(StatsService);
    private readonly value = signal('');
    protected readonly disabled = signal(false);
    protected readonly displayValue = computed(() => this.options()?.find((option) => option.value === this.value()) ?? this.value());
    protected readonly suggestions = signal<(ValueOption | string)[]>([]);
    protected readonly query = linkedSignal({
        source: () => [this.siteId(), this.window(), this.dimension()],
        computation: (): string | null => null
    });
    private onChange: (value: string) => void = () => undefined;
    protected onTouched: () => void = () => undefined;

    constructor() {
        effect((onCleanup) => {
            const query = this.query();
            const options = this.options();
            const siteId = this.siteId();
            const window = this.window();
            const dimension = this.dimension();
            if (query === null) {
                this.suggestions.set([]);
            } else if (options) {
                const needle = query.toLocaleLowerCase();
                this.suggestions.set(options.filter((option) => [option.label, option.value].some((text) => text.toLocaleLowerCase().includes(needle))));
            } else if (siteId && window) {
                const request = this.stats
                    .fetchBreakdown({ siteId, ...reportWindowBounds(window) }, dimension === 'path' ? 'page' : dimension, query, 0, 20)
                    .pipe(
                        map((page) => page.items.map((item) => item.name)),
                        catchError(() => of([]))
                    )
                    .subscribe((values) => this.suggestions.set(values));
                onCleanup(() => request.unsubscribe());
            } else {
                this.suggestions.set([]);
            }
        });
    }

    protected change(option: ValueOption | string | null) {
        const value = typeof option === 'string' ? option : (option?.value ?? '');
        this.query.set(null);
        this.value.set(value);
        this.onChange(value);
    }

    private readonly combobox = viewChild.required(AutoComplete);
    focus() {
        this.combobox().inputEL?.nativeElement.focus();
    }

    writeValue(value: string | null) {
        this.value.set(value ?? '');
    }
    registerOnChange(fn: (value: string) => void) {
        this.onChange = fn;
    }
    registerOnTouched(fn: () => void) {
        this.onTouched = fn;
    }
    setDisabledState(disabled: boolean) {
        this.disabled.set(disabled);
    }
}
