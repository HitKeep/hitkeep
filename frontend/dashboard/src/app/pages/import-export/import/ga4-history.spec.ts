import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import de from '../../../../../public/i18n/de.json';
import en from '../../../../../public/i18n/en.json';
import { Ga4History } from './ga4-history';

const job = {
    provider: 'ga4',
    site_id: 'a',
    id: 'job',
    status: 'completed',
    manifest: {
        time_zone: 'America/New_York',
        date_start: '2026-04-01T00:00:00Z',
        date_end: '2026-04-03T00:00:00Z',
        rows_accepted: 3,
        overlap: { policy: 'separate_history', native_traffic_days: 2 }
    }
};
const endpoint = '/api/sites/a/imports/job/ga4-views';
const retained = {
    time_zone: 'America/New_York',
    partial: true,
    total_views: '9223372036854775807',
    days: [
        { date: '2026-04-02', views: '0' },
        { date: '2026-04-03', views: '9223372036854775807' }
    ]
};

describe('GA4 history', () => {
    let fixture: ComponentFixture<Ga4History>;
    let http: HttpTestingController;
    let page: HTMLElement;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                Ga4History,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true },
                    preloadLangs: true
                })
            ],
            providers: [provideHttpClient(), provideHttpClientTesting()]
        }).compileComponents();
        http = TestBed.inject(HttpTestingController);
        fixture = TestBed.createComponent(Ga4History);
        page = fixture.nativeElement;
    });

    afterEach(() => http.verify());

    function render(overrides: Partial<typeof job> = {}) {
        fixture.componentRef.setInput('job', { ...job, ...overrides });
        TestBed.tick();
    }

    it('keeps the validation dates in property time and defaults missing other traffic to zero', () => {
        render({ status: 'validated' });
        expect(page.textContent).toContain('2026-04-01 – 2026-04-03');
        expect(page.textContent).toContain('America/New_York');
        expect(Array.from(page.querySelectorAll('dl:last-of-type dd'), (el) => el.textContent)).toEqual(['2', '0']);
        expect(page.textContent).not.toContain(en.imports.ga4.total);
        http.expectNone(endpoint);
    });

    it('never fetches for another provider or an unfinished, failed or deleted job', () => {
        render({ provider: 'plausible' });
        for (const status of ['uploading', 'running', 'failed', 'deleted']) render({ status });
        http.expectNone(() => true);
    });

    it('requests exactly the selected import and formats its retained period and int64 counts on language changes', async () => {
        render();
        http.expectOne({ method: 'GET', url: endpoint }).flush(retained);
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.partial);
        expect(page.textContent).not.toContain('2026-04-01');
        expect(page.textContent).toContain('2026-04-02 – 2026-04-03');
        expect(page.querySelector('strong')?.textContent).toBe('9,223,372,036,854,775,807');
        expect(Array.from(page.querySelectorAll('li strong'), (el) => el.textContent)).toEqual(['0', '9,223,372,036,854,775,807']);
        expect(Array.from(page.querySelectorAll<HTMLElement>('li span span'), (el) => el.style.width)).toEqual(['0%', '100%']);

        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(page.textContent).toContain(de.imports.ga4.total);
        expect(page.textContent).toContain('9.223.372.036.854.775.807');
    });

    it('cancels stale site and job requests, clears old totals on failure and retries a zero-only day', async () => {
        render({ site_id: 'b' });
        const site = http.expectOne('/api/sites/b/imports/job/ga4-views');
        render({ id: 'old' });
        const old = http.expectOne('/api/sites/a/imports/old/ga4-views');
        render();
        expect(site.cancelled).toBe(true);
        expect(old.cancelled).toBe(true);
        http.expectOne(endpoint).flush(retained);
        await fixture.whenStable();

        render({ id: 'new' });
        const url = '/api/sites/a/imports/new/ga4-views';
        http.expectOne(url).flush(null, { status: 500, statusText: 'Error' });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.loadFailed);
        expect(page.querySelector('figure')).toBeNull();
        expect(page.textContent).not.toContain('9,223');

        page.querySelector('button')!.click();
        TestBed.tick();
        http.expectOne(url).flush({ time_zone: 'UTC', total_views: '0', days: [{ date: '2026-04-07', views: '0' }] });
        await fixture.whenStable();
        expect(page.querySelector('li strong')?.textContent).toBe('0');
        expect(page.textContent).not.toContain(en.imports.ga4.partial);
    });

    it('explains expiry for a missing or empty series without inventing a zero total', async () => {
        render();
        http.expectOne(endpoint).flush(null, { status: 404, statusText: 'Missing' });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.empty);
        page.querySelector('button')!.click();
        TestBed.tick();
        http.expectOne(endpoint).flush({ time_zone: 'UTC', total_views: '0', days: [] });
        await fixture.whenStable();
        expect(page.textContent).toContain(en.imports.ga4.empty);
        expect(page.textContent).not.toContain(en.imports.ga4.total);
    });
});
