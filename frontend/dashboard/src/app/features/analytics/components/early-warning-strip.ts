import { HttpClient } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { switchMap, timer } from 'rxjs';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { AskAIControlService } from '@features/ask-ai/ask-ai-control.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';

interface Warning {
    status: string;
    observed: number;
    expected: number;
    driver?: string;
    driver_delta?: number;
}

@Component({
    selector: 'app-early-warning-strip',
    imports: [ButtonModule, MessageModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: ` @if (warning(); as w) {
        <p-message [severity]="severity()" [icon]="icon()" styleClass="mb-4 w-full" role="status">
            <div class="flex w-full flex-wrap items-center justify-between gap-2">
                <span class="text-sm">
                    <strong class="font-semibold">{{ 'dashboard.alerts.' + w.status | transloco }}</strong>
                    · {{ 'dashboard.alerts.counts' | transloco: { observed: number().format(w.observed), expected: number().format(w.expected) } }}
                    @if (w.driver) {
                        · <span class="font-medium">{{ w.driver }}</span> ({{ delta().format(w.driver_delta ?? 0) }})
                    }
                </span>
                <div class="flex flex-wrap items-center gap-1.5">
                    @if (w.driver) {
                        <p-button type="button" size="small" severity="secondary" [outlined]="true" styleClass="cursor-pointer" [label]="'dashboard.alerts.filter' | transloco" (onClick)="filter.emit(w.driver)" />
                    }
                    @if (bootstrap.status()?.ask_ai?.enabled) {
                        <p-button type="button" size="small" severity="secondary" [text]="true" icon="pi pi-sparkles" styleClass="cursor-pointer" [label]="'askAi.title' | transloco" (onClick)="ai.requestOpen()" />
                    }
                </div>
            </div>
        </p-message>
    }`
})
export class EarlyWarningStrip {
    readonly site = input.required<string>();
    readonly filter = output<string>();
    protected readonly bootstrap = inject(DashboardBootstrapService);
    protected readonly ai = inject(AskAIControlService);
    private readonly http = inject(HttpClient);
    private readonly lang = injectActiveLang();
    protected readonly number = computed(() => new Intl.NumberFormat(localeForLanguage(this.lang())));
    protected readonly delta = computed(() => new Intl.NumberFormat(localeForLanguage(this.lang()), { signDisplay: 'always' }));
    private readonly report = rxResource({ params: () => this.site(), stream: ({ params }) => timer(0, 3600000).pipe(switchMap(() => this.http.get<Warning>(`/api/sites/${params}/early-warning`))) });
    protected readonly warning = computed(() => {
        const w = this.report.hasValue() ? this.report.value() : null;
        return w && ['spike', 'drop', 'outage'].includes(w.status) ? w : null;
    });
    protected readonly severity = computed<'error' | 'warn' | 'info'>(() => {
        const status = this.warning()?.status;
        if (status === 'outage') return 'error';
        if (status === 'drop') return 'warn';
        return 'info';
    });
    protected readonly icon = computed(() => {
        const status = this.warning()?.status;
        if (status === 'outage') return 'pi pi-times-circle';
        if (status === 'drop') return 'pi pi-exclamation-triangle';
        return 'pi pi-chart-line';
    });
}
