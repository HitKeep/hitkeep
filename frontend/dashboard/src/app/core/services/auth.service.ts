import { DOCUMENT } from '@angular/common';
import { computed, DestroyRef, inject, Injector, signal, Service } from '@angular/core';
import { HttpClient, HttpContext, HttpErrorResponse } from '@angular/common/http';
import { EMPTY, Observable, Subject, catchError, defer, finalize, of, takeUntil, tap, timeout } from 'rxjs';

import { SKIP_AUTH_REDIRECT } from '@core/interceptors/auth.interceptor';
import { PublicKeyCredentialAssertionJson, PublicKeyCredentialRequestOptionsJson } from '@core/utils/webauthn';
import { ROUTE_CRITICAL_REQUEST_TIMEOUT_MS } from '@services/application-error-navigation.service';
import type { DashboardBootstrap } from '@services/dashboard-bootstrap.service';
import { SessionEndNavigationService } from '@services/session-end-navigation.service';
import { UserProfileService } from '@services/user-profile.service';

export type AuthStatus = 'unknown' | 'authenticated' | 'unauthenticated';

export interface PasskeyLoginStartResponse {
    challenge_token: string;
    publicKey: PublicKeyCredentialRequestOptionsJson;
}

export interface PasskeyLoginFinishRequest {
    return_url?: string;
    challenge_token: string;
    credential: PublicKeyCredentialAssertionJson;
    remember_me?: boolean;
}

export interface LoginResponse {
    status: 'ok' | 'mfa_required';
    challenge_token?: string;
    factors?: ('totp' | 'passkey' | 'recovery_code' | 'email_link')[];
    passkey?: PasskeyLoginStartResponse['publicKey'];
}

export interface SSOAvailability {
    required?: boolean;
    enabled: boolean;
}

export interface SSOStartResponse {
    auth_url: string;
}

export type SocialProviderID = 'google' | 'github' | 'microsoft' | 'apple';

export interface SocialProvider {
    id: SocialProviderID;
    display_name: string;
}

export interface SocialProvidersResponse {
    providers: SocialProvider[];
    signup_enabled: boolean;
}

export interface SocialStartResponse {
    auth_url: string;
}

export interface SocialPreviewResponse {
    provider: SocialProviderID;
    display_name: string;
    observed_email?: string;
    email_verified: boolean;
    email_confirmation_required: boolean;
    flow: 'login' | 'signup' | 'invite';
}

export interface SocialCompleteResponse {
    status: 'ok' | 'mfa_required' | 'signup_required' | 'verification_sent';
    redirect_url?: string;
    completion_token?: string;
    challenge_token?: string;
    factors?: ('totp' | 'passkey' | 'recovery_code' | 'email_link')[];
    passkey?: PasskeyLoginStartResponse['publicKey'];
}

export interface SocialSignupCompleteRequest {
    completion_token: string;
    sc_click?: string;
    email?: string;
    team_name: string;
    plan_code: string;
    billing: string;
    jurisdiction: string;
    locale: string;
    accepted_tos: boolean;
}

export interface SocialSignupCompleteResponse {
    status: 'ok' | 'verification_sent';
    redirect_url?: string;
    plan_code: string;
    billing: string;
}

export interface AuthSession {
    expires_at: string;
    issued_at: string;
    duration_seconds: number;
    warning_seconds: number;
    extendable: boolean;
    timing_adjustable: boolean;
    remembered: boolean;
    remember_expires_at?: string | null;
    remember_me_duration_days: number;
}

