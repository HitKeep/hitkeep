import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { signal } from '@angular/core';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';
import { SeriesChart, snapChartRange } from '@features/analytics/components/series-chart';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { SiteService } from '@features/sites/services/site.service';
import { AnalyticsService, Goal } from '@services/analytics.service';
import { GoogleSearchConsoleService } from '@services/google-search-console.service';
import { PermissionService } from '@services/permission.service';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
import { LandingReport, PacificRange, RefreshStatus, ReportTable, SearchConsoleExploreService, WebReport, WebScope } from '@services/search-console-explore.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';
import { SearchConsoleExplore } from './explore';
import { injectExploreRefresh } from './explore-refresh';
import { canFilter, injectExploreReport, settledWeek, validRange } from './explore-report';

const mapping = { mapping_revision: 'revision', site_id: 'site', team_id: 'team', can_manage: true, mapped: true, mapped_at: '2026-05-01T00:00:00Z', property_uri: 'sc-domain:example.test' };
const metrics = { clicks: 3, impressions: 15, ctr: 0.2, average_position: null };
const coverage = { covered_days: 7, empty_days: 0, missing_days: 0, unsupported_days: 0, partial: false, truncated: false, last_imported_at: '2026-06-09T00:00:00Z', last_published_at: '2026-06-09T01:00:00Z' };
const week = { from: '2026-06-01', to: '2026-06-07' };
const idle: RefreshStatus = { site_id: 'site', property_uri: mapping.property_uri, scope: 'overall', mapping_revision: 'revision', state: 'idle', max_date: week.to, completed_cells: 0, total_cells: 0 };
const pending: RefreshStatus = { ...idle, state: 'pending', start_date: week.from, end_date: week.to, generation: 'run', completed_cells: 8, total_cells: 56 };

function snapshot(scope: WebScope, range: PacificRange, options?: ReportTable): WebReport {
    const ai = scope === 'generativeAi';
    const query = options?.table === 'queries';
    const audience = ai && (options?.table === 'countries' || options?.table === 'devices');
    const values = { countries: 'USA', devices: 'MOBILE', queries: 'exact query', pages: ai ? 'https://example.test/ai' : 'https://example.test/web', appearance: 'VIDEO' };
    return {
        data_source: 'google_search_console',
        mapping_revision: mapping.mapping_revision,
        scope,
        ...range,
        coverage: { ...coverage, dataset: 'property' },
        overview: metrics,
        previous: null,
        series: [{ date: range.from, status: 'available', metrics }],
        table: options
            ? {
                  name: options.table,
                  limit: options.limit,
                  offset: options.offset,
                  has_more: options.offset === 0,
                  coverage: { ...coverage, dataset: audience ? 'audience' : options.table, partial: query },
                  rows: [{ value: values[options.table], ...metrics }]
              }
            : null
    };
}

function findButton(el: HTMLElement, name: string) {
    return Array.from(el.querySelectorAll('button')).find((item) => (item.getAttribute('aria-label') ?? item.textContent?.trim()) === name);
}

function dailySnapshot(scope: WebScope, range: PacificRange, options?: ReportTable): WebReport {
    const result = snapshot(scope, range, options);
    const count = (Date.parse(range.to) - Date.parse(range.from)) / 86400000 + 1;
    result.series = Array.from({ length: count }, (_, i) => ({ date: new Date(Date.parse(range.from) + i * 86400000).toISOString().slice(0, 10), status: 'available' as const, metrics }));
    result.coverage.covered_days = count;
    result.overview = { ...metrics, clicks: count * metrics.clicks, impressions: count * metrics.impressions };
    return result;
}

