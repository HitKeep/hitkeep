import { BreakpointObserver } from '@angular/cdk/layout';
import { BehaviorSubject } from 'rxjs';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { getInstanceByDom } from 'echarts/core';
import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { SeriesChart, snapChartRange } from '@features/analytics/components/series-chart';
import { ChartDesignPreferencesService } from '@services/chart-design-preferences.service';
import { ReportSubjectService } from '@services/report-subject.service';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import type { Annotation } from '@models/analytics.types';
import { signal } from '@angular/core';
import { vi } from 'vitest';

function stubAnnotations() {
    return {
        annotations: signal<Annotation[]>([]),
        canWrite: signal(false),
        load: vi.fn(),
        open: vi.fn(),
        openExisting: vi.fn()
    };
}

/** A live ECharts instance as far as SeriesChart touches it. */
function liveChart(setOption = vi.fn(), disposed = false) {
    const handlers = new Map<string, (params: unknown) => void>();
    const dom = document.createElement('div');
    return {
        setOption,
        dispatchAction: vi.fn(),
        handlers,
        isDisposed: () => disposed,
        on: (name: string, fn: (params: unknown) => void) => handlers.set(name, fn),
        off: (name: string) => handlers.delete(name),
        getDom: () => dom,
        containPixel: vi.fn(() => true),
        getZr: () => ({ on: vi.fn(), off: vi.fn(), setCursorStyle: vi.fn() })
    };
}

