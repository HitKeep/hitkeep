import { ChangeDetectionStrategy, Component, DestroyRef, inject, input, signal } from '@angular/core';
import { rxResource, takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { DOCUMENT } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CheckboxModule } from '@openng/optimus-ui/checkbox';
import { InputText } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { RadioButtonModule } from '@openng/optimus-ui/radiobutton';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { TagModule } from '@openng/optimus-ui/tag';
import { finalize, switchMap, tap } from 'rxjs';
import { SettingsCard } from '@features/settings/components/settings-card';
import { CloudService, type DpaDetails, type DpaAgreement } from '@services/cloud.service';
import { injectActiveLang } from '@core/i18n/active-lang';

@Component({
    selector: 'app-team-dpa-card',
    imports: [ButtonModule, CheckboxModule, InputText, MessageModule, RadioButtonModule, SkeletonModule, TagModule, FormsModule, TranslocoPipe, SettingsCard],
    templateUrl: './team-dpa-card.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class TeamDpaCard {
    protected readonly plansHref = inject(DOCUMENT).location.pathname + '#team-plan-comparison-title';
    readonly teamId = input.required<string>();
    readonly plan = input<string>();
    protected readonly locale = inject(TranslocoLocaleService);
    private readonly activeLang = injectActiveLang();
    private readonly cloud = inject(CloudService);
    private readonly destroy = inject(DestroyRef);
    protected readonly state = rxResource({
        params: () => ({ team: this.teamId(), plan: this.plan() }),
        stream: ({ params }) => this.cloud.dpaState(params.team)
    });
    protected readonly busy = signal(false);
    protected readonly failed = signal(false);
    protected readonly editing = signal(false);
    protected readonly fields = ['company_name', 'street', 'postal_code', 'city', 'country', 'contact_name'] as const;
    protected details: DpaDetails = { company_name: '', street: '', postal_code: '', city: '', country: '', contact_name: '', language: this.activeLang() === 'de' ? 'de' : 'en' };
    protected acceptedRevision: string | null = null;

    protected edit(a: DpaAgreement) {
        for (const field of this.fields) this.details[field] = a[field];
        this.details.language = a.language;
        this.acceptedRevision = null;
        this.editing.set(true);
    }

    protected issue(version: string, revision: string) {
        if (!revision || this.acceptedRevision !== revision || this.busy()) return;
        const team = this.teamId();
        this.busy.set(true);
        this.failed.set(false);
        this.cloud
            .acceptDpa(team, this.details, version, revision)
            .pipe(
                tap(() => {
                    this.editing.set(false);
                    this.acceptedRevision = null;
                    this.state.reload();
                }),
                switchMap((a) => this.cloud.downloadDpa(team, a.id)),
                finalize(() => this.busy.set(false)),
                takeUntilDestroyed(this.destroy)
            )
            .subscribe({
                error: (err: unknown) => {
                    this.failed.set(true);
                    if (err instanceof HttpErrorResponse && err.status === 409) {
                        this.acceptedRevision = null;
                        this.state.reload();
                    }
                }
            });
    }

    protected download(a: DpaAgreement) {
        if (this.busy()) return;
        this.busy.set(true);
        this.failed.set(false);
        this.cloud
            .downloadDpa(this.teamId(), a.id)
            .pipe(
                finalize(() => this.busy.set(false)),
                takeUntilDestroyed(this.destroy)
            )
            .subscribe({ error: () => this.failed.set(true) });
    }

    protected date(value: string) {
        this.activeLang();
        return this.locale.localizeDate(new Date(value), undefined, { dateStyle: 'medium', timeZone: 'UTC' });
    }
}
