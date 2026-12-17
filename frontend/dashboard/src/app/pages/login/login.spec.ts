import { Location } from '@angular/common';
import { Component } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { ActivatedRoute, Router, convertToParamMap, provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { of, Subject } from 'rxjs';
import { vi } from 'vitest';

import { Login } from '@pages/login/login';
import { AnalyticsService } from '@services/analytics.service';
import { OAuthService } from '@services/oauth.service';
import { AuthService } from '@services/auth.service';
import { createSessionEndState, SESSION_END_STATE_KEY } from '@services/session-end-navigation.service';
import { UserPreferencesService } from '@services/user-preferences.service';

@Component({
    standalone: true,
    template: ''
})
class DummyRouteComponent {}

describe('Login', () => {
    let component: Login;
    let fixture: ComponentFixture<Login>;
    let returnUrl: string | null;
    let fragment: string | null;
    let authError: string | null;
    let authMethod: string | null;
    let email: string | null;
    let plan: string | null;
    let billing: string | null;
    const authMock: {
        resumeMfa: ReturnType<typeof vi.fn>;
        status: () => string;
        login: ReturnType<typeof vi.fn>;
        getSSOAvailability: ReturnType<typeof vi.fn>;
        getSocialProviders: ReturnType<typeof vi.fn>;
        startSocial: ReturnType<typeof vi.fn>;
        previewSocial: ReturnType<typeof vi.fn>;
        completeSocial: ReturnType<typeof vi.fn>;
        consumeSocialMfaHandoff: ReturnType<typeof vi.fn>;
        startSSOLogin: ReturnType<typeof vi.fn>;
        startPasskeyLogin: ReturnType<typeof vi.fn>;
        finishPasskeyLogin: ReturnType<typeof vi.fn>;
        verifyMfaTotp: ReturnType<typeof vi.fn>;
        verifyMfaRecoveryCode: ReturnType<typeof vi.fn>;
        requestMfaEmailLink: ReturnType<typeof vi.fn>;
    } = {
        resumeMfa: vi.fn(() => of({ status: 'mfa_required', challenge_token: 'challenge', factors: ['totp'] })),
        status: () => 'unknown',
        login: vi.fn(() => of({ status: 'ok' as const })),
        getSSOAvailability: vi.fn(() => of({ enabled: false })),
        getSocialProviders: vi.fn(() => of({ providers: [], signup_enabled: false })),
        startSocial: vi.fn(() => of({ auth_url: 'https://identity.example.com/authorize' })),
        previewSocial: vi.fn(() =>
            of({
                provider: 'google',
                display_name: 'Google',
                observed_email: 'user@example.com',
                email_verified: true,
                email_confirmation_required: false,
                flow: 'login'
            })
        ),
        completeSocial: vi.fn(() => of({ status: 'ok' as const })),
        consumeSocialMfaHandoff: vi.fn(() => null),
        startSSOLogin: vi.fn(() => of({ auth_url: 'https://identity.example.com/authorize' })),
        startPasskeyLogin: vi.fn(() =>
            of({
                challenge_token: '',
                publicKey: {
                    challenge: '',
                    rpId: '',
                    timeout: 0,
                    userVerification: 'preferred' as UserVerificationRequirement
                }
            })
        ),
        finishPasskeyLogin: vi.fn(() => of(void 0)),
        verifyMfaTotp: vi.fn(() => of(void 0)),
        verifyMfaRecoveryCode: vi.fn(() => of(void 0)),
        requestMfaEmailLink: vi.fn(() => of(void 0))
    };

    beforeEach(async () => {
        returnUrl = null;
        fragment = null;
        authError = null;
        authMethod = null;
        email = null;
        plan = null;
        billing = null;
        vi.clearAllMocks();
        authMock.resumeMfa.mockClear();
        authMock.getSocialProviders.mockReturnValue(of({ providers: [], signup_enabled: false }));
        authMock.startSocial.mockReturnValue(of({ auth_url: 'https://accounts.example.com/authorize' }));
        authMock.consumeSocialMfaHandoff.mockReturnValue(null);

        const preferencesMock = {
            load: () => of(void 0)
        } as unknown as UserPreferencesService;
        const analyticsMock = {
            getSystemStatus: () =>
                of({
                    needs_setup: false,
                    version: 'v2.0.0',
                    remember_me_duration_days: 30,
                    cloud: {
                        hosted: true,
                        signup_enabled: true,
                        jurisdiction: 'EU'
                    }
                })
        } as unknown as AnalyticsService;

        await TestBed.configureTestingModule({
            imports: [
                Login,
                TranslocoTestingModule.forRoot({
                    langs: { en: {} },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideRouter([
                    { path: 'dashboard', component: DummyRouteComponent },
                    { path: 'events', component: DummyRouteComponent }
                ]),
                { provide: AuthService, useValue: authMock as unknown as AuthService },
                { provide: OAuthService, useFactory: (router: Router) => ({ resuming: () => false, continueAfterAuthentication: vi.fn((target: string) => void router.navigateByUrl(target)) }), deps: [Router] },
                { provide: AnalyticsService, useValue: analyticsMock },
                { provide: UserPreferencesService, useValue: preferencesMock },
                {
                    provide: ActivatedRoute,
                    useValue: {
                        snapshot: {
                            get fragment() {
                                return fragment;
                            },
                            get queryParamMap() {
                                return convertToParamMap({
                                    ...(returnUrl ? { returnUrl } : {}),
                                    ...(authError ? { error: authError } : {}),
                                    ...(authMethod ? { method: authMethod } : {}),
                                    ...(email ? { email } : {}),
                                    ...(plan ? { plan } : {}),
                                    ...(billing ? { billing } : {})
                                });
                            }
                        }
                    }
                }
            ]
        }).compileComponents();

        fixture = TestBed.createComponent(Login);
        component = fixture.componentInstance;
        fixture.detectChanges();
    });

    it('keeps signup in the selected OAuth region when sign-in started from consent', () => {
        returnUrl = '/oauth/consent';
        fixture.destroy();
        fixture = TestBed.createComponent(Login);
        expect(fixture.componentInstance['signupQueryParams']).toEqual(expect.objectContaining({ oauth: '1' }));
    });

    it('does not show a session notice from retained browser history on a direct login visit', async () => {
        TestBed.inject(Location).replaceState('/login', 'returnUrl=%2F', {
            [SESSION_END_STATE_KEY]: createSessionEndState('session-ended')
        });
        fixture.destroy();
        fixture = TestBed.createComponent(Login);
        component = fixture.componentInstance;
        fixture.detectChanges();
        await fixture.whenStable();

        expect(component['sessionEndNotice']()).toBeNull();
        expect((fixture.nativeElement as HTMLElement).querySelector('p-message[role="status"]')).toBeNull();
    });

    it('resolves valid in-app returnUrl', () => {
        returnUrl = '/events?range=30d';
        expect(component['resolveReturnUrl']()).toBe('/events?range=30d');
    });

    it('falls back for unsafe returnUrl', () => {
        for (const unsafe of ['https://evil.example/phish', '//evil.example/phish', '/\\evil.example/phish', '/%2f%2fevil.example/phish', '/%5cevil.example/phish', '/login?next=/dashboard']) {
            returnUrl = unsafe;
            expect(component['resolveReturnUrl']()).toBe('/');
        }
    });

    it('maps a revoked membership or invitation to the SSO access guidance', () => {
        expect(component['authErrorKey']('sso_link_required')).toBe('login.errors.ssoLinkRequired');
        expect(component['authErrorKey']('sso_access_denied')).toBe('login.errors.ssoAccessDenied');
    });

    it('routes successful logins without returnUrl through the authenticated start page', () => {
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
        component['loginForm'].email().control().setValue('user@example.com');
        component['loginForm'].password().control().setValue('password123');

        component.onSubmit();

        expect(authMock.login).toHaveBeenCalledWith({
            email: 'user@example.com',
            password: 'password123',
            remember_me: false
        });
        expect(navigate).toHaveBeenCalledWith('/');
    });

    it('shows SSO only when the instance has an enabled team configuration', async () => {
        component['isPasskeySupported'].set(false);
        component['ssoAvailable'].set(false);
        await fixture.whenStable();

        expect(fixture.nativeElement.textContent).not.toContain('login.signInWithSSO');

        component['ssoAvailable'].set(true);
        await fixture.whenStable();

        expect(fixture.nativeElement.textContent).toContain('login.continueWithSSO');
    });

    it('puts available authentication methods before the password form', async () => {
        component['isPasskeySupported'].set(false);
        component['ssoAvailable'].set(true);

        await fixture.whenStable();

        const element = fixture.nativeElement as HTMLElement;
        const methods = element.querySelector<HTMLElement>('app-auth-methods');
        const emailField = element.querySelector<HTMLElement>('#email');
        if (!methods || !emailField) {
            throw new Error('expected authentication methods before the email field');
        }
        expect(methods.compareDocumentPosition(emailField) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    });

    it('starts configured social login with the safe return URL and remember-me choice', () => {
        const navigate = vi
            .spyOn(
                component as unknown as {
                    navigateToSSOProvider: (url: string) => void;
                },
                'navigateToSSOProvider'
            )
            .mockImplementation(() => undefined);
        component['socialProviders'].set([{ id: 'google', display_name: 'Google' }]);
        component['loginForm'].rememberMe().control().setValue(true);
        returnUrl = '/events?range=30d';

        component['selectAuthMethod']('google');

        expect(authMock.startSocial).toHaveBeenCalledWith('google', {
            flow: 'login',
            return_url: '/events?range=30d',
            remember_me: true
        });
        expect(navigate).toHaveBeenCalledWith('https://accounts.example.com/authorize');
    });

    it('maps social providers to branded marks while retaining generic authentication icons', () => {
        component['isPasskeySupported'].set(false);
        component['socialProviders'].set([{ id: 'google', display_name: 'Google' }]);
        component['ssoAvailable'].set(true);

        const methods = component['authMethods']();
        const googleMethod = methods.find((method) => method.id === 'google');
        const ssoMethod = methods.find((method) => method.id === 'sso');

        expect(googleMethod?.providerIcon).toBe('google');
        expect(ssoMethod?.icon).toBe('pi pi-building');
    });

    it('requires an explicit HitKeep email before completing a first Microsoft login', () => {
        authMock.previewSocial.mockReturnValueOnce(
            of({
                provider: 'microsoft',
                display_name: 'Microsoft',
                observed_email: 'mutable@example.com',
                email_verified: false,
                email_confirmation_required: true,
                flow: 'login'
            })
        );

        component['completeSocialLogin']('completion-token');

        expect(component['authMode']()).toBe('social');
        expect(component['loginForm'].email().value()).toBe('mutable@example.com');
        expect(authMock.completeSocial).not.toHaveBeenCalled();

        component['loginForm'].email().control().setValue('owner@example.com');
        component.onSubmit();

        expect(authMock.completeSocial).toHaveBeenCalledWith('completion-token', 'owner@example.com');
    });

    it('completes an already-linked Microsoft identity without asking for mutable email', () => {
        authMock.previewSocial.mockReturnValueOnce(
            of({
                provider: 'microsoft',
                display_name: 'Microsoft',
                observed_email: 'mutable@example.com',
                email_verified: false,
                email_confirmation_required: false,
                flow: 'login'
            })
        );

        component['completeSocialLogin']('linked-completion-token');

        expect(authMock.completeSocial).toHaveBeenCalledWith('linked-completion-token', undefined);
        expect(component['authMode']()).toBe('password');
    });

    it('honors the server-bound return path after social callback completion', () => {
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
        authMock.completeSocial.mockReturnValueOnce(of({ status: 'ok' as const, redirect_url: '/events?range=30d' }));

        component['completeSocialLogin']('return-path-token');

        expect(navigate).toHaveBeenCalledWith('/events?range=30d');
    });

    it('stays loading while preview hands off to social completion', () => {
        const preview = new Subject<{
            provider: 'google';
            display_name: string;
            observed_email: string;
            email_verified: boolean;
            email_confirmation_required: boolean;
            flow: 'login';
        }>();
        const completion = new Subject<{ status: 'ok'; redirect_url: string }>();
        authMock.previewSocial.mockReturnValueOnce(preview);
        authMock.completeSocial.mockReturnValueOnce(completion);

        component['completeSocialLogin']('loading-token');
        expect(component['isLoading']()).toBe(true);

        preview.next({
            provider: 'google',
            display_name: 'Google',
            observed_email: 'user@example.com',
            email_verified: true,
            email_confirmation_required: false,
            flow: 'login'
        });
        preview.complete();
        expect(component['isLoading']()).toBe(true);

        completion.next({ status: 'ok', redirect_url: '/dashboard' });
        completion.complete();
        expect(component['isLoading']()).toBe(false);
    });

    it('keeps the server-bound social return path through MFA email verification', () => {
        authMock.completeSocial.mockReturnValueOnce(
            of({
                status: 'mfa_required' as const,
                redirect_url: '/events?range=30d',
                challenge_token: 'social-mfa',
                factors: ['email_link' as const]
            })
        );

        component['completeSocialLogin']('social-mfa-token');
        component['requestEmailLinkMfa']();

        expect(authMock.requestMfaEmailLink).toHaveBeenCalledWith('social-mfa', '/events?range=30d');
    });

    it('resumes invitation social MFA in the existing login verification UI', () => {
        authMock.consumeSocialMfaHandoff.mockReturnValueOnce({
            status: 'mfa_required',
            challenge_token: 'social-invite-challenge',
            factors: ['totp']
        });

        fixture = TestBed.createComponent(Login);
        component = fixture.componentInstance;
        fixture.detectChanges();

        expect(component['mfaChallengeToken']()).toBe('social-invite-challenge');
        expect(component['mfaHasTotp']()).toBe(true);
        expect(fixture.nativeElement.textContent).toContain('login.mfaTitle');
    });

    it('announces a login failure', async () => {
        component['errorMessage'].set('login.errors.unexpected');

        await fixture.whenStable();

        const element = fixture.nativeElement as HTMLElement;
        expect(element.querySelector('[role="alert"]')?.textContent).toContain('login.errors.unexpected');
    });

    it('announces an intentional sign-out as an accessible status message', async () => {
        component['sessionEndReason'].set('signed-out');
        await fixture.whenStable();

        const notice = (fixture.nativeElement as HTMLElement).querySelector('p-message[role="status"]');
        expect(notice?.textContent).toContain('login.sessionEnded.signedOut');
        expect(notice?.getAttribute('aria-live')).toBe('polite');
        expect(notice?.getAttribute('aria-atomic')).toBe('true');
    });

    it('announces an ended session without showing a notice on ordinary login visits', async () => {
        component['sessionEndReason'].set('session-ended');
        await fixture.whenStable();
        expect((fixture.nativeElement as HTMLElement).querySelector('p-message[role="status"]')?.textContent).toContain('login.sessionEnded.expired');

        component['sessionEndReason'].set(null);
        await fixture.whenStable();
        expect((fixture.nativeElement as HTMLElement).querySelector('p-message[role="status"]')).toBeNull();
    });

    it('switches to an email-only SSO workflow with a password fallback', async () => {
        component['isPasskeySupported'].set(false);
        component['ssoAvailable'].set(true);
        await fixture.whenStable();

        const element = fixture.nativeElement as HTMLElement;
        element.querySelector<HTMLButtonElement>('p-button[data-auth-method="sso"] button')?.click();
        await fixture.whenStable();

        expect(component['authMode']()).toBe('sso');
        expect(element.querySelector('#email')).toBeTruthy();
        expect(element.querySelector('#password')).toBeNull();
        expect(element.querySelector<HTMLInputElement>('#rememberMe')?.checked).toBe(false);
        expect(element.querySelector('#remember-label')?.textContent).toContain('login.rememberForDays');
        expect(element.querySelector('p-button[data-auth-method="password"]')).toBeTruthy();
        expect(element.querySelector<HTMLButtonElement>('button[type="submit"]')?.textContent).toContain('login.continueWithSSO');
    });

    it('hydrates a requested SSO workflow and email only when SSO is available', async () => {
        authMethod = 'sso';
        email = 'analyst@example.com';
        authMock.getSSOAvailability.mockReturnValueOnce(of({ enabled: true }));

        fixture = TestBed.createComponent(Login);
        component = fixture.componentInstance;
        await fixture.whenStable();

        expect(component['authMode']()).toBe('sso');
        expect(component['loginForm'].email().value()).toBe('analyst@example.com');
    });

    it('starts SSO with the entered email and preserves the safe return URL', () => {
        const navigate = vi
            .spyOn(
                component as unknown as {
                    navigateToSSOProvider: (authURL: string) => void;
                },
                'navigateToSSOProvider'
            )
            .mockImplementation(() => undefined);
        returnUrl = '/events?range=30d';
        component['ssoAvailable'].set(true);
        component['loginForm'].email().control().setValue('analyst@example.com');
        component['loginForm'].rememberMe().control().setValue(true);

        component['onSSOLogin']();

        expect(authMock.startSSOLogin).toHaveBeenCalledWith({
            email: 'analyst@example.com',
            return_url: '/events?range=30d',
            remember_me: true
        });
        expect(navigate).toHaveBeenCalledWith('https://identity.example.com/authorize');
    });

    it('passes the one-time invitation to SSO when an existing user follows the emailed login link', () => {
        vi.spyOn(component as unknown as { navigateToSSOProvider: (authURL: string) => void }, 'navigateToSSOProvider').mockImplementation(() => undefined);
        returnUrl = '/accept-invite?token=invite-123';
        component['loginForm'].email().control().setValue('analyst@example.com');

        component['onSSOLogin']();

        expect(authMock.startSSOLogin).toHaveBeenCalledWith({
            email: 'analyst@example.com',
            invite_token: 'invite-123',
            return_url: '/dashboard',
            remember_me: false
        });
    });

    it('submits the email-only form through SSO instead of password login', () => {
        vi.spyOn(
            component as unknown as {
                navigateToSSOProvider: (authURL: string) => void;
            },
            'navigateToSSOProvider'
        ).mockImplementation(() => undefined);
        component['ssoAvailable'].set(true);
        component['selectAuthMethod']('sso');
        component['loginForm'].email().control().setValue('analyst@example.com');

        component.onSubmit();

        expect(authMock.startSSOLogin).toHaveBeenCalledWith({
            email: 'analyst@example.com',
            return_url: '/',
            remember_me: false
        });
        expect(authMock.login).not.toHaveBeenCalled();
    });

    it('waits for user intent after sign-out on a known passkey device', () => {
        window.localStorage.setItem('hitkeep.passkey.used_on_device', '1');
        try {
            component['isPasskeySupported'].set(true);
            component['sessionEndReason'].set('signed-out');
            expect(component['shouldAttemptConditionalPasskey']()).toBe(false);
            expect(component['shouldAttemptConditionalPasskey'](true)).toBe(true);
        } finally {
            window.localStorage.removeItem('hitkeep.passkey.used_on_device');
        }
    });

    it('does not start conditional passkey mediation in SSO mode', () => {
        window.localStorage.setItem('hitkeep.passkey.used_on_device', '1');
        component['isPasskeySupported'].set(true);
        component['authMode'].set('sso');

        expect(component['shouldAttemptConditionalPasskey']()).toBe(false);

        window.localStorage.removeItem('hitkeep.passkey.used_on_device');
    });

    it('requires a valid email before starting SSO', () => {
        component['loginForm'].email().control().setValue('not-an-email');

        component['onSSOLogin']();

        expect(authMock.startSSOLogin).not.toHaveBeenCalled();
        expect(component['loginForm'].email().touched()).toBe(true);
    });

    it('stores recovery-code MFA state from the login response', () => {
        authMock.login.mockReturnValueOnce(
            of({
                status: 'mfa_required' as const,
                challenge_token: 'challenge-123',
                factors: ['recovery_code' as const]
            })
        );

        component['loginForm'].email().control().setValue('user@example.com');
        component['loginForm'].password().control().setValue('password123');
        component.onSubmit();

        expect(component['mfaChallengeToken']()).toBe('challenge-123');
        expect(component['mfaHasRecoveryCode']()).toBe(true);
        expect(component['mfaHasTotp']()).toBe(false);
    });

    it('stores email-link MFA state from the login response', () => {
        authMock.login.mockReturnValueOnce(
            of({
                status: 'mfa_required' as const,
                challenge_token: 'challenge-email',
                factors: ['email_link' as const]
            })
        );

        component['loginForm'].email().control().setValue('user@example.com');
        component['loginForm'].password().control().setValue('password123');
        component.onSubmit();

        expect(component['mfaChallengeToken']()).toBe('challenge-email');
        expect(component['mfaHasEmailLink']()).toBe(true);
    });

    it('submits only the displayed code and retains leading zeroes', async () => {
        component['enterMfaState']({ status: 'mfa_required', challenge_token: 'both', factors: ['recovery_code', 'totp'] });
        await fixture.whenStable();
        const host = fixture.nativeElement as HTMLElement;
        expect(host.querySelector('#mfaCode')?.getAttribute('autocomplete')).toBe('one-time-code');
        expect(host.querySelector('#recoveryCode')).toBeNull();
        expect(host.querySelector('[href^="/signup"]')).toBeNull();
        component['loginForm'].mfaCode().control().setValue('012345');
        component.onSubmit();
        expect(authMock.verifyMfaTotp).toHaveBeenCalledWith('both', '012345');
        expect(authMock.verifyMfaRecoveryCode).not.toHaveBeenCalled();
    });

    it('switches to a recovery code without retaining or submitting the authenticator code', async () => {
        component['enterMfaState']({ status: 'mfa_required', challenge_token: 'both', factors: ['totp', 'recovery_code'] });
        component['loginForm'].mfaCode().control().setValue('123456');
        component['switchCodeMethod']();
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('#mfaCode')).toBeNull();
        expect(component['loginForm'].mfaCode().value()).toBe('');
        component['loginForm'].recoveryCode().control().setValue('ABCD-EFGH');
        component.onSubmit();
        expect(authMock.verifyMfaRecoveryCode).toHaveBeenCalledWith('both', 'ABCD-EFGH');
        expect(authMock.verifyMfaTotp).not.toHaveBeenCalled();
    });

    it('offers a fresh sign-in when the only factor is unavailable', async () => {
        component['isPasskeySupported'].set(false);
        component['loginForm'].password().control().setValue('test-only');
        component['enterMfaState']({ status: 'mfa_required', challenge_token: 'one', factors: ['passkey'] });
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).toContain('login.errors.passkeyNotSupported');
        expect(fixture.nativeElement.textContent).not.toContain('login.sendEmailLink');
        component['restartSignIn']();
        expect(component['isMfaRequired']()).toBe(false);
        expect(component['loginForm'].password().value()).toBe('');
        expect(component['isLoading']()).toBe(false);
    });

    it('renders one MFA fallback divider for passkey and email-link alternatives', () => {
        component['isPasskeySupported'].set(true);
        component['mfaChallengeToken'].set('challenge-fallback');
        component['mfaFactors'].set(['totp', 'passkey', 'email_link']);

        fixture.detectChanges();

        expect(fixture.nativeElement.querySelectorAll('app-auth-divider p-divider').length).toBe(1);
        expect(fixture.nativeElement.querySelectorAll('.hk-auth-actions-stack p-button').length).toBe(2);
    });

    it('verifies recovery code MFA with the current challenge token', () => {
        component['mfaChallengeToken'].set('challenge-456');
        component['mfaFactors'].set(['recovery_code']);
        component['loginForm'].recoveryCode().control().setValue('ABCD-EFGH');

        component['verifyRecoveryCodeMfa']();

        expect(authMock.verifyMfaRecoveryCode).toHaveBeenCalledWith('challenge-456', 'ABCD-EFGH');
    });

    it('requests an MFA email link with the current challenge token and return url', () => {
        returnUrl = '/events?range=30d';
        component['mfaChallengeToken'].set('challenge-789');
        component['mfaFactors'].set(['email_link']);

        component['requestEmailLinkMfa']();

        expect(authMock.requestMfaEmailLink).toHaveBeenCalledWith('challenge-789', '/events?range=30d');
        expect(component['infoMessage']()).toBe('login.emailLinkSent');
    });

    it('links hosted signup to the local signup route without regional cloud links', () => {
        const footer = (fixture.nativeElement as HTMLElement).querySelector('.hk-auth-footer');
        const signupLinks = Array.from(footer?.querySelectorAll<HTMLAnchorElement>('a[href$="/signup"]') ?? []);

        expect(signupLinks.length).toBe(1);
        expect(signupLinks[0]?.getAttribute('href')).toBe('/signup');
        expect(footer?.querySelector('a[href^="https://cloud.hitkeep"]')).toBeNull();
    });

    it('keeps Pro monthly on signup and password recovery links', async () => {
        plan = 'pro';
        billing = 'monthly';
        fixture.destroy();
        fixture = TestBed.createComponent(Login);
        component = fixture.componentInstance;
        fixture.detectChanges();
        await fixture.whenStable();

        const element = fixture.nativeElement as HTMLElement;
        const signup = element.querySelector<HTMLAnchorElement>('.hk-auth-footer a[href^="/signup?"]');
        const recovery = element.querySelector<HTMLAnchorElement>('a[href^="/forgot-password?"]');
        expect(signup).not.toBeNull();
        expect(recovery).not.toBeNull();
        for (const link of [signup, recovery]) {
            const params = new URL(link!.href).searchParams;
            expect(params.get('plan')).toBe('pro');
            expect(params.get('billing')).toBe('monthly');
            expect(params.has('token')).toBe(false);
            expect(params.has('email')).toBe(false);
        }
    });

    it('hides the signup link when hosted signup is unavailable', async () => {
        component['cloudStatus'].set({
            hosted: false,
            signup_enabled: true,
            jurisdiction: 'EU'
        });
        await fixture.whenStable();
        expect((fixture.nativeElement as HTMLElement).querySelector('.hk-auth-footer a[href$="/signup"]')).toBeNull();

        component['cloudStatus'].set({
            hosted: true,
            signup_enabled: false,
            jurisdiction: 'EU'
        });
        await fixture.whenStable();
        expect((fixture.nativeElement as HTMLElement).querySelector('.hk-auth-footer a[href$="/signup"]')).toBeNull();
    });

    it('offers one unchecked session choice in the card footer and uses the instance duration', async () => {
        component['isPasskeySupported'].set(true);
        component['rememberDays'].set(1);
        await fixture.whenStable();
        const host = fixture.nativeElement as HTMLElement;
        const choice = host.querySelector<HTMLInputElement>('#rememberMe')!;
        expect(choice.checked).toBe(false);
        expect(host.querySelector('#remember-label')?.textContent).toContain('login.rememberOneDay');
        const firstMethod = host.querySelector('[data-auth-method]')!;
        expect(firstMethod.getAttribute('data-auth-method')).toBe('passkey');
        expect(firstMethod.compareDocumentPosition(choice) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
        expect(choice.closest('.hk-auth-card__footer')).not.toBeNull();
        expect(host.querySelector('#email')?.getAttribute('autocomplete')).toBe('username webauthn');
    });

    it('does not start a challenge when conditional mediation is unavailable', async () => {
        vi.stubGlobal('PublicKeyCredential', { isConditionalMediationAvailable: async () => false });
        try {
            await component['startConditionalPasskeyLogin']();
            expect(authMock.startPasskeyLogin).not.toHaveBeenCalled();
            expect(component['passkeyNotice']()).toBe(false);
        } finally {
            vi.unstubAllGlobals();
        }
    });

    it('cancels pending autofill discovery when leaving the route', async () => {
        vi.stubGlobal('PublicKeyCredential', { isConditionalMediationAvailable: async () => true });
        try {
            const pending = component['startConditionalPasskeyLogin']();
            fixture.destroy();
            await pending;
            expect(authMock.startPasskeyLogin).not.toHaveBeenCalled();
        } finally {
            vi.unstubAllGlobals();
        }
    });

    it('treats a dismissed chooser as retryable and releases the form', async () => {
        component['isPasskeySupported'].set(true);
        const get = vi.fn().mockRejectedValue(new DOMException('Cancelled', 'NotAllowedError'));
        vi.stubGlobal('navigator', { credentials: { get } });
        try {
            const start = of({ challenge_token: 'test', publicKey: { challenge: 'AQID', timeout: 30000 } });
            authMock.startPasskeyLogin.mockReturnValueOnce(start).mockReturnValueOnce(start);
            await Promise.all([component['onPasskeyLogin'](), component['onPasskeyLogin']()]);
            expect(get).toHaveBeenCalledTimes(1);
            expect(component['isPasskeyLoading']()).toBe(false);
            expect(component['passkeyNotice']()).toBe(true);
            expect(component['errorMessage']()).toBeNull();
            await component['onPasskeyLogin']();
            expect(get).toHaveBeenCalledTimes(2);
            expect(authMock.finishPasskeyLogin).not.toHaveBeenCalled();
        } finally {
            vi.unstubAllGlobals();
        }
    });

    it('discards expired challenges before switching from autofill to the chooser', async () => {
        const now = vi.spyOn(Date, 'now').mockReturnValue(1000);
        try {
            authMock.startPasskeyLogin.mockReturnValueOnce(of({ challenge_token: 'old', publicKey: { challenge: 'AQID', timeout: 30000 } }));
            await component['getStandalonePasskeyStart']();
            now.mockReturnValue(31000);
            await component['getStandalonePasskeyStart']();
            expect(authMock.startPasskeyLogin).toHaveBeenCalledTimes(2);
        } finally {
            now.mockRestore();
        }
    });

    it('reuses a single passkey start request for concurrent standalone login attempts', async () => {
        authMock.startPasskeyLogin.mockReturnValueOnce(
            of({
                challenge_token: 'challenge-789',
                publicKey: {
                    challenge: 'challenge-bytes',
                    rpId: 'analytics.example.com',
                    timeout: 300000,
                    userVerification: 'required' as UserVerificationRequirement
                }
            })
        );

        const [first, second] = await Promise.all([component['getStandalonePasskeyStart'](), component['getStandalonePasskeyStart']()]);

        expect(authMock.startPasskeyLogin).toHaveBeenCalledTimes(1);
        expect(first.challenge_token).toBe('challenge-789');
        expect(second.challenge_token).toBe('challenge-789');
    });
    it('resumes the server-owned SSO MFA challenge and keeps its deletion return', () => {
        returnUrl = `/settings?deletion_attempt=${'a'.repeat(43)}`;
        fragment = 'mfa_challenge=12345678-1234-1234-1234-123456789abc';
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        fixture = TestBed.createComponent(Login);
        component = fixture.componentInstance;
        expect(authMock.resumeMfa).toHaveBeenCalledWith('12345678-1234-1234-1234-123456789abc');
        expect(navigate).toHaveBeenCalledWith([], expect.objectContaining({ queryParamsHandling: 'preserve', replaceUrl: true }));
        expect(component['isMfaRequired']()).toBe(true);
        expect(component['mfaFactors']()).toEqual(['totp']);
        expect(authMock.login).not.toHaveBeenCalled();
    });

    it('does not resume a fragment for an unrelated return', () => {
        fragment = 'mfa_challenge=12345678-1234-1234-1234-123456789abc';
        authMock.resumeMfa.mockClear();
        fixture = TestBed.createComponent(Login);
        expect(authMock.resumeMfa).not.toHaveBeenCalled();
    });
});