@Service()
export class AuthService {
    private http = inject(HttpClient);
    private sessionEndNavigation = inject(SessionEndNavigationService);
    private readonly injector = inject(Injector);
    private readonly document = inject(DOCUMENT);
    private readonly sessionChanged = new Subject<void>();
    readonly signingOut = signal(false);
    readonly signOutFailed = signal(false);
    private clockOffsetMs = 0;
    private ticker: ReturnType<typeof setInterval> | null = null;
    private socialMfaHandoff: SocialCompleteResponse | null = null;
    readonly status = signal<AuthStatus>('unknown');
    readonly session = signal<AuthSession | null>(null);
    readonly sessionLoading = signal(false);
    readonly sessionCheckFailed = signal(false);
    readonly sessionExtending = signal(false);
    readonly nowMs = signal(Date.now());
    readonly isAuthenticated = computed(() => this.status() === 'authenticated');
    readonly sessionRemainingMs = computed(() => {
        const session = this.session();
        if (!session) return 0;
        return Math.max(new Date(session.expires_at).getTime() - this.nowMs(), 0);
    });
    readonly sessionRemainingSeconds = computed(() => Math.ceil(this.sessionRemainingMs() / 1000));
    readonly sessionDisplayRemainingMs = computed(() => {
        const session = this.session();
        if (!session) return 0;
        return Math.max(sessionDeadline(session) - this.nowMs(), 0);
    });
    readonly sessionDisplayRemainingSeconds = computed(() => Math.ceil(this.sessionDisplayRemainingMs() / 1000));
    readonly sessionWarningActive = computed(() => {
        const session = this.session();
        if (!session || this.status() !== 'authenticated') return false;
        const remaining = this.sessionDisplayRemainingSeconds();
        return remaining > 0 && remaining <= session.warning_seconds;
    });
    readonly sessionExpired = computed(() => !!this.session() && this.sessionDisplayRemainingMs() <= 0);

    constructor() {
        inject(DestroyRef).onDestroy(() => this.clearSession());
    }

    login(credentials: { email: string; password: string; remember_me?: boolean; return_url?: string }): Observable<LoginResponse> {
        return this.http.post<LoginResponse>('/api/login', credentials).pipe(
            tap((resp) => {
                if (resp.status === 'ok') {
                    this.status.set('authenticated');
                }
            })
        );
    }

    resumeMfa(challengeId: string): Observable<LoginResponse> {
        return this.http.post<LoginResponse>('/api/auth/mfa/resume', { challenge_id: challengeId });
    }

    getSSOAvailability(): Observable<SSOAvailability> {
        return this.http.get<SSOAvailability>('/api/auth/sso');
    }

    getInviteSSOAvailability(inviteToken: string): Observable<SSOAvailability> {
        return this.http.post<SSOAvailability>('/api/auth/sso/invite', {
            invite_token: inviteToken
        });
    }

    startSSOLogin(payload: { email?: string; invite_token?: string; return_url?: string; remember_me?: boolean }): Observable<SSOStartResponse> {
        return this.http.post<SSOStartResponse>('/api/auth/sso/start', payload);
    }

    getSocialProviders(): Observable<SocialProvidersResponse> {
        return this.http.get<SocialProvidersResponse>('/api/auth/social/providers');
    }

    startSocial(provider: SocialProviderID, payload: { flow: 'login' | 'signup' | 'invite'; invite_token?: string; return_url?: string; remember_me?: boolean }): Observable<SocialStartResponse> {
        return this.http.post<SocialStartResponse>(`/api/auth/social/${provider}/start`, payload);
    }

    previewSocial(completionToken: string): Observable<SocialPreviewResponse> {
        return this.http.post<SocialPreviewResponse>('/api/auth/social/preview', { completion_token: completionToken });
    }

    completeSocial(completionToken: string, email?: string): Observable<SocialCompleteResponse> {
        return this.http.post<SocialCompleteResponse>('/api/auth/social/complete', { completion_token: completionToken, email }).pipe(
            tap((response) => {
                if (response.status === 'ok') {
                    this.status.set('authenticated');
                }
            })
        );
    }

    completeSocialSignup(payload: SocialSignupCompleteRequest): Observable<SocialSignupCompleteResponse> {
        return this.http.post<SocialSignupCompleteResponse>('/api/cloud/signup/social/complete', payload).pipe(
            tap((response) => {
                if (response.status === 'ok') {
                    this.status.set('authenticated');
                }
            })
        );
    }

    setSocialMfaHandoff(response: SocialCompleteResponse): void {
        this.socialMfaHandoff = response.status === 'mfa_required' ? response : null;
    }

    consumeSocialMfaHandoff(): SocialCompleteResponse | null {
        const response = this.socialMfaHandoff;
        this.socialMfaHandoff = null;
        return response;
    }

