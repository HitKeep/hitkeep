import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import type { Site } from '@models/analytics.types';
import { NavigationNoticeService } from '@services/navigation-notice.service';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { OpportunitiesPage } from './opportunities';
import { SiteService } from '@features/sites/services/site.service';
import { PermissionService, UserPermissions } from '@services/permission.service';
import { ShareService } from '@services/share.service';
import en from '../../../../public/i18n/en.json';

describe('OpportunitiesPage', () => {
    let fixture: ComponentFixture<OpportunitiesPage>;
    let httpMock: HttpTestingController;
    let permissions: PermissionService;
    let shareService: ShareService;
    let transloco: TranslocoService;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                OpportunitiesPage,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            nav: { opportunities: 'Opportunities' },
                            searchConsole: { sections: { topQueries: 'Top queries' } },
                            common: {
                                loadingSiteData: 'Loading site data...',
                                noSiteSelected: 'No site selected',
                                selectDateRange: 'Select date range',
                                actions: { apply: 'Apply', cancel: 'Cancel', retry: 'Retry' },
                                timeRanges: {
                                    today: 'Today',
                                    todayShort: 'Today',
                                    yesterday: 'Yesterday',
                                    yesterdayShort: 'Yesterday',
                                    lastMinute: 'Last minute',
                                    lastMinutes: 'Last {{count}} minutes',
                                    lastHour: 'Last hour',
                                    lastHours: 'Last {{count}} hours',
                                    lastDay: 'Last day',
                                    lastDays: 'Last {{count}} days',
                                    lastYear: 'Last year',
                                    lastYearShort: '1y',
                                    allRanges: 'All ranges',
                                    customRange: 'Custom range',
                                    customShort: 'Custom',
                                    customRangeSummary: '{{start}} - {{end}}'
                                }
                            },
                            opportunities: {
                                observation: {
                                    search: en.opportunities.observation.search,
                                    observed: 'Measured {{period}} UTC',
                                    no_signal: 'No signal for {{period}} UTC. Showing earlier data.',
                                    incomplete: 'Incomplete data for {{period}} UTC. Showing earlier data.',
                                    previous: '{{count}} previous pageviews during {{period}} UTC'
                                },
                                filters: {
                                    ariaLabel: 'Opportunity filters',
                                    typeTitle: 'Type',
                                    statusTitle: 'Status',
                                    types: {
                                        all: 'All',
                                        conversion: 'Conversion',
                                        traffic: 'Traffic',
                                        performance: 'Performance',
                                        ai: 'AI visibility',
                                        search: 'Search',
                                        setup: 'Setup'
                                    },
                                    statuses: {
                                        all: 'All',
                                        new: 'New',
                                        saved: 'Saved',
                                        done: 'Done',
                                        dismissed: 'Dismissed'
                                    }
                                },
                                confidence: { high: 'High confidence', medium: 'Medium confidence' },
                                actions: {
                                    generate: 'Refresh opportunities',
                                    generating: 'Refreshing',
                                    save: 'Save',
                                    inspect: 'Inspect',
                                    markDone: 'Mark done',
                                    dismiss: 'Dismiss'
                                },
                                errors: {
                                    load: 'Could not load opportunities.',
                                    generate: 'Could not refresh opportunities.',
                                    status: 'Could not update opportunity.'
                                },
                                inbox: {
                                    ariaLabel: 'Opportunity inbox',
                                    title: 'Opportunity inbox',
                                    subtitle: '{{count}} ranked suggestions'
                                },
                                impact: {
                                    qualifiedVisits: 'qualified visits',
                                    conversionLift: 'conversion lift',
                                    searchClicks: 'search clicks',
                                    blindSpots: 'tracking blind spots',
                                    ai_touched_pages: 'AI-touched pages',
                                    pageviews_to_route: 'pageviews to route',
                                    tracked_conversion_events: 'tracked conversion events',
                                    conversion_events_to_measure: 'conversion events to measure',
                                    funnel_steps_to_measure: 'funnel steps to measure',
                                    web_vitals_samples: 'Web Vitals samples'
                                },
                                routes: {
                                    checkout: 'Site-wide checkout',
                                    path: '{{path}}',
                                    source: '{{source}}',
                                    web_vitals: 'Web Vitals: {{metric}} on {{path}}',
                                    event: 'Event: {{event_name}}',
                                    funnel: 'Funnel: {{start_path}}',
                                    tracker: '{{asset}}'
                                },
                                evidence: {
                                    checkout_starts: 'Checkout starts',
                                    orders: 'Orders',
                                    checkout_conversion_rate: 'Checkout conversion',
                                    checkout_conversion_rate_detail: 'The checkout rate is {{rate}} below target',
                                    ai_requests: 'AI crawler requests',
                                    ai_paths: 'Unique crawled paths',
                                    top_ai_path: 'Top AI path',
                                    ai_referrals: 'AI referral visits',
                                    ai_path_pageviews: 'Pageviews on AI-touched path',
                                    pageviews: 'Pageviews',
                                    sessions: 'Sessions',
                                    top_source: 'Top source',
                                    source_hits: 'Pageviews from source',
                                    total_pageviews: 'Total pageviews',
                                    tracked_events: 'Tracked events',
                                    suggested_goal_event: 'Suggested goal event',
                                    suggested_goal_event_count: 'Observed event count',
                                    suggested_funnel_start: 'Suggested funnel start',
                                    suggested_funnel_start_pageviews: 'Start pageviews',
                                    suggested_funnel_conversion_event: 'Suggested conversion step',
                                    suggested_funnel_event_count: 'Observed conversion events',
                                    web_vital_metric: 'Web Vital metric',
                                    web_vital_p75: 'p75 value',
                                    web_vital_rating: 'Rating',
                                    web_vital_samples: 'Samples',
                                    web_vital_poor_samples: 'Poor samples',
                                    web_vital_top_page: 'Slowest page',
                                    web_vital_top_page_p75: 'Slowest page p75'
                                },
                                catalog: {
                                    checkout_conversion: {
                                        title: 'Review checkout drop-off',
                                        summary: 'Checkout starts are converting at {{conversion_rate}} across {{checkout_starts}} starts.',
                                        action: 'Inspect checkout friction before adding more traffic.',
                                        digest: 'Checkout conversion is {{conversion_rate}}.'
                                    },
                                    ai_visibility: {
                                        title: 'Review AI crawler attention',
                                        summary: 'AI assistants requested {{requests}} pages; the strongest path is {{top_path}}.',
                                        action: 'Strengthen the crawled page with clearer answers and conversion context.',
                                        digest: 'AI crawlers focused on {{top_path}}.'
                                    },
                                    traffic_quality: {
                                        title: 'Pageviews from {{source}}',
                                        summary: '{{source}} accounts for {{share_pct}}% of pageviews ({{source_hits}} of {{total_pageviews}}).',
                                        action: 'See where visitors from {{source}} land.',
                                        digest: 'Pageviews from {{source}}.'
                                    },
                                    web_vitals_performance: {
                                        title: 'Review {{metric}} performance on {{path}}',
                                        summary: '{{metric}} p75 is {{p75}} with a {{rating}} rating across {{samples}} samples.',
                                        action: 'Prioritize the slowest page before it drags more visitor sessions into poor Web Vitals.',
                                        digest: '{{metric}} p75 is {{p75}} on {{path}}.'
                                    },
                                    setup_goal_suggestion: {
                                        title: 'Create a goal for {{event_name}}',
                                        summary: '{{event_name}} fired {{event_count}} times, but it is not saved as a goal yet.',
                                        action: 'Create an event goal with value {{goal_value}} so HitKeep can rank conversion opportunities around it.',
                                        digest: '{{event_name}} should become a goal.'
                                    },
                                    setup_funnel_suggestion: {
                                        title: 'Create a funnel from {{start_path}} to {{conversion_event}}',
                                        summary: '{{start_path}} has traffic and {{conversion_event}} fired {{event_count}} times, but those steps are not saved as a funnel yet.',
                                        action: 'Create a {{step_count}}-step funnel for {{funnel_steps}} so HitKeep can monitor drop-off before the conversion.',
                                        digest: '{{start_path}} to {{conversion_event}} should become a funnel.'
                                    },
                                    tracking_setup: {
                                        title: 'Collect enough signal for recommendations',
                                        summary: 'Add conversion events so opportunities can be ranked.',
                                        action: 'Verify the tracker and add one conversion event.',
                                        digest: 'Tracking needs more signal.'
                                    }
                                },
                                aiStatus: {
                                    disabled: 'AI disabled',
                                    disabledHint: 'Saved opportunities remain available. HitKeep can refresh them from site data without AI.',
                                    selfHosted: 'Self-hosted AI: {{provider}} {{model}}',
                                    cloudManaged: 'Cloud-managed AI',
                                    notConfigured: 'AI not configured',
                                    notConfiguredHint: 'HitKeep can refresh opportunities from site data without an AI provider.',
                                    budgetExhaustedHint: 'The AI request or token limit has been reached for this period. HitKeep can still refresh opportunities from site data.',
                                    providerUnknown: 'provider unknown',
                                    modelUnknown: 'model unknown'
                                },
                                card: { priority: 'Priority' },
                                detail: {
                                    estimatedImpact: 'Estimated impact',
                                    priorityScore: 'Priority score',
                                    priorityHint: 'Evidence weighted',
                                    why: 'Why this matters',
                                    nextBestAction: 'Next best action',
                                    readOnly: 'You have read-only access.'
                                },
                                empty: {
                                    title: 'No opportunities match this view',
                                    body: 'Try a different type or status filter.'
                                },
                                noSiteDescription: 'Select a site to view opportunities.',
                                items: {
                                    mobileCheckout: {
                                        title: 'Fix the mobile checkout leak',
                                        summary: 'Mobile Safari checkout starts rose, but purchases are flat.',
                                        action: 'Review the mobile checkout step first.',
                                        evidence: ['Mobile conversion is down', 'Safari is the biggest segment', 'Pricing traffic is healthy'],
                                        plan: ['Replay the path', 'Shorten the form', 'Make payment errors visible']
                                    },
                                    aiPricing: {
                                        title: 'Review AI attention on pricing',
                                        summary: 'AI crawlers keep hitting pricing, but referral visits lag.',
                                        action: 'Add comparison copy above the pricing CTA.',
                                        evidence: ['Pricing has AI fetches', 'AI referrals convert well', 'No comparison section exists'],
                                        plan: ['Add AI-friendly answer copy', 'Add comparison schema', 'Link docs to pricing']
                                    },
                                    sourceAmplifier: {
                                        title: 'Review the source with clear engagement',
                                        summary: 'Google CPC has enough traffic to inspect landing paths.',
                                        action: 'Compare its landing paths against configured goals.',
                                        evidence: ['High traffic share', 'Tracked sessions exist', 'Goal setup is available'],
                                        plan: ['Review landing paths', 'Check goal coverage', 'Tag follow-up campaigns']
                                    },
                                    searchCtr: {
                                        title: 'Recover clicks from a high-impression comparison page',
                                        summary: 'The page ranks, but the snippet underperforms.',
                                        action: 'Rewrite the title around the buyer question.',
                                        evidence: ['Many impressions', 'Low CTR', 'Good conversion after click'],
                                        plan: ['Rewrite title', 'Add proof in intro', 'Submit for reindexing']
                                    },
                                    downloadTracking: {
                                        title: 'Enable download and outbound tracking',
                                        summary: 'Important buyer actions are still invisible.',
                                        action: 'Turn on automatic download and outbound tracking.',
                                        evidence: ['Docs downloads exist', 'No download events yet', 'Outbound clicks are unmeasured'],
                                        plan: ['Enable tracker option', 'Verify events', 'Create a download goal']
                                    }
                                }
                            }
                        },
                        de: {
                            nav: { opportunities: 'Chancen' },
                            common: {
                                loadingSiteData: 'Seitendaten werden geladen...',
                                noSiteSelected: 'Keine Website ausgewählt',
                                selectDateRange: 'Zeitraum auswählen',
                                actions: { apply: 'Anwenden', cancel: 'Abbrechen' },
                                timeRanges: {
                                    today: 'Heute',
                                    todayShort: 'Heute',
                                    yesterday: 'Gestern',
                                    yesterdayShort: 'Gestern',
                                    lastMinute: 'Letzte Minute',
                                    lastMinutes: 'Letzte {{count}} Minuten',
                                    lastHour: 'Letzte Stunde',
                                    lastHours: 'Letzte {{count}} Stunden',
                                    lastDay: 'Letzter Tag',
                                    lastDays: 'Letzte {{count}} Tage',
                                    lastYear: 'Letztes Jahr',
                                    lastYearShort: '1J',
                                    allRanges: 'Zeiträume',
                                    customRange: 'Eigener Zeitraum',
                                    customShort: 'Eigener',
                                    customRangeSummary: '{{start}} - {{end}}'
                                }
                            },
                            opportunities: {
                                filters: {
                                    ariaLabel: 'Opportunity-Filter',
                                    typeTitle: 'Typ',
                                    statusTitle: 'Status',
                                    types: {
                                        all: 'Alle',
                                        conversion: 'Conversion',
                                        traffic: 'Traffic',
                                        performance: 'Performance',
                                        ai: 'KI-Sichtbarkeit',
                                        search: 'Suche',
                                        setup: 'Setup'
                                    },
                                    statuses: {
                                        all: 'Alle',
                                        new: 'Neu',
                                        saved: 'Gespeichert',
                                        done: 'Erledigt',
                                        dismissed: 'Verworfen'
                                    }
                                },
                                confidence: { high: 'Hohe Sicherheit', medium: 'Mittlere Sicherheit' },
                                actions: {
                                    generate: 'Chancen aktualisieren',
                                    generating: 'Aktualisieren',
                                    save: 'Speichern',
                                    inspect: 'Prüfen',
                                    markDone: 'Als erledigt markieren',
                                    dismiss: 'Verwerfen'
                                },
                                errors: {
                                    load: 'Chancen konnten nicht geladen werden.',
                                    generate: 'Chancen konnten nicht aktualisiert werden.',
                                    status: 'Chance konnte nicht aktualisiert werden.'
                                },
                                inbox: {
                                    ariaLabel: 'Chancen-Posteingang',
                                    title: 'Chancen-Posteingang',
                                    subtitle: '{{count}} priorisierte Hinweise'
                                },
                                impact: {
                                    ai_touched_pages: 'KI-berührte Seiten',
                                    pageviews_to_route: 'Seitenaufrufe zum Routen',
                                    tracked_conversion_events: 'erfasste Conversion-Ereignisse',
                                    web_vitals_samples: 'Web-Vitals-Samples'
                                },
                                routes: {
                                    checkout: 'Checkout auf der gesamten Website',
                                    path: '{{path}}',
                                    source: '{{source}}',
                                    web_vitals: 'Web Vitals: {{metric}} auf {{path}}',
                                    tracker: '{{asset}}'
                                },
                                evidence: {
                                    checkout_starts: 'Checkout-Starts',
                                    orders: 'Bestellungen',
                                    checkout_conversion_rate: 'Checkout-Conversion',
                                    checkout_conversion_rate_detail: 'Die Checkout-Rate liegt {{rate}} unter dem Ziel',
                                    ai_requests: 'KI-Crawler-Anfragen',
                                    ai_paths: 'Einzigartige gecrawlte Pfade',
                                    top_ai_path: 'Wichtigster KI-Pfad',
                                    ai_referrals: 'Seitenaufrufe über KI-Verweise',
                                    ai_path_pageviews: 'Seitenaufrufe auf KI-berührtem Pfad',
                                    pageviews: 'Seitenaufrufe',
                                    sessions: 'Sitzungen',
                                    top_source: 'Wichtigste Quelle',
                                    source_hits: 'Seitenaufrufe aus der Quelle',
                                    total_pageviews: 'Gesamte Seitenaufrufe',
                                    tracked_events: 'Erfasste Ereignisse',
                                    web_vital_metric: 'Web-Vital-Metrik',
                                    web_vital_p75: 'p75-Wert',
                                    web_vital_rating: 'Bewertung',
                                    web_vital_samples: 'Samples',
                                    web_vital_poor_samples: 'Schlechte Samples',
                                    web_vital_top_page: 'Langsamste Seite',
                                    web_vital_top_page_p75: 'p75 der langsamsten Seite'
                                },
                                catalog: {
                                    checkout_conversion: {
                                        title: 'Checkout-Abbruch prüfen',
                                        summary: 'Checkout-Starts konvertieren mit {{conversion_rate}} bei {{checkout_starts}} Starts.',
                                        action: 'Prüfe Checkout-Reibung, bevor du mehr Traffic einkaufst.',
                                        digest: 'Checkout-Conversion liegt bei {{conversion_rate}}.'
                                    },
                                    ai_visibility: {
                                        title: 'KI-Crawler-Aufmerksamkeit prüfen',
                                        summary: 'KI-Assistenten haben {{requests}} Seiten angefragt; der stärkste Pfad ist {{top_path}}.',
                                        action: 'Stärke die gecrawlte Seite mit klareren Antworten und Conversion-Kontext.',
                                        digest: 'KI-Crawler konzentrieren sich auf {{top_path}}.'
                                    },
                                    traffic_quality: {
                                        title: 'Seitenaufrufe über {{source}}',
                                        summary: '{{share_pct}} % der Seitenaufrufe kommen über {{source}} ({{source_hits}} von {{total_pageviews}}).',
                                        action: 'Einstiegsseiten für {{source}} ansehen.',
                                        digest: 'Seitenaufrufe über {{source}}.'
                                    },
                                    web_vitals_performance: {
                                        title: '{{metric}}-Performance auf {{path}} prüfen',
                                        summary: '{{metric}} p75 liegt bei {{p75}} mit Bewertung {{rating}} über {{samples}} Samples.',
                                        action: 'Priorisiere die langsamste Seite, bevor mehr Sitzungen in schlechte Web Vitals laufen.',
                                        digest: '{{metric}} p75 liegt bei {{p75}} auf {{path}}.'
                                    },
                                    tracking_setup: {
                                        title: 'Genug Signal für Empfehlungen sammeln',
                                        summary: 'Füge Conversion-Ereignisse hinzu, damit Chancen priorisiert werden können.',
                                        action: 'Prüfe den Tracker und füge ein Conversion-Ereignis hinzu.',
                                        digest: 'Das Tracking braucht mehr Signal.'
                                    }
                                },
                                aiStatus: {
                                    disabled: 'KI deaktiviert',
                                    disabledHint: 'Gespeicherte Chancen bleiben sichtbar. HitKeep kann sie auch ohne KI anhand der Website-Daten aktualisieren.',
                                    selfHosted: 'Selbst gehostete KI: {{provider}} {{model}}',
                                    cloudManaged: 'Cloud-verwaltete KI',
                                    notConfigured: 'KI nicht konfiguriert',
                                    notConfiguredHint: 'HitKeep kann Chancen auch ohne KI-Anbieter anhand der Website-Daten aktualisieren.',
                                    budgetExhaustedHint: 'Das Limit für KI-Anfragen oder Tokens ist für diesen Zeitraum erreicht. HitKeep kann Chancen weiterhin anhand der Website-Daten aktualisieren.',
                                    providerUnknown: 'Anbieter unbekannt',
                                    modelUnknown: 'Modell unbekannt'
                                },
                                card: { priority: 'Priorität' },
                                detail: {
                                    estimatedImpact: 'Geschätzter Effekt',
                                    priorityScore: 'Prioritätsscore',
                                    priorityHint: 'Nach Evidenz gewichtet',
                                    why: 'Warum das wichtig ist',
                                    nextBestAction: 'Nächste beste Aktion',
                                    readOnly: 'Du hast nur Lesezugriff.'
                                },
                                empty: {
                                    title: 'Keine Chancen für diese Ansicht',
                                    body: 'Wähle einen anderen Typ oder Status.'
                                },
                                noSiteDescription: 'Wähle eine Website aus, um Chancen zu sehen.'
                            }
                        }
                    },
                    translocoConfig: {
                        availableLangs: ['en', 'de'],
                        defaultLang: 'en'
                    }
                })
            ],
            providers: [
                provideRouter([
                    { path: 'opportunities', component: OpportunitiesPage },
                    { path: 'overview', children: [] }
                ]),
                provideHttpClient(),
                provideHttpClientTesting(),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US'
                    }
                }),
                {
                    provide: SiteService,
                    useFactory: () => {
                        const first = { id: 'site-1', domain: 'example.com', user_id: 'user', created_at: '2026-01-01T00:00:00Z' };
                        const activeSite = signal<Site | null>(first);
                        return {
                            activeSite,
                            sites: signal([first, { ...first, id: 'site-2', domain: 'two.example' }]),
                            selectSite: (site: Site) => activeSite.set(site),
                            isLoading: signal(false)
                        };
                    }
                }
            ]
        }).compileComponents();

        httpMock = TestBed.inject(HttpTestingController);
        permissions = TestBed.inject(PermissionService);
        shareService = TestBed.inject(ShareService);
        shareService.clear();
        transloco = TestBed.inject(TranslocoService);
    });

    afterEach(() => {
        httpMock.verify();
        document.documentElement.classList.remove('p-dark');
        for (const property of ['--p-content-background', '--p-content-border-color', '--p-content-hover-background', '--p-surface-0', '--p-surface-card', '--p-surface-200']) {
            document.documentElement.style.removeProperty(property);
        }
    });

    it('renders the opportunity inbox without promotional or money positioning', () => {
        renderDashboard();

        expect(fixture.nativeElement.querySelector('.opportunities-brief')).toBeNull();
        expect(fixture.nativeElement.querySelector('.opportunities-kpis')).toBeNull();
        expect(fixture.nativeElement.textContent).not.toContain('Evidence-backed recommendations');
        expect(fixture.nativeElement.textContent).not.toContain('Prioritized recommendations');
        expect(fixture.nativeElement.textContent).toContain('Review checkout drop-off');
        expect(fixture.nativeElement.textContent).toContain('Checkout starts are converting at 42%');
        expect(fixture.nativeElement.textContent).not.toContain('API should not render me');
        expect(fixture.nativeElement.textContent).not.toContain('$8,500');
        expect(fixture.nativeElement.textContent).not.toContain('Upside');
    });

    it('links search scenarios to queries only for authenticated site viewers', () => {
        renderDashboard({ opportunities: [buildOpportunity({ kind: 'search' })] });
        const link = () => fixture.nativeElement.querySelector('.opportunity-card a');
        expect(fixture.nativeElement.querySelector('.opportunity-card small').textContent).toBe(en.opportunities.observation.search.coverage);
        expect(link().getAttribute('href')).toBe('/search-console?tab=explore');
        expect(link().textContent).toContain('Top queries');
        shareService.setToken('share-token');
        fixture.detectChanges();
        flushList([buildOpportunity({ kind: 'search' })], 'share-token');
        fixture.detectChanges();
        expect(link()).toBeNull();
    });

    it('shows requested Search Console days without claiming complete coverage or shifting the report date', () => {
        const observation = { state: 'observed', from: '2026-05-01T17:15:00-07:00', to: '2026-05-02T01:00:00Z' };
        renderDashboard({ opportunities: [buildOpportunity({ kind: 'search', observation })] });

        const card = fixture.nativeElement.querySelector('.opportunity-card');
        expect(card.querySelector('small').textContent).toBe('Requested dates May 2, 2026. Search Console uses Pacific time. Some days may be missing.');
        expect(card.querySelector('a').getAttribute('href')).toBe('/search-console?tab=performance&from=2026-05-02&to=2026-05-02');
    });

    it('identifies earlier search requests only when known and avoids repeating the same calendar dates', () => {
        const check = { from: '2026-05-02T00:00:00Z', to: '2026-05-02T23:59:59Z' };
        const earlier = { from: '2026-05-01T00:00:00Z', to: '2026-05-01T23:59:59Z' };
        const sameDay = { ...check, from: '2026-05-02T01:00:00Z' };
        renderDashboard({
            opportunities: [
                buildOpportunity({ id: 'prior', kind: 'search', observation: { ...check, state: 'no_signal', last_observed: earlier } }),
                buildOpportunity({ id: 'retry', kind: 'search', observation: { ...check, state: 'incomplete', last_observed: sameDay } }),
                buildOpportunity({ id: 'unknown', kind: 'search', observation: { ...check, state: 'incomplete' } })
            ]
        });

        const [prior, retry, unknown] = fixture.nativeElement.querySelectorAll('.opportunity-card');
        expect(prior.textContent).toContain('No signal in the imported data for May 2, 2026. Showing earlier results. Earlier request for May 1, 2026.');
        expect(prior.querySelector('a').getAttribute('href')).toBe('/search-console?tab=performance&from=2026-05-01&to=2026-05-01');
        for (const card of [retry, unknown]) {
            expect(card.querySelector('small').textContent).toBe(`Could not check May 2, 2026. Showing earlier results. ${en.opportunities.observation.search.coverage}`);
        }
        expect(unknown.querySelector('a').getAttribute('href')).toBe('/search-console?tab=explore');
    });

    it('uses dark-mode content surfaces for the inbox cards and filter rail', () => {
        document.documentElement.classList.add('p-dark');
        document.documentElement.style.setProperty('--p-content-background', 'rgb(24, 24, 27)');
        document.documentElement.style.setProperty('--p-content-border-color', 'rgb(63, 63, 70)');
        document.documentElement.style.setProperty('--p-content-hover-background', 'rgb(39, 39, 42)');
        document.documentElement.style.setProperty('--p-surface-0', 'rgb(255, 255, 255)');
        document.documentElement.style.setProperty('--p-surface-card', 'rgb(255, 255, 255)');
        document.documentElement.style.setProperty('--p-surface-200', 'rgb(229, 231, 235)');

        renderDashboard();

        const card = fixture.nativeElement.querySelector('.opportunity-card') as HTMLElement;
        const rail = fixture.nativeElement.querySelector('.opportunities-sidebar') as HTMLElement;

        expect(getComputedStyle(card).backgroundColor).toBe('rgb(24, 24, 27)');
        expect(getComputedStyle(card).borderTopColor).toBe('rgb(63, 63, 70)');
        expect(getComputedStyle(rail).backgroundColor).toBe('rgb(24, 24, 27)');
        expect(getComputedStyle(rail).borderTopColor).toBe('rgb(63, 63, 70)');
    });

    it('keeps opportunities in the inbox without a separate top actions section', () => {
        renderDashboard({
            opportunities: [
                buildOpportunity({
                    id: 'done-high-score',
                    status: 'done',
                    score: 99,
                    type_key: 'opportunities.types.tracking_setup',
                    title_key: 'opportunities.catalog.tracking_setup.title',
                    summary_key: 'opportunities.catalog.tracking_setup.summary',
                    action_key: 'opportunities.catalog.tracking_setup.action',
                    digest_key: 'opportunities.catalog.tracking_setup.digest',
                    impact_label_key: 'opportunities.impact.tracked_conversion_events'
                }),
                buildOpportunity({
                    id: 'top-ai',
                    kind: 'ai',
                    status: 'saved',
                    score: 92,
                    type_key: 'opportunities.types.ai_visibility',
                    title_key: 'opportunities.catalog.ai_visibility.title',
                    summary_key: 'opportunities.catalog.ai_visibility.summary',
                    action_key: 'opportunities.catalog.ai_visibility.action',
                    digest_key: 'opportunities.catalog.ai_visibility.digest',
                    copy_params: { requests: 420, top_path: '/pricing' },
                    impact_value: '+420',
                    impact_label_key: 'opportunities.impact.ai_touched_pages'
                }),
                buildOpportunity({
                    id: 'top-checkout',
                    score: 88,
                    copy_params: { conversion_rate: '42%', checkout_starts: 500 },
                    impact_value: '500'
                }),
                buildOpportunity({
                    id: 'top-source',
                    kind: 'traffic',
                    score: 74,
                    type_key: 'opportunities.types.traffic_quality',
                    title_key: 'opportunities.catalog.traffic_quality.title',
                    summary_key: 'opportunities.catalog.traffic_quality.summary',
                    action_key: 'opportunities.catalog.traffic_quality.action',
                    digest_key: 'opportunities.catalog.traffic_quality.digest',
                    copy_params: { source: 'Open Alternative', source_hits: 240, total_pageviews: 1200 }
                }),
                buildOpportunity({
                    id: 'dismissed-setup',
                    status: 'dismissed',
                    type_key: 'opportunities.types.tracking_setup',
                    title_key: 'opportunities.catalog.tracking_setup.title',
                    summary_key: 'opportunities.catalog.tracking_setup.summary',
                    action_key: 'opportunities.catalog.tracking_setup.action',
                    digest_key: 'opportunities.catalog.tracking_setup.digest',
                    impact_label_key: 'opportunities.impact.tracked_conversion_events'
                })
            ]
        });

        const topActions = fixture.nativeElement.querySelector('.opportunities-top-actions') as HTMLElement | null;
        const inbox = fixture.nativeElement.querySelector('.opportunities-inbox') as HTMLElement | null;

        expect(topActions).toBeNull();
        expect(inbox?.querySelectorAll('app-opportunity-card').length).toBe(4);
        expect(inbox?.textContent).toContain('Review AI crawler attention');
        expect(inbox?.textContent).toContain('Review checkout drop-off');
        expect(inbox?.textContent).toContain('Pageviews from Open Alternative');
        expect(inbox?.textContent).toContain('Open Alternative accounts for 20% of pageviews (240 of 1200).');
        expect(inbox?.textContent).toContain('Collect enough signal for recommendations');
        expect(inbox?.textContent).not.toContain('Top 3 actions');
        expect(inbox?.textContent).not.toContain('dismissed-setup');
    });

    it('does not render the email digest preview on the decision page', () => {
        renderDashboard();

        expect(fixture.nativeElement.querySelector('.opportunities-digest')).toBeNull();
        httpMock.expectNone('/api/sites/site-1/opportunities/digest-preview?frequency=weekly');
    });

    it('does not render the digest preview in share mode', () => {
        renderDashboard({
            shareToken: 'share-token',
            permissions: {
                instance_role: 'user',
                permissions: {
                    'site-1': 'viewer'
                }
            }
        });

        expect(fixture.nativeElement.querySelector('.opportunities-digest')).toBeNull();
        expect(fixture.nativeElement.textContent).toContain('Review checkout drop-off');
    });

    it('does not render aggregate KPI cards above the inbox', () => {
        renderDashboard({
            opportunities: [
                buildOpportunity({
                    id: 'score-a',
                    score: 90,
                    copy_params: { conversion_rate: '42%', checkout_starts: 500 },
                    impact_value: '500'
                }),
                buildOpportunity({
                    id: 'score-b',
                    score: 70,
                    copy_params: { conversion_rate: '35%', checkout_starts: 300 },
                    impact_value: '300'
                })
            ]
        });

        expect(fixture.nativeElement.querySelector('.opportunities-kpis')).toBeNull();
        expect(fixture.nativeElement.textContent).not.toContain('Average score');
        expect(fixture.nativeElement.textContent).not.toContain('Estimated monthly');
    });

    it('retains a visible summary and pressed state when collapsing filters', () => {
        renderDashboard();
        const rail = fixture.nativeElement.querySelector('app-opportunity-filter-rail') as HTMLElement;
        const toggle = rail.querySelector('.filter-toggle') as HTMLButtonElement;
        expect(toggle.getAttribute('aria-expanded')).toBe('false');
        toggle.click();
        fixture.detectChanges();
        expect(toggle.getAttribute('aria-expanded')).toBe('true');
        const ai = Array.from(rail.querySelectorAll('aside button')).find((b) => b.textContent?.includes('AI visibility')) as HTMLButtonElement;
        ai.click();
        fixture.detectChanges();
        toggle.click();
        fixture.detectChanges();
        expect(toggle.getAttribute('aria-expanded')).toBe('false');
        expect(toggle.textContent).toContain('AI visibility');
        expect(ai.getAttribute('aria-pressed')).toBe('true');
    });

    it('filters opportunities by AI visibility', () => {
        renderDashboard();

        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.find((button) => button.textContent?.includes('AI visibility'))?.click();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Review AI crawler attention');
        expect(fixture.nativeElement.textContent).not.toContain('Review checkout drop-off');
    });

    it('opens a brief on its own site and keeps the linked period when switching sites', async () => {
        const router = TestBed.inject(Router);
        const sites = TestBed.inject(SiteService);
        const report = { report: 'true', from: '2026-12-02', to: '2026-12-08' };
        permissions.applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'owner', 'site-2': 'owner' } });
        await router.navigate([], { queryParams: { ...report, site: 'site-2' } });
        fixture = TestBed.createComponent(OpportunitiesPage);
        fixture.detectChanges();
        httpMock.expectNone('/api/sites/site-1/opportunities');
        httpMock.expectOne('/api/sites/site-2/opportunities').flush({ opportunities: [] });
        fixture.componentInstance['refreshOpportunities']();
        const refresh = httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-2/opportunities/generate');
        expect(refresh.request.params.get('from')).toBe(new Date('2026-12-02T00:00:00').toISOString());
        expect(refresh.request.params.get('to')).toBe(new Date('2026-12-08T23:59:59.999').toISOString());

        sites.selectSite(sites.sites()[0]!);
        fixture.detectChanges();
        expect(refresh.cancelled).toBe(true);
        flushList([]);
        await fixture.whenStable();
        expect(router.parseUrl(router.url).queryParams).toEqual({ ...report, site: 'site-1' });

        await router.navigate([], { queryParams: { ...report, site: 'site-2' } });
        fixture.detectChanges();
        httpMock.expectOne('/api/sites/site-2/opportunities').flush({ opportunities: [] });
        expect(sites.activeSite()?.id).toBe('site-2');
    });

    it('does not open the previous inbox for a brief outside the active directory', async () => {
        const router = TestBed.inject(Router);
        const harness = await RouterTestingHarness.create();
        await harness.navigateByUrl('/opportunities?site=missing&report=true');
        await harness.fixture.whenStable();
        expect(router.url).toBe('/overview');
        expect(TestBed.inject(NavigationNoticeService).key()).toBe('sites.settings.notices.siteUnavailable');
        httpMock.expectNone('/api/sites/site-1/opportunities');
    });

    it('leaves a shared inbox on its own site despite a private site parameter', async () => {
        await TestBed.inject(Router).navigate([], { queryParams: { site: 'site-2', report: 'true' } });
        renderDashboard({ shareToken: 'shared', opportunities: [] });
        expect(TestBed.inject(SiteService).activeSite()?.id).toBe('site-1');
    });

    it('clears cards and cancels pending reads when the site or share changes', () => {
        renderDashboard();
        const site = TestBed.inject(SiteService).activeSite;
        const current = site();
        if (!current) throw new Error('Missing test site');

        site.set({ ...current, id: 'site-2' });
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).not.toContain('Review checkout drop-off');
        const second = httpMock.expectOne('/api/sites/site-2/opportunities');

        site.set(current);
        fixture.detectChanges();
        const privateList = httpMock.expectOne('/api/sites/site-1/opportunities');
        shareService.setToken('shared');
        fixture.detectChanges();
        flushList([], 'shared');
        fixture.detectChanges();
        expect(second.cancelled).toBe(true);
        expect(privateList.cancelled).toBe(true);
        expect(fixture.nativeElement.textContent).toContain('No opportunities match this view');
    });

    it('keeps a shared inbox read-only with cached owner permissions', () => {
        renderDashboard({ shareToken: 'shared' });
        httpMock.expectNone('/api/admin/system/ai');
        expect(fixture.nativeElement.textContent).toContain('Review checkout drop-off');
        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        expect(buttons.some((button) => ['Refresh opportunities', 'Save'].includes(button.textContent?.trim() ?? ''))).toBe(false);
    });

    it('detaches a pending refresh and save on leaving the site', () => {
        renderDashboard({ opportunities: [buildOpportunity()] });
        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.find((button) => button.textContent?.trim() === 'Save')?.click();
        buttons.find((button) => button.textContent?.includes('Refresh opportunities'))?.click();
        const save = httpMock.expectOne('/api/sites/site-1/opportunities/op-default');
        const refresh = httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate');

        TestBed.inject(SiteService).activeSite.set(null);
        fixture.detectChanges();
        expect(save.cancelled).toBe(true);
        expect(refresh.cancelled).toBe(true);
        expect(fixture.nativeElement.textContent).not.toContain('Review checkout drop-off');
    });

    it('keeps a quiet refresh ahead of an earlier inbox read', () => {
        renderDashboard();
        const site = TestBed.inject(SiteService).activeSite;
        const current = site();
        site.set(null);
        fixture.detectChanges();
        site.set(current);
        fixture.detectChanges();
        const earlier = httpMock.expectOne('/api/sites/site-1/opportunities');
        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.find((button) => button.textContent?.includes('Refresh opportunities'))?.click();
        httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate').flush({ opportunities: [], ai_status: 'no_opportunities' });
        flushList([buildOpportunity({ impact_value: '740' })]);
        fixture.detectChanges();
        expect(earlier.cancelled).toBe(true);
        expect(fixture.nativeElement.textContent).toContain('740');
    });

    it.each(['list first', 'save first'])('reconciles status and measurements when requests overlap on one site (%s)', (order) => {
        renderDashboard({ opportunities: [buildOpportunity()] });
        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.find((button) => button.textContent?.trim() === 'Save')!.click();
        const save = httpMock.expectOne('/api/sites/site-1/opportunities/op-default');
        buttons.find((button) => button.textContent?.includes('Refresh opportunities'))!.click();
        httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate').flush({ opportunities: [], ai_status: 'no_opportunities' });
        const list = httpMock.expectOne('/api/sites/site-1/opportunities');
        const measured = buildOpportunity({ impact_value: '740', status: 'saved' });
        if (order === 'list first') list.flush({ opportunities: [measured] });

        save.flush(buildOpportunity({ status: 'saved' }));
        if (order === 'save first') expect(list.cancelled).toBe(true);
        fixture.detectChanges();
        if (order === 'list first') expect(fixture.nativeElement.textContent).toContain('740');

        flushList([measured]);
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('740');
        const actions = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        expect(actions.some((button) => button.textContent?.trim() === 'Save')).toBe(false);
    });

    it('keeps an open drawer on its finding and closes it when that finding disappears', ({ onTestFinished }) => {
        const existingMasks = new Set(document.querySelectorAll('.p-drawer-mask'));
        onTestFinished(() => {
            // Fixture teardown can interrupt the drawer's exit animation before its body mask is removed.
            document.querySelectorAll('.p-drawer-mask').forEach((mask) => {
                if (!existingMasks.has(mask)) mask.remove();
            });
        });

        const first = buildOpportunity({ id: 'first' });
        const second = buildOpportunity({ id: 'second' });
        renderDashboard({ opportunities: [first, second] });
        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.filter((button) => button.textContent?.trim() === 'Inspect')[1].click();
        fixture.detectChanges();
        const refresh = (items: unknown[]) => {
            buttons.find((button) => button.textContent?.includes('Refresh opportunities'))!.click();
            httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate').flush({ opportunities: [], ai_status: 'no_opportunities' });
            flushList(items);
            fixture.detectChanges();
        };

        refresh([first, second]);
        expect(fixture.componentInstance['selectedOpportunityView']()?.id).toBe('second');
        refresh([first]);
        expect(fixture.componentInstance['isDetailOpen']()).toBe(false);
    });

    it('retries an unavailable shared inbox without showing empty results or generating opportunities', () => {
        renderDashboard({ shareToken: 'first' });
        shareService.setToken('second');
        fixture.detectChanges();
        const url = '/api/share/second/sites/site-1/opportunities';
        httpMock.expectOne(url).flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();

        const root = fixture.nativeElement as HTMLElement;
        expect(root.textContent).toContain('Could not load opportunities.');
        expect(root.textContent).not.toContain('No opportunities match this view');
        expect(root.querySelector('.opportunities-inbox__header')).toBeNull();
        expect(root.textContent).not.toContain('Refresh opportunities');
        root.querySelector<HTMLButtonElement>('p-message button')!.click();
        flushList([], 'second');
        fixture.detectChanges();
        expect(root.textContent).toContain('No opportunities match this view');
        expect(root.textContent).not.toContain('Could not load opportunities.');
        expect(root.textContent).not.toContain('Try a different type or status filter.');
    });

    it('retries only the list read when generation succeeded and retains cached cards until it recovers', () => {
        renderDashboard();
        const root = fixture.nativeElement as HTMLElement;
        Array.from(root.querySelectorAll('button'))
            .find((button) => button.textContent?.includes('Refresh opportunities'))!
            .click();
        httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate').flush({ opportunities: [], ai_status: 'no_opportunities' });
        httpMock.expectOne('/api/sites/site-1/opportunities').flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();

        expect(root.textContent).toContain('Could not load opportunities.');
        expect(root.textContent).not.toContain('Could not refresh opportunities.');
        expect(root.textContent).toContain('Review checkout drop-off');
        expect(root.querySelector('app-report-export')).toBeNull();
        root.querySelector<HTMLButtonElement>('p-message button')!.click();
        flushList([buildOpportunity({ impact_value: '740' })]);
        fixture.detectChanges();
        expect(root.textContent).toContain('740');
        expect(root.querySelector('app-report-export')).not.toBeNull();
    });

    it.each(['saved', 'failed'])('keeps inbox retry and blocks stale exports when a cached card is updated (%s)', (result) => {
        renderDashboard({ opportunities: [buildOpportunity(), buildOpportunity({ id: 'other' })] });
        const root = fixture.nativeElement as HTMLElement;
        const button = (label: string) => Array.from(root.querySelectorAll('button')).find((item) => item.textContent?.trim() === label)!;
        button('Refresh opportunities').click();
        httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate').flush({ opportunities: [], ai_status: 'no_opportunities' });
        httpMock.expectOne('/api/sites/site-1/opportunities').flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();

        button('Save').click();
        const save = httpMock.expectOne('/api/sites/site-1/opportunities/op-default');
        fixture.detectChanges();
        expect(root.querySelector('app-report-export')).toBeNull();
        if (result === 'saved') save.flush(buildOpportunity({ status: 'saved' }));
        else save.flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();
        expect(root.textContent).toContain('Could not load opportunities.');
        if (result === 'saved') expect(root.querySelector('.opportunity-card')?.textContent).toContain('Saved');
        else expect(root.textContent).toContain('Could not update opportunity.');
        expect(root.querySelector('app-report-export')).toBeNull();

        button('Retry').click();
        flushList([buildOpportunity({ id: 'other', impact_value: '740' })]);
        fixture.detectChanges();
        expect(root.textContent).toContain('740');
        expect(root.querySelector('app-report-export')).not.toBeNull();
    });

    it('clears an earlier failed read when the ongoing refresh returns the updated inbox', () => {
        renderDashboard();
        const site = TestBed.inject(SiteService).activeSite;
        const current = site();
        site.set(null);
        fixture.detectChanges();
        site.set(current);
        fixture.detectChanges();
        const earlier = httpMock.expectOne('/api/sites/site-1/opportunities');
        const root = fixture.nativeElement as HTMLElement;
        Array.from(root.querySelectorAll('button'))
            .find((button) => button.textContent?.includes('Refresh opportunities'))!
            .click();
        earlier.flush(null, { status: 503, statusText: 'Unavailable' });
        httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate').flush({ opportunities: [], ai_status: 'no_opportunities' });
        flushList([buildOpportunity({ impact_value: '740' })]);
        fixture.detectChanges();

        expect(root.textContent).toContain('740');
        expect(root.textContent).not.toContain('Could not load opportunities.');
        expect(root.querySelector('app-report-export')).not.toBeNull();
    });

    it('reloads saved observations even when there are no new alerts', () => {
        renderDashboard();

        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.find((button) => button.textContent?.includes('Refresh opportunities'))?.click();

        const req = httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate');
        expect(req.request.params.has('from')).toBe(true);
        expect(req.request.params.has('to')).toBe(true);
        req.flush({ opportunities: [], ai_status: 'no_opportunities' });
        flushList([
            buildOpportunity({
                id: 'op-3',
                kind: 'traffic',
                status: 'saved',
                observation: {
                    state: 'observed',
                    from: '2026-05-02T00:00:00Z',
                    to: '2026-05-02T23:59:59Z',
                    previous: { from: '2026-05-01T00:00:00Z', to: '2026-05-01T23:59:59Z', impact_value: 709 }
                },
                type_key: 'opportunities.types.traffic_quality',
                title_key: 'opportunities.catalog.traffic_quality.title',
                summary_key: 'opportunities.catalog.traffic_quality.summary',
                action_key: 'opportunities.catalog.traffic_quality.action',
                digest_key: 'opportunities.catalog.traffic_quality.digest',
                copy_params: { source: 'Google', source_hits: '1,200', total_pageviews: '4,000', share_pct: 30 },
                impact_value: '1,200'
            })
        ]);
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Pageviews from Google');
        expect(fixture.nativeElement.textContent).toContain('1,200');
        expect(fixture.nativeElement.textContent).toContain('709 previous pageviews');
        expect(fixture.nativeElement.textContent).toContain('May 2');
    });

    it('distinguishes incomplete sources from an absent signal and retains measurement dates', () => {
        const last = { from: '2026-05-01T00:00:00Z', to: '2026-05-01T23:59:59Z' };
        renderDashboard({
            opportunities: ['no_signal', 'incomplete'].map((state) => buildOpportunity({ id: state, observation: { state, from: '2026-05-02T00:00:00Z', to: '2026-05-02T23:59:59Z', last_observed: last } }))
        });
        expect(fixture.nativeElement.textContent).toContain('No signal for May 2');
        expect(fixture.nativeElement.textContent).toContain('Incomplete data for May 2');
        expect(fixture.nativeElement.textContent).toContain('Measured May 1');
    });

    it('keeps the inbox stable when generation returns nullable opportunities', () => {
        renderDashboard();

        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.find((button) => button.textContent?.includes('Refresh opportunities'))?.click();

        const req = httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate');
        req.flush({
            opportunities: null,
            ai_status: 'success'
        });
        flushList([]);
        expect(() => fixture.detectChanges()).not.toThrow();
        expect(fixture.nativeElement.textContent).toContain('No opportunities match this view');
    });

    it('keeps the inbox stable when generation returns nullable nested opportunity fields', () => {
        renderDashboard();

        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        buttons.find((button) => button.textContent?.includes('Refresh opportunities'))?.click();

        const req = httpMock.expectOne((request) => request.method === 'POST' && request.url === '/api/sites/site-1/opportunities/generate');
        req.flush({
            opportunities: [
                buildOpportunity({
                    id: 'op-null-nested',
                    copy_params: null,
                    route_params: null,
                    evidence: null,
                    cited_evidence_ids: null
                })
            ],
            ai_status: 'success'
        });
        flushList([buildOpportunity({ copy_params: null, route_params: null, evidence: null, cited_evidence_ids: null })]);
        expect(() => fixture.detectChanges()).not.toThrow();
        expect(fixture.nativeElement.textContent).toContain('Review checkout drop-off');
    });

    it('lets site viewers read localized opportunities without mutation actions', () => {
        renderDashboard({
            permissions: {
                instance_role: 'user',
                permissions: {
                    'site-1': 'viewer'
                }
            }
        });

        expect(fixture.nativeElement.textContent).toContain('Review checkout drop-off');
        expect(fixture.nativeElement.textContent).not.toContain('Refresh opportunities');
        expect(fixture.nativeElement.textContent).not.toContain('AI disabled');

        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        expect(buttons.some((button) => button.textContent?.trim() === 'Save')).toBe(false);
        buttons.find((button) => button.textContent?.includes('Inspect'))?.click();
        fixture.detectChanges();

        expect(document.body.textContent).toContain('Inspect checkout friction before adding more traffic.');
        expect(document.body.textContent).toContain('You have read-only access.');
        expect(document.body.textContent).not.toContain('Mark done');
        expect(document.body.textContent).not.toContain('Dismiss');
    });

    it('renders disabled AI status without secrets', () => {
        renderDashboard({ aiStatus: { status: 'disabled', enabled: false, configured: false } });
        expect(fixture.nativeElement.textContent).toContain('AI disabled');
        const disclosure = fixture.nativeElement.querySelector('details') as HTMLDetailsElement;
        expect(disclosure.open).toBe(false);
        disclosure.querySelector('summary')!.click();
        expect(disclosure.open).toBe(true);
        expect(disclosure.textContent).toContain('HitKeep can refresh them from site data without AI.');
        expect(fixture.nativeElement.textContent).not.toContain('sk-');
    });

    it('removes no-op save actions after an opportunity is saved', () => {
        renderDashboard({ opportunities: [buildOpportunity({ id: 'op-save' })] });

        const saveButton = (Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[]).find((button) => button.textContent?.trim() === 'Save');
        expect(saveButton).toBeTruthy();
        saveButton?.click();

        const req = httpMock.expectOne('/api/sites/site-1/opportunities/op-save');
        expect(req.request.method).toBe('PATCH');
        expect(req.request.body).toEqual({ status: 'saved' });
        req.flush(buildOpportunity({ id: 'op-save', status: 'saved' }));
        fixture.detectChanges();

        const buttons = Array.from(fixture.nativeElement.querySelectorAll('button')) as HTMLButtonElement[];
        expect(buttons.some((button) => button.textContent?.trim() === 'Save')).toBe(false);
    });

    it('renders cloud-managed AI status without provider secrets', () => {
        renderDashboard({ aiStatus: { status: 'configured', enabled: true, configured: true, config_mode: 'cloud_managed', provider: 'bedrock', model: 'claude-test' } });
        expect(fixture.nativeElement.textContent).toContain('Cloud-managed AI');
        expect(fixture.nativeElement.textContent).not.toContain('sk-');
    });

    it('renders the same opportunity from German key translations', () => {
        renderDashboard();
        transloco.setActiveLang('de');
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Checkout-Abbruch prüfen');
        expect(fixture.nativeElement.textContent).toContain('Checkout-Starts konvertieren mit 42%');
        expect(fixture.nativeElement.textContent).not.toContain('Review checkout drop-off');
        expect(fixture.nativeElement.textContent).not.toContain('API should not render me');
    });

    function inspectEvidence(): string {
        const root = fixture.nativeElement as HTMLElement;
        expect(root.querySelector('.opportunity-detail__evidence')).toBeNull();
        root.querySelector<HTMLButtonElement>('.opportunity-card__title')!.click();
        fixture.detectChanges();
        const evidence = document.body.querySelector('.opportunity-detail__evidence');
        expect(evidence).toBeTruthy();
        return evidence!.textContent;
    }

    it('renders evidence detail copy from translation keys and params', () => {
        renderDashboard({
            opportunities: [
                buildOpportunity({
                    evidence: [
                        {
                            id: 'conversion_rate',
                            label_key: 'opportunities.evidence.checkout_conversion_rate',
                            value: '42%',
                            detail_key: 'opportunities.evidence.checkout_conversion_rate_detail',
                            detail_params: { rate: '13%' },
                            detail: 'API should not render this evidence detail'
                        }
                    ]
                })
            ]
        });

        const evidence = inspectEvidence();
        expect(evidence).toContain('The checkout rate is 13% below target');
        expect(evidence).not.toContain('API should not render this evidence detail');
    });

    it('renders multi-signal AI visibility evidence from translation keys', () => {
        renderDashboard({
            opportunities: [
                buildOpportunity({
                    id: 'ai-multisignal',
                    kind: 'ai',
                    type_key: 'opportunities.types.ai_visibility',
                    title_key: 'opportunities.catalog.ai_visibility.title',
                    summary_key: 'opportunities.catalog.ai_visibility.summary',
                    action_key: 'opportunities.catalog.ai_visibility.action',
                    digest_key: 'opportunities.catalog.ai_visibility.digest',
                    copy_params: {
                        requests: 82,
                        top_path: '/pricing',
                        ai_referrals: 32,
                        top_path_pageviews: 420
                    },
                    impact_value: '+7',
                    impact_label_key: 'opportunities.impact.ai_touched_pages',
                    evidence: [
                        { id: 'ai_requests', label_key: 'opportunities.evidence.ai_requests', value: '82' },
                        { id: 'ai_referrals', label_key: 'opportunities.evidence.ai_referrals', value: '32' },
                        { id: 'ai_path_pageviews', label_key: 'opportunities.evidence.ai_path_pageviews', value: '420' }
                    ],
                    cited_evidence_ids: ['ai_requests', 'ai_referrals', 'ai_path_pageviews']
                })
            ]
        });

        const evidence = inspectEvidence();
        expect(evidence).toContain('AI referral visits: 32');
        expect(evidence).toContain('Pageviews on AI-touched path: 420');
        expect(evidence).not.toContain('opportunities.evidence.ai_referrals');
    });

    it('renders setup goal suggestions from translation keys and safe placeholders', () => {
        renderDashboard({
            opportunities: [
                buildOpportunity({
                    id: 'goal-setup',
                    kind: 'setup',
                    type_key: 'opportunities.types.setup_goal_suggestion',
                    title_key: 'opportunities.catalog.setup_goal_suggestion.title',
                    summary_key: 'opportunities.catalog.setup_goal_suggestion.summary',
                    action_key: 'opportunities.catalog.setup_goal_suggestion.action',
                    digest_key: 'opportunities.catalog.setup_goal_suggestion.digest',
                    copy_params: {
                        event_name: 'demo_request',
                        event_count: 18,
                        goal_value: 'demo_request'
                    },
                    impact_value: '18',
                    impact_label_key: 'opportunities.impact.conversion_events_to_measure',
                    route_label_key: 'opportunities.routes.event',
                    route_params: { event_name: 'demo_request' },
                    route_icon: 'pi pi-bullseye',
                    evidence: [
                        { id: 'suggested_goal_event', label_key: 'opportunities.evidence.suggested_goal_event', value: 'demo_request' },
                        { id: 'suggested_goal_event_count', label_key: 'opportunities.evidence.suggested_goal_event_count', value: '18' }
                    ],
                    cited_evidence_ids: ['suggested_goal_event', 'suggested_goal_event_count'],
                    title: 'API should not render me',
                    summary: 'API should not render me'
                })
            ]
        });

        expect(fixture.nativeElement.textContent).toContain('Create a goal for demo_request');
        expect(fixture.nativeElement.textContent).toContain('demo_request fired 18 times');
        expect(fixture.nativeElement.textContent).toContain('conversion events to measure');
        const evidence = inspectEvidence();
        expect(evidence).toContain('Observed event count: 18');
        expect(fixture.nativeElement.textContent).toContain('Event: demo_request');
        expect(fixture.nativeElement.textContent).not.toContain('API should not render me');
    });

    it('renders setup funnel suggestions from translation keys and safe placeholders', () => {
        renderDashboard({
            opportunities: [
                buildOpportunity({
                    id: 'funnel-setup',
                    kind: 'setup',
                    type_key: 'opportunities.types.setup_funnel_suggestion',
                    title_key: 'opportunities.catalog.setup_funnel_suggestion.title',
                    summary_key: 'opportunities.catalog.setup_funnel_suggestion.summary',
                    action_key: 'opportunities.catalog.setup_funnel_suggestion.action',
                    digest_key: 'opportunities.catalog.setup_funnel_suggestion.digest',
                    copy_params: {
                        start_path: '/pricing',
                        conversion_event: 'demo_request',
                        event_count: 18,
                        step_count: 2,
                        funnel_steps: '/pricing -> demo_request'
                    },
                    impact_value: '2',
                    impact_label_key: 'opportunities.impact.funnel_steps_to_measure',
                    route_label_key: 'opportunities.routes.funnel',
                    route_params: { start_path: '/pricing' },
                    route_icon: 'pi pi-sitemap',
                    evidence: [
                        { id: 'suggested_funnel_start', label_key: 'opportunities.evidence.suggested_funnel_start', value: '/pricing' },
                        { id: 'suggested_funnel_event_count', label_key: 'opportunities.evidence.suggested_funnel_event_count', value: '18' }
                    ],
                    cited_evidence_ids: ['suggested_funnel_start', 'suggested_funnel_event_count'],
                    title: 'API should not render me',
                    summary: 'API should not render me'
                })
            ]
        });

        expect(fixture.nativeElement.textContent).toContain('Create a funnel from /pricing to demo_request');
        expect(fixture.nativeElement.textContent).toContain('/pricing has traffic and demo_request fired 18 times');
        expect(fixture.nativeElement.textContent).toContain('funnel steps to measure');
        const evidence = inspectEvidence();
        expect(evidence).toContain('Observed conversion events: 18');
        expect(fixture.nativeElement.textContent).toContain('Funnel: /pricing');
        expect(fixture.nativeElement.textContent).not.toContain('API should not render me');
    });

    function renderDashboard(options: { permissions?: UserPermissions; aiStatus?: Partial<Record<string, unknown>>; opportunities?: unknown[]; shareToken?: string } = {}) {
        shareService.setToken(options.shareToken ?? null);
        permissions.applyPermissions(
            options.permissions ?? {
                instance_role: 'owner',
                permissions: {
                    'site-1': 'owner'
                }
            }
        );

        fixture = TestBed.createComponent(OpportunitiesPage);
        fixture.detectChanges();
        if (permissions.isInstanceAdmin() && !shareService.isShareMode()) {
            flushAIStatus(options.aiStatus);
        }
        flushList(options.opportunities, options.shareToken);
        fixture.detectChanges();
    }
});

