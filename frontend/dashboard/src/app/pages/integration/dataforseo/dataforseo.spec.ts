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
import { DataForSEOStatus } from '@services/dataforseo.service';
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
    const bootstrap = { method: 'GET', url: '/api/user/bootstrap' };
    const profile = { id: 'manager', email: '', display_name: 'Manager', avatar_url: '' };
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

    afterEach(() => http.verify());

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

    describe('supported markets', () => {
        const url = base + '/markets';
        const catalog = {
            team_id: saved.team_id,
            revision: saved.revision,
            markets: [
                { location_code: 2276, location_name: 'Germany', language_code: 'en', platforms: ['google'] },
                { location_code: 2276, location_name: 'Germany', language_code: 'de', platforms: ['chat_gpt'] },
                { location_code: 2158, location_name: 'Taiwan', language_code: 'zh-TW', platforms: ['chat_gpt', 'google'] },
                { location_code: 2156, location_name: 'China', language_code: 'zh-CN', platforms: ['google'] }
            ]
        };
        const search = () => root.querySelector<HTMLInputElement>('#dataforseo-market-search');
        const results = () => Array.from(root.querySelectorAll<HTMLLIElement>('#dataforseo-market-list li'));

        async function filter(value: string) {
            const field = search()!;
            field.value = value;
            field.dispatchEvent(new Event('input', { bubbles: true }));
            await fixture.whenStable();
        }

        async function inspect() {
            await click(labels.markets.load);
            http.expectOne({ method: 'POST', url }).flush(catalog);
            await fixture.whenStable();
        }

        describe('paid citations', () => {
            const site = { id: 'site', user_id: profile.id, domain: 'example.test', created_at: '' };
            const paid = { method: 'POST', url: base + '/citations' };
            const copy = labels.citations;
            const target = { revision: saved.revision, site_id: site.id, domain: site.domain, location_code: 2276, language_code: 'de', platform: 'chat_gpt' };
            const response = { team_id: saved.team_id, ...target, no_data: false, mentions: 1234, ai_search_volume: 5678, cost_usd: 0.109 };

            async function review() {
                TestBed.inject(SiteService).activeSite.set(site);
                permissions.applyPermissions({ ...context('a').permissions, site_capabilities: { site: [SITE_CAPABILITIES.manageTeam] } });
                await load(saved);
                await inspect();
                await filter('Germany German');
                const options = results()[0].querySelectorAll<HTMLInputElement>('input[type=radio]');
                expect(options).toHaveLength(1);
                options[0].click();
                await fixture.whenStable();
                await click(copy.review);
                http.expectNone(paid);
            }

            it('keeps the free catalog and connection controls without an authorized site', async () => {
                await load(saved);
                await inspect();
                TestBed.inject(SiteService).activeSite.set(site);
                await fixture.whenStable();
                expect(root.querySelector('input[type=radio]')).toBeNull();
                expect(root.textContent).not.toContain(site.domain);
                expect(results()).toHaveLength(4);
                expect(button(labels.replace).disabled).toBe(false);
            });

            it('shows the target and fee, allows cancel and consumes each confirmation only once', async () => {
                await review();
                const summary = root.querySelector('#dataforseo-selection')!.textContent;
                for (const text of [site.domain, 'Germany', 'German', labels.markets.chatGPT]) expect(summary).toContain(text);
                expect(root.querySelector('#dataforseo-estimate')!.textContent).toMatch(/USD\s*0\.101/);
                expect(root.querySelector<HTMLAnchorElement>('#dataforseo-estimate a')!.href).toBe('https://dataforseo.com/pricing/ai-optimization/llm-mentions');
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
                expect(button(labels.markets.hide).disabled).toBe(true);
                post.flush(response);
                await fixture.whenStable();
                expect(root.textContent).toContain(copy.mentions);
                expect(root.textContent).toContain(copy.volume);
                expect(root.textContent).toMatch(/USD\s*0\.109/);
                TestBed.inject(TranslocoService).setActiveLang('de');
                await fixture.whenStable();
                expect(root.textContent).toContain(de.integration.dataforseo.citations.cost);
                expect(root.textContent).toContain('1.234');
                expect(root.textContent).toContain('5.678');
                expect(root.textContent).toMatch(/0,109\s*USD/);
                await filter('Germany English');
                expect(root.textContent).not.toContain('0,109');
                http.expectNone(() => true);
            });

            it('shows the charge and no source data without inventing zero metrics', async () => {
                await review();
                expect(root.textContent).toContain(copy.saved);
                await click(copy.confirm);
                http.expectOne(paid).flush({ ...response, no_data: true, mentions: null, ai_search_volume: null, cost_usd: 0.1 });
                await fixture.whenStable();
                expect(root.textContent).toContain(copy.noData);
                expect(root.textContent).toContain(copy.cost);
                expect(root.textContent).not.toContain(copy.volume);
                http.expectNone(paid);
            });

            it('invalidates a visible confirmation on a site change and aborts a lookup on a rename', async () => {
                await review();
                const active = TestBed.inject(SiteService).activeSite;
                active.set(null);
                active.set(site);
                button(copy.confirm).click();
                await fixture.whenStable();
                http.expectNone(paid);
                expect(root.textContent).not.toContain(copy.confirm);
                results()[0].querySelector<HTMLInputElement>('input[type=radio]')!.click();
                await fixture.whenStable();
                await click(copy.review);
                await click(copy.confirm);
                const request = http.expectOne(paid);
                active.set({ ...site, domain: 'renamed.test' });
                await fixture.whenStable();
                expect(request.cancelled).toBe(true);
                expect(root.textContent).toContain(copy.failed);
                expect(root.textContent).not.toContain(site.domain);
                expect(root.textContent).toContain('renamed.test');
                expect(button(labels.markets.hide).disabled).toBe(false);
            });

            it('distinguishes a local domain or market rejection from an uncertain charge', async () => {
                await review();
                await click(copy.confirm);
                http.expectOne(paid).flush({ code: 'invalid_request' }, { status: 400, statusText: 'Bad Request' });
                await fixture.whenStable();
                expect(root.textContent).toContain(copy.invalid);
                expect(root.textContent).not.toContain(copy.failed);
                expect(search()).toBeNull();
                http.expectNone(() => true);
            });

            it.each([
                [409, 'duplicate_request'],
                [409, 'stale_revision'],
                [403, 'forbidden'],
                [502, 'provider_unavailable']
            ] as const)('warns about a possible charge for %s %s without replaying', async (status, code) => {
                await review();
                await click(copy.confirm);
                const post = http.expectOne(paid);
                post.flush({ code, message: 'private' }, { status, statusText: 'failed' });
                if (code === 'stale_revision') http.expectOne(base + '/status').flush({ ...saved, revision: initial.revision });
                await fixture.whenStable();
                expect(root.textContent).toContain(copy.failed);
                expect(root.textContent).not.toContain('private');
                expect(root.textContent).not.toContain(copy.confirm);
                if (status === 403) expect(permissions.permissions()).toBeNull();
                if (code === 'stale_revision' || status === 403) expect(search()).toBeNull();
                http.expectNone(() => true);
                if (code === 'duplicate_request') {
                    await click(copy.review);
                    await click(copy.confirm);
                    const next = http.expectOne(paid);
                    expect(next.request.body.request_id).not.toBe(post.request.body.request_id);
                    next.flush(response);
                    await fixture.whenStable();
                    expect(root.textContent).not.toContain(copy.failed);
                }
            });
        });

        it('loads once per explicit request, keeps the saved date and searches exact pairs locally', async () => {
            await load(saved);
            expect(search()).toBeNull();
            http.expectNone(url);
            button(labels.markets.load).click();
            button(labels.markets.load).click();
            await fixture.whenStable();
            const request = http.expectOne({ method: 'POST', url });
            expect(request.request.body).toEqual({ revision: saved.revision });
            expect(request.request.withCredentials).toBe(true);
            request.flush(catalog);
            await fixture.whenStable();
            expect(root.querySelector('time')?.dateTime).toBe(saved.last_checked_at);
            expect(button(labels.markets.hide).getAttribute('aria-expanded')).toBe('true');
            expect(search()?.labels?.[0].textContent).toBe(labels.markets.search);
            expect(results()).toHaveLength(4);
            await filter('GERMANY');
            expect(results()).toHaveLength(2);
            await filter('Germany English');
            expect(results()).toHaveLength(1);
            expect(results()[0].textContent).toContain(labels.markets.google);
            expect(results()[0].textContent).not.toContain(labels.markets.chatGPT);
            await filter('German');
            expect(results()).toHaveLength(1);
            expect(results()[0].textContent).toContain(labels.markets.chatGPT);
            expect(results()[0].textContent).not.toContain(labels.markets.google);
            await filter('zh-tw');
            expect(results()).toHaveLength(1);
            expect(results()[0].textContent).toContain('zh-TW');
            expect(results()[0].textContent).toContain(labels.markets.chatGPT);
            expect(results()[0].textContent).toContain(labels.markets.google);
            await filter('zh-cn');
            expect(results()).toHaveLength(1);
            expect(results()[0].textContent).not.toContain(labels.markets.chatGPT);
            await filter('unmatched');
            expect(root.textContent).toContain(labels.markets.empty);
            await click(labels.markets.hide);
            expect(search()).toBeNull();
            expect(results()).toHaveLength(0);
            http.expectNone(() => true);
            await inspect();
            expect(search()?.value).toBe('');
        });

        it('relabels languages and filters on locale changes without another request', async () => {
            await load(saved);
            await inspect();
            await filter('Germany German');
            TestBed.inject(TranslocoService).setActiveLang('de');
            await fixture.whenStable();
            expect(search()?.labels?.[0].textContent).toBe(de.integration.dataforseo.markets.search);
            for (const query of ['Germany German', 'Germany Deutsch', 'de Germany', 'German']) {
                await filter(query);
                expect(results()).toHaveLength(1);
                expect(results()[0].textContent).toContain('Deutsch');
                expect(results()[0].textContent).toContain(de.integration.dataforseo.markets.chatGPT);
                expect(results()[0].textContent).not.toContain(de.integration.dataforseo.markets.google);
            }
            await filter('englisch');
            expect(results()).toHaveLength(1);
            expect(results()[0].textContent).toContain('Germany');
            expect(results()[0].textContent).toContain('Englisch');
            http.expectNone(() => true);
        });

        it('returns no platforms when a region lacks the requested language, in either search order', async () => {
            await load(saved);
            await click(labels.markets.load);
            http.expectOne(url).flush({
                ...catalog,
                markets: [
                    { location_code: 2276, location_name: 'Germany', language_code: 'en', platforms: ['google'] },
                    { location_code: 2276, location_name: 'Germany', language_code: 'nl', platforms: ['chat_gpt'] },
                    { location_code: 2040, location_name: 'Austria', language_code: 'de', platforms: ['google'] },
                    { location_code: 2840, location_name: 'United States', language_code: 'pt', platforms: ['google'] }
                ]
            });
            await fixture.whenStable();
            for (const locale of ['en', 'de']) {
                TestBed.inject(TranslocoService).setActiveLang(locale);
                await fixture.whenStable();
                const german = new Intl.DisplayNames(locale, { type: 'language' }).of('de');
                for (const query of ['Germany German', 'German Germany', 'Germany ' + german, german + ' Germany', 'Germany de', 'United States es']) {
                    await filter(query);
                    expect(results(), query).toHaveLength(0);
                }
                await filter('Germany');
                expect(results()).toHaveLength(2);
            }
            http.expectNone(() => true);
        });

        it('matches a region and language as a pair before falling back to partial words', async () => {
            await load(saved);
            await click(labels.markets.load);
            http.expectOne(url).flush({
                ...catalog,
                markets: [
                    ...catalog.markets,
                    { location_code: 2276, location_name: 'Germany', language_code: 'en-US', platforms: ['chat_gpt'] },
                    { location_code: 2840, location_name: 'United States', language_code: 'es', platforms: ['google'] },
                    { location_code: 2840, location_name: 'United States', language_code: 'en', platforms: ['chat_gpt'] },
                    { location_code: 2258, location_name: 'French Polynesia', language_code: 'fr', platforms: ['google'] },
                    { location_code: 2258, location_name: 'French Polynesia', language_code: 'en', platforms: ['chat_gpt'] },
                    { location_code: 2076, location_name: 'Brazil', language_code: 'pt-BR', platforms: ['google'] }
                ]
            });
            await fixture.whenStable();
            await filter('Germany English');
            expect(results()).toHaveLength(1);
            expect(results()[0].querySelector('span')?.textContent.trim()).toMatch(/· en$/);
            for (const query of ['Germany German', 'german  GERMANY']) {
                await filter(query);
                expect(results()).toHaveLength(1);
                expect(results()[0].querySelector('span')?.textContent.trim()).toMatch(/· de$/);
                expect(results()[0].textContent).toContain(labels.markets.chatGPT);
                expect(results()[0].textContent).not.toContain(labels.markets.google);
            }
            await filter('United States es');
            expect(results()).toHaveLength(1);
            expect(results()[0].querySelector('span')?.textContent.trim()).toMatch(/· es$/);
            expect(results()[0].textContent).toContain(labels.markets.google);
            expect(results()[0].textContent).not.toContain(labels.markets.chatGPT);
            await filter('French Polynesia');
            expect(results()).toHaveLength(2);
            await filter('French Polynesia English');
            expect(results()).toHaveLength(1);
            expect(results()[0].textContent).toContain('French Polynesia');
            expect(results()[0].textContent).toContain(labels.markets.chatGPT);
            const portuguese = new Intl.DisplayNames('en', { type: 'language' }).of('pt-BR')!;
            for (const query of [portuguese, 'Brazil ' + portuguese, 'braz port']) {
                await filter(query);
                expect(results()).toHaveLength(1);
                expect(results()[0].textContent).toContain('pt-BR');
            }
            http.expectNone(() => true);
        });

        it('clears the catalog for replacement and never sends a draft or automatically reloads after saving', async () => {
            await load(saved);
            await inspect();
            await click(labels.replace);
            expect(search()).toBeNull();
            expect(root.textContent).not.toContain(labels.markets.load);
            await fill();
            await click(labels.save);
            http.expectOne({ method: 'PUT', url: base }).flush({ ...saved, revision: initial.revision });
            await fixture.whenStable();
            expect(results()).toHaveLength(0);
            http.expectNone(url);
            await click(labels.markets.load);
            const request = http.expectOne(url);
            expect(request.request.body).toEqual({ revision: initial.revision });
            request.flush({ ...catalog, revision: initial.revision });
            await fixture.whenStable();
            await click(labels.disconnect);
            expect(results()).toHaveLength(0);
            await click(en.common.actions.cancel);
            expect(search()).toBeNull();
        });

        it('allows canceling a lookup or abandoning it to edit the connection', async () => {
            await load(saved);
            await click(labels.markets.load);
            const first = http.expectOne(url);
            await click(en.common.actions.cancel);
            expect(first.cancelled).toBe(true);
            await click(labels.markets.load);
            const second = http.expectOne(url);
            await click(labels.replace);
            expect(second.cancelled).toBe(true);
            expect(input('password').value).toBe('');
        });

        it('discards A → B → A results and removes the catalog when another team becomes active', async () => {
            await load(saved);
            await click(labels.markets.load);
            const late = http.expectOne(url);
            activate('b');
            activate('a');
            late.flush(catalog);
            await fixture.whenStable();
            http.expectOne(base + '/status').flush(saved);
            await fixture.whenStable();
            expect(search()).toBeNull();
            await inspect();
            activate('b');
            await fixture.whenStable();
            http.expectOne('/api/user/teams/b/integrations/dataforseo/status').flush({ ...saved, team_id: 'b' });
            await fixture.whenStable();
            expect(root.textContent).not.toContain('Taiwan');
            expect(search()).toBeNull();
            http.expectNone(() => true);
        });

        it('aborts a pending market check when the grant is revoked', async () => {
            await load(saved);
            await click(labels.markets.load);
            const lookup = http.expectOne(url);
            permissions.applyPermissions({ ...permissions.permissions()!, active_team_capabilities: [] });
            await fixture.whenStable();
            expect(lookup.cancelled).toBe(true);
            expect(root.textContent).not.toContain(labels.markets.load);
        });

        it('never repeats a denied market check or automatically retries a second denial', async () => {
            await load(saved);
            await click(labels.markets.load);
            http.expectOne(url).flush({}, { status: 403, statusText: 'Forbidden' });
            await fixture.whenStable();
            expect(search()).toBeNull();
            expect(root.textContent).not.toContain(labels.markets.load);
            await click(en.common.actions.retry);
            http.expectOne(bootstrap).flush(context('b'));
            await fixture.whenStable();
            http.expectOne(betaStatus).flush({}, { status: 403, statusText: 'Forbidden' });
            await fixture.whenStable();
            expect(permissions.permissions()).toBeNull();
            expect(button(en.common.actions.retry).disabled).toBe(false);
            http.expectNone(() => true);
        });

        it('rechecks authority on click even when a stale action is still visible', async () => {
            await load(saved);
            const stale = button(labels.markets.load);
            teams.isSwitching.set(true);
            stale.click();
            await fixture.whenStable();
            http.expectNone(url);
            expect(search()).toBeNull();
        });

        it('shows the hosted unreadable warning once when a market check loses access to the saved pair', async () => {
            setHosting(true);
            await load(saved);
            await click(labels.markets.load);
            http.expectOne(url).flush({ code: 'encryption_unavailable' }, { status: 503, statusText: 'Unavailable' });
            http.expectOne(base + '/status').flush({ ...saved, available: false });
            await fixture.whenStable();
            expect(root.querySelectorAll('p-message')).toHaveLength(1);
            expect(root.textContent).toContain(labels.cloudUnreadable);
            expect(root.textContent).not.toContain('HITKEEP_JWT_SECRET');
            expect(root.textContent).not.toContain(labels.markets.load);
            expect(button(labels.disconnect).disabled).toBe(false);
            http.expectNone(() => true);
        });

        it('reloads only local status on conflict and never displays provider errors', async () => {
            await load(saved);
            await click(labels.markets.load);
            http.expectOne(url).flush({ code: 'provider_unavailable', message: 'private response' }, { status: 502, statusText: 'failure' });
            await fixture.whenStable();
            expect(root.textContent).toContain(labels.errors.provider);
            expect(root.textContent).not.toContain('private response');
            await click(labels.markets.load);
            http.expectOne(url).flush({ code: 'stale_revision' }, { status: 409, statusText: 'conflict' });
            http.expectOne(base + '/status').flush(initial);
            await fixture.whenStable();
            expect(root.textContent).toContain(labels.errors.stale);
            expect(root.textContent).not.toContain(labels.markets.load);
            expect(search()).toBeNull();
            http.expectNone(() => true);
        });
    });

    it('starts with a local status read, explicit field labels, a masked password and a clean provider link', async () => {
        await load();
        expect(root.textContent).toContain('Alpha');
        expect(root.textContent).toContain(labels.disconnected);
        expect(root.textContent).not.toContain(labels.markets.load);
        expect(root.textContent).toContain(labels.scope);
        expect(root.querySelector('time')).toBeNull();
        expect(input('login').labels?.[0].textContent).toBe('API login');
        expect(input('login').type).toBe('text');
        expect(input('password').labels?.[0].textContent).toBe('API password');
        expect(input('password').type).toBe('password');
        expect(input('password').autocomplete).toBe('new-password');
        expect(input('login').autocomplete).toBe('off');
        const signup = root.querySelector<HTMLAnchorElement>('a[rel~="sponsored"]')!;
        expect(signup.href).toBe('https://hitkeep.com/go/dataforseo/');
        expect(signup.textContent.trim()).toBe(labels.signup);
        expect(signup.getAttribute('referrerpolicy')).toBe('no-referrer');
        expect(signup.relList.contains('noreferrer')).toBe(true);
        expect(signup.parentElement!.textContent).toContain(labels.commission);
        const link = root.querySelector<HTMLAnchorElement>('form a')!;
        expect(link.href).toBe('https://app.dataforseo.com/api-access');
        expect(link.rel).toContain('noreferrer');
        http.expectNone(() => true);
    });

    it('links to localized setup docs in the header without sending credentials or making requests', async () => {
        await load();
        await fill();
        const guide = root.querySelector<HTMLAnchorElement>('[settings-card-header] a')!;
        expect(guide.textContent.trim()).toBe(labels.docs);
        expect(guide.href).toBe('https://hitkeep.com/guides/integrations/dataforseo/');
        expect(guide.target).toBe('_blank');
        expect(guide.relList.contains('noopener')).toBe(true);
        expect(guide.relList.contains('noreferrer')).toBe(true);
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(guide.textContent.trim()).toBe(de.integration.dataforseo.docs);
        expect(guide.href).toBe('https://hitkeep.com/de/guides/integrations/dataforseo/');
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
        expect(root.querySelector('a[rel~="sponsored"]')).toBeNull();
        expect(root.querySelector('time')?.dateTime).toBe(saved.last_checked_at);
        await click(labels.replace);
        expect(root.querySelector('a[rel~="sponsored"]')).toBeNull();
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

    it.each([false, true])('allows only confirmed local removal when the saved credentials are unreadable (hosted=%s)', async (hosted) => {
        setHosting(hosted);
        await load({ ...saved, available: false });
        const warning = hosted ? labels.cloudUnreadable : labels.unreadable;
        expect(root.textContent).toContain(warning);
        expect(root.textContent).toContain(labels.scope);
        expect(root.textContent).not.toContain(labels.markets.load);
        expect(root.textContent).not.toContain(labels.replace);
        expect(root.textContent.includes('HITKEEP_JWT_SECRET')).toBe(!hosted);
        expect(root.querySelector('input')).toBeNull();
        expect(root.querySelectorAll('button')).toHaveLength(1);
        await click(labels.disconnect);
        expect(root.textContent).toContain(warning);
        expect(root.textContent).toContain(labels.confirm.replace('{{team}}', 'Alpha'));
        await click(en.common.actions.cancel);
        http.expectNone(() => true);
        await click(labels.disconnect);
        await click(labels.confirmDisconnect);
        http.expectOne({ method: 'DELETE', url: base + '?revision=' + saved.revision }).flush({ ...initial, available: false });
        await fixture.whenStable();
        expect(root.textContent).toContain(labels.removed);
        expect(root.textContent).toContain(hosted ? labels.errors.cloudEncryption : labels.errors.encryption);
        expect(root.textContent).not.toContain(warning);
        expect(root.querySelector('button, input')).toBeNull();
        expect(document.activeElement).toBe(root.querySelector('p-message[tabindex="-1"]'));
    });

    it('hands focus to the current action after editing, canceling, saving and disconnecting', async () => {
        await load(saved);
        expect(document.activeElement).not.toBe(button(labels.replace));
        button(labels.replace).focus();
        await click(labels.replace);
        expect(document.activeElement).toBe(input('login'));
        await click(en.common.actions.cancel);
        expect(document.activeElement).toBe(button(labels.replace));
        await click(labels.disconnect);
        expect(document.activeElement).toBe(button(en.common.actions.cancel));
        await click(en.common.actions.cancel);
        expect(document.activeElement).toBe(button(labels.disconnect));
        await click(labels.disconnect);
        await click(labels.confirmDisconnect);
        http.expectOne(base + '?revision=' + saved.revision).flush(initial);
        await fixture.whenStable();
        expect(document.activeElement).toBe(button(labels.connect));
        await click(labels.connect);
        expect(document.activeElement).toBe(input('login'));
        await fill();
        await click(labels.save);
        http.expectOne(base).flush(saved);
        await fixture.whenStable();
        expect(document.activeElement).toBe(button(labels.replace));
    });

    it('does not focus a newly loaded editor or carry a pending focus change to another team', async () => {
        await load();
        expect(document.activeElement).not.toBe(input('login'));
        await click(en.common.actions.cancel);
        expect(document.activeElement).toBe(button(labels.connect));
        button(labels.connect).click();
        activate('b');
        await fixture.whenStable();
        http.expectOne(betaStatus).flush({ ...initial, team_id: 'b' });
        await fixture.whenStable();
        expect(document.activeElement).not.toBe(input('login'));
    });

    it('does not reclaim focus when the user moved away during a save', async () => {
        await load();
        await fill();
        await click(labels.save);
        const outside = document.createElement('button');
        root.after(outside);
        try {
            outside.focus();
            http.expectOne(base).flush(saved);
            await fixture.whenStable();
            expect(document.activeElement).toBe(outside);
        } finally {
            outside.remove();
        }
    });

    it.each([false, true])('explains setup without connection actions when encryption is unavailable (hosted=%s)', async (hosted) => {
        setHosting(hosted);
        await load({ ...initial, available: false });
        expect(root.textContent).toContain(labels.scope);
        expect(root.textContent).toContain(hosted ? labels.errors.cloudEncryption : labels.errors.encryption);
        expect(root.textContent.includes('HITKEEP_JWT_SECRET')).toBe(!hosted);
        expect(root.querySelector('a')?.textContent.trim()).toBe(labels.docs);
        expect(root.querySelectorAll('a')).toHaveLength(1);
        expect(root.querySelector('button, input')).toBeNull();
        http.expectNone(() => true);
    });

    it.each([false, true])('uses deployment guidance for explicit encryption failures on status reads (hosted=%s)', async (hosted) => {
        setHosting(hosted);
        await open();
        http.expectOne(base + '/status').flush({ code: 'encryption_unavailable', message: 'private' }, { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        expect(root.textContent).toContain(hosted ? labels.errors.cloudEncryption : labels.errors.encryption);
        expect(root.textContent.includes('HITKEEP_JWT_SECRET')).toBe(!hosted);
        expect(root.textContent).not.toContain('private');
        expect(root.querySelector('input')).toBeNull();
        expect(button(en.common.actions.retry).disabled).toBe(false);
        http.expectNone(() => true);
    });

    it('reports a hosted encryption failure even if the next status read succeeds, without replaying the save', async () => {
        setHosting(true);
        await load();
        await fill();
        const password = input('password');
        await click(labels.save);
        http.expectOne({ method: 'PUT', url: base }).flush({ code: 'encryption_unavailable' }, { status: 503, statusText: 'Unavailable' });
        expect(password.value).toBe('');
        http.expectOne(base + '/status').flush(initial);
        await fixture.whenStable();
        expect(root.textContent).toContain(labels.errors.cloudEncryption);
        expect(root.textContent).not.toContain('HITKEEP_JWT_SECRET');
        expect(root.textContent).not.toContain(labels.saved);
        expect(input('password').value).toBe('');
        http.expectNone(() => true);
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
            expect(input('login').value).toBe('fixture-user');
            expect(input('password').value).toBe('sample:value');
        }
    });

    describe('access recovery', () => {
        async function denied() {
            await open();
            http.expectOne(base + '/status').flush({}, { status: 403, statusText: 'Forbidden' });
            await fixture.whenStable();
            expect(permissions.permissions()).toBeNull();
            expect(root.textContent).toContain(labels.errors.access);
            http.expectNone(() => true);
        }

        it.each(['test', 'save'] as const)('clears live inputs on denied %s and retries only against the newly authorized team', async (action) => {
            await load();
            await fill();
            const login = input('login');
            const password = input('password');
            await click(labels[action]);
            const request = http.expectOne(action === 'test' ? { method: 'POST', url: base + '/test' } : { method: 'PUT', url: base });
            request.flush({}, { status: 403, statusText: 'Forbidden' });
            expect(login.value).toBe('');
            expect(password.value).toBe('');
            expect(permissions.permissions()).toBeNull();
            await fixture.whenStable();
            expect(root.textContent).not.toContain('Alpha');
            expect(root.querySelector('form, a')).toBeNull();
            http.expectNone(() => true);

            const retry = button(en.common.actions.retry);
            retry.click();
            retry.click();
            await fixture.whenStable();
            const read = http.expectOne(bootstrap);
            expect(read.request.cache).toBe('no-store');
            expect(read.request.body).toBeNull();
            expect(root.querySelector('button, input')).toBeNull();
            http.expectNone(() => true);
            read.flush(context('b'));
            await fixture.whenStable();
            expect(teams.activeTeamId()).toBe('b');
            expect(permissions.permissions()?.active_team_id).toBe('b');
            http.expectOne({ method: 'GET', url: betaStatus }).flush({ ...initial, team_id: 'b' });
            await fixture.whenStable();
            expect(root.textContent).toContain('Beta');
            expect(input('login').value).toBe('');
            expect(input('password').value).toBe('');
            http.expectNone(() => true);
        });

        it.each(['test', 'save'] as const)('clears both live fields before reading the current revision on a stale %s', async (action) => {
            await load(saved);
            await click(labels.replace);
            await fill();
            const login = input('login');
            const password = input('password');
            await click(labels[action]);
            http.expectOne(action === 'test' ? base + '/test' : base).flush({ code: 'stale_revision' }, { status: 409, statusText: 'Conflict' });
            expect(login.value).toBe('');
            expect(password.value).toBe('');
            http.expectOne(base + '/status').flush(initial);
            await fixture.whenStable();
            expect(input('login').value).toBe('');
            expect(input('password').value).toBe('');
            http.expectNone(() => true);
        });

        it('routes away without loading settings when Retry finds that access to the same team was revoked', async () => {
            await denied();
            await click(en.common.actions.retry);
            const result = context('a');
            http.expectOne(bootstrap).flush({
                ...result,
                teams: { ...result.teams, teams: result.teams.teams.map((team) => ({ ...team, role: 'member' })) },
                permissions: { ...result.permissions, active_team_role: 'member', active_team_capabilities: [] }
            });
            await fixture.whenStable();
            expect(TestBed.inject(Router).url).toBe('/dashboard');
            expect(teams.activeTeam()?.role).toBe('member');
            expect(permissions.permissions()?.active_team_capabilities).toEqual([]);
            expect(root.querySelector('input, button')).toBeNull();
            http.expectNone(() => true);
        });

        it('offers recovery only after the palette switch settles without permissions or a matching site', async () => {
            await load();
            await fill();
            const login = input('login');
            const password = input('password');
            const layout = TestBed.inject(MainLayoutContextService);
            layout.openSiteInTeam('b', { id: 'missing', user_id: profile.id, domain: 'missing.example', created_at: '' });
            await fixture.whenStable();
            expect(login.value).toBe('');
            expect(password.value).toBe('');
            http.expectOne({ method: 'PUT', url: '/api/user/teams/active' }).flush({ active_team_id: 'b' });
            http.expectOne('/api/user/teams').flush(context('b').teams);
            http.expectOne('/api/user/permissions').flush({}, { status: 503, statusText: 'Offline' });
            await fixture.whenStable();
            expect(teams.isSwitching()).toBe(false);
            expect(layout.isTeamSwitchPending()).toBe(true);
            expect(root.querySelector('button, input')).toBeNull();
            http.expectOne('/api/sites').flush([]);
            await fixture.whenStable();
            expect(root.textContent).toContain(labels.errors.access);
            expect(root.querySelector('input')).toBeNull();
            http.expectNone(() => true);
            await click(en.common.actions.retry);
            http.expectOne(bootstrap).flush(context('b'));
            await fixture.whenStable();
            http.expectOne(betaStatus).flush({ ...saved, team_id: 'b' });
            await fixture.whenStable();
            expect(root.textContent).toContain('Beta');
            expect(root.textContent).toContain(labels.replace);
        });

        it('keeps Retry available on a failed or inconsistent refresh without polling or hydrating partial data', async () => {
            await denied();
            await click(en.common.actions.retry);
            http.expectOne(bootstrap).flush('private', { status: 503, statusText: 'Offline' });
            await fixture.whenStable();
            expect(root.textContent).not.toContain('private');
            await click(en.common.actions.retry);
            http.expectOne(bootstrap).flush({ ...context('b'), permissions: context('a').permissions });
            await fixture.whenStable();
            expect(teams.activeTeamId()).toBe('a');
            expect(permissions.permissions()).toBeNull();
            expect(button(en.common.actions.retry).disabled).toBe(false);
            expect(root.querySelector('input')).toBeNull();
            http.expectNone(() => true);
        });

        it('discards an obsolete recovery after A → B → A and cancels another on destruction', async () => {
            await denied();
            await click(en.common.actions.retry);
            const late = http.expectOne(bootstrap);
            teams.activeTeamId.set('b');
            teams.activeTeamId.set('a');
            late.flush(context('b'));
            await fixture.whenStable();
            expect(teams.activeTeamId()).toBe('a');
            expect(permissions.permissions()).toBeNull();
            http.expectNone(() => true);
            await click(en.common.actions.retry);
            const pending = http.expectOne(bootstrap);
            fixture.destroy();
            expect(pending.cancelled).toBe(true);
        });

        it('restarts on an account change without adopting the other profile or team', async () => {
            await denied();
            await click(en.common.actions.retry);
            http.expectOne(bootstrap).flush({ ...context('b'), profile: { ...profile, id: 'other' } });
            await fixture.whenStable();
            expect(restartAfterAccountChange).toHaveBeenCalledOnce();
            expect(teams.activeTeamId()).toBe('a');
            expect(permissions.permissions()).toBeNull();
            expect(TestBed.inject(UserProfileService).profile()?.id).toBe(profile.id);
            http.expectNone(() => true);
        });
    });

    it('refreshes access before retrying a failed status read and reflects a changed encryption configuration', async () => {
        await open();
        http.expectOne(base + '/status').flush('offline', { status: 503, statusText: 'offline' });
        await fixture.whenStable();
        await click(en.common.actions.retry);
        http.expectOne(bootstrap).flush(context('a'));
        await fixture.whenStable();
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
