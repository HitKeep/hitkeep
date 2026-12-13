import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';
import { SeriesChart, snapChartRange } from '@features/analytics/components/series-chart';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { SearchConsoleExploreService, SearchContext, WebReport } from '@services/search-console-explore.service';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';
import { SearchContextChart, SearchContextSession } from './context-chart';

const range = { from: '2026-06-01', to: '2026-06-03', mapping_revision: '17e7b518-603b-44bb-a5ae-b63bdd5cf31b' };
const metrics = { clicks: 8, impressions: 32, ctr: 0.25, average_position: 1.5 };
const report: WebReport = {
    ...range,
    scope: 'overall',
    data_source: 'google_search_console',
    coverage: { dataset: 'property', covered_days: 3, missing_days: 0, unsupported_days: 0, empty_days: 2, truncated: false, partial: false, last_imported_at: null, last_published_at: null },
    overview: metrics,
    previous: { from: '2026-05-29', to: '2026-05-31', overview: { clicks: 4, impressions: 20, ctr: 0.2, average_position: 2.75 } },
    series: [
        { date: range.from, status: 'available', metrics },
        { date: '2026-06-02', status: 'empty', metrics: { clicks: 0, impressions: 0, ctr: null, average_position: null } },
        { date: range.to, status: 'empty', metrics: { clicks: 0, impressions: 0, ctr: null, average_position: null } }
    ],
    table: null
};
const traffic: SearchContext = {
    ...range,
    series: [
        { date: range.to, sessions: 0, ai_referrals: 0, ai_requests: null },
        { date: range.from, sessions: 1200, ai_referrals: 3, ai_requests: 10 }
    ]
};