describe('Explore', () => {
    const getSiteMapping = vi.fn<GoogleSearchConsoleService['getSiteMapping']>();
    const performance = vi.fn<SearchConsoleExploreService['performance']>();
    const landings = vi.fn<SearchConsoleExploreService['landings']>();
    const status = vi.fn<SearchConsoleExploreService['status']>();
    const refresh = vi.fn<SearchConsoleExploreService['refresh']>();

    function role(admin: boolean) {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_id: 'team', active_team_role: admin ? 'member' : 'owner', permissions: { site: admin ? 'admin' : 'viewer' } });
    }

    function open(manager = false) {
        vi.useFakeTimers();
        vi.setSystemTime(new Date('2026-06-10T12:00:00Z'));
        role(manager);
        const view = TestBed.runInInjectionContext(() => injectExploreReport());
        const sync = TestBed.runInInjectionContext(() => injectExploreRefresh(view));
        TestBed.tick();
        return { view, sync };
    }

    beforeEach(() => {
        vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
        getSiteMapping.mockReset().mockReturnValue(of(mapping));
        performance.mockReset().mockImplementation((_site, scope, range, _filters, options) => of(snapshot(scope, range, options)));
        landings.mockReset();
        status.mockReset().mockReturnValue(of(idle));
        refresh.mockReset().mockReturnValue(of(pending));
        TestBed.configureTestingModule({
            imports: [
                SearchConsoleExplore,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    preloadLangs: true,
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true }
                })
            ],
            providers: [
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                { provide: SiteAnnotationsService, useValue: { annotations: signal([]), canWrite: signal(false), load: vi.fn() } },
                provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US', de: 'de-DE' } }),
                { provide: GoogleSearchConsoleService, useValue: { getSiteMapping } },
                { provide: SearchConsoleExploreService, useValue: { performance, landings, status, refresh, context: (_site: string, request: PacificRange & { mapping_revision: string }) => of({ ...request, series: [] }) } }
            ]
        });
        TestBed.inject(TeamService).activeTeamId.set('team');
        TestBed.inject(SiteService).activeSite.set({ id: 'site', user_id: 'user', domain: 'example.test', created_at: '2026-01-01T00:00:00Z' });
        role(false);
    });

    afterEach(() => {
        vi.restoreAllMocks();
        vi.useRealTimers();
    });

    it('keeps AI volume in one market and clears it on a site switch', async () => {
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const report = fixture.componentInstance;
        const volume = { keyword: 'exact query', captured_at: '2026-06-10T12:00:00Z', location_code: 2840, language_code: 'en', ai_search_volume: 900, monthly: [] };
        report['keywordVolumes'].set([volume, { ...volume, location_code: 2276, language_code: 'de', ai_search_volume: 300 }]);
        report['selectedMarketKey'].set('2276:de');
        expect(report['keywordVolumeMap']().get('exact query')?.ai_search_volume).toBe(300);
        TestBed.inject(SiteService).activeSite.set(null);
        expect(report['keywordVolumeMap']().size).toBe(0);
    });

    it('moves both ends of the range together using settled Pacific dates', async () => {
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const root: HTMLElement = fixture.nativeElement;
        const presets = root.querySelectorAll<HTMLButtonElement>('.span-picker button');
        expect(presets[0].getAttribute('aria-pressed')).toBe('true');
        presets[1].click();
        await fixture.whenStable();
        const from = root.querySelector<HTMLInputElement>('#explore-from')!.value;
        const to = root.querySelector<HTMLInputElement>('#explore-to')!.value;
        expect(to).toBe(settledWeek().to);
        expect(Date.parse(to) - Date.parse(from)).toBe(27 * 86400000);
        expect(refresh).not.toHaveBeenCalled();
    });

    it('zooms and resets only Explore while keeping the filter, selected metrics and global range intact', async () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        vi.setSystemTime(new Date('2026-06-10T12:00:00Z'));
        performance.mockImplementation((_site, scope, range, _filters, options) => of(dailySnapshot(scope, range, options)));
        const preferences = TestBed.inject(ReportRangePreferencesService);
        const globalZoom = vi.spyOn(preferences, 'zoom');
        const globalReset = vi.spyOn(preferences, 'resetZoom');
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const root: HTMLElement = fixture.nativeElement;
        const dates = () => ({ from: root.querySelector<HTMLInputElement>('#explore-from')!.value, to: root.querySelector<HTMLInputElement>('#explore-to')!.value });
        findButton(root, 'exact query')!.click();
        await fixture.whenStable();
        root.querySelectorAll<HTMLButtonElement>('.kpi')[1].click();
        await fixture.whenStable();
        const chart: SeriesChart = fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        const drag = (indices: number[]) => chart.rangeZoom.emit(snapChartRange(chart.data(), chart.currentPeriod()!, indices, [10, 120])!);
        drag([1, 5]);
        await fixture.whenStable();
        expect(dates()).toEqual({ from: '2026-06-02', to: '2026-06-06' });
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', dates(), { query: 'exact query' }, expect.objectContaining({ offset: 0 }));
        expect(fixture.debugElement.query(By.directive(SeriesChart)).componentInstance).toBe(chart);
        expect(chart.series().map(({ key }) => key)).toEqual(['clicks', 'impressions']);
        drag([2, 3]);
        await fixture.whenStable();
        expect(dates()).toEqual({ from: '2026-06-04', to: '2026-06-05' });
        const plot = root.querySelector<HTMLElement>('app-series-chart [aria-keyshortcuts]')!;
        plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowRight', bubbles: true }));
        await fixture.whenStable();
        expect(root.querySelector('app-series-chart [role="status"]')?.textContent).toContain(en.searchConsole.kpis.clicks);
        plot.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
        await fixture.whenStable();
        expect(dates()).toEqual({ from: '2026-06-04', to: '2026-06-05' });
        expect(root.querySelector('app-series-chart [role="status"]')?.textContent).toBe('');
        findButton(root, en.chartZoom.reset)!.click();
        await fixture.whenStable();
        expect(dates()).toEqual(week);
        expect(findButton(root, en.chartZoom.reset)).toBeUndefined();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', week, { query: 'exact query' }, expect.any(Object));
        expect(globalZoom).not.toHaveBeenCalled();
        expect(globalReset).not.toHaveBeenCalled();
        expect(status).not.toHaveBeenCalled();
        expect(refresh).not.toHaveBeenCalled();
    });

    it('keeps loaded data while a zoom is pending and discards it immediately on a scope change', () => {
        const { view } = open(true);
        view.changeTable({ table: 'pages', sort: 'ctr', direction: 'asc', offset: 50, limit: 50 });
        view.filter('countries', 'USA');
        view.changeTable({ offset: 50 });
        TestBed.tick();
        const before = view.report();
        const late = new Subject<WebReport>();
        performance.mockReturnValueOnce(late);
        const narrowed = { from: '2026-06-03', to: week.to };
        view.zoom(narrowed);
        TestBed.tick();
        expect(view.loading()).toBe(true);
        expect(view.report()).toBe(before);
        expect(view.page()).toBeNull();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', narrowed, { country: 'USA' }, { table: 'pages', sort: 'ctr', direction: 'asc', offset: 0, limit: 50 });
        view.resetZoom();
        view.zoom({ from: '2026-06-04', to: week.to });
        expect(view.range()).toEqual(narrowed);
        expect(status).toHaveBeenCalledTimes(1);
        expect(refresh).not.toHaveBeenCalled();
        view.scope.set('generativeAi');
        expect(view.zoomed()).toBe(false);
        expect(view.range()).toEqual(week);
        expect(view.report()).toBeNull();
        late.next(snapshot('overall', narrowed));
        expect(view.report()).toBeNull();
        status.mockReturnValue(of({ ...idle, scope: 'generativeAi' }));
        TestBed.tick();
        expect(late.observed).toBe(false);
    });

    it('ignores invalid zoom bounds and clears history on explicit calendar selection', () => {
        const { view } = open();
        for (const value of [week, { from: '2026-05-31', to: week.to }, { from: week.from, to: week.from }, { from: week.to, to: week.from }]) {
            view.zoom(value);
            TestBed.tick();
        }
        expect(performance).toHaveBeenCalledTimes(1);
        view.zoom({ from: '2026-06-04', to: week.to });
        TestBed.tick();
        expect(view.zoomed()).toBe(true);
        const manual = { from: '2026-05-15', to: '2026-05-17' };
        view.setRange(manual);
        view.resetZoom();
        TestBed.tick();
        expect(view.zoomed()).toBe(false);
        expect(view.range()).toEqual(manual);
    });

    it('ignores chart range changes during an explicit Google refresh', async () => {
        role(true);
        status.mockReturnValue(of({ ...idle, max_date: settledWeek().to }));
        performance.mockImplementation((_site, scope, dates, _filters, options) => of(dailySnapshot(scope, dates, options)));
        refresh.mockReturnValueOnce(new Subject<RefreshStatus>());
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const root: HTMLElement = fixture.nativeElement;
        const chart: SeriesChart = fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        const selection = snapChartRange(chart.data(), chart.currentPeriod()!, [1, 3], [20, 90])!;
        const start = Array.from(root.querySelectorAll('button')).find((button) => button.textContent?.includes(en.searchConsole.explore.refresh));
        start!.click();
        await fixture.whenStable();
        expect(chart.zoomEnabled()).toBe(false);
        chart.rangeZoom.emit(selection);
        await fixture.whenStable();
        expect(performance).toHaveBeenCalledTimes(1);
        expect(refresh).toHaveBeenCalledTimes(1);
        fixture.destroy();
    });

    it.each(['empty', 'failed'])('keeps reset available when the zoom response is %s', async (outcome) => {
        performance.mockImplementation((_site, scope, dates, _filters, options) => of(dailySnapshot(scope, dates, options)));
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const root: HTMLElement = fixture.nativeElement;
        const chart: SeriesChart = fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        const original = chart.currentPeriod()!;
        const range = snapChartRange(chart.data(), original, [1, 2], [20, 90])!;
        performance.mockImplementationOnce((_site, scope, dates, _filters, options) => {
            if (outcome === 'failed') return throwError(() => new HttpErrorResponse({ status: 429 }));
            const result = dailySnapshot(scope, dates, options);
            result.overview = null;
            result.series = result.series.map(({ date }) => ({ date, status: 'no_match' as const, metrics: null }));
            return of(result);
        });
        chart.rangeZoom.emit(range);
        await fixture.whenStable();
        if (outcome === 'empty') expect(root.querySelector('app-series-chart')).toBeNull();
        else {
            expect(chart.zoomEnabled()).toBe(false);
            expect(root.textContent).toContain(en.searchConsole.states.partial);
        }
        findButton(root, en.chartZoom.reset)!.click();
        await fixture.whenStable();
        const restored: SeriesChart = fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        expect(restored.currentPeriod()).toEqual(original);
    });

    it('uses settled Pacific days across midnight and DST, rejects overlong or clipped requests', () => {
        expect(settledWeek(new Date('2026-03-11T06:59:00Z'))).toEqual({ from: '2026-03-01', to: '2026-03-07' });
        expect(settledWeek(new Date('2026-03-11T07:00:00Z'))).toEqual({ from: '2026-03-02', to: '2026-03-08' });
        expect(validRange({ from: '2026-01-01', to: '2026-03-31' }, week.to)).toBe(true);
        expect(validRange({ from: '2026-01-01', to: '2026-04-01' }, week.to)).toBe(false);
        expect(validRange(week, week.to, '2026-06-02')).toBe(false);
        expect(validRange(week, '2026-06-06')).toBe(false);
        expect(canFilter('queries', 'é'.repeat(1025))).toBe(false);
        expect(canFilter('pages', 'https://user@example.test/')).toBe(false);
        expect(canFilter('appearance', 'VIDEO')).toBe(false);
    });

    it('never reads manager endpoints with only team authority or a read-only mapping', () => {
        const { view, sync } = open();
        expect(view.report()?.overview).toEqual(metrics);
        sync.start();
        expect(status).not.toHaveBeenCalled();
        getSiteMapping.mockReturnValue(of({ ...mapping, can_manage: false }));
        role(true);
        TestBed.tick();
        sync.start();
        expect(status).not.toHaveBeenCalled();
        expect(refresh).not.toHaveBeenCalled();
        TestBed.inject(ShareService).setToken('share');
        expect(view.report()).toBeNull();
    });

    it('keeps exact filters reversible, resets ranking and removes unsupported filters and sorts on AI', () => {
        const { view } = open();
        view.changeTable({ offset: 50, limit: 50, sort: 'average_position' });
        TestBed.tick();
        expect(view.page()?.offset).toBe(50);
        view.filter('queries', '  exact Query  ');
        view.changeTable({ table: 'pages' });
        view.filter('pages', 'https://example.test/web');
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', week, { query: '  exact Query  ', page: 'https://example.test/web' }, expect.objectContaining({ offset: 0, limit: 50 }));
        view.filter('queries');
        TestBed.tick();
        expect(view.activeFilters()).toEqual([{ dimension: 'pages', value: 'https://example.test/web' }]);
        view.scope.set('generativeAi');
        expect(view.page()).toBeNull();
        view.filter('queries', 'unsupported');
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'generativeAi', week, {}, { table: 'pages', sort: 'clicks', direction: 'desc', limit: 25, offset: 0 });
        expect(view.page()?.rows[0].value).toBe('https://example.test/ai');
        expect(refresh).not.toHaveBeenCalled();
    });

    it('still supports Overall Web detail and position across page and audience filters', () => {
        const { view } = open();
        view.filter('queries', 'exact query');
        view.selectTable('pages');
        view.filter('pages', 'https://example.test/web');
        view.selectTable('countries');
        view.filter('countries', 'USA');
        view.selectTable('devices');
        view.filter('devices', 'MOBILE');
        view.changeTable({ sort: 'average_position' });
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', week, { query: 'exact query', page: 'https://example.test/web', country: 'USA', device: 'MOBILE' }, expect.objectContaining({ table: 'devices', sort: 'average_position' }));
    });

    it('keeps AI ranking and exact filters when moving between countries and devices', () => {
        const { view } = open();
        view.scope.set('generativeAi');
        view.selectTable('countries');
        view.changeTable({ sort: 'ctr', direction: 'asc', limit: 50, offset: 50 });
        TestBed.tick();
        expect(view.page()?.offset).toBe(50);
        view.filter('countries', 'USA');
        view.selectTable('devices');
        TestBed.tick();
        const order = { sort: 'ctr', direction: 'asc', limit: 50, offset: 0 };
        expect(performance).toHaveBeenLastCalledWith('site', 'generativeAi', week, { country: 'USA' }, { ...order, table: 'devices' });
        view.filter('devices', 'MOBILE');
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'generativeAi', week, { country: 'USA', device: 'MOBILE' }, { ...order, table: 'devices' });

        const calls = performance.mock.calls.length;
        view.selectTable('pages');
        view.filter('pages', 'https://example.test/ai');
        view.selectTable('appearance');
        view.selectTable('queries');
        view.filter('queries', 'unsupported');
        view.changeTable({ sort: 'average_position' });
        TestBed.tick();
        expect(performance).toHaveBeenCalledTimes(calls);
        expect(view.activeFilters()).toHaveLength(2);
        expect(view.table()).toEqual({ ...order, table: 'devices' });

        view.filter('countries');
        view.selectTable('countries');
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'generativeAi', week, { device: 'MOBILE' }, { ...order, table: 'countries' });
        view.clearFilters();
        view.selectTable('pages');
        view.filter('pages', 'https://example.test/ai');
        view.selectTable('devices');
        view.filter('countries', 'USA');
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'generativeAi', week, { page: 'https://example.test/ai' }, { ...order, table: 'pages' });
        expect(status).not.toHaveBeenCalled();
        expect(refresh).not.toHaveBeenCalled();
    });

    it('keeps property totals when the AI audience checkpoint is missing and leaves filtered gaps empty', () => {
        performance.mockImplementation((_site, scope, range, filters, options) => {
            const result = snapshot(scope, range, options);
            if (scope === 'generativeAi' && result.table?.name === 'devices') {
                result.table.coverage = { ...coverage, dataset: 'audience', covered_days: 0, missing_days: 7, partial: true, last_imported_at: null, last_published_at: null };
                result.table.rows = [];
                result.table.has_more = false;
                if (filters.country) {
                    result.coverage = result.table.coverage;
                    result.overview = null;
                    result.series = [{ date: range.from, status: 'missing', metrics: null }];
                }
            }
            return of(result);
        });
        const { view } = open();
        view.scope.set('generativeAi');
        view.selectTable('devices');
        TestBed.tick();
        expect(view.report()?.overview).toEqual(metrics);
        expect(view.report()?.coverage).toMatchObject({ dataset: 'property', partial: false });
        expect(view.page()?.coverage).toMatchObject({ dataset: 'audience', missing_days: 7, partial: true });
        expect(view.page()?.rows).toEqual([]);
        view.selectTable('countries');
        view.filter('countries', 'USA');
        view.selectTable('devices');
        TestBed.tick();
        expect(view.report()?.overview).toBeNull();
        expect(view.report()?.series[0].metrics).toBeNull();
        expect(view.report()?.previous).toBeNull();
    });

    it('discards results and exact filters if the same property was mapped again during the report', () => {
        const { view } = open();
        const late = new Subject<WebReport>();
        performance.mockReturnValueOnce(late);
        view.filter('queries', 'old');
        TestBed.tick();
        getSiteMapping.mockReturnValue(of({ ...mapping, mapped_at: '2026-06-08T00:00:00Z' }));
        late.next(snapshot('overall', week));
        expect(view.report()).toBeNull();
        expect(view.activeFilters()).toEqual([]);
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', week, {}, expect.any(Object));
    });

    it('drops exact filters when the grant changes without a new mapping timestamp', () => {
        const { view } = open();
        getSiteMapping.mockReturnValue(of({ ...mapping, mapping_revision: 'regranted' }));
        performance.mockReturnValueOnce(of(snapshot('overall', week))).mockReturnValueOnce(of({ ...snapshot('overall', week), mapping_revision: 'regranted' }));
        view.filter('queries', 'prior grant');
        TestBed.tick();
        expect(view.activeFilters()).toEqual([]);
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', week, {}, expect.any(Object));
        expect(view.report()?.mapping_revision).toBe('regranted');
    });

    it('rejects stale results even if the current mapping still appears unchanged', () => {
        performance.mockReturnValue(of({ ...snapshot('overall', week), mapping_revision: 'old' }));
        const { view } = open();
        expect(view.target()).toBeNull();
        expect(view.report()).toBeNull();
        expect(view.page()).toBeNull();
    });

    it('ignores initial refresh status from another grant on the same property', () => {
        status.mockReturnValue(of({ ...pending, mapping_revision: 'old' }));
        const { sync, view } = open(true);
        sync.start();
        expect(refresh).not.toHaveBeenCalled();
        expect(view.target()).toBeNull();
        expect(view.report()).toBeNull();
    });

    it('retains the same report on local reload and drops late responses on team change', () => {
        const { view } = open();
        const late = new Subject<WebReport>();
        performance.mockReturnValueOnce(late);
        view.reload();
        TestBed.tick();
        expect(view.report()?.overview).toEqual(metrics);
        TestBed.inject(TeamService).activeTeamId.set('another');
        expect(view.report()).toBeNull();
        late.next(snapshot('overall', week));
        TestBed.tick();
        expect(late.observed).toBe(false);
        expect(view.report()).toBeNull();
    });

    it('falls back to a local overview after table failure and clears everything on denied access', () => {
        const { view } = open();
        performance.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 500 })));
        view.reload();
        TestBed.tick();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', week, {}, undefined);
        expect(view.report()?.overview).toEqual(metrics);
        expect(view.page()).toBeNull();
        performance.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 403 })));
        view.reload();
        TestBed.tick();
        expect(performance).toHaveBeenCalledTimes(4);
        expect(view.target()).toBeNull();
        expect(view.report()).toBeNull();
    });

    it('updates eligible dates on reload after Pacific midnight without shifting the selected week', () => {
        const { view, sync } = open(true);
        expect(view.latestDay()).toBe(week.to);
        const next = '2026-06-08';
        status.mockReturnValue(of({ ...idle, max_date: next }));
        vi.setSystemTime(new Date('2026-06-11T07:01:00Z'));
        view.reload();
        TestBed.tick();
        expect(view.range()).toEqual(week);
        expect(view.latestDay()).toBe(next);
        view.setRange({ ...week, to: next });
        TestBed.tick();
        expect(view.valid()).toBe(true);
        expect(sync.inBounds()).toBe(true);
        expect(status).toHaveBeenCalledTimes(2);
        expect(refresh).not.toHaveBeenCalled();
    });

    it('still reads published history when refresh is disconnected and never shows server text', () => {
        status.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 412, error: 'private diagnostics' })));
        const { view, sync } = open(true);
        expect(sync.notice()).toBe('searchConsole.explore.disconnected');
        expect(view.report()?.overview).toEqual(metrics);
        sync.start();
        expect(refresh).not.toHaveBeenCalled();
    });

    it('keeps a pending window explicit and refuses refresh after retention excludes those dates', () => {
        status.mockReturnValue(of({ ...pending, start_date: '2026-05-31', min_date: '2026-06-01' }));
        const { view, sync } = open(true);
        expect(sync.resume()).toBe(false);
        sync.usePending();
        expect(view.range().from).toBe('2026-05-31');
        expect(sync.resume()).toBe(true);
        expect(sync.inBounds()).toBe(false);
        sync.start();
        expect(refresh).not.toHaveBeenCalled();
    });

    it.each(['overall', 'generativeAi'] as const)('shows scheduled %s progress without taking over the worker generation', (scope) => {
        status.mockImplementation((_site, source) => of({ ...pending, scope: source, scheduled: true }));
        const { view, sync } = open(true);
        view.scope.set(scope);
        TestBed.tick();
        expect(sync.pending()).toMatchObject({ scope, completed_cells: 8 });
        sync.start();
        expect(refresh).not.toHaveBeenCalled();
    });

    it('only continues a user-started generation, keeps the prior result and reloads after publication', () => {
        const { view, sync } = open(true);
        expect(status).toHaveBeenCalledTimes(1);
        expect(refresh).not.toHaveBeenCalled();
        refresh.mockReturnValueOnce(of(pending)).mockReturnValueOnce(of({ ...pending, state: 'succeeded', completed_cells: 56 }));
        sync.start();
        sync.start();
        expect(refresh).toHaveBeenCalledTimes(1);
        expect(refresh).toHaveBeenCalledWith('site', { scope: 'overall', mapping_revision: 'revision', start_date: week.from, end_date: week.to });
        expect(view.page()?.rows[0].value).toBe('exact query');
        vi.advanceTimersByTime(300);
        TestBed.tick();
        expect(refresh).toHaveBeenCalledTimes(2);
        expect(refresh).toHaveBeenLastCalledWith('site', { scope: 'overall', mapping_revision: 'revision', generation: 'run' });
        expect(performance).toHaveBeenCalledTimes(2);
        expect(sync.running()).toBe(false);
    });

    it('resumes from a fresh GET, ignores a different generation and never replays a failed write', () => {
        status.mockReturnValue(of(pending));
        const { sync } = open(true);
        expect(sync.resume()).toBe(true);
        refresh.mockReturnValueOnce(of({ ...pending, generation: 'different' }));
        sync.start();
        expect(status).toHaveBeenCalledTimes(2);
        expect(refresh).toHaveBeenCalledWith('site', { scope: 'overall', mapping_revision: 'revision', generation: 'run' });
        vi.advanceTimersByTime(1000);
        expect(refresh).toHaveBeenCalledTimes(1);
        expect(sync.status()).toBeNull();
        sync.check();
        TestBed.tick();
        refresh.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 0 })));
        sync.start();
        vi.advanceTimersByTime(60000);
        expect(refresh).toHaveBeenCalledTimes(2);
        expect(sync.running()).toBe(false);
        expect(sync.status()).toBeNull();
    });

    it('does not replace unexpected work or post after a mapping revision change', () => {
        const { view, sync } = open(true);
        status.mockReturnValue(of(pending));
        sync.start();
        expect(sync.resume()).toBe(true);
        status.mockReturnValue(of({ ...pending, mapping_revision: 'changed' }));
        sync.start();
        expect(refresh).not.toHaveBeenCalled();
        expect(view.report()).toBeNull();
        expect(view.target()).toBeNull();
    });

    it('replaces only the unfinished window that the manager saw', () => {
        status.mockReturnValue(of({ ...pending, start_date: '2026-05-31' }));
        const { sync } = open(true);
        sync.start();
        expect(refresh).toHaveBeenCalledWith('site', { scope: 'overall', mapping_revision: 'revision', start_date: week.from, end_date: week.to, replace_generation: 'run' });
        sync.pause();
    });

    it.each([409, 412])('reloads progress once without repeating a conflicting write (%i)', (code) => {
        const { sync } = open(true);
        status.mockReturnValueOnce(of(idle)).mockReturnValue(of(pending));
        refresh.mockReturnValue(throwError(() => new HttpErrorResponse({ status: code, error: { code: code === 412 ? 'stale_generation' : 'generation_required' } })));
        sync.start();
        TestBed.tick();
        expect(sync.notice()).toBe('searchConsole.explore.changed');
        expect(sync.resume()).toBe(true);
        expect(sync.running()).toBe(false);
        expect(refresh).toHaveBeenCalledTimes(1);
        expect(status).toHaveBeenCalledTimes(3);
    });

    it('honors quota backoff across ranges and never treats failures as pending', () => {
        const { view, sync } = open(true);
        refresh.mockReturnValue(of({ ...pending, state: 'failed', error_category: 'quota_limited', next_retry_at: '2026-06-10T13:00:00Z' }));
        sync.start();
        view.setRange({ from: '2026-06-02', to: week.to });
        TestBed.tick();
        vi.advanceTimersByTime(60000);
        sync.start();
        expect(sync.running()).toBe(false);
        expect(sync.failure()).toBe('integration.googleSearchConsole.sync.quota_limited');
        expect(refresh).toHaveBeenCalledTimes(1);
    });

    it.each(['hidden', 'deadline', 'role', 'site', 'scope'] as const)('cancels an outstanding step on %s and ignores late progress', (reason) => {
        const { view, sync } = open(true);
        const late = new Subject<RefreshStatus>();
        refresh.mockReturnValueOnce(late);
        sync.start();
        expect(late.observed).toBe(true);
        if (reason === 'hidden') {
            vi.spyOn(document, 'hidden', 'get').mockReturnValue(true);
            document.dispatchEvent(new Event('visibilitychange'));
        } else if (reason === 'deadline') vi.advanceTimersByTime(60000);
        else if (reason === 'role') role(false);
        else if (reason === 'site') TestBed.inject(SiteService).activeSite.set(null);
        else {
            status.mockReturnValue(of({ ...idle, scope: 'generativeAi' }));
            view.scope.set('generativeAi');
        }
        TestBed.tick();
        expect(late.observed).toBe(false);
        late.next(pending);
        vi.advanceTimersByTime(60000);
        expect(refresh).toHaveBeenCalledTimes(1);
        expect(sync.running()).toBe(false);
    });

    it('lets managers pause by leaving the view without continuing an in-flight request', async () => {
        role(true);
        status.mockReturnValue(of({ ...idle, max_date: settledWeek().to }));
        const step = new Subject<RefreshStatus>();
        refresh.mockReturnValueOnce(step);
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        expect(refresh).not.toHaveBeenCalled();
        const start = Array.from(el.querySelectorAll('button')).find((button) => button.textContent?.includes(en.searchConsole.explore.refresh));
        start!.click();
        expect(step.observed).toBe(true);
        fixture.destroy();
        expect(step.observed).toBe(false);
        expect(refresh).toHaveBeenCalledTimes(1);
    });

    it('shows one publication time when both timestamps round to the same minute', async () => {
        performance.mockImplementation((_site, scope, range, _filters, options) => {
            const report = snapshot(scope, range, options);
            report.coverage.last_published_at = '2026-06-09T00:00:03Z';
            return of(report);
        });
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        const overview = el.querySelector('app-search-context-chart')?.closest('section');
        expect(overview?.textContent).toContain(en.searchConsole.explore.published);
        expect(overview?.textContent).not.toContain(en.searchConsole.explore.imported);
        expect(el.querySelector('.breakdown')?.textContent).toContain(en.searchConsole.explore.imported);
    });

    it('exposes server ordering and a reversible exact row filter without appearance drilldowns', async () => {
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        el.querySelector<HTMLButtonElement>('th[aria-sort="descending"] button')!.click();
        await fixture.whenStable();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', expect.any(Object), {}, expect.objectContaining({ sort: 'clicks', direction: 'asc' }));
        el.querySelector<HTMLButtonElement>('button[aria-describedby="explore-filter-hint"]')!.click();
        await fixture.whenStable();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', expect.any(Object), { query: 'exact query' }, expect.any(Object));
        const appearance = Array.from(el.querySelectorAll('button')).find((button) => button.textContent?.trim() === en.searchConsole.explore.appearance);
        expect(appearance?.disabled).toBe(true);
        el.querySelector<HTMLButtonElement>('app-filter-chip-row button')!.click();
        await fixture.whenStable();
        expect(appearance?.disabled).toBe(false);
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', expect.any(Object), {}, expect.any(Object));
    });

    it('displays paths and hosts without normalizing the page used for the accessible name or filter', async () => {
        const exact = 'https://Docs.example.test:443/a/../guide%2Fintro?x=1&x=two+words#top';
        const pages = [exact, 'https://example.test', 'https://example.test?x=1#', 'javascript:alert(1)', 'https://user@example.test/docs'];
        performance.mockImplementation((_site, scope, range, _filters, options) => {
            const report = snapshot(scope, range, options);
            if (report.table?.name === 'pages') report.table.rows = pages.map((value) => ({ ...metrics, value }));
            return of(report);
        });
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        findButton(el, en.searchConsole.explore.pages)!.click();
        await fixture.whenStable();
        const button = findButton(el, exact)!;
        expect(button.getAttribute('aria-label')).toBe(exact);
        expect(button.title).toBe(exact);
        expect(button.querySelector('.page-url')?.textContent).toBe(exact);
        expect(button.querySelector('.filter-value')?.textContent).toBe('/a/../guide%2Fintro?x=1&x=two+words#top');
        expect(button.querySelector('.page-host')?.textContent).toBe('Docs.example.test:443');
        expect(findButton(el, pages[1])?.querySelector('.filter-value')?.textContent).toBe('/');
        expect(findButton(el, pages[2])?.querySelector('.filter-value')?.textContent).toBe('/?x=1#');
        const table = button.closest('table')!;
        expect(table.querySelectorAll('th[scope="row"]')).toHaveLength(5);
        expect(table.querySelectorAll('tbody button')).toHaveLength(3);
        expect(table.querySelector('a')).toBeNull();
        const reads = performance.mock.calls.length;
        button.focus();
        expect(performance).toHaveBeenCalledTimes(reads);
        button.click();
        await fixture.whenStable();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', expect.any(Object), { page: exact }, expect.objectContaining({ table: 'pages' }));
        expect(landings).not.toHaveBeenCalled();
    });

    it('keeps translated row labels in column order and retains the server sort across page changes', async () => {
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        const table = findButton(el, 'exact query')!.closest('table')!;
        const labels = () => Array.from(table.querySelectorAll('tbody td [aria-hidden="true"]'), (label) => label.textContent?.trim());
        const kpis = en.searchConsole.kpis;
        expect(labels()).toEqual([kpis.clicks, kpis.impressions, kpis.ctr, kpis.position]);
        expect(table.querySelector('td .sr-only')?.textContent?.trim()).toBe(en.comparison.unavailable);
        findButton(table, kpis.impressions)!.click();
        await fixture.whenStable();
        expect(table.querySelector('th[aria-sort="descending"]')?.textContent?.trim()).toBe(kpis.impressions);
        findButton(el, '50')!.click();
        await fixture.whenStable();
        expect(findButton(el, '50')?.getAttribute('aria-pressed')).toBe('true');
        expect(findButton(el, en.common.previous)?.disabled).toBe(true);
        findButton(el, en.common.next)!.click();
        await fixture.whenStable();
        const order = { table: 'queries', limit: 50, sort: 'impressions', direction: 'desc' };
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', expect.any(Object), {}, { ...order, offset: 50 });
        expect(findButton(el, en.common.next)?.disabled).toBe(true);
        findButton(el, en.common.previous)!.click();
        await fixture.whenStable();
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', expect.any(Object), {}, { ...order, offset: 0 });
        findButton(el, en.searchConsole.explore.generativeAi)!.click();
        await fixture.whenStable();
        expect(findButton(el, en.searchConsole.explore.pages)?.getAttribute('aria-pressed')).toBe('true');
        const reads = performance.mock.calls.length;
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        const ai = de.searchConsole.kpis;
        expect(labels()).toEqual([ai.clicks, ai.impressions, ai.ctr]);
        expect(table.querySelectorAll('th[scope="col"]')).toHaveLength(4);
        expect(performance).toHaveBeenCalledTimes(reads);
    });

    it('waits for a deliberate action on one exact page, omits the query and returns without reloading Explore', async () => {
        const goals = vi.spyOn(TestBed.inject(AnalyticsService), 'getGoals').mockReturnValue(of([]));
        const pending = new Subject<LandingReport>();
        landings.mockReturnValue(pending);
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        const button = (name: string) => findButton(el, name);
        const labels = en.searchConsole.landings;
        expect(button(labels.open)).toBeUndefined();
        button('exact query')!.click();
        await fixture.whenStable();
        button(en.searchConsole.explore.pages)!.click();
        await fixture.whenStable();
        expect(button(labels.open)).toBeUndefined();
        button('https://example.test/web')!.click();
        await fixture.whenStable();
        expect(landings).not.toHaveBeenCalled();
        expect(goals).not.toHaveBeenCalled();
        const reads = performance.mock.calls.length;
        const trigger = button(labels.open)!;
        expect(trigger.getAttribute('aria-haspopup')).toBe('dialog');
        trigger.click();
        await fixture.whenStable();
        expect(goals).toHaveBeenCalledTimes(1);
        expect(goals).toHaveBeenCalledWith('site');
        expect(landings).toHaveBeenCalledTimes(1);
        expect(landings).toHaveBeenCalledWith({ site: 'site', page: 'https://example.test/web', ...settledWeek(), mapping_revision: 'revision' }, null);
        expect(pending.observed).toBe(true);
        const back = document.body.querySelector<HTMLButtonElement>('.dialog-shell-footer button')!;
        expect(back.textContent?.trim()).toBe(labels.back);
        back.click();
        await fixture.whenStable();
        expect(pending.observed).toBe(false);
        expect(trigger.getAttribute('aria-expanded')).toBe('false');
        expect(performance).toHaveBeenCalledTimes(reads);
        expect(performance).toHaveBeenLastCalledWith('site', 'overall', expect.any(Object), { query: 'exact query', page: 'https://example.test/web' }, expect.any(Object));
        expect(refresh).not.toHaveBeenCalled();
    });

    it.each(['site', 'mapping', 'share'] as const)('drops pending native reads on %s changes without replaying requests', async (reason) => {
        const pending = new Subject<LandingReport>();
        const goals = new Subject<Goal[]>();
        vi.spyOn(TestBed.inject(AnalyticsService), 'getGoals').mockReturnValue(goals);
        landings.mockReturnValue(pending);
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        const click = async (name: string) => {
            findButton(el, name)!.click();
            await fixture.whenStable();
        };
        await click(en.searchConsole.explore.generativeAi);
        await click('https://example.test/ai');
        await click(en.searchConsole.landings.open);
        expect(landings).toHaveBeenCalledWith(expect.objectContaining({ page: 'https://example.test/ai' }), null);
        expect(pending.observed && goals.observed).toBe(true);
        const reads = performance.mock.calls.length;
        if (reason === 'mapping') pending.error(new HttpErrorResponse({ status: 412 }));
        else if (reason === 'site') TestBed.inject(SiteService).activeSite.set(null);
        else TestBed.inject(ShareService).setToken('share');
        await fixture.whenStable();
        expect(pending.observed).toBe(false);
        expect(goals.observed).toBe(false);
        expect(el.textContent).not.toContain(en.searchConsole.landings.open);
        expect(el.textContent).not.toContain('https://example.test/ai');
        if (reason === 'mapping') expect(el.textContent).toContain(en.searchConsole.landings.changed);
        expect(landings).toHaveBeenCalledTimes(1);
        expect(performance).toHaveBeenCalledTimes(reads);
        expect(status).not.toHaveBeenCalled();
        expect(refresh).not.toHaveBeenCalled();
    });

    it('explains disabled AI tables and lets readers explicitly undo exact filters', async () => {
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        const labels = en.searchConsole.explore;
        const button = (name: string) => findButton(el, name)!;
        const click = async (name: string) => {
            button(name).click();
            await fixture.whenStable();
        };
        await click(labels.generativeAi);
        expect(el.querySelector('#explore-ai-filters')).toBeNull();
        expect(button(labels.queries)).toBeUndefined();
        expect(button(labels.appearance)).toBeUndefined();
        await click(labels.devices);
        await click('MOBILE');
        expect(button(labels.pages).disabled).toBe(true);
        expect(el.querySelector('#explore-ai-filters')?.textContent).toContain(labels.aiFilters);
        expect(button(labels.overall).getAttribute('aria-describedby')).toBe('explore-scope-reset');
        expect(el.textContent).toContain(labels.scopeReset);
        await click(labels.countries);
        await click('USA');
        expect(performance).toHaveBeenLastCalledWith('site', 'generativeAi', expect.any(Object), { country: 'USA', device: 'MOBILE' }, expect.objectContaining({ table: 'countries' }));
        await click(en.common.actions.clearAll);
        expect(button(labels.pages).disabled).toBe(false);
        await click(labels.pages);
        await click('https://example.test/ai');
        expect(button(labels.countries).disabled).toBe(true);
        expect(button(labels.devices).disabled).toBe(true);
        el.querySelector<HTMLButtonElement>('app-filter-chip-row button')!.click();
        await fixture.whenStable();
        expect(button(labels.countries).disabled).toBe(false);
        expect(button(labels.devices).disabled).toBe(false);
        expect(el.querySelector('#explore-scope-reset')).toBeNull();
    });

    it('compares only the returned overview even when the query panel omits anonymous rows', async () => {
        performance.mockImplementation((_site, scope, range, _filters, options) => {
            const result = snapshot(scope, range, options);
            result.previous = { from: '2026-05-25', to: '2026-05-31', overview: { clicks: 0, impressions: 0, average_position: null, ctr: null } };
            return of(result);
        });
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        expect(el.textContent).toContain(en.searchConsole.explore.anonymous);
        expect(el.querySelector('app-search-context-chart .kpi')?.textContent).toContain(en.comparison.previousPeriod + ' · 0');
        expect(el.textContent).not.toContain(en.searchConsole.explore.noComparison);
        expect(el.querySelectorAll('app-search-context-chart .kpi')[3].textContent).toContain('—');
    });

    it('keeps the known zero in the trend when missing dates rule out an overview', async () => {
        performance.mockImplementation((_site, scope, range, _filters, options) => {
            const result = snapshot(scope, range, options);
            result.coverage = { ...result.coverage, covered_days: 1, empty_days: 1, missing_days: 6, partial: true };
            result.overview = null;
            result.series = [
                { date: range.from, status: 'missing', metrics: null },
                { date: range.to, status: 'empty', metrics: { clicks: 0, impressions: 0, ctr: null, average_position: null } }
            ];
            return of(result);
        });
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('app-search-context-chart .kpi .value')?.textContent).toContain('—');
        const chart: SeriesChart = fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        expect(chart.data().map((point) => point['clicks'])).toEqual([null, 0]);
    });

    it('hides the prior comparison if the local read fails after publication', async () => {
        role(true);
        const range = settledWeek();
        status.mockReturnValue(of({ ...idle, max_date: range.to }));
        refresh.mockReturnValue(of({ ...pending, start_date: range.from, end_date: range.to, state: 'succeeded', max_date: range.to }));
        performance.mockImplementation((_site, scope, dates, _filters, options) => {
            const result = snapshot(scope, dates, options);
            result.previous = { from: '2026-05-25', to: '2026-05-31', overview: metrics };
            return of(result);
        });
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        const previous = en.comparison.previousPeriod + ' · ';
        expect(el.textContent).toContain(previous);
        performance.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 503 })));
        const start = Array.from(el.querySelectorAll('button')).find((button) => button.textContent?.includes(en.searchConsole.explore.refresh));
        start!.click();
        await fixture.whenStable();
        expect(refresh).toHaveBeenCalledTimes(1);
        expect(performance).toHaveBeenCalledTimes(3);
        expect(el.textContent).toContain(en.searchConsole.states.partial);
        expect(el.querySelectorAll('app-search-context-chart .kpi')).toHaveLength(4);
        expect(el.textContent).not.toContain(previous);
        expect(el.textContent).toContain(en.searchConsole.explore.noComparison);
    });

    it('renders unavailable and empty days distinctly, excludes AI position and updates localized labels', async () => {
        performance.mockImplementation((_site, scope, range, _filters, options) => {
            const result = snapshot(scope, range, options);
            result.coverage = { ...result.coverage, covered_days: 1, empty_days: 1, missing_days: 6, partial: true };
            result.overview = { clicks: 0, impressions: 0, ctr: null, average_position: null };
            result.series = [
                { date: range.from, status: 'missing', metrics: null },
                { date: range.to, status: 'empty', metrics: result.overview }
            ];
            return of(result);
        });
        const fixture = TestBed.createComponent(SearchConsoleExplore);
        await fixture.whenStable();
        const el: HTMLElement = fixture.nativeElement;
        expect(el.querySelectorAll('app-search-context-chart .kpi')).toHaveLength(4);
        expect(el.textContent).toContain(en.searchConsole.explore.noComparison);
        expect(el.textContent).toContain(en.searchConsole.explore.missing);
        expect(el.textContent).toContain(en.searchConsole.explore.empty);
        expect(el.textContent).not.toContain(en.searchConsole.explore.quota);
        const chart = (): SeriesChart => fixture.debugElement.query(By.directive(SeriesChart)).componentInstance;
        expect(
            chart()
                .data()
                .map((point) => point['clicks'])
        ).toEqual([null, 0]);
        const button = (name: string) => Array.from(el.querySelectorAll('button')).find((item) => item.textContent?.trim() === name);
        button(en.searchConsole.explore.generativeAi)!.click();
        await fixture.whenStable();
        expect(el.textContent).toContain(en.searchConsole.explore.ai);
        expect(button(en.searchConsole.explore.queries)).toBeUndefined();
        expect(el.querySelectorAll('app-search-context-chart .kpi')).toHaveLength(3);
        expect(el.textContent).not.toContain(en.searchConsole.kpis.position);
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(el.textContent).toContain(de.searchConsole.explore.ai);
        expect(el.textContent).not.toContain(de.searchConsole.explore.aiFilters);
        expect(chart().series()[0].label).toBe(de.searchConsole.kpis.clicks);
        expect(status).not.toHaveBeenCalled();
    });
});
