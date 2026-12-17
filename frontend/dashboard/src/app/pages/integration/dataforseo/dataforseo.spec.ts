import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Component } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { vi } from 'vitest';
import { SITE_CAPABILITIES, TEAM_CAPABILITIES } from '@core/access/capabilities';
import { authInterceptor } from '@core/interceptors/auth.interceptor';
import { DASHBOARD_LOCALE_MAPPING } from '@core/i18n/supported-locales';
import { SiteService } from '@features/sites/services/site.service';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { AuthService } from '@services/auth.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { DataForSEOCitationHistory, DataForSEOMarket, DataForSEOStatus } from '@services/dataforseo.service';
import { PermissionService, UserPermissions } from '@services/permission.service';
import { SessionEndNavigationService } from '@services/session-end-navigation.service';
import { TeamService } from '@services/team.service';
import { UserProfileService } from '@services/user-profile.service';
import en from '../../../../../public/i18n/en.json';
import de from '../../../../../public/i18n/de.json';
import { DataForSEOPage } from './dataforseo';

@Component({ template: '' })
class Dashboard {}

describe('DataForSEO team settings', () => {
    const base = '/api/user/teams/a/integrations/dataforseo';
    const betaStatus = '/api/user/teams/b/integrations/dataforseo/status';
    const marketsUrl = base + '/markets';
    const bootstrap = { method: 'GET', url: '/api/user/bootstrap' };
    const profile = { id: 'manager', email: '', display_name: 'Manager', avatar_url: '' };
    const labels = en.integration.dataforseo;
    const initial: DataForSEOStatus = { team_id: 'a', connected: false, available: true, revision: '00000000-0000-0000-0000-000000000001', last_checked_at: null };
    const saved: DataForSEOStatus = { ...initial, connected: true, revision: '00000000-0000-0000-0000-000000000002', last_checked_at: '2026-05-11T08:30:00Z' };
    const checked = { team_id: 'a', revision: initial.revision, checked_at: '2026-06-01T12:00:00Z' };
    const site = { id: 'site', user_id: profile.id, domain: 'example.test', created_at: '' };
    const catalogMarkets: DataForSEOMarket[] = [
        { location_code: 2276, location_name: 'Germany', language_code: 'de', platforms: ['chat_gpt', 'google'] },
        { location_code: 2276, location_name: 'Germany', language_code: 'en', platforms: ['google'] },
        { location_code: 2840, location_name: 'United States', language_code: 'en', platforms: ['chat_gpt', 'google'] }
    ];
    const catalog = { team_id: saved.team_id, revision: saved.revision, markets: catalogMarkets };
    const emptyHistory: DataForSEOCitationHistory = { snapshots: [], truncated: false };

    let teams: TeamService;
    let permissions: PermissionService;
    let auth: AuthService;
    let http: HttpTestingController;
    let fixture: ComponentFixture<DataForSEOPage>;
    let root: HTMLElement;
    const navigateToLogin = vi.fn();
    const restartAfterAccountChange = vi.fn();

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [DataForSEOPage, TranslocoTestingModule.forRoot({ langs: { en, de }, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true }, preloadLangs: true })],
            providers: [
                provideRouter([{ path: 'dashboard', component: Dashboard }]),
                provideHttpClient(withInterceptors([authInterceptor])),
                provideHttpClientTesting(),
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: DASHBOARD_LOCALE_MAPPING }),
                MainLayoutContextService,
                { provide: SessionEndNavigationService, useValue: { navigateToLogin, restartAfterAccountChange } }
            ]
        });
        navigateToLogin.mockClear();
        restartAfterAccountChange.mockClear();
        http = TestBed.inject(HttpTestingController);
        teams = TestBed.inject(TeamService);
        auth = TestBed.inject(AuthService);
        TestBed.inject(UserProfileService).applyProfile(profile);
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

    afterEach(() => {
        document.querySelectorAll('.p-select-overlay').forEach((el) => el.remove());
        http.verify();
    });

    function context(id: string) {
        return {
            profile,
            teams: { active_team_id: id, teams: teams.teams() },
            permissions: { instance_role: 'user', permissions: {}, active_team_id: id, active_team_role: id === 'a' ? 'owner' : 'admin', active_team_capabilities: [TEAM_CAPABILITIES.manageIntegrations] } satisfies UserPermissions,
            sites: []
        };
    }

    function activate(id: string) {
        teams.activeTeamId.set(id);
        permissions.applyPermissions(context(id).permissions);
    }

    function setHosting(hosted: boolean) {
        TestBed.inject(DashboardBootstrapService).status.set({ needs_setup: false, version: 'test', cloud: { hosted, signup_enabled: false } });
    }

    async function open() {
        fixture = TestBed.createComponent(DataForSEOPage);
        root = fixture.nativeElement;
        await fixture.whenStable();
    }

    async function load(status: DataForSEOStatus = initial, options?: { flushMarkets?: boolean; history?: DataForSEOCitationHistory }) {
        await open();
        http.expectOne({ method: 'GET', url: base + '/status' }).flush({ ...status });
        await fixture.whenStable();
        if (status.connected && status.available && options?.flushMarkets !== false) {
            http.expectOne({ method: 'POST', url: marketsUrl }).flush({ ...catalog, team_id: status.team_id, revision: status.revision });
        }
        if (options?.history) {
            http.expectOne((req) => req.method === 'GET' && req.url.endsWith('/dataforseo/citations')).flush(options.history);
            for (const req of http.match((r) => r.method === 'GET' && r.url.endsWith('/dataforseo/prompts'))) {
                req.flush({ prompts: [] });
            }
        }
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

    async function selectMarket(marketIndex = 1) {
        const trigger = root.querySelector<HTMLElement>('[data-testid="dataforseo-market-select"] [role="combobox"]')!;
        trigger.click();
        await fixture.whenStable();
        const option = document.querySelectorAll<HTMLElement>('.p-select-option')[marketIndex];
        if (!option) throw new Error('Missing market option ' + marketIndex);
        option.click();
        await fixture.whenStable();
    }

    describe('onboarding and credentials', () => {
        it('renders 3-step onboarding without a redundant Cancel button and preserves sponsored disclosure', async () => {
            await load();
            expect(root.textContent).toContain('Alpha');
            expect(root.textContent).toContain(labels.disconnected);
            expect(root.querySelector('#dataforseo-replace-warning')).toBeNull();
            expect(button(labels.connect).hasAttribute('aria-describedby')).toBe(false);
            expect(root.textContent).toContain(labels.onboarding.intro);
            expect(root.textContent).toContain(labels.onboarding.step1Title);
            expect(root.textContent).toContain(labels.onboarding.step2Title);
            expect(root.textContent).toContain(labels.onboarding.step3Title.replace('{{team}}', 'Alpha'));
            expect(Array.from(root.querySelectorAll('button')).some((b) => b.textContent.trim() === en.common.actions.cancel)).toBe(false);
            expect(input('login').labels?.[0].textContent).toBe('API login');
            expect(input('password').type).toBe('password');
            expect(input('password').autocomplete).toBe('new-password');
            const signup = root.querySelector<HTMLAnchorElement>('a[rel~="sponsored"]')!;
            expect(signup.href).toBe('https://hitkeep.com/go/dataforseo/');
            expect(signup.getAttribute('referrerpolicy')).toBe('no-referrer');
            expect(signup.relList.contains('noreferrer')).toBe(true);
            expect(root.textContent).toContain(labels.commission);
            const access = root.querySelector<HTMLAnchorElement>('a[href="https://app.dataforseo.com/api-access"]')!;
            expect(access.rel).toContain('noreferrer');
            http.expectNone(() => true);
        });

        it('links to localized setup docs in the header without sending credentials', async () => {
            await load();
            await fill();
            const guide = root.querySelector<HTMLAnchorElement>('[settings-card-header] a')!;
            expect(guide.href).toBe('https://hitkeep.com/guides/integrations/dataforseo/');
            TestBed.inject(TranslocoService).setActiveLang('de');
            await fixture.whenStable();
            expect(guide.textContent.trim()).toBe(de.integration.dataforseo.docs);
            expect(guide.href).toBe('https://hitkeep.com/de/guides/integrations/dataforseo/');
            http.expectNone(() => true);
        });

        it('validates required fields, whitespace, colon, controls and UTF-8 byte limits before sending', async () => {
            await load();
            for (const [login, password] of [
                ['', ''],
                ['  ', ' space'],
                ['bad:name', 'bad\tvalue'],
                ['é'.repeat(129), 'é'.repeat(257)]
            ]) {
                await fill(login, password);
                await click(labels.test);
                await click(labels.connect);
                expect(root.textContent).toContain(labels.errors.login);
                expect(root.textContent).toContain(labels.errors.password);
                expect(input('login').getAttribute('aria-invalid')).toBe('true');
                expect(input('password').getAttribute('aria-invalid')).toBe('true');
                http.expectNone(() => true);
            }
            await fill('é'.repeat(128), 'é'.repeat(256));
            await click(labels.test);
            http.expectOne(base + '/test').flush(checked);
        });

        it('tests without saving, saves once, auto-loads markets, and clears drafts on replace/cancel', async () => {
            await load();
            await fill();
            const password = input('password');
            await click(labels.test);
            const testReq = http.expectOne({ method: 'POST', url: base + '/test' });
            expect(button(labels.connect).disabled).toBe(true);
            testReq.flush(checked);
            await fixture.whenStable();
            expect(root.textContent).toContain(labels.tested);
            enter('login', 'changed');
            await fixture.whenStable();
            expect(root.textContent).not.toContain(labels.tested);

            button(labels.connect).click();
            button(labels.connect).click();
            const put = http.expectOne({ method: 'PUT', url: base });
            expect(put.request.body).toEqual({ login: 'changed', password: 'sample:value', revision: initial.revision });
            put.flush(saved);
            await fixture.whenStable();
            expect(password.value).toBe('');
            expect(root.textContent).toContain(labels.saved);
            expect(root.querySelector('a[rel~="sponsored"]')).toBeNull();
            expect(root.querySelector('time')?.dateTime).toBe(saved.last_checked_at);
            http.expectOne({ method: 'POST', url: marketsUrl }).flush(catalog);
            await fixture.whenStable();

            await click(labels.replace);
            expect(input('login').value).toBe('');
            expect(input('password').value).toBe('');
            await fill();
            await click(en.common.actions.cancel);
            http.expectOne({ method: 'POST', url: marketsUrl }).flush(catalog);
            await fixture.whenStable();
            await click(labels.replace);
            expect(input('password').value).toBe('');
        });

        it('identifies the affected team before replacing credentials or disconnecting', async () => {
            await load(saved);
            await click(labels.replace);
            const saveWarning = button(labels.save).getAttribute('aria-describedby');
            expect(root.querySelector(`#${saveWarning}`)?.textContent).toContain(labels.replaceWarning.replace('{{team}}', 'Alpha'));

            await click(en.common.actions.cancel);
            http.expectOne({ method: 'POST', url: marketsUrl }).flush(catalog);
            await fixture.whenStable();
            expect(root.querySelector(`#${saveWarning}`)).toBeNull();

            await click(labels.disconnect);
            const disconnectWarning = button(labels.confirmDisconnect).getAttribute('aria-describedby');
            expect(root.querySelector(`#${disconnectWarning}`)?.textContent).toContain(labels.confirm.replace('{{team}}', 'Alpha'));
        });

        it('clears a draft and aborts a pending test on browser history suspension', async () => {
            await load();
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

        it.each([false, true])('explains encryption setup without actions when unavailable (hosted=%s)', async (hosted) => {
            setHosting(hosted);
            await load({ ...initial, available: false });
            expect(root.textContent).toContain(hosted ? labels.errors.cloudEncryption : labels.errors.encryption);
            expect(root.textContent.includes('HITKEEP_JWT_SECRET')).toBe(!hosted);
            expect(root.querySelector('button, input')).toBeNull();
            http.expectNone(() => true);
        });

        it.each([false, true])('allows only confirmed local disconnect when credentials are unreadable (hosted=%s)', async (hosted) => {
            setHosting(hosted);
            await load({ ...saved, available: false });
            const warning = hosted ? labels.cloudUnreadable : labels.unreadable;
            expect(root.textContent).toContain(warning);
            expect(root.querySelector('input')).toBeNull();
            expect(root.querySelectorAll('button')).toHaveLength(1);
            await click(labels.disconnect);
            await click(labels.confirmDisconnect);
            http.expectOne({ method: 'DELETE', url: base + '?revision=' + saved.revision }).flush({ ...initial, available: false });
            await fixture.whenStable();
            expect(root.textContent).toContain(labels.removed);
            expect(root.querySelector('button, input')).toBeNull();
        });
    });

    describe('auto-loaded markets, paid citations and saved history', () => {
        const paid = { method: 'POST', url: base + '/citations' };
        const copy = labels.citations;
        const target = { revision: saved.revision, site_id: site.id, domain: site.domain, location_code: 2276, language_code: 'de', platform: 'chat_gpt' };
        const response = { team_id: saved.team_id, ...target, no_data: false, mentions: 1234, ai_search_volume: 5678, cost_usd: 0.109 };

        async function openConnectedWithSite(history: DataForSEOCitationHistory = emptyHistory) {
            TestBed.inject(SiteService).activeSite.set(site);
            permissions.applyPermissions({ ...context('a').permissions, site_capabilities: { site: [SITE_CAPABILITIES.view, SITE_CAPABILITIES.manageTeam] } });
            await load(saved, { history });
        }

        it('auto-loads markets, offers retry on market error, and handles no authorized site', async () => {
            await load(saved, { flushMarkets: false });
            http.expectOne({ method: 'POST', url: marketsUrl }).flush({ code: 'provider_unavailable', message: 'private' }, { status: 502, statusText: 'Bad Gateway' });
            await fixture.whenStable();
            expect(root.textContent).toContain(labels.errors.provider);
            expect(root.textContent).not.toContain('private');
            await click(en.common.actions.retry);
            http.expectOne({ method: 'POST', url: marketsUrl }).flush(catalog);
            await fixture.whenStable();
            await selectMarket(1);
            expect(root.querySelector('input[type=radio]')).toBeNull();
            expect(root.textContent).toContain(labels.markets.chatGPT);
            expect(root.textContent).toContain(labels.markets.google);
        });

        it('confirms a paid lookup once, displays formatted metrics and refreshes saved history', async () => {
            await openConnectedWithSite();
            expect(root.textContent).toContain(labels.history.empty.replace('{{domain}}', site.domain));
            await selectMarket(1);
            const summary = root.querySelector('#dataforseo-selection')!.textContent;
            for (const text of [site.domain, 'Germany', 'German', labels.markets.chatGPT]) expect(summary).toContain(text);
            await click(copy.review);
            http.expectNone(paid);
            expect(root.querySelector('#dataforseo-estimate')!.textContent).toMatch(/USD\s*0\.101/);
            await click(en.common.actions.cancel);
            http.expectNone(paid);

            await click(copy.review);
            const confirm = button(copy.confirm);
            confirm.click();
            confirm.click();
            await fixture.whenStable();
            const post = http.expectOne(paid);
            expect(post.request.body).toEqual({ ...target, confirm_paid: true, request_id: expect.any(String) });
            expect(button(labels.replace).disabled).toBe(true);
            expect(button(labels.disconnect).disabled).toBe(true);
            post.flush(response);
            await fixture.whenStable();
            http.expectOne((req) => req.method === 'GET' && req.url.endsWith('/dataforseo/citations')).flush({
                snapshots: [{ captured_at: '2026-06-01T12:00:00Z', platform: 'chat_gpt', location_code: 2276, language_code: 'de', no_data: false, mentions: 1234, ai_search_volume: 5678 }],
                truncated: false
            });
            for (const req of http.match((r) => r.method === 'GET' && r.url.endsWith('/dataforseo/prompts'))) {
                req.flush({ prompts: [] });
            }
            await fixture.whenStable();

            expect(root.textContent).toContain(copy.mentions);
            expect(root.textContent).toContain(copy.volume);
            expect(root.textContent).toMatch(/USD\s*0\.109/);
            const historyList = root.querySelector('[data-testid="dataforseo-history-list"]')!;
            expect(historyList.textContent).toContain('Germany');
            expect(historyList.textContent).toContain('1,234');
            expect(historyList.textContent).toContain('5,678');

            TestBed.inject(TranslocoService).setActiveLang('de');
            await fixture.whenStable();
            expect(root.textContent).toContain('1.234');
            expect(root.textContent).toMatch(/0,109\s*USD/);
        });

        it('renders no_data without inventing zero metrics in both live result and saved history', async () => {
            await openConnectedWithSite({
                snapshots: [{ captured_at: '2026-06-01T12:00:00Z', platform: 'google', location_code: 2276, language_code: 'de', no_data: true, mentions: null, ai_search_volume: null }],
                truncated: false
            });
            expect(root.querySelector('[data-testid="dataforseo-history-list"]')!.textContent).toContain(copy.noData);
            await selectMarket(1);
            await click(copy.review);
            await click(copy.confirm);
            http.expectOne(paid).flush({ ...response, no_data: true, mentions: null, ai_search_volume: null, cost_usd: 0.1 });
            await fixture.whenStable();
            http.expectOne((req) => req.method === 'GET' && req.url.endsWith('/dataforseo/citations')).flush(emptyHistory);
            for (const req of http.match((r) => r.method === 'GET' && r.url.endsWith('/dataforseo/prompts'))) {
                req.flush({ prompts: [] });
            }
            await fixture.whenStable();
            expect(root.textContent).toContain(copy.noData);
            expect(root.textContent).toContain(copy.cost);
            expect(root.textContent).not.toContain(copy.volume);
        });

        it('invalidates confirmation on site change and aborts an in-flight paid lookup on rename', async () => {
            await openConnectedWithSite();
            await selectMarket(1);
            await click(copy.review);
            const active = TestBed.inject(SiteService).activeSite;
            active.set({ ...site, domain: 'renamed.test' });
            await fixture.whenStable();
            http.expectOne((req) => req.method === 'GET' && req.url.endsWith('/dataforseo/citations')).flush(emptyHistory);
            for (const req of http.match((r) => r.method === 'GET' && r.url.endsWith('/dataforseo/prompts'))) {
                req.flush({ prompts: [] });
            }
            await fixture.whenStable();
            expect(root.textContent).not.toContain(copy.confirm);

            await selectMarket(1);
            await click(copy.review);
            await click(copy.confirm);
            const request = http.expectOne(paid);
            active.set({ ...site, domain: 'other.test' });
            await fixture.whenStable();
            expect(request.cancelled).toBe(true);
            expect(root.textContent).toContain(copy.failed);
            http.expectOne((req) => req.method === 'GET' && req.url.endsWith('/dataforseo/citations')).flush(emptyHistory);
            for (const req of http.match((r) => r.method === 'GET' && r.url.endsWith('/dataforseo/prompts'))) {
                req.flush({ prompts: [] });
            }
            await fixture.whenStable();
        });

        it('distinguishes 400 invalid_request from uncertain charge errors without auto-retrying', async () => {
            await openConnectedWithSite();
            await selectMarket(1);
            await click(copy.review);
            await click(copy.confirm);
            http.expectOne(paid).flush({ code: 'invalid_request' }, { status: 400, statusText: 'Bad Request' });
            await fixture.whenStable();
            expect(root.textContent).toContain(copy.invalid);
            expect(root.textContent).not.toContain(copy.failed);
            http.expectNone(() => true);
        });
    });

    describe('access, conflicts and team switching', () => {
        it('clears inputs on denied save and retries against newly authorized team', async () => {
            await load();
            await fill();
            const login = input('login');
            const password = input('password');
            await click(labels.connect);
            http.expectOne({ method: 'PUT', url: base }).flush({}, { status: 403, statusText: 'Forbidden' });
            expect(login.value).toBe('');
            expect(password.value).toBe('');
            await fixture.whenStable();
            await click(en.common.actions.retry);
            http.expectOne(bootstrap).flush(context('b'));
            await fixture.whenStable();
            http.expectOne({ method: 'GET', url: betaStatus }).flush({ ...initial, team_id: 'b' });
            await fixture.whenStable();
            expect(root.textContent).toContain('Beta');
            expect(input('password').value).toBe('');
        });

        it('reloads on stale_revision, clears secrets and never repeats the mutation', async () => {
            await load();
            await fill();
            await click(labels.connect);
            const password = input('password');
            http.expectOne(base).flush({ code: 'stale_revision' }, { status: 409, statusText: 'Conflict' });
            await fixture.whenStable();
            expect(password.value).toBe('');
            http.expectOne(base + '/status').flush(saved);
            await fixture.whenStable();
            http.expectOne({ method: 'POST', url: marketsUrl }).flush(catalog);
            await fixture.whenStable();
            expect(root.textContent).toContain(labels.errors.stale);
            expect(root.querySelector('input[type=password]')).toBeNull();
        });

        it('routes away on permission revocation during save', async () => {
            await load();
            await fill();
            await click(labels.connect);
            const saveReq = http.expectOne(base);
            permissions.applyPermissions({ instance_role: 'owner', permissions: {}, active_team_id: 'a', active_team_role: 'member', active_team_capabilities: [] });
            await fixture.whenStable();
            expect(saveReq.cancelled).toBe(true);
            expect(TestBed.inject(Router).url).toBe('/dashboard');
        });

        it('settles a 401 swallowed by auth interceptor without replaying credentials', async () => {
            await load();
            await fill();
            await click(labels.connect);
            http.expectOne(base).flush('expired', { status: 401, statusText: 'expired' });
            await fixture.whenStable();
            expect(navigateToLogin).toHaveBeenCalledWith('session-ended');
            auth.markAuthenticated();
            await fixture.whenStable();
            http.expectOne(base + '/status').flush(initial);
            await fixture.whenStable();
            expect(input('password').value).toBe('');
        });

        it('aborts in-flight requests on team switch and destruction', async () => {
            await open();
            const old = http.expectOne(base + '/status');
            activate('b');
            await fixture.whenStable();
            expect(old.cancelled).toBe(true);
            const beta = http.expectOne(betaStatus);
            fixture.destroy();
            expect(beta.cancelled).toBe(true);
        });
    });
});
