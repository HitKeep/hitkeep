import { ChangeDetectionStrategy, Component, computed, inject, signal, effect, input } from '@angular/core';

import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { compatForm } from '@angular/forms/signals/compat';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputNumberModule } from '@openng/optimus-ui/inputnumber';
import { SiteService } from '@features/sites/services/site.service';
import { SettingsCard } from '@features/settings/components/settings-card';
import { finalize } from 'rxjs';
import { Site } from '@models/analytics.types';
import { canManageSiteRetention } from '@features/sites/site-settings-section';
import { AccessService } from '@services/access.service';
import { UserProfileService } from '@services/user-profile.service';

@Component({
    selector: 'app-site-retention-settings',
    standalone: true,
    imports: [ReactiveFormsModule, ButtonModule, InputNumberModule, SettingsCard, TranslocoPipe],
    template: `
        @if (canManageRetention()) {
            <div class="site-settings-stack">
                <app-settings-card [title]="'sites.retention.infoTitle' | transloco" [subtitle]="'sites.retention.infoDescription' | transloco" icon="pi pi-history">
                    <div settings-card-body class="site-settings-field">
                        <label for="retentionDays">{{ 'sites.retention.periodLabel' | transloco }} · {{ minDays }}–{{ maxDays }}</label>
                        <div class="site-settings-inline-control site-settings-inline-control--retention">
                            <p-inputnumber
                                inputId="retentionDays"
                                [formControl]="retentionForm.retentionDays().control()"
                                [readonly]="saving()"
                                [invalid]="retentionForm.retentionDays().dirty() && validDays() === null"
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
        } @else {
            <p role="status">{{ (site() ? 'sites.settings.notices.sectionUnavailable' : 'sites.settings.notices.siteUnavailable') | transloco }}</p>
        }
    `,
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SiteRetentionSettings {
    site = input.required<Site | null>();
    private readonly siteService = inject(SiteService);
    private readonly access = inject(AccessService);
    private readonly profile = inject(UserProfileService).profile;
    protected readonly canManageRetention = computed(() => canManageSiteRetention(this.site(), this.profile()?.id, this.access));

    // InputNumber clamps min/max on blur, even for an untouched policy outside the editor's range.
    protected readonly minDays = 1;
    protected readonly maxDays = 3650;
    private readonly retentionFormModel = signal({
        retentionDays: new FormControl<number | null>(365)
    });
    protected readonly retentionForm = compatForm(this.retentionFormModel);
    protected readonly validDays = computed(() => {
        const days = this.retentionForm.retentionDays().value();
        return days !== null && Number.isInteger(days) && days >= this.minDays && days <= this.maxDays ? days : null;
    });
    protected readonly saving = signal(false);
    protected readonly saveFailed = signal(false);

    constructor() {
        effect(() => {
            const site = this.canManageRetention() ? this.site() : null;
            this.retentionForm
                .retentionDays()
                .control()
                .reset(site?.data_retention_days ?? 365);
            this.saveFailed.set(false);
        });
    }

    protected canSave() {
        const days = this.validDays();
        return this.canManageRetention() && !this.saving() && days !== null && days !== (this.site()?.data_retention_days ?? 365);
    }

    protected savePolicy() {
        const site = this.site();
        const days = this.validDays();
        if (!site || days === null || !this.canSave()) return;
        this.saving.set(true);
        this.saveFailed.set(false);
        this.siteService
            .updateSiteRetention(site.id, days)
            .pipe(finalize(() => this.saving.set(false)))
            .subscribe({
                error: () => {
                    if (this.canManageRetention() && this.site()?.id === site.id) this.saveFailed.set(true);
                }
            });
    }
}
