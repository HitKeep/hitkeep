import { formatCompactComparisonPeriod, previousPeriod } from '@core/analytics/comparison-period';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { Router, provideRouter } from '@angular/router';
import { By } from '@angular/platform-browser';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';

import { OverviewPage } from '@pages/overview/overview';
import { SiteService } from '@features/sites/services/site.service';
import { StatsService } from '@features/analytics/services/stats.service';
import { Site, SiteOverviewStats, SitesOverviewStatsResponse } from '@models/analytics.types';
import { DEFAULT_RANGE_OPTIONS, RangeOption, RangeToolbar } from '@components/range-toolbar/range-toolbar';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { TeamService } from '@services/team.service';

describe('OverviewPage', () => {
    let fixture: ComponentFixture<OverviewPage>;
    let statsService: StatsService;
    let siteService: SiteService;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                OverviewPage,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            overview: {
                                title: 'Overview',
                                toolbarAria: 'Site overview controls',
                                gridAria: 'Sites overview',
                                pageviewsChartAria: 'Pageviews for {{site}}, {{period}}. Total {{total}}.',
                                searchPlaceholder: 'Filter sites',
                                searchLabel: 'Filter sites',
                                sortLabel: 'Sort sites',
                                sort: {
                                    domain: 'Name',
                                    pageviews: 'Pageviews',
                                    visitors: 'Visitors'
                                },
                                metrics: {
                                    pageviews: 'Pageviews',
                                    visitors: 'Visitors',
                                    bounceRate: 'Bounce'
                                },
                                actions: {
                                    addSite: 'Add site',
                                    openDashboard: 'Open dashboard',
                                    openDashboardFor: 'Open dashboard for {{site}}'
                                },
                                empty: {
                                    noSitesTitle: 'No sites yet',
                                    noSitesDescription: 'Add a site to start collecting analytics.',
                                    noMatchesTitle: 'No matching sites',
                                    noMatchesDescription: 'Adjust the filter to show more sites.',
                                    noTraffic: 'No traffic'
                                },
                                errors: {
                                    siteStatsFailed: 'Stats unavailable',
                                    loadFailedTitle: 'Could not load your teams',
                                    loadFailedDescription: 'Check your connection and try again.'
                                },
                                teams: {
                                    siteCountOne: '1 site',
                                    siteCountMany: '{{count}} sites',
                                    activeTeam: 'Active team',
                                    switchToTeam: 'Switch to team',
                                    switchToTeamAria: 'Switch to team {{team}}',
                                    noSites: 'No sites in this team yet.'
                                }
                            },
                            dashboard: { kpis: { pagesPerSession: 'Pages / session', uniqueSessions: 'Unique sessions', bounceRate: 'Bounce rate' } },
                            comparison: { previousPeriod: 'Previous period', vsLabel: 'vs.', percentagePoints: '{{value}} pp', unavailable: 'Unavailable' },
                            common: {
                                empty: { noDataTitle: 'No data yet' },
                                timeRanges: {
                                    today: 'Today',
                                    yesterday: 'Yesterday',
                                    last24Hours: '24h',
                                    last7Days: '7d',
                                    lastDays: 'Last {{count}} days',
                                    customShort: 'Custom',
                                    allRanges: 'All ranges',
                                    searchRanges: 'Search ranges'
                                },
                                actions: {
                                    refresh: 'Refresh',
                                    retry: 'Retry',
                                    apply: 'Apply',
                                    cancel: 'Cancel'
                                }
                            }
                        }
                    },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                MainLayoutContextService,
                provideRouter([]),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US'
                    }
                })
            ]
        }).compileComponents();

        statsService = TestBed.inject(StatsService);
        siteService = TestBed.inject(SiteService);
        vi.spyOn(TestBed.inject(Router), 'url', 'get').mockReturnValue('/overview');
        localStorage.clear();
    });

    it('loads and renders stats for each accessible site', () => {
        const fetchOverview = vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 120, 45), statsWithTraffic('site-beta', 30, 12))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            },
            {
                id: 'site-beta',
                user_id: 'user-1',
                domain: 'beta.example.com',
                created_at: '2026-01-02T00:00:00Z'
            }
        ]);

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const text = fixture.nativeElement.textContent;
        expect(fetchOverview).toHaveBeenCalledTimes(2);
        expect(text).toContain('alpha.example.com');
        expect(text).toContain('beta.example.com');
        expect(text).toContain('120');
        expect(text).toContain('45');
        expect(text).toContain('30');
        expect(text).toContain('12');
    });

    it('keeps successful site cards visible when one site stats request fails', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 120, 45), statsError('site-beta'))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            },
            {
                id: 'site-beta',
                user_id: 'user-1',
                domain: 'beta.example.com',
                created_at: '2026-01-02T00:00:00Z'
            }
        ]);

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const text = fixture.nativeElement.textContent;
        expect(text).toContain('alpha.example.com');
        expect(text).toContain('120');
        expect(text).toContain('beta.example.com');
        expect(text).toContain('Stats unavailable');
    });

    it('shows signed changes for matching sites as the previous period arrives', () => {
        const current = { ...statsWithTraffic('alpha', 12, 4), bounce_rate: 25 };
        const previous = new Subject<SitesOverviewStatsResponse>();
        const fetch = vi
            .spyOn(statsService, 'fetchSitesOverviewStats')
            .mockReturnValueOnce(of(overviewResponse(current)))
            .mockReturnValueOnce(previous);
        siteService.applySites([{ id: 'alpha', user_id: 'owner', domain: 'alpha.example.com', created_at: '' }]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();
        const metrics = fixture.nativeElement.querySelector('.hk-overview-card__metrics') as HTMLElement;
        expect(metrics.textContent).toContain('12');
        expect(metrics.textContent).toContain('Pages / session');

        const [[from, to], [previousFrom, previousTo]] = fetch.mock.calls;
        expect({ from: previousFrom, to: previousTo }).toEqual(previousPeriod(from, to, 'today'));

        previous.next(overviewResponse(statsWithTraffic('other', 100, 100), { ...statsWithTraffic('alpha', 6, 6), bounce_rate: 50 }));
        fixture.detectChanges();
        expect(metrics.textContent).toContain('+100.0%');
        expect(metrics.textContent).toContain('-33.3%');
        expect(metrics.textContent).toContain('-25 pp');
        expect(metrics.textContent).toContain('+200.0%');
    });

    it('keeps current stats when the baseline fails and distinguishes zero traffic from undefined rates', () => {
        const current = { ...statsWithTraffic('alpha', 0, 0), bounce_rate: 0, chart_data: [] };
        vi.spyOn(statsService, 'fetchSitesOverviewStats')
            .mockReturnValueOnce(of(overviewResponse(current)))
            .mockReturnValueOnce(throwError(() => new Error('unavailable')));
        siteService.applySites([{ id: 'alpha', user_id: 'owner', domain: 'alpha.example.com', created_at: '' }]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Previous period · Unavailable');
        const values = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('.hk-overview-card__metrics dd'));
        expect(values.map((value) => value.textContent.trim())).toEqual(['0', '0', '—', '—']);
    });

    it('keeps inactive sites accessible without repeating zero metrics in both periods', () => {
        const inactive = { ...statsWithTraffic('alpha', 0, 0), chart_data: [] };
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(inactive)));
        siteService.applySites([{ id: 'alpha', user_id: 'owner', domain: 'alpha.example.com', created_at: '' }]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();
        const link = fixture.nativeElement.querySelector('.hk-overview-card__content[role="link"]') as HTMLElement;
        expect(link.tabIndex).toBe(0);
        expect(link.getAttribute('aria-label')).toContain('alpha.example.com');
        expect(link.querySelector('dl')).toBeNull();
        expect(document.getElementById(link.getAttribute('aria-describedby')!)?.textContent).toContain('No traffic');
    });

    it('keeps the decrease visible if only the current period has no traffic', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats')
            .mockReturnValueOnce(of(overviewResponse({ ...statsWithTraffic('alpha', 0, 0), chart_data: [] })))
            .mockReturnValueOnce(of(overviewResponse(statsWithTraffic('alpha', 8, 2))));
        siteService.applySites([{ id: 'alpha', user_id: 'owner', domain: 'alpha.example.com', created_at: '' }]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.hk-overview-card__metrics')?.textContent).toContain('-100');
    });

    it('shows absolute growth when a site gains its first traffic', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats')
            .mockReturnValueOnce(of(overviewResponse(statsWithTraffic('alpha', 8, 2))))
            .mockReturnValueOnce(of(overviewResponse({ ...statsWithTraffic('alpha', 0, 0), bounce_rate: 0, chart_data: [] })));
        siteService.applySites([{ id: 'alpha', user_id: 'owner', domain: 'alpha.example.com', created_at: '' }]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();
        const deltas = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('.hk-overview-card__metrics dd span:nth-child(2)'));
        expect(deltas.map((delta) => delta.textContent.trim())).toEqual(['+8', '+2']);
    });

    it('filters site cards by domain', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 10, 4), statsWithTraffic('site-beta', 10, 4))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            },
            {
                id: 'site-beta',
                user_id: 'user-1',
                domain: 'beta.example.com',
                created_at: '2026-01-02T00:00:00Z'
            }
        ]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const input = fixture.nativeElement.querySelector('input[type="search"]') as HTMLInputElement;
        input.value = 'beta';
        input.dispatchEvent(new Event('input'));
        fixture.detectChanges();

        const text = fixture.nativeElement.textContent;
        expect(text).not.toContain('alpha.example.com');
        expect(text).toContain('beta.example.com');
    });

    it('keeps totals visible without inventing a sparkline when history is missing', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse({ ...statsWithTraffic('site-alpha', 10, 4), chart_data: [] })));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            }
        ]);

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const text = fixture.nativeElement.textContent;
        const chart = fixture.nativeElement.querySelector('.hk-overview-card__chart') as HTMLElement;
        expect(text).toContain('10');
        expect(chart.textContent).toContain('No data yet');
        expect(chart.textContent).not.toContain('No traffic');
        expect(chart.hasAttribute('role')).toBe(false);
        expect(chart.querySelector('svg')).toBeNull();
    });

    it('plots a single bucket as a dot and keeps a real zero bucket in a trend', () => {
        const stats = statsWithTraffic('site-alpha', 10, 4);
        const [first, second] = stats.chart_data;
        const response = vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse({ ...stats, chart_data: [second] })));
        siteService.applySites([{ id: 'site-alpha', user_id: 'user-1', domain: 'alpha.example.com', created_at: '2026-01-01T00:00:00Z' }]);

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const chart = fixture.nativeElement.querySelector('.hk-overview-card__chart') as HTMLElement;
        const [from, to] = response.mock.calls[0];
        expect(chart.getAttribute('aria-label')).toBe(`Pageviews for alpha.example.com, ${formatCompactComparisonPeriod({ from, to }, 'en-US')}. Total 10.`);
        expect(chart.querySelector('circle')).not.toBeNull();
        expect(chart.querySelector('polyline')).toBeNull();

        response.mockReturnValue(of(overviewResponse({ ...stats, chart_data: [{ ...first, pageviews: 0, visitors: 0 }, second] })));
        fixture.debugElement.query(By.css('app-report-range-toolbar')).triggerEventHandler('refresh');
        fixture.detectChanges();

        expect(chart.querySelector('circle')).toBeNull();
        expect(chart.querySelector('polyline')?.getAttribute('points')).toBe('0.0,54.0 160.0,2.0');
    });

    it('blocks Overview actions through delayed team-switch failure and success, including site refresh', async () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse()));
        const context = TestBed.inject(MainLayoutContextService);
        const teams = TestBed.inject(TeamService);
        const http = TestBed.inject(HttpTestingController);
        const a = { id: 'a', domain: 'a.example.test', user_id: 'owner', created_at: '' };
        const b = { ...a, id: 'b' };
        const first = { id: 'team-a', name: 'A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'B' };
        teams.applyTeams({ teams: [first, second], active_team_id: first.id });
        siteService.applySites([a]);
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        fixture = TestBed.createComponent(OverviewPage);
        const page = fixture.componentInstance as unknown as { openDashboard(site: typeof a): void; openAddSite(): void };
        fixture.detectChanges();
        context.onTeamSelected(second);
        page.openDashboard(a);
        page.openAddSite();
        expect(context.isAddSiteVisible()).toBe(false);
        expect(navigate).not.toHaveBeenCalledWith(['/dashboard']);
        http.expectOne('/api/user/teams/active').flush({}, { status: 500, statusText: 'Failed' });
        page.openDashboard(a);
        expect(navigate).toHaveBeenCalledWith(['/dashboard']);
        navigate.mockClear();
        context.onTeamSelected(second);
        http.expectOne('/api/user/teams/active').flush({ active_team_id: second.id });
        http.expectOne('/api/user/teams').flush({ teams: [first, second], active_team_id: second.id });
        http.expectOne('/api/user/permissions').flush({ instance_role: 'user', permissions: {} });
        expect(context.isContextPending()).toBe(true);
        page.openDashboard(a);
        page.openAddSite();
        expect(context.isAddSiteVisible()).toBe(false);
        expect(navigate).not.toHaveBeenCalledWith(['/dashboard']);
        http.expectOne('/api/sites').flush([b]);
        page.openDashboard(b);
        page.openAddSite();
        expect(siteService.activeSite()?.id).toBe('b');
        expect(context.isAddSiteVisible()).toBe(true);
        expect(navigate).toHaveBeenCalledWith(['/dashboard']);
        http.verify();
        await fixture.whenStable();
    });

    it('selects a site before opening its dashboard', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 120, 45), statsWithTraffic('site-beta', 30, 12))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            },
            {
                id: 'site-beta',
                user_id: 'user-1',
                domain: 'beta.example.com',
                created_at: '2026-01-02T00:00:00Z'
            }
        ]);
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const cards = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('.hk-overview-card__content'));
        const betaCard = cards.find((card) => card.textContent?.includes('beta.example.com'));
        expect(betaCard).toBeTruthy();

        betaCard?.click();
        fixture.detectChanges();

        expect(siteService.activeSite()?.id).toBe('site-beta');
        expect(navigate).toHaveBeenCalledWith(['/dashboard']);
    });

    it('opens a site dashboard from keyboard activation on a site card', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 120, 45))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            }
        ]);
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigate').mockResolvedValue(true);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const card = fixture.nativeElement.querySelector('.hk-overview-card__content[role="link"]') as HTMLElement;
        card.dispatchEvent(new KeyboardEvent('keydown', { key: 'Enter' }));
        fixture.detectChanges();

        expect(siteService.activeSite()?.id).toBe('site-alpha');
        expect(navigate).toHaveBeenCalledWith(['/dashboard']);
    });

    it('can sort cards by pageviews', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 30, 12), statsWithTraffic('site-beta', 120, 45))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            },
            {
                id: 'site-beta',
                user_id: 'user-1',
                domain: 'beta.example.com',
                created_at: '2026-01-02T00:00:00Z'
            }
        ]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        (fixture.componentInstance as unknown as { setSort: (value: 'pageviews') => void }).setSort('pageviews');
        fixture.detectChanges();

        const headings = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('.hk-overview-card__identity h2')).map((heading) => heading.textContent?.trim());
        expect(headings).toEqual(['beta.example.com', 'alpha.example.com']);
    });

    it('remembers the selected sort order', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 30, 12), statsWithTraffic('site-beta', 120, 45))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            }
        ]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        (fixture.componentInstance as unknown as { setSort: (value: 'visitors') => void }).setSort('visitors');

        expect(JSON.parse(localStorage.getItem('hitkeep.overviewSort') ?? '""')).toBe('visitors');
    });

    it('restores the stored sort order', () => {
        localStorage.setItem('hitkeep.overviewSort', JSON.stringify('pageviews'));
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 30, 12), statsWithTraffic('site-beta', 120, 45))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            },
            {
                id: 'site-beta',
                user_id: 'user-1',
                domain: 'beta.example.com',
                created_at: '2026-01-02T00:00:00Z'
            }
        ]);
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const headings = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('.hk-overview-card__identity h2')).map((heading) => heading.textContent?.trim());
        expect(headings).toEqual(['beta.example.com', 'alpha.example.com']);
    });

    it('groups sites from every team when the user belongs to several teams', () => {
        const teams = TestBed.inject(TeamService);
        const first = { id: 'team-a', name: 'Client A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'Main team' };
        teams.applyTeams({ teams: [first, second], active_team_id: second.id });
        siteService.applySites([site('site-main', 'main.example.test')]);
        const fetchOverview = vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(
            of({
                sites: [statsWithTraffic('site-client', 30, 10), statsWithTraffic('site-main', 90, 40)],
                teams: [
                    { id: first.id, name: first.name, logo_url: '', sites: [site('site-client', 'client.example.test')] },
                    { id: second.id, name: second.name, logo_url: '', sites: [site('site-main', 'main.example.test')] }
                ]
            })
        );

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        expect(fetchOverview.mock.calls.every((call) => call[2] === 'teams')).toBe(true);
        const groups = Array.from(fixture.nativeElement.querySelectorAll('.hk-overview-team')) as HTMLElement[];
        expect(groups.map((group) => group.querySelector('.hk-overview-team__name')?.textContent?.trim())).toEqual(['Main team', 'Client A']);
        expect(groups[0].querySelector('.hk-overview-team__active')?.textContent).toContain('Active team');
        expect(groups[0].querySelector('.hk-overview-team__avatar')).not.toBeNull();
        expect(groups[0].querySelector('.hk-overview-card__identity h3')?.textContent?.trim()).toBe('main.example.test');
        expect(groups[0].querySelector('.hk-overview-team__count')?.textContent).toContain('1 site');
        expect(groups[1].querySelector('.hk-overview-team__switch')).not.toBeNull();
        expect(groups[1].textContent).toContain('client.example.test');
        expect(groups[1].textContent).toContain('30');
    });

    it('matches team names while filtering and shows the active empty team add-site action', () => {
        const teams = TestBed.inject(TeamService);
        const context = TestBed.inject(MainLayoutContextService);
        const first = { id: 'team-a', name: 'Client A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'Main team' };
        teams.applyTeams({ teams: [first, second], active_team_id: second.id });
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(
            of({
                sites: [statsWithTraffic('site-client-1', 30, 10), statsWithTraffic('site-client-2', 15, 5)],
                teams: [
                    { id: first.id, name: first.name, logo_url: '', sites: [site('site-client-1', 'alpha.example.test'), site('site-client-2', 'beta.example.test')] },
                    { id: second.id, name: second.name, logo_url: '', sites: [] }
                ]
            })
        );

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const element = fixture.nativeElement as HTMLElement;
        const activeEmptyButton = element.querySelector('.hk-overview-team__empty button') as HTMLButtonElement | null;
        expect(activeEmptyButton?.textContent).toContain('Add site');
        activeEmptyButton?.click();
        expect(context.isAddSiteVisible()).toBe(true);

        const search = element.querySelector('#overview-site-search') as HTMLInputElement;
        search.value = 'Client A';
        search.dispatchEvent(new Event('input'));
        fixture.detectChanges();

        expect(element.querySelectorAll('.hk-overview-team')).toHaveLength(1);
        expect(element.querySelectorAll('.hk-overview-card')).toHaveLength(2);

        search.value = 'alpha';
        search.dispatchEvent(new Event('input'));
        fixture.detectChanges();

        expect(element.querySelector('.hk-overview-team__count')?.textContent?.trim()).toBe('1 site');
    });

    it('reorders teams without refetching grouped overview stats when switching active team', () => {
        const teams = TestBed.inject(TeamService);
        const first = { id: 'team-a', name: 'Client A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'Main team' };
        teams.applyTeams({ teams: [first, second], active_team_id: second.id });
        siteService.applySites([site('site-main', 'main.example.test')]);
        const fetchOverview = vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(
            of({
                sites: [statsWithTraffic('site-client', 30, 10), statsWithTraffic('site-main', 90, 40)],
                teams: [
                    { id: first.id, name: first.name, logo_url: '', sites: [site('site-client', 'client.example.test')] },
                    { id: second.id, name: second.name, logo_url: '', sites: [site('site-main', 'main.example.test')] }
                ]
            })
        );

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();
        expect(fetchOverview).toHaveBeenCalledTimes(2);

        teams.activeTeamId.set(first.id);
        siteService.applySites([site('site-client', 'client.example.test')]);
        fixture.detectChanges();

        expect(fetchOverview).toHaveBeenCalledTimes(2);
        const names = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('.hk-overview-team__name')).map((el) => el.textContent?.trim());
        expect(names).toEqual(['Client A', 'Main team']);
    });

    it('switches to the site team before opening a site from another team', () => {
        const teams = TestBed.inject(TeamService);
        const context = TestBed.inject(MainLayoutContextService);
        const first = { id: 'team-a', name: 'Client A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'Main team' };
        teams.applyTeams({ teams: [first, second], active_team_id: second.id });
        const clientSite = site('site-client', 'client.example.test');
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(
            of({
                sites: [statsWithTraffic('site-client', 30, 10)],
                teams: [
                    { id: first.id, name: first.name, logo_url: '', sites: [clientSite] },
                    { id: second.id, name: second.name, logo_url: '', sites: [] }
                ]
            })
        );
        const openSiteInTeam = vi.spyOn(context, 'openSiteInTeam').mockImplementation(() => undefined);
        const onSiteSelected = vi.spyOn(context, 'onSiteSelected').mockImplementation(() => undefined);

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();
        (fixture.nativeElement.querySelector('.hk-overview-team .hk-overview-card__content') as HTMLElement).click();

        expect(openSiteInTeam).toHaveBeenCalledWith(first.id, clientSite);
        expect(onSiteSelected).not.toHaveBeenCalled();
    });

    it('shows an error with retry when the first grouped load fails, then recovers on refresh', () => {
        const teams = TestBed.inject(TeamService);
        const first = { id: 'team-a', name: 'Client A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'Main team' };
        teams.applyTeams({ teams: [first, second], active_team_id: second.id });
        let failing = true;
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockImplementation(() =>
            failing
                ? throwError(() => new Error('unavailable'))
                : of({
                      sites: [statsWithTraffic('site-client', 30, 10)],
                      teams: [
                          { id: first.id, name: first.name, logo_url: '', sites: [site('site-client', 'client.example.test')] },
                          { id: second.id, name: second.name, logo_url: '', sites: [] }
                      ]
                  })
        );

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const element = fixture.nativeElement as HTMLElement;
        expect(element.querySelector('[aria-busy="true"]')).toBeNull();
        expect(element.querySelector('#overview-load-failed-title')?.textContent).toContain('Could not load your teams');
        const retry = Array.from(element.querySelectorAll('button')).find((button) => button.textContent?.includes('Retry'));
        expect(retry).toBeDefined();

        failing = false;
        retry!.click();
        fixture.detectChanges();

        expect(element.querySelector('#overview-load-failed-title')).toBeNull();
        expect(element.querySelectorAll('.hk-overview-team').length).toBe(2);
        expect(element.textContent).toContain('client.example.test');
    });

    it('keeps empty teams visible on an unfiltered overview and hides them while searching', () => {
        const teams = TestBed.inject(TeamService);
        const first = { id: 'team-a', name: 'Client A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'Main team' };
        teams.applyTeams({ teams: [first, second], active_team_id: second.id });
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(
            of({
                sites: [statsWithTraffic('site-client', 30, 10)],
                teams: [
                    { id: first.id, name: first.name, logo_url: '', sites: [site('site-client', 'client.example.test')] },
                    { id: second.id, name: second.name, logo_url: '', sites: [] }
                ]
            })
        );

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const element = fixture.nativeElement as HTMLElement;
        const teamNames = () => Array.from(element.querySelectorAll('.hk-overview-team__name')).map((name) => name.textContent?.trim());
        expect(teamNames()).toEqual(['Main team', 'Client A']);
        const emptyTeam = element.querySelectorAll('.hk-overview-team')[0];
        expect(emptyTeam.querySelector('.hk-overview-team__empty')?.textContent).toContain('No sites in this team yet.');
        expect(emptyTeam.querySelector('.hk-overview-card')).toBeNull();

        const search = element.querySelector('#overview-site-search') as HTMLInputElement;
        search.value = 'client';
        search.dispatchEvent(new Event('input'));
        fixture.detectChanges();

        expect(teamNames()).toEqual(['Client A']);
    });

    it('keeps every team heading visible when all teams are empty', () => {
        const teams = TestBed.inject(TeamService);
        const first = { id: 'team-a', name: 'Client A', role: 'owner' as const, logo_url: '', created_at: '' };
        const second = { ...first, id: 'team-b', name: 'Main team' };
        teams.applyTeams({ teams: [first, second], active_team_id: second.id });
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(
            of({
                sites: [],
                teams: [
                    { id: first.id, name: first.name, logo_url: '', sites: [] },
                    { id: second.id, name: second.name, logo_url: '', sites: [] }
                ]
            })
        );

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const element = fixture.nativeElement as HTMLElement;
        expect(element.querySelectorAll('.hk-overview-team').length).toBe(2);
        expect(element.querySelector('.hk-overview-team__switch')).not.toBeNull();
        expect(element.querySelector('#overview-no-sites-title')).toBeNull();
    });

    it('keeps the single-team overview when the user has one team', () => {
        const teams = TestBed.inject(TeamService);
        teams.applyTeams({ teams: [{ id: 'team-a', name: 'Only', role: 'owner', logo_url: '', created_at: '' }], active_team_id: 'team-a' });
        siteService.applySites([site('site-alpha', 'alpha.example.test')]);
        const fetchOverview = vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 10, 5))));

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        expect(fetchOverview.mock.calls.every((call) => call[2] === 'team')).toBe(true);
        expect(fixture.nativeElement.querySelector('.hk-overview-team')).toBeNull();
        expect(fixture.nativeElement.textContent).toContain('alpha.example.test');
    });

    it('labels search and repeated dashboard actions for assistive technology', () => {
        vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 120, 45), statsWithTraffic('site-beta', 30, 12))));
        siteService.applySites([
            {
                id: 'site-alpha',
                user_id: 'user-1',
                domain: 'alpha.example.com',
                created_at: '2026-01-01T00:00:00Z'
            },
            {
                id: 'site-beta',
                user_id: 'user-1',
                domain: 'beta.example.com',
                created_at: '2026-01-02T00:00:00Z'
            }
        ]);

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const searchLabel = fixture.nativeElement.querySelector('label[for="overview-site-search"]') as HTMLLabelElement;
        const dashboardLinks = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('.hk-overview-card__content[role="link"][aria-label^="Open dashboard for"]'));

        expect(searchLabel.textContent?.trim()).toBe('Filter sites');
        expect(dashboardLinks.map((link) => link.getAttribute('aria-label'))).toEqual(['Open dashboard for alpha.example.com', 'Open dashboard for beta.example.com']);
        expect(dashboardLinks.every((link) => link.getAttribute('tabindex') === '0')).toBe(true);
    });

    it('defaults the overview report range to the shared report default', () => {
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const reportRange = TestBed.inject(ReportRangePreferencesService);
        expect(reportRange.selectedRange().value).toBe('today');
    });

    it('restores the last selected overview report range', () => {
        localStorage.setItem('hitkeep.reportRange', JSON.stringify({ value: 'today' }));

        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const reportRange = TestBed.inject(ReportRangePreferencesService);
        expect(reportRange.selectedRange().value).toBe('today');
    });

    it('persists the selected overview report range', () => {
        fixture = TestBed.createComponent(OverviewPage);
        fixture.detectChanges();

        const range = DEFAULT_RANGE_OPTIONS.find((option) => option.value === '7d') as RangeOption;
        const toolbar = fixture.debugElement.query(By.directive(RangeToolbar)).componentInstance as RangeToolbar;
        toolbar.rangeChange.emit({ value: range });

        expect(JSON.parse(localStorage.getItem('hitkeep.reportRange') ?? '{}')).toEqual({ value: '7d' });
    });

    it('recomputes relative ranges when the overview is refreshed', () => {
        vi.useFakeTimers();
        try {
            vi.setSystemTime(new Date('2026-07-01T12:00:00.000Z'));
            const fetchOverview = vi.spyOn(statsService, 'fetchSitesOverviewStats').mockReturnValue(of(overviewResponse(statsWithTraffic('site-alpha', 10, 4))));
            siteService.applySites([
                {
                    id: 'site-alpha',
                    user_id: 'user-1',
                    domain: 'alpha.example.com',
                    created_at: '2026-01-01T00:00:00Z'
                }
            ]);

            fixture = TestBed.createComponent(OverviewPage);
            fixture.detectChanges();

            expect(fetchOverview.mock.calls[0]?.[1]).toBe('2026-07-01T12:00:00.000Z');

            vi.setSystemTime(new Date('2026-07-02T12:00:00.000Z'));
            (fixture.componentInstance as unknown as { refreshOverview: () => void }).refreshOverview();
            fixture.detectChanges();

            expect(fetchOverview).toHaveBeenCalledTimes(4);
            expect(fetchOverview.mock.calls[2]?.[1]).toBe('2026-07-02T12:00:00.000Z');
        } finally {
            vi.useRealTimers();
        }
    });
});

function site(id: string, domain: string): Site {
    return { id, domain, user_id: 'owner', created_at: '' };
}

function overviewResponse(...sites: SiteOverviewStats[]): SitesOverviewStatsResponse {
    return { sites };
}

function statsError(siteId: string): SiteOverviewStats {
    return {
        site_id: siteId,
        status: 'error',
        total_pageviews: 0,
        unique_sessions: 0,
        bounce_rate: 0,
        chart_data: [],
        error: 'stats_unavailable'
    };
}

function statsWithTraffic(siteId: string, pageviews: number, visitors: number): SiteOverviewStats {
    return {
        site_id: siteId,
        status: 'ready',
        total_pageviews: pageviews,
        unique_sessions: visitors,
        bounce_rate: 42.5,
        chart_data: [
            { time: '2026-07-01T00:00:00Z', pageviews: Math.max(1, Math.round(pageviews / 3)), visitors: Math.max(1, Math.round(visitors / 3)) },
            { time: '2026-07-02T00:00:00Z', pageviews, visitors }
        ]
    };
}
