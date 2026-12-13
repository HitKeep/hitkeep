import { TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter, Router } from '@angular/router';
import { vi } from 'vitest';

import { SKIP_AUTH_REDIRECT } from '@core/interceptors/auth.interceptor';
import { ROUTE_CRITICAL_REQUEST_TIMEOUT_MS } from './application-error-navigation.service';
import { SESSION_END_STATE_KEY, SessionEndNavigationService, createSessionEndState } from './session-end-navigation.service';
import { AuthService, AuthSession } from './auth.service';
import { UserProfileService } from './user-profile.service';

describe('AuthService session termination', () => {
    let auth: AuthService;
    let http: HttpTestingController;
    let navigate: ReturnType<typeof vi.spyOn>;

    beforeEach(() => {
        TestBed.configureTestingModule({
            providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])]
        });
        auth = TestBed.inject(AuthService);
        http = TestBed.inject(HttpTestingController);
        navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
    });

    afterEach(() => {
        auth.markUnauthenticated();
        vi.useRealTimers();
        http.verify();
        vi.restoreAllMocks();
    });

    it('only claims sign-out after the server confirms a retry', () => {
        auth.logout().subscribe({ error: () => undefined });
        http.expectOne('/api/logout').flush('unavailable', { status: 503, statusText: 'Service Unavailable' });

        expect(navigate).not.toHaveBeenCalled();
        expect(auth.signOutFailed()).toBe(true);
        auth.logout().subscribe();
        http.expectOne('/api/logout').flush({ status: 'ok' });
        expect(auth.signOutFailed()).toBe(false);
        expect(navigate.mock.calls[0]?.[0]).toEqual(['/login']);
        expect(navigate.mock.calls[0]?.[1]?.replaceUrl).toBe(true);
        expect(navigate.mock.calls[0]?.[1]?.state).toEqual({ [SESSION_END_STATE_KEY]: createSessionEndState('signed-out') });
    });

    it('does not end the session when a logout request is cancelled', () => {
        const subscription = auth.logout().subscribe({ error: () => undefined });
        http.expectOne('/api/logout');

        subscription.unsubscribe();

        expect(navigate).not.toHaveBeenCalled();
    });

    describe('session deadline', () => {
        const bootstrap = { method: 'GET', url: '/api/user/bootstrap' };
        const extension = { method: 'POST', url: '/api/auth/session/extend' };
        let hidden: boolean;

        function session(seconds: number, rememberedSeconds?: number): AuthSession {
            return {
                expires_at: new Date(Date.now() + seconds * 1000).toISOString(),
                issued_at: new Date(Date.now()).toISOString(),
                duration_seconds: seconds,
                warning_seconds: 1,
                extendable: true,
                timing_adjustable: true,
                remembered: rememberedSeconds !== undefined,
                remember_expires_at: rememberedSeconds === undefined ? null : new Date(Date.now() + rememberedSeconds * 1000).toISOString(),
                remember_me_duration_days: 30
            };
        }

        beforeEach(() => {
            vi.useFakeTimers();
            hidden = false;
            vi.spyOn(document, 'hidden', 'get').mockImplementation(() => hidden);
            TestBed.inject(UserProfileService).profile.set({ id: 'current', email: 'current@example.test', display_name: 'Current', avatar_url: '' });
            auth.applySession(session(1));
        });

        it('only routes to login once the server confirms expiry', () => {
            vi.advanceTimersByTime(1000);
            const check = http.expectOne(bootstrap);
            expect(check.request.context.get(SKIP_AUTH_REDIRECT)).toBe(true);
            expect(navigate).not.toHaveBeenCalled();
            check.flush('unauthorized', { status: 401, statusText: 'Unauthorized' });
            vi.advanceTimersByTime(5000);

            expect(auth.session()).toBeNull();
            expect(navigate).toHaveBeenCalledTimes(1);
            expect(navigate.mock.calls[0]?.[0]).toEqual(['/login']);
            expect(navigate.mock.calls[0]?.[1]?.replaceUrl).toBe(true);
            expect(navigate.mock.calls[0]?.[1]?.state).toEqual({ [SESSION_END_STATE_KEY]: createSessionEndState('session-ended') });
        });

        it('checks once on wake and accepts a later deadline from another tab for the same account', () => {
            hidden = true;
            vi.advanceTimersByTime(5000);
            http.expectNone(bootstrap);
            hidden = false;
            document.dispatchEvent(new Event('visibilitychange'));
            const check = http.expectOne(bootstrap);
            vi.advanceTimersByTime(3000);
            document.dispatchEvent(new Event('visibilitychange'));
            auth.recheckSession();
            auth.extendSession().subscribe();
            http.expectNone(bootstrap);
            http.expectNone(extension);
            const refreshed = session(30);
            check.flush({ session: refreshed, profile: { id: 'current' } });
            vi.advanceTimersByTime(29_000);
            expect(auth.session()).toEqual(refreshed);
            expect(auth.sessionWarningActive()).toBe(true);
            expect(auth.sessionLoading()).toBe(false);
            expect(navigate).not.toHaveBeenCalled();
        });

        it('honors remembered and restored JWT deadlines without sliding either one', () => {
            auth.applySession(session(1, 5));
            vi.advanceTimersByTime(4000);
            expect(auth.sessionRemainingSeconds()).toBe(0);
            expect(auth.sessionDisplayRemainingSeconds()).toBe(1);
            http.expectNone(bootstrap);
            vi.advanceTimersByTime(1000);
            http.expectOne(bootstrap).flush({ session: session(5, 2), profile: { id: 'current' } });
            vi.advanceTimersByTime(4000);
            http.expectNone(bootstrap);
            vi.advanceTimersByTime(1000);
            http.expectOne(bootstrap).flush('expired', { status: 401, statusText: 'Unauthorized' });
            http.expectNone(extension);
            expect(navigate).toHaveBeenCalledTimes(1);
        });

        it('uses server time when the browser believes the same deadline already passed', () => {
            const original = session(1);
            auth.applySession(original);
            vi.advanceTimersByTime(1000);
            const serverTime = new Date(Date.parse(original.expires_at) - 30_000).toUTCString();
            http.expectOne(bootstrap).flush({ session: original, profile: { id: 'current' } }, { headers: { Date: serverTime } });
            vi.advanceTimersByTime(10_000);
            expect(auth.sessionRemainingSeconds()).toBeGreaterThanOrEqual(20);
            expect(auth.sessionCheckFailed()).toBe(false);
            http.expectNone(bootstrap);
        });

        it('discards the dashboard on an account change without signing out the other tab', () => {
            const restart = vi.spyOn(TestBed.inject(SessionEndNavigationService), 'restartAfterAccountChange').mockImplementation(() => undefined);
            vi.advanceTimersByTime(1000);
            http.expectOne(bootstrap).flush({ session: session(30), profile: { id: 'someone-else' } });
            expect(auth.session()).toBeNull();
            expect(restart).toHaveBeenCalledOnce();
            expect(navigate).not.toHaveBeenCalled();
            http.expectNone('/api/logout');
        });

        it('waits for one explicit extension across expiry and never sends a competing check', () => {
            auth.extendSession().subscribe();
            auth.extendSession().subscribe();
            vi.advanceTimersByTime(3000);
            expect(auth.sessionExtending()).toBe(true);
            http.expectNone(bootstrap);
            const refreshed = session(60);
            http.expectOne(extension).flush(refreshed);
            vi.advanceTimersByTime(3000);
            expect(auth.session()).toEqual(refreshed);
            expect(auth.sessionExtending()).toBe(false);
            expect(navigate).not.toHaveBeenCalled();
        });

        it('confirms expiry after a failed extension without replaying it', () => {
            auth.extendSession().subscribe({ error: () => undefined });
            vi.advanceTimersByTime(2000);
            http.expectOne(extension).flush('unavailable', { status: 503, statusText: 'Unavailable' });
            vi.advanceTimersByTime(1000);
            http.expectOne(bootstrap).flush({ session: session(10), profile: { id: 'current' } });
            expect(auth.isAuthenticated()).toBe(true);
            expect(navigate).not.toHaveBeenCalled();
        });

        it('cancels a stale check when a new bootstrap arrives', () => {
            vi.advanceTimersByTime(1000);
            const check = http.expectOne(bootstrap);
            auth.applySession(session(15));
            expect(check.cancelled).toBe(true);
            expect(auth.sessionLoading()).toBe(false);
            expect(auth.sessionRemainingSeconds()).toBe(15);
        });

        it.each(['check', 'extension'])('lets explicit logout supersede a pending %s', (operation) => {
            if (operation === 'extension') auth.extendSession().subscribe();
            vi.advanceTimersByTime(1000);
            const pending = http.expectOne(operation === 'extension' ? extension : bootstrap);
            auth.logout().subscribe();
            expect(pending.cancelled).toBe(true);
            vi.advanceTimersByTime(5000);
            http.expectOne('/api/logout').flush(null);
            expect(auth.session()).toBeNull();
            expect(navigate.mock.calls[0]?.[1]?.state).toEqual({ [SESSION_END_STATE_KEY]: createSessionEndState('signed-out') });
        });

        it('keeps the deadline locked offline and retries once on reconnect', () => {
            vi.advanceTimersByTime(1000);
            http.expectOne(bootstrap).error(new ProgressEvent('error'));
            vi.advanceTimersByTime(60_000);
            expect(auth.sessionExpired()).toBe(true);
            expect(auth.sessionCheckFailed()).toBe(true);
            expect(navigate).not.toHaveBeenCalled();
            http.expectNone(bootstrap);
            window.dispatchEvent(new Event('online'));
            window.dispatchEvent(new Event('online'));
            http.expectOne(bootstrap).flush({ session: session(15), profile: { id: 'current' } });
            expect(auth.sessionExpired()).toBe(false);
            expect(auth.sessionCheckFailed()).toBe(false);
        });

        it('allows a manual retry after timeout and does not poll on a stale response', () => {
            vi.advanceTimersByTime(1000);
            const check = http.expectOne(bootstrap);
            vi.advanceTimersByTime(ROUTE_CRITICAL_REQUEST_TIMEOUT_MS);
            expect(check.cancelled).toBe(true);
            expect(auth.sessionCheckFailed()).toBe(true);
            auth.recheckSession();
            http.expectOne(bootstrap).flush({ session: auth.session(), profile: { id: 'current' } });
            vi.advanceTimersByTime(60_000);
            expect(auth.sessionCheckFailed()).toBe(true);
            expect(navigate).not.toHaveBeenCalled();
            http.expectNone(bootstrap);
        });

        it('keeps the dashboard locked on service errors until an explicit retry succeeds', () => {
            vi.advanceTimersByTime(1000);
            http.expectOne(bootstrap).flush('unavailable', { status: 503, statusText: 'Unavailable' });
            vi.advanceTimersByTime(5000);
            expect(auth.sessionCheckFailed()).toBe(true);
            expect(auth.sessionExpired()).toBe(true);
            expect(navigate).not.toHaveBeenCalled();
            http.expectNone(bootstrap);
            auth.recheckSession();
            http.expectOne(bootstrap).flush({ session: session(30), profile: { id: 'current' } });
            expect(auth.sessionExpired()).toBe(false);
        });
    });
});
