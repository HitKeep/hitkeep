import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { UserPreferencesService } from '@services/user-preferences.service';
import { MetricCardGroup } from './metric-card-group';

describe('MetricCardGroup', () => {
    let fixture: ComponentFixture<MetricCardGroup>;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                MetricCardGroup,
                TranslocoTestingModule.forRoot({
                    langs: { en: { aiAgents: { provenance: { hint: 'tracked {{tracked}} · logs {{fetched}}', badge: '+{{fetched}} logs' } } } },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US'
                    }
                })
            ]
        }).compileComponents();

        fixture = TestBed.createComponent(MetricCardGroup);
    });

    it('renders cards only for groups with metrics', () => {
        fixture.componentRef.setInput('tabs', [
            { id: 'content', label: 'Content', cards: [{ id: 'pages', title: 'Pages', data: [{ name: '/', value: 3 }] }] },
            { id: 'network', label: 'Network', cards: [] }
        ]);
        fixture.detectChanges();

        expect(fixture.debugElement.queryAll(By.css('p-card')).length).toBe(1);
        expect(fixture.debugElement.queryAll(By.css('[role="tab"]')).length).toBe(0);
        expect(fixture.nativeElement.textContent).toContain('Pages');
        expect(fixture.nativeElement.textContent).not.toContain('Network');
    });

    it('anchors the grid and every group card on a test id derived from the group', () => {
        fixture.componentRef.setInput('tabs', [
            { id: 'content', label: 'Content', cards: [{ id: 'pages', title: 'Pages', data: [{ name: '/', value: 3 }] }] },
            { id: 'network', label: 'Network', cards: [{ id: 'hosts', title: 'Hosts', data: [{ name: 'cdn', value: 1 }] }] }
        ]);
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('[data-testid="metric-card-group"]')).not.toBeNull();
        expect(fixture.debugElement.queryAll(By.css('p-card')).map((card) => card.nativeElement.getAttribute('data-testid'))).toEqual(['metric-card-group-content', 'metric-card-group-network']);
    });

    it('renders related metrics as tabs inside one card', () => {
        fixture.componentRef.setInput('tabs', [
            {
                id: 'location',
                label: 'Location',
                cards: [
                    { id: 'countries', title: 'Countries', data: [{ name: 'DE', value: 2 }] },
                    { id: 'cities', title: 'Cities', data: [{ name: 'Berlin', value: 1 }] }
                ]
            }
        ]);
        fixture.detectChanges();

        expect(fixture.debugElement.queryAll(By.css('p-card')).length).toBe(1);
        const tabs = fixture.debugElement.queryAll(By.css('[role="tab"]')).map((tab) => tab.nativeElement as HTMLButtonElement);
        const panel = fixture.nativeElement.querySelector('[role="tabpanel"]') as HTMLElement;
        expect(tabs).toHaveLength(2);
        expect(fixture.nativeElement.textContent).toContain('Location');
        expect(fixture.nativeElement.textContent).toContain('Countries');
        expect(panel.id).toBeTruthy();
        expect(tabs[0].id).not.toBe(tabs[1].id);
        expect(tabs.map((tab) => tab.getAttribute('aria-controls'))).toEqual([panel.id, panel.id]);
        expect(panel.getAttribute('aria-labelledby')).toBe(tabs[0].id);

        tabs[1].click();
        fixture.detectChanges();
        expect(tabs[1].getAttribute('aria-selected')).toBe('true');
        expect(panel.getAttribute('aria-labelledby')).toBe(tabs[1].id);
        expect(panel.textContent).toContain('Berlin');
    });

    it('renders uniform underline tabs for 4+ card groups and reveals the overflow menu when narrow', async () => {
        fixture.nativeElement.style.width = '220px';
        fixture.componentRef.setInput('tabs', [
            {
                id: 'content',
                label: 'Content',
                cards: [
                    { id: 'pages', title: 'Top pages', data: [{ name: '/', value: 10 }] },
                    { id: 'landing', title: 'Landing pages', data: [{ name: '/docs', value: 8 }] },
                    { id: 'exit', title: 'Exit pages', data: [{ name: '/pricing', value: 5 }] },
                    { id: 'time', title: 'Visible time (median)', data: [{ name: '/blog', value: 3 }] }
                ]
            }
        ]);
        fixture.detectChanges();
        await fixture.whenStable();

        expect(fixture.debugElement.queryAll(By.css('[role="tab"]')).length).toBe(4);
        let trigger: HTMLButtonElement | null = null;
        await vi.waitFor(() => {
            fixture.detectChanges();
            trigger = fixture.nativeElement.querySelector('[data-testid="metric-card-dim-trigger-content"]') as HTMLButtonElement | null;
            expect(trigger).not.toBeNull();
        });

        trigger!.click();
        fixture.detectChanges();
        const option = Array.from<HTMLElement>(document.body.querySelectorAll('.p-menu-item-link')).find((el) => el.textContent?.includes('Exit pages'));
        expect(option).toBeTruthy();
        option?.click();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('/pricing');
    });

    it('renders loading and empty metric cards through MetricList', () => {
        fixture.componentRef.setInput('tabs', [
            {
                id: 'audience',
                label: 'Audience',
                cards: [
                    { id: 'devices', title: 'Devices', data: [], isLoading: true },
                    { id: 'browsers', title: 'Browsers', data: [] }
                ]
            }
        ]);
        fixture.detectChanges();

        expect(fixture.debugElement.queryAll(By.css('p-skeleton')).length).toBeGreaterThan(0);

        const browserTab = fixture.debugElement.queryAll(By.css('[role="tab"]')).find((tab) => tab.nativeElement.textContent.includes('Browsers'));
        browserTab?.nativeElement.click();
        fixture.detectChanges();

        expect(fixture.debugElement.query(By.css('.metric-list__row--empty'))).not.toBeNull();
    });

    it('keeps inactive metrics in a tabbed card out of the DOM until selected', () => {
        fixture.componentRef.setInput('tabs', [
            {
                id: 'content',
                label: 'Content',
                cards: [
                    { id: 'pages', title: 'Pages', data: [{ name: '/', value: 3 }] },
                    { id: 'landing', title: 'Landing pages', data: [{ name: '/pricing', value: 2 }] }
                ]
            }
        ]);
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Pages');
        expect(fixture.nativeElement.textContent).not.toContain('/pricing');

        const landingTab = fixture.debugElement.queryAll(By.css('[role="tab"]')).find((tab) => tab.nativeElement.textContent.includes('Landing pages'));
        landingTab?.nativeElement.click();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('/pricing');
    });

    it('falls back to the first available metric when the selected metric disappears', () => {
        fixture.componentRef.setInput('tabs', [
            {
                id: 'content',
                label: 'Content',
                cards: [
                    { id: 'pages', title: 'Pages', data: [{ name: '/', value: 3 }] },
                    { id: 'landing', title: 'Landing pages', data: [{ name: '/pricing', value: 2 }] }
                ]
            }
        ]);
        fixture.detectChanges();

        const landingTab = fixture.debugElement.queryAll(By.css('[role="tab"]')).find((tab) => tab.nativeElement.textContent.includes('Landing pages'));
        landingTab?.nativeElement.click();
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('/pricing');

        fixture.componentRef.setInput('tabs', [
            {
                id: 'content',
                label: 'Content',
                cards: [{ id: 'pages', title: 'Pages', data: [{ name: '/', value: 3 }] }]
            }
        ]);
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Pages');
        expect(fixture.nativeElement.textContent).not.toContain('/pricing');
    });

    it('passes the provenance flag through to single and tabbed metric lists', () => {
        fixture.componentRef.setInput('tabs', [
            {
                id: 'ai-activity',
                label: 'AI activity',
                cards: [
                    { id: 'agents', title: 'AI agents', data: [{ name: 'GPTBot', value: 50, tracked_hits: 10, fetch_count: 40 }], showProvenance: true },
                    { id: 'paths', title: 'Pages crawled', data: [{ name: '/docs', value: 10, tracked_hits: 2, fetch_count: 8 }], showProvenance: true }
                ]
            },
            {
                id: 'plain',
                label: 'Plain',
                cards: [{ id: 'devices', title: 'Devices', data: [{ name: 'Desktop', value: 3, tracked_hits: 3, fetch_count: 1 }] }]
            }
        ]);
        fixture.detectChanges();

        const hints = fixture.debugElement.queryAll(By.css('.metric-list__provenance'));
        expect(hints.length).toBe(1);
        expect(hints[0].nativeElement.textContent.trim()).toBe('+40 logs');
        expect(hints[0].nativeElement.getAttribute('title')).toBe('tracked 10 · logs 40');

        const pathsTab = fixture.debugElement.queryAll(By.css('[role="tab"]')).find((tab) => tab.nativeElement.textContent.includes('Pages crawled'));
        pathsTab?.nativeElement.click();
        fixture.detectChanges();

        expect(fixture.debugElement.queryAll(By.css('.metric-list__provenance')).map((hint) => hint.nativeElement.textContent.trim())).toContain('+8 logs');
    });

    it('passes the share-column flag through per card and keeps it on by default', () => {
        fixture.componentRef.setInput('tabs', [
            {
                id: 'correlation',
                label: 'Correlation breakdowns',
                cards: [
                    { id: 'citation-yield', title: 'AI referral visits by path', data: [{ name: '/docs', value: 6 }], showShare: false },
                    { id: 'opportunity-pages', title: 'Opportunity pages', data: [{ name: '/pricing', value: 30 }], showShare: false }
                ]
            },
            {
                id: 'plain',
                label: 'Plain',
                cards: [{ id: 'devices', title: 'Devices', data: [{ name: 'Desktop', value: 3 }] }]
            }
        ]);
        fixture.detectChanges();

        // Only the plain group keeps a share column; the correlation cards drop it.
        const shares = fixture.debugElement.queryAll(By.css('.metric-list__share'));
        expect(shares.length).toBe(1);
        expect(shares[0].nativeElement.textContent.trim()).toBe('100%');
    });

    it('emits normalized row click events', () => {
        const emitted: unknown[] = [];
        fixture.componentInstance.rowClicked.subscribe((event) => emitted.push(event));
        fixture.componentRef.setInput('tabs', [
            {
                id: 'location',
                label: 'Location',
                cards: [
                    {
                        id: 'countries',
                        title: 'Countries',
                        data: [{ name: 'DE', value: 2 }],
                        isRowClickable: true,
                        filterType: 'country'
                    }
                ]
            }
        ]);
        fixture.detectChanges();

        fixture.debugElement.query(By.css('.metric-list__row')).nativeElement.click();

        expect(emitted).toEqual([
            {
                tabId: 'location',
                cardId: 'countries',
                filterType: 'country',
                metric: { name: 'DE', value: 2 }
            }
        ]);
    });

    it('renders the active card action in the card footer and emits it', () => {
        const emitted: unknown[] = [];
        fixture.componentInstance.actionClicked.subscribe((event) => emitted.push(event));
        fixture.componentRef.setInput('tabs', [
            {
                id: 'conversions',
                label: 'Conversions',
                cards: [
                    { id: 'goals', title: 'Goals', data: [], actionId: 'goal', actionLabel: 'Create goal' },
                    { id: 'funnels', title: 'Funnels', data: [], actionId: 'funnel', actionLabel: 'Create funnel' }
                ]
            }
        ]);
        fixture.detectChanges();

        const action = fixture.nativeElement.querySelector('[data-testid="metric-card-action-goals"]') as HTMLButtonElement;
        expect(action.textContent).toContain('Create goal');
        action.click();

        expect(emitted).toEqual([{ tabId: 'conversions', cardId: 'goals', actionId: 'goal' }]);

        const funnelTab = fixture.debugElement.queryAll(By.css('[role="tab"]')).find((tab) => tab.nativeElement.textContent.includes('Funnels'));
        funnelTab?.nativeElement.click();
        fixture.detectChanges();

        expect((fixture.nativeElement.querySelector('[data-testid="metric-card-action-funnels"]') as HTMLButtonElement).textContent).toContain('Create funnel');
    });
});

