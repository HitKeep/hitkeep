import { ChangeDetectionStrategy, Component, inject, signal, effect, input } from '@angular/core';

import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { compatForm } from '@angular/forms/signals/compat';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';
import { SiteService } from '@features/sites/services/site.service';
import { SettingsCard } from '@features/settings/components/settings-card';
import { finalize } from 'rxjs';
import { Site } from '@models/analytics.types';

@Component({
    selector: 'app-site-retention-settings',
    standalone: true,
    imports: [ReactiveFormsModule, ButtonModule, InputNumberModule, SettingsCard, TranslocoPipe],
    template: `
        <div class="site-settings-stack">
            <app-settings-card [title]="'sites.retention.infoTitle' | transloco" [subtitle]="'sites.retention.infoDescription' | transloco" icon="pi pi-history">
                <div settings-card-body class="site-settings-field">
                    <label for="retentionDays">{{ 'sites.retention.periodLabel' | transloco }}</label>
                    <div class="site-settings-inline-control site-settings-inline-control--retention">
                        <p-inputnumber
                            inputId="retentionDays"
                            [formControl]="retentionForm.retentionDays().control()"
                            [readonly]="saving()"
                            [min]="1"
                            [max]="3650"
                            [showButtons]="true"
                            buttonLayout="horizontal"
                            spinnerMode="horizontal"
                            decrementButtonClass="p-button-secondary"
                            incrementButtonClass="p-button-secondary"
                            incrementButtonIcon="pi pi-plus"
                            decrementButtonIcon="pi pi-minus"
                            styleClass="site-settings-number-input"
                        />
                        <span class="site-settings-field-hint">{{ 'sites.retention.hotDataSuffix' | transloco }}</span>
                    </div>
                    <small class="site-settings-field-hint">{{ 'sites.retention.defaultHint' | transloco }}</small>
                    @if (saveFailed()) {
                        <small class="text-red-500" role="alert">{{ 'common.saveFailed' | transloco }}</small>
                    }
                </div>
                <p-button settings-card-footer styleClass="site-settings-action-btn" [label]="'sites.retention.savePolicy' | transloco" icon="pi pi-check" (onClick)="savePolicy()" [loading]="saving()" [disabled]="!canSave()" />
            </app-settings-card>
        </div>
    `,
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SiteRetentionSettings {
    site = input.required<Site | null>();
    private siteService = inject(SiteService);

    private readonly retentionFormModel = signal({
        retentionDays: new FormControl(365, { nonNullable: true })
    });
    protected readonly retentionForm = compatForm(this.retentionFormModel);
    protected readonly saving = signal(false);
    protected readonly saveFailed = signal(false);

    constructor() {
        effect(() => {
            const site = this.site();
            if (site) {
                const days = site.data_retention_days ?? 365;
                this.retentionForm.retentionDays().control().reset(days);
                this.saveFailed.set(false);
            }
        });
    }

    protected canSave() {
        const days = this.retentionForm.retentionDays().value();
        return !this.saving() && Number.isInteger(days) && days >= 1 && days <= 3650 && days !== (this.site()?.data_retention_days ?? 365);
    }

    protected savePolicy() {
        const site = this.site();
        if (!site || !this.canSave()) return;
        this.saving.set(true);
        this.saveFailed.set(false);
        this.siteService
            .updateSiteRetention(site.id, this.retentionForm.retentionDays().value())
            .pipe(finalize(() => this.saving.set(false)))
            .subscribe({
                error: () => {
                    if (this.site()?.id === site.id) this.saveFailed.set(true);
                }
            });
    }
}
