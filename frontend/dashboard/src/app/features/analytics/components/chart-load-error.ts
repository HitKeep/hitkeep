import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';

@Component({
    selector: 'app-chart-load-error',
    changeDetection: ChangeDetectionStrategy.OnPush,
    imports: [ButtonModule, TranslocoPipe],
    host: { class: 'mb-3 flex flex-wrap items-center gap-3 rounded-lg border border-surface bg-[var(--p-content-background)] p-3' },
    template: `
        <p role="alert" class="min-w-0 flex-1 basis-48 text-sm">
            <i class="pi pi-exclamation-triangle me-2 text-muted-color" aria-hidden="true"></i>
            @if (retainedPeriod(); as period) {
                {{ 'common.report.retained' | transloco: { period } }}
            } @else {
                {{ 'common.seriesLoadFailed' | transloco }}
            }
        </p>
        <p-button [label]="'common.actions.retry' | transloco" size="small" [outlined]="true" [loading]="loading()" (onClick)="retry.emit()" />
    `
})
export class ChartLoadError {
    readonly retainedPeriod = input.required<string | null>();
    readonly loading = input.required<boolean>();
    readonly retry = output<void>();
}
