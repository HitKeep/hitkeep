import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, computed, inject, signal } from '@angular/core';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { FormControl, FormsModule, ReactiveFormsModule, Validators } from '@angular/forms';
import { compatForm } from '@angular/forms/signals/compat';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { finalize } from 'rxjs/operators';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';

import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { CheckboxModule } from '@openng/optimus-ui/checkbox';
import { FieldsetModule } from '@openng/optimus-ui/fieldset';
import { MessageModule } from '@openng/optimus-ui/message';
import { SelectButtonModule } from '@openng/optimus-ui/selectbutton';

import { AuthCard } from '@core/components/auth-card/auth-card';
import { PasswordInput } from '@core/components/password-input/password-input';
import { AuthDivider } from '@core/components/auth-divider/auth-divider';
import { AuthMethodOption, AuthMethods } from '@core/components/auth-methods/auth-methods';
import { Brand } from '@components/brand/brand';
import { injectActiveLang } from '@core/i18n/active-lang';
import { CloudPlanTier, CloudStatus } from '@models/analytics.types';
import { AnalyticsService } from '@services/analytics.service';
import { publicAuthStartup } from '@services/public-auth-startup';
import { OAuthService } from '@services/oauth.service';
import { CloudSignupTrackingService } from '@services/cloud-signup-tracking.service';
import { BillingInterval, CloudPlanCode, CloudService, CloudSignupRequest } from '@services/cloud.service';
import { cloudBillingReviewUrl, cloudPurchaseIntent, cloudPurchaseQuery } from '@core/utils/cloud-purchase-intent';
import { signupClickQuery } from '@core/utils/signup-click';
import { AUTH_FIELDSET_DESIGN_TOKENS, AUTH_SELECT_BUTTON_DESIGN_TOKENS } from '@core/theme/hitkeep-preset';
import { AuthService, SocialProvider, SocialProviderID } from '@services/auth.service';

import { nativeAuthReturnPath } from '@core/utils/native-auth';

type Jurisdiction = 'EU' | 'US';

