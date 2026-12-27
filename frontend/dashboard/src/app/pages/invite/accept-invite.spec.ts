import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ActivatedRoute, Router, convertToParamMap, provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { vi } from 'vitest';

import { AuthService } from '@services/auth.service';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';

import { AcceptInvite } from './accept-invite';

describe('AcceptInvite', () => {
    let fixture: ComponentFixture<AcceptInvite>;
    let queryParams: Record<string, string>;

    beforeEach(async () => {
        queryParams = {};

        await TestBed.configureTestingModule({
            imports: [
                AcceptInvite,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    translocoConfig: {
                        availableLangs: ['en', 'de'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([]),
                {
                    provide: ActivatedRoute,
                    useValue: {
                        snapshot: {
                            get queryParamMap() {
                                return convertToParamMap(queryParams);
                            }
                        }
                    }
                }
            ]
        }).compileComponents();
    });

    afterEach(() => {
        TestBed.inject(HttpTestingController).verify();
    });

    it('shows an invitation-specific error when the token is missing', () => {
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('[role="alert"]')?.textContent).toContain('Invalid invitation link. The token is missing.');
        TestBed.inject(HttpTestingController).expectNone('/api/auth/accept-invite');
    });

    it('shows invitation-local guidance after an OIDC callback error', () => {
        queryParams = { token: 'retry-token', error: 'sso_provider_error' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);

        expect(fixture.nativeElement.textContent).toContain('We could not complete SSO for this invitation. Try again.');
    });

    it('keeps invite acceptance local when the password is invalid', () => {
        queryParams = { token: 'invite-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);

        const form = fixture.nativeElement.querySelector('form') as HTMLFormElement;
        form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Must be at least 8 characters.');
        TestBed.inject(HttpTestingController).expectNone('/api/auth/accept-invite');
    });

    it('offers SSO for the invited team and preserves the invite token when starting OIDC', async () => {
        queryParams = { token: 'sso-invite-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        const component = fixture.componentInstance;
        const navigate = vi
            .spyOn(
                component as unknown as {
                    navigateToSSOProvider: (authURL: string) => void;
                },
                'navigateToSSOProvider'
            )
            .mockImplementation(() => undefined);
        fixture.detectChanges();

        flushSocialProviders();
        TestBed.inject(HttpTestingController).expectOne('/api/auth/session').flush('Unauthorized', { status: 401, statusText: 'Unauthorized' });
        await fixture.whenStable();
        const availability = TestBed.inject(HttpTestingController).expectOne('/api/auth/sso/invite');
        expect(availability.request.method).toBe('POST');
        expect(availability.request.body).toEqual({
            invite_token: 'sso-invite-token'
        });
        availability.flush({ enabled: true });
        await fixture.whenStable();

        const ssoButton = fixture.nativeElement.querySelector('[data-auth-method="sso"] button') as HTMLButtonElement;
        expect(ssoButton).toBeTruthy();
        ssoButton.click();

        const start = TestBed.inject(HttpTestingController).expectOne('/api/auth/sso/start');
        expect(start.request.body).toEqual({
            invite_token: 'sso-invite-token',
            return_url: '/dashboard'
        });
        start.flush({ auth_url: 'https://identity.example.com/authorize' });
        await fixture.whenStable();

        expect(navigate).toHaveBeenCalledWith('https://identity.example.com/authorize');
    });

    it('offers configured social providers without requiring social signup to be open', async () => {
        queryParams = { token: 'social-invite-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        const component = fixture.componentInstance;
        const navigate = vi.spyOn(component as unknown as { navigateToSSOProvider: (authURL: string) => void }, 'navigateToSSOProvider').mockImplementation(() => undefined);
        fixture.detectChanges();

        TestBed.inject(HttpTestingController)
            .expectOne('/api/auth/social/providers')
            .flush({ providers: [{ id: 'google', display_name: 'Google' }], signup_enabled: false });
        TestBed.inject(HttpTestingController).expectOne('/api/auth/session').flush('Unauthorized', { status: 401, statusText: 'Unauthorized' });
        const availability = TestBed.inject(HttpTestingController).expectOne('/api/auth/sso/invite');
        availability.flush({ enabled: false });
        await fixture.whenStable();

        expect(component['authMethods']()[0]?.providerIcon).toBe('google');
        expect(fixture.nativeElement.querySelector('app-social-provider-icon[data-provider-icon="google"]')).toBeTruthy();

        const button = fixture.nativeElement.querySelector('[data-auth-method="google"] button') as HTMLButtonElement;
        expect(button).toBeTruthy();
        button.click();
        const start = TestBed.inject(HttpTestingController).expectOne('/api/auth/social/google/start');
        expect(start.request.body).toEqual({
            flow: 'invite',
            invite_token: 'social-invite-token',
            return_url: '/dashboard'
        });
        start.flush({ auth_url: 'https://accounts.example.com/authorize' });
        await fixture.whenStable();
        expect(navigate).toHaveBeenCalledWith('https://accounts.example.com/authorize');
    });

    it('accepts an invitation with the token and password, signs in, and enters the dashboard', () => {
        const navigateSpy = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
        queryParams = { token: 'invite-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);

        const input = fixture.nativeElement.querySelector('input[type="password"]') as HTMLInputElement;
        input.value = 'password123';
        input.dispatchEvent(new Event('input'));
        fixture.detectChanges();

        const form = fixture.nativeElement.querySelector('form') as HTMLFormElement;
        form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));

        const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/accept-invite');
        expect(request.request.method).toBe('POST');
        expect(request.request.body).toEqual({
            token: 'invite-token',
            password: 'password123'
        });
        request.flush({ status: 'ok' });
        fixture.detectChanges();

        expect(TestBed.inject(AuthService).isAuthenticated()).toBe(true);
        expect(navigateSpy).toHaveBeenCalledWith('/dashboard');
    });

    it('requires the invited team provider even with a local session and social providers', () => {
        TestBed.inject(AuthService).markAuthenticated();
        queryParams = { token: 'managed-team-invite' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        const http = TestBed.inject(HttpTestingController);
        http.expectOne('/api/auth/social/providers').flush({ providers: [{ id: 'google', display_name: 'Google' }] });
        http.expectOne('/api/auth/sso/invite').flush({ enabled: true, required: true });
        fixture.detectChanges();
        http.expectNone('/api/auth/accept-invite');
        expect(fixture.nativeElement.querySelector('[data-auth-method="sso"] button')).toBeTruthy();
        expect(fixture.nativeElement.querySelector('[data-auth-method="google"], input[type="password"]')).toBeNull();
    });

    it('accepts an invitation with only the token when the user is already signed in', () => {
        const navigateSpy = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
        TestBed.inject(AuthService).markAuthenticated();
        queryParams = { token: 'existing-user-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();

        flushSocialProviders();
        TestBed.inject(HttpTestingController).expectOne('/api/auth/sso/invite').flush({ enabled: false });
        const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/accept-invite');
        expect(request.request.method).toBe('POST');
        expect(request.request.body).toEqual({ token: 'existing-user-token' });
        request.flush({ status: 'ok' });
        fixture.detectChanges();

        TestBed.inject(HttpTestingController).expectNone('/api/auth/session');
        expect(navigateSpy).toHaveBeenCalledWith('/dashboard');
    });

    it('shows a sign-in CTA when an existing user invite requires login', () => {
        const navigateSpy = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        queryParams = { token: 'existing-user-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);

        enterPasswordAndSubmit(fixture, 'password123');

        const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/accept-invite');
        expect(request.request.body).toEqual({
            token: 'existing-user-token',
            password: 'password123'
        });
        request.flush(
            { code: 'invite_login_required' },
            {
                status: 401,
                statusText: 'Unauthorized'
            }
        );
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Sign in with the email address that received this invite to accept it.');
        const signInButton = fixture.nativeElement.querySelector('button[type="button"]') as HTMLButtonElement;
        signInButton.click();

        expect(navigateSpy).toHaveBeenCalledWith(['/login'], {
            queryParams: { returnUrl: '/accept-invite?token=existing-user-token' }
        });
    });

    it('shows an expired invitation error for bad invite tokens', () => {
        queryParams = { token: 'expired-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);

        enterPasswordAndSubmit(fixture, 'password123');

        const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/accept-invite');
        request.flush(
            { code: 'invite_invalid_or_expired' },
            {
                status: 400,
                statusText: 'Bad Request'
            }
        );
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('This invitation link has expired or is invalid.');
        expect(fixture.nativeElement.querySelector('form,button')).toBeNull();
    });

    it('keeps the current session until a deliberate switch succeeds and preserves the invite for sign-in or password setup', async () => {
        TestBed.inject(TranslocoService).setActiveLang('de');
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        const auth = TestBed.inject(AuthService);
        const http = TestBed.inject(HttpTestingController);
        auth.markAuthenticated();
        queryParams = { token: 'pending-invite' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushSocialProviders();
        http.expectOne('/api/auth/sso/invite').flush({ enabled: false });
        http.expectOne('/api/auth/accept-invite').flush({ code: 'invite_email_mismatch' }, { status: 403, statusText: 'Forbidden' });
        await fixture.whenStable();

        expect(auth.isAuthenticated()).toBe(true);
        http.expectNone('/api/logout');
        expect(fixture.nativeElement.textContent).toContain(de.invite.accept.errors.accountMismatch);
        expect(fixture.nativeElement.textContent).not.toContain(de.invite.accept.errors.teamLimit);
        expect(fixture.nativeElement.querySelector('form')).toBeNull();
        const switchButton = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
        expect(switchButton.textContent).toContain(de.invite.accept.switchAccount);
        expect(document.activeElement).toBe(switchButton);
        switchButton.click();
        fixture.detectChanges();
        expect(switchButton.disabled).toBe(true);
        http.expectOne('/api/logout').flush(null, { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        expect(auth.isAuthenticated()).toBe(true);
        expect(fixture.nativeElement.textContent).toContain(de.invite.accept.errors.switchFailed);
        expect(navigate).not.toHaveBeenCalled();

        switchButton.click();
        http.expectOne('/api/logout').flush(null);
        await fixture.whenStable();
        expect(auth.isAuthenticated()).toBe(false);
        expect(navigate).not.toHaveBeenCalled();
        expect(fixture.nativeElement.querySelector('form')).toBeTruthy();
        const login = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
        expect(login.textContent).toContain(de.invite.accept.signIn);
        expect(document.activeElement).toBe(login);
        login.click();
        expect(navigate).toHaveBeenCalledWith(['/login'], { queryParams: { returnUrl: '/accept-invite?token=pending-invite' } });
    });

    it('does not infer a team limit or offer a switch from an unrecognized forbidden response', () => {
        queryParams = { token: 'pending-invite' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);
        enterPasswordAndSubmit(fixture, 'password123');
        TestBed.inject(HttpTestingController).expectOne('/api/auth/accept-invite').flush('Invite does not match signed-in user', { status: 403, statusText: 'Forbidden' });
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain(en.invite.accept.errors.acceptFailed);
        expect(fixture.nativeElement.textContent).not.toContain(en.invite.accept.switchAccount);
        expect(fixture.nativeElement.textContent).not.toContain(en.invite.accept.errors.teamLimit);
    });

    it('shows cloud team-limit guidance when the invite cannot be accepted', () => {
        queryParams = { token: 'team-limit-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);

        enterPasswordAndSubmit(fixture, 'password123');

        const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/accept-invite');
        request.flush(
            { code: 'team_membership_limit' },
            {
                status: 403,
                statusText: 'Forbidden'
            }
        );
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain(en.invite.accept.errors.teamLimit);
        expect(fixture.nativeElement.querySelector('form,button')).toBeNull();
        TestBed.inject(HttpTestingController).expectNone('/api/logout');
    });

    it('shows a generic invitation error for unexpected failures', () => {
        queryParams = { token: 'server-error-token' };
        fixture = TestBed.createComponent(AcceptInvite);
        fixture.detectChanges();
        flushUnauthenticatedSession(fixture);

        enterPasswordAndSubmit(fixture, 'password123');

        const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/accept-invite');
        request.flush('Internal server error', {
            status: 500,
            statusText: 'Internal Server Error'
        });
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('We could not accept this invitation. Please try again.');
    });
});

function flushUnauthenticatedSession(fixture: ComponentFixture<AcceptInvite>): void {
    flushSocialProviders();
    const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/session');
    expect(request.request.method).toBe('GET');
    request.flush('Unauthorized', { status: 401, statusText: 'Unauthorized' });
    fixture.detectChanges();
    const availability = TestBed.inject(HttpTestingController).expectOne('/api/auth/sso/invite');
    expect(availability.request.body).toEqual({
        invite_token: fixture.componentInstance['token']
    });
    availability.flush({ enabled: false });
    fixture.detectChanges();
}

function flushSocialProviders(): void {
    const request = TestBed.inject(HttpTestingController).expectOne('/api/auth/social/providers');
    expect(request.request.method).toBe('GET');
    request.flush({ providers: [], signup_enabled: false });
}

function enterPasswordAndSubmit(fixture: ComponentFixture<AcceptInvite>, password: string): void {
    const input = fixture.nativeElement.querySelector('input[type="password"]') as HTMLInputElement;
    input.value = password;
    input.dispatchEvent(new Event('input'));
    fixture.detectChanges();

    const form = fixture.nativeElement.querySelector('form') as HTMLFormElement;
    form.dispatchEvent(new Event('submit', { bubbles: true, cancelable: true }));
}
