import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { classifyHitDevice, TrafficRecordsCard } from './traffic-records-card';

describe('TrafficRecordsCard', () => {
    let http: HttpTestingController;

    beforeEach(async () => {
        localStorage.removeItem('hitkeep.table.v1.traffic-records');
        await TestBed.configureTestingModule({
            imports: [
                TrafficRecordsCard,
                TranslocoTestingModule.forRoot({
                    langs: { en: { table: { searchLabel: 'Search {{table}}' }, dashboard: { rawHitsTitle: 'Latest hits' }, goals: { traffic: { title: 'Goal traffic' } } } },
                    preloadLangs: true,
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }
                })
            ],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: { en: 'en-US' }
                })
            ]
        }).compileComponents();
        http = TestBed.inject(HttpTestingController);
    });

    afterEach(() => http.verify());

    it('keeps the current page interactive during a burst and clears its rows when the scope changes', async () => {
        const fixture = TestBed.createComponent(TrafficRecordsCard);
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.componentRef.setInput('siteDomain', 'example.com');
        fixture.componentRef.setInput('segmentable', true);
        fixture.componentRef.setInput('window', { from: '2026-07-01', to: '2026-07-29' });
        fixture.detectChanges();
        const hits = () => http.expectOne((req) => req.url === '/api/sites/site-1/hits');
        const result = (path: string) => ({ data: [{ id: path, path, referrer: 'https://search.example/guide', viewport_width: 768, timestamp: '2026-07-01T12:00:00Z' }], total: 25 });
        const element: HTMLElement = fixture.nativeElement;
        const tick = (key: number) => {
            fixture.componentRef.setInput('refreshKey', key);
            fixture.detectChanges();
        };

        hits().flush(result('/first'));
        await fixture.whenStable();
        element.querySelector<HTMLButtonElement>('.p-paginator-next')!.click();
        const page = hits();
        expect(page.request.params.get('offset')).toBe('10');
        page.flush(result('/second'));
        await fixture.whenStable();

        tick(1);
        const refresh = hits();
        expect(element.querySelector('.p-datatable-mask')).toBeNull();
        const link = element.querySelector<HTMLAnchorElement>('a[href="https://example.com/second"]')!;
        const row = link.closest('tr')!;
        expect(row.querySelectorAll('a[target="_blank"]').length).toBe(2);
        const selected = vi.fn();
        fixture.componentInstance.filterSelected.subscribe(selected);
        for (const button of row.querySelectorAll<HTMLButtonElement>('button[aria-label="dashboard.filterBy"]')) button.click();
        expect(selected.mock.calls.map(([filter]) => filter)).toEqual([
            { type: 'path', value: '/second' },
            { type: 'referrer', value: 'search.example' },
            { type: 'device', value: 'Tablet' }
        ]);
        link.focus();
        expect(document.activeElement).toBe(link);
        expect(refresh.request.params.get('offset')).toBe('10');
        for (let key = 2; key <= 10; key++) tick(key);
        expect(refresh.cancelled).toBe(false);
        http.expectNone((req) => req.url.endsWith('/hits'));
        refresh.flush(result('/fresh'));
        await fixture.whenStable();
        expect(element.textContent).toContain('/fresh');
        hits().flush('', { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        expect(element.textContent).toContain('trafficRecords.errorTitle');
        tick(11);
        const retry = hits();
        expect(retry.request.params.get('offset')).toBe('10');
        retry.flush(result('/recovered'));
        await fixture.whenStable();
        expect(element.textContent).toContain('/recovered');
        http.expectNone((req) => req.url.endsWith('/hits'));
        tick(12);
        const trailing = hits();

        fixture.componentRef.setInput('filters', [{ type: 'country', value: 'DE' }]);
        fixture.detectChanges();
        expect(trailing.cancelled).toBe(true);
        expect(element.textContent).not.toContain('/recovered');
        const filtered = hits();
        expect(filtered.request.params.get('offset')).toBe('0');
        expect(filtered.request.params.get('filter')).toBe('country:DE');
        filtered.flush('', { status: 403, statusText: 'Forbidden' });
        await fixture.whenStable();
        expect(element.textContent).toContain('trafficRecords.errorTitle');
    });

    it('inspects individual hits on the same path without applying a path filter', async () => {
        const fixture = TestBed.createComponent(TrafficRecordsCard);
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.componentRef.setInput('segmentable', true);
        fixture.componentRef.setInput('shareToken', 'shared');
        fixture.componentRef.setInput('window', { from: '2026-07-01', to: '2026-07-29' });
        const filtered = vi.fn();
        fixture.componentInstance.filterSelected.subscribe(filtered);
        fixture.detectChanges();
        const hit = { path: '/guide', timestamp: '2026-07-01T12:00:00Z' };
        http.expectOne((req) => req.url === '/api/share/shared/sites/site-1/hits').flush({
            data: [
                { ...hit, id: 'hit-one', user_agent: 'First browser' },
                { ...hit, id: 'hit-two', user_agent: 'Second browser', utm_campaign: 'summer', qr_code_id: 'poster-qr' }
            ],
            total: 2
        });
        await fixture.whenStable();

        const element: HTMLElement = fixture.nativeElement;
        const first = element.querySelector<HTMLTableRowElement>('[data-row-key="hit-one"]')!;
        const second = element.querySelector<HTMLTableRowElement>('[data-row-key="hit-two"]')!;
        const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]');
        const close = async () => {
            dialog()!.querySelector<HTMLButtonElement>('button')!.click();
            await fixture.whenStable();
        };
        first.click();
        await fixture.whenStable();
        expect(dialog()?.textContent).toContain('hit-one');
        expect(dialog()?.textContent).toContain('First browser');
        expect(dialog()?.textContent).not.toContain('Second browser');
        await close();

        for (const key of ['Enter', ' ']) {
            second.focus();
            second.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
            await fixture.whenStable();
            expect(dialog()?.textContent).toContain('hit-two');
            expect(dialog()?.textContent).toContain('Second browser');
            expect(dialog()?.textContent).toContain('summer');
            expect(dialog()?.textContent).toContain('poster-qr');
            expect(dialog()?.textContent).not.toContain('First browser');
            await close();
            expect(document.activeElement).toBe(second);
        }
        expect(filtered).not.toHaveBeenCalled();

        const filter = second.querySelector<HTMLButtonElement>('button[aria-label="dashboard.filterBy"]')!;
        const keydown = new KeyboardEvent('keydown', { key: 'Enter', bubbles: true, cancelable: true });
        expect(filter.dispatchEvent(keydown)).toBe(true);
        filter.click();
        await fixture.whenStable();
        expect(filtered).toHaveBeenCalledExactlyOnceWith({ type: 'path', value: '/guide' });
        expect(dialog()).toBeNull();
    });

    it('loads a union cohort with dimension filters in isolated table state', () => {
        const fixture = TestBed.createComponent(TrafficRecordsCard);
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.componentRef.setInput('siteDomain', 'example.com');
        fixture.componentRef.setInput('window', { from: '2026-07-01T00:00:00Z', to: '2026-07-29T23:59:59Z' });
        fixture.componentRef.setInput('filters', [{ type: 'country', value: 'DE' }]);
        fixture.componentRef.setInput('goalIds', ['goal-1', 'goal-2']);
        fixture.componentRef.setInput('enabled', false);
        fixture.detectChanges();
        fixture.componentRef.setInput('enabled', true);

        const card = fixture.componentInstance as unknown as {
            loadHits: (event: { first: number; rows: number; sortField: string; sortOrder: number }) => void;
            exportUrl: () => string;
        };
        card.loadHits({ first: 25, rows: 25, sortField: 'timestamp', sortOrder: -1 });

        const request = http.expectOne((candidate) => candidate.url === '/api/sites/site-1/hits');
        expect(request.request.params.get('offset')).toBe('25');
        expect(request.request.params.getAll('filter')).toEqual(['country:DE']);
        expect(request.request.params.getAll('goal_id')).toEqual(['goal-1', 'goal-2']);
        expect(request.request.params.getAll('funnel_id')).toBeNull();
        expect(card.exportUrl()).toContain('goal_id=goal-1&goal_id=goal-2');
        request.flush({ data: [], total: 0 });
    });

    it('does not fall through to unfiltered traffic when no definitions exist', () => {
        const fixture = TestBed.createComponent(TrafficRecordsCard);
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.componentRef.setInput('window', { from: '2026-07-01T00:00:00Z', to: '2026-07-29T23:59:59Z' });
        fixture.componentRef.setInput('enabled', false);
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('trafficRecords.unavailableTitle');
        http.expectNone('/api/sites/site-1/hits');
    });

    it('gives the traffic search control an accessible name', () => {
        const fixture = TestBed.createComponent(TrafficRecordsCard);
        fixture.componentRef.setInput('enabled', true);
        fixture.detectChanges();

        const searchName = () => (fixture.nativeElement as HTMLElement).querySelector('input')?.getAttribute('aria-label');
        expect(searchName()).toBe('Search Latest hits');
        fixture.componentRef.setInput('titleKey', 'goals.traffic.title');
        fixture.detectChanges();
        expect(searchName()).toBe('Search Goal traffic');
    });

    it('keeps public-share exports on the share endpoint with the funnel union', () => {
        const fixture = TestBed.createComponent(TrafficRecordsCard);
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.componentRef.setInput('window', { from: '2026-07-01T00:00:00Z', to: '2026-07-29T23:59:59Z' });
        fixture.componentRef.setInput('funnelIds', ['funnel-1', 'funnel-2']);
        fixture.componentRef.setInput('shareToken', 'public token');

        const card = fixture.componentInstance as unknown as { exportUrl: () => string };
        expect(card.exportUrl()).toContain('/api/share/public%20token/sites/site-1/hits/export?');
        expect(card.exportUrl()).toContain('funnel_id=funnel-1&funnel_id=funnel-2');
    });

    it('prefers the stored device and falls back to viewport width for older responses', () => {
        expect(classifyHitDevice({ device_type: 'Tablet', viewport_width: 390 })).toBe('tablet');
        expect(classifyHitDevice({ device_type: 'Desktop', viewport_width: 390 })).toBe('desktop');
        expect(classifyHitDevice({ device_type: 'Mobile' })).toBe('mobile');
        expect(classifyHitDevice({ viewport_width: 390 })).toBe('mobile');
        expect(classifyHitDevice({ viewport_width: 768 })).toBe('tablet');
        expect(classifyHitDevice({})).toBe('desktop');
    });
});
