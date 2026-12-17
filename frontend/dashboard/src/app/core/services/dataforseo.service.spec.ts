import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { firstValueFrom } from 'rxjs';
import { DataForSEOMarket, DataForSEOService, DataForSEOStatus } from './dataforseo.service';

describe('DataForSEOService', () => {
    const base = '/api/user/teams/team%2Fa/integrations/dataforseo';
    const initial: DataForSEOStatus = { team_id: 'team/a', available: true, connected: false, revision: '00000000-0000-0000-0000-000000000001', last_checked_at: null };
    const checked = '2026-02-01T09:00:00Z';
    const saved = { ...initial, revision: '00000000-0000-0000-0000-000000000002', connected: true, last_checked_at: checked };
    const draft = { login: 'fixture', password: 'sample', unrelated: 'discard' };
    const market: DataForSEOMarket = { location_code: 2276, location_name: 'Germany', language_code: 'de', platforms: ['chat_gpt', 'google'] };
    const catalog = { team_id: saved.team_id, revision: saved.revision, markets: [market] };
    let http: HttpTestingController;
    let service: DataForSEOService;

    beforeEach(() => {
        TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
        http = TestBed.inject(HttpTestingController);
        service = TestBed.inject(DataForSEOService);
    });

    afterEach(() => http.verify());

    it('requests markets with only the saved revision and keeps each pair separate', async () => {
        const connection = { ...saved, ...draft };
        const read = firstValueFrom(service.loadMarkets(connection));
        const post = http.expectOne({ method: 'POST', url: `${base}/markets` });
        expect(post.request.body).toEqual({ revision: saved.revision });
        expect(post.request.detectContentTypeHeader()).toBe('application/json');
        expect(post.request.cache).toBe('no-store');
        expect(post.request.redirect).toBe('error');
        const other = { ...market, language_code: 'en', platforms: ['google'] };
        post.flush({ ...catalog, markets: [{ ...market, ...draft }, other] });
        expect(await read).toEqual([market, other]);
    });

    it.each([
        { team_id: 'another' },
        { revision: initial.revision },
        { markets: [] },
        { markets: [market, { ...market, platforms: ['google'] }] },
        { markets: [{ ...market, location_code: '2276' }] },
        { markets: [{ ...market, location_name: 'x'.repeat(81) }] },
        { markets: [{ ...market, language_code: 'zh_TW' }] },
        { markets: [{ ...market, platforms: [] }] },
        { markets: [{ ...market, platforms: ['other'] }] },
        { markets: [{ ...market, platforms: ['google', 'google'] }] }
    ])('rejects mismatched or malformed market catalogs %o', async (change) => {
        const read = firstValueFrom(service.loadMarkets(saved));
        http.expectOne(`${base}/markets`).flush({ ...catalog, ...change });
        await expect(read).rejects.toThrow('Invalid DataForSEO market');
    });

    describe('paid citations', () => {
        const site = { id: 'site', domain: 'example.test' };
        const choice = { market, platform: 'google' } as const;
        const target = { revision: saved.revision, site_id: site.id, domain: site.domain, location_code: 2276, language_code: 'de', platform: 'google' };
        const result = { no_data: false, mentions: 0, ai_search_volume: 0, cost_usd: 0.101 };

        it('sends only the confirmed selection and returns only validated totals', async () => {
            const read = firstValueFrom(service.checkCitations({ ...saved, ...draft }, site, choice));
            const post = http.expectOne({ method: 'POST', url: `${base}/citations` });
            expect(post.request.body).toEqual({ ...target, confirm_paid: true, request_id: expect.stringMatching(/^[\da-f]{8}-[\da-f]{4}-4[\da-f]{3}-[89ab][\da-f]{3}-[\da-f]{12}$/i) });
            expect(post.request.cache).toBe('no-store');
            expect(post.request.redirect).toBe('error');
            post.flush({ team_id: saved.team_id, ...target, ...result, ...draft });
            expect(await read).toEqual(result);
        });

        it.each([
            { team_id: 'other' },
            { revision: initial.revision },
            { site_id: 'another' },
            { domain: 'another.test' },
            { location_code: 1234 },
            { language_code: 'en' },
            { platform: 'chat_gpt' },
            { no_data: true },
            { no_data: undefined },
            { mentions: null },
            { ai_search_volume: null },
            { mentions: -1 },
            { mentions: '0' },
            { ai_search_volume: 1.1 },
            { ai_search_volume: -1 },
            { cost_usd: null },
            { cost_usd: -0.101 }
        ])('rejects mismatched or malformed citations %o without another request', async (change) => {
            const read = firstValueFrom(service.checkCitations(saved, site, choice));
            http.expectOne(`${base}/citations`).flush({ team_id: saved.team_id, ...target, ...result, ...change });
            await expect(read).rejects.toThrow('Invalid DataForSEO citations');
        });

        it('reads saved site citation snapshots with bounded 89-day RFC3339 params', async () => {
            const read = firstValueFrom(service.listCitations('site/1', 20));
            const get = http.expectOne((req) => req.method === 'GET' && req.url === '/api/sites/site%2F1/dataforseo/citations');
            expect(get.request.cache).toBe('no-store');
            expect(get.request.params.get('limit')).toBe('20');
            const from = Date.parse(get.request.params.get('from') ?? '');
            const to = Date.parse(get.request.params.get('to') ?? '');
            expect(to - from).toBe(89 * 24 * 60 * 60 * 1000);
            const snapshot = { captured_at: checked, platform: 'google' as const, location_code: 2276, language_code: 'de', no_data: false, mentions: 12, ai_search_volume: 340 };
            get.flush({ snapshots: [{ ...snapshot, extra: 'drop' }], truncated: false });
            expect(await read).toEqual({ snapshots: [snapshot], truncated: false });
        });
    });

    it('keeps credentials only in test and save JSON and uses the returned revision for disconnect', async () => {
        const read = firstValueFrom(service.getStatus(initial.team_id));
        const get = http.expectOne({ method: 'GET', url: `${base}/status` });
        expect(get.request.cache).toBe('no-store');
        get.flush({ ...initial, ...draft });
        expect(await read).toEqual(initial);

        const test = firstValueFrom(service.test(initial, draft));
        const post = http.expectOne({ method: 'POST', url: `${base}/test` });
        expect(post.request.body).toEqual({ login: draft.login, password: draft.password, revision: initial.revision });
        expect(post.request.detectContentTypeHeader()).toBe('application/json');
        expect(post.request.redirect).toBe('error');
        post.flush({ team_id: initial.team_id, revision: initial.revision, checked_at: checked });
        expect(await test).toBe(checked);

        const save = firstValueFrom(service.save(initial, draft));
        const put = http.expectOne({ method: 'PUT', url: base });
        expect(put.request.body).toEqual(post.request.body);
        expect(put.request.redirect).toBe('error');
        put.flush({ ...saved, ...draft });
        const status = await save;
        expect(status).toEqual(saved);

        const disconnect = firstValueFrom(service.disconnect(status));
        const remove = http.expectOne({ method: 'DELETE', url: `${base}?revision=${saved.revision}` });
        expect(remove.request.body).toBeNull();
        remove.flush(initial);
        expect(await disconnect).toEqual(initial);
    });

    it.each([{ team_id: 'other' }, { revision: '' }, { available: 'true' }, { connected: true }, { connected: true, last_checked_at: '2026' }, { last_checked_at: 'malformed' }])('rejects inconsistent status %o', async (change) => {
        const read = firstValueFrom(service.getStatus(initial.team_id));
        http.expectOne(`${base}/status`).flush({ ...initial, ...change });
        await expect(read).rejects.toThrow('Invalid DataForSEO status');
    });

    it('cannot accept test results for another revision or saves for a different team', async () => {
        const test = firstValueFrom(service.test(initial, draft));
        http.expectOne(`${base}/test`).flush({ team_id: initial.team_id, revision: saved.revision, checked_at: checked });
        await expect(test).rejects.toThrow('Invalid DataForSEO test response');

        const save = firstValueFrom(service.save(initial, draft));
        http.expectOne(base).flush({ ...saved, team_id: 'other' });
        await expect(save).rejects.toThrow('Invalid DataForSEO status');
    });
});
