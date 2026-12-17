import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { vi } from 'vitest';
import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import de from '../../../../../public/i18n/de.json';
import en from '../../../../../public/i18n/en.json';
import { EarlyWarningStrip } from './early-warning-strip';

describe('EarlyWarningStrip', () => {
    it('distinguishes the site window from the weekly page change when switching languages', async () => {
        TestBed.configureTestingModule({
            imports: [EarlyWarningStrip, TranslocoTestingModule.forRoot({ langs: { en, de }, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true } })],
            providers: [provideHttpClient(), provideHttpClientTesting(), { provide: DashboardBootstrapService, useValue: { status: () => null } }]
        });
        const fixture = TestBed.createComponent(EarlyWarningStrip);
        fixture.componentRef.setInput('site', 'site-1');
        TestBed.tick();
        const http = TestBed.inject(HttpTestingController);
        const request = await vi.waitFor(() => http.expectOne('/api/sites/site-1/early-warning'));
        const period = { from: '2026-01-07T09:00:00Z', to: '2026-01-08T09:00:00Z' };
        request.flush({ status: 'spike', observed: 210, expected: 60, window_start: period.from, window_end: period.to, driver: '/docs', driver_delta: 12 });
        const text = () => {
            fixture.detectChanges();
            return fixture.nativeElement.textContent;
        };
        await vi.waitFor(() => expect(text()).toContain('Entire site · ' + formatCompactComparisonPeriod(period, 'en-US')));
        expect(text()).toContain('/docs (+12 vs. last week)');
        TestBed.inject(TranslocoService).setActiveLang('de');
        await vi.waitFor(() => expect(text()).toContain('Gesamte Website · ' + formatCompactComparisonPeriod(period, 'de-DE')));
        expect(text()).toContain('/docs (+12 zur Vorwoche)');
        http.verify();
    });
});
