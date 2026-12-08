import { previousPeriod } from '@core/analytics/comparison-period';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { NgModel } from '@angular/forms';
import { provideRouter } from '@angular/router';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { CopyControl } from '@components/copy-control/copy-control';
import { SiteService } from '@features/sites/services/site.service';
import { configuredSetupState } from '@testing/setup-state';
import { BrokenLinksPage } from './broken-links';

describe('BrokenLinksPage', () => {
    beforeEach(() =>
        TestBed.configureTestingModule({
            imports: [BrokenLinksPage, TranslocoTestingModule.forRoot({ langs: { en: {} }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
            providers: [
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US' } }),
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([]),
                { provide: SiteService, useValue: { activeSite: signal({ id: 'site-a' }) } }
            ]
        })
    );
    afterEach(() => TestBed.inject(HttpTestingController).verify());
    const create = () => {
        const fixture = TestBed.createComponent(BrokenLinksPage);
        TestBed.tick();
        const http = TestBed.inject(HttpTestingController);
        const report = () => http.expectOne((req) => req.url === '/api/sites/site-a/broken-links');
        return { fixture, http, report };
    };
    it.each([true, false])('uses retained history to select the empty state (%s)', async (measured) => {
        const { fixture, http, report } = create();
        report().flush({ total: 0, items: [] });
        await Promise.resolve();
        TestBed.tick();
        http.expectOne('/api/sites/site-a/setup-state').flush(configuredSetupState({ has_error_hits: measured }));
        await Promise.resolve();
        TestBed.tick();
        expect(Boolean(fixture.nativeElement.querySelector('app-setup-callout'))).toBe(!measured);
        expect(fixture.nativeElement.textContent.includes('brokenLinks.empty.title')).toBe(measured);
        expect(fixture.nativeElement.textContent).not.toContain('table.clearFilters');
    });
    it('shows a reversible empty source filter after the first reported hit', async () => {
        const { fixture, http, report } = create();
        report().flush({ total: 0, items: [] });
        await Promise.resolve();
        TestBed.tick();
        http.expectOne('/api/sites/site-a/setup-state').flush(configuredSetupState({ has_error_hits: false }));
        await Promise.resolve();
        TestBed.tick();
        expect(fixture.nativeElement.querySelector('app-setup-callout')).toBeTruthy();

        fixture.debugElement.query(By.directive(ReportRangeToolbar)).componentInstance.refresh.emit();
        TestBed.tick();
        report().flush({ total: 1, items: [{ path: '/lost', status_code: 404, hits: 1, visitors: 1, percent: null, last_seen: '2026-08-01', sources: [] }] });
        await Promise.resolve();
        TestBed.tick();
        fixture.debugElement.query(By.css('p-select[inputId="broken-link-kind"]')).injector.get(NgModel).viewToModelUpdate('unknown');
        TestBed.tick();
        report().flush({ total: 0, items: [] });
        fixture.debugElement.query(By.css('p-select[inputId="broken-link-status"]')).injector.get(NgModel).viewToModelUpdate('5xx');
        TestBed.tick();
        const filtered = report();
        expect(filtered.request.params.get('status_class')).toBe('5xx');
        expect(filtered.request.params.get('source_kind')).toBe('unknown');
        filtered.flush({ total: 0, items: [] });
        await Promise.resolve();
        TestBed.tick();
        expect(fixture.nativeElement.querySelector('app-setup-callout')).toBeNull();
        const clear = fixture.nativeElement.querySelector('app-empty-state button');
        expect(clear).toBeTruthy();
        clear.click();
        TestBed.tick();
        const unfiltered = report();
        expect(unfiltered.request.params.has('source_kind')).toBe(false);
        expect(unfiltered.request.params.has('status_class')).toBe(false);
        unfiltered.flush({ total: 0, items: [] });
    });
    it('marks rising error hits as worse and resolved errors as better', async () => {
        const { fixture, report } = create();
        const row = { path: '/lost', hits: 1, visitors: 1, last_seen: '2026-07-02', sources: [] };
        report().flush({
            total: 4,
            items: [
                { ...row, status_code: 404, delta: -2, percent: -100 },
                { ...row, status_code: 503, delta: 1, percent: 50 },
                { ...row, status_code: 502, delta: 1, percent: null },
                { ...row, status_code: 410, delta: null, percent: null }
            ]
        });
        await Promise.resolve();
        TestBed.tick();
        const cell = (code: number) => fixture.nativeElement.querySelector(`tr[data-row-key="${code}:/lost"]`);
        expect(cell(404).querySelector('.text-green-700')?.textContent).toContain('-100%');
        expect(cell(503).querySelector('.text-red-700')?.textContent).toContain('50%');
        expect(cell(502).querySelector('.text-red-700')?.textContent).toContain('brokenLinks.new');
        expect(cell(410).textContent).toContain('comparison.unavailable');
    });
    it('loads ranked sources only for the selected path and renders captured text literally', async () => {
        const { fixture, report } = create();
        const row = { path: '/missing', status_code: 503, hits: 2, visitors: 1, delta: 2, percent: null, first_seen: '2026-07-01', last_seen: '2026-07-02', sources: [] };
        const list = report();
        const params = list.request.params;
        expect({ from: params.get('compare_from'), to: params.get('compare_to') }).toEqual(previousPeriod(params.get('from')!, params.get('to')!, 'today'));
        list.flush({ items: [row], total: 1 });
        await Promise.resolve();
        TestBed.tick();
        const target = fixture.nativeElement.querySelector('tr[data-row-key="503:/missing"]');
        target.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter', bubbles: true }));
        TestBed.tick();
        const drill = report();
        expect(drill.request.params.get('path')).toBe('/missing');
        expect(drill.request.params.get('status_code')).toBe('503');
        drill.flush({ items: [{ ...row, sources: [{ kind: 'internal', page: '/<b>link</b>', hits: 2, class_hits: 2 }] }], total: 1 });
        await Promise.resolve();
        TestBed.tick();
        expect(fixture.nativeElement.textContent).toContain('/<b>link</b>');
        expect(fixture.debugElement.queryAll(By.directive(CopyControl)).map((el) => el.componentInstance.value())).toContain('/missing');
    });
    it('refreshes a rolling window through the toolbar', () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            vi.setSystemTime(new Date('2026-08-01T10:00:00Z'));
            const { fixture, report } = create();
            const first = report();
            const end = first.request.params.get('to')!;
            first.flush({ items: [], total: 0 });
            vi.setSystemTime(new Date(Date.parse(end) + 60_000));
            fixture.debugElement.query(By.directive(ReportRangeToolbar)).componentInstance.refresh.emit();
            TestBed.tick();
            const refreshed = report();
            expect(Date.parse(refreshed.request.params.get('to')!)).toBe(Date.parse(end) + 60_000);
            refreshed.flush({ items: [], total: 0 });
        } finally {
            vi.useRealTimers();
        }
    });
    it('shows a failed read and retries the report', async () => {
        const { fixture, report } = create();
        report().flush(null, { status: 503, statusText: 'Unavailable' });
        await Promise.resolve();
        TestBed.tick();
        expect(fixture.nativeElement.querySelector('[role="alert"]')).toBeTruthy();
        fixture.nativeElement.querySelector('[role="alert"] + p-button button').click();
        TestBed.tick();
        report().flush({ items: [], total: 0 });
    });
});
