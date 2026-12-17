import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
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
            { key: 'views', label: 'Pageviews' }
        ],
        rows: [
            { views: 1234, day: '2026-07-01', sessions: 0 },
            { views: 100, day: '2026-07-02', sessions: null }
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
        expect(plot(first).options.series[0]).toMatchObject({ name: 'Visits', data: [0, null], type: 'line', areaStyle: expect.any(Object) });
        expect(plot(second).options).toBe(otherFrame);
        expect(first.type).toBe('line');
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
        expect(plot(chart).options.legend.selected).toEqual({ Visits: false, Pageviews: true });

        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        fixture.detectChanges();
        expect(button.getAttribute('aria-pressed')).toBe('false');
        expect(plot(chart).options.legend.selected).toEqual({ Visits: false, Pageviews: true });
        expect(page.querySelector('app-chart-toolbar button')!.textContent).toContain(de.common.chartDesign.values);

        const replacement = traffic('line');
        render(replacement);
        expect(plot(replacement).options.legend.selected).toEqual({ Visits: true, Pageviews: true });
        expect(plot(replacement).design()).toBe('line');
    });

    it('gives repeated series names independent legend targets and matching column labels', () => {
        const chart = traffic('bar');
        chart.series = [
            { key: 'sessions', label: 'Count' },
            { key: 'views', label: 'Count' }
        ];
        render(chart);
        page.querySelector<HTMLButtonElement>('app-chart-toolbar button')!.click();
        fixture.detectChanges();
        const labels = plot(chart).series.map((series) => series.label);
        expect(labels).toEqual(['Count (sessions)', 'Count (views)']);
        expect(Array.from(page.querySelectorAll('thead th'), (cell) => cell.textContent?.trim())).toEqual(['Day', ...labels]);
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
        expect(text('th[scope="col"]')).toEqual(['Day', 'Visits', 'Pageviews']);
        expect(text('th[scope="row"]')).toEqual(['Jul 1, 2026', 'Jul 2, 2026']);
        expect(text('td')).toEqual(['0', '1,234', '—', '100']);
        region.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
        fixture.detectChanges();
        expect(details.getAttribute('aria-expanded')).toBe('false');
        expect(document.activeElement).toBe(details);
    });

    it('keeps table-only results directly available without plot controls', () => {
        render({ type: 'table', title: 'Sources', rows: [{ traffic_source: 'Search', visits: 12 }] });
        expect(page.querySelector('details, .ai-canvas, app-chart-legend, app-chart-design-toggle')).toBeNull();
        expect(page.querySelector('[role="region"][tabindex="0"] table')?.getAttribute('aria-label')).toBe('Sources');
        expect(page.querySelector('th')?.textContent).toContain('Traffic Source');
        expect(page.querySelector('td')?.textContent).toContain('Search');
    });
});
