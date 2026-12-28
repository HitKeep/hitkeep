import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { vi } from 'vitest';
import en from '../../../../../public/i18n/en.json';
import { EntryJourneysCard } from './entry-journeys-card';

describe('EntryJourneysCard', () => {
    it('finishes two-second reads under per-second updates and shows completed rows during one trailing refresh', async () => {
        vi.useFakeTimers();
        try {
            TestBed.configureTestingModule({
                imports: [EntryJourneysCard, TranslocoTestingModule.forRoot({ langs: { en }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
                providers: [provideHttpClient(), provideHttpClientTesting()]
            });
            const fixture = TestBed.createComponent(EntryJourneysCard);
            const http = TestBed.inject(HttpTestingController);
            const next = () => http.expectOne((req) => req.url.endsWith('/entry-journeys'));
            const step = async (refreshKey: number) => {
                await vi.advanceTimersByTimeAsync(1000);
                fixture.componentRef.setInput('refreshKey', refreshKey);
                TestBed.tick();
            };
            const rows = [{ entry_source: 'Direct', landing_path: '/pricing', next_path: null, sessions: 5, completions: 0, conversion_rate: 0 }];
            fixture.componentRef.setInput('scope', { siteId: 'site-1', window: '24h', filters: [], subject: null });
            fixture.componentRef.setInput('goals', []);
            TestBed.tick();
            const initial = next();
            await step(1);
            await step(2);
            expect(initial.cancelled).toBe(false);
            initial.flush({ rows });
            await vi.advanceTimersByTimeAsync(0);
            TestBed.tick();
            const second = next();
            expect(Date.parse(second.request.params.get('to')!) - Date.parse(initial.request.params.get('to')!)).toBe(2000);
            expect(fixture.componentInstance['rows']()[0].sessions).toBe(5);
            await step(3);
            await step(4);
            expect(second.cancelled).toBe(false);
            second.flush({ rows: [{ ...rows[0], sessions: 8 }] });
            await vi.advanceTimersByTimeAsync(0);
            TestBed.tick();
            const trailing = next();
            expect(fixture.componentInstance['rows']()[0].sessions).toBe(8);
            trailing.flush({ rows: [{ ...rows[0], sessions: 9 }] });
            await vi.advanceTimersByTimeAsync(2000);
            TestBed.tick();
            expect(fixture.componentInstance['rows']()[0].sessions).toBe(9);
            fixture.componentRef.setInput('goalRefreshKey', 1);
            TestBed.tick();
            http.verify();
        } finally {
            vi.useRealTimers();
        }
    });

    it('labels session shares and goal conversion separately when dashboard filters reset the table goal', async () => {
        TestBed.configureTestingModule({
            imports: [EntryJourneysCard, TranslocoTestingModule.forRoot({ langs: { en }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
            providers: [provideHttpClient(), provideHttpClientTesting()]
        });
        const fixture = TestBed.createComponent(EntryJourneysCard);
        const page = fixture.componentInstance;
        const http = TestBed.inject(HttpTestingController);
        const scope = { siteId: 'site-1', window: '7d', filters: [] };
        const row = { entry_source: 'Direct', landing_path: '/pricing', next_path: '/signup', sessions: 8, completions: 0, conversion_rate: 40 };
        const header = () => fixture.nativeElement.querySelector('th[data-field="conversion_rate"]')?.textContent;
        const request = () => {
            TestBed.tick();
            return http.expectOne((req) => req.url.endsWith('/entry-journeys'));
        };
        fixture.componentRef.setInput('framed', false);
        fixture.componentRef.setInput('scope', { ...scope, subject: null });
        fixture.componentRef.setInput('goals', [{ goal_id: 'signup', name: 'Signup' }]);
        const rate = () => fixture.nativeElement.querySelector('tr[data-row-key] td:nth-last-child(2)')?.textContent.trim();
        const noNext = { ...row, next_path: null, sessions: 12, conversion_rate: 60 };
        request().flush({ rows: [row, noNext] });
        await vi.waitFor(() => expect(fixture.nativeElement.textContent).toContain(en.dashboard.journeys.exit));
        expect(header()).toContain(en.dashboard.journeys.sessionShare);
        expect(fixture.nativeElement.textContent).not.toContain(en.dashboard.journeys.goalFilter);
        const destination = page['columns']().find((column) => column.field === 'next_path')!;
        expect(destination.exportValue!(page['rows']().find((item) => item.next_path === null)!)).toBe(en.dashboard.journeys.exit);
        expect(fixture.nativeElement.textContent).toContain('40%');

        page['goal'].set('signup');
        const all = request();
        expect(all.request.params.get('goal_id')).toBe('signup');
        expect(all.request.params.has('cohort_goal_id')).toBe(false);
        all.flush({ rows: [{ ...noNext, sessions: 20, completions: 2, conversion_rate: 10 }] });
        await vi.waitFor(() => expect(rate()).toBe('10%'));
        expect(header()).toContain(en.common.kpis.conversionRate);
        expect(fixture.nativeElement.textContent).not.toContain(en.dashboard.journeys.goalFilter);

        fixture.componentRef.setInput('scope', { ...scope, subject: { kind: 'goal', id: 'signup' } });
        const cohort = request();
        expect(cohort.request.params.has('goal_id')).toBe(false);
        expect(cohort.request.params.get('cohort_goal_id')).toBe('signup');
        cohort.flush({ rows: [{ ...row, sessions: 2, conversion_rate: 100 }] });
        await vi.waitFor(() => expect(rate()).toBe('100%'));
        expect(header()).toContain(en.dashboard.journeys.sessionShare);
        expect(fixture.nativeElement.textContent).toContain(en.dashboard.journeys.goalFilter);

        page['goal'].set('signup');
        const filtered = request();
        expect(filtered.request.params.get('goal_id')).toBe('signup');
        expect(filtered.request.params.get('cohort_goal_id')).toBe('signup');
        filtered.flush({ rows: [{ ...noNext, sessions: 2, completions: 2, conversion_rate: 100 }] });
        await vi.waitFor(() => {
            expect(header()).toContain(en.common.kpis.conversionRate);
            expect(rate()).toBe('100%');
        });

        fixture.componentRef.setInput('scope', { ...scope, subject: { kind: 'funnel', id: 'checkout' } });
        const funnel = request();
        expect(funnel.request.params.get('funnel_id')).toBe('checkout');
        expect(funnel.request.params.has('goal_id')).toBe(false);
        funnel.flush({ rows: [row, noNext] });
        await vi.waitFor(() => expect(fixture.nativeElement.textContent).toContain(en.dashboard.journeys.funnelFilter));
        expect(fixture.nativeElement.textContent).not.toContain(en.dashboard.journeys.goalFilter);
        http.verify();
    });

    it('shows and exports localized medians, including zero and missing observations', async () => {
        TestBed.configureTestingModule({
            imports: [EntryJourneysCard, TranslocoTestingModule.forRoot({ langs: { en }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })],
            providers: [provideHttpClient(), provideHttpClientTesting()]
        });
        const fixture = TestBed.createComponent(EntryJourneysCard);
        fixture.componentRef.setInput('scope', { siteId: 'site-1', window: '7d', filters: [], subject: null });
        fixture.componentRef.setInput('goals', []);
        TestBed.tick();
        const http = TestBed.inject(HttpTestingController);
        const base = { entry_source: 'Direct', next_path: null, sessions: 5, completions: 0, conversion_rate: 0 };
        http.expectOne((req) => req.url.endsWith('/entry-journeys')).flush({
            rows: [
                { ...base, landing_path: '/pricing', median_duration_seconds: 135 },
                { ...base, landing_path: '/', median_duration_seconds: 0 },
                { ...base, landing_path: '/docs' }
            ]
        });
        const page = fixture.componentInstance;
        const cells = () => [...fixture.nativeElement.querySelectorAll('tr[data-row-key] td:last-child')].map((td) => td.textContent.trim());
        await vi.waitFor(() => expect(cells()).toEqual(['2m 15s', '0s', '—']));
        const column = page['columns']().find((item) => item.field === 'median_duration_seconds')!;
        expect(column.type).toBe('number');
        expect(page['rows']().map((row) => column.exportValue!(row))).toEqual(['2m 15s', '0s', '—']);
        http.verify();
    });
});