describe('MetricCardGroup per-profile card ordering', () => {
    let fixture: ComponentFixture<MetricCardGroup>;
    let httpMock: HttpTestingController;
    let prefs: UserPreferencesService;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                MetricCardGroup,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: {
                                cardLayout: {
                                    dragTooltip: 'Drag to reorder',
                                    dragAria: 'Reorder {{card}}',
                                    reset: 'Reset layout',
                                    moved: 'Moved {{card}} to {{position}} of {{total}}',
                                    resetDone: 'Reset',
                                    saveError: 'Save failed',
                                    width: 'Card width',
                                    spanThird: '1/3 width',
                                    spanHalf: '1/2 width',
                                    spanTwoThirds: '2/3 width',
                                    spanFull: 'Full width',
                                    resizeTooltip: 'Click or drag to resize',
                                    resizeAria: 'Resize {{card}} ({{size}})',
                                    resized: 'Resized {{card}} to {{size}}'
                                }
                            }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
                    preloadLangs: true
                })
            ],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: { en: 'en-US', 'en-US': 'en-US' }
                })
            ]
        }).compileComponents();

        httpMock = TestBed.inject(HttpTestingController);
        prefs = TestBed.inject(UserPreferencesService);
        fixture = TestBed.createComponent(MetricCardGroup);
    });

    afterEach(() => {
        httpMock.verify();
    });

    it('applies saved per-profile order, supports keyboard reordering, and resets', () => {
        prefs.applyPreferences({ default_locale: 'en', metric_card_orders: { dashboard: ['ai', 'content'] } });
        fixture.componentRef.setInput('layoutKey', 'dashboard');
        fixture.componentRef.setInput('tabs', [
            { id: 'content', label: 'Content', cards: [{ id: 'pages', title: 'Pages', data: [{ name: '/', value: 3 }] }] },
            { id: 'acquisition', label: 'Acquisition', cards: [{ id: 'sources', title: 'Sources', data: [{ name: 'Direct', value: 2 }] }] },
            { id: 'ai', label: 'AI', cards: [{ id: 'agents', title: 'Agents', data: [{ name: 'GPTBot', value: 1 }] }] }
        ]);
        fixture.detectChanges();

        const cardIds = () => fixture.debugElement.queryAll(By.css('p-card')).map((el) => el.nativeElement.getAttribute('data-testid'));
        expect(cardIds()).toEqual(['metric-card-group-ai', 'metric-card-group-content', 'metric-card-group-acquisition']);

        // Move 'ai' right via ArrowRight on its drag handle.
        const handle = fixture.nativeElement.querySelector('[data-testid="metric-card-drag-handle-ai"]') as HTMLButtonElement;
        handle.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
        fixture.detectChanges();

        expect(cardIds()).toEqual(['metric-card-group-content', 'metric-card-group-ai', 'metric-card-group-acquisition']);
        const put = httpMock.expectOne({ method: 'PUT', url: '/api/user/preferences' });
        expect(put.request.body).toEqual({ metric_card_orders: { dashboard: ['content', 'ai', 'acquisition'] } });
        put.flush({ default_locale: 'en', metric_card_orders: { dashboard: ['content', 'ai', 'acquisition'] } });
        fixture.detectChanges();

        // Click reset to return to default order.
        const resetBtn = fixture.nativeElement.querySelector('[data-testid="metric-card-reset-order"]') as HTMLButtonElement;
        expect(resetBtn).not.toBeNull();
        resetBtn.click();
        fixture.detectChanges();

        expect(cardIds()).toEqual(['metric-card-group-content', 'metric-card-group-acquisition', 'metric-card-group-ai']);
        const resetPut = httpMock.expectOne({ method: 'PUT', url: '/api/user/preferences' });
        expect(resetPut.request.body).toEqual({ metric_card_orders: { dashboard: [] }, metric_card_spans: { dashboard: {} } });
        resetPut.flush({ default_locale: 'en' });
    });

    it('applies saved Bento card spans, respects minSpan, and saves keyboard resize changes', () => {
        prefs.applyPreferences({ default_locale: 'en', metric_card_spans: { dashboard: { 'latest-hits': 2, content: 3 } } });
        fixture.componentRef.setInput('layoutKey', 'dashboard');
        fixture.componentRef.setInput('tabs', [
            { id: 'content', label: 'Content', cards: [{ id: 'pages', title: 'Pages', data: [{ name: '/', value: 3 }] }] },
            { id: 'latest-hits', label: 'Latest hits', defaultSpan: 6, minSpan: 3, autoHeight: true, cards: [{ id: 'latest-hits', title: 'Latest hits', data: [{ name: '/', value: 1 }] }] }
        ]);
        fixture.detectChanges();

        const items = () => fixture.debugElement.queryAll(By.css('.metric-card-group__item'));
        expect(items()[0].nativeElement.className).toContain('metric-card-group__item--span-3');
        // Clamped from saved 2 up to minSpan 3 for latest-hits.
        expect(items()[1].nativeElement.className).toContain('metric-card-group__item--span-3');

        const resizeHandle = fixture.nativeElement.querySelector('[data-testid="metric-card-resize-handle-content"]') as HTMLButtonElement;
        resizeHandle.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
        fixture.detectChanges();

        expect(items()[0].nativeElement.className).toContain('metric-card-group__item--span-4');
        const put = httpMock.expectOne({ method: 'PUT', url: '/api/user/preferences' });
        expect(put.request.body).toEqual({ metric_card_spans: { dashboard: { 'latest-hits': 2, content: 4 } } });
        put.flush({ default_locale: 'en', metric_card_spans: { dashboard: { 'latest-hits': 2, content: 4 } } });
    });
});
