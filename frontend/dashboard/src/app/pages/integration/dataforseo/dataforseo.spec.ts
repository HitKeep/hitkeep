import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Component } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { vi } from 'vitest';
import { TEAM_CAPABILITIES } from '@core/access/capabilities';
import { authInterceptor } from '@core/interceptors/auth.interceptor';
import { DASHBOARD_LOCALE_MAPPING } from '@core/i18n/supported-locales';
import { AuthService } from '@services/auth.service';
import { DataForSEOStatus } from '@services/dataforseo.service';
import { PermissionService } from '@services/permission.service';
import { SessionEndNavigationService } from '@services/session-end-navigation.service';
import { TeamService } from '@services/team.service';
import en from '../../../../../public/i18n/en.json';
import de from '../../../../../public/i18n/de.json';
import { DataForSEOPage } from './dataforseo';

@Component({ template: '' })
class Dashboard {}

describe('DataForSEO team settings', () => {
    const base = '/api/user/teams/a/integrations/dataforseo';
    const labels = en.integration.dataforseo;
    const initial = { team_id: 'a', connected: false, available: true, revision: '00000000-0000-0000-0000-000000000001', last_checked_at: null };
    const saved = { ...initial, connected: true, revision: '00000000-0000-0000-0000-000000000002', last_checked_at: '2026-05-11T08:30:00Z' };
    const checked = { team_id: 'a', revision: initial.revision, checked_at: '2026-06-01T12:00:00Z' };
    let teams: TeamService;
    let permissions: PermissionService;
    let auth: AuthService;
    let http: HttpTestingController;
    let fixture: ComponentFixture<DataForSEOPage>;
    let root: HTMLElement;
    const navigateToLogin = vi.fn();

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [DataForSEOPage, TranslocoTestingModule.forRoot({ langs: { en, de }, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true }, preloadLangs: true })],
            providers: [
                provideRouter([{ path: 'dashboard', component: Dashboard }]),
                provideHttpClient(withInterceptors([authInterceptor])),
                provideHttpClientTesting(),
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: DASHBOARD_LOCALE_MAPPING }),
                { provide: SessionEndNavigationService, useValue: { navigateToLogin } }
            ]
        });
        navigateToLogin.mockClear();
        http = TestBed.inject(HttpTestingController);
        teams = TestBed.inject(TeamService);
        auth = TestBed.inject(AuthService);
        auth.markAuthenticated();
        permissions = TestBed.inject(PermissionService);
        teams.applyTeams({
            active_team_id: 'a',
            teams: [
                { id: 'a', name: 'Alpha', role: 'owner', logo_url: '', created_at: '' },
                { id: 'b', name: 'Beta', role: 'admin', logo_url: '', created_at: '' }
            ]
        });
        activate('a');
    });

    afterEach(() => http.verify());

    function activate(id: string) {
        teams.activeTeamId.set(id);
        permissions.applyPermissions({ instance_role: 'user', permissions: {}, active_team_id: id, active_team_role: id === 'a' ? 'owner' : 'admin', active_team_capabilities: [TEAM_CAPABILITIES.manageIntegrations] });
    }

    async function open() {
        fixture = TestBed.createComponent(DataForSEOPage);
        root = fixture.nativeElement;
        await fixture.whenStable();
    }

    async function load(status: DataForSEOStatus = initial) {
        await open();
        http.expectOne({ method: 'GET', url: base + '/status' }).flush({ ...status });
        await fixture.whenStable();
    }

    function button(label: string) {
        const match = Array.from(root.querySelectorAll('button')).find((item) => item.textContent.trim() === label);
        if (!match) throw new Error('Missing button ' + label);
        return match;
    }

    async function click(label: string) {
        button(label).click();
        await fixture.whenStable();
    }

    function input(field: 'login' | 'password') {
        return root.querySelector<HTMLInputElement>('#dataforseo-' + field)!;
    }

    function enter(field: 'login' | 'password', value: string) {
        input(field).value = value;
        input(field).dispatchEvent(new Event('input', { bubbles: true }));
    }

    async function fill(login = 'fixture-user', password = 'sample:value') {
        enter('login', login);
        enter('password', password);
        await fixture.whenStable();
    }

    it('starts with a local status read, explicit field labels, a masked password and a clean provider link', async () => {
        await load();
        expect(root.textContent).toContain('Alpha');
        expect(root.textContent).toContain(labels.disconnected);
        expect(root.textContent).toContain(labels.scope);
        expect(root.querySelector('time')).toBeNull();
        expect(input('login').labels?.[0].textContent).toBe('API login');
        expect(input('login').type).toBe('text');
        expect(input('password').labels?.[0].textContent).toBe('API password');
        expect(input('password').type).toBe('password');
        expect(input('password').autocomplete).toBe('new-password');
        expect(input('login').autocomplete).toBe('off');
        const link = root.querySelector('a')!;
        expect(link.href).toBe('https://app.dataforseo.com/api-access');
        expect(link.rel).toContain('noreferrer');
        http.expectNone(() => true);
    });

    it('validates required fields, controls, whitespace, colon and UTF-8 byte limits before sending', async () => {
        await load();
        for (const [login, password] of [
            ['', ''],
            ['  ', ' space'],
            ['trailing ', 'trailing '],
            ['bad:name', 'bad\tvalue'],
            ['bad\u007f', 'bad\u0085'],
            ['é'.repeat(129), 'é'.repeat(257)]
        ]) {
            await fill(login, password);
            await click(labels.test);
            await click(labels.save);
            expect(root.textContent).toContain(labels.errors.login);
            expect(root.textContent).toContain(labels.errors.password);
            expect(input('login').getAttribute('aria-invalid')).toBe('true');
            expect(input('password').getAttribute('aria-invalid')).toBe('true');
            expect(input('login').getAttribute('aria-describedby')).toBe('dataforseo-login-error');
            expect(input('password').getAttribute('aria-describedby')).toBe('dataforseo-password-error');
            http.expectNone(() => true);
        }
        await fill('é'.repeat(128), 'é'.repeat(256));
        await click(labels.test);
        http.expectOne(base + '/test').flush(checked);
    });

    it('does not persist a test, invalidates it on edit and saves only once with the current revision', async () => {
        await load();
        await fill();
        const password = input('password');
        await click(labels.test);
        const test = http.expectOne({ method: 'POST', url: base + '/test' });
        expect(button(labels.save).disabled).toBe(true);
        expect(password.matches(':disabled')).toBe(true);
        test.flush(checked);
        await fixture.whenStable();
        expect(root.textContent).toContain(labels.tested);
        expect(root.querySelector('time')).toBeNull();
        enter('login', 'changed');
        await fixture.whenStable();
        expect(root.textContent).not.toContain(labels.tested);
        button(labels.save).click();
        button(labels.save).click();
        const put = http.expectOne({ method: 'PUT', url: base });
        expect(put.request.body).toEqual({ login: 'changed', password: 'sample:value', revision: initial.revision });
        expect(put.request.withCredentials).toBe(true);
        expect(put.request.headers.has('Authorization')).toBe(false);
        put.flush(saved);
        await fixture.whenStable();
        expect(password.value).toBe('');
        expect(root.textContent).toContain(labels.saved);
        expect(root.querySelector('time')?.dateTime).toBe(saved.last_checked_at);
        await click(labels.replace);
        expect(input('login').value).toBe('');
        expect(input('password').value).toBe('');
        await fill();
        await click(labels.save);
        const replacement = http.expectOne({ method: 'PUT', url: base });
        expect(replacement.request.body.revision).toBe(saved.revision);
        replacement.flush({ code: 'credentials_rejected', message: 'private' }, { status: 422, statusText: 'Rejected' });
        await fixture.whenStable();
        expect(root.querySelector('time')?.dateTime).toBe(saved.last_checked_at);
        await click(en.common.actions.cancel);
        await click(labels.replace);
        expect(input('password').value).toBe('');
    });

    it('allows only confirmed local removal when the saved credentials are unreadable', async () => {
        await load({ ...saved, available: false });
        expect(root.textContent).toContain(labels.unreadable);
        expect(root.textContent).not.toContain(labels.replace);
        expect(root.querySelector('input')).toBeNull();
        expect(root.querySelectorAll('button')).toHaveLength(1);
        await click(labels.disconnect);
        expect(root.textContent).toContain(labels.confirm.replace('{{team}}', 'Alpha'));
        await click(en.common.actions.cancel);
        http.expectNone(() => true);
        await click(labels.disconnect);
        await click(labels.confirmDisconnect);
        http.expectOne({ method: 'DELETE', url: base + '?revision=' + saved.revision }).flush({ ...initial, available: false });
        await fixture.whenStable();
        expect(root.textContent).toContain(labels.removed);
        expect(root.textContent).toContain(labels.errors.encryption);
        expect(root.querySelector('button, input')).toBeNull();
    });

    it('shows operator guidance only when encryption is missing on an unconnected team', async () => {
        await load({ ...initial, available: false });
        expect(root.textContent).toContain(labels.errors.encryption);
        expect(root.querySelector('button, input')).toBeNull();
    });

    it('reloads on conflicts, clears secrets, and never repeats the mutation', async () => {
        await load();
        await fill();
        await click(labels.save);
        const password = input('password');
        http.expectOne(base).flush({ code: 'stale_revision' }, { status: 409, statusText: 'Conflict' });
        await fixture.whenStable();
        expect(password.value).toBe('');
        http.expectOne(base + '/status').flush(saved);
        await fixture.whenStable();
        expect(root.textContent).toContain(labels.errors.stale);
        expect(root.querySelector('input')).toBeNull();
        await click(labels.disconnect);
        await click(labels.confirmDisconnect);
        http.expectOne({ method: 'DELETE', url: base + '?revision=' + saved.revision }).flush(initial);
        await fixture.whenStable();
        await click(labels.connect);
        await fill();
        await click(labels.test);
        const test = http.expectOne(base + '/test');
        expect(test.request.body.revision).toBe(initial.revision);
        test.flush(checked);
    });

    it.each([
        [400, 'invalid_request', labels.errors.invalid],
        [422, 'credentials_rejected', labels.errors.rejected],
        [502, 'provider_unavailable', labels.errors.provider],
        [503, 'service_unavailable', labels.errors.unavailable],
        [500, 'unknown', labels.errors.unavailable],
        [429, '', labels.errors.rateLimited],
        [403, '', labels.errors.access]
    ] as const)('localizes %s failures without exposing response or credential data', async (status, code, message) => {
        await load();
        await fill();
        await click(labels.test);
        http.expectOne(base + '/test').flush(code ? { status: 'error', code, message: 'provider detail' } : 'provider detail', { status, statusText: 'private' });
        await fixture.whenStable();
        expect(root.textContent).toContain(message);
        expect(root.textContent).not.toContain('provider detail');
        expect(root.innerHTML).not.toContain('sample:value');
        expect(root.innerHTML).not.toContain('fixture-user');
        if (status === 403) {
            expect(root.querySelector('input')).toBeNull();
            expect(root.textContent).not.toContain(labels.disconnected);
        } else {
            expect(button(labels.test).disabled).toBe(false);
        }
    });

    it('retries only the status read and reflects a changed encryption configuration', async () => {
        await open();
        http.expectOne(base + '/status').flush('offline', { status: 503, statusText: 'offline' });
        await fixture.whenStable();
        await click(en.common.actions.retry);
        http.expectOne(base + '/status').flush(initial);
        await fixture.whenStable();
        await fill();
        await click(labels.test);
        http.expectOne(base + '/test').flush({ code: 'encryption_unavailable' }, { status: 503, statusText: 'unavailable' });
        http.expectOne(base + '/status').flush({ ...initial, available: false });
        await fixture.whenStable();
        expect(root.textContent).toContain(labels.errors.encryption);
        expect(root.querySelector('input')).toBeNull();
    });

    it('settles a 401 swallowed by the auth interceptor and never replays credentials on restoration', async () => {
        await load();
        await fill();
        await click(labels.save);
        http.expectOne(base).flush('expired', { status: 401, statusText: 'expired' });
        await fixture.whenStable();
        expect(navigateToLogin).toHaveBeenCalledWith('session-ended');
        expect(root.querySelector('form')).toBeNull();
        auth.markAuthenticated();
        await fixture.whenStable();
        http.expectOne(base + '/status').flush(initial);
        await fixture.whenStable();
        expect(input('password').value).toBe('');
        expect(button(labels.save).disabled).toBe(false);
    });

    it('clears a draft and aborts a pending test on cancel and on browser history suspension', async () => {
        await load();
        await fill();
        await click(labels.test);
        const test = http.expectOne(base + '/test');
        await click(en.common.actions.cancel);
        expect(test.cancelled).toBe(true);
        await click(labels.connect);
        expect(input('login').value).toBe('');
        expect(input('password').value).toBe('');
        await fill();
        await click(labels.test);
        const pending = http.expectOne(base + '/test');
        const password = input('password');
        window.dispatchEvent(new PageTransitionEvent('pagehide', { persisted: true }));
        expect(pending.cancelled).toBe(true);
        expect(password.value).toBe('');
        window.dispatchEvent(new PageTransitionEvent('pageshow', { persisted: true }));
        await fixture.whenStable();
        http.expectOne(base + '/status').flush(initial);
        await fixture.whenStable();
        expect(input('login').value).toBe('');
        expect(input('password').value).toBe('');
    });

    it('ignores a late save after A → B → A even before the next render', async () => {
        await load();
        await fill();
        await click(labels.save);
        const previous = http.expectOne(base);
        teams.activeTeamId.set('b');
        teams.activeTeamId.set('a');
        previous.flush(saved);
        await fixture.whenStable();
        expect(root.textContent).not.toContain(labels.saved);
        http.expectOne(base + '/status').flush(initial);
        await fixture.whenStable();
        expect(input('login').value).toBe('');
        expect(input('password').value).toBe('');
    });

    it('aborts status reads and discards confirmations, pending operations and errors across teams', async () => {
        await open();
        const old = http.expectOne(base + '/status');
        activate('b');
        await fixture.whenStable();
        expect(old.cancelled).toBe(true);
        const other = '/api/user/teams/b/integrations/dataforseo';
        http.expectOne(other + '/status').flush({ ...saved, team_id: 'b' });
        await fixture.whenStable();
        await click(labels.disconnect);
        expect(root.textContent).toContain('Beta');
        activate('a');
        button(labels.confirmDisconnect).click();
        await fixture.whenStable();
        http.expectOne(base + '/status').flush(saved);
        await fixture.whenStable();
        expect(root.textContent).not.toContain('Beta');
        expect(root.textContent).not.toContain(labels.confirmDisconnect);
        await click(labels.disconnect);
        await click(labels.confirmDisconnect);
        const removal = http.expectOne(base + '?revision=' + saved.revision);
        activate('b');
        await fixture.whenStable();
        expect(removal.cancelled).toBe(true);
        http.expectOne(other + '/status').flush({ ...initial, team_id: 'b' });
        await fixture.whenStable();
        await click(labels.test);
        expect(root.textContent).toContain(labels.errors.login);
        activate('a');
        await fixture.whenStable();
        http.expectOne(base + '/status').flush(initial);
        await fixture.whenStable();
        expect(root.textContent).not.toContain(labels.errors.login);
    });

    it('cancels testing as soon as switching begins, even if the switch fails', async () => {
        await load();
        await fill();
        await click(labels.test);
        const test = http.expectOne(base + '/test');
        teams.isSwitching.set(true);
        await fixture.whenStable();
        expect(test.cancelled).toBe(true);
        expect(root.querySelector('input')).toBeNull();
        teams.isSwitching.set(false);
        await fixture.whenStable();
        http.expectOne(base + '/status').flush(initial);
        await fixture.whenStable();
        expect(input('login').value).toBe('');
        expect(input('password').value).toBe('');
    });

    it('cancels saving and leaves the page on permission revocation', async () => {
        await load();
        await fill();
        await click(labels.save);
        const save = http.expectOne(base);
        permissions.applyPermissions({ instance_role: 'owner', permissions: {}, active_team_id: 'a', active_team_role: 'member', active_team_capabilities: [] });
        await fixture.whenStable();
        expect(save.cancelled).toBe(true);
        expect(root.textContent).not.toContain('Alpha');
        expect(root.querySelector('input')).toBeNull();
        expect(TestBed.inject(Router).url).toBe('/dashboard');
    });

    it('blocks actions before the next render and aborts outstanding work on destruction', async () => {
        await load();
        await fill();
        permissions.permissions.set(null);
        button(labels.save).click();
        await fixture.whenStable();
        http.expectNone(() => true);
        activate('a');
        await fixture.whenStable();
        const read = http.expectOne(base + '/status');
        fixture.destroy();
        expect(read.cancelled).toBe(true);
    });

    it('updates the date, feedback and controls when the language changes without testing again', async () => {
        await load(saved);
        await click(labels.replace);
        await fill();
        await click(labels.test);
        http.expectOne(base + '/test').flush({ ...checked, revision: saved.revision });
        await fixture.whenStable();
        const date = root.querySelector('time')!;
        expect(date.dateTime).toBe(saved.last_checked_at);
        const before = date.textContent;
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(root.textContent).toContain(de.integration.dataforseo.verified);
        expect(root.textContent).toContain(de.integration.dataforseo.tested);
        expect(input('password').labels?.[0].textContent).toBe(de.integration.dataforseo.password);
        expect(root.querySelector('time')?.textContent).not.toBe(before);
    });
});
