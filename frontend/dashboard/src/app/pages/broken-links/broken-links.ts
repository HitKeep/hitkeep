import { httpResource } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, inject, linkedSignal, signal } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { DrawerModule } from '@openng/optimus-ui/drawer';
import { TagModule } from '@openng/optimus-ui/tag';
import { SelectModule } from '@openng/optimus-ui/select';
import { TableLazyLoadEvent } from '@openng/optimus-ui/table';
import { CopyControl } from '@components/copy-control/copy-control';
import { EmptyState } from '@components/molecules/empty-state';
import { NoSiteSelected } from '@components/no-site-selected/no-site-selected';
import { reportWindowBounds } from '@components/range-toolbar/range-options';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { SetupCallout } from '@components/setup-callout/setup-callout';
import { AppTable, AppTableCell, AppTableColumn } from '@components/table/table';
import { kpiDeltaClass } from '@features/analytics/components/kpi-comparison-metric';
import { resolveComparison } from '@core/analytics/comparison-period';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { SiteService } from '@features/sites/services/site.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { SetupStateService } from '@services/setup-state.service';

type StatusClass = 'all' | '4xx' | '5xx';
type SourceKind = 'internal' | 'external' | 'unknown';
interface BrokenLink {
    status_code: number;
    path: string;
    hits: number;
    visitors: number;
    delta: number | null;
    percent: number | null;
    first_seen: string;
    last_seen: string;
    sources: { kind: SourceKind; page: string; hits: number; class_hits: number }[];
}
interface Report {
    items: BrokenLink[];
    total: number;
}

@Component({
    selector: 'app-broken-links',
    imports: [AppTable, AppTableCell, ButtonModule, CopyControl, DrawerModule, EmptyState, FormsModule, NoSiteSelected, ReportRangeToolbar, SelectModule, SetupCallout, TagModule, TranslocoPipe],
    templateUrl: './broken-links.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class BrokenLinksPage {
    protected readonly site = inject(SiteService).activeSite;
    private readonly range = injectReportRange();
    private readonly setup = inject(SetupStateService);
    private readonly transloco = inject(TranslocoService);
    private readonly language = injectActiveLang();
    protected readonly kind = signal<SourceKind | null>(null);
    protected readonly statusClass = signal<StatusClass>('all');
    protected readonly statusOptions = computed(() => {
        this.language();
        return [
            { value: 'all', label: this.transloco.translate('brokenLinks.allStatuses') },
            { value: '4xx', label: '4xx' },
            { value: '5xx', label: '5xx' }
        ];
    });
    protected readonly filtered = computed(() => !!this.kind() || this.statusClass() !== 'all');
    protected clearFilters(): void {
        this.kind.set(null);
        this.statusClass.set('all');
    }
    private readonly kinds: SourceKind[] = ['internal', 'external', 'unknown'];
    protected readonly sourceOptions = computed(() => {
        this.language();
        return this.kinds.map((value) => ({ value, label: this.transloco.translate('brokenLinks.sources.' + value) }));
    });
    protected readonly chips = computed(() => [
        ...this.sourceOptions()
            .filter((option) => option.value === this.kind())
            .map((option) => ({ key: option.value, label: option.label, remove: () => this.kind.set(null) })),
        ...this.statusOptions()
            .filter((option) => option.value !== 'all' && option.value === this.statusClass())
            .map((option) => ({ key: option.value, label: option.label, remove: () => this.statusClass.set('all') }))
    ]);
    private readonly scope = computed(() => ({ site: this.site(), window: this.range.window(), comparison: this.range.comparison(), kind: this.kind(), statusClass: this.statusClass() }));
    private readonly refreshVersion = signal(0);
    private readonly request = computed(() => {
        this.refreshVersion();
        const { site, window, comparison, kind, statusClass } = this.scope();
        if (!site || !window) return undefined;
        const period = reportWindowBounds(window);
        const previous = resolveComparison(period, comparison, this.range.selectedRange().value);
        const params: Record<string, string> = { ...period, compare_from: previous.from, compare_to: previous.to };
        if (kind) params['source_kind'] = kind;
        if (statusClass !== 'all') params['status_class'] = statusClass;
        return { url: `/api/sites/${site.id}/broken-links`, params };
    });
    protected readonly offset = linkedSignal({ source: this.scope, computation: () => 0 });
    protected readonly size = signal(10);
    protected readonly target = linkedSignal({ source: this.scope, computation: (): BrokenLink | null => null });
    protected readonly report = httpResource<Report>(() => {
        const request = this.request();
        return request && { ...request, params: { ...request.params, limit: this.size(), offset: this.offset() } };
    });
    protected readonly rows = computed(() => (this.report.hasValue() ? this.report.value().items.map((row) => ({ ...row, key: row.status_code + ':' + row.path })) : []));
    protected readonly detail = httpResource<Report>(() => {
        const request = this.request();
        const target = this.target();
        return request && target ? { ...request, params: { ...request.params, path: target.path, status_code: target.status_code } } : undefined;
    });
    protected readonly empty = computed(() => this.report.hasValue() && this.report.value().total === 0);
    protected readonly setupState = rxResource({
        params: () => (this.empty() && !this.filtered() ? this.site()?.id : undefined),
        stream: ({ params }) => this.setup.fetch(params)
    });
    protected readonly columns = (
        [
            { field: 'path', headerKey: 'brokenLinks.columns.path', frozen: true },
            { field: 'status_code', headerKey: 'brokenLinks.columns.status' },
            { field: 'hits', headerKey: 'brokenLinks.columns.hits', type: 'number' },
            { field: 'visitors', headerKey: 'brokenLinks.columns.visitors', type: 'number' },
            { field: 'sources', headerKey: 'brokenLinks.sources.title', exportValue: (row) => row.sources.map((source) => [source.kind, source.page, source.hits].join(' · ')).join('\n') },
            { field: 'delta', headerKey: 'brokenLinks.columns.change', type: 'number' },
            { field: 'last_seen', headerKey: 'brokenLinks.columns.lastSeen' }
        ] satisfies AppTableColumn<BrokenLink>[]
    ).map((column) => ({ ...column, sortable: false, filterable: false }));
    protected readonly date = computed(() => new Intl.DateTimeFormat(localeForLanguage(this.language()), { dateStyle: 'medium', timeZone: 'UTC' }));
    protected readonly number = computed(() => new Intl.NumberFormat(localeForLanguage(this.language()), { maximumFractionDigits: 1 }));
    protected readonly percent = computed(() => new Intl.NumberFormat(localeForLanguage(this.language()), { style: 'percent', maximumFractionDigits: 1 }));
    protected readonly deltaClass = kpiDeltaClass;
    protected severity(kind: SourceKind) {
        return kind === 'internal' ? 'success' : kind === 'external' ? 'info' : 'secondary';
    }
    protected formatDay(day: string): string {
        return this.date().format(new Date(day + 'T00:00:00Z'));
    }
    protected readonly selected = (row: BrokenLink) => row.path === this.target()?.path && row.status_code === this.target()?.status_code;
    protected page(event: TableLazyLoadEvent): void {
        this.offset.set(event.first ?? 0);
        this.size.set(event.rows ?? 10);
    }
    protected refresh(): void {
        this.refreshVersion.update((version) => version + 1);
    }
}
