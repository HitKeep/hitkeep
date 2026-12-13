import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, inject, input } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { catchError, map, of, throwError } from 'rxjs';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { Ga4Views, ImportJob, ImportsService } from '@services/imports.service';

function count(value: string): bigint {
    if (typeof value !== 'string' || !/^\d{1,19}$/.test(value)) throw new Error('Invalid GA4 count');
    return BigInt(value);
}

function parseViews(response: Ga4Views) {
    const days = response.days.map(({ date, views }) => ({ date, views: count(views) }));
    if (!days.length) return null;
    const total = count(response.total_views);
    const peak = days.reduce((max, day) => (day.views > max ? day.views : max), 0n);
    return { days, total, peak, zone: response.time_zone, partial: response.partial };
}

@Component({
    selector: 'app-ga4-history',
    host: { class: 'block' },
    imports: [ButtonModule, MessageModule, TranslocoPipe],
    templateUrl: './ga4-history.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class Ga4History {
    readonly job = input.required<ImportJob>();
    private readonly imports = inject(ImportsService);
    private readonly language = injectActiveLang();
    protected readonly views = rxResource({
        params: () => {
            const job = this.job();
            return job.provider === 'ga4' && job.status === 'completed' ? { site: job.site_id, id: job.id } : undefined;
        },
        stream: ({ params }) =>
            this.imports.ga4Views(params.site, params.id).pipe(
                map(parseViews),
                catchError((error: unknown) => (error instanceof HttpErrorResponse && error.status === 404 ? of(null) : throwError(() => error)))
            )
    });
    protected readonly series = computed(() => {
        if (this.views.isLoading() || !this.views.hasValue()) return null;
        const data = this.views.value();
        if (!data) return null;

        // Retention may have removed earlier days. Only the returned dates and
        // total describe this series. The manifest describes the initial import.
        const format = new Intl.NumberFormat(localeForLanguage(this.language()));
        return {
            start: data.days[0].date,
            end: data.days[data.days.length - 1].date,
            zone: data.zone,
            partial: data.partial,
            total: format.format(data.total),
            days: data.days.map(({ date, views }) => ({
                date,
                views: format.format(views),
                width: data.peak === 0n ? 0 : Number((views * 10000n) / data.peak) / 100
            }))
        };
    });
}
