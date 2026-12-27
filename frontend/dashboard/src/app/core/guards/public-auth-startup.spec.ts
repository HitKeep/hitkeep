import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, ActivatedRouteSnapshot, convertToParamMap, GuardResult, provideRouter, RouterStateSnapshot } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { firstValueFrom, Observable } from 'rxjs';
import { vi } from 'vitest';

import { Login } from '@pages/login/login';
import { Signup } from '@pages/signup/signup';
import { AnalyticsService } from '@services/analytics.service';
import { CloudSignupTrackingService } from '@services/cloud-signup-tracking.service';
import { cloudSignupGuard } from './cloud-signup-guard';
import { setupGuard } from './setup-guard';

describe('public authentication startup', () => {
    const route = { snapshot: {} as ActivatedRouteSnapshot };
    const hosted = { needs_setup: false, version: 'test', cloud: { hosted: true, signup_enabled: true, jurisdiction: 'EU' } };
    const providers = [{ id: 'github', display_name: 'GitHub' }];
    let http: HttpTestingController;

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [TranslocoTestingModule.forRoot({ langs: { en: {}, de: {} }, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en' }, preloadLangs: true })],
            providers: [
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                provideTranslocoLocale({ langToLocaleMapping: { en: 'en-US', de: 'de-DE' } }),
                { provide: ActivatedRoute, useValue: route },
                { provide: CloudSignupTrackingService, useValue: { install: vi.fn(), trackEvent: vi.fn() } }
            ]
        })
            .overrideComponent(Login, { set: { imports: [], template: '<div></div>' } })
            .overrideComponent(Signup, { set: { imports: [], template: '<div></div>' } });
        http = TestBed.inject(HttpTestingController);
    });

    afterEach(() => http.verify());

    function navigate(path: 'login' | 'signup' | 'signup/social/complete', query: Record<string, string> = {}) {
        route.snapshot = { routeConfig: { path }, queryParamMap: convertToParamMap(query), fragment: null } as ActivatedRouteSnapshot;
        const guard = path === 'login' ? setupGuard : cloudSignupGuard;
        return firstValueFrom(TestBed.runInInjectionContext(() => guard(route.snapshot, { url: '/' + path } as RouterStateSnapshot)) as Observable<GuardResult>);
    }

    it('overlaps login discovery with a single status read and keeps password entry when SSO arrives late', async () => {
        TestBed.inject(AnalyticsService).getSystemStatus().subscribe();
        const allowed = navigate('login', { method: 'sso' });
        const sso = http.expectOne('/api/auth/sso');
        http.expectOne('/api/auth/social/providers').flush({ providers, signup_enabled: false });
        http.expectOne('/api/status').flush(hosted);
        expect(await allowed).toBe(true);

        const login = TestBed.createComponent(Login).componentInstance;
        expect(login['showSignupLink']()).toBe(true);
        expect(login['socialProviders']()).toEqual(providers);
        login['loginForm'].password().control().setValue('test');
        sso.flush({ enabled: true });
        expect(login['ssoAvailable']()).toBe(true);
        expect(login['authMode']()).toBe('password');
    });

    it('uses a fresh snapshot on a later login and keeps the language on signup and recovery links', async () => {
        TestBed.inject(TranslocoService).setActiveLang('de');
        for (const enabled of [false, true]) {
            const allowed = navigate('login', { lang: 'de', method: 'sso', plan: 'pro', billing: 'annual' });
            http.expectOne('/api/auth/social/providers').flush(null, { status: 503, statusText: 'Unavailable' });
            http.expectOne('/api/auth/sso').flush({ enabled });
            http.expectOne('/api/status').flush(hosted);
            expect(await allowed).toBe(true);
            const fixture = TestBed.createComponent(Login);
            const login = fixture.componentInstance;
            expect(login['authMode']()).toBe(enabled ? 'sso' : 'password');
            expect(login['socialProviders']()).toEqual([]);
            expect(login['signupQueryParams']).toEqual({ lang: 'de', plan: 'pro', billing: 'annual' });
            expect(login['recoveryQueryParams']).toEqual(login['signupQueryParams']);
            fixture.destroy();
        }
    });

    it('starts signup discovery alongside the profile check and reuses the hosted status for plans', async () => {
        const allowed = navigate('signup');
        http.expectNone('/api/auth/social/providers');
        http.expectOne('/api/status').flush(hosted);
        const social = http.expectOne('/api/auth/social/providers');
        http.expectNone('/api/cloud/plans');
        http.expectOne('/api/user/profile').flush(null, { status: 401, statusText: 'Unauthorized' });
        expect(await allowed).toBe(true);

        const signup = TestBed.createComponent(Signup).componentInstance;
        http.expectOne('/api/cloud/plans').flush([]);
        social.flush({ providers, signup_enabled: false });
        expect(signup['socialMethods']()).toEqual([]);
    });

    for (const [label, path, query, destination] of [
        ['annual pricing link', 'signup', { plan: 'Business', billing: 'Annual', region: 'eu', email: 'user@example.com', utm_source: 'pricing' }, '/admin/team?purchase=review&plan=business&billing=annual'],
        ['default billing interval', 'signup', { plan: 'pro' }, '/admin/team?purchase=review&plan=pro&billing=monthly'],
        ['Free plan', 'signup', { plan: 'free', billing: 'annual' }, '/dashboard'],
        ['unknown plan', 'signup', { plan: 'unknown' }, '/dashboard'],
        ['different region', 'signup', { plan: 'pro', region: 'US' }, '/dashboard'],
        ['OAuth signup', 'signup', { plan: 'pro', oauth: '1' }, '/dashboard'],
        ['return destination', 'signup', { plan: 'pro', returnUrl: '/dashboard' }, '/dashboard'],
        ['social completion', 'signup/social/complete', { plan: 'pro' }, '/dashboard']
    ] as const) {
        it(`routes signed-in visitors from a signup link with ${label}`, async () => {
            const result = navigate(path, query);
            http.expectOne('/api/status').flush(hosted);
            if (path === 'signup') http.expectOne('/api/auth/social/providers').flush({ providers, signup_enabled: true });
            http.expectOne('/api/user/profile').flush({ id: 'user' });
            expect(String(await result)).toBe(destination);
        });
    }

    it.each([
        ['us', '/admin/team?purchase=review&plan=pro&billing=annual'],
        ['us-east-1', '/dashboard']
    ])('checks signup region %s against the US jurisdiction independently of the hosting region', async (region, destination) => {
        const result = navigate('signup', { plan: 'pro', billing: 'annual', region });
        http.expectOne('/api/status').flush({ ...hosted, cloud: { ...hosted.cloud, jurisdiction: 'US', region: 'us-east-1' } });
        http.expectOne('/api/auth/social/providers').flush({ providers, signup_enabled: true });
        http.expectOne('/api/user/profile').flush({ id: 'user' });
        expect(String(await result)).toBe(destination);
    });

    it('redirects disabled signup with only the supported language and skips discovery', async () => {
        const allowed = navigate('signup', { lang: 'de-DE', email: 'user@example.com' });
        http.expectOne('/api/status').flush({ needs_setup: false });
        expect(String(await allowed)).toBe('/login?lang=de');
    });
});
