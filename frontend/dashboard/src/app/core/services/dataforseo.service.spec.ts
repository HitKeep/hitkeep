import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { firstValueFrom } from 'rxjs';
import { DataForSEOService, DataForSEOStatus } from './dataforseo.service';

describe('DataForSEOService', () => {
    const base = '/api/user/teams/team%2Fa/integrations/dataforseo';
    const initial: DataForSEOStatus = { team_id: 'team/a', available: true, connected: false, revision: '00000000-0000-0000-0000-000000000001', last_checked_at: null };
    const checked = '2026-02-01T09:00:00Z';
    const saved = { ...initial, revision: '00000000-0000-0000-0000-000000000002', connected: true, last_checked_at: checked };
    const draft = { login: 'fixture', password: 'sample', unrelated: 'discard' };
    let http: HttpTestingController;
    let service: DataForSEOService;

    beforeEach(() => {
        TestBed.configureTestingModule({ providers: [provideHttpClient(), provideHttpClientTesting()] });
        http = TestBed.inject(HttpTestingController);
        service = TestBed.inject(DataForSEOService);
    });

    afterEach(() => http.verify());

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