@Component({
    selector: 'app-signup',
    imports: [AuthCard, PasswordInput, AuthDivider, AuthMethods, Brand, FormsModule, ReactiveFormsModule, ButtonModule, InputTextModule, CheckboxModule, FieldsetModule, MessageModule, SelectButtonModule, RouterLink, TranslocoPipe],
    templateUrl: './signup.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class Signup {
    private static readonly DEFAULT_VERIFICATION_RESEND_COOLDOWN_SECONDS = 300;
    private static readonly REGION_BASE_URLS: Record<Jurisdiction, string> = {
        EU: 'https://cloud.hitkeep.eu',
        US: 'https://cloud.hitkeep.com'
    };
    private static readonly PRESERVED_QUERY_PARAMS = new Set([
        'ref',
        'lang',
        'source',
        'plan',
        'billing',
        'utm_source',
        'utm_medium',
        'utm_campaign',
        'utm_term',
        'utm_content',
        'utm_id',
        'utm_source_platform',
        'utm_creative_format',
        'utm_marketing_tactic'
    ]);

    private readonly document = inject(DOCUMENT);
    private readonly destroyRef = inject(DestroyRef);
    private readonly router = inject(Router);
    protected readonly oauth = inject(OAuthService);
    private readonly route = inject(ActivatedRoute);
    private readonly nativeReturn = nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl'));
    protected readonly isOAuthSignup = this.route.snapshot.queryParamMap.get('oauth') === '1';
    private readonly analytics = inject(AnalyticsService);
    private readonly auth = inject(AuthService);
    private readonly cloud = inject(CloudService);
    private readonly localeService = inject(TranslocoLocaleService);
    private readonly signupTracking = inject(CloudSignupTrackingService);

    protected readonly isLoading = signal(false);
    protected readonly socialLoading = signal<SocialProviderID | null>(null);
    protected readonly busy = computed(() => this.oauth.resuming() || this.isLoading() || this.socialLoading() !== null);
    protected readonly socialProviders = signal<readonly SocialProvider[]>([]);
    protected readonly errorMessage = signal<string | null>(null);
    protected readonly cloudStatus = signal<CloudStatus | null>(null);
    protected readonly planTiers = signal<CloudPlanTier[]>([]);
    protected readonly verificationSent = signal(false);
    protected readonly submittedEmail = signal('');
    protected readonly verificationResendPending = signal(false);
    protected readonly verificationResendSeconds = signal(0);
    protected readonly verificationResendFeedbackKey = signal<string | null>(null);
    protected readonly verificationResendFeedbackSeverity = signal<'success' | 'error'>('success');
    protected readonly selectedPlan = signal<CloudPlanCode>('free');
    protected readonly selectedBilling = signal<BillingInterval>('monthly');
    protected readonly loginQueryParams = computed(() => {
        const intent = { plan: this.selectedPlan(), billing: this.selectedBilling() };
        return {
            ...cloudPurchaseQuery(intent),
            ...(this.route.snapshot.queryParamMap.has('lang') ? { lang: this.activeLanguage() } : {}),
            ...(this.isOAuthSignup ? { oauth: '1' } : {}),
            returnUrl: this.nativeReturn ?? (intent.plan === 'free' ? '/dashboard' : cloudBillingReviewUrl(intent))
        };
    });
    private readonly activeLanguage = injectActiveLang();
    protected readonly currentYear = new Date().getFullYear();
    protected readonly jurisdictionOptions: Jurisdiction[] = ['EU', 'US'];
    protected readonly jurisdictionFieldsetDesignTokens = AUTH_FIELDSET_DESIGN_TOKENS;
    protected readonly jurisdictionDesignTokens = AUTH_SELECT_BUTTON_DESIGN_TOKENS;
    protected readonly currentJurisdiction = computed<Jurisdiction>(() => this.normalizeJurisdiction(this.cloudStatus()?.jurisdiction) ?? this.inferJurisdictionFromHost());
    protected readonly selectedTier = computed(() => this.planTiers().find((tier) => tier.code === this.selectedPlan()) ?? null);
    protected readonly priceLabel = computed(() => {
        this.activeLanguage();
        const price = this.selectedTier()?.prices?.[this.selectedBilling()];
        return price ? this.localeService.localizeNumber(price.amount_minor / 100, 'currency', undefined, { currency: price.currency }) : null;
    });
    protected readonly socialMethods = computed<readonly AuthMethodOption[]>(() =>
        this.socialProviders().map((provider) => ({
            id: provider.id,
            labelKey: `social.continueWith.${provider.id}`,
            providerIcon: provider.id,
            wide: true,
            loading: this.socialLoading() === provider.id,
            disabled: this.busy()
        }))
    );
    private trackedSignupPageView = false;
    private trackedInitialSignupError = false;
    private verificationResendTimer: ReturnType<typeof setInterval> | null = null;

    private readonly signupModel = signal({
        email: new FormControl('', {
            nonNullable: true,
            validators: [Validators.required, Validators.email]
        }),
        password: new FormControl('', {
            nonNullable: true,
            validators: [Validators.required, Validators.minLength(8)]
        }),
        teamName: new FormControl('', {
            nonNullable: true,
            validators: [Validators.maxLength(120)]
        }),
        acceptedTos: new FormControl(false, {
            nonNullable: true,
            validators: [Validators.requiredTrue]
        })
    });
    protected readonly signupForm = compatForm(this.signupModel);

    constructor() {
        this.destroyRef.onDestroy(() => this.clearVerificationResendTimer());
        this.hydrateFromQuery();
        this.redirectToRequestedJurisdiction();
        const startup = publicAuthStartup(this.route.snapshot);
        (startup?.status ?? this.analytics.getSystemStatus()).pipe(takeUntilDestroyed(this.destroyRef)).subscribe({
            next: (status) => {
                this.cloudStatus.set(status.cloud ?? null);
                if (status.cloud?.hosted && status.cloud.signup_enabled) {
                    this.cloud
                        .getPlans()
                        .pipe(takeUntilDestroyed(this.destroyRef))
                        .subscribe({
                            next: (plans) => this.planTiers.set(plans),
                            error: () => this.planTiers.set([])
                        });
                    this.signupTracking.install();
                    this.trackSignupPageView();
                    this.trackInitialSignupError();
                }
            },
            error: (err) => {
                console.error('Failed to load cloud status for signup', err);
            }
        });
        (startup?.social ?? this.auth.getSocialProviders()).pipe(takeUntilDestroyed(this.destroyRef)).subscribe({
            next: (response) => this.socialProviders.set(response.signup_enabled ? response.providers : []),
            error: () => this.socialProviders.set([])
        });
    }

    protected selectJurisdiction(jurisdiction: Jurisdiction): void {
        if (this.isOAuthSignup || this.busy()) return;
        if (jurisdiction === this.currentJurisdiction()) {
            return;
        }

        this.trackRegionSwitchClick(jurisdiction);
        this.redirectToJurisdiction(jurisdiction);
    }

    protected onSubmit(event?: Event): void {
        event?.preventDefault();
        if (this.busy()) return;
        if (this.signupForm().invalid()) {
            this.signupForm.email().markAsTouched();
            this.signupForm.password().markAsTouched();
            this.signupForm.teamName().markAsTouched();
            this.signupForm.acceptedTos().markAsTouched();
            const firstInvalid = this.signupForm.email().invalid() ? 'email' : this.signupForm.password().invalid() ? 'password' : this.signupForm.teamName().invalid() ? 'teamName' : 'acceptedTos';
            this.document.getElementById(firstInvalid)?.focus();
            return;
        }

        const payload: CloudSignupRequest = {
            email: this.signupForm.email().value().trim().toLowerCase(),
            password: this.signupForm.password().value(),
            team_name: this.signupForm.teamName().value().trim(),
            plan_code: this.selectedPlan(),
            billing: this.selectedBilling(),
            jurisdiction: this.currentJurisdiction(),
            locale: this.activeLanguage(),
            accepted_tos: true,
            ...signupClickQuery(this.route.snapshot.queryParamMap),
            ...(this.nativeReturn ? { return_url: this.nativeReturn } : {})
        };

        this.isLoading.set(true);
        this.errorMessage.set(null);
        this.trackSignupEvent('signup_started', { auth_method: 'password' });
        this.cloud
            .signup(payload)
            .pipe(finalize(() => this.isLoading.set(false)))
            .subscribe({
                next: (response) => {
                    this.trackSignupEvent('signup_completed_candidate', {
                        auth_method: 'password',
                        response_status: response.status
                    });
                    if (response.status === 'verification_sent') {
                        this.submittedEmail.set(payload.email);
                        this.verificationSent.set(true);
                        this.startVerificationResendCooldown(response.retry_after_seconds ?? Signup.DEFAULT_VERIFICATION_RESEND_COOLDOWN_SECONDS);
                        return;
                    }
                    const target = response.redirect_url?.trim() || '/dashboard';
                    this.oauth.continueAfterAuthentication(target);
                },
                error: (err) => {
                    console.error('Cloud signup failed', err);
                    if (err.status === 409) {
                        this.errorMessage.set('signup.errors.emailExists');
                        this.trackSignupEvent('signup_error_view', {
                            auth_method: 'password',
                            error_status: 409,
                            error_code: 'email_exists'
                        });
                        return;
                    }
                    this.errorMessage.set('signup.errors.unexpected');
                    this.trackSignupEvent('signup_error_view', {
                        auth_method: 'password',
                        error_status: err.status ?? 0,
                        error_code: 'unexpected'
                    });
                }
            });
    }

    protected resendSignupVerification(): void {
        const email = this.submittedEmail();
        if (email === '' || this.verificationResendPending() || this.verificationResendSeconds() > 0) {
            return;
        }

        this.verificationResendPending.set(true);
        this.verificationResendFeedbackKey.set(null);
        this.trackSignupEvent('signup_verification_resend_requested');
        this.cloud
            .resendSignupVerification(email)
            .pipe(finalize(() => this.verificationResendPending.set(false)))
            .subscribe({
                next: (response) => {
                    this.verificationResendFeedbackSeverity.set('success');
                    this.verificationResendFeedbackKey.set('signup.verification.resendSuccess');
                    this.startVerificationResendCooldown(response.retry_after_seconds ?? Signup.DEFAULT_VERIFICATION_RESEND_COOLDOWN_SECONDS);
                },
                error: () => {
                    this.clearVerificationResendTimer();
                    this.verificationResendSeconds.set(0);
                    this.verificationResendFeedbackSeverity.set('error');
                    this.verificationResendFeedbackKey.set('signup.verification.resendError');
                }
            });
    }

    protected editSignupEmail(): void {
        this.clearVerificationResendTimer();
        this.verificationSent.set(false);
        this.submittedEmail.set('');
        this.verificationResendPending.set(false);
        this.verificationResendSeconds.set(0);
        this.verificationResendFeedbackKey.set(null);
    }

    protected selectSocialMethod(method: string): void {
        if (this.busy() || !this.socialProviders().some((provider) => provider.id === method)) return;
        const provider = method as SocialProviderID;
        this.socialLoading.set(provider);
        this.errorMessage.set(null);
        if (provider !== 'apple') this.trackSignupEvent('signup_started', { auth_method: 'social', provider });
        const query = new URLSearchParams({
            plan: this.selectedPlan(),
            billing: this.selectedBilling(),
            region: this.currentJurisdiction(),
            ...signupClickQuery(this.route.snapshot.queryParamMap)
        });
        if (this.route.snapshot.queryParamMap.has('lang')) query.set('lang', this.activeLanguage());
        if (this.isOAuthSignup) query.set('oauth', '1');
        if (this.nativeReturn) query.set('native', new URLSearchParams(this.nativeReturn.split('?')[1]).get('request')!);
        this.auth
            .startSocial(provider, {
                flow: 'signup',
                return_url: `/signup/social/complete?${query.toString()}`
            })
            .pipe(finalize(() => this.socialLoading.set(null)))
            .subscribe({
                next: (response) => this.document.defaultView?.location.assign(response.auth_url),
                error: (err) => {
                    this.errorMessage.set(this.socialErrorKey(err?.error?.code));
                    if (provider !== 'apple')
                        this.trackSignupEvent('signup_error_view', {
                            auth_method: 'social',
                            provider,
                            error_code: err?.error?.code ?? 'social_start_failed'
                        });
                }
            });
    }

    private signupUrlForJurisdiction(jurisdiction: Jurisdiction): string {
        const url = new URL('/signup', Signup.REGION_BASE_URLS[jurisdiction]);

        this.appendPreservedQueryParams(url);
        const { sc_click } = signupClickQuery(this.route.snapshot.queryParamMap);
        if (sc_click) url.searchParams.set('sc_click', sc_click);
        const email = this.signupForm.email().value().trim().toLowerCase();
        const teamName = this.signupForm.teamName().value().trim();
        if (email !== '') {
            url.searchParams.set('email', email);
        }
        if (teamName !== '') {
            url.searchParams.set('team_name', teamName);
        }

        return url.toString();
    }

    protected trackRegionSwitchClick(jurisdiction: Jurisdiction): void {
        this.trackSignupEvent('cloud_region_switch_click', {
            target_jurisdiction: jurisdiction
        });
    }

    private hydrateFromQuery(): void {
        const params = this.route.snapshot.queryParamMap;

        const intent = cloudPurchaseIntent(params.get('plan'), params.get('billing'));
        this.selectedPlan.set(intent.plan);
        this.selectedBilling.set(intent.billing);

        const teamName = params.get('team_name')?.trim();
        if (teamName) {
            this.signupForm.teamName().control().setValue(teamName);
        }

        const email = params.get('email')?.trim().toLowerCase();
        if (email) {
            this.signupForm.email().control().setValue(email);
        }

        const errorParam = params.get('error');
        if (errorParam === 'expired') {
            this.errorMessage.set('signup.errors.verificationExpired');
        } else if (errorParam === 'exists') {
            this.errorMessage.set('signup.errors.emailExists');
        } else if (errorParam?.startsWith('social_')) {
            this.errorMessage.set(this.socialErrorKey(errorParam));
        }
    }

    private redirectToRequestedJurisdiction(): void {
        if (this.isOAuthSignup) return;
        const requested = this.normalizeJurisdiction(this.route.snapshot.queryParamMap.get('region'));
        if (!requested || requested === this.inferJurisdictionFromHost()) {
            return;
        }

        this.redirectToJurisdiction(requested);
    }

    private redirectToJurisdiction(jurisdiction: Jurisdiction): void {
        this.document.defaultView?.location.assign(this.signupUrlForJurisdiction(jurisdiction));
    }

    private appendPreservedQueryParams(url: URL): void {
        const params = this.route.snapshot.queryParamMap;
        for (const key of params.keys) {
            if (!this.shouldPreserveQueryParam(key)) {
                continue;
            }

            for (const value of params.getAll(key)) {
                if (value.trim() !== '') {
                    url.searchParams.append(key, value);
                }
            }
        }
    }

    private shouldPreserveQueryParam(key: string): boolean {
        const normalized = key.trim().toLowerCase();
        return normalized.startsWith('utm_') || Signup.PRESERVED_QUERY_PARAMS.has(normalized);
    }

    private trackSignupPageView(): void {
        if (this.trackedSignupPageView) {
            return;
        }
        this.trackedSignupPageView = true;
        this.trackSignupEvent('signup_page_view');
    }

    private trackInitialSignupError(): void {
        if (this.trackedInitialSignupError || !this.errorMessage()) {
            return;
        }
        this.trackedInitialSignupError = true;
        this.trackSignupEvent('signup_error_view', {
            error_code: 'verification_redirect'
        });
    }

    private trackSignupEvent(name: string, properties: Record<string, unknown> = {}): void {
        this.signupTracking.trackEvent(name, {
            jurisdiction: this.currentJurisdiction(),
            plan: this.selectedPlan(),
            interval: this.selectedBilling(),
            source_path: '/signup',
            ...properties
        });
    }

    private startVerificationResendCooldown(seconds: number): void {
        this.clearVerificationResendTimer();
        const duration = Number.isFinite(seconds) ? Math.max(0, Math.floor(seconds)) : Signup.DEFAULT_VERIFICATION_RESEND_COOLDOWN_SECONDS;
        this.verificationResendSeconds.set(duration);
        if (duration === 0) {
            return;
        }

        this.verificationResendTimer = setInterval(() => {
            const remaining = this.verificationResendSeconds();
            if (remaining <= 1) {
                this.verificationResendSeconds.set(0);
                this.clearVerificationResendTimer();
                return;
            }
            this.verificationResendSeconds.set(remaining - 1);
        }, 1000);
    }

    private clearVerificationResendTimer(): void {
        if (this.verificationResendTimer === null) {
            return;
        }
        clearInterval(this.verificationResendTimer);
        this.verificationResendTimer = null;
    }

    private inferJurisdictionFromHost(hostname?: string): Jurisdiction {
        const value = (hostname ?? this.document.defaultView?.location.hostname ?? '').trim().toLowerCase();
        if (value === 'cloud.hitkeep.com' || value.endsWith('.hitkeep.com')) {
            return 'US';
        }
        return 'EU';
    }

    private normalizeJurisdiction(value: string | null | undefined): Jurisdiction | null {
        const normalized = value?.trim().toUpperCase();
        if (normalized === 'EU' || normalized === 'US') {
            return normalized;
        }
        return null;
    }

    private socialErrorKey(code?: string): string {
        if (code === 'social_provider_unavailable') return 'social.errors.unavailable';
        if (code === 'social_email_unverified') return 'social.errors.emailUnverified';
        if (code === 'social_provider_cancelled') return 'social.errors.cancelled';
        if (code === 'social_identity_conflict') return 'social.errors.identityConflict';
        return 'social.errors.failed';
    }
}
