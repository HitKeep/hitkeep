import { CdkDrag, type CdkDragDrop, CdkDragHandle, CdkDragPlaceholder, CdkDragPreview, CdkDropList } from '@angular/cdk/drag-drop';
import { HttpClient } from '@angular/common/http';
import { ReportExportDialog, type FullReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportCell, type ReportFileFormat } from '@core/export/report-file';
import { type FilterRule } from '@core/analytics/filter-rules';
import { injectActiveLang } from '@core/i18n/active-lang';
import { ChangeDetectionStrategy, Component, DestroyRef, DOCUMENT, ElementRef, TemplateRef, computed, effect, inject, input, linkedSignal, output, signal, viewChild, viewChildren } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { NgTemplateOutlet } from '@angular/common';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { Subscription } from 'rxjs';
import type { FilterChipItem, FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { EmbedService } from '@services/embed.service';
import { ShareService } from '@services/share.service';
import { UserPreferencesService } from '@services/user-preferences.service';
import { MetricCardDetailsDialog } from './metric-card-details-dialog';
import type { StatsQueryRequest } from '../services/stats-query';
import type { MenuItem } from '@openng/optimus-ui/api';
import { CardModule } from '@openng/optimus-ui/card';
import { ButtonModule } from '@openng/optimus-ui/button';
import { Menu, MenuModule } from '@openng/optimus-ui/menu';
import { MessageModule } from '@openng/optimus-ui/message';
import { TooltipModule } from '@openng/optimus-ui/tooltip';
import { MetricList, MetricListItem } from './metric-list';

export type MetricCardSpan = 2 | 3 | 4 | 6;

const VALID_CARD_SPANS: readonly MetricCardSpan[] = [2, 3, 4, 6];
let nextMetricCardGroupID = 0;

function normalizeSpan(value: number | undefined, minSpan: MetricCardSpan, fallback: MetricCardSpan): MetricCardSpan {
    const candidate = VALID_CARD_SPANS.includes(value as MetricCardSpan) ? (value as MetricCardSpan) : fallback;
    return candidate < minSpan ? minSpan : candidate;
}

export interface MetricCardConfig<TFilter extends string = string> {
    id: string;
    title: string;
    icon?: string;
    body?: TemplateRef<unknown>;
    data: MetricListItem[];
    exportContext?: Record<string, ReportCell>;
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
    aiIconKind?: 'agent' | 'source' | 'family';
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
    /** Default desktop width on the 6-col Bento grid (2=1/3, 3=1/2, 4=2/3, 6=Full). Defaults to 2. */
    defaultSpan?: MetricCardSpan;
    /** Minimum desktop width allowed for this card. Defaults to 2. */
    minSpan?: MetricCardSpan;
    /** Grow naturally with content (tables, compact strips) instead of fixed metric-list height. */
    autoHeight?: boolean;
    /** Mount the custom body off-grid while data loads, omitting it from the visible grid until ready. */
    hidden?: boolean;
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
    imports: [CdkDropList, CdkDrag, CdkDragHandle, CdkDragPlaceholder, CdkDragPreview, ReportExportDialog, ButtonModule, CardModule, MenuModule, MessageModule, TooltipModule, MetricList, MetricCardDetailsDialog, TranslocoPipe, NgTemplateOutlet],
    templateUrl: './metric-card-group.html',
    styleUrl: './metric-card-group.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class MetricCardGroup {
    tabs = input.required<MetricCardGroupTab[]>();

    readonly layoutKey = input<string | null>(null);
    readonly sortable = input(true);
    readonly fullExport = input<FullReportExport>();
    readonly exportable = input(true);
    readonly checkExport = input<() => Promise<boolean>>();
    readonly exportContext = input<Record<string, ReportCell>>({});
    readonly breakdownRequest = input<StatsQueryRequest>();
    readonly filterChips = input<readonly FilterChipItem[]>([]);
    readonly scopeChips = input<readonly FilterScopeChip[]>([]);

    private readonly hasHttp = !!inject(HttpClient, { optional: true });
    private readonly userPreferences = this.hasHttp ? inject(UserPreferencesService) : null;
    private readonly shareService = this.hasHttp ? inject(ShareService) : null;
    protected readonly embedService = inject(EmbedService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly transloco = inject(TranslocoService);
    private readonly activeLang = injectActiveLang();
    private readonly document = inject(DOCUMENT);
    private readonly actionsMenu = viewChild<Menu>('actionsMenu');
    private readonly dimMenu = viewChild<Menu>('dimMenu');
    private readonly gridEl = viewChild<ElementRef<HTMLElement>>('gridEl');
    private readonly tablists = viewChildren<ElementRef<HTMLElement>>('tablist');
    private layoutSaveRequest?: Subscription;
    private resizeCleanup?: () => void;

    protected readonly idPrefix = `metric-card-group-${nextMetricCardGroupID++}`;
    protected readonly orderSaveError = signal(false);
    protected readonly exportDenied = signal(false);
    protected readonly orderAnnouncement = signal('');
    protected readonly activeMenuGroupId = signal<string | null>(null);
    protected readonly activeDimGroupId = signal<string | null>(null);
    protected readonly resizingGroupId = signal<string | null>(null);
    protected readonly overflowingGroups = signal<ReadonlySet<string>>(new Set());
    protected readonly fullExportTarget = linkedSignal({
        source: () => this.fullExport(),
        computation: (): MetricCardConfig | null => null
    });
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
    private readonly baseGroups = computed(() => this.tabs().filter((tab) => tab.cards.length > 0));
    private readonly isReadOnlySurface = computed(() => (this.shareService?.isShareMode() ?? false) || this.embedService.isEmbedMode());
    protected readonly canCustomize = computed(() => this.sortable() && !this.isReadOnlySurface() && !!this.layoutKey() && !!this.userPreferences);
    protected readonly canSort = computed(() => this.canCustomize() && this.baseGroups().filter((tab) => !tab.hidden).length > 1);
    private readonly savedOrder = computed<readonly string[] | null>(() => {
        const key = this.layoutKey();
        if (!key || this.isReadOnlySurface()) return null;
        return this.userPreferences?.preferences()?.metric_card_orders?.[key] ?? null;
    });
    private readonly customOrder = linkedSignal<readonly string[] | null, string[] | null>({
        source: () => this.savedOrder(),
        computation: (saved) => (saved?.length ? [...saved] : null)
    });
    private readonly savedSpans = computed<Readonly<Record<string, number>> | null>(() => {
        const key = this.layoutKey();
        if (!key || this.isReadOnlySurface()) return null;
        return this.userPreferences?.preferences()?.metric_card_spans?.[key] ?? null;
    });
    private readonly customSpans = linkedSignal<Readonly<Record<string, number>> | null, Record<string, number>>({
        source: () => this.savedSpans(),
        computation: (saved) => (saved ? { ...saved } : {})
    });
    protected readonly visibleGroups = computed(() => {
        const groups = this.baseGroups();
        const order = this.customOrder();
        if (!order?.length || !this.layoutKey() || this.isReadOnlySurface()) return groups;
        const byId = new Map(groups.map((g) => [g.id, g]));
        const ordered: MetricCardGroupTab[] = [];
        const seen = new Set<string>();
        for (const id of order) {
            const match = byId.get(id);
            if (match && !seen.has(id)) {
                ordered.push(match);
                seen.add(id);
            }
        }
        for (const group of groups) {
            if (!seen.has(group.id)) ordered.push(group);
        }
        return ordered;
    });
    protected readonly isCustomLayout = computed(() => {
        const base = this.baseGroups();
        const visible = this.visibleGroups();
        const orderChanged = visible.length === base.length && visible.some((group, idx) => group.id !== base[idx]?.id);
        const spanChanged = visible.some((group) => this.cardSpan(group) !== this.defaultSpan(group));
        return orderChanged || spanChanged;
    });

    protected readonly selectedValues = computed(() => {
        const values = new Map<string, string[]>();
        for (const rule of this.breakdownRequest()?.filters ?? []) {
            if ((rule.operator ?? 'eq') === 'eq') values.set(rule.type, [...(values.get(rule.type) ?? []), rule.value]);
        }
        return values;
    });

    protected readonly cardMenuItems = computed<MenuItem[]>(() => {
        this.activeLang();
        const groupId = this.activeMenuGroupId();
        if (!groupId) return [];
        const groups = this.visibleGroups();
        const index = groups.findIndex((candidate) => candidate.id === groupId);
        if (index < 0) return [];
        const group = groups[index];
        const card = this.activeCard(group);
        const items: MenuItem[] = [];

        if (card && this.canExportCard(card)) {
            if (this.fullExport()) {
                items.push({
                    label: this.transloco.translate('common.reportExport.title'),
                    icon: 'pi pi-download',
                    disabled: card.isLoading ?? false,
                    command: () => {
                        this.activeMenuGroupId.set(null);
                        this.fullExportTarget.set(card);
                    }
                });
            } else {
                items.push(
                    {
                        label: this.transloco.translate('common.actions.exportCsv'),
                        icon: 'pi pi-download',
                        disabled: card.isLoading ?? false,
                        command: () => {
                            this.activeMenuGroupId.set(null);
                            void this.exportCard(card, 'csv');
                        }
                    },
                    {
                        label: this.transloco.translate('common.actions.exportTsv'),
                        icon: 'pi pi-file',
                        disabled: card.isLoading ?? false,
                        command: () => {
                            this.activeMenuGroupId.set(null);
                            void this.exportCard(card, 'tsv');
                        }
                    }
                );
            }
        }

        if (this.canCustomize()) {
            const validSpans = this.allowedSpans(group);
            if (validSpans.length > 1) {
                if (items.length) items.push({ separator: true });
                const currentSpan = this.cardSpan(group);
                items.push({
                    label: this.transloco.translate('common.cardLayout.width'),
                    items: validSpans.map((span) => ({
                        label: this.spanLabel(span),
                        icon: span === currentSpan ? 'pi pi-check' : 'pi pi-fw',
                        command: () => {
                            this.activeMenuGroupId.set(null);
                            this.setCardSpan(group, span);
                        }
                    }))
                });
            }
        }

        if (this.canSort()) {
            const prevIdx = this.adjacentVisibleIndex(index, -1);
            const nextIdx = this.adjacentVisibleIndex(index, 1);
            if (items.length) items.push({ separator: true });
            items.push(
                {
                    label: this.transloco.translate('common.cardLayout.moveLeft'),
                    icon: 'pi pi-arrow-left',
                    disabled: prevIdx < 0,
                    command: () => {
                        this.activeMenuGroupId.set(null);
                        this.moveCard(index, prevIdx);
                    }
                },
                {
                    label: this.transloco.translate('common.cardLayout.moveRight'),
                    icon: 'pi pi-arrow-right',
                    disabled: nextIdx < 0,
                    command: () => {
                        this.activeMenuGroupId.set(null);
                        this.moveCard(index, nextIdx);
                    }
                }
            );
        }

        return items;
    });

    protected readonly dimMenuItems = computed<MenuItem[]>(() => {
        const groupId = this.activeDimGroupId();
        if (!groupId) return [];
        const group = this.visibleGroups().find((candidate) => candidate.id === groupId);
        if (!group || group.cards.length < 2) return [];
        const activeId = this.activeCardValue(group);
        return group.cards.map((card) => ({
            label: card.title,
            icon: card.id === activeId ? 'pi pi-check' : 'pi pi-fw',
            command: () => {
                this.activeDimGroupId.set(null);
                this.setActiveCard(group.id, card.id, true);
            }
        }));
    });

    constructor() {
        this.destroyRef.onDestroy(() => this.resizeCleanup?.());
        effect((onCleanup) => {
            this.visibleGroups();
            this.activeLang();
            const lists = this.tablists().map((ref) => ref.nativeElement);
            if (!lists.length) {
                this.overflowingGroups.set(new Set());
                return;
            }
            const update = () => {
                const next = new Set<string>();
                for (const el of lists) {
                    const id = el.dataset['groupId'];
                    if (id && el.scrollWidth > el.clientWidth + 2) next.add(id);
                }
                const prev = this.overflowingGroups();
                if (prev.size !== next.size || [...next].some((id) => !prev.has(id))) {
                    this.overflowingGroups.set(next);
                }
            };
            const observer = new ResizeObserver(update);
            for (const el of lists) observer.observe(el);
            queueMicrotask(update);
            onCleanup(() => observer.disconnect());
        });
    }

    protected minSpan(group: MetricCardGroupTab): MetricCardSpan {
        return normalizeSpan(group.minSpan, 2, 2);
    }

    protected defaultSpan(group: MetricCardGroupTab): MetricCardSpan {
        const min = this.minSpan(group);
        return normalizeSpan(group.defaultSpan, min, min);
    }

    protected allowedSpans(group: MetricCardGroupTab): MetricCardSpan[] {
        const min = this.minSpan(group);
        return VALID_CARD_SPANS.filter((span) => span >= min);
    }

    protected cardSpan(group: MetricCardGroupTab): MetricCardSpan {
        const min = this.minSpan(group);
        const fallback = this.defaultSpan(group);
        if (!this.layoutKey() || this.isReadOnlySurface()) return fallback;
        return normalizeSpan(this.customSpans()[group.id], min, fallback);
    }

    protected spanLabel(span: MetricCardSpan): string {
        switch (span) {
            case 2:
                return this.transloco.translate('common.cardLayout.spanThird');
            case 3:
                return this.transloco.translate('common.cardLayout.spanHalf');
            case 4:
                return this.transloco.translate('common.cardLayout.spanTwoThirds');
            case 6:
                return this.transloco.translate('common.cardLayout.spanFull');
        }
    }

    protected headerTitle(group: MetricCardGroupTab): string {
        if (group.cards.length === 1) {
            return group.cards[0]?.title || group.label;
        }
        return group.label;
    }

    protected tabId(groupId: string, cardId: string): string {
        return `${this.idPrefix}-tab-${groupId}-${cardId}`;
    }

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

    protected canExportCard(card: MetricCardConfig | null): boolean {
        return !!card && this.exportable() && !this.embedService.isEmbedMode() && !card.body && card.data.length > 0;
    }

    protected hasOverflowMenu(group: MetricCardGroupTab): boolean {
        return this.canCustomize() || this.canExportCard(this.activeCard(group));
    }

    protected hasFooter(card: MetricCardConfig | null): boolean {
        if (!card) return false;
        return (!!this.breakdownRequest() && !!card.dimension) || (!!card.actionLabel && !!card.actionId);
    }

    protected setActiveCard(groupId: string, value: string | number | undefined, scrollIntoView = false): void {
        if (value === undefined) return;
        const cardId = String(value);
        this.requestedCards.update((cards) => ({ ...cards, [groupId]: cardId }));
        if (scrollIntoView) {
            queueMicrotask(() => {
                const tab = this.document.getElementById(this.tabId(groupId, cardId));
                tab?.scrollIntoView({ block: 'nearest', inline: 'nearest' });
            });
        }
    }

    protected toggleCardMenu(event: Event, groupId: string): void {
        const menu = this.actionsMenu();
        if (!menu) return;
        if (menu.visible && this.activeMenuGroupId() === groupId) {
            menu.hide();
            this.activeMenuGroupId.set(null);
            return;
        }
        this.activeMenuGroupId.set(groupId);
        menu.show(event);
    }

    protected toggleDimMenu(event: Event, groupId: string): void {
        const menu = this.dimMenu();
        if (!menu) return;
        if (menu.visible && this.activeDimGroupId() === groupId) {
            menu.hide();
            this.activeDimGroupId.set(null);
            return;
        }
        this.activeDimGroupId.set(groupId);
        menu.show(event);
    }

    protected onActionsMenuHide(): void {
        if (!this.actionsMenu()?.visible) this.activeMenuGroupId.set(null);
    }

    protected onDimMenuHide(): void {
        if (!this.dimMenu()?.visible) this.activeDimGroupId.set(null);
    }

    protected onResizePointerDown(event: PointerEvent, group: MetricCardGroupTab): void {
        if (!this.canCustomize() || event.button !== 0) return;
        const valid = this.allowedSpans(group);
        if (valid.length < 2) return;
        event.preventDefault();
        event.stopPropagation();

        const startX = event.clientX;
        const startSpan = this.cardSpan(group);
        const gridWidth = this.gridEl()?.nativeElement.getBoundingClientRect().width || 900;
        const colWidth = Math.max(gridWidth / 6, 80);
        let dragged = false;
        let activeSpan = startSpan;

        this.resizingGroupId.set(group.id);

        const onMove = (moveEvent: PointerEvent) => {
            const deltaX = moveEvent.clientX - startX;
            if (!dragged && Math.abs(deltaX) < 8) return;
            dragged = true;
            const rawSpan = startSpan + deltaX / colWidth;
            let nearest = valid[0];
            let bestDist = Math.abs(rawSpan - nearest);
            for (const candidate of valid) {
                const dist = Math.abs(rawSpan - candidate);
                if (dist < bestDist) {
                    bestDist = dist;
                    nearest = candidate;
                }
            }
            if (nearest !== activeSpan) {
                activeSpan = nearest;
                this.previewCardSpan(group, nearest);
            }
        };

        const finish = () => {
            this.resizeCleanup?.();
            this.resizeCleanup = undefined;
            this.resizingGroupId.set(null);
            if (!dragged) {
                const next = valid[(valid.indexOf(startSpan) + 1) % valid.length];
                this.setCardSpan(group, next);
            } else if (activeSpan !== startSpan) {
                this.setCardSpan(group, activeSpan, startSpan);
            }
        };

        const win = this.document.defaultView;
        win?.addEventListener('pointermove', onMove);
        win?.addEventListener('pointerup', finish, { once: true });
        win?.addEventListener('pointercancel', finish, { once: true });
        this.resizeCleanup = () => {
            win?.removeEventListener('pointermove', onMove);
            win?.removeEventListener('pointerup', finish);
            win?.removeEventListener('pointercancel', finish);
        };
    }

    protected onResizeKeydown(event: KeyboardEvent, group: MetricCardGroupTab): void {
        if (!this.canCustomize()) return;
        const valid = this.allowedSpans(group);
        if (valid.length < 2) return;
        const current = this.cardSpan(group);
        const idx = valid.indexOf(current);
        let next: MetricCardSpan | undefined;
        switch (event.key) {
            case 'ArrowLeft':
                next = valid[Math.max(0, idx - 1)];
                break;
            case 'ArrowRight':
                next = valid[Math.min(valid.length - 1, idx + 1)];
                break;
            case 'Enter':
            case ' ':
                next = valid[(idx + 1) % valid.length];
                break;
            default:
                return;
        }
        event.preventDefault();
        if (next && next !== current) {
            this.setCardSpan(group, next);
        }
    }

    private previewCardSpan(group: MetricCardGroupTab, span: MetricCardSpan): void {
        const next = { ...this.customSpans() };
        if (span === this.defaultSpan(group)) {
            delete next[group.id];
        } else {
            next[group.id] = span;
        }
        this.customSpans.set(next);
    }

    protected setCardSpan(group: MetricCardGroupTab, span: MetricCardSpan, revertSpan?: MetricCardSpan): void {
        const key = this.layoutKey();
        if (!key || !this.userPreferences) return;
        const previous = { ...this.customSpans() };
        if (revertSpan !== undefined) {
            if (revertSpan === this.defaultSpan(group)) {
                delete previous[group.id];
            } else {
                previous[group.id] = revertSpan;
            }
        }
        const next = { ...this.customSpans() };
        if (span === this.defaultSpan(group)) {
            delete next[group.id];
        } else {
            next[group.id] = span;
        }

        this.orderSaveError.set(false);
        this.customSpans.set(next);
        this.orderAnnouncement.set(this.transloco.translate('common.cardLayout.resized', { card: this.headerTitle(group), size: this.spanLabel(span) }));

        this.layoutSaveRequest?.unsubscribe();
        this.layoutSaveRequest = this.userPreferences
            .saveMetricCardSpans(key, next)
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                error: () => {
                    this.customSpans.set(previous);
                    this.orderSaveError.set(true);
                }
            });
    }

    protected onTabKeydown(event: KeyboardEvent, group: MetricCardGroupTab, index: number): void {
        const total = group.cards.length;
        if (total < 2) return;
        let target: number;
        switch (event.key) {
            case 'ArrowLeft':
                target = (index - 1 + total) % total;
                break;
            case 'ArrowRight':
                target = (index + 1) % total;
                break;
            case 'Home':
                target = 0;
                break;
            case 'End':
                target = total - 1;
                break;
            default:
                return;
        }
        event.preventDefault();
        const nextCard = group.cards[target];
        if (!nextCard) return;
        this.setActiveCard(group.id, nextCard.id, true);
        queueMicrotask(() => {
            const tab = this.document.getElementById(this.tabId(group.id, nextCard.id));
            tab?.focus();
        });
    }

    protected async exportCard(card: MetricCardConfig, format: ReportFileFormat): Promise<void> {
        if (!this.canExportCard(card) || card.isLoading) return;
        const check = this.checkExport();
        if (check) {
            this.exportDenied.set(false);
            if (!(await check())) {
                if (!this.destroyRef.destroyed) this.exportDenied.set(true);
                return;
            }
        }
        if (this.destroyRef.destroyed) return;
        this.exportGroups(card, format);
    }

    protected exportGroups(card: MetricCardConfig, format: ReportFileFormat): void {
        if (!this.exportable() || card.isLoading || card.body || !card.data.length) return;
        const request = this.breakdownRequest();
        const fields = card.exportContext ?? this.exportContext();
        const context = request ? { from: request.from, to: request.to, ...fields } : fields;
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

    protected onCardDrop(event: CdkDragDrop<MetricCardGroupTab[]>): void {
        if (!this.canSort() || event.previousIndex === event.currentIndex) return;
        this.moveCard(event.previousIndex, event.currentIndex);
    }

    private adjacentVisibleIndex(index: number, step: -1 | 1): number {
        const groups = this.visibleGroups();
        for (let i = index + step; i >= 0 && i < groups.length; i += step) {
            if (!groups[i].hidden) return i;
        }
        return -1;
    }

    protected onHandleKeydown(event: KeyboardEvent, index: number): void {
        if (!this.canSort()) return;
        const groups = this.visibleGroups();
        let target: number;
        switch (event.key) {
            case 'ArrowLeft':
            case 'ArrowUp':
                target = this.adjacentVisibleIndex(index, -1);
                break;
            case 'ArrowRight':
            case 'ArrowDown':
                target = this.adjacentVisibleIndex(index, 1);
                break;
            case 'Home':
                target = groups.findIndex((group) => !group.hidden);
                break;
            case 'End':
                target = groups.length - 1;
                while (target >= 0 && groups[target].hidden) target--;
                break;
            default:
                return;
        }
        event.preventDefault();
        if (target < 0 || target >= groups.length || target === index) return;
        const movedId = groups[index]?.id;
        this.moveCard(index, target);
        if (movedId) {
            queueMicrotask(() => {
                const handle = this.document.querySelector<HTMLElement>(`[data-testid="metric-card-drag-handle-${movedId}"]`);
                handle?.focus();
            });
        }
    }

    protected resetCardLayout(): void {
        const key = this.layoutKey();
        if (!key || !this.userPreferences) return;
        const previousOrder = this.customOrder();
        const previousSpans = this.customSpans();
        this.orderSaveError.set(false);
        this.customOrder.set(null);
        this.customSpans.set({});
        this.orderAnnouncement.set(this.transloco.translate('common.cardLayout.resetDone'));
        this.layoutSaveRequest?.unsubscribe();
        this.layoutSaveRequest = this.userPreferences
            .saveMetricCardLayout(key, { order: [], spans: {} })
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                error: () => {
                    this.customOrder.set(previousOrder);
                    this.customSpans.set(previousSpans);
                    this.orderSaveError.set(true);
                }
            });
    }

    private moveCard(fromIndex: number, toIndex: number): void {
        const key = this.layoutKey();
        const visible = this.visibleGroups();
        if (!key || !this.userPreferences || fromIndex === toIndex || fromIndex < 0 || toIndex < 0 || fromIndex >= visible.length || toIndex >= visible.length) return;

        const nextVisible = [...visible];
        const [moved] = nextVisible.splice(fromIndex, 1);
        nextVisible.splice(toIndex, 0, moved);

        const nextIds = nextVisible.map((group) => group.id);
        // Preserve any previously saved IDs that are currently hidden (e.g. conditional cards).
        const visibleSet = new Set(nextIds);
        const hiddenTail = (this.customOrder() ?? []).filter((id) => !visibleSet.has(id));
        const mergedIds = [...nextIds, ...hiddenTail];

        const previous = this.customOrder();
        const defaultIds = this.baseGroups().map((g) => g.id);
        const matchesDefault = nextIds.length === defaultIds.length && nextIds.every((id, i) => id === defaultIds[i]) && hiddenTail.length === 0;

        this.orderSaveError.set(false);
        this.customOrder.set(matchesDefault ? null : mergedIds);
        this.orderAnnouncement.set(this.transloco.translate('common.cardLayout.moved', { card: this.headerTitle(moved), position: toIndex + 1, total: visible.length }));

        this.layoutSaveRequest?.unsubscribe();
        this.layoutSaveRequest = this.userPreferences
            .saveMetricCardOrder(key, matchesDefault ? [] : mergedIds)
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                error: () => {
                    this.customOrder.set(previous);
                    this.orderSaveError.set(true);
                }
            });
    }

    protected handleAction(tab: MetricCardGroupTab, card: MetricCardConfig): void {
        if (!card.actionId) return;
        this.actionClicked.emit({ tabId: tab.id, cardId: card.id, actionId: card.actionId });
    }
}
