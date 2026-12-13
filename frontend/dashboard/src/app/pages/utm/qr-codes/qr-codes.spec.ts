import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { vi } from 'vitest';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { shareInterceptor } from '@core/interceptors/share.interceptor';
import { KpiCard } from '@features/analytics/components/kpi-card';
import { SeriesChart } from '@features/analytics/components/series-chart';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { SiteService } from '@features/sites/services/site.service';
import type { QRCode, QRCodeSummary } from '@models/analytics.types';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
import { ShareService } from '@services/share.service';
import en from '../../../../../public/i18n/en.json';
import { QRCodesPage } from './qr-codes';

const day = { from: '2026-06-01T12:00:00.000Z', to: '2026-06-02T12:00:00.000Z' };
const site = { id: 'site-a', user_id: 'owner', domain: 'example.test', created_at: day.from };
const qr: QRCode = { id: 'one', site_id: site.id, name: 'Poster', destination_url: 'https://example.test/', has_asset: false, created_at: day.from, updated_at: day.from };
const second = { ...qr, id: 'two', name: 'Ticket' };

function totals(qr_code: QRCode, open_count: number): QRCodeSummary {
    return { qr_code, open_count, pageviews: 8, visitors: 5, top_pages: [], top_referrers: [], top_devices: [], top_countries: [] };
}