function flushAIStatus(overrides: Partial<Record<string, unknown>> = {}) {
    const httpMock = TestBed.inject(HttpTestingController);
    httpMock.expectOne('/api/admin/system/ai').flush({
        status: 'configured',
        enabled: true,
        configured: true,
        config_mode: 'self_hosted',
        provider: 'openai',
        model: 'gpt-test',
        base_url_configured: false,
        requests_used: 0,
        request_limit: 100,
        tokens_used: 0,
        token_limit: 10000,
        budget_window_minutes: 60,
        budget_exhausted: false,
        ...overrides
    });
}

function flushList(opportunities?: unknown[], shareToken?: string) {
    const httpMock = TestBed.inject(HttpTestingController);
    const url = shareToken ? `/api/share/${shareToken}/sites/site-1/opportunities` : '/api/sites/site-1/opportunities';
    httpMock.expectOne(url).flush({
        opportunities: opportunities ?? [
            buildOpportunity({
                id: 'op-1',
                kind: 'conversion',
                type_key: 'opportunities.types.checkout_conversion',
                title_key: 'opportunities.catalog.checkout_conversion.title',
                summary_key: 'opportunities.catalog.checkout_conversion.summary',
                action_key: 'opportunities.catalog.checkout_conversion.action',
                digest_key: 'opportunities.catalog.checkout_conversion.digest',
                copy_params: {
                    conversion_rate: '42%',
                    checkout_starts: 500
                },
                impact_value: '500',
                impact_label_key: 'opportunities.impact.checkout_starts',
                evidence: [
                    { id: 'checkout_starts', label_key: 'opportunities.evidence.checkout_starts', value: '120' },
                    { id: 'conversion_rate', label_key: 'opportunities.evidence.checkout_conversion_rate', value: '42%' }
                ],
                cited_evidence_ids: ['checkout_starts', 'conversion_rate'],
                title: 'API should not render me',
                summary: 'API should not render me'
            }),
            buildOpportunity({
                id: 'op-2',
                kind: 'ai',
                type_key: 'opportunities.types.ai_visibility',
                title_key: 'opportunities.catalog.ai_visibility.title',
                summary_key: 'opportunities.catalog.ai_visibility.summary',
                action_key: 'opportunities.catalog.ai_visibility.action',
                digest_key: 'opportunities.catalog.ai_visibility.digest',
                copy_params: {
                    requests: 420,
                    top_path: '/pricing'
                },
                impact_value: '+420',
                impact_label_key: 'opportunities.impact.ai_touched_pages',
                evidence: [{ id: 'ai_requests', label_key: 'opportunities.evidence.ai_requests', value: '420' }],
                cited_evidence_ids: ['ai_requests']
            })
        ]
    });
}

