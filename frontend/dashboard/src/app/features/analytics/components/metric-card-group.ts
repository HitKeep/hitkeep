import { ReportExport, type FullReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportCell, type ReportFileFormat } from '@core/export/report-file';
import { type FilterRule } from '@core/analytics/filter-rules';
import { ChangeDetectionStrategy, Component, TemplateRef, computed, input, linkedSignal, output, signal } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { TranslocoPipe } from '@jsverse/transloco';
import type { FilterChipItem, FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { MetricCardDetailsDialog } from './metric-card-details-dialog';
import type { StatsQueryRequest } from '../services/stats-query';
import { CardModule } from '@openng/optimus-ui/card';
import { ButtonModule } from '@openng/optimus-ui/button';
import { TabsModule } from '@openng/optimus-ui/tabs';
import { MetricList, MetricListItem } from './metric-list';

export interface MetricCardConfig<TFilter extends string = string> {
    id: string;
    title: string;
    icon?: string;
    body?: TemplateRef<unknown>;
    data: MetricListItem[];
    isLoading?: boolean;
    linkMode?: 'none' | 'path' | 'url' | 'details';
    siteDomain?: string | null;
    isRowClickable?: boolean;
    activeValue?: string | null;
    showBrowserIcons?: boolean;
    showCountryFlags?: boolean;
    showCountryNames?: boolean;
    showLanguageFlags?: boolean;
    showLanguageNames?: boolean;
    showAICategoryNames?: boolean;
    aiIconKind?: 'agent' | 'source';
    /** Annotates AI activity rows with their tracked/log provenance split. */
    showProvenance?: boolean;
    /** Share-of-total column; off for rows that are not parts of one whole. */
    showShare?: boolean;
    shareTotal?: number;
    filterType?: TFilter;
    dimension?: string;
    breakdownTotal?: number;
    dimensionFilters?: FilterRule<string>[];
    actionId?: string;
    actionLabel?: string;
    actionAriaLabel?: string;
    actionIcon?: string;
}

export interface MetricCardGroupTab<TFilter extends string = string> {
    id: string;
    label: string;
    icon?: string;
    cards: MetricCardConfig<TFilter>[];
}

export interface MetricCardGroupRowClick<TFilter extends string = string> {
    tabId: string;
    cardId: string;
    filterType: TFilter;
    metric: MetricListItem;
}

export interface MetricCardGroupAction {
    tabId: string;
    cardId: string;
    actionId: string;
}

@Component({
    selector: 'app-metric-card-group',
    imports: [ReportExport, ButtonModule, CardModule, TabsModule, MetricList, MetricCardDetailsDialog, TranslocoPipe, NgTemplateOutlet],
    templateUrl: './metric-card-group.html',
    styleUrl: './metric-card-group.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class MetricCardGroup {
    tabs = input.required<MetricCardGroupTab[]>();

    readonly fullExport = input<FullReportExport>();
    readonly exportable = input(true);
    readonly checkExport = input<() => Promise<boolean>>();
    readonly exportContext = input<Record<string, ReportCell>>({});
    readonly breakdownRequest = input<StatsQueryRequest>();
    readonly filterChips = input<readonly FilterChipItem[]>([]);
    readonly scopeChips = input<readonly FilterScopeChip[]>([]);
    protected readonly expanded = linkedSignal({
        source: () => this.breakdownRequest()?.siteId,
        computation: (): { groupId: string; cardId: string } | null => null
    });
    protected readonly expandedDetails = computed(() => {
        const ref = this.expanded();
        const request = this.breakdownRequest();
        if (!ref || !request) return null;
        const group = this.visibleGroups().find((candidate) => candidate.id === ref.groupId);
        const card = group?.cards.find((candidate) => candidate.id === ref.cardId);
        return group && card ? { group, card, request } : null;
    });

    rowClicked = output<MetricCardGroupRowClick>();
    actionClicked = output<MetricCardGroupAction>();
    clearFilters = output<void>();

    protected readonly requestedCards = signal<Record<string, string>>({});
    protected readonly visibleGroups = computed(() => this.tabs().filter((tab) => tab.cards.length > 0));

    protected readonly selectedValues = computed(() => {
        const values = new Map<string, string[]>();
        for (const rule of this.breakdownRequest()?.filters ?? []) {
            if ((rule.operator ?? 'eq') === 'eq') values.set(rule.type, [...(values.get(rule.type) ?? []), rule.value]);
        }
        return values;
    });

    protected activeCardValue(group: MetricCardGroupTab): string {
        const requested = this.requestedCards()[group.id];
        if (requested && group.cards.some((card) => card.id === requested)) {
            return requested;
        }
        return group.cards[0]?.id ?? '';
    }

    protected activeCard(group: MetricCardGroupTab): MetricCardConfig | null {
        return group.cards.find((card) => card.id === this.activeCardValue(group)) ?? group.cards[0] ?? null;
    }

    protected setActiveCard(groupId: string, value: string | number | undefined): void {
        if (value === undefined) return;
        this.requestedCards.update((cards) => ({ ...cards, [groupId]: String(value) }));
    }

    protected exportGroups(card: MetricCardConfig, format: ReportFileFormat): void {
        if (!this.exportable() || card.isLoading || card.body || !card.data.length) return;
        const request = this.breakdownRequest();
        const context = request ? { from: request.from, to: request.to, ...this.exportContext() } : this.exportContext();
        const total = card.shareTotal ?? card.data.reduce((sum, item) => sum + item.value, 0);
        const shares = card.showShare !== false;
        downloadReport(card.id, format, [
            [...Object.keys(context), card.title, 'value', ...(shares ? ['share_percent'] : []), ...(card.showProvenance ? ['tracked_hits', 'fetch_count'] : [])],
            ...card.data.map((row) => [
                ...Object.values(context),
                row.name,
                row.value,
                ...(shares ? [row.shareLabel ?? (total ? (100 * row.value) / total : null)] : []),
                ...(card.showProvenance ? ['tracked_hits' in row && typeof row.tracked_hits === 'number' ? row.tracked_hits : null, 'fetch_count' in row && typeof row.fetch_count === 'number' ? row.fetch_count : null] : [])
            ])
        ]);
    }

    protected handleRowClick(tab: MetricCardGroupTab, card: MetricCardConfig, metric: MetricListItem): void {
        if (!card.filterType) return;
        this.rowClicked.emit({
            tabId: tab.id,
            cardId: card.id,
            filterType: card.filterType,
            metric
        });
    }

    protected handleAction(tab: MetricCardGroupTab, card: MetricCardConfig): void {
        if (!card.actionId) return;
        this.actionClicked.emit({ tabId: tab.id, cardId: card.id, actionId: card.actionId });
    }
}
