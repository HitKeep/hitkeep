import { nativeAuthReturnPath } from '@core/utils/native-auth';
import { ChangeDetectionStrategy, Component, ElementRef, OnInit, afterRenderEffect, computed, inject, signal, viewChild } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { FormControl, ReactiveFormsModule, Validators } from '@angular/forms';
import { compatForm } from '@angular/forms/signals/compat';
import { ActivatedRoute, Router } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { finalize } from 'rxjs';

import { Brand } from '@components/brand/brand';
import { AuthCard } from '@core/components/auth-card/auth-card';
import { PasswordInput } from '@core/components/password-input/password-input';
import { AuthDivider } from '@core/components/auth-divider/auth-divider';
import { AuthMethodOption, AuthMethods } from '@core/components/auth-methods/auth-methods';
import { AuthService, SocialProvider, SocialProviderID } from '@services/auth.service';

@Component({
    selector: 'app-accept-invite',
    standalone: true,
    imports: [ReactiveFormsModule, AuthCard, PasswordInput, AuthDivider, AuthMethods, Brand, ButtonModule, MessageModule, TranslocoPipe],
    templateUrl: './accept-invite.html',
    styleUrl: './accept-invite.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AcceptInvite implements OnInit {
    private readonly route = inject(ActivatedRoute);
    private readonly router = inject(Router);
    private readonly authService = inject(AuthService);

    protected token: string | null = null;
    protected readonly isCheckingSession = signal(false);
    protected readonly isLoading = signal(false);
    protected readonly isSSOLoading = signal(false);
    protected readonly socialLoading = signal<SocialProviderID | null>(null);
    protected readonly ssoAvailable = signal(false);
    protected readonly ssoRequired = signal(false);
    protected readonly socialProviders = signal<readonly SocialProvider[]>([]);
    protected readonly isAutoAccepting = signal(false);
    protected readonly errorMessage = signal<string | null>(null);
    protected readonly loginRequired = signal(false);
    protected readonly accountMismatch = computed(() => this.errorMessage() === 'invite.accept.errors.accountMismatch');
    protected readonly blocked = computed(() => this.accountMismatch() || this.errorMessage() === 'invite.accept.errors.teamLimit' || this.errorMessage() === 'invite.accept.errors.expiredOrInvalid');
    protected readonly switching = this.authService.signingOut;
    protected readonly switchFailed = signal(false);
    protected readonly switched = signal(false);
    private readonly nextStep = viewChild<unknown, ElementRef<HTMLElement>>('nextStep', { read: ElementRef });
    protected readonly authMethods = computed<readonly AuthMethodOption[]>(() => {
        const disabled = this.isLoading() || this.isSSOLoading() || this.socialLoading() !== null;
        const methods: AuthMethodOption[] = (this.ssoRequired() ? [] : this.socialProviders()).map((provider) => ({
            id: provider.id,
            labelKey: `social.continueWith.${provider.id}`,
            providerIcon: provider.id,
            wide: true,
            loading: this.socialLoading() === provider.id,
            disabled
        }));
        if (this.ssoAvailable()) {
            methods.push({
                id: 'sso',
                labelKey: 'login.continueWithSSO',
                icon: 'pi pi-building',
                wide: true,
                loading: this.isSSOLoading(),
                disabled
            });
        }
        return methods;
    });

    private readonly formModel = signal({
        password: new FormControl('', {
            nonNullable: true,
            validators: [Validators.required, Validators.minLength(8)]
        })
    });
    protected readonly form = compatForm(this.formModel);

    constructor() {
        afterRenderEffect(() => {
            if (!this.switching()) this.nextStep()?.nativeElement.querySelector('button')?.focus();
        });
    }

    ngOnInit(): void {
        this.token = this.route.snapshot.queryParamMap.get('token');
        if (!this.token) {
            this.errorMessage.set('invite.accept.errors.tokenMissing');
            return;
        }
        if (this.route.snapshot.queryParamMap.get('error')?.trim().startsWith('sso_')) {
            this.errorMessage.set('invite.accept.errors.ssoFailed');
        }
        if (this.route.snapshot.queryParamMap.get('error')?.trim().startsWith('social_')) {
            this.errorMessage.set('social.errors.failed');
        }
        this.authService.getSocialProviders().subscribe({
            next: (response) => this.socialProviders.set(response.providers),
            error: () => this.socialProviders.set([])
        });
        const completionToken = this.socialCompletionToken();
        if (completionToken) {
            this.completeSocialInvite(completionToken);
            return;
        }
        this.isCheckingSession.set(true);
        if (this.authService.isAuthenticated()) {
            this.loadInviteSSOAvailability(true);
            return;
        }
        this.authService.loadSession().subscribe((session) => {
            const authenticated = !!session || this.authService.isAuthenticated();
            if (!authenticated) this.authService.markUnauthenticated();
            this.loadInviteSSOAvailability(authenticated);
        });
    }

    protected selectAuthMethod(method: string): void {
        if (method === 'sso') {
            this.onSSOLogin();
            return;
        }
        if (this.socialProviders().some((provider) => provider.id === method)) {
            this.onSocialLogin(method as SocialProviderID);
        }
    }

    protected onSocialLogin(provider: SocialProviderID): void {
        if (!this.token || this.ssoRequired() || this.socialLoading() !== null) return;
        this.socialLoading.set(provider);
        this.errorMessage.set(null);
        this.authService
            .startSocial(provider, {
                flow: 'invite',
                invite_token: this.token,
                return_url: nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl')) ?? '/dashboard'
            })
            .pipe(finalize(() => this.socialLoading.set(null)))
            .subscribe({
                next: (response) => this.navigateToSSOProvider(response.auth_url),
                error: () => this.errorMessage.set('social.errors.failed')
            });
    }

    protected onSSOLogin(): void {
        if (!this.token || !this.ssoAvailable() || this.isSSOLoading()) return;
        this.isSSOLoading.set(true);
        this.errorMessage.set(null);
        this.authService
            .startSSOLogin({
                invite_token: this.token,
                return_url: nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl')) ?? '/dashboard'
            })
            .pipe(finalize(() => this.isSSOLoading.set(false)))
            .subscribe({
                next: (response) => this.navigateToSSOProvider(response.auth_url),
                error: () => this.errorMessage.set('invite.accept.errors.ssoFailed')
            });
    }

    protected onSubmit(event?: Event): void {
        event?.preventDefault();
        if (!this.token || this.ssoRequired() || this.isCheckingSession() || this.blocked() || this.loginRequired()) return;
        if (this.form().invalid()) {
            this.form.password().markAsTouched();
            return;
        }

        this.isLoading.set(true);
        this.errorMessage.set(null);
        this.loginRequired.set(false);

        this.authService
            .acceptInvite(this.token, this.form.password().value(), nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl')) ?? undefined)
            .pipe(finalize(() => this.isLoading.set(false)))
            .subscribe({
                next: () => {
                    void this.router.navigateByUrl(nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl')) ?? '/dashboard');
                },
                error: (error: unknown) => this.handleAcceptError(error)
            });
    }

    protected switchAccount(): void {
        if (!this.token || !this.accountMismatch() || this.switching()) return;
        this.switchFailed.set(false);
        this.authService.logout('invite').subscribe({
            next: () => {
                this.form.password().control().reset();
                this.errorMessage.set(null);
                this.switched.set(true);
            },
            error: () => this.switchFailed.set(true)
        });
    }

    protected goToLogin(): void {
        if (!this.token) return;
        void this.router.navigate(['/login'], {
            queryParams: {
                returnUrl: `/accept-invite?token=${encodeURIComponent(this.token)}${nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl')) ? '&returnUrl=' + encodeURIComponent(this.route.snapshot.queryParamMap.get('returnUrl')!) : ''}`
            }
        });
    }

    private acceptAuthenticatedInvite(): void {
        if (!this.token) return;
        this.isLoading.set(true);
        this.isAutoAccepting.set(true);
        this.errorMessage.set(null);
        this.loginRequired.set(false);
        this.authService
            .acceptInvite(this.token, undefined, nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl')) ?? undefined)
            .pipe(
                finalize(() => {
                    this.isLoading.set(false);
                    this.isAutoAccepting.set(false);
                })
            )
            .subscribe({
                next: () => {
                    void this.router.navigateByUrl(nativeAuthReturnPath(this.route.snapshot.queryParamMap.get('returnUrl')) ?? '/dashboard');
                },
                error: (error: unknown) => this.handleAcceptError(error)
            });
    }

    private loadInviteSSOAvailability(authenticated: boolean): void {
        if (!this.token) return;
        this.authService
            .getInviteSSOAvailability(this.token)
            .pipe(finalize(() => this.isCheckingSession.set(false)))
            .subscribe({
                next: (availability) => {
                    this.ssoAvailable.set(availability.enabled);
                    this.ssoRequired.set(availability.required === true);
                    if (authenticated && !this.ssoRequired()) this.acceptAuthenticatedInvite();
                },
                error: () => this.errorMessage.set('invite.accept.errors.acceptFailed')
            });
    }

    private navigateToSSOProvider(authURL: string): void {
        window.location.assign(authURL);
    }

    private completeSocialInvite(completionToken: string): void {
        this.isLoading.set(true);
        this.authService
            .completeSocial(completionToken)
            .pipe(finalize(() => this.isLoading.set(false)))
            .subscribe({
                next: (response) => {
                    if (response.status === 'ok') {
                        void this.router.navigateByUrl(response.redirect_url || '/dashboard');
                        return;
                    }
                    if (response.status === 'mfa_required') {
                        this.authService.setSocialMfaHandoff(response);
                        void this.router.navigate(['/login'], {
                            queryParams: { returnUrl: response.redirect_url || '/dashboard' }
                        });
                        return;
                    }
                    this.errorMessage.set('social.errors.failed');
                },
                error: () => this.errorMessage.set('social.errors.failed')
            });
    }

    private socialCompletionToken(): string | null {
        if (typeof window === 'undefined') return null;
        return new URLSearchParams(window.location.hash.replace(/^#/, '')).get('social_token')?.trim() || null;
    }

    private handleAcceptError(error: unknown): void {
        if (error instanceof HttpErrorResponse && error.status === 400 && error.error?.code !== 'invite_invalid_request') {
            this.errorMessage.set('invite.accept.errors.expiredOrInvalid');
            return;
        }
        if (error instanceof HttpErrorResponse && error.status === 401) {
            this.loginRequired.set(true);
            return;
        }
        if (error instanceof HttpErrorResponse && error.status === 403 && error.error?.code === 'invite_email_mismatch') {
            this.errorMessage.set('invite.accept.errors.accountMismatch');
            return;
        }
        if (error instanceof HttpErrorResponse && error.status === 403 && error.error?.code === 'team_membership_limit') {
            this.errorMessage.set('invite.accept.errors.teamLimit');
            return;
        }
        this.errorMessage.set('invite.accept.errors.acceptFailed');
    }
}