function buildOpportunity(overrides: Partial<Record<string, unknown>> = {}) {
    return {
        id: 'op-default',
        site_id: 'site-1',
        kind: 'conversion',
        type_key: 'opportunities.types.checkout_conversion',
        title_key: 'opportunities.catalog.checkout_conversion.title',
        summary_key: 'opportunities.catalog.checkout_conversion.summary',
        action_key: 'opportunities.catalog.checkout_conversion.action',
        digest_key: 'opportunities.catalog.checkout_conversion.digest',
        copy_params: { conversion_rate: '42%', checkout_starts: 100 },
        impact_value: '100',
        impact_label_key: 'opportunities.impact.checkout_starts',
        confidence: 'medium',
        score: 82,
        score_breakdown: {
            sample: 82,
            impact: 70,
            urgency: 55,
            effort: 70,
            actionability: 85,
            evidence_fit: 99,
            freshness: 50,
            total: 82
        },
        status: 'new',
        route_label_key: 'opportunities.routes.checkout',
        route_params: { path: '/checkout', source: 'google', asset: 'hk.js' },
        route_icon: 'pi pi-arrow-right',
        detector_version: 'opportunities-detectors-v1',
        evidence: [{ id: 'conversion_rate', label_key: 'opportunities.evidence.checkout_conversion_rate', value: '42%' }],
        cited_evidence_ids: ['conversion_rate'],
        generated_at: '2026-05-09T10:00:00Z',
        created_at: '2026-05-09T10:00:00Z',
        updated_at: '2026-05-09T10:00:00Z',
        ...overrides
    };
}