describe('QR campaign analytics', () => {
    const base = '/api/sites/site-a/qr-codes';
    let fixture: ComponentFixture<QRCodesPage>;
    let http: HttpTestingController;
    let ranges: ReportRangePreferencesService;
    let el: HTMLElement;

    beforeEach(async () => {
        TestBed.configureTestingModule({
            imports: [QRCodesPage, TranslocoTestingModule.forRoot({ langs: { en }, preloadLangs: true, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
            providers: [
                provideRouter([]),
                provideHttpClient(withInterceptors([shareInterceptor])),
                provideHttpClientTesting(),
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US' } }),
                { provide: SiteAnnotationsService, useValue: { annotations: signal([]), canWrite: signal(true), load: vi.fn(), open: vi.fn() } }
            ]
        });
        http = TestBed.inject(HttpTestingController);
        TestBed.inject(SiteService).activeSite.set(site);
        fixture = TestBed.createComponent(QRCodesPage);
        el = fixture.nativeElement;
        ranges = TestBed.inject(ReportRangePreferencesService);
        ranges.initialize(undefined, null, day.from, day.to);
        TestBed.tick();
        http.expectOne(base).flush([qr, second]);
        await fixture.whenStable();
    });

    afterEach(() => http.verify());

    function select(code: QRCode) {
        fixture.componentRef.setInput('qrID', code.id);
        TestBed.tick();
        return requests(base + '/' + code.id);
    }

    function requests(path = base + '/' + qr.id, period = day) {
        const summary = http.expectOne((req) => req.url === path + '/summary');
        const opens = http.expectOne((req) => req.url === path + '/opens/timeseries');
        for (const { request } of [summary, opens]) {
            expect(request.method).toBe('GET');
            expect(request.params.get('from')).toBe(period.from);
            expect(request.params.get('to')).toBe(period.to);
        }
        return { summary, opens };
    }

    function chart(): SeriesChart {
        return fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
    }

    function toolbar(): ReportRangeToolbar {
        return fixture.debugElement.query(By.directive(ReportRangeToolbar)).componentInstance;
    }

    function values() {
        return fixture.debugElement.queryAll(By.directive(KpiCard)).map((card) => card.injector.get(KpiCard).value());
    }

    it('publishes summary and opens together in either order with the exact loaded period', async () => {
        const first = select(qr);
        first.summary.flush(totals(qr, 6));
        TestBed.tick();
        expect(toolbar().loading()).toBe(true);
        expect(values()).not.toContain(6);
        expect(chart().data()).toEqual([]);
        first.opens.flush([{ time: day.from, opens: 6 }]);
        await fixture.whenStable();
        expect(toolbar().loading()).toBe(false);
        expect(values()).toEqual([6, 8, 5]);
        expect(
            chart()
                .series()
                .map(({ key }) => key)
        ).toEqual(['opens']);
        expect(chart().ariaLabelKey()).toBe('qrCodes.analytics.opensTitle');
        expect(chart().currentPeriod()).toEqual(day);
        expect(chart().isShortRange()).toBe(true);
        el.querySelector<HTMLButtonElement>('.chart-note-button button')!.click();
        expect(TestBed.inject(SiteAnnotationsService).open).toHaveBeenLastCalledWith(expect.objectContaining({ granularity: 'hour' }), expect.any(HTMLButtonElement));

        const twoDays = { ...day, to: '2026-06-03T12:00:00.000Z' };
        ranges.initialize(undefined, null, twoDays.from, twoDays.to);
        TestBed.tick();
        const next = requests(undefined, twoDays);
        next.opens.flush([{ time: day.from, opens: 17 }]);
        TestBed.tick();
        expect(toolbar().loading()).toBe(true);
        expect(chart().data()).toEqual([]);
        expect(chart().currentPeriod()).toBeNull();
        expect(values()).not.toContain(6);
        next.summary.flush(totals(qr, 17));
        await fixture.whenStable();
        expect(values()[0]).toBe(17);
        expect(chart().data()).toEqual([{ time: day.from, opens: 17 }]);
        expect(chart().currentPeriod()).toEqual(twoDays);
        expect(chart().isShortRange()).toBe(false);
        el.querySelector<HTMLButtonElement>('.chart-note-button button')!.click();
        expect(TestBed.inject(SiteAnnotationsService).open).toHaveBeenLastCalledWith(expect.objectContaining({ granularity: 'day' }), expect.any(HTMLButtonElement));
    });

    it.each(['summary', 'opens'] as const)('settles a failed %s, cancels its sibling and retries the pair without refetching campaigns', async (failed) => {
        const pair = select(qr);
        pair[failed].flush('details', { status: 500, statusText: 'Error' });
        await fixture.whenStable();
        expect(pair[failed === 'summary' ? 'opens' : 'summary'].cancelled).toBe(true);
        expect(toolbar().loading()).toBe(false);
        expect(el.textContent).toContain(en.qrCodes.errors.stats);
        expect(el.querySelector('app-series-chart, app-kpi-card')).toBeNull();
        el.querySelector<HTMLButtonElement>('app-page-state button')!.click();
        TestBed.tick();
        const retry = requests();
        retry.opens.flush([]);
        retry.summary.flush(totals(qr, 0));
        await fixture.whenStable();
        expect(el.textContent).not.toContain(en.qrCodes.errors.stats);
        expect(values()[0]).toBe(0);
        expect(el.textContent).toContain(en.qrCodes.analytics.emptyTitle);
    });

    it('drops a partial pair on code change and rejects a summary for another campaign', async () => {
        const first = select(qr);
        first.opens.flush([{ time: day.from, opens: 1 }]);
        const next = select(second);
        expect(first.summary.cancelled).toBe(true);
        next.summary.flush(totals(qr, 10));
        next.opens.flush([{ time: day.from, opens: 10 }]);
        await fixture.whenStable();
        expect(el.textContent).toContain(second.name);
        expect(el.textContent).toContain(en.qrCodes.errors.stats);
        expect(el.querySelector('app-series-chart, app-kpi-card')).toBeNull();
    });

    it('clears the report on site changes, including a denied list and a retry', async () => {
        const first = select(qr);
        first.summary.flush(totals(qr, 6));
        first.opens.flush([{ time: day.from, opens: 6 }]);
        await fixture.whenStable();
        TestBed.inject(SiteService).activeSite.set({ ...site, id: 'site-b' });
        TestBed.tick();
        const path = '/api/sites/site-b/qr-codes';
        http.expectOne(path).flush(null, { status: 403, statusText: 'Forbidden' });
        await fixture.whenStable();
        expect(el.querySelector('app-series-chart, app-kpi-card')).toBeNull();
        expect(el.textContent).toContain(en.qrCodes.errors.load);
        expect(toolbar().loading()).toBe(false);
        el.querySelector<HTMLButtonElement>('app-page-state button')!.click();
        TestBed.tick();
        http.expectOne(path).flush([qr]);
        await fixture.whenStable();
        expect(el.textContent).toContain(en.qrCodes.errors.notFound);
    });

    it('cancels pending private analytics and reloads the list when dashboard share tokens change', async () => {
        const first = select(qr);
        const share = TestBed.inject(ShareService);
        share.setToken('old');
        TestBed.tick();
        expect(first.summary.cancelled).toBe(true);
        expect(first.opens.cancelled).toBe(true);
        const oldList = http.expectOne('/api/share/old/sites/site-a/qr-codes');
        share.setToken('fresh');
        TestBed.tick();
        expect(oldList.cancelled).toBe(true);
        http.expectOne('/api/share/fresh/sites/site-a/qr-codes').flush([]);
        await fixture.whenStable();
        expect(el.querySelector('app-series-chart, app-kpi-card')).toBeNull();
    });
});
