import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { MetricCardDetailsDialog } from './metric-card-details-dialog';

describe('MetricCardDetailsDialog', () => {
    beforeEach(() => {
        localStorage.clear();
        TestBed.configureTestingModule({
            imports: [MetricCardDetailsDialog, TranslocoTestingModule.forRoot({ langs: { en: {} }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
            providers: [provideHttpClient(), provideHttpClientTesting(), provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US' } })]
        });
    });

    it('exports the same share of all pageviews or sessions that the table displays', () => {
        const fixture = TestBed.createComponent(MetricCardDetailsDialog);
        fixture.componentRef.setInput('request', { siteId: 's', from: 'from', to: 'to' });
        const share = () => fixture.componentInstance['columns']().find((column) => column.field === 'share');
        const row = { name: '/home', pageviews: 5, visitors: 3 };

        fixture.componentRef.setInput('card', { id: 'pages', dimension: 'page', title: 'Pages', breakdownTotal: 40, data: [] });
        expect(share()?.exportValue?.(row)).toBe('12.5');
        fixture.componentRef.setInput('card', { id: 'landing', dimension: 'landing', title: 'Landing pages', breakdownTotal: 8, data: [] });
        expect(share()?.exportValue?.(row)).toBe('37.5');
        fixture.componentRef.setInput('card', { id: 'pages', dimension: 'page', title: 'Pages', breakdownTotal: 0, data: [] });
        expect(share()).toBeUndefined();
    });

    it('uses the shared dialog shell and table, keeps rows visible while searching, and returns to page one', async () => {
        const fixture = TestBed.createComponent(MetricCardDetailsDialog);
        const removeDevice = vi.fn();
        fixture.componentRef.setInput('request', { siteId: 's', from: 'from', to: 'to', filters: [{ type: 'device', value: 'Mobile' }], goalIds: ['g'] });
        fixture.componentRef.setInput('card', { id: 'landing', dimension: 'landing', title: 'Landing pages', activeValue: '/home', linkMode: 'path', siteDomain: 'example.test', data: [] });
        fixture.componentRef.setInput('filterChips', [{ key: 'device:Mobile', label: 'Device: Mobile', remove: removeDevice }]);
        const http = TestBed.inject(HttpTestingController);
        const selected = vi.fn();
        fixture.componentInstance.selected.subscribe(selected);
        fixture.detectChanges();

        const next = () => http.expectOne((req) => req.url === '/api/sites/s/breakdown' && req.params.get('dimension') === 'landing' && req.params.get('filter') === 'device:Mobile' && req.params.get('goal_id') === 'g');
        expect(document.querySelector('.dialog-shell-body')).not.toBeNull();
        expect(document.querySelector('.p-dialog .app-table__chips')?.textContent).toContain('Device: Mobile');
        const initial = next();
        expect(initial.request.params.get('sort')).toBe('visitors');
        expect(initial.request.params.get('order')).toBe('desc');
        initial.flush({ items: [{ name: '/home', visitors: 3, pageviews: 3 }], total: 51 });
        await fixture.whenStable();
        fixture.detectChanges();

        expect(document.querySelector('.p-dialog tbody tr.app-table__row--selected')).not.toBeNull();

        document.querySelector<HTMLButtonElement>('.p-dialog .p-paginator-next')!.click();
        fixture.detectChanges();
        const second = next();
        expect(second.request.params.get('offset')).toBe('50');
        const row = () => document.querySelector<HTMLTableRowElement>('.p-dialog tbody tr.app-table__row')!;
        expect(row().textContent).toContain('/home');
        expect(row().hasAttribute('tabindex')).toBe(false);
        expect(row().querySelector('a[href]')).toBeNull();
        row().dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
        row().click();
        expect(selected).not.toHaveBeenCalled();
        second.flush({ items: [{ name: '/last', visitors: 1, pageviews: 1 }], total: 51 });
        await fixture.whenStable();
        fixture.detectChanges();

        document.querySelector<HTMLTableCellElement>('.p-dialog th[data-field="name"]')!.click();
        fixture.detectChanges();
        const sorted = next();
        expect(sorted.request.params.get('offset')).toBe('0');
        expect(sorted.request.params.get('sort')).toBe('name');
        expect(sorted.request.params.get('order')).toBe('asc');
        sorted.flush({ items: [{ name: '/alpha', visitors: 2, pageviews: 2 }], total: 51 });
        await fixture.whenStable();
        fixture.detectChanges();

        const input = document.querySelector<HTMLInputElement>('.p-dialog [data-testid="table-search"]')!;
        input.value = 'home';
        input.dispatchEvent(new Event('input'));
        await vi.waitFor(() => {
            const search = next();
            expect(search.request.params.get('offset')).toBe('0');
            expect(search.request.params.get('search')).toBe('home');
            // Existing row stays mounted while the search query is in flight.
            expect(document.querySelector('.p-dialog tbody')?.textContent).toContain('/alpha');
            search.flush({ items: [{ name: '/home', pageviews: 3, visitors: 3 }], total: 1 });
        });
        await fixture.whenStable();
        fixture.detectChanges();

        document.querySelector<HTMLButtonElement>('.p-dialog .app-table__chips button[aria-label="common.removeFilterAria"]')!.click();
        expect(removeDevice).toHaveBeenCalledOnce();

        expect(row().tabIndex).toBe(0);
        expect(row().querySelector('a')?.getAttribute('href')).toBe('https://example.test/home');
        row().dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
        expect(selected).toHaveBeenCalledOnce();
        expect(selected).toHaveBeenCalledWith({ name: '/home', value: 3 });
        http.verify();
    });
});
