import { computed, inject, signal, Service } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { Observable, catchError, finalize, of, tap } from 'rxjs';

import { PublicKeyCredentialAssertionJson, PublicKeyCredentialRequestOptionsJson } from '@core/utils/webauthn';
import { SessionEndNavigationService } from '@services/session-end-navigation.service';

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
    private ticker: ReturnType<typeof setInterval> | null = null;
    private socialMfaHandoff: SocialCompleteResponse | null = null;
    readonly status = signal<AuthStatus>('unknown');
    readonly session = signal<AuthSession | null>(null);
    readonly sessionLoading = signal(false);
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
        const expiry = session.remembered && session.remember_expires_at ? session.remember_expires_at : session.expires_at;
        return Math.max(new Date(expiry).getTime() - this.nowMs(), 0);
    });
    readonly sessionDisplayRemainingSeconds = computed(() => Math.ceil(this.sessionDisplayRemainingMs() / 1000));
    readonly sessionWarningActive = computed(() => {
        const session = this.session();
        if (!session || this.status() !== 'authenticated') return false;
        const remaining = this.sessionDisplayRemainingSeconds();
        return remaining > 0 && remaining <= session.warning_seconds;
    });
    readonly sessionExpired = computed(() => !!this.session() && this.sessionDisplayRemainingMs() <= 0);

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

    logout(): Observable<void> {
        return this.http.post<void>('/api/logout', {}).pipe(tap({ next: () => this.endSession('signed-out'), error: () => this.endSession('signed-out') }));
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
        this.sessionExtending.set(true);
        return this.http.post<AuthSession>('/api/auth/session/extend', {}).pipe(
            tap((session) => this.applySession(session)),
            finalize(() => this.sessionExtending.set(false))
        );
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
        this.session.set(session);
        this.status.set('authenticated');
        this.startTicker();
    }

    private clearSession() {
        this.session.set(null);
        this.stopTicker();
    }

    private endSession(reason: 'signed-out' | 'session-ended') {
        this.markUnauthenticated();
        this.sessionEndNavigation.navigateToLogin(reason);
    }

    private startTicker() {
        this.nowMs.set(Date.now());
        if (this.ticker) return;
        this.ticker = setInterval(() => {
            this.nowMs.set(Date.now());
            if (this.sessionExpired()) {
                this.endSession('session-ended');
            }
        }, 1000);
        const nodeTimer = this.ticker as ReturnType<typeof setInterval> & {
            unref?: () => void;
        };
        nodeTimer.unref?.();
    }

    private stopTicker() {
        if (!this.ticker) return;
        clearInterval(this.ticker);
        this.ticker = null;
    }
}
