import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { provideRouter } from '@angular/router';
import { vi } from 'vitest';
import { DASHBOARD_LANGUAGE_CODES, DASHBOARD_LOCALE_MAPPING } from '@core/i18n/supported-locales';
import { SiteService } from '@features/sites/services/site.service';
import { PermissionService } from '@services/permission.service';
import { TeamService } from '@services/team.service';
import de from '../../../../../public/i18n/de.json';
import en from '../../../../../public/i18n/en.json';
import es from '../../../../../public/i18n/es.json';
import fr from '../../../../../public/i18n/fr.json';
import italian from '../../../../../public/i18n/it.json';
import nl from '../../../../../public/i18n/nl.json';
import pt from '../../../../../public/i18n/pt.json';
import { GA4_FILENAME } from './ga4-snapshot';
import { ImportPage } from './import';

const site = { id: 'a', domain: 'example.org', user_id: 'user', created_at: '2026-01-01T00:00:00Z' };
const base = '/api/sites/a';
const oauth = base + '/imports/ga4/oauth';
const langs = { de, en, es, fr, it: italian, nl, pt };

const ga4 = { key: 'ga4', name: 'Google Analytics 4', accepted_extensions: ['.json'], capabilities: ['ga4_web_views'] };
const snapshot = {
    schema: 'hitkeep.ga4.views.v1',
    source_sha256: 'a'.repeat(64),
    host: 'example.org',
    time_zone: 'America/New_York',
    from: '2026-04-01',
    to: '2026-04-01',
    report: { check: 'eventCount', dimension: 'date', event: 'page_view', metric: 'screenPageViews', platform: 'web' },
    total_views: 1,
    days: [{ date: '2026-04-01', views: 1 }]
};

function file(text: string, name = GA4_FILENAME): File {
    return Object.assign(new File([text], name), { arrayBuffer: async () => new TextEncoder().encode(text).buffer });
}

