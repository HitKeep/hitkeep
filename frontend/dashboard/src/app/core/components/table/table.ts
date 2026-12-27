import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, Directive, ElementRef, OnInit, TemplateRef, afterRenderEffect, computed, contentChildren, inject, input, output, signal, viewChild } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { FilterMetadata, FilterService, SortEvent, SortMeta } from '@openng/optimus-ui/api';
import { ButtonModule } from '@openng/optimus-ui/button';
import { DatePickerModule } from '@openng/optimus-ui/datepicker';
import { IconFieldModule } from '@openng/optimus-ui/iconfield';
import { InputIconModule } from '@openng/optimus-ui/inputicon';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MultiSelectModule } from '@openng/optimus-ui/multiselect';
import { SelectModule } from '@openng/optimus-ui/select';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { Table, TableLazyLoadEvent, TableModule } from '@openng/optimus-ui/table';
import { TooltipModule } from '@openng/optimus-ui/tooltip';

import { FilterChipItem, FilterChipRow, type FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { RelativeDateTime } from '@components/relative-date-time/relative-date-time';
import { TableRowActionItem, TableRowActions } from '@components/table-row-actions/table-row-actions';
import { localeForLanguage } from '@core/i18n/duration-format';
import { ReportExport, type FullReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportCell, type ReportFileFormat } from '@core/export/report-file';
import { EmbedService } from '@services/embed.service';

import { AppTableColumn, AppTableOption } from './table.types';

export type { AppTableColumn, AppTableColumnType, AppTableOption } from './table.types';

/** Custom cell rendering for one column: `<ng-template appTableCell="name" let-row>`. */
@Directive({ selector: 'ng-template[appTableCell]' })
export class AppTableCell {
    readonly field = input.required<string>({ alias: 'appTableCell' });
    readonly template = inject<TemplateRef<{ $implicit: unknown }>>(TemplateRef);
}

export type AppTableSlotName = 'toolbar' | 'actions' | 'expanded' | 'mobileRow';

/** Named table slot: toolbar actions, a custom actions cell, an expanded row, or a mobile card. */
@Directive({ selector: 'ng-template[appTableSlot]' })
export class AppTableSlot {
    readonly name = input.required<AppTableSlotName>({ alias: 'appTableSlot' });
    readonly template = inject<TemplateRef<{ $implicit: unknown; actionLabel?: string }>>(TemplateRef);
}

const STORAGE_PREFIX = 'hitkeep.table.v1.';
const MATCH_IN = 'hkIn';
const MATCH_DATE_RANGE = 'hkDateRange';
const SKELETON_ROWS = [0, 1, 2, 3, 4].map((index) => ({ __skeleton: index }));
const NUMBER_SYMBOLS: Record<string, string> = { equals: '=', notEquals: '≠', lt: '<', lte: '≤', gt: '>', gte: '≥' };

interface ViewState {
    hidden?: string[];
    groupBy?: string | null;
}

type Row = Record<string, unknown>;

@Component({
    selector: 'app-table',
    imports: [
        NgTemplateOutlet,
        FormsModule,
        TranslocoPipe,
        TableModule,
        ButtonModule,
        DatePickerModule,
        IconFieldModule,
        InputIconModule,
        InputTextModule,
        MultiSelectModule,
        SelectModule,
        SkeletonModule,
        TooltipModule,
        FilterChipRow,
        ReportExport,
        RelativeDateTime,
        TableRowActions
    ],
    templateUrl: './table.html',
    styleUrl: './table.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AppTable<T = Row> implements OnInit {
    private readonly transloco = inject(TranslocoService);
    private readonly embed = inject(EmbedService);
    private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);

    readonly value = input.required<readonly T[]>();
    readonly columns = input.required<readonly AppTableColumn<T>[]>();
    readonly stateKey = input.required<string>();
    readonly dataKey = input('id');
    readonly loading = input(false);
    readonly ariaLabelKey = input.required<string>();
    readonly ariaLabelParams = input<Record<string, string>>({});
    readonly defaultSort = input<SortMeta>();
    readonly defaultGroupBy = input<string | null>(null);
    readonly rowActions = input<(row: T) => readonly TableRowActionItem[]>();
    readonly actionsDisabled = input(false);
    readonly rowActionsLoading = input<(row: T) => boolean>(() => false);
    /** Rows are clickable and keyboard-selectable. */
    readonly selectable = input(false);
    /** Highlights every row it matches. */
    readonly rowSelected = input<(row: T) => boolean>(() => false);
    /** Keeps matching rows (such as an Other catch-all bucket) pinned at the bottom during sorting. */
    readonly pinLast = input<(row: T) => boolean>();
    readonly searchable = input(true);
    /** Row fields searched in addition to searchable columns. */
    readonly searchFields = input<readonly string[]>([]);
    readonly exportable = input(true);
    protected readonly canExport = computed(() => this.exportable() && !this.embed.isEmbedMode());
    readonly fullExport = input<FullReportExport>();
    readonly exportContext = input<Record<string, ReportCell>>({});
    readonly exportScopeKey = input<string>();
    readonly exportFilename = input<string>();
    readonly emptyTextKey = input('table.empty');
    readonly mobile = input<'scroll' | 'cards'>('scroll');
    readonly rows = input(10);
    readonly rowsPerPageOptions = input<number[]>([10, 25, 50]);
    readonly rowExpandable = input<(row: T) => boolean>(() => true);
    readonly lazy = input(false);
    readonly totalRecords = input(0);
    readonly first = input(0);
    /** External filter chips rendered alongside the table's own search and column filter pills. */
    readonly externalChips = input<readonly FilterChipItem[]>([]);
    /** Read-only report scope chips rendered beside active filter pills. */
    readonly externalScopeChips = input<readonly FilterScopeChip[]>([]);

    readonly lazyLoad = output<TableLazyLoadEvent>();
    readonly rowExpansionChange = output<{ row: T; expanded: boolean }>();
    readonly rowSelect = output<T>();
    readonly clearExternalFilters = output<void>();

    protected readonly tableRef = viewChild<Table>('table');
    private readonly cellTemplates = contentChildren(AppTableCell);
    private readonly slots = contentChildren(AppTableSlot);

    protected readonly toolbarTemplate = computed(() => this.slot('toolbar'));
    protected readonly actionsTemplate = computed(() => this.slot('actions'));
    protected readonly expandedTemplate = computed(() => this.slot('expanded'));
    protected readonly mobileRowTemplate = computed(() => this.slot('mobileRow'));
    protected readonly cells = computed(() => new Map(this.cellTemplates().map((cell) => [cell.field(), cell.template])));

    protected readonly search = signal('');
    protected readonly groupBy = signal<string | null>(null);
    private readonly hidden = signal<ReadonlySet<string>>(new Set());
    private readonly collapsedGroups = signal<ReadonlySet<string>>(new Set());
    private readonly filterTick = signal(0);
    private readonly translation = toSignal(this.transloco.selectTranslation());
    protected readonly tableLabel = computed(() => {
        this.translation();
        return this.transloco.translate<string>(this.ariaLabelKey(), this.ariaLabelParams());
    });

    protected rowActionLabel(row: T, index: number): string {
        const primary = this.columns()[0];
        const name = primary && this.resolve(row, primary.field);
        const label = typeof name === 'string' && name.trim() ? name : this.transloco.translate('table.rowNumber', { number: index + 1 });
        return this.transloco.translate('table.rowActions', { row: label, table: this.tableLabel() });
    }

    private focusedAction?: { button: HTMLButtonElement; index: number; selector: string };

    protected rememberAction(event: FocusEvent): void {
        const target = event.target;
        if (!(target instanceof HTMLButtonElement) || !target.closest('app-table-row-actions')) {
            this.focusedAction = undefined;
            return;
        }
        const selector = target.closest('.app-table__card') ? '.app-table__card app-table-row-actions button' : '.app-table__actions app-table-row-actions button';
        const buttons = this.host.nativeElement.querySelectorAll<HTMLButtonElement>(selector);
        this.focusedAction = { button: target, index: Array.from(buttons).indexOf(target), selector };
    }

    // Deleting the active row leaves focus on the document. Preserve the
    // rendered sort/filter order and never pull focus out of another control.
    private readonly restoreDeletedAction = afterRenderEffect((onCleanup) => {
        this.value();
        if (this.loading()) return;
        const action = this.focusedAction;
        if (!action || action.button.isConnected) return;
        const host = this.host.nativeElement;
        const doc = host.ownerDocument;
        const restore = () => {
            if (this.focusedAction !== action) return;
            this.focusedAction = undefined;
            if (doc.activeElement !== doc.body) return;
            const buttons = Array.from(host.querySelectorAll<HTMLButtonElement>(action.selector));
            const next =
                buttons.slice(action.index).find((button) => !button.disabled) ??
                buttons
                    .slice(0, action.index)
                    .reverse()
                    .find((button) => !button.disabled) ??
                host.querySelector<HTMLElement>('.app-table__search input, [data-testid="table-reset"] button');
            next?.focus();
        };

        // A fast delete can finish while the confirmation still owns focus.
        // Wait for its actual removal, including when the whole mask is removed.
        const dialog = doc.activeElement?.closest('[role="alertdialog"]');
        if (!dialog) return restore();
        const observer = new MutationObserver(() => {
            if (dialog.isConnected) return;
            observer.disconnect();
            restore();
        });
        observer.observe(doc.body, { childList: true, subtree: true });
        onCleanup(() => observer.disconnect());
    });

    /** Placeholder rows render as skeletons until the first load completes. */
    protected readonly skeleton = computed(() => this.loading() && this.value().length === 0);
    protected readonly tableValue = computed(() => {
        if (this.skeleton()) return SKELETON_ROWS as unknown as T[];
        const groupBy = this.groupColumn();
        if (!this.lazy() || !groupBy) return [...this.value()];
        // Server-paged tables group within the current page and keep the server's order of groups.
        const groups = new Map<string, T[]>();
        for (const row of this.value()) {
            const key = this.groupKey(row, groupBy);
            groups.set(key, [...(groups.get(key) ?? []), row]);
        }
        return [...groups.values()].flat();
    });
    /** Keeps rendered rows (and open row menus) alive when callers rebuild row objects. */
    protected readonly trackRow = (_index: number, row: T) => this.resolve(row, this.dataKey()) ?? row;
    protected readonly storageKey = computed(() => STORAGE_PREFIX + this.stateKey());
    protected readonly groupCounts = computed(() => {
        this.filterTick();
        const column = this.groupColumn();
        const counts = new Map<string, number>();
        if (!column) return counts;
        const table = this.tableRef();
        for (const row of (table?.filteredValue ?? this.tableValue()) as T[]) {
            const key = this.groupKey(row, column);
            counts.set(key, (counts.get(key) ?? 0) + 1);
        }
        return counts;
    });
    /** Sums of `total` columns over the current filtered view; server-paged tables only see one page, so they get none. */
    protected readonly totals = computed(() => {
        this.filterTick();
        const columns = this.columns().filter((column) => column.total);
        if (columns.length === 0 || this.lazy() || this.skeleton() || this.value().length === 0) return null;
        const rows = (this.tableRef()?.filteredValue ?? this.tableValue()) as T[];
        return Object.fromEntries(columns.map((column) => [column.field, rows.reduce((sum, row) => sum + (Number(this.resolve(row, column.field)) || 0), 0)]));
    });
    protected readonly visibleColumns = computed(() => this.columns().filter((column) => !this.hidden().has(column.field)));
    protected readonly hasActions = computed(() => Boolean(this.rowActions() || this.actionsTemplate()));
    protected readonly colspan = computed(() => this.visibleColumns().length + (this.hasActions() ? 1 : 0) + (this.expandedTemplate() ? 1 : 0));
    protected readonly skeletonCells = computed(() => Array.from({ length: this.colspan() }, (_, index) => index));
    protected readonly globalFilterFields = computed(() => [
        ...this.columns()
            .filter((column) => column.searchable ?? (column.type ?? 'text') === 'text')
            .map((column) => column.field),
        ...this.searchFields()
    ]);
    protected readonly groupColumn = computed(() => this.columns().find((column) => column.field === this.groupBy()) ?? null);
    protected readonly groupOptions = computed(() => {
        this.translation();
        return this.columns()
            .filter((column) => column.groupable)
            .map((column) => ({ label: this.headerLabel(column), value: column.field }));
    });
    protected readonly toggleOptions = computed(() => {
        this.translation();
        return this.columns()
            .filter((column) => this.isHideable(column))
            .map((column) => ({ label: this.headerLabel(column), value: column.field }));
    });
    protected readonly shownToggleFields = computed(() =>
        this.toggleOptions()
            .map((option) => option.value)
            .filter((field) => !this.hidden().has(field))
    );
    protected readonly initialSort = computed(() => [this.defaultSort() ?? { field: this.columns().find((column) => column.sortable !== false)?.field ?? this.dataKey(), order: 1 }]);
    protected readonly pageReport = computed(() => {
        this.translation();
        return this.transloco.translate('table.pageReport');
    });
    protected readonly chips = computed<FilterChipItem[]>(() => {
        this.filterTick();
        this.translation();
        const filters = this.tableRef()?.filters;
        if (!filters) return [];
        const chips: FilterChipItem[] = [];
        const global = filters['global'] as FilterMetadata | undefined;
        if (global?.value) {
            chips.push({ key: 'global', label: this.transloco.translate('table.searchChip', { value: global.value }), remove: () => this.clearSearch() });
        }
        for (const column of this.columns()) {
            const values = this.constraints(column.field).filter((constraint) => !this.isBlank(constraint.value));
            if (values.length === 0) {
                continue;
            }
            chips.push({
                key: column.field,
                label: `${this.headerLabel(column)}: ${values.map((constraint) => this.describe(column, constraint)).join(', ')}`,
                remove: () => this.clearColumnFilter(column.field)
            });
        }
        return chips;
    });
    protected readonly allChips = computed<FilterChipItem[]>(() => [...this.externalChips(), ...this.chips()]);
    protected readonly showChipRow = computed(() => this.allChips().length > 0 || this.externalScopeChips().length > 0);

    constructor() {
        const filters = inject(FilterService);
        filters.register(MATCH_IN, (value: unknown, filter: unknown[] | null) => {
            if (!filter?.length) return true;
            return Array.isArray(value) ? value.some((item) => filter.includes(item)) : filter.includes(value);
        });
        filters.register(MATCH_DATE_RANGE, (value: unknown, filter: (Date | null)[] | null) => {
            const [from, to] = filter ?? [];
            if (!from) return true;
            if (value == null || value === '') return false;
            const time = new Date(value as string).getTime();
            const end = new Date(to ?? from);
            end.setHours(23, 59, 59, 999);
            return time >= new Date(from).setHours(0, 0, 0, 0) && time <= end.getTime();
        });
    }

    ngOnInit(): void {
        const view = this.readView();
        this.hidden.set(
            new Set(
                view?.hidden ??
                    this.columns()
                        .filter((column) => column.hidden)
                        .map((column) => column.field)
            )
        );
        this.groupBy.set(view && 'groupBy' in view ? (view.groupBy ?? null) : this.defaultGroupBy());
    }

    protected table(): Table {
        return this.tableRef()!;
    }

    protected onFilter(): void {
        this.search.set(String((this.table().filters['global'] as FilterMetadata | undefined)?.value ?? ''));
        this.filterTick.update((tick) => tick + 1);
    }

    protected applySearch(value: string): void {
        this.search.set(value);
        this.table().filterGlobal(value, 'contains');
    }

    protected clearSearch(): void {
        this.search.set('');
        this.table().filters['global'] = { value: null, matchMode: 'contains' };
        this.table()._filter();
    }

    protected clearFilters(): void {
        this.search.set('');
        this.table().clearFilterValues();
        this.table()._filter();
    }

    protected clearAllFilters(): void {
        if (this.chips().length > 0) {
            this.clearFilters();
        }
        if (this.externalChips().length > 0) {
            this.clearExternalFilters.emit();
        }
    }

    protected setGroupBy(field: string | null): void {
        this.groupBy.set(field);
        this.collapsedGroups.set(new Set());
        this.writeView();
        const table = this.table();
        if (!this.lazy()) {
            table.multiSortMeta = table.multiSortMeta?.length ? [...table.multiSortMeta] : this.initialSort();
        }
    }

    protected setShownColumns(fields: string[]): void {
        const shown = new Set(fields);
        this.hidden.set(
            new Set(
                this.toggleOptions()
                    .map((option) => option.value)
                    .filter((field) => !shown.has(field))
            )
        );
        this.writeView();
    }

    protected resetView(): void {
        const table = this.table();
        this.removeView();
        this.hidden.set(
            new Set(
                this.columns()
                    .filter((column) => column.hidden)
                    .map((column) => column.field)
            )
        );
        this.groupBy.set(this.defaultGroupBy());
        this.collapsedGroups.set(new Set());
        this.search.set('');
        table.clearFilterValues();
        table.first = 0;
        table.multiSortMeta = this.initialSort();
        table._filter();
        table.clearState();
    }

    /** Sorts by the group column first, then the active sort. */
    protected sortRows(event: SortEvent): void {
        const group = this.groupColumn();
        const pin = this.pinLast();
        const meta = event.multiSortMeta ?? [];
        event.data?.sort((a: T, b: T) => {
            if (pin) {
                const pinned = Number(pin(a)) - Number(pin(b));
                if (pinned !== 0) return pinned;
            }
            if (group) {
                const order = meta.find((entry) => entry.field === group.field)?.order ?? (group.type === 'date' ? -1 : 1);
                const result = group.type === 'date' ? this.compare(this.resolve(a, group.field), this.resolve(b, group.field)) : this.compare(this.groupKey(a, group), this.groupKey(b, group));
                if (result !== 0) return result * order;
            }
            for (const entry of meta) {
                const result = this.compare(this.resolve(a, entry.field), this.resolve(b, entry.field));
                if (result !== 0) return result * entry.order;
            }
            return 0;
        });
    }

    protected exportCsv(format: ReportFileFormat = 'csv'): void {
        if (!this.canExport() || this.loading()) return;
        const table = this.table();
        const rows = ((this.lazy() ? this.tableValue() : (table.filteredValue ?? table.value)) ?? []) as T[];
        const columns = this.visibleColumns();
        const context = this.exportContext();
        const lines = [[...Object.keys(context), ...columns.map((column) => this.headerLabel(column))], ...rows.map((row) => [...Object.values(context), ...columns.map((column) => this.exportValue(row, column))])];
        downloadReport(this.exportFilename() ?? this.stateKey(), format, lines);
    }

    protected groupStart(rowIndex: number): string | null {
        const column = this.groupColumn();
        if (!column || this.skeleton()) return null;
        const table = this.table();
        const rows = (table.filteredValue ?? table.value ?? []) as T[];
        const index = this.lazy() ? rowIndex - table.first! : rowIndex;
        const key = this.groupKey(rows[index], column);
        const pageStart = this.lazy() ? index === 0 : index === table.first;
        return pageStart || this.groupKey(rows[index - 1], column) !== key ? key : null;
    }

    protected isGroupCollapsed(row: T): boolean {
        const column = this.groupColumn();
        return Boolean(column) && this.collapsedGroups().has(this.groupKey(row, column!));
    }

    protected isKeyCollapsed(key: string): boolean {
        return this.collapsedGroups().has(key);
    }

    protected toggleGroup(key: string): void {
        const next = new Set(this.collapsedGroups());
        if (!next.delete(key)) next.add(key);
        this.collapsedGroups.set(next);
    }

    protected groupLabel(key: string): string {
        const column = this.groupColumn();
        if (!column || key === '') return this.transloco.translate('table.noValue');
        if (column.type === 'date') return this.formatDate(new Date(`${key}T00:00:00`), 'full');
        return this.label(column, column.type === 'boolean' ? key === 'true' : key);
    }

    protected isSelected(row: T): boolean {
        return this.rowSelected()(row);
    }

    protected selectRow(row: T, event?: Event): void {
        if (!this.selectable() || (event && event.target !== event.currentTarget)) return;
        event?.preventDefault();
        this.rowSelect.emit(row);
    }

    protected resolve(row: T | undefined, field: string): unknown {
        return field.split('.').reduce<unknown>((value, key) => (value == null ? value : (value as Row)[key]), row);
    }

    protected headerLabel(column: AppTableColumn<T>): string {
        this.translation();
        return column.header ?? this.transloco.translate(column.headerKey ?? column.field);
    }

    protected label(column: AppTableColumn<T>, value: unknown): string {
        if (column.type === 'boolean') return this.transloco.translate(value ? 'common.yes' : 'common.no');
        const option = column.options?.find((candidate) => candidate.value === value || String(candidate.value) === String(value));
        if (option) return this.optionLabel(option);
        return column.labelKeyPrefix && value != null && value !== '' ? this.transloco.translate(column.labelKeyPrefix + String(value)) : String(value ?? '');
    }

    protected enumOptions(column: AppTableColumn<T>) {
        this.translation();
        if (column.options) return column.options.map((option) => ({ label: this.optionLabel(option), value: option.value }));
        const values = new Set(this.value().flatMap((row) => this.resolve(row, column.field) ?? []));
        return [...values]
            .filter((value) => value !== '')
            .sort((a, b) => this.compare(a, b))
            .map((value) => ({ label: this.label(column, value), value }));
    }

    private optionLabel(option: AppTableOption): string {
        return option.label ?? this.transloco.translate(option.labelKey ?? String(option.value));
    }

    protected formatNumber(value: unknown): string {
        return typeof value === 'number' ? new Intl.NumberFormat(this.locale()).format(value) : String(value ?? '');
    }

    private formatDate(date: Date, dateStyle: 'full' | 'medium'): string {
        return new Intl.DateTimeFormat(this.locale(), { dateStyle }).format(date);
    }

    private locale(): string {
        return localeForLanguage(this.transloco.getActiveLang());
    }

    private slot(name: AppTableSlotName): AppTableSlot['template'] | null {
        return this.slots().find((slot) => slot.name() === name)?.template ?? null;
    }

    private isHideable(column: AppTableColumn<T>): boolean {
        return !column.frozen;
    }

    private groupKey(row: T | undefined, column: AppTableColumn<T>): string {
        const value = this.resolve(row, column.field);
        if (value == null || value === '') return '';
        if (column.type === 'date') {
            const date = new Date(value as string);
            return Number.isNaN(date.getTime()) ? '' : `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`;
        }
        return Array.isArray(value) ? value.join(', ') : String(value);
    }

    private compare(a: unknown, b: unknown): number {
        if (a == null || a === '') return b == null || b === '' ? 0 : -1;
        if (b == null || b === '') return 1;
        if (typeof a === 'number' && typeof b === 'number') return a - b;
        if (typeof a === 'boolean' && typeof b === 'boolean') return Number(a) - Number(b);
        return String(a).localeCompare(String(b), this.transloco.getActiveLang(), { numeric: true, sensitivity: 'base' });
    }

    private constraints(field: string): FilterMetadata[] {
        const meta = this.table().filters[field];
        return Array.isArray(meta) ? meta : meta ? [meta] : [];
    }

    private clearColumnFilter(field: string): void {
        const table = this.table();
        const [first] = this.constraints(field);
        table.filters[field] = [{ ...first, value: null }];
        table._filter();
    }

    private describe(column: AppTableColumn<T>, constraint: FilterMetadata): string {
        const value = constraint.value;
        switch (column.type) {
            case 'enum':
                return (Array.isArray(value) ? value : [value]).map((item) => this.label(column, item)).join(' / ');
            case 'boolean':
                return this.label(column, value);
            case 'date':
                return (Array.isArray(value) ? value : [value])
                    .filter(Boolean)
                    .map((date: Date) => this.formatDate(new Date(date), 'medium'))
                    .join(' – ');
            case 'number':
                return `${NUMBER_SYMBOLS[constraint.matchMode ?? 'equals'] ?? ''} ${this.formatNumber(value)}`.trim();
            default:
                return constraint.matchMode === 'equals' ? `= ${value}` : `"${value}"`;
        }
    }

    private exportValue(row: T, column: AppTableColumn<T>): ReportCell {
        if (column.exportValue) return column.exportValue(row);
        const value = this.resolve(row, column.field);
        if (value == null) return '';
        if (typeof value === 'number' && column.type === 'number') return value;
        const format = (item: unknown) => (column.type === 'enum' || column.type === 'boolean' ? this.label(column, item) : String(item ?? ''));
        return Array.isArray(value) ? value.map(format).join('; ') : format(value);
    }

    private isBlank(value: unknown): boolean {
        return value == null || value === '' || (Array.isArray(value) && value.every((item) => item == null));
    }

    private readView(): ViewState | null {
        try {
            const raw = localStorage.getItem(`${this.storageKey()}.view`);
            return raw ? (JSON.parse(raw) as ViewState) : null;
        } catch {
            return null;
        }
    }

    private writeView(): void {
        try {
            localStorage.setItem(`${this.storageKey()}.view`, JSON.stringify({ hidden: [...this.hidden()], groupBy: this.groupBy() } satisfies ViewState));
        } catch {
            // View state is a convenience; the table works without storage.
        }
    }

    private removeView(): void {
        try {
            localStorage.removeItem(`${this.storageKey()}.view`);
        } catch {
            // See writeView.
        }
    }
}

function pad(value: number): string {
    return String(value).padStart(2, '0');
}

export { csvCell } from '@core/export/report-file';
