import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ApplicationRef, signal } from '@angular/core';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { TRANSLOCO_LOCALE_CONFIG, TRANSLOCO_LOCALE_LANG_MAPPING, TranslocoLocaleService } from '@jsverse/transloco-locale';
import { of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';

import { AnalyticsService } from '@services/analytics.service';
import { StatsService } from '@features/analytics/services/stats.service';
import { SiteService } from '@features/sites/services/site.service';
import en from '../../../../public/i18n/en.json';
import { Goals } from './goals';
import { AccessService } from '@services/access.service';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { Goal, GoalSeriesPoint, SiteStats } from '@models/analytics.types';
import { emptySiteStats } from '@testing/empty-site-stats';
import type { KpiComparisonCard } from '@features/analytics/components/kpi-comparison-metric';

interface GoalsReporting {
    kpis: () => KpiComparisonCard[];
    loadReporting: (siteId: string, from: string, to: string, cohortIds: string[], seriesIds: string[]) => void;
    baselineStats: () => SiteStats | null;
    goalsError: () => boolean;
    goalSeries: () => GoalSeriesPoint[];
    comparisonGoalSeries: () => GoalSeriesPoint[];
    refresh: (mode?: 'blocking' | 'background') => void;
    deleteGoal: (goal: Goal) => void;
    onDefinitionsChanged: () => void;
}

describe('Goals', () => {
    const stats = emptySiteStats({
        unique_sessions: 4,
        top_pages: [{ name: '/pricing', value: 8 }]
    });
    const statsServiceStub = {
        fetchStats: vi.fn<StatsService['fetchStats']>(() => of(stats))
    };
    const analyticsServiceStub = {
        getGoals: vi.fn<AnalyticsService['getGoals']>(() => of([])),
        getGoalTimeseries: vi.fn<AnalyticsService['getGoalTimeseries']>(() => of([])),
        deleteGoal: vi.fn<AnalyticsService['deleteGoal']>(() => of(undefined))
    };
    const goal: Goal = { id: 'goal-1', site_id: 'site-1', name: 'Pricing', type: 'path', value: '/pricing', created_at: '2026-01-01T00:00:00Z' };
    const createReporting = () => TestBed.runInInjectionContext(() => new Goals()) as unknown as GoalsReporting;

    beforeEach(async () => {
        statsServiceStub.fetchStats.mockReset();
        analyticsServiceStub.getGoals.mockReset();
        analyticsServiceStub.getGoalTimeseries.mockReset();
        analyticsServiceStub.deleteGoal.mockClear();

        await TestBed.configureTestingModule({
            imports: [
                TranslocoTestingModule.forRoot({
                    langs: { en },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    }
                })
            ],
            providers: [
                {
                    provide: SiteService,
                    useValue: {
                        activeSite: signal({
                            id: 'site-1',
                            user_id: 'user-1',
                            domain: 'goals.test',
                            created_at: '2026-05-01T00:00:00Z'
                        }),
                        isLoading: signal(false)
                    }
                },
                { provide: StatsService, useValue: statsServiceStub },
                { provide: AnalyticsService, useValue: analyticsServiceStub },
                { provide: AccessService, useValue: { canSite: () => true } },
                ConfirmationService,
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                {
                    provide: TranslocoLocaleService,
                    useValue: {
                        langChanges$: of('en'),
                        localeChanges$: of('en'),
                        getLocale: () => 'en-US',
                        localizeNumber: (value: number) => value.toString(),
                        localizeDate: (value: Date) => value.toISOString()
                    }
                },
                { provide: TRANSLOCO_LOCALE_CONFIG, useValue: {} },
                { provide: TRANSLOCO_LOCALE_LANG_MAPPING, useValue: { en: 'en-US' } }
            ]
        }).compileComponents();
    });

    it('opens the first goal editor from setup without rendering an empty report', async () => {
        analyticsServiceStub.getGoals.mockReturnValueOnce(of([]));
        const fixture = TestBed.createComponent(Goals);
        await fixture.whenStable();

        const page: HTMLElement = fixture.nativeElement;
        const callout = page.querySelector('[data-testid="goals-setup-callout"]')!;
        expect(page.querySelector('app-conversion-subject-card')).toBeNull();
        expect(page.querySelector('app-report-range-toolbar')).toBeNull();
        expect(callout.querySelector('[data-testid="setup-callout-copy-agent-prompt"]')).not.toBeNull();
        callout.querySelector<HTMLButtonElement>('[data-testid="setup-callout-primary-action"] button')!.click();
        expect(fixture.componentInstance['editorVisible']()).toBe(true);
    });

    it('presents one reporting subject and exactly three conversion KPIs', async () => {
        analyticsServiceStub.getGoals.mockReturnValueOnce(
            of([
                { site_id: 'site-1', id: 'goal-1', name: 'Pricing', type: 'path', value: '/pricing', created_at: '2026-01-01T00:00:00Z' },
                { site_id: 'site-1', id: 'goal-2', name: 'Checkout', type: 'path', value: '/checkout', created_at: '2026-01-01T00:00:00Z' }
            ])
        );
        const component = TestBed.runInInjectionContext(() => new Goals()) as unknown as {
            kpis: () => { label: string }[];
            subjectOptions: () => { label: string; value: string | null }[];
            selectGoal: (id: string | null) => void;
            selectedGoalId: () => string | null;
            trafficGoalIds: () => string[];
            trafficEnabled: () => boolean;
        };
        expect(component.kpis().length).toBe(3);
        expect(component.subjectOptions()[0].value).toBeNull();
        expect(component.trafficEnabled()).toBe(false);
        await TestBed.inject(ApplicationRef).whenStable();
        expect(component.trafficGoalIds()).toEqual(['goal-1', 'goal-2']);
        component.selectGoal('goal-2');
        expect(component.trafficGoalIds()).toEqual(['goal-2']);
        component.selectGoal(null);
        expect(component.selectedGoalId()).toBeNull();
    });

    it('passes both route rules to current and comparison conversion series', () => {
        vi.spyOn(TestBed.inject(ActivatedRoute), 'queryParamMap', 'get').mockReturnValue(of(convertToParamMap({ filter: ['path[contains]:city', 'path[neq]:/preview'] })));
        const component = createReporting();
        component.loadReporting('site-1', '2026-07-01', '2026-07-03', [goal.id], [goal.id]);
        const calls = analyticsServiceStub.getGoalTimeseries.mock.calls;
        expect(calls.map((args) => args[4])).toEqual(
            Array(2).fill([
                { type: 'path', operator: 'contains', value: 'city' },
                { type: 'path', operator: 'neq', value: '/preview' }
            ])
        );
        expect(calls[0][1]).not.toBe(calls[1][1]);
    });

    it('ignores a late goal series response after the reporting scope changes', () => {
        const component = TestBed.runInInjectionContext(() => new Goals()) as unknown as {
            loadReporting: (siteID: string, from: string, to: string, cohortIDs: string[], seriesIDs: string[]) => void;
            goalSeries: () => { time: string; conversions: number }[];
        };
        const first = new Subject<GoalSeriesPoint[]>();
        const second = new Subject<GoalSeriesPoint[]>();
        analyticsServiceStub.getGoalTimeseries.mockReturnValueOnce(first).mockReturnValueOnce(of([])).mockReturnValueOnce(second);

        component.loadReporting('site-1', '2026-07-01', '2026-07-02', ['goal-1'], ['goal-1']);
        component.loadReporting('site-1', '2026-07-01', '2026-07-02', ['goal-2'], ['goal-2']);
        first.next([{ time: '2026-07-01', conversions: 1 }]);
        second.next([{ time: '2026-07-01', conversions: 2 }]);
        second.complete();

        expect(component.goalSeries()).toEqual([{ time: '2026-07-01', conversions: 2 }]);
    });

    it('retains a dated snapshot only for the same goal and discards it on access loss', () => {
        const page = TestBed.runInInjectionContext(() => new Goals());
        const load = (id: string, day: string) => page['loadReporting']('site-1', day, day, [id], [id]);
        const time = '2026-07-01T00:00:00Z';
        analyticsServiceStub.getGoalTimeseries.mockReturnValue(of([{ time, conversions: 7 }]));
        load(goal.id, time);
        const prior = page['seriesRange']()!;
        statsServiceStub.fetchStats.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 503 })));
        load(goal.id, '2026-07-02T00:00:00Z');
        expect(page['seriesFailed']()).toBe(true);
        expect(page['retainedPeriod']()).toBe(formatCompactComparisonPeriod(prior, 'en-US'));
        expect(page['kpis']()[0].value).toBe(7);

        const pending = new Subject<GoalSeriesPoint[]>();
        analyticsServiceStub.getGoalTimeseries.mockReturnValueOnce(pending);
        load('goal-2', time);
        expect(page['seriesRange']()).toBeNull();
        expect(page['goalSeries']()).toEqual([]);
        expect(page['baselineStats']()).toBeNull();
        pending.error(new HttpErrorResponse({ status: 503 }));
        expect(page['seriesFailed']()).toBe(true);
        expect(page['seriesLoading']()).toBe(false);
        expect(page['stats']()).toBeNull();
        expect(page['comparisonGoalSeries']()).toEqual([]);

        load('goal-2', time);
        expect(page['seriesFailed']()).toBe(false);
        analyticsServiceStub.getGoalTimeseries.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 403 })));
        load('goal-2', time);
        expect(page['seriesRange']()).toBeNull();
        expect(page['stats']()).toBeNull();
        expect(page['baselineStats']()).toBeNull();
    });

    it('hides failed goal totals and retries the report without reloading traffic records or definitions', async () => {
        analyticsServiceStub.getGoals.mockReturnValueOnce(of([goal]));
        analyticsServiceStub.getGoalTimeseries.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 503 })));
        const fixture = TestBed.createComponent(Goals);
        const root: HTMLElement = fixture.nativeElement;
        await vi.waitFor(() => {
            TestBed.tick();
            expect(root.querySelector('[data-testid="series-error"] button')).not.toBeNull();
        });
        expect(root.querySelector('app-series-chart, app-kpi-comparison-cards')).toBeNull();
        expect(root.querySelector('[data-testid="goals-table"]')).not.toBeNull();
        expect(root.querySelector('app-conversion-subject-card')).not.toBeNull();
        analyticsServiceStub.getGoalTimeseries.mockClear();
        statsServiceStub.fetchStats.mockClear();
        root.querySelector<HTMLButtonElement>('[data-testid="series-error"] button')!.click();
        TestBed.tick();
        expect(analyticsServiceStub.getGoals).toHaveBeenCalledTimes(1);
        expect(analyticsServiceStub.getGoalTimeseries).toHaveBeenCalledTimes(2);
        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(2);
        expect(fixture.componentInstance['trafficRefreshKey']()).toBe(0);
        expect(root.querySelector('app-series-chart')?.textContent).toContain(en.goals.series.emptyTitle);
        expect(root.querySelector('app-series-chart [role="group"]')?.getAttribute('aria-label')).toContain(en.goals.series.title);
        expect(root.querySelectorAll('app-kpi-card')).toHaveLength(3);
    });

    it('loads only baseline suggestions for an empty goal cohort on entry and refresh', async () => {
        const component = createReporting();
        await TestBed.inject(ApplicationRef).whenStable();

        expect(component.kpis().map((kpi) => kpi.value)).toEqual([0, 0, 0]);
        expect(component.baselineStats()?.top_pages).toEqual(stats.top_pages);
        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(1);

        component.refresh();
        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(2);
        component.refresh('background');
        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(3);
        expect(statsServiceStub.fetchStats.mock.calls.every((args) => args[3]?.length === 0 && args[4]?.length === 0)).toBe(true);
        expect(analyticsServiceStub.getGoalTimeseries).not.toHaveBeenCalled();
    });

    it('keeps the session baselines when the previous conversion series fails', () => {
        const component = createReporting();
        const current = { from: new Date(2026, 11, 8).toISOString(), to: new Date(2026, 11, 8, 14, 37, 33, 524).toISOString() };
        const previous = { from: new Date(2026, 11, 7).toISOString(), to: new Date(2026, 11, 7, 14, 37, 33, 524).toISOString() };
        const comparison = { ...stats, total_conversions: 0 };
        statsServiceStub.fetchStats.mockReturnValueOnce(of({ ...stats, unique_sessions: 2, comparison: { ...comparison, unique_sessions: 0 } })).mockReturnValueOnce(of({ ...stats, comparison: { ...comparison, unique_sessions: 8 } }));
        analyticsServiceStub.getGoalTimeseries.mockReturnValueOnce(of([{ time: current.from, conversions: 2 }])).mockReturnValueOnce(throwError(() => new Error('Previous series unavailable')));

        component.loadReporting('site-1', current.from, current.to, [goal.id], [goal.id]);

        expect(statsServiceStub.fetchStats.mock.calls.map((args) => args[7])).toEqual([previous, previous]);
        expect(analyticsServiceStub.getGoalTimeseries.mock.lastCall?.slice(1, 3)).toEqual([previous.from, previous.to]);
        expect(component.kpis().map((card) => card.value)).toEqual([2, 2, 50]);
        expect(component.kpis().map((card) => card.previous)).toEqual([null, { period: previous, value: 0 }, { period: previous, value: 0 }]);
    });

    it('preserves the definitions error without loading an empty report', async () => {
        const definitions = new Subject<Goal[]>();
        analyticsServiceStub.getGoals.mockReturnValueOnce(definitions);
        const component = createReporting();
        TestBed.tick();

        component.refresh('background');
        expect(statsServiceStub.fetchStats).not.toHaveBeenCalled();
        definitions.error(new Error('Definitions unavailable'));
        await TestBed.inject(ApplicationRef).whenStable();
        component.refresh('background');

        expect(component.goalsError()).toBe(true);
        expect(statsServiceStub.fetchStats).not.toHaveBeenCalled();
        expect(analyticsServiceStub.getGoalTimeseries).not.toHaveBeenCalled();

        component.refresh();
        await TestBed.inject(ApplicationRef).whenStable();
        expect(component.goalsError()).toBe(false);
        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(1);
    });

    it('clears the report and cancels the in-flight cohort after deleting the last goal', async () => {
        analyticsServiceStub.getGoals.mockReturnValueOnce(of([goal]));
        const conversion = { time: '2026-07-01', conversions: 2 };
        analyticsServiceStub.getGoalTimeseries.mockReturnValue(of([conversion]));
        statsServiceStub.fetchStats.mockReturnValueOnce(of({ ...stats, unique_sessions: 2 }));
        const component = createReporting();
        await TestBed.inject(ApplicationRef).whenStable();
        expect(component.kpis().map((kpi) => kpi.value)).toEqual([2, 2, 50]);

        const staleCohort = new Subject<SiteStats>();
        statsServiceStub.fetchStats.mockReturnValueOnce(staleCohort);
        component.refresh();
        expect(staleCohort.observed).toBe(true);
        const baseline = new Subject<SiteStats>();
        statsServiceStub.fetchStats.mockReturnValueOnce(baseline);
        component.deleteGoal(goal);
        await TestBed.inject(ApplicationRef).whenStable();
        const staleSubscribed = staleCohort.observed;
        staleCohort.next(stats);
        staleCohort.complete();

        expect(analyticsServiceStub.deleteGoal).toHaveBeenCalledWith('site-1', goal.id);
        expect(staleSubscribed).toBe(false);
        expect(component.kpis().map((kpi) => kpi.value)).toEqual([0, 0, 0]);
        expect(component.goalSeries()).toEqual([]);
        expect(component.comparisonGoalSeries()).toEqual([]);
        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(5);
        expect(analyticsServiceStub.getGoalTimeseries).toHaveBeenCalledTimes(4);

        baseline.next({ ...stats, top_pages: [{ name: '/docs', value: 6 }] });
        baseline.complete();
        expect(component.baselineStats()?.top_pages).toEqual([{ name: '/docs', value: 6 }]);
    });

    it('loads the cohort and both series after creating the first goal', async () => {
        const component = createReporting();
        await TestBed.inject(ApplicationRef).whenStable();
        statsServiceStub.fetchStats.mockClear();
        analyticsServiceStub.getGoalTimeseries.mockClear();

        analyticsServiceStub.getGoals.mockReturnValueOnce(of([goal]));
        analyticsServiceStub.getGoalTimeseries.mockReturnValueOnce(of([{ time: '2026-07-01', conversions: 2 }]));
        statsServiceStub.fetchStats.mockReturnValueOnce(of({ ...stats, unique_sessions: 2 }));
        component.onDefinitionsChanged();
        await TestBed.inject(ApplicationRef).whenStable();

        expect(statsServiceStub.fetchStats).toHaveBeenCalledTimes(2);
        const [[, from, to], [, previousFrom, previousTo]] = analyticsServiceStub.getGoalTimeseries.mock.calls;
        expect(statsServiceStub.fetchStats).toHaveBeenNthCalledWith(1, 'site-1', from, to, [], [goal.id], [], undefined, { from: previousFrom, to: previousTo });
        expect(analyticsServiceStub.getGoalTimeseries).toHaveBeenCalledTimes(2);
        expect(component.kpis().map((kpi) => kpi.value)).toEqual([2, 2, 50]);
    });
});
