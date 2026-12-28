import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { getInstanceByDom } from 'echarts/core';
import { NgxEchartsDirective } from 'ngx-echarts';
import { vi } from 'vitest';
import { ChartLegend } from '@core/charts/chart-legend';
import type { AskAIChart, AskAIResponse } from '@models/analytics.types';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';
import { AskAIAnswer } from './ask-ai-answer';

function traffic(type: 'line' | 'bar'): AskAIChart {
    return {
        type,
        title: 'Traffic',
        x_key: 'day',
        series: [
            { key: 'sessions', label: 'Visits' },
            { key: 'pageviews', label: 'Pageviews' }
        ],
        rows: [
            { pageviews: 1234, day: '2026-07-01', sessions: 0 },
            { pageviews: 100, day: '2026-07-02', sessions: null }
        ]
    };
}

describe('AskAIAnswer charts', () => {
    let fixture: ComponentFixture<AskAIAnswer>;
    let page: HTMLElement;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                AskAIAnswer,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true },
                    preloadLangs: true
                })
            ]
        }).compileComponents();
        fixture = TestBed.createComponent(AskAIAnswer);
        page = fixture.nativeElement;
    });

    it('ties each chart and keyboard values view to its own source when report dates and titles coincide', () => {
        const tool = 'hitkeep_get_breakdown';
        const read = { tool_name: tool, label: 'Breakdown', tool_call_id: tool, from: '2026-07-01T00:00:00Z', to: '2026-07-31T23:59:59Z' };
        const second = { ...read, tool_call_id: tool + ':2' };
        const result: AskAIResponse = {
            run_id: 'example',
            answer_markdown: '',
            actions: [],
            citations: [read, second],
            failed_reads: [{ ...read, tool_call_id: tool + ':3' }],
            charts: [
                { type: 'bar', title: 'Traffic', source_id: second.tool_call_id, x_key: 'name', series: [{ key: 'pageviews', label: 'Views' }], rows: [{ name: 'Mobile', pageviews: 30 }] },
                { type: 'table', title: 'Traffic', source_id: tool, rows: [{ name: 'Search', pageviews: 12 }] }
            ]
        };
        fixture.componentRef.setInput('answer', result);
        fixture.detectChanges();
        page.querySelector<HTMLButtonElement>('app-chart-toolbar button')!.click();
        fixture.detectChanges();
        const texts = (selector: string) => Array.from(page.querySelectorAll(selector), (element) => element.textContent?.trim());
        const verify = (label: string) => {
            const sources = texts('.ai-citation');
            expect(sources[0]).toContain(label);
            expect(sources[1]).toContain(label);
            expect(sources[0]).not.toBe(sources[1]);
            expect(texts('.ai-chart-source')).toEqual([sources[1], sources[0]]);
            expect(texts('.ai-read-failures span')).toHaveLength(1);
            expect(page.textContent).not.toContain(tool);
            for (const chart of page.querySelectorAll('.ai-chart')) {
                const source = chart.querySelector('.ai-chart-source')!;
                expect(source.id).toBeTruthy();
                for (const element of chart.querySelectorAll('[role="region"], [role="img"]')) {
                    const id = element.getAttribute('aria-describedby');
                    expect(id && document.getElementById(id)).toBe(source);
                }
            }
        };
        verify(en.askAi.tools.breakdown);
        TestBed.inject(TranslocoService).setActiveLang('de');
        fixture.detectChanges();
        verify(de.askAi.tools.breakdown);
    });

    it('never describes a chart with a failed read', () => {
        const chart = { ...traffic('bar'), source_id: 'failed' };
        fixture.componentRef.setInput('answer', { run_id: 'example', answer_markdown: '', actions: [], charts: [chart], citations: [], failed_reads: [{ tool_call_id: 'failed', label: 'Unavailable' }] });
        fixture.detectChanges();
        expect(page.querySelector('.ai-read-failures')?.textContent).toContain('Unavailable');
        expect(page.querySelector('.ai-chart-source')).toBeNull();
        expect(page.querySelector('.ai-canvas')?.hasAttribute('aria-describedby')).toBe(false);
    });

    it('uses the actual metric in the legend and values view even if the suggested unit is wrong', () => {
        const chart: AskAIChart = { type: 'bar', title: 'Traffic', x_key: 'path', series: [{ key: 'pageviews', label: 'Seconds' }], rows: [{ path: '/blog', pageviews: 10 }] };
        render(chart);
        page.querySelector<HTMLButtonElement>('app-chart-toolbar button')!.click();
        fixture.detectChanges();
        expect(plot(chart).series[0].label).toBe(en.overview.metrics.pageviews);
        expect(page.querySelector('thead th:last-child')?.textContent?.trim()).toBe(en.overview.metrics.pageviews);
        TestBed.inject(TranslocoService).setActiveLang('de');
        fixture.detectChanges();
        expect(plot(chart).series[0].label).toBe(de.overview.metrics.pageviews);
        expect(page.querySelector('thead th:last-child')?.textContent?.trim()).toBe(de.overview.metrics.pageviews);
    });

    it('shows a localized status when only source markers remain in the answer', () => {
        const id = 'hitkeep_get_site_overview';
        const marker = `[Source: ${id}]`;
        const result: AskAIResponse = { run_id: '1', answer_markdown: marker, actions: [], citations: [{ tool_call_id: id, label: 'Overview' }], charts: [] };
        for (const markdown of [marker, `- ${marker}`, `> ${marker}`, `## ${marker}`]) {
            fixture.componentRef.setInput('answer', { ...result, answer_markdown: markdown });
            fixture.detectChanges();
            expect(page.querySelector('p[role="status"]')?.textContent).toContain(en.askAi.errors.request);
            expect(page.textContent).toContain(en.askAi.tools.siteOverview);
        }

        TestBed.inject(TranslocoService).setActiveLang('de');
        fixture.detectChanges();
        expect(page.textContent).toContain(de.askAi.errors.request);

        fixture.componentRef.setInput('answer', { ...result, answer_markdown: `- 30 ${marker}` });
        fixture.detectChanges();
        expect(page.textContent).toContain('30');
        expect(page.textContent).not.toContain(de.askAi.errors.request);

        render(traffic('bar'));
        expect(page.textContent).not.toContain(de.askAi.errors.request);
    });

    it('labels a site download independently of the suggested action label', () => {
        fixture.componentRef.setInput('answer', {
            run_id: '1',
            answer_markdown: 'Download',
            actions: [{ type: 'download_export', label: 'Only this week', format: 'csv.gz', target: '/api/sites/site-1/takeout?format=csv.gz' }],
            citations: [],
            charts: []
        });
        fixture.detectChanges();
        expect(page.textContent).toContain(en.askAi.downloadSite.replace('{{format}}', 'csv.gz'));
        expect(page.textContent).not.toContain('Only this week');
        TestBed.inject(TranslocoService).setActiveLang('de');
        fixture.detectChanges();
        expect(page.textContent).toContain(de.askAi.downloadSite.replace('{{format}}', 'csv.gz'));
    });

    function render(...charts: AskAIChart[]): void {
        const answer: AskAIResponse = { run_id: 'example', answer_markdown: '', actions: [], citations: [], charts };
        fixture.componentRef.setInput('answer', answer);
        fixture.detectChanges();
    }

    const plot = (chart: AskAIChart) => fixture.componentInstance['chartOptionCache']().get(chart)!;

    it('keeps the supplied designs and isolates controls even for two charts with the same title', () => {
        const first = traffic('line');
        const second = traffic('bar');
        render(first, second);

        const controls = page.querySelectorAll('app-chart-design-toggle');
        expect(controls).toHaveLength(2);
        const checked = () => Array.from(page.querySelectorAll<HTMLInputElement>('input[type="radio"]:checked'), (radio) => radio.value);
        expect(checked()).toEqual(['line', 'bar']);
        const otherFrame = plot(second).options;
        controls[0].querySelector<HTMLInputElement>('input[value="area"]')!.click();
        fixture.detectChanges();
        expect(checked()).toEqual(['area', 'bar']);
        expect(plot(first).options.series[0]).toMatchObject({ name: 'Sessions', data: [0, null], type: 'line', areaStyle: expect.any(Object) });
        expect(plot(second).options).toBe(otherFrame);
        expect(first.type).toBe('line');
    });

    it('starts the chart once and applies design and locale changes made during startup', async () => {
        render(traffic('line'));
        const directive = fixture.debugElement.query(By.directive(NgxEchartsDirective)).injector.get(NgxEchartsDirective);
        const started = vi.fn();
        directive.chartInit.subscribe(started);
        page.querySelector<HTMLInputElement>('input[value="bar"]')!.click();
        fixture.detectChanges();
        TestBed.inject(TranslocoService).setActiveLang('de');
        fixture.detectChanges();

        const legend = fixture.debugElement.query(By.directive(ChartLegend)).componentInstance as ChartLegend;
        await expect.poll(() => legend.instance()).toBeTruthy();
        fixture.detectChanges();
        expect(started).toHaveBeenCalledOnce();
        expect(legend.instance()!.getOption()).toMatchObject({
            series: [
                { type: 'bar', name: de.dashboard.journeys.sessions, data: [0, null] },
                { type: 'bar', name: de.overview.metrics.pageviews, data: [1234, 100] }
            ]
        });
    });

    it('leaves no chart registered when the answer closes during a design change', async () => {
        render(traffic('line'));
        const host = page.querySelector<HTMLElement>('[echarts]')!;
        page.querySelector<HTMLInputElement>('input[value="bar"]')!.click();
        fixture.detectChanges();
        fixture.componentRef.setInput('answer', null);
        fixture.detectChanges();
        expect(host.isConnected).toBe(false);

        await new Promise<void>((resolve) => queueMicrotask(resolve));
        const orphan = getInstanceByDom(host);
        orphan?.dispose();
        expect(orphan).toBeUndefined();
    });

    it('keeps legend, plot and keyboard focus in sync across design and locale changes', async () => {
        const chart = traffic('line');
        render(chart);
        const legend = fixture.debugElement.query(By.directive(ChartLegend)).componentInstance as ChartLegend;
        await expect.poll(() => legend.instance()).toBeTruthy();
        const button = page.querySelector<HTMLButtonElement>('app-chart-legend button')!;
        button.focus();
        button.click();
        fixture.detectChanges();
        expect(document.activeElement).toBe(button);
        expect(button.getAttribute('aria-pressed')).toBe('false');
        expect(plot(chart).hidden().has('sessions')).toBe(true);

        page.querySelector<HTMLInputElement>('input[value="bar"]')!.click();
        fixture.detectChanges();
        expect(plot(chart).options.series[0]).toMatchObject({ type: 'bar', data: [0, null] });
        expect(plot(chart).options.legend.selected).toEqual({ Sessions: false, Pageviews: true });

        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        fixture.detectChanges();
        expect(button.getAttribute('aria-pressed')).toBe('false');
        expect(plot(chart).options.legend.selected).toEqual({ [de.dashboard.journeys.sessions]: false, [de.overview.metrics.pageviews]: true });
        expect(page.querySelector('app-chart-toolbar button')!.textContent).toContain(de.common.chartDesign.values);

        const replacement = traffic('line');
        render(replacement);
        expect(plot(replacement).options.legend.selected).toEqual({ [de.dashboard.journeys.sessions]: true, [de.overview.metrics.pageviews]: true });
        expect(plot(replacement).design()).toBe('line');
    });

    it('gives repeated series names independent legend targets and matching column labels', () => {
        const chart = traffic('bar');
        chart.series = [
            { key: 'sessions', label: 'Count' },
            { key: 'pageviews', label: 'Count' }
        ];
        render(chart);
        page.querySelector<HTMLButtonElement>('app-chart-toolbar button')!.click();
        fixture.detectChanges();
        const labels = plot(chart).series.map((series) => series.label);
        expect(labels).toEqual(['Sessions', 'Pageviews']);
        expect(Array.from(page.querySelectorAll('thead th'), (cell) => cell.textContent?.trim())).toEqual(['Day', ...labels]);
    });

    it('keeps distinct raw fields selectable when their localized headers coincide', () => {
        const chart: AskAIChart = {
            type: 'bar',
            title: 'Orders',
            x_key: 'day',
            series: [
                { key: 'order_count', label: 'A' },
                { key: 'orderCount', label: 'B' }
            ],
            rows: [{ day: '2026-07-01', order_count: 5, orderCount: 6 }]
        };
        render(chart);
        expect(plot(chart).series.map((series) => series.label)).toEqual(['Order Count (order_count)', 'Order Count (orderCount)']);
    });

    it('labels the scrollable alternative with the chart title and preserves column order, units, zero and gaps', () => {
        render(traffic('line'));
        const details = page.querySelector<HTMLButtonElement>('app-chart-toolbar button')!;
        expect(details.getAttribute('aria-expanded')).toBe('false');
        details.click();
        fixture.detectChanges();
        expect(details.getAttribute('aria-expanded')).toBe('true');
        const region = page.querySelector<HTMLElement>('[role="region"]')!;
        expect(region.getAttribute('aria-label')).toBe('Traffic');
        region.focus();
        expect(document.activeElement).toBe(region);
        const text = (selector: string) => Array.from(region.querySelectorAll(selector), (cell) => cell.textContent?.trim());
        expect(text('th[scope="col"]')).toEqual(['Day', 'Sessions', 'Pageviews']);
        expect(text('th[scope="row"]')).toEqual(['Jul 1, 2026', 'Jul 2, 2026']);
        expect(text('td')).toEqual(['0', '1,234', '—', '100']);
        region.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
        fixture.detectChanges();
        expect(details.getAttribute('aria-expanded')).toBe('false');
        expect(document.activeElement).toBe(details);
    });

    it('preserves date-shaped campaign names and product IDs while formatting report dates', () => {
        const names = ['2026-07-01', '2026-02-30'];
        const campaigns: AskAIChart = {
            type: 'bar',
            title: 'Campaigns',
            x_key: 'name',
            series: [{ key: 'pageviews', label: 'Views' }],
            rows: names.map((name, i) => ({ name, pageviews: i + 1 }))
        };
        render(campaigns, { type: 'table', title: 'Products', rows: [{ item_id: '2026-07-01', date: '2026-07-01' }] });
        page.querySelector<HTMLButtonElement>('app-chart-toolbar button')!.click();
        fixture.detectChanges();
        const texts = (selector: string) => Array.from(page.querySelectorAll(selector), (cell) => cell.textContent?.trim());
        expect(plot(campaigns).options.xAxis).toMatchObject({ data: names });
        expect(texts('th[scope="row"]')).toEqual(names);
        expect(texts('table[aria-label="Products"] td')).toEqual(['2026-07-01', 'Jul 1, 2026']);
        TestBed.inject(TranslocoService).setActiveLang('de');
        fixture.detectChanges();
        expect(plot(campaigns).options.xAxis).toMatchObject({ data: names });
        expect(texts('table[aria-label="Products"] td')[0]).toBe('2026-07-01');
    });

    it('keeps table-only results directly available without plot controls', () => {
        render({ type: 'table', title: 'Sources', rows: [{ traffic_source: 'Search', visits: 12 }] });
        expect(page.querySelector('details, .ai-canvas, app-chart-legend, app-chart-design-toggle')).toBeNull();
        expect(page.querySelector('[role="region"][tabindex="0"] table')?.getAttribute('aria-label')).toBe('Sources');
        expect(page.querySelector('th')?.textContent).toContain('Traffic Source');
        expect(page.querySelector('td')?.textContent).toContain('Search');
    });
});