describe('SeriesChart', () => {
    let component: SeriesChart;
    let fixture: ComponentFixture<SeriesChart>;
    let notes: ReturnType<typeof stubAnnotations>;
    let pointer: BehaviorSubject<{ matches: boolean }>;

    const tooltipFormatter = () => (component as unknown as { chartFrameOptions: () => { tooltip: { formatter: (params: { dataIndex: number; seriesId: string }[]) => HTMLElement } } }).chartFrameOptions().tooltip.formatter;

    beforeEach(async () => {
        notes = stubAnnotations();
        const design = signal<string | null>(null);
        pointer = new BehaviorSubject<{ matches: boolean }>({ matches: true });
        await TestBed.configureTestingModule({
            imports: [
                SeriesChart,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: { previous: 'Previous', chartDesign: { previous: 'Previous', baseline: 'Comparison' } },
                            comparison: {
                                baseline: 'Comparison period',
                                baselineSeries: '{{metric}} (comparison)',
                                seriesLabel: '{{metric}} (previous)',
                                currentPeriod: 'Current period',
                                previousPeriod: 'Previous period',
                                gridMismatch: 'Different time intervals',
                                inspectChartHint: 'Use arrow keys'
                            }
                        },
                        de: {
                            comparison: {
                                seriesLabel: '{{metric}} (vorher)',
                                currentPeriod: 'Aktueller Zeitraum',
                                previousPeriod: 'Vorheriger Zeitraum',
                                inspectChartHint: 'Pfeiltasten verwenden'
                            }
                        }
                    },
                    translocoConfig: {
                        availableLangs: ['en', 'de'],
                        reRenderOnLangChange: true,
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                { provide: ChartDesignPreferencesService, useValue: { design, setDesign: (value: string) => design.set(value) } },
                { provide: SiteAnnotationsService, useValue: notes },
                { provide: BreakpointObserver, useValue: { observe: () => pointer } },
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US'
                    }
                })
            ]
        }).compileComponents();

        fixture = TestBed.createComponent(SeriesChart);
        component = fixture.componentInstance;
        fixture.componentRef.setInput('data', []);
        fixture.componentRef.setInput('series', []);
        fixture.detectChanges();
    });

    it('keeps the empty state accessible as a group', () => {
        const container = fixture.debugElement.query(By.css('div[role="group"]'));
        expect(container).toBeTruthy();
        expect(container.nativeElement.getAttribute('aria-label')).toBeTruthy();
        expect(container.nativeElement.hasAttribute('tabindex')).toBe(false);
    });

    it('shows the chart and design toggle when data exists', () => {
        fixture.componentRef.setInput('data', [
            { time: '2026-07-01T00:00:00Z', count: 5 },
            { time: '2026-07-02T00:00:00Z', count: 9 }
        ]);
        fixture.componentRef.setInput('series', [
            {
                key: 'count',
                label: 'Events',
                color: '#2563eb'
            }
        ]);
        fixture.detectChanges();

        expect(fixture.debugElement.query(By.css('[echarts]'))).toBeTruthy();
        expect(fixture.debugElement.query(By.css('app-chart-design-toggle'))).toBeTruthy();
    });

    it('inspects a date-only series without a comparison and keeps sampled zero distinct from a gap', () => {
        fixture.componentRef.setInput('data', [
            { time: '2026-11-12', value: null },
            { time: '2026-11-13', value: 0 }
        ]);
        fixture.componentRef.setInput('series', [{ key: 'value', label: 'INP', color: '#2563eb' }]);
        fixture.componentRef.setInput('valueFormatter', (value: number) => `${value} ms`);
        fixture.componentRef.setInput('showZeroValues', true);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('[tabindex="0"][aria-keyshortcuts]')).toBeTruthy();
        const read = (dataIndex: number) => tooltipFormatter()([{ dataIndex, seriesId: 'value' }]).textContent;
        expect(read(0)).toBe('');
        expect(read(1)).toContain('Current period · Nov 13, 2026');
        expect(read(1)).toContain('INP: 0 ms');
    });

    it('applies comparison series, chart design variants, and merge updates', () => {
        fixture.componentRef.setInput('data', [
            { time: '2026-07-01T00:00:00Z', count: 5 },
            { time: '2026-07-02T00:00:00Z', count: 9 }
        ]);
        fixture.componentRef.setInput('comparisonData', [
            { time: '2026-06-29T00:00:00Z', count: 3 },
            { time: '2026-06-30T00:00:00Z', count: 4 }
        ]);
        fixture.componentRef.setInput('series', [
            {
                key: 'count',
                label: 'Events',
                color: '#2563eb'
            }
        ]);
        fixture.componentRef.setInput('design', 'bar');
        fixture.detectChanges();

        const inspectable = component as unknown as {
            chartFrameOptions: () => { series: { data: number[] }[] };
            chartMergeOptions: () => { xAxis: { data: string[] }; series: { name: string; type: string; data: number[]; lineStyle?: { type?: string } }[] };
        };
        const frame = inspectable.chartFrameOptions();
        const merge = inspectable.chartMergeOptions();
        expect(merge.series.find((series) => series.name === 'Events')?.type).toBe('bar');
        expect(merge.series.find((series) => series.name === 'Events (previous)')?.lineStyle?.type).toBe('dashed');
        expect(frame.series.find((series) => series.data.length > 0)).toBeUndefined();
        expect(merge.xAxis.data.length).toBe(2);
        expect(merge.series.find((series) => series.name === 'Events')?.data).toEqual([5, 9]);
    });

    it('keeps one available series visible and restores the current one if the comparison disappears', async () => {
        fixture.componentRef.setInput('data', [{ time: '2026-07-01', count: 5 }]);
        fixture.componentRef.setInput('comparisonData', [{ time: '2026-06-30', count: 3 }]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();
        await expect.poll(() => component['chartInstance']()).toBeTruthy();
        fixture.detectChanges();
        const [current, previous] = fixture.nativeElement.querySelectorAll('app-chart-legend button') as NodeListOf<HTMLButtonElement>;
        expect(current.getAttribute('aria-disabled')).toBe('true');
        expect(current.disabled).toBe(false);
        current.click();
        fixture.detectChanges();
        expect(current.getAttribute('aria-pressed')).toBe('true');
        previous.click();
        fixture.detectChanges();
        current.click();
        fixture.detectChanges();
        expect(previous.getAttribute('aria-disabled')).toBe('true');
        expect(current.getAttribute('aria-pressed')).toBe('false');
        fixture.nativeElement.querySelector('input[value="bar"]').click();
        fixture.detectChanges();
        expect(current.getAttribute('aria-pressed')).toBe('false');
        expect(component['effectiveDesign']()).toBe('bar');
        fixture.componentRef.setInput('comparisonData', []);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('app-chart-legend button')).toBeNull();
        expect(component['hiddenSeries']().has('count')).toBe(false);
        expect(tooltipFormatter()([{ dataIndex: 0, seriesId: 'count' }]).textContent).toContain('Events: 5');
    });

    it('pairs comparisons with their metric and leaves trends independent', () => {
        fixture.componentRef.setInput('data', [{ time: '2026-07-01', count: 5, visitors: 3, trend: 2 }]);
        fixture.componentRef.setInput('comparisonData', [{ time: '2026-06-30', count: 4, visitors: 2 }]);
        fixture.componentRef.setInput('series', [
            { key: 'count', label: 'Events', color: '#6366f1' },
            { key: 'visitors', label: 'Visitors', color: '#14b8a6' },
            { key: 'trend', label: 'Trend', color: '#64748b', dashed: true, includeInComparison: false }
        ]);
        fixture.detectChanges();
        const legend = fixture.nativeElement.querySelector('app-chart-legend') as HTMLElement;
        const pairs = () => Array.from(legend.querySelectorAll('.paired button:last-child'), (el) => el.getAttribute('aria-label'));
        expect(pairs()).toEqual(['Events · Previous', 'Visitors · Previous']);
        expect(legend.querySelectorAll('button')).toHaveLength(5);
        fixture.componentRef.setInput('explicitComparison', true);
        fixture.detectChanges();
        expect(pairs()).toEqual(['Events · Comparison', 'Visitors · Comparison']);
    });

    it('lets a touch reader inspect a missing point and a measured zero and return to Values', () => {
        fixture.componentRef.setInput('data', [
            { time: '2026-07-01', ms: null },
            { time: '2026-07-02', ms: 0 }
        ]);
        fixture.componentRef.setInput('series', [{ key: 'ms', label: 'INP', color: '#2563eb' }]);
        fixture.componentRef.setInput('showZeroValues', true);
        fixture.componentRef.setInput('valueFormatter', (value: number) => value + ' ms');
        fixture.detectChanges();
        const values = fixture.nativeElement.querySelector('app-chart-toolbar button') as HTMLButtonElement;
        values.click();
        fixture.detectChanges();
        expect(values.getAttribute('aria-expanded')).toBe('true');
        expect(fixture.nativeElement.querySelector('dd').textContent).toContain('0 ms');
        const slider = fixture.nativeElement.querySelector('input[type="range"]') as HTMLInputElement;
        expect(slider.value).toBe('1');
        slider.value = '0';
        slider.dispatchEvent(new Event('input'));
        fixture.detectChanges();
        expect(slider.getAttribute('aria-valuetext')).toContain('Jul 1, 2026');
        expect(fixture.nativeElement.querySelector('dd')).toBeNull();
        slider.value = '1';
        slider.dispatchEvent(new Event('input'));
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('dd').textContent).toContain('0 ms');
        const back = fixture.nativeElement.querySelector('button[aria-label="Previous"]') as HTMLButtonElement;
        back.click();
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('dd')).toBeNull();
        expect(fixture.nativeElement.textContent).toContain('Jul 1, 2026');
        back.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
        fixture.detectChanges();
        expect(values.getAttribute('aria-expanded')).toBe('false');
        expect(document.activeElement).toBe(values);
    });

    it.each(['', 'T00:00:00Z'])('previews and applies a keyboard range for 2026-07-01%s', (suffix) => {
        pointer.next({ matches: false });
        fixture.componentRef.setInput(
            'data',
            ['2026-07-01', '2026-07-02', '2026-07-03', '2026-07-04'].map((time) => ({ time: time + suffix, count: 1 }))
        );
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.componentRef.setInput('zoomEnabled', true);
        fixture.componentRef.setInput('currentPeriod', { from: '2026-07-01T00:00:00.000Z', to: '2026-07-04T23:59:59.999Z' });
        const zoom = vi.fn();
        component.rangeZoom.subscribe(zoom);
        fixture.detectChanges();
        const plot = fixture.nativeElement.querySelector('[aria-keyshortcuts]') as HTMLElement;
        const press = (key: string, shiftKey = false) => plot.dispatchEvent(new KeyboardEvent('keydown', { key, shiftKey, bubbles: true }));
        plot.focus();
        press('Home');
        press('ArrowRight', true);
        fixture.detectChanges();
        const label = formatCompactComparisonPeriod({ from: '2026-07-01T00:00:00.000Z', to: '2026-07-02T23:59:59.999Z' }, 'en-US', suffix ? undefined : 'UTC');
        expect(component['keyboardLabel']()).toBe(label);
        expect(fixture.nativeElement.querySelector('span[role="status"]').textContent).toContain(label);
        press('Escape');
        press('Enter');
        expect(zoom).not.toHaveBeenCalled();
        press('End');
        press('ArrowLeft', true);
        press('Enter');
        expect(zoom).toHaveBeenCalledExactlyOnceWith({ from: '2026-07-03T00:00:00.000Z', to: '2026-07-04T23:59:59.999Z' });
    });

    it('zooms on a primary mouse drag, cancels on Escape or touch and follows pointer availability', async () => {
        const points = ['2026-07-01T00:00:00Z', '2026-07-02T00:00:00Z', '2026-07-03T00:00:00Z'].map((time) => ({ time, count: 1 }));
        fixture.componentRef.setInput('data', points);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.componentRef.setInput('zoomEnabled', true);
        fixture.componentRef.setInput('currentPeriod', { from: '2026-07-01T00:00:00Z', to: '2026-07-03T23:59:59.999Z' });
        fixture.detectChanges();
        await expect.poll(() => component['chartInstance']()).toBeTruthy();
        const chart = liveChart();
        (component as unknown as { onChartInit: (chart: unknown) => void }).onChartInit(chart);
        await fixture.whenStable();
        const press = (pointerType = 'mouse', button = 0) => chart.getDom().dispatchEvent(new PointerEvent('pointerdown', { pointerType, isPrimary: true, button }));
        const finish = (indices = [1, 0]) => chart.handlers.get('brushEnd')?.({ areas: [{ coordRange: indices, range: [75, 5] }] });
        const selected = vi.fn();
        component.rangeZoom.subscribe(selected);
        press();
        expect(chart.dispatchAction).toHaveBeenCalledWith({ type: 'hideTip' });
        expect(tooltipFormatter()([{ dataIndex: 0, seriesId: 'count' }]).textContent).toBe('');
        chart.handlers.get('brush')?.({ areas: [{ coordRange: [1, 0], range: [75, 5] }] });
        fixture.detectChanges();
        const label = formatCompactComparisonPeriod({ from: points[0].time, to: '2026-07-02T23:59:59.999Z' }, 'en-US');
        expect(fixture.nativeElement.querySelector('[data-testid="chart-zoom-preview"]').textContent).toBe(label);
        chart.containPixel.mockReturnValueOnce(false);
        document.dispatchEvent(new PointerEvent('pointerup'));
        finish();
        expect(component['preview']()).toBeNull();
        expect(tooltipFormatter()([{ dataIndex: 0, seriesId: 'count' }]).textContent).toContain('Events');
        press();
        finish([1, 1]);
        press();
        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
        finish();
        press();
        press('touch');
        finish();
        press('mouse', 2);
        finish();
        press();
        pointer.next({ matches: false });
        await fixture.whenStable();
        finish();
        press();
        finish();
        expect(selected).not.toHaveBeenCalled();
        pointer.next({ matches: true });
        await fixture.whenStable();
        press();
        finish();
        expect(selected).toHaveBeenCalledExactlyOnceWith({ from: '2026-07-01T00:00:00.000Z', to: '2026-07-02T23:59:59.999Z' });
    });

    it('prints a repeated clipped day once and preserves both buckets for inspection', () => {
        const at = (day: number, hour: number) => new Date(2026, 10, day, hour).toISOString();
        fixture.componentRef.setInput('data', [
            { time: at(11, 1), count: 3 },
            { time: at(12, 1), count: 319 },
            { time: at(13, 1), count: 343 }
        ]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Views', color: '#6366f1' }]);
        fixture.componentRef.setInput('currentPeriod', { from: at(12, 0), to: at(14, 0) });
        fixture.detectChanges();
        const chart = (component as unknown as { chartMergeOptions: () => { xAxis: { data: string[]; axisLabel: { formatter: (label: string, index: number) => string } } } }).chartMergeOptions();
        const { data, axisLabel } = chart.xAxis;
        expect(data[0]).toBe(data[1]);
        expect(data.map(axisLabel.formatter)).toEqual([data[0], '', data[2]]);
        expect(tooltipFormatter()([{ dataIndex: 0, seriesId: 'count' }]).textContent).toContain('Views: 3');
        expect(tooltipFormatter()([{ dataIndex: 1, seriesId: 'count' }]).textContent).toContain('Views: 319');
    });

    it('groups actual offset timestamps across midnight and includes genuine zero values', () => {
        const local = (day: number, hour: number, minute: number) => new Date(2026, 6, day, hour, minute).toISOString();
        fixture.componentRef.setInput('data', [
            { time: local(1, 23, 45), count: 0 },
            { time: local(2, 0, 15), sessions: 1 }
        ]);
        fixture.componentRef.setInput('comparisonData', [
            { time: local(1, 22, 45), count: 5, sessions: Number.POSITIVE_INFINITY },
            { time: local(1, 23, 15), count: 6 }
        ]);
        fixture.componentRef.setInput('series', [
            { key: 'count', label: '<b>Events</b>', color: '#2563eb' },
            { key: 'sessions', label: 'Sessions', color: '#10b981' }
        ]);
        fixture.componentRef.setInput('currentPeriod', { from: local(1, 23, 35), to: local(2, 0, 25) });
        fixture.componentRef.setInput('previousPeriod', { from: local(1, 22, 35), to: local(1, 23, 25) });
        fixture.detectChanges();

        const options = (component as unknown as { chartMergeOptions: () => { series: { name: string; data: (number | null)[]; connectNulls?: boolean }[] } }).chartMergeOptions;
        expect(fixture.debugElement.query(By.css('[echarts]'))).toBeTruthy();
        expect(fixture.nativeElement.querySelector('app-comparison-periods')).toBeNull();
        expect(fixture.nativeElement.querySelector('[role="application"]').getAttribute('aria-label')).toContain('Current period');
        expect(options().series[0]).toMatchObject({ data: [0, null], connectNulls: false });
        expect(options().series[2]).toMatchObject({ name: '<b>Events</b> (previous)', data: [5, 6] });
        expect(options().series[3]).toMatchObject({ data: [null, null], connectNulls: false });

        const formatter = tooltipFormatter();
        const pointsAt = (dataIndex: number) => ['count', 'count-comparison'].map((seriesId) => ({ dataIndex, seriesId }));
        const both = formatter(pointsAt(0));
        expect(Array.from(both.querySelectorAll('strong'), (heading) => heading.textContent)).toEqual([expect.stringContaining('11:45'), expect.stringContaining('10:45')]);
        expect(both.textContent).toContain('<b>Events</b>: 0');
        expect(both.querySelector('b')).toBeNull();
        expect(both.querySelectorAll('.hk-series-sample')).toHaveLength(2);
        expect(both.querySelectorAll('.hk-series-sample.previous')).toHaveLength(1);
        const priorOnly = formatter(pointsAt(1));
        expect(priorOnly.querySelectorAll('strong')).toHaveLength(1);
        expect(priorOnly.textContent).toContain('11:15');
        expect(priorOnly.textContent).toContain('<b>Events</b>: 6');
        const acrossMidnight = formatter([...pointsAt(1), { dataIndex: 1, seriesId: 'sessions' }]);
        expect(Array.from(acrossMidnight.querySelectorAll('strong'), (heading) => heading.textContent)).toEqual([expect.stringContaining('12:15'), expect.stringContaining('11:15')]);
        expect(acrossMidnight.textContent).toContain('Sessions: 1');
        expect(acrossMidnight.textContent).not.toContain('Sessions: 0');

        TestBed.inject(TranslocoService).setActiveLang('de');
        fixture.detectChanges();
        expect(options().series[2].name).toBe('<b>Events</b> (vorher)');
        expect(formatter(pointsAt(0)).textContent).toContain('Vorheriger Zeitraum');
        expect(formatter(pointsAt(1)).textContent).toContain('23:15');
    });

    it('inspects points by keyboard, announces visible series, and dismisses with Escape', async () => {
        fixture.componentRef.setInput('data', [
            { time: '2026-07-01T00:00:00Z', count: 5 },
            { time: '2026-07-02T00:00:00Z', count: 7 }
        ]);
        fixture.componentRef.setInput('comparisonData', [
            { time: '2026-06-29T00:00:00Z', count: 3 },
            { time: '2026-06-30T00:00:00Z', count: 9 }
        ]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();
        await expect.poll(() => component['chartInstance']()).toBeTruthy();
        const chart = liveChart();
        (component as unknown as { onChartInit: (chart: unknown) => void }).onChartInit(chart);
        const plot = fixture.nativeElement.querySelector('[tabindex="0"][aria-keyshortcuts]') as HTMLElement;
        const status = fixture.nativeElement.querySelector('[role="status"]') as HTMLElement;
        const press = (key: string) => {
            plot.dispatchEvent(new KeyboardEvent('keydown', { key, bubbles: true, cancelable: true }));
            fixture.detectChanges();
        };
        plot.focus();
        await fixture.whenStable();
        expect(status.textContent).toContain('Events: 3');
        press('ArrowRight');
        await fixture.whenStable();
        expect(chart.dispatchAction).toHaveBeenLastCalledWith({ type: 'showTip', seriesIndex: 0, dataIndex: 1 });
        expect(status.textContent).toContain('Events: 9');
        chart.handlers.get('legendselectchanged')!({ name: 'Events (previous)', selected: { 'Events (previous)': false } });
        await fixture.whenStable();
        expect(status.textContent).not.toContain('Previous period');
        expect(tooltipFormatter()([{ dataIndex: 1, seriesId: 'count-comparison' }]).textContent).toBe('');
        press('Escape');
        await vi.waitFor(() => {
            expect(document.activeElement).toBe(plot);
            expect(status.textContent).toBe('');
        });
    });

    it('retains a shorter comparison on a regular grid and rejects an irregular tail', () => {
        const days = (values: number[]) => values.map((day) => ({ time: new Date(2026, 0, day).toISOString(), count: day }));
        fixture.componentRef.setInput('data', days([9, 10, 11]));
        fixture.componentRef.setInput('comparisonData', days([1, 2]));
        expect(component['pairedComparison']()).toEqual(days([1, 2]));
        fixture.componentRef.setInput('explicitComparison', true);
        fixture.componentRef.setInput('comparisonData', days([1, 2, 3, 6]));
        expect(component['pairedComparison']()).toEqual([]);
    });

    it.each([new Date(2026, 2, 29), new Date(2026, 9, 25)])('compares the same clock hours across a DST weekend (%s)', (start) => {
        function hours(day: Date) {
            const end = new Date(day);
            end.setDate(end.getDate() + 1);
            const points = [];
            for (let ms = day.getTime(); ms < end.getTime(); ms += 3_600_000) {
                const date = new Date(ms);
                points.push({ time: date.toISOString(), count: date.getHours() });
            }
            return points;
        }
        const prior = new Date(start);
        prior.setDate(prior.getDate() - 7);
        const current = hours(start);
        fixture.componentRef.setInput('data', current);
        fixture.componentRef.setInput('comparisonData', hours(prior));
        const paired = component['pairedComparison']();
        expect(paired).toHaveLength(current.length);
        current.forEach(({ count }, i) => expect(paired[i]['count']).toBe(current[i - 1]?.count === count ? undefined : count));
    });

    it('overlays unrelated dates by position and retains the longer comparison tail', () => {
        fixture.componentRef.setInput('explicitComparison', true);
        fixture.componentRef.setInput('data', [{ time: '2026-11-22', count: 5 }]);
        fixture.componentRef.setInput('comparisonData', [
            { time: '2026-11-11', count: 7 },
            { time: '2026-11-12', count: 3 }
        ]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();
        const options = component['chartMergeOptions']() as { xAxis: { data: string[] } };
        expect(options.xAxis.data.length).toBe(2);
        const inspect = (index: number) => tooltipFormatter()(['count', 'count-comparison'].map((seriesId) => ({ dataIndex: index, seriesId }))).textContent;
        expect(inspect(0)).toContain('Nov 22, 2026');
        expect(inspect(0)).toContain('Nov 11, 2026');
        expect(inspect(1)).toContain('Nov 12, 2026');
    });

    it.each([
        { previous: [{ time: '2026-06-28T00:00:00Z', count: 5 }] },
        {
            previous: [
                { time: '2026-06-28T00:00:00Z', count: 5 },
                { time: '2026-06-28T01:00:00Z', count: 8 }
            ]
        }
    ])('omits an incompatible previous grid (%j)', ({ previous }) => {
        fixture.componentRef.setInput('data', [
            { time: '2026-07-01T00:00:00Z', count: 7 },
            { time: '2026-07-02T00:00:00Z', count: 9 }
        ]);
        fixture.componentRef.setInput('comparisonData', previous);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();

        const merge = (component as unknown as { chartMergeOptions: () => { series: { name: string }[] } }).chartMergeOptions();
        expect(merge.series.map((series) => series.name)).toEqual(['Events']);
        expect(fixture.nativeElement.querySelector('[role="application"]').getAttribute('aria-label')).toContain('Different time intervals');
        const tip = tooltipFormatter()([
            { dataIndex: 0, seriesId: 'count' },
            { dataIndex: 0, seriesId: 'count-comparison' }
        ]);
        expect(tip.textContent).toContain('Events: 7');
        expect(tip.textContent).not.toContain('Previous period');
    });

    it('only describes a previous series when one is plotted', () => {
        fixture.componentRef.setInput('data', [{ time: '2026-07-01T00:00:00Z', count: 0, trend: 3 }]);
        fixture.componentRef.setInput('comparisonData', [{ time: '2026-06-30T00:00:00Z', count: 0, trend: 2 }]);
        const trend = { key: 'trend', label: 'Trend', color: '#2563eb', includeInComparison: false };
        fixture.componentRef.setInput('series', [trend]);
        fixture.detectChanges();

        const merge = (component as unknown as { chartMergeOptions: () => { series: { name: string }[] } }).chartMergeOptions;
        expect(merge().series.map((series) => series.name)).toEqual(['Trend']);
        expect(fixture.nativeElement.querySelector('[role="application"]').getAttribute('aria-label')).not.toContain('Previous period');

        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();
        expect(fixture.debugElement.query(By.css('[echarts]'))).toBeNull();
        expect(fixture.nativeElement.querySelector('[role="group"]').getAttribute('aria-label')).not.toContain('Previous period');
    });

    it('patches a live chart with replaceMerge so dropped series cannot linger', async () => {
        const setOption = vi.fn();
        const chart = liveChart(setOption);
        fixture.componentRef.setInput('data', [{ time: '2026-07-01T00:00:00Z', count: 5 }]);
        fixture.componentRef.setInput('comparisonData', [{ time: '2026-06-30T00:00:00Z', count: 3 }]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();

        (component as unknown as { onChartInit: (chart: unknown) => void }).onChartInit(chart);
        fixture.detectChanges();
        await fixture.whenStable();

        const firstPatch = setOption.mock.lastCall as [{ series: { name: string }[] }, { replaceMerge: string[] }];
        expect(firstPatch[1]).toEqual({ replaceMerge: ['series'] });
        expect(firstPatch[0].series.map((series) => series.name)).toContain('Events (previous)');

        fixture.componentRef.setInput('comparisonData', []);
        fixture.detectChanges();
        await fixture.whenStable();

        const secondPatch = setOption.mock.lastCall as [{ series: { name: string }[] }, { replaceMerge: string[] }];
        expect(secondPatch[0].series.map((series) => series.name)).toEqual(['Events']);
    });

    it('leaves a disposed chart alone', async () => {
        const setOption = vi.fn();
        fixture.componentRef.setInput('data', [{ time: '2026-07-01T00:00:00Z', count: 5 }]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();

        (component as unknown as { onChartInit: (chart: unknown) => void }).onChartInit(liveChart(setOption, true));
        fixture.componentRef.setInput('data', [{ time: '2026-07-02T00:00:00Z', count: 9 }]);
        fixture.detectChanges();
        await fixture.whenStable();

        expect(setOption).not.toHaveBeenCalled();
    });

    it('does not register a detached chart when its design changes before startup', async () => {
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.componentRef.setInput('data', [{ time: '2026-07-01', count: 5 }]);
        fixture.detectChanges();
        const host = fixture.nativeElement.querySelector('[echarts]') as HTMLElement;
        fixture.componentRef.setInput('design', 'bar');
        fixture.detectChanges();
        fixture.componentRef.setInput('data', []);
        fixture.detectChanges();
        expect(host.isConnected).toBe(false);

        // Let any queued ECharts initialization finish before checking its registry.
        await new Promise<void>((resolve) => queueMicrotask(resolve));
        const orphan = getInstanceByDom(host);
        orphan?.dispose();
        expect(orphan).toBeUndefined();
    });

    it('applies the latest design and data on startup and releases the chart when it disappears', async () => {
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.componentRef.setInput('data', [{ time: '2026-07-01', count: 5 }]);
        fixture.detectChanges();
        fixture.componentRef.setInput('design', 'bar');
        fixture.componentRef.setInput('data', [{ time: '2026-07-02', count: 9 }]);
        fixture.detectChanges();
        await expect.poll(() => component['chartInstance']()).toBeTruthy();
        fixture.detectChanges();
        const chart = component['chartInstance']()!;
        expect(chart.getOption()).toMatchObject({ series: [{ type: 'bar', data: [9] }] });

        fixture.componentRef.setInput('data', []);
        fixture.detectChanges();
        expect(chart.isDisposed()).toBe(true);
        expect(component['chartInstance']()).toBeNull();
    });

    it('keeps the rendered chart through a reload of the same subject', async () => {
        fixture.componentRef.setInput('data', [{ time: '2026-07-01T00:00:00Z', count: 5 }]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();
        expect(fixture.debugElement.query(By.css('[echarts]'))).toBeTruthy();

        fixture.componentRef.setInput('isLoading', true);
        await fixture.whenStable();

        expect(fixture.debugElement.query(By.css('[echarts]'))).toBeTruthy();
        expect(fixture.debugElement.query(By.css('.pi-spinner'))).toBeNull();
    });

    it('shows the spinner for a first load and after the subject changes', async () => {
        fixture.componentRef.setInput('data', [{ time: '2026-07-01T00:00:00Z', count: 5 }]);
        fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        fixture.detectChanges();

        TestBed.inject(ReportSubjectService).set('another-site');
        fixture.componentRef.setInput('isLoading', true);
        await fixture.whenStable();

        expect(fixture.debugElement.query(By.css('.pi-spinner'))).toBeTruthy();
        expect(fixture.debugElement.query(By.css('[echarts]'))).toBeNull();
    });

    describe('annotations', () => {
        const days = [
            { time: '2026-07-01T00:00:00Z', count: 5 },
            { time: '2026-07-02T00:00:00Z', count: 9 },
            { time: '2026-07-03T00:00:00Z', count: 4 }
        ];
        const launch: Annotation = { id: 'n1', site_id: 's', starts_at: '2026-07-02T09:00:00Z', body: 'Launch', created_at: '2026-07-02T09:00:00Z' };
        const campaign: Annotation = { id: 'n2', site_id: 's', starts_at: '2026-07-01T00:00:00Z', ends_at: '2026-07-03T00:00:00Z', body: 'Campaign', created_at: '2026-07-01T00:00:00Z' };

        beforeEach(() => {
            fixture.componentRef.setInput('data', days);
            fixture.componentRef.setInput('series', [{ key: 'count', label: 'Events', color: '#2563eb' }]);
        });

        it('asks for notes once a chart exists', () => {
            expect(notes.load).toHaveBeenCalled();
        });

        it('draws notes on the current series only and lists them for keyboard readers', () => {
            notes.annotations.set([launch, campaign]);
            fixture.componentRef.setInput('comparisonData', days);
            fixture.detectChanges();

            const merge = (component as unknown as { chartMergeOptions: () => { series: { name: string; markLine?: { data: unknown[] }; markArea?: { data: unknown[] } }[] } }).chartMergeOptions();
            const current = merge.series.find((series) => series.name === 'Events');
            expect(current?.markLine?.data).toEqual([{ xAxis: 1, name: 'Launch' }]);
            expect(current?.markArea?.data).toEqual([[{ xAxis: 0, name: 'Campaign', label: { distance: 6 } }, { xAxis: 2 }]]);
            expect(merge.series.find((series) => series.name !== 'Events')?.markLine).toBeUndefined();

            const chips = fixture.debugElement.queryAll(By.css('app-annotation-strip button'));
            expect(chips.map((chip) => chip.nativeElement.textContent)).toEqual([expect.stringContaining('Campaign'), expect.stringContaining('Launch')]);
            chips[1].nativeElement.click();
            expect(notes.openExisting).toHaveBeenCalledWith(launch, 'day');
        });

        it('offers the add button only to people who can write notes', () => {
            fixture.detectChanges();
            expect(fixture.debugElement.query(By.css('.chart-note-button button'))).toBeNull();

            notes.canWrite.set(true);
            fixture.detectChanges();
            const trigger: HTMLButtonElement = fixture.debugElement.query(By.css('.chart-note-button button')).nativeElement;
            trigger.click();
            expect(notes.open).toHaveBeenCalledWith({ startsAt: new Date('2026-07-03T00:00:00Z'), endsAt: null, body: '', granularity: 'day' }, trigger);
        });

        it('opens a clicked marker while drag-to-zoom is available', () => {
            fixture.componentRef.setInput('zoomEnabled', true);
            fixture.componentRef.setInput('currentPeriod', { from: days[0].time, to: days[2].time });
            notes.annotations.set([launch, campaign]);
            fixture.detectChanges();
            const chart = liveChart();
            (component as unknown as { onChartInit: (chart: unknown) => void }).onChartInit(chart);

            chart.handlers.get('click')?.({ componentType: 'markArea', dataIndex: 0 });
            expect(notes.openExisting).toHaveBeenCalledWith(campaign, 'day', expect.any(HTMLElement));
        });

        it('counts notes in the chart label', () => {
            notes.annotations.set([launch]);
            fixture.detectChanges();
            const label = fixture.debugElement.query(By.css('div[role="application"]')).nativeElement.getAttribute('aria-label');
            expect(label).toContain('annotations.chart.aria');
        });
    });
});

describe('chart zoom bucket bounds', () => {
    const data = ['2024-03-01', '2024-04-01', '2024-05-01', '2024-06-01'].map((time) => ({ time }));
    const period = { from: '2024-03-10T06:00:00.000Z', to: '2024-06-15T10:00:00.000Z' };
    it('snaps both directions to clipped, inclusive calendar bounds', () => {
        for (const indices of [
            [0, 1],
            [1, 0]
        ])
            expect(snapChartRange(data, period, indices, [90, 10])).toEqual({ from: period.from, to: '2024-04-30T23:59:59.999Z' });
        expect(snapChartRange(data, period, [2, 3], [10, 90])).toEqual({ from: '2024-05-01T00:00:00.000Z', to: period.to });
    });
    it('ignores jitter, single buckets, comparison tails and full-range drags', () => {
        expect(snapChartRange(data, period, [0, 1], [5, 11])).toBeNull();
        for (const indices of [
            [1, 1],
            [3, 4],
            [0, 3]
        ])
            expect(snapChartRange(data, period, indices, [0, 70])).toBeNull();
    });
    it('intersects a mixed current and comparison tail with the displayed period', () => {
        expect(snapChartRange(data, period, [2, 5], [20, 95])).toEqual({ from: '2024-05-01T00:00:00.000Z', to: period.to });
    });

    it('uses timestamps across a repeated local hour', () => {
        const points = ['2026-10-25T02:00:00+02:00', '2026-10-25T02:00:00+01:00', '2026-10-25T03:00:00+01:00'].map((time) => ({ time }));
        expect(snapChartRange(points, { from: points[0].time, to: points[2].time }, [0, 1], [0, 50])?.to).toBe('2026-10-25T01:59:59.999Z');
    });
});
