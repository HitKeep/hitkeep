import { reportFilterParams, type FilterRule } from '@core/analytics/filter-rules';
import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { type ReportWindow, reportWindowBounds } from '@components/range-toolbar/range-options';
import { isTransientReportError } from '@core/analytics/transient-report-error';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import type { VisibleTimePage } from '@models/analytics.types';

interface VisibleTimeScope {
    siteId: string;
    window: ReportWindow;
    filters: FilterRule<string>[];
    subject: { kind: 'goal' | 'funnel'; id: string } | null;
}

@Component({
    selector: 'app-visible-time-report',
    imports: [ButtonModule, TranslocoPipe],
    templateUrl: './visible-time-report.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class VisibleTimeReport {
    readonly scope = input.required<VisibleTimeScope>();
    readonly refreshKey = input(0);
    protected readonly open = signal(false);

    private readonly activeLang = injectActiveLang();
    private readonly locale = computed(() => localeForLanguage(this.activeLang()));
    protected readonly seconds = computed(() => new Intl.NumberFormat(this.locale(), { style: 'unit', unit: 'second', maximumFractionDigits: 3 }));
    protected readonly counts = computed(() => new Intl.NumberFormat(this.locale()));

    private readonly http = inject(HttpClient);
    protected readonly report = rxResource({
        params: () => (this.open() ? this.scope() : undefined),
        stream: ({ params: { siteId, window, filters, subject } }) =>
            this.http.get<VisibleTimePage[]>(`/api/sites/${siteId}/visible-time`, {
                params: reportFilterParams(filters).appendAll({
                    ...reportWindowBounds(window),
                    ...(subject ? { [`${subject.kind}_id`]: subject.id } : {})
                })
            })
    });

    protected readonly forbidden = computed(() => {
        const error = this.report.error();
        return error instanceof HttpErrorResponse && (error.status === 401 || error.status === 403);
    });

    constructor() {
        let lastRefresh = 0;
        effect(() => {
            const key = this.refreshKey();
            if (key === lastRefresh || this.report.isLoading()) return;
            lastRefresh = key;
            if (this.report.hasValue() || isTransientReportError(this.report.error())) this.report.reload();
        });
    }
}
