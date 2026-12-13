import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, output } from '@angular/core';
import { DEFAULT_RANGE_OPTIONS, RangeOption, RangeSelectEvent, RangeToolbar } from '@components/range-toolbar/range-toolbar';
import { ReportRangePreferencesService, type ReportRangeSelection } from '@services/report-range-preferences.service';

@Component({
    selector: 'app-report-range-toolbar',
    imports: [RangeToolbar],
    template: `
        <app-range-toolbar
            [timeRanges]="timeRanges()"
            [selectedRange]="selectedRange()"
            [customRangeDates]="customRangeDates()"
            [dateOnly]="!!calendarSelection()"
            [calendarHint]="calendarHint()"
            [loading]="loading()"
            [showComparison]="showComparison()"
            [comparison]="reportRange.comparison()"
            (comparisonChange)="reportRange.comparison.set($event)"
            (rangeChange)="selectRange($event)"
            (refresh)="refresh.emit()"
        >
            <div toolbar-right class="contents">
                <ng-content select="[toolbar-right]" />
            </div>
        </app-range-toolbar>
    `,
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ReportRangeToolbar {
    protected readonly reportRange = inject(ReportRangePreferencesService);

    readonly timeRanges = input<RangeOption[]>(DEFAULT_RANGE_OPTIONS);
    // A calendar report owns its date links and leaves shared instant preferences intact.
    readonly calendarSelection = input<ReportRangeSelection>();
    readonly calendarHint = input<string>();
    readonly showComparison = input(false);
    readonly loading = input(false);

    readonly rangeChange = output<RangeSelectEvent>();
    readonly refresh = output<void>();

    protected readonly selectedRange = computed(() => this.calendarSelection()?.range ?? this.reportRange.selectedRange());
    protected readonly customRangeDates = computed(() => {
        const calendar = this.calendarSelection();
        return calendar ? calendar.customRangeDates : this.reportRange.customRangeDates();
    });

    constructor() {
        this.reportRange.toolbar.set(this);
        inject(DestroyRef).onDestroy(() => {
            if (this.reportRange.toolbar() === this) this.reportRange.toolbar.set(null);
        });
    }

    selectRange(event: RangeSelectEvent): void {
        if (!this.calendarSelection()) this.reportRange.selectRange(event);
        this.rangeChange.emit(event);
    }
}
