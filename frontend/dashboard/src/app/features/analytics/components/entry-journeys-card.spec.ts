import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { vi } from 'vitest';
import en from '../../../../../public/i18n/en.json';
import { EntryJourneysCard } from './entry-journeys-card';

describe('EntryJourneysCard', () => {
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