    logout(destination: 'login' | 'invite' = 'login'): Observable<void> {
        return defer(() => {
            if (this.signingOut()) return EMPTY;
            this.signingOut.set(true);
            this.sessionChanged.next();
            return this.http.post<void>('/api/logout', {}).pipe(
                timeout({ first: ROUTE_CRITICAL_REQUEST_TIMEOUT_MS }),
                tap({
                    next: () => (destination === 'invite' ? this.markUnauthenticated() : this.endSession('signed-out')),
                    error: () => this.signOutFailed.set(true)
                }),
                finalize(() => {
                    this.signingOut.set(false);
                })
            );
        });
    }

    loadSession(): Observable<AuthSession | null> {
        this.sessionLoading.set(true);
        return this.http.get<AuthSession>('/api/auth/session').pipe(
            tap((session) => this.applySession(session)),
            catchError(() => {
                this.clearSession();
                return of(null);
            }),
            finalize(() => this.sessionLoading.set(false))
        );
    }

    extendSession(): Observable<AuthSession> {
        return defer(() => {
            if (this.signingOut() || this.sessionLoading() || this.sessionExtending() || this.sessionExpired() || !this.session()?.extendable) return EMPTY;
            this.sessionExtending.set(true);
            return this.http.post<AuthSession>('/api/auth/session/extend', {}).pipe(
                timeout({ first: ROUTE_CRITICAL_REQUEST_TIMEOUT_MS }),
                takeUntil(this.sessionChanged),
                tap((session) => this.setSession(session)),
                finalize(() => this.sessionExtending.set(false))
            );
        });
    }

    // Bootstrap is the read that binds a session and user ID in one response.
    // Never hydrate the open dashboard with another tab's profile or replay an action.
    recheckSession(): void {
        if (!this.sessionExpired() || this.signingOut() || this.sessionExtending() || this.sessionLoading()) return;
        // Resolve lazily because the profile service itself uses AuthService.
        const userId = this.injector.get(UserProfileService).profile()?.id;
        const context = new HttpContext().set(SKIP_AUTH_REDIRECT, true);
        this.sessionLoading.set(true);
        this.sessionCheckFailed.set(false);
        this.http
            .get<DashboardBootstrap>('/api/user/bootstrap', { context, observe: 'response', cache: 'no-store' })
            .pipe(
                timeout({ first: ROUTE_CRITICAL_REQUEST_TIMEOUT_MS }),
                takeUntil(this.sessionChanged),
                finalize(() => this.sessionLoading.set(false))
            )
            .subscribe({
                next: ({ body, headers }) => {
                    if (!body?.session || !body.profile?.id) {
                        this.sessionCheckFailed.set(true);
                        return;
                    }
                    if (body.profile.id !== userId) {
                        this.markUnauthenticated();
                        this.sessionEndNavigation.restartAfterAccountChange();
                        return;
                    }
                    const receivedAt = Date.now();
                    const serverTime = Date.parse(headers.get('Date') ?? '');
                    const now = Number.isFinite(serverTime) ? serverTime : receivedAt + this.clockOffsetMs;
                    const deadline = sessionDeadline(body.session);
                    if (!Number.isFinite(deadline) || deadline <= now) {
                        this.sessionCheckFailed.set(true);
                        return;
                    }
                    this.clockOffsetMs = now - receivedAt;
                    this.setSession(body.session);
                },
                error: (error: unknown) => {
                    if (error instanceof HttpErrorResponse && error.status === 401) {
                        this.endSession('session-ended');
                    } else {
                        this.sessionCheckFailed.set(true);
                    }
                }
            });
    }

    requestPasswordReset(email: string, intent?: { plan: string; billing: string }, returnUrl?: string): Observable<void> {
        return this.http.post<void>('/api/auth/forgot-password', { email, ...(intent ? { plan: intent.plan, billing: intent.billing } : {}), ...(returnUrl ? { return_url: returnUrl } : {}) });
    }

    resetPassword(token: string, password: string): Observable<void> {
        return this.http.post<void>('/api/auth/reset-password', {
            token,
            password
        });
    }

