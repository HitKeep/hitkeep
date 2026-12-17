import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { Router } from '@angular/router';
import { finalize } from 'rxjs';
import { TranslocoPipe } from '@jsverse/transloco';

import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { Site } from '@models/analytics.types';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { AccessService } from '@services/access.service';
import { SiteService, SiteStatsResetResponse } from '@features/sites/services/site.service';
import { NavigationNoticeService } from '@services/navigation-notice.service';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { SettingsCard } from '@features/settings/components/settings-card';

type SiteDangerAction = 'reset' | 'delete';

@Component({
    selector: 'app-site-danger-zone',
    standalone: true,
    imports: [ButtonModule, DialogShell, FormsModule, InputTextModule, MessageModule, SettingsCard, TranslocoPipe],
    template: `
        <div class="site-settings-stack">
            @if (canDeleteSite()) {
                <app-settings-card [title]="'sites.danger.resetTitle' | transloco" [subtitle]="'sites.danger.resetDescription' | transloco" icon="pi pi-refresh" tone="danger">
                    @if (resetSuccess() || resetError()) {
                        <div settings-card-body class="grid gap-3">
                            @if (resetSuccess()) {
                                <p-message severity="success">
                                    {{ 'sites.danger.resetSuccess' | transloco: { rows: resetSuccess()?.rows_cleared ?? 0, imports: resetSuccess()?.imports_marked_deleted ?? 0 } }}
                                </p-message>
                            }
                            @if (resetError()) {
                                <p-message severity="error">{{ resetError() | transloco }}</p-message>
                            }
                        </div>
                    }
                    <p-button
                        settings-card-footer
                        styleClass="site-settings-danger-action"
                        [label]="'sites.danger.resetAction' | transloco"
                        icon="pi pi-refresh"
                        severity="danger"
                        [disabled]="isBusy()"
                        [loading]="isResetting()"
                        (onClick)="openConfirmDialog('reset')"
                    />
                </app-settings-card>
                <app-settings-card [title]="'sites.danger.deleteTitle' | transloco" [subtitle]="'sites.danger.deleteDescription' | transloco" icon="pi pi-trash" tone="danger">
                    @if (deleteError()) {
                        <div settings-card-body>
                            <p-message severity="error">{{ deleteError() | transloco }}</p-message>
                        </div>
                    }
                    <p-button
                        settings-card-footer
                        styleClass="site-settings-danger-action"
                        [label]="'sites.danger.deleteAction' | transloco"
                        icon="pi pi-trash"
                        severity="danger"
                        [disabled]="isBusy()"
                        [loading]="isDeleting()"
                        (onClick)="openConfirmDialog('delete')"
                    />
                </app-settings-card>
            }

            <app-dialog-shell
                [title]="confirmTitleKey() | transloco"
                [visible]="confirmDialogVisible()"
                [busy]="isBusy()"
                role="alertdialog"
                [secondaryLabel]="'common.actions.cancel' | transloco"
                [primaryLabel]="confirmActionKey() | transloco"
                primarySeverity="danger"
                [primaryDisabled]="!canSubmitConfirm()"
                [primaryLoading]="isBusy()"
                (visibleChange)="onConfirmDialogVisibleChange($event)"
                (primaryAction)="runConfirmedAction()"
            >
                @if (site(); as activeSite) {
                    <div class="site-settings-field">
                        <p id="site-danger-confirm-instruction">{{ confirmMessageKey() | transloco: { domain: activeSite.domain } }}</p>
                        <input
                            id="site-danger-confirm"
                            pInputText
                            class="w-full"
                            [ngModel]="confirmValue()"
                            (ngModelChange)="confirmValue.set($event)"
                            [placeholder]="activeSite.domain"
                            aria-labelledby="site-danger-confirm-instruction"
                            autocomplete="off"
                        />
                        @if (pendingAction() === 'reset') {
                            <small class="site-settings-field-hint">{{ 'sites.danger.resetConfirmHint' | transloco }}</small>
                        }
                    </div>
                }
            </app-dialog-shell>
        </div>
    `,
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SiteDangerZone {
    private access = inject(AccessService);
    private siteService = inject(SiteService);
    private router = inject(Router);
    private navigationNotice = inject(NavigationNoticeService);

    site = input.required<Site | null>();
    protected isDeleting = signal(false);
    protected isResetting = signal(false);
    protected pendingAction = signal<SiteDangerAction | null>(null);
    protected confirmValue = signal('');
    protected resetSuccess = signal<SiteStatsResetResponse | null>(null);
    protected resetError = signal<string | null>(null);
    protected deleteError = signal<string | null>(null);
    protected canDeleteSite = computed(() => {
        const site = this.site();
        if (!site) return false;
        return this.access.canSite(site.id, SITE_CAPABILITIES.delete);
    });
    protected isBusy = computed(() => this.isDeleting() || this.isResetting());
    protected confirmDialogVisible = computed(() => this.pendingAction() !== null);
    protected confirmDomain = computed(() => this.site()?.domain ?? '');
    protected canSubmitConfirm = computed(() => {
        const domain = this.confirmDomain();
        return domain.length > 0 && this.confirmValue().trim().toLowerCase() === domain.toLowerCase();
    });
    protected confirmTitleKey = computed(() => {
        switch (this.pendingAction()) {
            case 'reset':
                return 'sites.danger.resetConfirmTitle';
            case 'delete':
                return 'sites.danger.deleteConfirmTitle';
            default:
                return '';
        }
    });
    protected confirmMessageKey = computed(() => {
        switch (this.pendingAction()) {
            case 'reset':
                return 'sites.danger.resetConfirmMessage';
            case 'delete':
                return 'sites.danger.deleteConfirmMessage';
            default:
                return '';
        }
    });
    protected confirmActionKey = computed(() => {
        switch (this.pendingAction()) {
            case 'reset':
                return 'sites.danger.resetAction';
            case 'delete':
                return 'sites.danger.deleteAction';
            default:
                return '';
        }
    });

    constructor() {
        effect(() => {
            const site = this.site();
            if (site) {
                this.confirmValue.set('');
                this.pendingAction.set(null);
                this.resetSuccess.set(null);
                this.resetError.set(null);
                this.deleteError.set(null);
            }
        });
    }

    protected openConfirmDialog(action: SiteDangerAction) {
        if (this.isBusy()) return;
        this.confirmValue.set('');
        this.pendingAction.set(action);
    }

    protected onConfirmDialogVisibleChange(visible: boolean) {
        if (!visible && !this.isBusy()) {
            this.pendingAction.set(null);
            this.confirmValue.set('');
        }
    }

    protected runConfirmedAction() {
        if (!this.canSubmitConfirm()) return;
        switch (this.pendingAction()) {
            case 'reset':
                this.resetStats();
                return;
            case 'delete':
                this.deleteSite();
                return;
        }
    }

    deleteSite() {
        const site = this.site();
        if (!site || this.isDeleting()) return;
        if (!this.canSubmitConfirm()) return;

        this.isDeleting.set(true);
        this.deleteError.set(null);
        this.siteService
            .deleteSite(site.id)
            .pipe(finalize(() => this.isDeleting.set(false)))
            .subscribe({
                next: () => {
                    this.pendingAction.set(null);
                    this.confirmValue.set('');
                    void this.router.navigate(['/overview']).then((navigated) => {
                        if (navigated) this.navigationNotice.show('sites.settings.notices.siteDeleted');
                    });
                },
                error: () => this.deleteError.set('sites.danger.deleteFailed')
            });
    }

    resetStats() {
        const site = this.site();
        if (!site || this.isResetting()) return;
        if (!this.canSubmitConfirm()) return;

        const confirmDomain = this.confirmValue().trim();
        this.isResetting.set(true);
        this.resetSuccess.set(null);
        this.resetError.set(null);
        this.siteService
            .resetSiteStats(site.id, confirmDomain)
            .pipe(finalize(() => this.isResetting.set(false)))
            .subscribe({
                next: (result) => {
                    this.resetSuccess.set(result);
                    this.pendingAction.set(null);
                    this.confirmValue.set('');
                    this.siteService.loadSites();
                },
                error: () => this.resetError.set('sites.danger.resetFailed')
            });
    }
}
