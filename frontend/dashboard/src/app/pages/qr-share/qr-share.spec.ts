import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { Subject } from 'rxjs';
import { vi } from 'vitest';

import { RangeToolbar } from '@components/range-toolbar/range-toolbar';
import { KpiCard } from '@features/analytics/components/kpi-card';
import { SeriesChart } from '@features/analytics/components/series-chart';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import type { QRCode, QRCodeSummary } from '@models/analytics.types';
import { QRCodesService } from '@services/qr-codes.service';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';
import { QRSharePage } from './qr-share';

const qr: QRCode = { id: 'one', site_id: 'site', name: 'Poster', destination_url: 'https://example.test/', has_asset: false, created_at: '2026-06-01', updated_at: '2026-06-01' };
const totals: QRCodeSummary = { qr_code: qr, open_count: 7, pageviews: 5, visitors: 4, top_pages: [], top_referrers: [], top_devices: [], top_countries: [] };

interface QRShareTestAccess {
    qr(): QRCode | null;
}

describe('QRSharePage route inputs', () => {
    let fixture: ComponentFixture<QRSharePage>;
    let responses: Subject<QRCode>[];
    let http: HttpTestingController;
    let el: HTMLElement;

    beforeEach(async () => {
        responses = [];
        await TestBed.configureTestingModule({
            imports: [
                QRSharePage,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    preloadLangs: true,
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true }
                })
            ],
            providers: [
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US', de: 'de-DE' } }),
                { provide: SiteAnnotationsService, useValue: { annotations: signal([]), canWrite: signal(true), load: vi.fn() } }
            ]
        }).compileComponents();

        http = TestBed.inject(HttpTestingController);
        vi.spyOn(TestBed.inject(QRCodesService), 'getQRShare').mockImplementation(() => {
            const response = new Subject<QRCode>();
            responses.push(response);
            return response.asObservable();
        });
        fixture = TestBed.createComponent(QRSharePage);
        el = fixture.nativeElement;
    });

    afterEach(() => http.verify());

    function open() {
        fixture.componentRef.setInput('token', 'shared');
        fixture.componentRef.setInput('range', '24h');
        TestBed.tick();
        responses[0].next(qr);
        TestBed.tick();
        return requests();
    }

    function requests(token = 'shared') {
        const base = '/api/qr-share/' + token + '/qr-code/';
        const summary = http.expectOne((req) => req.method === 'GET' && req.url === base + 'summary');
        const opens = http.expectOne((req) => req.method === 'GET' && req.url === base + 'opens/timeseries');
        const period = { from: summary.request.params.get('from')!, to: summary.request.params.get('to')! };
        expect(opens.request.params.get('from')).toBe(period.from);
        expect(opens.request.params.get('to')).toBe(period.to);
        return { summary, opens, period };
    }

    function toolbar(): RangeToolbar {
        return fixture.debugElement.query(By.directive(RangeToolbar)).componentInstance;
    }

    function chart(): SeriesChart {
        return fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
    }

    function opensValue() {
        return fixture.debugElement.query(By.directive(KpiCard)).injector.get(KpiCard).value();
    }

    it('cancels stale metadata and accepts only the changed path token response', () => {
        fixture.componentRef.setInput('token', 'old-token');
        fixture.detectChanges();

        fixture.componentRef.setInput('token', 'new-token');
        fixture.detectChanges();

        expect(responses[0].observed).toBe(false);
        expect(responses[1].observed).toBe(true);

        const stale = { id: 'qr-old' } as QRCode;
        const fresh = { id: 'qr-new' } as QRCode;
        responses[0].next(stale);
        responses[1].next(fresh);

        expect((fixture.componentInstance as unknown as QRShareTestAccess).qr()).toBe(fresh);
        fixture.destroy();
    });

    it('tears down the active metadata request with the component', () => {
        fixture.componentRef.setInput('token', 'active-token');
        fixture.detectChanges();
        expect(responses[0].observed).toBe(true);

        fixture.destroy();
        expect(responses[0].observed).toBe(false);
    });

    it('offers a metadata retry for a failed link without launching analytics for an unknown QR code', async () => {
        fixture.componentRef.setInput('token', 'shared');
        TestBed.tick();
        responses[0].error(new Error('unavailable'));
        await fixture.whenStable();
        expect(el.textContent).toContain(en.qrCodes.share.invalid);
        expect(el.querySelector('app-series-chart')).toBeNull();
        el.querySelector<HTMLButtonElement>('.qr-share-state button')!.click();
        TestBed.tick();
        expect(responses[1].observed).toBe(true);
    });

    it('waits for both replies and labels only opens with the loaded hourly or daily bounds', async () => {
        const first = open();
        expect(Date.parse(first.period.to) - Date.parse(first.period.from)).toBe(24 * 60 * 60 * 1000);
        first.opens.flush([{ time: first.period.from, opens: 7 }]);
        TestBed.tick();
        expect(toolbar().loading()).toBe(true);
        expect(chart().data()).toEqual([]);
        first.summary.flush(totals);
        await fixture.whenStable();
        expect(toolbar().loading()).toBe(false);
        expect(opensValue()).toBe(7);
        expect(chart().data()).toEqual([{ time: first.period.from, opens: 7 }]);
        expect(chart().currentPeriod()).toEqual(first.period);
        expect(chart().isShortRange()).toBe(true);
        expect(
            chart()
                .series()
                .map(({ key }) => key)
        ).toEqual(['opens']);
        expect(chart().ariaLabelKey()).toBe('qrCodes.analytics.opensTitle');
        expect(TestBed.inject(SiteAnnotationsService).load).not.toHaveBeenCalled();
        expect(el.querySelector('.chart-note-button')).toBeNull();
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(chart().series()[0].label).toBe(de.qrCodes.kpis.opens);

        const from = new Date('2026-06-01T12:00:00Z');
        const to = new Date('2026-06-03T12:00:00Z');
        toolbar().customRangeDatesChange.emit([from, to]);
        toolbar().selectedRangeChange.emit({ value: 'custom' });
        TestBed.tick();
        const next = requests();
        expect(next.period).toEqual({ from: from.toISOString(), to: to.toISOString() });
        next.summary.flush({ ...totals, open_count: 11 });
        TestBed.tick();
        expect(toolbar().loading()).toBe(true);
        expect(opensValue()).not.toBe(11);
        expect(chart().data()).toEqual([]);
        next.opens.flush([{ time: next.period.from, opens: 11 }]);
        await fixture.whenStable();
        expect(opensValue()).toBe(11);
        expect(chart().currentPeriod()).toEqual(next.period);
        expect(chart().isShortRange()).toBe(false);
    });

    it.each(['summary', 'opens'] as const)('keeps the public toolbar usable after a %s failure and retries only the current pair', async (failed) => {
        const first = open();
        first.summary.flush(totals);
        first.opens.flush([{ time: first.period.from, opens: 7 }]);
        await fixture.whenStable();
        toolbar().refresh.emit();
        TestBed.tick();
        const pair = requests();
        pair[failed].flush('server details', { status: 500, statusText: 'Error' });
        await fixture.whenStable();
        expect(pair[failed === 'opens' ? 'summary' : 'opens'].cancelled).toBe(true);
        expect(toolbar().loading()).toBe(false);
        expect(el.textContent).toContain(qr.name);
        expect(el.textContent).toContain(en.qrCodes.errors.stats);
        expect(el.textContent).not.toContain('server details');
        expect(el.querySelector('app-series-chart, app-kpi-card')).toBeNull();
        el.querySelector<HTMLButtonElement>('app-page-state button')!.click();
        TestBed.tick();
        const retry = requests();
        retry.summary.flush({ ...totals, open_count: 0 });
        retry.opens.flush([]);
        await fixture.whenStable();
        expect(responses).toHaveLength(1);
        expect(opensValue()).toBe(0);
        expect(el.textContent).toContain(en.qrCodes.analytics.emptyTitle);
        expect(el.textContent).not.toContain(en.qrCodes.errors.stats);
    });

    it('cancels a partial pair across tokens even when both links refer to the same QR code', async () => {
        const first = open();
        first.summary.flush(totals);
        fixture.componentRef.setInput('token', 'fresh');
        TestBed.tick();
        expect(first.opens.cancelled).toBe(true);
        expect(el.querySelector('app-series-chart, app-kpi-card')).toBeNull();
        expect(el.textContent).not.toContain(qr.name);
        responses[1].next(qr);
        TestBed.tick();
        const next = requests('fresh');
        next.opens.flush([{ time: next.period.from, opens: 13 }]);
        next.summary.flush({ ...totals, open_count: 13 });
        await fixture.whenStable();
        expect(opensValue()).toBe(13);
        expect(chart().data()[0]['opens']).toBe(13);
    });
});
