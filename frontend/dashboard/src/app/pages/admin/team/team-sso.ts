import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { FormField, form, maxLength, pattern, required } from '@angular/forms/signals';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';
import { TextareaModule } from '@openng/optimus-ui/textarea';
import { ToggleSwitchModule } from '@openng/optimus-ui/toggleswitch';

import { injectActiveLang } from '@core/i18n/active-lang';
import { CopyControl } from '@components/copy-control/copy-control';
import { TeamSSOConfig, UpdateTeamSSORequest } from '@models/analytics.types';
import { SettingsCard } from '@features/settings/components/settings-card';
import { TeamService } from '@services/team.service';

interface TeamSSOFormModel {
    issuerURL: string;
    clientID: string;
    clientSecret: string;
    allowedDomains: string;
    emailClaim: string;
    displayNameClaim: string;
    autoProvision: boolean;
    enabled: boolean;
}

const EMPTY_SSO_FORM: TeamSSOFormModel = {
    issuerURL: '',
    clientID: '',
    clientSecret: '',
    allowedDomains: '',
    emailClaim: 'email',
    displayNameClaim: 'name',
    autoProvision: false,
    enabled: false
};

@Component({
    selector: 'app-team-sso',
    imports: [TranslocoPipe, FormsModule, FormField, InputTextModule, ButtonModule, MessageModule, TagModule, TextareaModule, ToggleSwitchModule, SettingsCard, CopyControl],
    templateUrl: './team-sso.html',
    host: {
        class: 'block'
    },
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class TeamSSOPage {
    private readonly destroyRef = inject(DestroyRef);
    protected readonly teamService = inject(TeamService);
    protected readonly team = this.teamService.activeTeam;
    protected readonly docsURL = 'https://hitkeep.com/guides/security/single-sign-on/';

    protected readonly model = signal<TeamSSOFormModel>({ ...EMPTY_SSO_FORM });
    protected readonly ssoForm = form(this.model, (schema) => {
        required(schema.issuerURL);
        pattern(schema.issuerURL, /^https:\/\/[^\s]+$/);
        maxLength(schema.issuerURL, 2048);
        required(schema.clientID);
        maxLength(schema.clientID, 512);
        required(schema.allowedDomains);
        required(schema.emailClaim);
        pattern(schema.emailClaim, /^[A-Za-z_][A-Za-z0-9_.-]{0,127}$/);
        required(schema.displayNameClaim);
        pattern(schema.displayNameClaim, /^[A-Za-z_][A-Za-z0-9_.-]{0,127}$/);
    });
    protected readonly callbackURL = signal('');
    protected readonly clientSecretConfigured = signal(false);
    private readonly activeLanguage = injectActiveLang();
    protected readonly savedConfig = signal<TeamSSOConfig | null>(null);
    protected readonly persistedEnabled = computed(() => this.savedConfig()?.enabled ?? false);
    protected readonly deadline = computed(() => {
        const date = this.savedConfig()?.required_from;
        return date ? new Intl.DateTimeFormat(this.activeLanguage(), { dateStyle: 'medium', timeStyle: 'short' }).format(new Date(date)) : '';
    });
    protected readonly isChangingPolicy = signal(false);
    protected readonly policyErrorKey = signal('');
    protected readonly isLoading = signal(false);
    protected readonly isSaving = signal(false);
    protected readonly isTesting = signal(false);
    protected readonly loadErrorKey = signal('');
    protected readonly saveSuccessKey = signal('');
    protected readonly saveErrorKey = signal('');
    protected readonly testSuccessKey = signal('');
    protected readonly testErrorKey = signal('');
    protected readonly canSave = computed(
        () => !this.deadline() && !this.isChangingPolicy() && !this.isLoading() && !this.isSaving() && !this.isTesting() && !this.ssoForm().invalid() && (this.clientSecretConfigured() || this.model().clientSecret.trim().length > 0)
    );

    constructor() {
        effect((onCleanup) => {
            const teamID = this.team()?.id;
            if (!teamID) {
                this.applyConfig(null);
                return;
            }
            this.applyConfig(null);
            this.isChangingPolicy.set(false);
            this.isSaving.set(false);
            this.isTesting.set(false);
            this.isLoading.set(true);
            this.loadErrorKey.set('');
            this.saveSuccessKey.set('');
            this.saveErrorKey.set('');
            this.testSuccessKey.set('');
            this.testErrorKey.set('');
            const subscription = this.teamService
                .getTeamSSO(teamID)
                .pipe(takeUntilDestroyed(this.destroyRef))
                .subscribe({
                    next: (config) => {
                        this.applyConfig(config);
                        this.isLoading.set(false);
                    },
                    error: () => {
                        this.isLoading.set(false);
                        this.loadErrorKey.set('admin.team.sso.errors.loadFailed');
                    }
                });
            onCleanup(() => subscription.unsubscribe());
        });
    }

    protected saveSettings(): void {
        if (this.isSaving() || this.isChangingPolicy() || this.deadline()) {
            return;
        }
        if (this.ssoForm().invalid()) {
            this.touchRequiredFields();
            return;
        }
        const teamID = this.team()?.id;
        if (!teamID) {
            return;
        }

        this.saveSuccessKey.set('');
        this.saveErrorKey.set('');
        this.isSaving.set(true);
        this.teamService.updateTeamSSO(teamID, this.requestPayload()).subscribe({
            next: (config) => {
                if (this.team()?.id !== teamID) return;
                this.applyConfig(config);
                this.isSaving.set(false);
                this.saveSuccessKey.set('admin.team.sso.saveSuccess');
            },
            error: (err) => {
                if (this.team()?.id !== teamID) return;
                this.isSaving.set(false);
                this.saveErrorKey.set(err?.error?.code === 'domain_conflict' ? 'admin.team.sso.errors.domainConflict' : 'admin.team.sso.errors.saveFailed');
            }
        });
    }

    protected changePolicy(): void {
        const teamID = this.team()?.id;
        if (!teamID || !this.persistedEnabled() || this.isChangingPolicy() || this.isSaving()) return;
        this.policyErrorKey.set('');
        this.isChangingPolicy.set(true);
        this.teamService
            .setTeamSSORequired(teamID, !this.deadline())
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (config) => {
                    if (this.team()?.id !== teamID) return;
                    this.applyConfig(config);
                    this.isChangingPolicy.set(false);
                },
                error: (err) => {
                    if (this.team()?.id !== teamID) return;
                    this.isChangingPolicy.set(false);
                    const errors: Record<string, string> = {
                        sso_sign_in_required: 'admin.team.sso.policy.login',
                        sso_dns_unverified: 'admin.team.sso.policy.dnsError',
                        sso_domain_mismatch: 'admin.team.sso.policy.domainError',
                        discovery_failed: 'admin.team.sso.errors.testFailed'
                    };
                    this.policyErrorKey.set(errors[err?.error?.code] ?? 'admin.team.sso.policy.saveError');
                }
            });
    }

    protected testConnection(): void {
        const teamID = this.team()?.id;
        if (!teamID || !this.clientSecretConfigured() || this.isTesting()) {
            return;
        }
        this.testSuccessKey.set('');
        this.testErrorKey.set('');
        this.isTesting.set(true);
        this.teamService.testTeamSSO(teamID).subscribe({
            next: () => {
                if (this.team()?.id !== teamID) return;
                this.isTesting.set(false);
                this.testSuccessKey.set('admin.team.sso.testSuccess');
            },
            error: () => {
                if (this.team()?.id !== teamID) return;
                this.isTesting.set(false);
                this.testErrorKey.set('admin.team.sso.errors.testFailed');
            }
        });
    }

    protected setAutoProvision(value: boolean): void {
        this.model.update((current) => ({ ...current, autoProvision: value }));
    }

    protected setAllowedDomains(value: string): void {
        this.model.update((current) => ({ ...current, allowedDomains: value }));
    }

    protected setEnabled(value: boolean): void {
        this.model.update((current) => ({ ...current, enabled: value }));
    }

    private requestPayload(): UpdateTeamSSORequest {
        const value = this.model();
        return {
            provider_type: 'oidc',
            issuer_url: value.issuerURL.trim(),
            client_id: value.clientID.trim(),
            client_secret: value.clientSecret,
            allowed_domains: value.allowedDomains
                .split(/[\s,]+/)
                .map((domain) => domain.trim())
                .filter(Boolean),
            email_claim: value.emailClaim.trim(),
            display_name_claim: value.displayNameClaim.trim(),
            auto_provision: value.autoProvision,
            enabled: value.enabled
        };
    }

    private applyConfig(config: TeamSSOConfig | null): void {
        this.model.set(
            config
                ? {
                      issuerURL: config.issuer_url,
                      clientID: config.client_id,
                      clientSecret: '',
                      allowedDomains: config.allowed_domains.join('\n'),
                      emailClaim: config.email_claim || 'email',
                      displayNameClaim: config.display_name_claim || 'name',
                      autoProvision: config.auto_provision,
                      enabled: config.enabled
                  }
                : { ...EMPTY_SSO_FORM }
        );
        this.callbackURL.set(config?.callback_url ?? '');
        this.clientSecretConfigured.set(config?.client_secret_configured ?? false);
        this.savedConfig.set(config);
        this.policyErrorKey.set('');
    }

    private touchRequiredFields(): void {
        this.ssoForm.issuerURL().markAsTouched();
        this.ssoForm.clientID().markAsTouched();
        this.ssoForm.allowedDomains().markAsTouched();
        this.ssoForm.emailClaim().markAsTouched();
        this.ssoForm.displayNameClaim().markAsTouched();
    }
}
