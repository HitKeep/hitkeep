import { ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal, signal, viewChild } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { TabsModule } from '@openng/optimus-ui/tabs';
import { PageFrame } from '@components/page-frame/page-frame';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { SearchConsoleDrilldown } from '@features/analytics/components/search-console-drilldown';
import { GoogleSearchConsolePage } from '@pages/integration/google-search-console/google-search-console';
import { injectReportRange } from '@services/report-range-preferences.service';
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
        const tab = this.query().get('tab');
        return tab === 'explore' || (tab === 'connection' && this.canConfigure()) ? tab : 'performance';
    });
    protected readonly notice = linkedSignal({ source: () => ({ scope: this.scope(), tab: this.tab() }), computation: (): string | null => null });
    protected readonly filters = injectRouteFilters();
    protected readonly supported = computed(() => !this.filters.invalid().length && supportsSearchConsoleFilters(this.filters.rules()));
    protected readonly range = computed(() => this.reportRange.currentDateRange());
    protected readonly report = viewChild(SearchConsoleDrilldown);
    protected readonly refreshKey = signal(0);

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

    protected refresh() {
        this.refreshKey.update((key) => key + 1);
    }
}
