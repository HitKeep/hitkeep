import { ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal, signal, viewChild } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { TabsModule } from '@openng/optimus-ui/tabs';
import { PageFrame } from '@components/page-frame/page-frame';
import type { DateRange } from '@components/range-toolbar/range-options';
import type { RangeSelectEvent } from '@components/range-toolbar/range-toolbar';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { isSearchConsolePreset, SEARCH_CONSOLE_RANGES, searchConsoleDates, searchConsoleRange } from '@core/analytics/search-console-calendar';
import { SearchConsoleDrilldown } from '@features/analytics/components/search-console-drilldown';
import { GoogleSearchConsolePage } from '@pages/integration/google-search-console/google-search-console';
import { injectReportRange, type ReportRangeSelection } from '@services/report-range-preferences.service';
import { injectSearchConsoleScope, supportsSearchConsoleFilters } from '@services/search-console-state';

import { SearchConsoleExplore } from './explore';

@Component({
    selector: 'app-search-console',
    imports: [PageFrame, ReportRangeToolbar, TabsModule, MessageModule, ButtonModule, TranslocoPipe, GoogleSearchConsolePage, SearchConsoleDrilldown, SearchConsoleExplore],
    templateUrl: './search-console.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SearchConsolePage {
    private readonly router = inject(Router);
    private readonly route = inject(ActivatedRoute);
    private readonly query = toSignal(this.route.queryParamMap, { initialValue: this.route.snapshot.queryParamMap });
    private readonly reportRange = injectReportRange({ value: '28d' });
    protected readonly scope = injectSearchConsoleScope();
    protected readonly canConfigure = computed(() => this.scope()?.manageSite || this.scope()?.manageTeam);
    protected readonly tab = computed(() => {
        const query = this.query();
        const tab = query.get('tab');
        // Preserve scheduled report links and their global date and path filters.
        if (!tab && !['range', 'from', 'to', 'filter', 'oauth'].some((key) => query.has(key))) return 'explore';
        return tab === 'explore' || (tab === 'connection' && this.canConfigure()) ? tab : 'performance';
    });
    protected readonly notice = linkedSignal({ source: () => ({ scope: this.scope(), tab: this.tab() }), computation: (): string | null => null });
    protected readonly filters = injectRouteFilters();
    protected readonly supported = computed(() => !this.filters.invalid().length && supportsSearchConsoleFilters(this.filters.rules()));
    protected readonly report = viewChild(SearchConsoleDrilldown);
    protected readonly refreshKey = signal(0);
    protected readonly ranges = SEARCH_CONSOLE_RANGES;
    protected readonly range = computed(() => {
        // Resolve live presets again on refresh and when returning to Performance.
        this.tab();
        this.refreshKey();
        return searchConsoleRange(this.reportRange.selectedRange(), this.reportRange.customRangeDates());
    });
    protected readonly calendarSelection = computed<ReportRangeSelection>(() => {
        const range = this.reportRange.selectedRange();
        if (isSearchConsolePreset(range.value)) return { range, customRangeDates: null };

        // Show the actual dates for custom ranges and legacy intraday links.
        const period = this.range();
        const dates = period && [period.from, period.to].map((date) => new Date(date.slice(0, 10) + 'T00:00:00'));
        return { range: { value: 'custom' }, customRangeDates: dates };
    });

    constructor() {
        effect(() => {
            const query = this.query();
            const tab = this.tab();
            if (!this.scope()) return;
            if (query.get('tab') === 'connection' && tab !== 'connection') {
                this.notice.set('searchConsole.states.denied');
            } else if (tab === 'connection' && query.has('oauth')) {
                switch (query.get('oauth')) {
                    case 'cancelled':
                        this.notice.set('searchConsole.states.cancelled');
                        break;
                    case 'denied':
                        this.notice.set('searchConsole.states.denied');
                        break;
                    case 'failed':
                        this.notice.set('integration.googleSearchConsole.errors.connect');
                        break;
                    // The live account status confirms a successful callback.
                    // URL parameters alone never establish a connection.
                    default:
                        this.notice.set(null);
                }
            }
            if (query.get('tab') !== tab || query.has('oauth')) {
                void this.router.navigate([], { relativeTo: this.route, queryParams: { tab, oauth: null }, queryParamsHandling: 'merge', replaceUrl: true });
            }
        });
    }

    protected changeTab(tab: string | number | undefined) {
        if (tab === this.tab() || (tab !== 'performance' && tab !== 'explore' && !(tab === 'connection' && this.canConfigure()))) return;
        this.notice.set(null);
        void this.router.navigate([], { relativeTo: this.route, queryParams: { tab, oauth: null }, queryParamsHandling: 'merge' });
    }

    protected filter(type: 'path' | 'country' | 'device') {
        return this.filters.rules().find((rule) => rule.type === type)?.value ?? null;
    }

    // Calendar labels travel unchanged in links. Converting through browser-local
    // instants here would shift a selected day across midnight in many time zones.
    private readonly zoomHistory = linkedSignal({
        source: () => ({ scope: this.scope(), tab: this.tab() }),
        computation: (): { origin: ReportRangeSelection; selected: DateRange } | null => null
    });
    protected readonly zoomOrigin = computed(() => {
        const state = this.zoomHistory();
        const query = this.query();
        return state && query.get('from') === state.selected.from && query.get('to') === state.selected.to ? state.origin : null;
    });

    protected zoom(interval: DateRange) {
        const current = this.range();
        const from = interval.from.slice(0, 10);
        const to = interval.to.slice(0, 10);
        if (!current || this.tab() !== 'performance' || this.report()?.loading() || from >= to || from < current.from.slice(0, 10) || to > current.to.slice(0, 10)) return;
        const origin = this.zoomOrigin();
        this.zoomHistory.set({ origin: origin ?? this.calendarSelection(), selected: { from, to } });
        void this.router.navigate([], { relativeTo: this.route, queryParams: { range: null, from, to }, queryParamsHandling: 'merge', preserveFragment: true, replaceUrl: !!origin });
    }

    protected resetZoom() {
        const origin = this.zoomOrigin();
        if (origin) this.selectRange({ value: origin.range, customRange: origin.customRangeDates });
    }

    protected selectRange({ value: range, customRange }: RangeSelectEvent) {
        const dates = range.value === 'custom' ? searchConsoleDates(customRange) : null;
        if (range.value === 'custom' && !dates) return;
        this.zoomHistory.set(null);
        const queryParams = dates ? { range: null, ...dates } : { range: range.value, from: null, to: null };
        void this.router.navigate([], { relativeTo: this.route, queryParams, queryParamsHandling: 'merge', preserveFragment: true });
    }

    protected refresh() {
        this.refreshKey.update((key) => key + 1);
    }
}
