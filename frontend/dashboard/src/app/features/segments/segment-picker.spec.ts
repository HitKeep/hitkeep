import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { SegmentPicker } from './segment-picker';

function setup(editable = false) {
    TestBed.configureTestingModule({
        imports: [SegmentPicker, TranslocoTestingModule.forRoot({ langs: { en: {} }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
        providers: [provideHttpClient(), provideHttpClientTesting()]
    });
    const fixture = TestBed.createComponent(SegmentPicker);
    fixture.componentRef.setInput('site', 'one');
    fixture.componentRef.setInput('ruleLabel', (rule: { value: string }) => rule.value);
    fixture.componentRef.setInput('editable', editable);
    fixture.componentRef.setInput('rules', [{ type: 'path', value: '/new' }]);
    fixture.detectChanges();
    return { fixture, picker: fixture.componentInstance, http: TestBed.inject(HttpTestingController) };
}

const url = '/api/sites/one/segments';
const saved = { id: 'a', name: 'City', filters: [{ type: 'path' as const, value: '/old' }], revision: 1 };

it('retrieves the latest definition when a viewer applies a search result', () => {
    const { picker, http } = setup();
    const apply = vi.fn();
    picker.applied.subscribe(apply);
    http.expectNone(url);
    picker['open']();
    http.expectOne(url).flush([saved]);
    picker['search'].set('CITY');
    expect(picker['matches']()).toEqual([saved]);
    picker['apply'](saved);
    expect(apply).not.toHaveBeenCalled();
    const rules = [{ type: 'city', value: 'Berlin' }];
    http.expectOne(url + '/a').flush({ ...saved, filters: rules, revision: 2 });
    expect(apply).toHaveBeenCalledWith(rules);
    expect(picker['visible']()).toBe(false);
});

it('retains a failed rename draft and the original revision until explicit reload', () => {
    const { picker, http } = setup(true);
    picker['open']();
    http.expectOne(url).flush([saved]);
    picker['edit']('rename', saved);
    picker['draft'].set('Towns');
    picker['submit']();
    const put = http.expectOne(url + '/a');
    expect(put.request.body).toEqual({ name: 'Towns', filters: saved.filters, revision: 1 });
    put.flush({ error: 'stale' }, { status: 409, statusText: 'Conflict' });
    expect(picker['error']()).toBe('stale');
    expect(picker['draft']()).toBe('Towns');
    expect(picker['visible']()).toBe(true);
    picker['retry']();
    http.expectOne(url + '/a').flush(null, { status: 503, statusText: 'Unavailable' });
    expect(picker['canSubmit']()).toBe(false);
    picker['submit']();
    http.expectNone((r) => r.method === 'PUT');
    picker['retry']();
    http.expectOne(url + '/a').flush({ ...saved, name: 'Changed', revision: 2 });
    http.expectNone((r) => r.method === 'PUT');
    picker['submit']();
    const retry = http.expectOne(url + '/a');
    expect(retry.request.body).toEqual({ name: 'Towns', filters: saved.filters, revision: 2 });
    retry.flush({ ...saved, name: 'Towns', revision: 3 });
    http.expectOne(url).flush([]);
});

it('cancels private catalog reads when the site picker is destroyed', () => {
    const { picker, http, fixture } = setup();
    picker['open']();
    const req = http.expectOne(url);
    fixture.destroy();
    expect(req.cancelled).toBe(true);
});
