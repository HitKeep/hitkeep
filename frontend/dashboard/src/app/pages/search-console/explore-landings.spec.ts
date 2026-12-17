import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting, TestRequest } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { NgModel } from '@angular/forms';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { vi } from 'vitest';
import { LandingReport, LandingSelection } from '@services/search-console-explore.service';
import en from '../../../../public/i18n/en.json';
import de from '../../../../public/i18n/de.json';
import { ExploreLandings } from './explore-landings';

describe('Explore landing outcomes', () => {
    const selection: LandingSelection = {
        site: 'site',
        from: '2026-11-01',
        to: '2026-11-01',
        page: 'https://www.example.test/docs',
        mapping_revision: '17e7b518-603b-44bb-a5ae-b63bdd5cf31b'
    };
    const result: LandingReport = {
        mapping_revision: selection.mapping_revision,
        data_source: 'hitkeep',
        goal_id: null,
        current: { from: selection.from, to: selection.to, sessions: 4, one_page_sessions: 2, one_page_rate: 0.5, goal_sessions: null },
        previous: { from: '2026-10-31', to: '2026-10-31', sessions: 2, one_page_sessions: 0, one_page_rate: 0, goal_sessions: null }
    };
    const goal = { id: '771fef27-0096-475e-9eae-610bdfcac4e5', name: 'Trial started', site_id: 'site' };
    const other = { id: '881fef27-0096-475e-9eae-610bdfcac4e5', name: 'Another site', site_id: 'other' };
    const labels = en.searchConsole.landings;
    const reportPath = '/api/sites/site/search-console/landings';
    const goalsPath = '/api/sites/site/goals';
    const invalidated = vi.fn();
    let fixture: ComponentFixture<ExploreLandings>;
    let el: HTMLElement;
    let http: HttpTestingController;
    let goals: TestRequest;
    let initial: TestRequest;

    function request() {
        return http.expectOne((req) => req.method === 'GET' && req.url === reportPath);
    }

    function choose(id: string) {
        fixture.debugElement.query(By.directive(NgModel)).injector.get(NgModel).viewToModelUpdate(id);
        TestBed.tick();
    }

    function fail(read: TestRequest, status: number) {
        read.flush('private provider diagnostics', { status, statusText: 'Error' });
        TestBed.tick();
        expect(el.textContent).not.toContain('private provider diagnostics');
    }

    beforeEach(() => {
        invalidated.mockReset();
        TestBed.configureTestingModule({
            imports: [ExploreLandings, TranslocoTestingModule.forRoot({ langs: { en, de }, preloadLangs: true, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true } })],
            providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])]
        });
        http = TestBed.inject(HttpTestingController);
        fixture = TestBed.createComponent(ExploreLandings);
        fixture.componentRef.setInput('selection', selection);
        fixture.componentInstance.invalidated.subscribe(invalidated);
        el = fixture.nativeElement;
        TestBed.tick();
        initial = request();
        expect(initial.request.params.has('goal_id')).toBe(false);
        goals = http.expectOne({ method: 'GET', url: goalsPath });
        for (const req of http.match((r) => r.method === 'GET' && r.url.endsWith('/dataforseo/prompts'))) {
            req.flush({ prompts: [] });
        }
    });

    afterEach(() => http.verify());

    it('shows both native periods, including zero rates, with no implicit goal or Google attribution', async () => {
        goals.flush([goal]);
        initial.flush(result);
        await fixture.whenStable();
        expect(el.textContent).toContain(labels.sources);
        expect(el.textContent).toContain(labels.timing);
        expect(el.textContent).toContain('example.test/docs');
        expect(el.textContent).toContain('Nov 1, 2026');
        expect(el.textContent).toContain('Oct 31, 2026');
        expect(Array.from(el.querySelectorAll('dd'), (cell) => cell.textContent?.trim())).toEqual(['4', '2', '50%', '2', '0', '0%']);
        expect(el.textContent).not.toContain(en.goals.kpis.convertingSessions);
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(el.textContent).toContain(de.searchConsole.landings.sources);
        expect(el.textContent).toContain('01.11.2026');
    });

    it('distinguishes a tracked zero from absent evidence and makes no preceding-period estimate', () => {
        goals.flush([]);
        initial.flush({ ...result, current: { ...result.current, sessions: 0, one_page_sessions: 0, one_page_rate: null }, previous: null });
        TestBed.tick();
        expect(Array.from(el.querySelectorAll('dd'), (cell) => cell.textContent?.trim())).toEqual(['0', '0', en.comparison.unavailable]);
        expect(el.textContent).toContain(labels.noPrevious);
        expect(el.textContent).toContain(en.goals.manager.empty);
        expect(el.textContent).not.toContain(en.comparison.previousPeriod);
    });

    it('cancels obsolete reads and counts only a chosen goal from this site', () => {
        goals.flush([goal, other]);
        TestBed.tick();
        choose(other.id);
        expect(initial.cancelled).toBe(false);
        choose(goal.id);
        expect(initial.cancelled).toBe(true);
        const selected = request();
        expect(selected.request.params.get('goal_id')).toBe(goal.id);
        selected.flush({ ...result, goal_id: goal.id, current: { ...result.current, goal_sessions: 1 }, previous: null });
        TestBed.tick();
        expect(el.textContent).toContain(labels.goalRule);
        expect(el.querySelector('dd:last-child')?.textContent?.trim()).toBe('1');
        choose('');
        expect(el.querySelector('dd')).toBeNull();
        const cleared = request();
        expect(cleared.request.params.has('goal_id')).toBe(false);
        fixture.destroy();
        expect(cleared.cancelled).toBe(true);
    });

    it('clears a removed goal and waits for an explicit retry before reading without it', () => {
        goals.flush([goal]);
        initial.flush(result);
        TestBed.tick();
        choose(goal.id);
        fail(request(), 404);
        expect(el.textContent).toContain(en.goals.notices.unavailable);
        expect(el.querySelector('dd')).toBeNull();
        http.expectNone((req) => req.url === reportPath);
        el.querySelector('button')!.click();
        const retry = request();
        expect(retry.request.params.has('goal_id')).toBe(false);
        retry.flush(result);
    });

    it('keeps the native report when the goal list fails transiently and retries only that list', () => {
        initial.flush(result);
        fail(goals, 503);
        expect(el.textContent).toContain(en.goals.states.errorTitle);
        expect(el.textContent).toContain('50%');
        el.querySelector('button')!.click();
        http.expectOne({ method: 'GET', url: goalsPath }).flush([goal]);
    });

    it.each([400, 422, 429, 500, 503])('keeps HTTP %i local, hides metrics and never automatically retries', (status) => {
        goals.flush([goal]);
        fail(initial, status);
        const message = status === 400 ? labels.invalid : status === 422 ? labels.insufficient : status === 429 ? labels.limited : labels.failed;
        expect(el.textContent).toContain(message);
        expect(el.querySelector('dd')).toBeNull();
        if (status === 400 || status === 422) expect(el.querySelector('p-select, button')).toBeNull();
        expect(invalidated).not.toHaveBeenCalled();
    });

    it('never paints a stale goal response under a new selection', () => {
        goals.flush([goal]);
        initial.flush(result);
        TestBed.tick();
        choose(goal.id);
        request().flush(result);
        TestBed.tick();
        expect(el.textContent).toContain(labels.failed);
        expect(el.querySelector('dd')).toBeNull();
    });

    it('does not interpret a missing response body as an empty goal list or zero sessions', () => {
        goals.flush(null);
        initial.flush(null);
        TestBed.tick();
        expect(el.textContent).toContain(en.goals.states.errorTitle);
        expect(el.textContent).toContain(labels.failed);
        expect(el.querySelector('dd')).toBeNull();
    });

    it.each([401, 403, 412])('invalidates the selection and cancels pending goals on HTTP %i', (status) => {
        fail(initial, status);
        expect(invalidated).toHaveBeenCalledWith(status === 412 ? 'changed' : 'denied');
        expect(goals.cancelled).toBe(true);
    });

    it('discards already displayed metrics on goal-list access loss', () => {
        initial.flush(result);
        TestBed.tick();
        expect(el.textContent).toContain('50%');
        fail(goals, 403);
        expect(invalidated).toHaveBeenCalledWith('denied');
        expect(el.querySelector('dd')).toBeNull();
    });

    it('rejects a response for another mapping', () => {
        initial.flush({ ...result, mapping_revision: 'changed' });
        TestBed.tick();
        expect(invalidated).toHaveBeenCalledWith('changed');
        expect(el.querySelector('dd')).toBeNull();
        expect(goals.cancelled).toBe(true);
    });
});
