import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { SearchConsoleExploreService } from './search-console-explore.service';

describe('SearchConsoleExploreService', () => {
    const range = { from: '2026-06-01', to: '2026-06-07' };
    const report = '/api/sites/site/search-console/performance';
    const sync = '/api/sites/site/integrations/google-search-console/sync-v2';
    let http: HttpTestingController;
    let service: SearchConsoleExploreService;

    beforeEach(() => {
        TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
        http = TestBed.inject(HttpTestingController);
        service = TestBed.inject(SearchConsoleExploreService);
    });

    afterEach(() => http.verify());

    it('transports exact UTF-8 queries only in the unpadded header and keeps page URL characters intact', () => {
        const page = 'https://example.test/docs;lang=de?a=1&b=2+#section';
        service.performance('site', 'overall', range, { query: '  café 🌍?#& ', page, country: 'DEU', device: 'MOBILE' }, { table: 'pages', limit: 50, offset: 100, sort: 'average_position', direction: 'asc' }).subscribe();
        const req = http.expectOne((request) => request.url === report);
        expect(req.request.method).toBe('GET');
        expect(req.request.headers.get('X-HitKeep-Search-Query')).toBe('ICBjYWbDqSDwn4yNPyMmIA');
        expect(req.request.headers.get('X-HitKeep-Search-Page')).toBe(btoa(page).replaceAll('+', '-').replaceAll('/', '_').replace(/=+$/, ''));
        expect(req.request.urlWithParams).not.toContain('example.test');
        expect(Object.fromEntries(new URL(req.request.urlWithParams, 'https://example.test').searchParams)).toEqual({
            ...range,
            scope: 'overall',
            country: 'DEU',
            device: 'MOBILE',
            table: 'pages',
            limit: '50',
            offset: '100',
            sort: 'average_position',
            direction: 'asc'
        });
        req.flush({});
    });

    it('sends AI country and device filters together without a query header or page', () => {
        service.performance('site', 'generativeAi', range, { country: 'USA', device: 'MOBILE' }, { table: 'countries', sort: 'ctr', direction: 'asc', limit: 50, offset: 0 }).subscribe();
        const req = http.expectOne((request) => request.url === report);
        expect(req.request.method).toBe('GET');
        expect(req.request.headers.has('X-HitKeep-Search-Query')).toBe(false);
        expect(req.request.headers.has('X-HitKeep-Search-Page')).toBe(false);
        expect(Object.fromEntries(new URL(req.request.urlWithParams, 'https://example.test').searchParams)).toEqual({
            ...range,
            scope: 'generativeAi',
            country: 'USA',
            device: 'MOBILE',
            table: 'countries',
            sort: 'ctr',
            direction: 'asc',
            limit: '50',
            offset: '0'
        });
        req.flush({});
    });

    it('omits table options and the header for an unfiltered overview', () => {
        service.performance('site', 'generativeAi', range, {}).subscribe();
        const req = http.expectOne(report + '?scope=generativeAi&from=2026-06-01&to=2026-06-07');
        expect(req.request.headers.has('X-HitKeep-Search-Query')).toBe(false);
        expect(req.request.headers.has('X-HitKeep-Search-Page')).toBe(false);
        req.flush({});
    });

    it('requests site-wide context with only the date range and mapping revision', () => {
        const mapping_revision = '17e7b518-603b-44bb-a5ae-b63bdd5cf31b';
        const selection = { ...range, mapping_revision, query: 'private', page: 'https://example.test/', device: 'MOBILE', country: 'USA', scope: 'generativeAi' };
        service.context('site/id', selection).subscribe();
        const req = http.expectOne((request) => request.url === '/api/sites/site%2Fid/search-console/context');
        expect(req.request.method).toBe('GET');
        expect(req.request.transferCache).toBe(false);
        expect(req.request.headers.keys()).toEqual([]);
        expect(Object.fromEntries(new URL(req.request.urlWithParams, 'https://example.test').searchParams)).toEqual({ ...range, mapping_revision });
        req.flush({ ...range, mapping_revision, series: [] });
    });

    it('sends only the exact page header and native landing parameters, with no implicit goal', () => {
        const mapping_revision = '17e7b518-603b-44bb-a5ae-b63bdd5cf31b';
        const selection = { ...range, site: 'site', mapping_revision, page: 'https://example.test/café?a=1&b=2#top', query: 'private', country: 'USA', device: 'MOBILE', scope: 'generativeAi' };
        for (const goalId of [null, '771fef27-0096-475e-9eae-610bdfcac4e5']) {
            service.landings(selection, goalId).subscribe();
            const req = http.expectOne((request) => request.url === '/api/sites/site/search-console/landings');
            expect(req.request.method).toBe('GET');
            expect(req.request.headers.get('X-HitKeep-Search-Page')).toBe('aHR0cHM6Ly9leGFtcGxlLnRlc3QvY2Fmw6k_YT0xJmI9MiN0b3A');
            expect(req.request.headers.has('X-HitKeep-Search-Query')).toBe(false);
            expect(Object.fromEntries(new URL(req.request.urlWithParams, 'https://example.test').searchParams)).toEqual({ ...range, mapping_revision, ...(goalId ? { goal_id: goalId } : {}) });
            req.flush({});
        }
    });

    it('distinguishes status, explicit start and generation-only continuation', () => {
        service.status('site', 'overall').subscribe();
        const status = http.expectOne(sync + '?scope=overall');
        expect(status.request.method).toBe('GET');
        status.flush({});
        const identity = { scope: 'overall' as const, mapping_revision: 'revision' };
        for (const body of [
            { ...identity, start_date: range.from, end_date: range.to },
            { ...identity, generation: 'run' }
        ]) {
            service.refresh('site', body).subscribe();
            const req = http.expectOne(sync);
            expect(req.request.method).toBe('POST');
            expect(req.request.body).toEqual(body);
            req.flush({});
        }
    });
});