describe('Import manager', () => {
    let fixture: ComponentFixture<ImportPage>;
    let http: HttpTestingController;
    let sites: SiteService;
    let permissions: PermissionService;
    let page: HTMLElement;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                ImportPage,
                TranslocoTestingModule.forRoot({
                    langs,
                    translocoConfig: { availableLangs: DASHBOARD_LANGUAGE_CODES, defaultLang: 'en', reRenderOnLangChange: true },
                    preloadLangs: true
                })
            ],
            providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting(), provideTranslocoLocale({ langToLocaleMapping: DASHBOARD_LOCALE_MAPPING })]
        }).compileComponents();
        http = TestBed.inject(HttpTestingController);
        sites = TestBed.inject(SiteService);
        sites.activeSite.set(site);
        TestBed.inject(TeamService).activeTeamId.set('team');
        permissions = TestBed.inject(PermissionService);
        permissions.applyPermissions({ active_team_id: 'team', instance_role: 'user', permissions: { a: 'admin', b: 'owner' } });
        fixture = TestBed.createComponent(ImportPage);
        page = fixture.nativeElement;
    });

    afterEach(() => http.verify());

    it('does not read providers or history for a viewer, even with a stale admin role', async () => {
        permissions.applyPermissions({ instance_role: 'admin', instance_capabilities: [], permissions: { a: 'admin' }, site_capabilities: { a: ['site.view'] } });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.permission.title);
        http.expectNone(() => true);
    });

    it('cancels old lists and clears the flow before the next site or team responds', async () => {
        TestBed.tick();
        const oldProviders = http.expectOne(base + '/importers');
        const oldHistory = http.expectOne(base + '/imports');
        sites.activeSite.set({ ...site, id: 'b' });
        TestBed.tick();
        expect(oldProviders.cancelled).toBe(true);
        expect(oldHistory.cancelled).toBe(true);
        http.expectOne('/api/sites/b/importers').flush([{ key: 'plausible', name: 'Plausible', accepted_extensions: ['.csv'], capabilities: [] }]);
        http.expectOne('/api/sites/b/imports').flush({ imports: [] });
        await fixture.whenStable();
        page.querySelector<HTMLButtonElement>('.imports-provider-option')!.click();
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.dropzone.title);
        TestBed.inject(TeamService).activeTeamId.set('other');
        await fixture.whenStable();
        expect(page.textContent).not.toContain('Plausible');
        expect(page.textContent).toContain(en.imports.permission.title);
    });

    it.each([
        { key: 'plausible', name: 'Plausible', extensions: ['.zip', '.csv'] },
        { key: 'simpleanalytics', name: 'Simple Analytics', extensions: ['.csv'] }
    ])('keeps the $name picker and labels when GA4 is also available', async ({ key, name, extensions }) => {
        TestBed.tick();
        http.expectOne(base + '/importers').flush([ga4, { key, name, accepted_extensions: extensions, capabilities: [] }]);
        http.expectOne(base + '/imports').flush({ imports: [] });
        await fixture.whenStable();
        const option = page.querySelector<HTMLButtonElement>(`button[aria-label="Select ${name} importer"]`)!;
        expect(option.querySelector('img')?.getAttribute('src')).toBe(`icons/importers/${key}.svg`);
        option.click();
        await fixture.whenStable();
        expect(page.querySelector('.imports-upload-toolbar img')?.getAttribute('src')).toBe(`icons/importers/${key}.svg`);
        const picker = page.querySelector<HTMLInputElement>('input[type=file]')!;
        expect(picker.multiple).toBe(true);
        expect(picker.accept).toBe(extensions.join(','));
        expect(page.textContent).toContain('Drop files here');
        expect(page.textContent).toContain('Upload and validate');
        expect(page.textContent).not.toContain(GA4_FILENAME);
    });

    async function openGa4() {
        TestBed.tick();
        http.expectOne(base + '/importers').flush([ga4]);
        http.expectOne(base + '/imports').flush({ imports: [] });
        await fixture.whenStable();
        page.querySelector<HTMLButtonElement>('.imports-provider-option')!.click();
        await fixture.whenStable();
        return http.expectOne({ method: 'GET', url: oauth + '/status' });
    }

    async function selectGa4(status = { configured: true, connected: false }) {
        (await openGa4()).flush(status);
        await fixture.whenStable();
    }

    const retryStatus = () => page.querySelector<HTMLButtonElement>('[data-testid="ga4-oauth-retry"] button');

    it('allows a localized status retry without suggesting a configuration change or blocking snapshots', async () => {
        (await openGa4()).flush('untrusted response', { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.applicationError.client.title);
        expect(page.textContent).not.toContain('untrusted response');
        expect(page.textContent).not.toContain(en.imports.ga4.oauth.notConfigured);
        expect(page.querySelector('[data-testid="ga4-oauth-connect"]')).toBeNull();
        expect(page.querySelector('[data-testid="ga4-copy-agent-prompt"]')!.closest('details')?.open).toBe(true);
        expect(page.querySelector<HTMLButtonElement>('.imports-upload-empty')?.disabled).toBe(false);
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(page.textContent).toContain(de.applicationError.client.title);
        expect(retryStatus()?.textContent).toContain(de.common.actions.retry);
        retryStatus()!.click();
        await fixture.whenStable();
        expect(retryStatus()).toBeNull();
        expect(page.textContent).toContain(de.common.loading);
        http.expectOne({ method: 'GET', url: oauth + '/status' }).flush({ configured: true, connected: false });
        await fixture.whenStable();
        expect(page.textContent).not.toContain(de.applicationError.client.title);
        expect(page.querySelector('[data-testid="ga4-oauth-connect"]')).not.toBeNull();
        http.expectNone(() => true);
    });

    it('only suggests configuration after a confirmed response and cancels the previous site’s retry', async () => {
        (await openGa4()).flush({});
        await fixture.whenStable();
        expect(page.textContent).not.toContain(en.imports.ga4.oauth.notConfigured);
        retryStatus()!.click();
        const pending = http.expectOne({ method: 'GET', url: oauth + '/status' });
        sites.activeSite.set({ ...site, id: 'b', domain: 'other.example.org' });
        TestBed.tick();
        expect(pending.cancelled).toBe(true);
        http.expectOne('/api/sites/b/importers').flush([ga4]);
        http.expectOne('/api/sites/b/imports').flush({ imports: [] });
        await fixture.whenStable();
        page.querySelector<HTMLButtonElement>('.imports-provider-option')!.click();
        await fixture.whenStable();
        http.expectOne('/api/sites/b/imports/ga4/oauth/status').flush({ configured: false, connected: false });
        await fixture.whenStable();
        expect(retryStatus()).toBeNull();
        expect(page.textContent).toContain(en.imports.ga4.oauth.notConfigured);
        expect(page.querySelector('[data-testid="ga4-oauth-connect"]')).toBeNull();
        http.expectNone(() => true);
    });

    it('shows the first retained UTC date before an import, only for sites with a cutoff', async () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            vi.setSystemTime(new Date('2026-04-01T23:59:00Z'));
            sites.activeSite.set({ ...site, data_retention_days: 60 });
            await selectGa4();
            const notice = () => page.querySelector('[data-testid="import-retention"]');
            expect(notice()?.textContent).toContain('Jan 31, 2026');
            expect(notice()?.textContent).toContain('UTC');
        } finally {
            vi.useRealTimers();
        }
    });

    it('offers the offline flow only for the advertised GA4 capability', async () => {
        TestBed.tick();
        http.expectOne(base + '/importers').flush([{ ...ga4, capabilities: [] }]);
        http.expectOne(base + '/imports').flush({ imports: [] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.providers.empty);
        expect(page.textContent).not.toContain(ga4.name);
        expect(page.querySelector('input[type=file]')).toBeNull();
    });

    it('shows a single snapshot picker, local preview and export instructions and a key warning', async () => {
        await selectGa4({ configured: true, connected: false });
        const input = page.querySelector<HTMLInputElement>('input[type=file]')!;
        expect(input.multiple).toBe(false);
        expect(input.accept).toBe('.json');
        expect(page.querySelector('[data-testid="import-retention"]')).toBeNull();
        expect(page.querySelector('[data-testid="ga4-oauth-connect"]')).not.toBeNull();
        expect(page.querySelector('[data-testid="ga4-copy-agent-prompt"]')).not.toBeNull();
        expect(page.textContent).toContain('hitkeep import ga4-preview');
        expect(page.textContent).toContain('--export-dir DIR');
        expect(page.textContent).toContain('Never upload your Google key file');
        expect(page.textContent).toContain(en.imports.ga4.takeout);
        expect(page.querySelector('a')?.href).toBe('https://hitkeep.com/guides/data/import-ga4/');
        expect(page.querySelector('a')?.closest('details')).toBeNull();
    });

    const main = { stream_id: '123456', display_name: 'Main', default_uri: 'https://example.org', host: 'example.org' };
    const shop = { stream_id: '654321', display_name: 'Shop', default_uri: 'https://shop.example.org', host: 'shop.example.org' };
    const details = { property_id: '987654', display_name: 'Acme Web', time_zone: 'UTC', streams: [shop, main] };
    const start = () => page.querySelector<HTMLButtonElement>('[data-testid="ga4-oauth-import"] button')!;
    const host = () => page.querySelector<HTMLElement>('#ga4-oauth-host[role="combobox"]')!;
    const review = () => page.querySelector<HTMLElement>('[data-testid="ga4-oauth-review"]')!.textContent;

    async function discoverHosts() {
        await selectGa4({ configured: true, connected: true });
        http.expectOne(oauth + '/properties').flush({
            properties: [
                { property_id: '987654', display_name: 'Acme Web', account_name: 'Acme' },
                { property_id: '999999', display_name: 'Shop', account_name: 'Acme' }
            ]
        });
        await fixture.whenStable();
        fixture.componentInstance['onGa4PropertySelected']('987654');
        return http.expectOne(oauth + '/properties/987654/streams');
    }

    async function expectBlocked() {
        await fixture.whenStable();
        expect(start().disabled).toBe(true);
        const pending = fixture.componentInstance['runGa4OAuthImport']();
        http.expectNone(oauth + '/import');
        await pending;
    }

    async function chooseHost(position: 'Home' | 'End') {
        host().focus();
        for (const key of [position, 'Enter']) {
            host().dispatchEvent(new KeyboardEvent('keydown', { key, code: key, bubbles: true }));
            await fixture.whenStable();
        }
    }

    const reloadProperties = () => page.querySelector<HTMLButtonElement>('[data-testid="ga4-oauth-reload-properties"] button');

    it('distinguishes no accessible properties from a failed lookup and recovers without reconnecting', async () => {
        const transloco = TestBed.inject(TranslocoService);
        const empty = () => transloco.translate('imports.ga4.oauth.noProperties');
        await selectGa4({ configured: true, connected: true });
        expect(reloadProperties()).toBeNull();
        http.expectOne(oauth + '/properties').flush({ properties: [] });
        await expectBlocked();
        expect(page.textContent).toContain(empty());
        expect(page.textContent).toContain(en.imports.ga4.oauth.disconnect);
        expect(reloadProperties()?.textContent).toContain(en.common.actions.refresh);
        transloco.setActiveLang('de');
        await fixture.whenStable();
        expect(page.textContent).toContain(empty());
        reloadProperties()!.click();
        await fixture.whenStable();
        expect(reloadProperties()).toBeNull();
        expect(page.textContent).not.toContain(empty());
        http.expectOne(oauth + '/properties').flush('untrusted response', { status: 503, statusText: 'Unavailable' });
        await expectBlocked();
        expect(page.textContent).not.toContain('untrusted response');
        expect(page.textContent).not.toContain(de.imports.errors.generic);
        expect(page.textContent).not.toContain(empty());
        expect(page.textContent).toContain(de.applicationError.client.title);
        expect(reloadProperties()?.textContent).toContain(de.common.actions.retry);
        reloadProperties()!.click();
        http.expectOne(oauth + '/properties').flush({ properties: [{ property_id: '987654', display_name: 'Shop' }] });
        await expectBlocked();
        expect(reloadProperties()).toBeNull();
        expect(page.textContent).not.toContain(de.applicationError.client.title);
        fixture.componentInstance['onGa4PropertySelected']('987654');
        http.expectOne(oauth + '/properties/987654/streams').flush(details);
        await fixture.whenStable();
        expect(start().disabled).toBe(false);
        expect(review()).toContain(site.domain);
    });

    it('offers reconnect on expired property access and cancels a refresh on site change', async () => {
        await selectGa4({ configured: true, connected: true });
        http.expectOne(oauth + '/properties').flush({}, { status: 401, statusText: 'Expired' });
        await fixture.whenStable();
        expect(page.querySelector('[data-testid="ga4-oauth-connect"]')).not.toBeNull();
        expect(reloadProperties()).toBeNull();
        fixture.componentInstance['changeProvider']();
        await fixture.whenStable();
        page.querySelector<HTMLButtonElement>('.imports-provider-option')!.click();
        http.expectOne(oauth + '/status').flush({ configured: true, connected: true });
        http.expectOne(oauth + '/properties').flush({ properties: [] });
        await fixture.whenStable();
        reloadProperties()!.click();
        const pending = http.expectOne(oauth + '/properties');
        sites.activeSite.set({ ...site, id: 'b' });
        TestBed.tick();
        expect(pending.cancelled).toBe(true);
        http.expectOne('/api/sites/b/importers').flush([ga4]);
        http.expectOne('/api/sites/b/imports').flush({ imports: [] });
        await fixture.whenStable();
        expect(page.querySelector('[data-testid="ga4-oauth-panel"]')).toBeNull();
    });

    it('keeps invalid Google date ranges local and accepts the inclusive UTC boundaries', async () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            vi.setSystemTime(new Date('2026-12-27T23:58:00Z'));
            const request = await discoverHosts();
            request.flush(details);
            await fixture.whenStable();
            const from = page.querySelector<HTMLInputElement>('#ga4-oauth-from')!;
            const to = page.querySelector<HTMLInputElement>('#ga4-oauth-to')!;
            const transloco = TestBed.inject(TranslocoService);
            const error = () => page.querySelector('#ga4-oauth-range-error')?.textContent;
            const change = (field: HTMLInputElement, value: string) => {
                field.value = value;
                field.dispatchEvent(new Event('input', { bubbles: true }));
            };
            for (const [first, last] of [
                ['2014-12-31', '2015-01-01'],
                ['2026-12-24', '2026-12-28'],
                ['2020-01-01', '2025-01-05'],
                ['2026-12-02', '2026-12-01'],
                ['', '2025-01-01']
            ] as const) {
                change(from, first);
                change(to, last);
                await expectBlocked();
                expect(error()).toContain(transloco.translate('imports.ga4.oauth.invalidRange'));
                expect(from.getAttribute('aria-describedby')).toBe('ga4-oauth-range-error');
                expect(to.getAttribute('aria-invalid')).toBe('true');
            }
            const english = error();
            transloco.setActiveLang('de');
            await fixture.whenStable();
            expect(error()).toContain(transloco.translate('imports.ga4.oauth.invalidRange'));
            expect(error()).not.toBe(english);
            for (const [first, last] of [
                ['2015-01-01', '2015-01-01'],
                ['2020-01-01', '2025-01-04'],
                ['2026-12-27', '2026-12-27']
            ] as const) {
                change(from, first);
                change(to, last);
                await fixture.whenStable();
                expect(start().disabled).toBe(false);
                expect(page.querySelector('#ga4-oauth-range-error')).toBeNull();
                expect(from.hasAttribute('aria-invalid')).toBe(false);
                expect(review()).toContain(site.domain);
            }
        } finally {
            vi.useRealTimers();
        }
    });

    it('blocks a pending or failed lookup and reviews the matched host from a successful retry', async () => {
        const request = await discoverHosts();
        await expectBlocked();
        expect(host().getAttribute('aria-disabled')).toBe('true');
        expect(review()).toContain(en.imports.ga4.oauth.hostsLoading);
        request.flush('untrusted details', { status: 503, statusText: 'Unavailable' });
        await expectBlocked();
        expect(page.textContent).toContain(en.imports.ga4.oauth.hostsFailed);
        expect(page.textContent).not.toContain('untrusted details');
        Array.from(page.querySelectorAll('button'))
            .find((button) => button.textContent?.trim() === en.common.actions.retry)!
            .click();
        const retry = http.expectOne(oauth + '/properties/987654/streams');
        await expectBlocked();
        fixture.componentInstance['ga4From'].set('2026-04-01');
        fixture.componentInstance['ga4To'].set('2026-04-05');
        retry.flush(details);
        await fixture.whenStable();
        expect(start().disabled).toBe(false);
        expect(fixture.componentInstance['ga4SelectedHost']()).toBe('example.org');
        const range = new Intl.DateTimeFormat('en-US', { dateStyle: 'medium', timeZone: 'UTC' }).formatRange(new Date('2026-04-01'), new Date('2026-04-05'));
        expect(review()).toContain(range);
        expect(review()).toContain(site.domain);

        const pending = fixture.componentInstance['runGa4OAuthImport']();
        const post = http.expectOne({ method: 'POST', url: oauth + '/import' });
        expect(post.request.body).toEqual({ property_id: '987654', host: 'example.org', from: '2026-04-01', to: '2026-04-05' });
        const completedJob = { ...job, status: 'completed', rows_imported: 14, manifest: { ...job.manifest, overlap: { policy: 'skip_native_day', native_traffic_days: 0 } } };
        post.flush(completedJob);
        await pending;
        http.expectOne(base + '/imports').flush({ imports: [completedJob] });
        await fixture.whenStable();
        expect(fixture.componentInstance['currentJob']()?.status).toBe('completed');
    });

    it('cancels stale lookups and rejects another property’s streams or a host outside the current list', async () => {
        const first = await discoverHosts();
        const component = fixture.componentInstance;
        component['onGa4PropertySelected']('999999');
        expect(first.cancelled).toBe(true);
        http.expectOne(oauth + '/properties/999999/streams').flush(details);
        await expectBlocked();
        expect(page.textContent).toContain(en.imports.ga4.oauth.hostsFailed);
        component['onGa4PropertySelected']('987654');
        http.expectOne(oauth + '/properties/987654/streams').flush(details);
        await fixture.whenStable();
        expect(start().disabled).toBe(false);
        component['onGa4PropertySelected']('999999');
        const next = http.expectOne(oauth + '/properties/999999/streams');
        await expectBlocked();
        next.flush({ ...details, property_id: '999999', streams: [shop] });
        await expectBlocked();
        expect(host().textContent).toContain(en.imports.ga4.oauth.hostPlaceholder);
        component['ga4SelectedHost'].set(main.host);
        await expectBlocked();
        await chooseHost('Home');
        expect(review()).toContain(site.domain);
        expect(review()).toContain(shop.host);
        start().click();
        const post = http.expectOne({ method: 'POST', url: oauth + '/import' });
        expect(post.request.body).toMatchObject({ property_id: '999999', host: shop.host });
        post.flush({}, { status: 401, statusText: 'Expired' });
        await fixture.whenStable();
        expect(page.querySelector('[data-testid="ga4-oauth-connect"]')).not.toBeNull();
    });

    it.each(DASHBOARD_LANGUAGE_CODES)('requires an explicit keyboard choice for all hosts in %s', async (language) => {
        const request = await discoverHosts();
        request.flush({ ...details, streams: [shop, { ...main, host: 'localhost' }] });
        const transloco = TestBed.inject(TranslocoService);
        transloco.setActiveLang(language);
        await expectBlocked();
        const messages = langs[language].imports.ga4.oauth;
        expect(host().textContent).toContain(messages.hostPlaceholder);
        expect(review()).toContain(messages.hostMismatch.replace('{{domain}}', site.domain));
        await chooseHost('End');
        expect(host().textContent).toContain(messages.allHosts);
        expect(review()).toContain(messages.allHosts);
        expect(start().disabled).toBe(false);
        transloco.setActiveLang('en');
        await fixture.whenStable();
        expect(review()).toContain(en.imports.ga4.oauth.allHosts);
        start().click();
        const post = http.expectOne({ method: 'POST', url: oauth + '/import' });
        expect(post.request.body).toMatchObject({ property_id: '987654', host: '' });
        post.flush({}, { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.errors.generic);
    });

    it('never infers all hosts from an empty stream list or reuses that choice on another site', async () => {
        const request = await discoverHosts();
        request.flush({ ...details, streams: [] });
        await expectBlocked();
        await chooseHost('End');
        expect(start().disabled).toBe(false);
        sites.activeSite.set({ ...site, id: 'b' });
        await fixture.componentInstance['runGa4OAuthImport']();
        TestBed.tick();
        http.expectOne('/api/sites/b/importers').flush([ga4]);
        http.expectOne('/api/sites/b/imports').flush({ imports: [] });
        await fixture.whenStable();
        expect(page.querySelector('[data-testid="ga4-oauth-import"]')).toBeNull();
    });

    it('refuses renamed keys, extra fields, wrong reports and invalid selections before any upload request', async () => {
        await selectGa4();
        const valid = JSON.stringify(snapshot);
        const unexpected = { private_key: 'test-only' };
        const invalid = [
            [file(valid, 'GA4-views-v1.json')],
            [file(valid), file('{}', 'key.json')],
            [file('')],
            [file(valid.padEnd(8193))],
            [file('{')],
            [file(JSON.stringify({ type: 'service_account', ...unexpected }))],
            [file(JSON.stringify({ ...snapshot, ...unexpected }))],
            [file(JSON.stringify({ ...snapshot, report: { ...snapshot.report, ...unexpected } }))],
            [file(JSON.stringify({ ...snapshot, days: [{ ...snapshot.days[0], ...unexpected }] }))],
            [file(JSON.stringify({ ...snapshot, host: unexpected }))],
            [file(valid.replace('screenPageViews', 'sessions'))],
            [file(valid.replace('hitkeep.ga4.views.v1', 'unknown'))],
            [file(valid.replace('{', '{"host":"test-only",'))]
        ];
        for (const files of invalid) {
            await fixture.componentInstance['uploadAndValidate']({ files });
            http.expectNone(() => true);
        }
        await fixture.whenStable();
        expect(page.textContent).toContain('Nothing was uploaded');
        expect(page.textContent).not.toContain('test-only');
    });

    it('does not start an upload if permission changes during local file inspection', async () => {
        await selectGa4();
        const pending = fixture.componentInstance['uploadAndValidate']({ files: [file(JSON.stringify(snapshot))] });
        permissions.permissions.set(null);
        await pending;
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.permission.title);
        http.expectNone(() => true);
    });

    const job = {
        id: 'batch',
        site_id: 'a',
        provider: 'ga4',
        status: 'validated',
        rows_scanned: 1,
        rows_imported: 0,
        created_at: '2026-05-01T00:00:00Z',
        manifest: {
            time_zone: snapshot.time_zone,
            date_start: '2026-04-01T00:00:00Z',
            date_end: '2026-04-01T00:00:00Z',
            rows_accepted: 1,
            overlap: { policy: 'separate_history', native_traffic_days: 1, imported_traffic_days: 1 }
        }
    };

    const visitors = { key: 'visitors', name: 'Visitors', rows_accepted: 1, pageviews: 42 };
    const events = { key: 'custom_events', name: 'Custom events', rows_accepted: 2, events: 4 };
    const properties = { key: 'custom_props', name: 'Custom properties', rows_accepted: 1, events: 1 };

    it.each([
        { provider: 'plausible', datasets: [visitors, { ...visitors, key: 'pages', name: 'Pages' }, events, properties], totals: ['5', '', ''] },
        { provider: 'plausible', datasets: [visitors, events], totals: ['3', '42', '4'] },
        { provider: 'plausible', datasets: [properties], totals: ['1', '', ''] },
        {
            provider: 'ga4',
            datasets: [
                { name: 'traffic', rows_accepted: 1, pageviews: 42 },
                { name: 'page', rows_accepted: 2, pageviews: 42 }
            ],
            totals: ['3', '']
        },
        { provider: 'simpleanalytics', datasets: [{ key: 'datapoints', name: 'Datapoints', rows_accepted: 42, pageviews: 42 }], totals: ['42', '42'] }
    ])('totals accepted rows without adding overlapping $provider metrics for $totals', async ({ provider, datasets, totals }) => {
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        http.expectOne(base + '/importers').flush([provider === 'ga4' ? ga4 : { key: provider, name: provider, accepted_extensions: ['.csv'], capabilities: [] }]);
        const manifest = { provider, datasets, rows_accepted: Number(totals[0]), rows_skipped: 0, files: [], warnings: [], overlap: { policy: 'skip_native_day' } };
        http.expectOne(base + '/imports').flush({ imports: [{ ...job, provider, status: provider === 'ga4' ? 'completed' : 'validated', manifest }] });
        await fixture.whenStable();

        const table = page.querySelector('[data-testid="import-datasets-table"]')!;
        expect(table.querySelectorAll('tr[data-row-key]')).toHaveLength(datasets.length);
        expect(Array.from(table.querySelectorAll('.app-table__total td'), (cell) => cell.textContent?.trim())).toEqual([en.table.total, ...totals]);
    });

    it.each([
        { error: 'Plausible files could not be matched to the preview. Upload and validate the export again.', key: 'plausiblePreview' },
        { error: 'Plausible files could not be matched to the preview. Rows from the interrupted import may remain. Deleting this import removes those rows.', key: 'plausibleInterrupted' },
        { error: 'Another provider diagnostic', key: null }
    ] as const)('localizes Plausible preview failures on language change and preserves unknown errors: $key', async ({ error, key }) => {
        const provider = 'plausible';
        const warning = { code: 'unsupported_schema', file: 'pages.csv', message: 'CSV header does not match a supported Plausible export schema.' };
        const warnings = [warning, { code: 'other', message: 'Separate warning' }];
        const manifest = { provider, datasets: [visitors], rows_accepted: 1, rows_skipped: 0, files: [], warnings, overlap: { policy: 'skip_native_day' } };
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        http.expectOne(base + '/importers').flush([{ key: provider, name: provider, accepted_extensions: ['.csv'], capabilities: [] }]);
        http.expectOne(base + '/imports').flush({ imports: [{ ...job, provider, status: 'failed', error, manifest }] });
        const transloco = TestBed.inject(TranslocoService);
        for (const language of DASHBOARD_LANGUAGE_CODES) {
            transloco.setActiveLang(language);
            await fixture.whenStable();
            const messages = langs[language].imports;
            expect(page.textContent).toContain(key ? messages.errors[key] : error);
            expect(page.textContent).toContain('pages.csv: ' + messages.warnings.plausibleSchema);
            expect(page.textContent).toContain('Separate warning');
        }
        transloco.setActiveLang('de');
        const target = fixture.componentInstance['history']()[0];
        fixture.componentInstance['requestDelete'](target);
        await fixture.whenStable();
        const dialog = document.body.querySelector<HTMLElement>('[role="alertdialog"]')!;
        const retained = de.imports.errors.plausibleInterrupted;
        expect(dialog.textContent?.includes(retained)).toBe(key === 'plausibleInterrupted');
        http.expectNone((request) => request.method === 'DELETE');
    });

    it.each([
        { provider: 'plausible', accepted: 1, skipped: 0, lang: 'en', label: 'Import about 1 row' },
        { provider: 'simpleanalytics', accepted: 2, skipped: 1, lang: 'es', label: 'Importar aprox. 1 fila' },
        { provider: 'plausible', accepted: 1, skipped: 1, lang: 'en', label: 'Import about 0 rows' },
        { provider: 'simpleanalytics', accepted: 1, skipped: 1, lang: 'fr', label: 'Importer environ 0 ligne' },
        { provider: 'plausible', accepted: 12346, skipped: 1, lang: 'de', label: 'Etwa 12.345 Zeilen importieren' }
    ])('labels the $provider start action in $lang as "$label"', async ({ provider, accepted, skipped, lang, label }) => {
        const manifest = { provider, rows_accepted: accepted, overlap: { estimated_skipped_rows: skipped } };
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        http.expectOne(base + '/importers').flush([{ key: provider, name: provider, accepted_extensions: ['.csv'], capabilities: [] }]);
        http.expectOne(base + '/imports').flush({ imports: [{ ...job, provider, manifest }] });
        await fixture.whenStable();
        TestBed.inject(TranslocoService).setActiveLang(lang);
        await fixture.whenStable();
        const button = page.querySelector('p-button[icon="pi pi-play"] button')!;
        expect(button.textContent?.trim()).toBe(label);
        expect(button.getAttribute('aria-label')).toBe(label);
    });

    it('keeps Start import enabled when one overlapping Plausible event accounts for three skipped rows', async () => {
        const provider = 'plausible';
        const manifest = {
            provider,
            rows_accepted: 3,
            datasets: [
                { key: 'pages', name: 'Pages', rows_accepted: 2, pageviews: 8 },
                { ...events, rows_accepted: 1, events: 1 }
            ],
            event_property_coverage: { attributed_rows: 1, attributed_property_keys: ['path'] },
            overlap: { native_event_keys: 1, estimated_skipped_events: 1, estimated_skipped_rows: 3 }
        };
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        http.expectOne(base + '/importers').flush([{ key: provider, name: 'Plausible', accepted_extensions: ['.csv'], capabilities: [] }]);
        http.expectOne(base + '/imports').flush({ imports: [{ ...job, provider, rows_scanned: 3, manifest }] });
        for (const language of ['en', 'de'] as const) {
            TestBed.inject(TranslocoService).setActiveLang(language);
            await fixture.whenStable();
            const button = page.querySelector<HTMLButtonElement>('p-button[icon="pi pi-play"] button')!;
            const label = langs[language].imports.actions.startImport;
            expect(button.textContent?.trim()).toBe(label);
            expect(button.getAttribute('aria-label')).toBe(label);
            expect(button.disabled).toBe(false);
        }
    });

    it('localizes reviewed Plausible counts and preserves source days when switching languages', async () => {
        const provider = 'plausible';
        const datasets = [visitors, { ...visitors, key: 'pages', name: 'Pages', rows_accepted: 12344, pageviews: 12344 }];
        const manifest = { provider, datasets, files: ['visitors.csv', 'pages.csv'], rows_accepted: 12345, warnings: [], date_start: '2026-04-01T00:00:00Z', date_end: '2026-04-02T00:00:00Z' };
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        http.expectOne(base + '/importers').flush([{ key: provider, name: 'Plausible', accepted_extensions: ['.csv'], capabilities: [] }]);
        http.expectOne(base + '/imports').flush({ imports: [{ ...job, provider, manifest }] });
        const transloco = TestBed.inject(TranslocoService);
        for (const language of DASHBOARD_LANGUAGE_CODES) {
            transloco.setActiveLang(language);
            await fixture.whenStable();
            expect(page.querySelector('.imports-metric strong')?.textContent?.trim()).toBe(new Intl.NumberFormat(DASHBOARD_LOCALE_MAPPING[language]).format(manifest.rows_accepted));
            const dates = new Intl.DateTimeFormat(DASHBOARD_LOCALE_MAPPING[language], { dateStyle: 'medium', timeZone: 'UTC' });
            expect(page.textContent).toContain(dates.format(Date.UTC(2026, 3, 1)) + ' - ' + dates.format(Date.UTC(2026, 3, 2)));
        }
    });

    async function sendChunk() {
        const text = JSON.stringify(snapshot);
        const pending = fixture.componentInstance['uploadAndValidate']({ files: [file(text)] });
        // Resolve the file read and the local check before HTTP begins.
        await Promise.resolve();
        await Promise.resolve();
        const create = http.expectOne({ method: 'POST', url: base + '/imports/ga4/uploads' });
        expect(create.request.body).toEqual({ files: [{ filename: GA4_FILENAME, size_bytes: text.length }] });
        create.flush({ import_id: 'batch', provider: 'ga4', chunk_size: 8192, files: [{ id: 'file' }] });
        await Promise.resolve();
        const chunk = http.expectOne({ method: 'PUT', url: base + '/imports/uploads/batch/files/file/chunks?offset=0' });
        expect(chunk.request.body).toBeInstanceOf(Blob);
        expect(chunk.request.body.size).toBe(text.length);
        expect(chunk.request.body.type).toBe('application/octet-stream');
        return { chunk, pending };
    }

    async function upload() {
        const { chunk, pending } = await sendChunk();
        chunk.flush({ complete: true });
        await Promise.resolve();
        const validate = http.expectOne({ method: 'POST', url: base + '/imports/uploads/batch/validate' });
        return { validate, pending };
    }

    async function reviewGa4() {
        await selectGa4();
        const { validate, pending } = await upload();
        validate.flush(job);
        await pending;
        http.expectOne(base + '/imports').flush({ imports: [job] });
        await fixture.whenStable();
    }

    function refreshHistory() {
        page.querySelector('#imports-history-title')!.parentElement!.querySelector('button')!.click();
        TestBed.tick();
        return http.expectOne(base + '/imports');
    }

    it('keeps an Activity link when history fails before importers load', async () => {
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        http.expectOne(base + '/imports').flush(null, { status: 503, statusText: 'Unavailable' });
        http.expectOne(base + '/importers').flush([ga4]);
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.errors.loadHistory);
        refreshHistory().flush({ imports: [job] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.actions.startImport);
        http.expectNone(() => true);
    });

    const retryImporters = () => page.querySelector<HTMLButtonElement>('[data-testid="imports-retry-providers"] button');

    it('retries only the failed importer lookup and restores the authorized Activity review', async () => {
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        http.expectOne(base + '/importers').flush(null, { status: 503, statusText: 'Unavailable' });
        http.expectOne(base + '/imports').flush({ imports: [job] });
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(page.textContent).toContain(de.imports.errors.loadImporters);
        expect(page.textContent).not.toContain(de.imports.providers.empty);
        expect(retryImporters()?.textContent).toContain(de.common.actions.retry);
        retryImporters()!.click();
        http.expectOne({ method: 'GET', url: base + '/importers' }).flush([ga4]);
        await fixture.whenStable();
        expect(page.textContent).toContain(de.imports.actions.startImport);
        expect(retryImporters()).toBeNull();
        http.expectNone(() => true);
    });

    it('cancels a provider retry on site change and distinguishes a successful empty result', async () => {
        TestBed.tick();
        http.expectOne(base + '/imports').flush({ imports: [] });
        http.expectOne(base + '/importers').flush(null, { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        retryImporters()!.click();
        const pending = http.expectOne(base + '/importers');
        sites.activeSite.set({ ...site, id: 'b' });
        TestBed.tick();
        expect(pending.cancelled).toBe(true);
        http.expectOne('/api/sites/b/importers').flush([]);
        http.expectOne('/api/sites/b/imports').flush({ imports: [] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.providers.empty);
        expect(page.textContent).not.toContain(en.imports.errors.loadImporters);
        expect(retryImporters()).toBeNull();
    });

    it('reconciles an expired validation on Refresh and offers a new upload', async () => {
        await reviewGa4();
        refreshHistory().flush({ imports: [{ ...job, status: 'failed', error: 'private details' }] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.failed);
        expect(page.textContent).toContain(en.imports.actions.newImport);
        expect(page.textContent).not.toContain(en.imports.actions.startImport);
        expect(page.textContent).not.toContain('private details');
        await fixture.componentInstance['startImport']();
        http.expectNone(base + '/imports/batch/start');
    });

    it('prevents a stale start after a list error and restores the same review on retry', async () => {
        await reviewGa4();
        refreshHistory().flush(null, { status: 500, statusText: 'Error' });
        await fixture.whenStable();
        expect(page.textContent).not.toContain(en.imports.actions.startImport);
        await fixture.componentInstance['startImport']();
        http.expectNone(base + '/imports/batch/start');
        refreshHistory().flush({ imports: [job] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.actions.startImport);
    });

    it('checks a rejected start before allowing another start', async () => {
        await reviewGa4();
        const pending = fixture.componentInstance['startImport']();
        http.expectOne(base + '/imports/batch/start').flush({ code: 'import_state_conflict', message: 'internal' }, { status: 409, statusText: 'Conflict' });
        await pending;
        await fixture.componentInstance['startImport']();
        http.expectNone(base + '/imports/batch/start');
        http.expectOne(base + '/imports').flush({ imports: [{ ...job, status: 'failed' }] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.failed);
        expect(page.textContent).not.toContain('internal');
        expect(page.textContent).not.toContain(en.imports.actions.startImport);
    });

    it('resumes polling after a lost start response without submitting the job twice', async () => {
        await reviewGa4();
        vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
        try {
            const start = fixture.componentInstance['startImport']();
            http.expectOne(base + '/imports/batch/start').flush(null, { status: 503, statusText: 'Unavailable' });
            await start;
            http.expectOne(base + '/imports').flush({ imports: [{ ...job, status: 'running' }] });
            TestBed.tick();
            expect(page.textContent).toContain(en.imports.running);
            expect(page.textContent).not.toContain(en.imports.ga4.retry);
            vi.advanceTimersByTime(1500);
            const poll = http.expectOne({ method: 'GET', url: base + '/imports/batch' });
            fixture.componentInstance['resetFlow']();
            expect(poll.cancelled).toBe(true);
        } finally {
            vi.useRealTimers();
        }
    });

    it('clears a lost start error when history confirms the file import completed', async () => {
        fixture.componentInstance['requestedJob'] = job.id;
        TestBed.tick();
        const reviewed = { ...job, provider: 'plausible', manifest: { provider: 'plausible', rows_accepted: 1, datasets: [visitors], files: [], warnings: [] } };
        http.expectOne(base + '/importers').flush([{ key: 'plausible', name: 'Plausible', accepted_extensions: ['.csv'], capabilities: [] }]);
        http.expectOne(base + '/imports').flush({ imports: [reviewed] });
        const pending = fixture.componentInstance['startImport']();
        http.expectOne(base + '/imports/batch/start').flush(null, { status: 503, statusText: 'Unavailable' });
        await pending;
        http.expectOne(base + '/imports').flush({ imports: [reviewed] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.errors.generic);
        refreshHistory().flush({ imports: [{ ...reviewed, status: 'completed', rows_imported: 1 }] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.completed);
        expect(page.textContent).not.toContain(en.imports.errors.generic);
        http.expectNone(() => true);
    });

    it('reloads retained days for the same job, then clears the inline total on expiry or list failure', async () => {
        await reviewGa4();
        const complete = { ...job, status: 'completed', rows_imported: 7, manifest: { ...job.manifest, date_end: '2026-04-07T00:00:00Z', rows_accepted: 7 } };
        const endpoint = base + '/imports/batch/ga4-views';
        const days = Array.from({ length: 7 }, (_, i) => ({ date: `2026-04-0${i + 1}`, views: String(i + 1) }));
        const total = () => page.querySelector('app-ga4-history strong')?.textContent;
        refreshHistory().flush({ imports: [complete] });
        TestBed.tick();
        http.expectOne(endpoint).flush({ time_zone: snapshot.time_zone, total_views: '28', days });
        await fixture.whenStable();
        expect(total()).toBe('28');

        const partial = refreshHistory();
        expect(total()).toBeUndefined();
        partial.flush({ imports: [complete] });
        TestBed.tick();
        http.expectOne(endpoint).flush({ time_zone: snapshot.time_zone, total_views: '25', partial: true, days: days.slice(2) });
        await fixture.whenStable();
        expect(total()).toBe('25');
        expect(page.textContent).toContain(en.imports.ga4.partial);

        refreshHistory().flush({ imports: [complete] });
        TestBed.tick();
        http.expectOne(endpoint).flush(null, { status: 404, statusText: 'Missing' });
        await fixture.whenStable();
        expect(total()).toBeUndefined();
        expect(page.textContent).toContain(en.imports.ga4.empty);

        refreshHistory().flush(null, { status: 500, statusText: 'Error' });
        await fixture.whenStable();
        expect(page.querySelector('app-ga4-history')).toBeNull();
        expect(page.textContent).toContain(en.imports.errors.loadHistory);
    });

    it('validates before start, omits generic import metrics and cancels a pending history read on delete', async () => {
        await reviewGa4();
        expect(page.textContent).toContain(en.imports.ga4.title);
        expect(Array.from(page.querySelectorAll('app-ga4-history dl:last-of-type dd'), (el) => el.textContent)).toEqual(['1', '1']);
        expect(page.textContent).not.toContain(en.imports.metrics.rowsSkipped);
        expect(page.textContent).not.toContain(en.imports.events.title);
        expect(page.querySelector('[data-testid="import-datasets-table"]')).toBeNull();
        http.expectNone((request) => request.url.endsWith('/ga4-views'));

        const start = fixture.componentInstance['startImport']();
        const completed = { ...job, status: 'completed', rows_imported: 1 };
        http.expectOne({ method: 'POST', url: base + '/imports/batch/start' }).flush(completed);
        await start;
        http.expectOne(base + '/imports').flush({ imports: [completed] });
        TestBed.tick();
        const series = http.expectOne(base + '/imports/batch/ga4-views');
        const target = fixture.componentInstance['history']()[0];
        fixture.componentInstance['requestDelete'](target);
        http.expectNone((req) => req.method === 'DELETE');
        const removal = fixture.componentInstance['deleteImport'](target);
        TestBed.tick();
        expect(series.cancelled).toBe(true);
        http.expectOne({ method: 'DELETE', url: base + '/imports/batch' }).flush({ status: 'deleted' });
        await removal;
        http.expectOne(base + '/imports').flush({ imports: [] });
        await fixture.whenStable();
        expect(page.querySelector('app-ga4-history')).toBeNull();
        expect(page.textContent).toContain(en.imports.history.empty);
    });

    it('retries a failed status read without restarting, then cancels the poll on permission loss', async () => {
        await reviewGa4();
        vi.useFakeTimers({ toFake: ['setInterval', 'clearInterval'] });
        try {
            const start = fixture.componentInstance['startImport']();
            http.expectOne(base + '/imports/batch/start').flush({ ...job, status: 'queued' });
            await start;
            vi.advanceTimersByTime(1500);
            http.expectOne(base + '/imports/batch').flush(null, { status: 500, statusText: 'Error' });
            TestBed.tick();
            expect(page.textContent).toContain(en.imports.ga4.pollFailed);
            expect(page.textContent).not.toContain(en.imports.running);
            fixture.componentInstance['retryPoll']();
            vi.advanceTimersByTime(1500);
            const retry = http.expectOne({ method: 'GET', url: base + '/imports/batch' });
            permissions.permissions.set(null);
            TestBed.tick();
            expect(retry.cancelled).toBe(true);
            expect(page.textContent).toContain(en.imports.permission.title);
        } finally {
            vi.useRealTimers();
        }
    });

    it.each([
        { source: 'history row', selector: '[data-testid="ga4-open"]' },
        { source: 'conflict notice', selector: 'p-message button' }
    ])('returns focus to the $source when closing a GA4 series', async ({ selector }) => {
        fixture.componentRef.setInput('historyOnly', selector.includes('ga4-open'));
        TestBed.tick();
        http.expectOne(base + '/importers').flush([ga4]);
        http.expectOne(base + '/imports').flush({ imports: [{ ...job, status: 'completed', rows_imported: 1 }] });
        fixture.componentInstance['ga4Notice'].set({ key: 'imports.ga4.duplicate', id: job.id });
        await fixture.whenStable();
        const open = page.querySelector<HTMLButtonElement>(selector)!;
        open.click();
        TestBed.tick();
        http.expectOne(base + '/imports/batch/ga4-views').flush({ time_zone: snapshot.time_zone, total_views: '1', days: [{ date: snapshot.from, views: '1' }] });
        await fixture.whenStable();
        const close = document.querySelector<HTMLButtonElement>('[role="dialog"] .dialog-shell-footer button')!;
        close.focus();
        close.click();
        await expect.poll(() => document.activeElement).toBe(open);
    });

    it('reopens only completed GA4 imports and drops the open series when changing teams', async () => {
        fixture.componentRef.setInput('historyOnly', true);
        TestBed.tick();
        http.expectOne(base + '/importers').flush([ga4]);
        const complete = { ...job, status: 'completed', rows_imported: 1 };
        http.expectOne(base + '/imports').flush({
            imports: [complete, { ...complete, id: 'direct', manifest: { overlap: { policy: 'skip_native_day' } } }, { ...job, id: 'pending' }, { ...complete, id: 'other', provider: 'simpleanalytics' }, { ...complete, id: 'foreign', site_id: 'b' }]
        });
        await fixture.whenStable();
        const open = page.querySelectorAll<HTMLButtonElement>('app-table button[data-testid="ga4-open"]');
        expect(open).toHaveLength(1);
        expect(page.querySelector('[data-row-key="direct"]')?.textContent).not.toContain(en.imports.ga4.days);
        expect(open[0].textContent).toContain(en.imports.ga4.originalRange.replace('{{range}}', '2026-04-01 – 2026-04-01'));
        expect(page.querySelector('[data-row-key="pending"] td')?.textContent?.trim()).toBe(en.imports.ga4.title);
        expect(page.querySelector('[data-row-key="pending"]')?.textContent).toContain(`${en.imports.ga4.days} · 0`);
        expect(page.querySelector('[data-row-key="other"] td')?.textContent?.trim()).toBe('simpleanalytics');
        expect(page.querySelector('[data-row-key="pending"] a')?.getAttribute('href')).toBe('/import-export/import?job=pending');
        expect(page.querySelector('[data-row-key="other"] a')?.getAttribute('href')).toBe('/import-export/import?job=other');
        open[0].click();
        TestBed.tick();
        const read = http.expectOne(base + '/imports/batch/ga4-views');
        TestBed.inject(TeamService).activeTeamId.set('other');
        TestBed.tick();
        expect(read.cancelled).toBe(true);
        expect(document.querySelector('app-ga4-history')).toBeNull();
    });

    it.each([400, 409])('explains a rejected snapshot (%s) without echoing server details', async (status) => {
        await selectGa4();
        const { validate, pending } = await upload();
        validate.flush('untrusted details', { status, statusText: 'Rejected' });
        await pending;
        await fixture.whenStable();
        expect(page.textContent).toContain(status === 409 ? en.imports.ga4.retry : en.imports.ga4.rejected);
        expect(page.textContent).not.toContain('untrusted details');
        expect(page.textContent).not.toContain(en.imports.actions.startImport);
    });

    const conflictId = '00000000-0000-4000-8000-00000000000a';
    const conflict = { code: 'ga4_date_conflict', conflicting_import_id: conflictId, conflicting_date: '2026-04-01', message: 'internal details' };

    it('gives retry guidance for an upload offset conflict before validation', async () => {
        await selectGa4();
        const { chunk, pending } = await sendChunk();
        chunk.flush({ code: 'import_state_conflict', message: 'internal details' }, { status: 409, statusText: 'Conflict' });
        await pending;
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.retry);
        expect(page.textContent).not.toContain('internal details');
        expect(page.textContent).not.toContain('delete');
        http.expectNone((request) => request.url.endsWith('/validate'));
    });

    it.each([
        { ...conflict, code: 'unknown' },
        { ...conflict, conflicting_date: '2026-02-31' },
        { ...conflict, conflicting_import_id: 'untrusted' }
    ])('does not guess which import caused a malformed or unknown 409', async (body) => {
        await selectGa4();
        const { validate, pending } = await upload();
        validate.flush(body, { status: 409, statusText: 'Conflict' });
        await pending;
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.retry);
        expect(page.textContent).not.toContain(conflictId);
        expect(page.textContent).not.toContain('internal details');
    });

    it('identifies a completed duplicate even when its dates have expired', async () => {
        await selectGa4();
        const { validate, pending } = await upload();
        validate.flush({ code: 'import_duplicate_source', conflicting_import_id: conflictId, message: 'internal details' }, { status: 409, statusText: 'Conflict' });
        await pending;
        http.expectOne(base + '/imports').flush({ imports: [] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.duplicate.replace('{{id}}', conflictId));
        expect(page.textContent).not.toContain('internal details');
        http.expectNone((request) => request.method === 'DELETE');
    });

    it('identifies the first overlapping day and confirms the full original range for the selected generation only', async () => {
        await selectGa4();
        const { validate, pending } = await upload();
        validate.flush(conflict, { status: 409, statusText: 'Conflict' });
        await pending;
        const original = {
            ...job,
            id: conflictId,
            status: 'completed',
            rows_imported: 31,
            manifest: { ...job.manifest, date_start: '2026-03-02T00:00:00Z', rows_accepted: 31 }
        };
        const other = { ...original, id: '00000000-0000-4000-8000-00000000000b' };
        http.expectOne(base + '/imports').flush({ imports: [other, original] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.dateConflict.replace('{{id}}', conflictId).replace('{{date}}', conflict.conflicting_date));
        expect(page.textContent).not.toContain('internal details');
        fixture.componentRef.setInput('historyOnly', true);
        await fixture.whenStable();
        const remove = page.querySelector<HTMLButtonElement>(`button[aria-label="Delete GA4 import ${conflictId}"]`)!;
        const dialog = () => document.body.querySelector<HTMLElement>('[role="alertdialog"]')!;
        const action = (label: string) =>
            Array.from(dialog().querySelectorAll('button'))
                .find((button) => button.textContent?.trim() === label)!
                .click();

        remove.click();
        await fixture.whenStable();
        expect(dialog().textContent).toContain('2026-03-02 – 2026-04-01');
        expect(dialog().textContent).toContain(snapshot.time_zone);
        expect(dialog().textContent).toContain(conflictId);
        expect(dialog().textContent).not.toContain(other.id);
        expect(dialog().textContent).toContain(en.imports.ga4.deleteWarning);
        action(en.common.actions.cancel);
        await expect.poll(() => document.activeElement).toBe(remove);
        http.expectNone((request) => request.method === 'DELETE');

        remove.click();
        await fixture.whenStable();
        action(en.imports.actions.delete);
        http.expectOne({ method: 'DELETE', url: base + '/imports/' + conflictId }).flush({ status: 'deleted' });
        await Promise.resolve();
        http.expectOne(base + '/imports').flush({ imports: [other] });
        await fixture.whenStable();
        expect(page.textContent).not.toContain(conflictId);
        await expect.poll(() => document.activeElement).toBe(page.querySelector('#imports-history-title'));
    });

    it('blocks deletion when a completed job has no original end date to confirm', async () => {
        await selectGa4();
        refreshHistory().flush({ imports: [{ ...job, status: 'completed', manifest: { ...job.manifest, date_end: null } }] });
        const target = fixture.componentInstance['history']()[0];
        fixture.componentInstance['requestDelete'](target);
        await fixture.whenStable();
        expect(document.querySelector('[role="alertdialog"]')?.textContent).toContain(en.imports.ga4.retry);
        await fixture.componentInstance['deleteImport'](target);
        http.expectNone((request) => request.method === 'DELETE');
    });

    it('invalidates a pending deletion without moving focus to the next site’s history', async () => {
        await reviewGa4();
        const target = fixture.componentInstance['history']()[0];
        fixture.componentRef.setInput('historyOnly', true);
        await fixture.whenStable();
        const focus = vi.spyOn(page.querySelector<HTMLElement>('#imports-history-title')!, 'focus');
        page.querySelector<HTMLButtonElement>('button[aria-label="Delete GA4 import batch"]')!.click();
        await fixture.whenStable();
        expect(document.querySelector('[role="alertdialog"]')).not.toBeNull();
        sites.activeSite.set({ ...site, id: 'b' });
        TestBed.tick();
        http.expectOne('/api/sites/b/importers').flush([ga4]);
        http.expectOne('/api/sites/b/imports').flush({ imports: [] });
        await expect.poll(() => document.querySelector('[role="alertdialog"]')).toBeNull();
        expect(focus).not.toHaveBeenCalled();
        await fixture.componentInstance['deleteImport'](target);
        http.expectNone((request) => request.method === 'DELETE');
    });

    it('ignores a late validation response after moving to another site', async () => {
        await selectGa4();
        const { validate, pending } = await upload();
        sites.activeSite.set({ ...site, id: 'b' });
        TestBed.tick();
        validate.flush(job);
        await pending;
        http.expectOne('/api/sites/b/importers').flush([]);
        http.expectOne('/api/sites/b/imports').flush({ imports: [] });
        await fixture.whenStable();
        expect(page.textContent).not.toContain(en.imports.actions.startImport);
        expect(page.textContent).toContain(en.imports.providers.empty);
        http.expectNone((request) => request.url.startsWith(base));
    });
});