    acceptInvite(token: string, password?: string, returnUrl?: string): Observable<LoginResponse> {
        return this.http.post<LoginResponse>('/api/auth/accept-invite', { token, ...(password ? { password } : {}), ...(returnUrl ? { return_url: returnUrl } : {}) }).pipe(
            tap((resp) => {
                if (resp.status === 'ok') {
                    this.status.set('authenticated');
                }
            })
        );
    }

    changePassword(current: string, newPass: string): Observable<void> {
        return this.http.post<void>('/api/user/password', {
            current_password: current,
            new_password: newPass
        });
    }

    startPasskeyLogin(returnUrl?: string): Observable<PasskeyLoginStartResponse> {
        return this.http.post<PasskeyLoginStartResponse>('/api/auth/passkey/login/start', returnUrl ? { return_url: returnUrl } : {});
    }

    finishPasskeyLogin(payload: PasskeyLoginFinishRequest): Observable<void> {
        return this.http.post<void>('/api/auth/passkey/login/finish', payload).pipe(tap(() => this.status.set('authenticated')));
    }

    verifyMfaTotp(challengeToken: string, code: string): Observable<void> {
        return this.http
            .post<void>('/api/auth/mfa/totp/verify', {
                challenge_token: challengeToken,
                code
            })
            .pipe(tap(() => this.status.set('authenticated')));
    }

    verifyMfaRecoveryCode(challengeToken: string, code: string): Observable<void> {
        return this.http
            .post<void>('/api/auth/mfa/recovery-code/verify', {
                challenge_token: challengeToken,
                code
            })
            .pipe(tap(() => this.status.set('authenticated')));
    }

    requestMfaEmailLink(challengeToken: string, returnUrl: string): Observable<void> {
        return this.http.post<void>('/api/auth/mfa/email-link/request', {
            challenge_token: challengeToken,
            return_url: returnUrl
        });
    }

    markAuthenticated() {
        this.status.set('authenticated');
    }

    markUnauthenticated() {
        this.status.set('unauthenticated');
        this.clearSession();
    }

    applySession(session: AuthSession) {
        this.sessionChanged.next();
        this.setSession(session);
    }

    private setSession(session: AuthSession) {
        this.sessionCheckFailed.set(false);
        this.session.set(session);
        this.status.set('authenticated');
        this.startTicker();
    }

    private clearSession() {
        this.signOutFailed.set(false);
        this.sessionChanged.next();
        this.sessionCheckFailed.set(false);
        this.clockOffsetMs = 0;
        this.session.set(null);
        this.stopTicker();
    }

    private endSession(reason: 'signed-out' | 'session-ended') {
        this.markUnauthenticated();
        this.sessionEndNavigation.navigateToLogin(reason);
    }

    private readonly tick = () => {
        this.nowMs.set(Date.now() + this.clockOffsetMs);
        if (!this.document.hidden && this.sessionExpired() && !this.sessionCheckFailed()) this.recheckSession();
    };

    private readonly retryOnline = () => {
        if (this.sessionCheckFailed()) this.recheckSession();
    };

    private startTicker() {
        this.nowMs.set(Date.now() + this.clockOffsetMs);
        if (this.ticker) return;
        this.document.addEventListener('visibilitychange', this.tick);
        this.document.defaultView?.addEventListener('online', this.retryOnline);
        this.ticker = setInterval(this.tick, 1000);
        const nodeTimer = this.ticker as ReturnType<typeof setInterval> & {
            unref?: () => void;
        };
        nodeTimer.unref?.();
    }

    private stopTicker() {
        if (!this.ticker) return;
        clearInterval(this.ticker);
        this.document.removeEventListener('visibilitychange', this.tick);
        this.document.defaultView?.removeEventListener('online', this.retryOnline);
        this.ticker = null;
    }
}

function sessionDeadline(session: AuthSession): number {
    const rememberedUntil = session.remembered && session.remember_expires_at ? Date.parse(session.remember_expires_at) : 0;
    return Math.max(Date.parse(session.expires_at), rememberedUntil);
}
