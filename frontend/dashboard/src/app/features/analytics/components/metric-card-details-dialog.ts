import { NgOptimizedImage } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, effect, inject, input, linkedSignal, output, signal } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoDecimalPipe } from '@jsverse/transloco-locale';
import type { SortMeta } from '@openng/optimus-ui/api';
import type { TableLazyLoadEvent } from '@openng/optimus-ui/table';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import type { FilterChipItem, FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { PageState } from '@components/page-state/page-state';
import { AppTable, AppTableCell, type AppTableColumn } from '@components/table/table';
import { browserIconUrl } from '@core/i18n/browser-utils';
import { countryFlagUrl, languageFlagUrl } from '@core/i18n/flag-utils';
import { injectActiveLang } from '@core/i18n/active-lang';
import { aiCategoryLabel } from '@features/analytics/ai-category-labels';
import { SiteFavicon } from '@features/sites/components/site-favicon';
import { AIAgentIconsService } from '@services/ai-agent-icons.service';
import { type DimensionPage, StatsService } from '../services/stats.service';
import type { StatsQueryRequest } from '../services/stats-query';
import type { MetricCardConfig } from './metric-card-group';
import type { MetricListItem } from './metric-list';

type BreakdownRow = DimensionPage['items'][number];

@Component({
    selector: 'app-metric-card-details-dialog',
    changeDetection: ChangeDetectionStrategy.OnPush,
    imports: [NgOptimizedImage, DialogShell, PageState, AppTable, AppTableCell, SiteFavicon, TranslocoPipe, TranslocoDecimalPipe],
    template: `
        <app-dialog-shell [title]="card().title" [visible]="true" width="48rem" [secondaryLabel]="'common.actions.close' | transloco" [showPrimary]="false" (visibleChange)="!$event && closed.emit()">
            @if (page.error()) {
                <app-page-state titleKey="trafficRecords.errorTitle" messageKey="trafficRecords.errorDescription" icon="pi pi-exclamation-circle" actionLabelKey="common.actions.retry" actionIcon="pi pi-refresh" (actionClicked)="page.reload()" />
            }
            <app-table
                [style.display]="page.error() ? 'none' : null"
                [value]="items()"
                [columns]="columns()"
                [stateKey]="'metric-breakdown-' + card().id"
                ariaLabelKey="table.metricDetails"
                [ariaLabelParams]="{ metric: card().title }"
                dataKey="name"
                [lazy]="true"
                [first]="offset()"
                [rows]="rowsPerPage()"
                [rowsPerPageOptions]="[25, 50, 100]"
                [totalRecords]="total()"
                [loading]="page.isLoading()"
                [defaultSort]="defaultSort()"
                [attr.aria-busy]="page.isLoading()"
                [selectable]="!page.isLoading()"
                [rowSelected]="isRowActive"
                [externalChips]="filterChips()"
                [externalScopeChips]="scopeChips()"
                emptyTextKey="common.empty.noDataTitle"
                (lazyLoad)="onLazyLoad($event)"
                (rowSelect)="selectRow($event)"
                (clearExternalFilters)="clearFilters.emit()"
                data-testid="metric-breakdown-table"
            >
                <ng-template appTableCell="name" let-row>
                    <div class="relative flex min-w-0 items-center gap-2 overflow-hidden rounded px-2 py-1">
                        @if (barWidth(row) > 0) {
                            <div aria-hidden="true" class="pointer-events-none absolute inset-y-0 start-0 rounded-e bg-[color-mix(in_srgb,var(--p-primary-color)_14%,transparent)] transition-[width] duration-200" [style.width.%]="barWidth(row)"></div>
                        }
                        <div class="relative z-10 flex min-w-0 flex-1 items-center gap-2">
                            @if (card().showBrowserIcons) {
                                <img [ngSrc]="browserIcon(row.name)" class="size-4 shrink-0" [width]="16" [height]="16" alt="" />
                            } @else if (card().showCountryFlags && countryFlag(row.name); as flagUrl) {
                                <img [ngSrc]="flagUrl" class="size-4 shrink-0" [width]="16" [height]="16" alt="" />
                            } @else if (card().showLanguageFlags && languageFlag(row.name); as flagUrl) {
                                <img [ngSrc]="flagUrl" class="size-4 shrink-0" [width]="16" [height]="16" alt="" />
                            } @else if (faviconDomain(row.name); as domain) {
                                <app-site-favicon compact [site]="{ domain }" />
                            } @else if (deviceIcon(row.name); as iconClass) {
                                <i [class]="iconClass + ' shrink-0 text-sm text-muted-color'" aria-hidden="true"></i>
                            }
                            <span class="truncate font-medium text-[var(--p-text-color)]" [title]="displayLabel(row.name)">{{ displayLabel(row.name) }}</span>
                            @if (!page.isLoading() && externalHref(row.name); as href) {
                                <a
                                    class="shrink-0 text-muted-color transition-colors hover:text-[var(--p-primary-color)]"
                                    [href]="href"
                                    target="_blank"
                                    rel="noopener noreferrer"
                                    [attr.aria-label]="externalAriaLabel()"
                                    (click)="$event.stopPropagation()"
                                >
                                    <i class="pi pi-external-link text-xs" aria-hidden="true"></i>
                                </a>
                            }
                        </div>
                    </div>
                </ng-template>

                <ng-template appTableCell="share" let-row>
                    <span class="tabular-nums text-muted-color">{{ sharePercent(row) | translocoDecimal: { maximumFractionDigits: 1 } }}%</span>
                </ng-template>

                <ng-template appTableCell="pageviews" let-row>
                    <span class="font-semibold tabular-nums">{{ row.pageviews | translocoDecimal }}</span>
                </ng-template>

                <ng-template appTableCell="visitors" let-row>
                    <span class="font-semibold tabular-nums">{{ row.visitors | translocoDecimal }}</span>
                </ng-template>
            </app-table>
        </app-dialog-shell>
    `
})
export class MetricCardDetailsDialog {
    readonly request = input.required<StatsQueryRequest>();
    readonly card = input.required<MetricCardConfig>();
    readonly filterChips = input<readonly FilterChipItem[]>([]);
    readonly scopeChips = input<readonly FilterScopeChip[]>([]);
    readonly selected = output<MetricListItem>();
    readonly clearFilters = output<void>();
    readonly closed = output<void>();

    private readonly stats = inject(StatsService);
    private readonly transloco = inject(TranslocoService);
    private readonly aiAgentIcons = inject(AIAgentIconsService);
    private readonly activeLang = injectActiveLang();

    protected readonly rowsPerPage = signal(50);
    protected readonly sessionPages = computed(() => this.card().dimension === 'landing' || this.card().dimension === 'exit');
    protected readonly defaultSort = computed<SortMeta>(() => ({ field: this.sessionPages() ? 'visitors' : 'pageviews', order: -1 }));
    protected readonly sortField = linkedSignal({
        source: () => `${this.request().siteId}:${this.card().id}`,
        computation: (): string => (this.sessionPages() ? 'visitors' : 'pageviews')
    });
    protected readonly sortOrder = linkedSignal({
        source: () => `${this.request().siteId}:${this.card().id}`,
        computation: (): 'asc' | 'desc' => 'desc'
    });
    protected readonly search = linkedSignal({
        source: () => `${this.request().siteId}:${this.card().id}`,
        computation: () => ''
    });
    private readonly filterScopeKey = computed(() =>
        JSON.stringify({
            filters: this.request().filters ?? [],
            goalIds: this.request().goalIds ?? [],
            funnelIds: this.request().funnelIds ?? []
        })
    );
    protected readonly offset = linkedSignal({
        source: () => `${this.request().siteId}:${this.card().id}:${this.search()}:${this.sortField()}:${this.sortOrder()}:${this.filterScopeKey()}`,
        computation: () => 0
    });

    protected readonly columns = computed<AppTableColumn<BreakdownRow>[]>(() => {
        const cols: AppTableColumn<BreakdownRow>[] = [{ field: 'name', headerKey: 'common.columns.name', filterable: false, frozen: true }];
        if (this.shareTotal() > 0) {
            cols.push({ field: 'share', headerKey: 'dashboard.journeys.rate', type: 'number', align: 'end', filterable: false, exportValue: (row) => String(this.sharePercent(row)) });
        }
        if (!this.sessionPages()) {
            cols.push({ field: 'pageviews', headerKey: 'dashboard.kpis.pageviews', type: 'number', align: 'end', filterable: false });
        }
        cols.push({ field: 'visitors', headerKey: 'opportunities.evidence.sessions', type: 'number', align: 'end', filterable: false });
        return cols;
    });

    protected readonly isRowActive = (row: BreakdownRow): boolean => {
        const active = this.card().activeValue;
        return (Boolean(active) && active === row.name) || !!this.request().filters?.some((rule) => rule.type === this.card().filterType && (rule.operator ?? 'eq') === 'eq' && rule.value === row.name);
    };

    protected readonly page = rxResource({
        params: () => ({
            card: this.card(),
            request: this.request(),
            search: this.search(),
            sortField: this.sortField(),
            sortOrder: this.sortOrder(),
            offset: this.offset(),
            limit: this.rowsPerPage()
        }),
        stream: ({ params: { card, request, search, sortField, sortOrder, offset, limit } }) =>
            this.stats.fetchBreakdown({ ...request, filters: [...(request.filters ?? []), ...(card.dimensionFilters ?? [])] }, card.dimension!, search, offset, limit, sortField, sortOrder)
    });

    // Retain the previous page while searching, sorting, filtering, or paginating so the table never flashes empty.
    private readonly cachedPage = linkedSignal({
        source: () => `${this.request().siteId}:${this.card().id}`,
        computation: (): DimensionPage | null => null
    });

    protected readonly items = computed(() => this.cachedPage()?.items ?? []);
    protected readonly total = computed(() => this.cachedPage()?.total ?? 0);
    private readonly shareTotal = computed(() => this.card().breakdownTotal ?? this.card().shareTotal ?? 0);
    private readonly maxValue = computed(() => {
        const rows = this.items();
        if (!rows.length) return 0;
        return Math.max(...rows.map((row) => (this.sessionPages() ? row.visitors : row.pageviews)), 0);
    });

    constructor() {
        effect(() => {
            if (this.page.hasValue()) {
                this.cachedPage.set(this.page.value());
            }
        });
    }

    protected onLazyLoad(event: TableLazyLoadEvent): void {
        const nextSearch = typeof event.globalFilter === 'string' ? event.globalFilter.trim() : '';
        const nextLimit = event.rows ?? this.rowsPerPage();
        const sort = event.multiSortMeta?.[0] ?? (event.sortField ? { field: String(event.sortField), order: event.sortOrder ?? -1 } : null);
        const nextSortField = sort?.field ?? this.defaultSort().field;
        const nextSortOrder: 'asc' | 'desc' = sort?.order === 1 ? 'asc' : 'desc';
        const queryChanged = nextSearch !== this.search() || nextSortField !== this.sortField() || nextSortOrder !== this.sortOrder();
        if (nextSearch !== this.search()) {
            this.search.set(nextSearch);
        }
        if (nextSortField !== this.sortField()) {
            this.sortField.set(nextSortField);
        }
        if (nextSortOrder !== this.sortOrder()) {
            this.sortOrder.set(nextSortOrder);
        }
        if (nextLimit !== this.rowsPerPage()) {
            this.rowsPerPage.set(nextLimit);
        }
        this.offset.set(queryChanged ? 0 : (event.first ?? 0));
    }

    protected selectRow(row: BreakdownRow): void {
        this.selected.emit({ name: row.name, value: row.pageviews });
    }

    protected barWidth(row: BreakdownRow): number {
        const value = this.sessionPages() ? row.visitors : row.pageviews;
        const max = this.maxValue();
        return max > 0 ? Math.min(100, (100 * value) / max) : 0;
    }

    protected sharePercent(row: BreakdownRow): number {
        const total = this.shareTotal();
        if (total <= 0) return 0;
        const value = this.sessionPages() ? row.visitors : row.pageviews;
        return (100 * value) / total;
    }

    protected displayLabel(name: string): string {
        const lang = this.activeLang();
        const card = this.card();
        if (card.showAICategoryNames) {
            return aiCategoryLabel(this.transloco, name);
        }
        if (card.showCountryNames && /^[A-Z]{2}$/i.test(name.trim())) {
            try {
                return new Intl.DisplayNames([lang], { type: 'region' }).of(name.trim().toUpperCase()) ?? name;
            } catch {
                return name;
            }
        }
        if (card.showLanguageNames && /^[a-z]{2,3}$/i.test(name.trim())) {
            try {
                return new Intl.DisplayNames([lang], { type: 'language' }).of(name.trim().toLowerCase()) ?? name;
            } catch {
                return name;
            }
        }
        return name;
    }

    protected browserIcon(name: string): string {
        return browserIconUrl(name);
    }

    protected countryFlag(name: string): string | null {
        return countryFlagUrl(name);
    }

    protected languageFlag(name: string): string | null {
        return languageFlagUrl(name);
    }

    protected faviconDomain(name: string): string | null {
        const card = this.card();
        if (card.aiIconKind === 'agent') {
            return this.aiAgentIcons.agentIconHost(name);
        }
        if (card.aiIconKind === 'source') {
            return this.aiAgentIcons.referrerIconHost(name);
        }
        if (card.linkMode === 'path') {
            return card.siteDomain ?? null;
        }
        if (card.linkMode === 'url') {
            if (!name || name === '(Direct)' || name === 'Direct') return null;
            try {
                const parsed = new URL(name.startsWith('http://') || name.startsWith('https://') ? name : `https://${name}`);
                return parsed.hostname;
            } catch {
                return null;
            }
        }
        return null;
    }

    protected deviceIcon(name: string): string | null {
        if (this.card().dimension !== 'device') return null;
        const lower = name.toLowerCase();
        if (lower.includes('mobile')) return 'pi pi-mobile';
        if (lower.includes('tablet')) return 'pi pi-tablet';
        return 'pi pi-desktop';
    }

    protected externalHref(name: string): string | null {
        const card = this.card();
        if (card.linkMode === 'path' && card.siteDomain) {
            const path = name.startsWith('/') ? name : `/${name}`;
            return `https://${card.siteDomain}${path}`;
        }
        if (card.linkMode === 'url' && name && name !== '(Direct)' && name !== 'Direct') {
            try {
                return new URL(name.startsWith('http://') || name.startsWith('https://') ? name : `https://${name}`).toString();
            } catch {
                return null;
            }
        }
        return null;
    }

    protected externalAriaLabel(): string {
        return this.transloco.translate(this.card().linkMode === 'url' ? 'dashboard.openReferrerInNewTabAria' : 'dashboard.openPageInNewTabAria');
    }
}
