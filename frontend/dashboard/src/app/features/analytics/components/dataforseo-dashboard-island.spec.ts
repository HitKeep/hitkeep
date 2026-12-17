import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentRef } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { vi } from 'vitest';
import en from '../../../../../public/i18n/en.json';
import { DataForSEODashboardIsland } from './dataforseo-dashboard-island';

describe('DataForSEODashboardIsland', () => {
    let httpMock: HttpTestingController;

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [
                DataForSEODashboardIsland,
                TranslocoTestingModule.forRoot({
                    langs: { en },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }
                })
            ],
            providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([]), provideTranslocoLocale({ defaultLocale: 'en-US' })]
        });
        httpMock = TestBed.inject(HttpTestingController);
    });

    afterEach(() => httpMock.verify());

    it('renders nothing when no local DataForSEO data exists', () => {
        const fixture = TestBed.createComponent(DataForSEODashboardIsland);
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.detectChanges();
        httpMock.expectOne((r) => r.url.endsWith('/dataforseo/citations')).flush({ snapshots: [], truncated: false });
        httpMock.expectOne((r) => r.url.endsWith('/dataforseo/prompts')).flush({ prompts: [] });
        httpMock.expectOne((r) => r.url.endsWith('/dataforseo/keyword-volume')).flush({ items: [] });
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('[data-testid="dataforseo-dashboard-island"]')).toBeNull();
    });

    it('renders cited prompts, filters by activePath, emits pathSelected, and draws sparklines', () => {
        const fixture = TestBed.createComponent(DataForSEODashboardIsland);
        const ref: ComponentRef<DataForSEODashboardIsland> = fixture.componentRef;
        ref.setInput('siteId', 'site-1');
        const picked = vi.fn();
        fixture.componentInstance.pathSelected.subscribe(picked);
        fixture.detectChanges();

        httpMock
            .expectOne((r) => r.url.endsWith('/dataforseo/citations'))
            .flush({
                snapshots: [{ captured_at: '2026-12-15T10:00:00Z', platform: 'chat_gpt', location_code: 2840, language_code: 'en', no_data: false, mentions: 89, ai_search_volume: 12900 }],
                truncated: false
            });
        httpMock
            .expectOne((r) => r.url.endsWith('/dataforseo/prompts'))
            .flush({
                prompts: [
                    {
                        captured_at: '2026-12-15T10:00:00Z',
                        platform: 'chat_gpt',
                        location_code: 2840,
                        language_code: 'en',
                        question: 'Best self-hosted analytics?',
                        ai_search_volume: 3200,
                        cited_url: 'https://hitkeep.com/guides/vs/plausible/',
                        source_title: 'Compare'
                    },
                    {
                        captured_at: '2026-12-15T10:00:00Z',
                        platform: 'google',
                        location_code: 2840,
                        language_code: 'en',
                        question: 'Track AI bots?',
                        ai_search_volume: 1900,
                        cited_url: 'https://hitkeep.com/guides/ai-agents/',
                        source_title: 'AI Agents'
                    }
                ]
            });
        httpMock
            .expectOne((r) => r.url.endsWith('/dataforseo/keyword-volume'))
            .flush({
                items: [
                    {
                        keyword: 'self-hosted analytics',
                        location_code: 2840,
                        language_code: 'en',
                        ai_search_volume: 1450,
                        monthly: [
                            { year: 2026, month: 1, ai_search_volume: 750 },
                            { year: 2026, month: 11, ai_search_volume: 1450 }
                        ],
                        captured_at: '2026-12-15T10:00:00Z'
                    }
                ]
            });
        fixture.detectChanges();

        const el: HTMLElement = fixture.nativeElement;
        expect(el.textContent).toContain('Best self-hosted analytics?');
        expect(el.textContent).toContain('self-hosted analytics');
        expect(el.querySelector('svg polyline')).toBeTruthy();

        const pathBtn = Array.from(el.querySelectorAll('button')).find((b) => b.textContent?.trim() === '/guides/vs/plausible/')!;
        pathBtn.click();
        expect(picked).toHaveBeenCalledWith('/guides/vs/plausible/');

        ref.setInput('activePath', '/guides/ai-agents/');
        fixture.detectChanges();
        expect(el.textContent).toContain('Track AI bots?');
        expect(el.textContent).not.toContain('Best self-hosted analytics?');
    });

    it('renders split sections with empty CTA when connected without cached site data', () => {
        const fixture = TestBed.createComponent(DataForSEODashboardIsland);
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.componentRef.setInput('framed', false);
        fixture.componentRef.setInput('section', 'citations');
        fixture.componentRef.setInput('connected', true);
        fixture.detectChanges();

        httpMock.expectOne((r) => r.url.endsWith('/dataforseo/citations')).flush({ snapshots: [], truncated: false });
        httpMock.expectOne((r) => r.url.endsWith('/dataforseo/prompts')).flush({ prompts: [] });
        fixture.detectChanges();

        const section = fixture.nativeElement.querySelector('[data-testid="dataforseo-dashboard-citations"]');
        expect(section).toBeTruthy();
        expect(section.textContent).toContain(en.integration.dataforseo.island.citationsEmpty);
    });
});
