import { provideHttpClient, type HttpRequest } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { page, userEvent } from 'vitest/browser';
import en from '../../../../../public/i18n/en.json';
import { FilterValueCombobox } from './filter-value-combobox';

function setup() {
    TestBed.configureTestingModule({
        imports: [FilterValueCombobox, TranslocoTestingModule.forRoot({ langs: { en }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
        providers: [provideHttpClient(), provideHttpClientTesting()]
    });
    const fixture = TestBed.createComponent(FilterValueCombobox);
    fixture.componentRef.setInput('siteId', 'site-1');
    fixture.componentRef.setInput('window', { from: 'from', to: 'to' });
    fixture.componentRef.setInput('ariaLabel', 'Path');
    const change = vi.fn();
    fixture.componentInstance.registerOnChange(change);
    fixture.detectChanges();
    return { fixture, change, http: TestBed.inject(HttpTestingController), input: page.getByRole('combobox', { name: 'Path' }) };
}

const search = (query: string) => (req: HttpRequest<unknown>) =>
    req.url === '/api/sites/site-1/breakdown' && req.params.get('dimension') === 'page' && req.params.get('from') === 'from' && req.params.get('to') === 'to' && req.params.get('limit') === '20' && req.params.get('search') === query;

it('debounces typed patterns, cancels stale requests, and retains free-form input after an error', async () => {
    const { fixture, input, change, http } = setup();
    const field = fixture.nativeElement.querySelector('input') as HTMLInputElement;
    field.focus();
    for (const query of ['/b', '/be', '/ber']) {
        field.value = query;
        field.dispatchEvent(new Event('input', { bubbles: true }));
    }
    http.expectNone((req) => req.url.endsWith('/breakdown'));
    const stale = await vi.waitFor(() => http.expectOne(search('/ber')));
    await input.fill('/berlin/');
    await expect.poll(() => stale.cancelled).toBe(true);
    const latest = await vi.waitFor(() => http.expectOne(search('/berlin/')));
    latest.flush(null, { status: 503, statusText: 'Offline' });
    await userEvent.keyboard('{Tab}');
    expect(field.value).toBe('/berlin/');
    expect(change).toHaveBeenLastCalledWith('/berlin/');
    http.verify();
});

it('browses top values on dropdown, cancels when site changes, and selects a current-site path by keyboard', async () => {
    const { fixture, change, http } = setup();
    const dropdown = page.getByRole('button', { name: en.common.filters.showSuggestions });
    await dropdown.click();
    const stale = await vi.waitFor(() => http.expectOne(search('')));
    fixture.componentRef.setInput('siteId', 'site-2');
    fixture.componentRef.setInput('window', { from: 'new-from', to: 'new-to' });
    fixture.detectChanges();
    await expect.poll(() => stale.cancelled).toBe(true);
    await dropdown.click();
    const current = await vi.waitFor(() => http.expectOne((req) => req.url === '/api/sites/site-2/breakdown' && req.params.get('from') === 'new-from' && req.params.get('to') === 'new-to'));
    current.flush({ total: 1, items: [{ name: '/current' }] });
    await expect.element(page.getByRole('option', { name: '/current' })).toBeVisible();
    await userEvent.keyboard('{ArrowDown}{Enter}');
    expect(change).toHaveBeenLastCalledWith('/current');
    http.verify();
});

it('cancels a pending lookup when keyboard focus leaves the input', async () => {
    const { input, http } = setup();
    await input.fill('/pending');
    const pending = await vi.waitFor(() => http.expectOne(search('/pending')));
    await userEvent.keyboard('{Tab}');
    await expect.poll(() => pending.cancelled).toBe(true);
    http.verify();
});
