import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { TranslocoPipe } from '@jsverse/transloco';
import { SelectModule } from '@openng/optimus-ui/select';

export interface ConversionSubjectOption {
    label: string;
    value: string | null;
}

@Component({
    selector: 'app-conversion-subject-card',
    standalone: true,
    imports: [ReactiveFormsModule, SelectModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'hk-report-filter-bar mb-6 block' },
    template: `
        <div class="flex flex-wrap items-center gap-x-4 gap-y-2">
            <label [id]="headingId()" [for]="controlId()" class="text-sm font-medium">{{ labelKey() | transloco }}</label>
            <p-select
                [inputId]="controlId()"
                [ariaLabelledBy]="headingId()"
                [options]="options()"
                [formControl]="control()"
                optionLabel="label"
                optionValue="value"
                size="small"
                [filter]="true"
                filterBy="label"
                [filterPlaceholder]="'common.searchPlaceholder' | transloco"
                [ariaFilterLabel]="labelKey() | transloco"
                [resetFilterOnHide]="true"
                [checkmark]="true"
                [showClear]="true"
                appendTo="body"
                class="w-full sm:w-64"
                (onChange)="subjectChanged.emit($event.value)"
            />
            <span class="min-w-0 break-words text-sm text-muted-color md:flex-1 md:truncate" [title]="description()">{{ description() }}</span>
        </div>
    `
})
export class ConversionSubjectCard {
    labelKey = input.required<string>();
    description = input.required<string>();
    options = input.required<ConversionSubjectOption[]>();
    control = input.required<FormControl<string | null>>();
    controlId = input.required<string>();
    headingId = input.required<string>();

    subjectChanged = output<string | null>();
}