describe('SearchContextChart', () => {
    const context = vi.fn<SearchConsoleExploreService['context']>();
    let fixture: ComponentFixture<SearchContextChart>;
    let el: HTMLElement;

    beforeEach(() => {
        context.mockReset().mockReturnValue(of(traffic));
        TestBed.configureTestingModule({
            imports: [
                SearchContextChart,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    preloadLangs: true,
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true }
                })
            ],
            providers: [
                SearchContextSession,
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US', de: 'de-DE' } }),
                { provide: SiteAnnotationsService, useValue: { annotations: signal([]), canWrite: signal(false), load: vi.fn() } },
                { provide: SearchConsoleExploreService, useValue: { context } }
            ]
        });
    });

    function render(data: WebReport = report) {
        fixture = TestBed.createComponent(SearchContextChart);
        el = fixture.nativeElement;
        fixture.componentRef.setInput('site', 'site-a');
        fixture.componentRef.setInput('report', data);
    }

    function chart(): SeriesChart {
        return fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
    }

    function keys() {
        return chart()
            .series()
            .map((series) => series.key);
    }

    async function click(selector: string, index: number) {
        el.querySelectorAll<HTMLButtonElement>(selector)[index].click();
        await fixture.whenStable();
    }

    it.each([
        ['2026-03-07', '2026-03-08', '2026-03-09'],
        ['2026-10-31', '2026-11-01', '2026-11-02']
    ])('keeps Pacific dates on both sides of a clock change starting %s', async (from, middle, to) => {
        context.mockReturnValue(of({ ...range, from, to, series: [] }));
        render({ ...report, from, to, series: [from, middle, to].map((date) => ({ date, status: 'available' as const, metrics })) });
        await fixture.whenStable();
        const selected = vi.fn();
        fixture.componentInstance.rangeZoom.subscribe(selected);
        const plot = chart();
        expect(plot.zoomEnabled()).toBe(true);
        const period = plot.currentPeriod()!;
        expect(period).toEqual({ from: from + 'T00:00:00.000Z', to: to + 'T23:59:59.999Z' });
        plot.rangeZoom.emit(snapChartRange(plot.data(), period, [1, 0], [90, 2])!);
        plot.rangeZoom.emit(snapChartRange(plot.data(), period, [1, 2], [90, 160])!);
        expect(selected.mock.calls).toEqual([[{ from, to: middle }], [{ from: middle, to }]]);
        expect(context).toHaveBeenCalledTimes(1);
    });

    it('ignores full, clipped, out-of-range, stale and disabled gestures', async () => {
        render();
        await fixture.whenStable();
        const selected = vi.fn();
        const reset = vi.fn();
        fixture.componentInstance.rangeZoom.subscribe(selected);
        fixture.componentInstance.zoomReset.subscribe(reset);
        const plot = chart();
        const period = plot.currentPeriod()!;
        const valid = { from: period.from, to: '2026-06-02T23:59:59.999Z' };
        plot.rangeZoom.emit(period);
        plot.rangeZoom.emit({ ...valid, from: '2026-05-31T00:00:00.000Z' });
        plot.rangeZoom.emit({ ...valid, to: '2026-06-02T10:30:00.000Z' });
        plot.rangeZoom.emit({ ...valid, to: '2026-06-01T23:59:59.999Z' });
        fixture.componentRef.setInput('zoomed', true);
        for (const disabled of ['stale', 'zoomDisabled']) {
            fixture.componentRef.setInput(disabled, true);
            await fixture.whenStable();
            expect(plot.zoomEnabled()).toBe(false);
            plot.rangeZoom.emit(valid);
            fixture.debugElement.query(By.directive(SeriesChart)).triggerEventHandler('zoomReset');
            fixture.componentRef.setInput(disabled, false);
        }
        expect(selected).not.toHaveBeenCalled();
        expect(reset).not.toHaveBeenCalled();
    });

    it('does not offer a drag for a single day', async () => {
        context.mockReturnValue(of({ ...range, to: range.from, series: [] }));
        render({ ...report, to: range.from, series: [report.series[0]] });
        await fixture.whenStable();
        expect(chart().zoomEnabled()).toBe(false);
        expect(chart().currentPeriod()).toBeNull();
    });

    it('aligns sparse site data by date and preserves nulls, observed zeros and accessible daily totals', async () => {
        render();
        await fixture.whenStable();
        expect(TestBed.inject(SiteAnnotationsService).load).toHaveBeenCalledTimes(1);
        expect(context).toHaveBeenCalledWith('site-a', range);
        expect(keys()).toEqual(['clicks', 'sessions']);
        expect(chart().showZeroValues()).toBe(true);
        expect(
            chart()
                .data()
                .map((day) => [day.time, day['clicks'], day['sessions'], day['ai_requests']])
        ).toEqual([
            [range.from, 8, 1200, 10],
            ['2026-06-02', 0, null, null],
            [range.to, 0, 0, null]
        ]);
        expect(el.querySelector('.native strong')?.textContent).toContain('1,200');
        const rows = el.querySelectorAll('tbody tr');
        expect(rows).toHaveLength(3);
        expect(rows[1].querySelector('td .sr-only')?.textContent).toContain(en.comparison.unavailable);
        expect(rows[2].querySelector('td')?.textContent?.trim()).toBe('0');
        fixture.componentRef.setInput('filtered', true);
        fixture.componentRef.setInput('report', { ...report, scope: 'generativeAi' });
        await fixture.whenStable();
        expect(el.textContent).toContain(TestBed.inject(TranslocoService).translate('searchConsole.overlay.unfiltered'));
        expect(el.querySelectorAll('.kpi')).toHaveLength(3);
        expect(el.textContent).not.toContain(en.searchConsole.kpis.position);
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(chart().series()[0].label).toBe(de.searchConsole.kpis.clicks);
        expect(el.querySelector('.native strong')?.textContent).toContain('1.200');
        expect(context).toHaveBeenCalledTimes(1);
    });

    it('uses one count axis, isolates CTR and position, and keeps a visible series', async () => {
        render();
        await fixture.whenStable();
        await click('.kpi', 1);
        await click('.kpi', 0);
        await click('.native', 1);
        await click('.native', 2);
        expect(keys()).toEqual(['sessions', 'impressions', 'ai_referrals', 'ai_requests']);
        await click('.kpi', 2);
        expect(keys()).toEqual(['ctr']);
        expect(chart().valueFormatter()?.(0.25)).toBe('25%');
        await click('.kpi', 3);
        expect(keys()).toEqual(['average_position']);
        expect(chart().valueFormatter()?.(1.5)).toBe('1.5');
        await click('.native', 2);
        await click('.native', 2);
        expect(keys()).toEqual(['ai_requests']);
        expect(context).toHaveBeenCalledTimes(1);
    });

    it('reuses a completed read on a filtered remount but fetches a different date range', async () => {
        render();
        await fixture.whenStable();
        fixture.destroy();
        render();
        fixture.componentRef.setInput('filtered', true);
        await fixture.whenStable();
        expect(keys()).toEqual(['clicks', 'sessions']);
        expect(context).toHaveBeenCalledTimes(1);
        const next = { ...range, to: range.from };
        context.mockReturnValueOnce(of({ ...next, series: [{ date: range.from, sessions: 0, ai_referrals: null, ai_requests: 0 }] }));
        fixture.componentRef.setInput('report', { ...report, ...next, series: [report.series[0]], previous: null });
        await fixture.whenStable();
        expect(context).toHaveBeenLastCalledWith('site-a', next);
        expect(chart().data()[0]['sessions']).toBe(0);
        expect(el.querySelectorAll<HTMLButtonElement>('.native')[1].disabled).toBe(true);
    });

    it('uses the confirmed comparison, then suppresses deltas and site data while stale', async () => {
        render();
        await fixture.whenStable();
        const kpis = el.querySelectorAll('.kpi');
        expect(kpis[0].textContent).toContain('+100.0%');
        expect(kpis[2].textContent).toContain('+5 pp');
        expect(kpis[3].textContent).toContain('-1.25');
        expect(el.textContent).toContain(en.comparison.previousPeriod);
        fixture.componentRef.setInput('stale', true);
        await fixture.whenStable();
        expect(el.textContent).not.toContain(en.comparison.previousPeriod);
        expect(el.textContent).not.toContain('+100.0%');
        expect(keys()).toEqual(['clicks']);
        expect(chart().data()[0]['sessions']).toBeNull();
        fixture.componentRef.setInput('stale', false);
        await fixture.whenStable();
        expect(keys()).toEqual(['clicks', 'sessions']);
        expect(context).toHaveBeenCalledTimes(1);
    });

    it('breaks sparklines at unavailable days and never derives an overview from partial rows', async () => {
        render({
            ...report,
            coverage: { ...report.coverage, covered_days: 2, missing_days: 1, empty_days: 1, partial: true },
            overview: null,
            previous: null,
            series: [report.series[0], { date: '2026-06-02', status: 'missing', metrics: null }, report.series[2]]
        });
        await fixture.whenStable();
        expect(el.querySelector('.kpi .value')?.textContent).toContain('—');
        expect(el.querySelector('.kpi path')?.getAttribute('d')?.match(/M/g)).toHaveLength(2);
        expect(
            chart()
                .data()
                .map((point) => point['clicks'])
        ).toEqual([8, null, 0]);
    });

    it('cancels the old site request, rejects mismatched responses, and clears data when the revision changes', async () => {
        const first = new Subject<SearchContext>();
        context.mockReturnValueOnce(first);
        render();
        TestBed.tick();
        expect(first.observed).toBe(true);
        fixture.componentRef.setInput('site', 'site-b');
        await fixture.whenStable();
        expect(first.observed).toBe(false);
        expect(context).toHaveBeenLastCalledWith('site-b', range);
        expect(keys()).toEqual(['clicks', 'sessions']);
        fixture.componentRef.setInput('report', { ...report, mapping_revision: 'other' });
        await fixture.whenStable();
        expect(keys()).toEqual(['clicks']);
        expect(el.querySelector('table')).toBeNull();
        expect(el.textContent).not.toContain('1,200');
        context.mockReturnValueOnce(of({ ...traffic, from: '2026-05-31' }));
        fixture.componentRef.setInput('report', report);
        await fixture.whenStable();
        expect(keys()).toEqual(['clicks']);
        expect(context).toHaveBeenCalledTimes(4);
    });

    it('retains Search on a failed native read and retries without a full page reload', async () => {
        context.mockReturnValueOnce(throwError(() => new Error('offline')));
        render();
        await fixture.whenStable();
        expect(keys()).toEqual(['clicks']);
        expect(el.querySelector('table')).toBeNull();
        const retry = Array.from(el.querySelectorAll('button')).find((button) => button.textContent?.trim() === en.common.actions.retry);
        retry!.click();
        await fixture.whenStable();
        expect(keys()).toEqual(['clicks', 'sessions']);
        expect(context).toHaveBeenCalledTimes(2);
    });
});
