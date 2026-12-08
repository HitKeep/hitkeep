import { ChangeDetectionStrategy, Component, DestroyRef, inject, input, output } from '@angular/core';
import { DEFAULT_RANGE_OPTIONS, RangeOption, RangeSelectEvent, RangeToolbar } from '@components/range-toolbar/range-toolbar';
import { Button } from '@openng/optimus-ui/button';
import { TranslocoPipe } from '@jsverse/transloco';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';

@Component({
    selector: 'app-report-range-toolbar',
    imports: [RangeToolbar, Button, TranslocoPipe],
    template: `
        <app-range-toolbar
            [timeRanges]="timeRanges()"
            [selectedRange]="selectedRange()"
            [customRangeDates]="customRangeDates()"
            [loading]="loading()"
            [showComparison]="showComparison()"
            [comparison]="reportRange.comparison()"
            (comparisonChange)="reportRange.comparison.set($event)"
            (rangeChange)="selectRange($event)"
            (refresh)="refresh.emit()"
        >
            <div toolbar-right class="contents">
                @if (reportRange.preZoom()) {
                    <p-button type="button" size="small" severity="secondary" variant="text" [label]="'chartZoom.reset' | transloco" (onClick)="reportRange.resetZoom()" />
                }
                <ng-content select="[toolbar-right]" />
            </div>
        </app-range-toolbar>
    `,
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ReportRangeToolbar {
    protected readonly reportRange = inject(ReportRangePreferencesService);

    readonly timeRanges = input<RangeOption[]>(DEFAULT_RANGE_OPTIONS);
    readonly showComparison = input(false);
    readonly loading = input(false);

    readonly rangeChange = output<RangeSelectEvent>();
    readonly refresh = output<void>();

    protected readonly selectedRange = this.reportRange.selectedRange;
    protected readonly customRangeDates = this.reportRange.customRangeDates;

    constructor() {
        this.reportRange.toolbar.set(this);
        inject(DestroyRef).onDestroy(() => {
            if (this.reportRange.toolbar() === this) this.reportRange.toolbar.set(null);
        });
    }

    selectRange(event: RangeSelectEvent): void {
        this.reportRange.selectRange(event);
        this.rangeChange.emit(event);
    }
}
