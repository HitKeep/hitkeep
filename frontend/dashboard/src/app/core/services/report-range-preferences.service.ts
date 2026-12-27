import { computed, DestroyRef, inject, linkedSignal, signal, Service } from '@angular/core';
import { DEFAULT_RANGE_OPTIONS, type DateRange, type ReportWindow, reportWindowBounds, findLinkedPreset, RangeOption, RangeValue, resolveDateRange, selectDefaultRange } from '@components/range-toolbar/range-options';
import type { RangeSelectEvent } from '@components/range-toolbar/range-toolbar';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { ActivatedRoute, NavigationStart, Router } from '@angular/router';
import { distinctUntilChanged, map } from 'rxjs';
import { ReportSubjectService } from '@services/report-subject.service';
import { PreferenceStorage } from '@services/preference-storage';

import type { ComparisonSelection } from '@core/analytics/comparison-period';

interface StoredReportRange {
    customRange?: string[];
    value?: RangeValue;
}

export interface ReportRangeSelection {
    customRangeDates: Date[] | null;
    range: RangeOption;
}

const REPORT_RANGE_STORAGE_KEY = 'hitkeep.reportRange';

@Service()
export class ReportRangePreferencesService {
    private readonly storage = inject(PreferenceStorage);
    private readonly defaultRange = selectDefaultRange(DEFAULT_RANGE_OPTIONS);
    private readonly selectedRangeState = signal<RangeOption>(this.defaultRange);
    private readonly customRangeDatesState = signal<Date[] | null>(null);
    private preference: ReportRangeSelection | null = null;
    private route: ActivatedRoute | null = null;
    private router: Router | null = null;
    private readonly subject = inject(ReportSubjectService);
    readonly preZoom = linkedSignal<string, ReportRangeSelection | null>({ source: this.subject.subject, computation: () => null });
    readonly toolbar = signal<{ timeRanges: () => RangeOption[]; selectRange: (event: RangeSelectEvent) => void } | null>(null);

    readonly comparison = signal<ComparisonSelection>({ mode: 'previous', customCompareDates: null });
    readonly selectedRange = this.selectedRangeState.asReadonly();
    readonly customRangeDates = this.customRangeDatesState.asReadonly();
    readonly window = computed<ReportWindow | null>(() => {
        const range = this.selectedRange();
        switch (range.value) {
            case 'yesterday':
            case 'lastWeek':
            case 'lastMonth':
            case 'custom':
                return resolveDateRange(range, this.customRangeDates());
            default:
                return range.value;
        }
    });

    bind(route: ActivatedRoute, router: Router, destroy: DestroyRef, fallback?: RangeOption): void {
        this.route = route;
        this.router = router;
        this.preZoom.set(null);
        route.queryParamMap
            .pipe(
                map((params) => [params.get('range'), params.get('from'), params.get('to')]),
                distinctUntilChanged((a, b) => a.every((v, i) => v === b[i])),
                takeUntilDestroyed(destroy)
            )
            .subscribe(([preset, from, to]) => {
                if (router.currentNavigation?.()?.extras.info === this) return;
                this.initialize(fallback, preset, from, to);
            });
        router.events?.pipe(takeUntilDestroyed(destroy)).subscribe((event) => {
            if (event instanceof NavigationStart && event.navigationTrigger !== 'imperative') this.preZoom.set(null);
        });
        destroy.onDestroy(() => {
            if (this.route === route) {
                this.route = null;
                this.router = null;
                this.preZoom.set(null);
            }
        });
    }

    initialize(fallback: RangeOption = this.defaultRange, linkedValue?: string | null, from?: string | null, to?: string | null): void {
        this.preZoom.set(null);
        const dates = decodeReportDates(from, to);
        const preset = findLinkedPreset(DEFAULT_RANGE_OPTIONS, linkedValue);
        if (dates) this.applySelection({ range: { value: 'custom' }, customRangeDates: dates });
        else if (preset) this.applySelection({ range: preset, customRangeDates: null });
        else if (this.storage.available()) this.applySelection(this.preference ?? this.initialSelection(DEFAULT_RANGE_OPTIONS, fallback));
        else this.applySelection({ range: fallback, customRangeDates: null });
    }

    selectRange(event: RangeSelectEvent): void {
        this.preZoom.set(null);
        const selection = { range: event.value, customRangeDates: this.saveSelection(event, this.customRangeDates()) };
        if (this.storage.available()) this.preference = selection;
        this.change(selection, false);
    }

    zoom({ from, to }: DateRange): void {
        const previous = this.preZoom();
        if (!previous) this.preZoom.set({ range: this.selectedRange(), customRangeDates: this.customRangeDates() });
        this.change({ range: { value: 'custom' }, customRangeDates: [new Date(from), new Date(to)] }, !!previous);
    }

    resetZoom(): void {
        const selection = this.preZoom();
        if (!selection) return;
        this.preZoom.set(null);
        this.change(selection, true);
    }

    private change(selection: ReportRangeSelection, replaceUrl: boolean): void {
        this.applySelection(selection);
        const { range, customRangeDates } = selection;
        const custom = range.value === 'custom';
        if (custom && !this.isCompleteCustomRange(customRangeDates)) return;
        void this.router?.navigate([], {
            relativeTo: this.route,
            queryParamsHandling: 'merge',
            preserveFragment: true,
            replaceUrl,
            info: this,
            queryParams: { range: custom ? null : range.value, from: customRangeDates?.[0]?.toISOString() ?? null, to: customRangeDates?.[1]?.toISOString() ?? null }
        });
    }

    defaultDateRange(): DateRange {
        return resolveDateRange(this.defaultRange, null)!;
    }

    linkParams() {
        const range = this.selectedRange().value;
        return range === 'custom' ? this.currentDateRange() : { range };
    }

    currentDateRange(): DateRange | null {
        const window = this.window();
        return window && reportWindowBounds(window);
    }

    initialSelection(ranges: readonly RangeOption[] = DEFAULT_RANGE_OPTIONS, fallback: RangeOption = selectDefaultRange(ranges)): ReportRangeSelection {
        const stored = this.storage.read<StoredReportRange>(REPORT_RANGE_STORAGE_KEY);
        if (!stored) {
            return { range: fallback, customRangeDates: null };
        }

        const range = ranges.find((option) => option.value === stored.value);
        if (!range) {
            return { range: fallback, customRangeDates: null };
        }

        if (range.value !== 'custom') {
            return { range, customRangeDates: null };
        }

        const customRangeDates = this.parseStoredCustomRange(stored.customRange);
        return customRangeDates ? { range, customRangeDates } : { range: fallback, customRangeDates: null };
    }

    saveSelection(event: RangeSelectEvent, previousCustomRangeDates: Date[] | null = null): Date[] | null {
        const customRangeDates = event.value.value === 'custom' ? (event.customRange ?? previousCustomRangeDates) : null;

        const stored: StoredReportRange = { value: event.value.value };
        if (event.value.value === 'custom' && this.isCompleteCustomRange(customRangeDates)) {
            stored.customRange = customRangeDates.map((date) => date.toISOString());
        }
        this.storage.write(REPORT_RANGE_STORAGE_KEY, stored);

        return customRangeDates;
    }

    private applySelection(selection: ReportRangeSelection): void {
        this.selectedRangeState.set(selection.range);
        this.customRangeDatesState.set(selection.customRangeDates);
    }

    private parseStoredCustomRange(value: string[] | undefined): Date[] | null {
        if (!Array.isArray(value) || value.length !== 2 || !value.every((entry) => typeof entry === 'string')) {
            return null;
        }

        const dates = value.map((entry) => new Date(entry));
        if (!this.isCompleteCustomRange(dates) || dates[0]!.getTime() > dates[1]!.getTime()) {
            return null;
        }
        return dates;
    }

    private isCompleteCustomRange(value: Date[] | null): value is [Date, Date] {
        return !!value && value.length === 2 && !!value[0] && !!value[1] && value.every((date) => !Number.isNaN(date.getTime()));
    }
}

export function injectReportRange(fallback?: RangeOption): ReportRangePreferencesService {
    const reportRange = inject(ReportRangePreferencesService);
    const route = inject(ActivatedRoute, { optional: true });
    const router = inject(Router, { optional: true });
    if (route && router) reportRange.bind(route, router, inject(DestroyRef), fallback);
    else reportRange.initialize(fallback);
    return reportRange;
}

// Date.parse accepts impossible calendar dates and local times without an offset.
export function decodeReportDates(from?: string | null, to?: string | null): Date[] | null {
    if (!from || !to) return null;
    const legacy = /^\d{4}-\d{2}-\d{2}$/;
    const instant = /^\d{4}-\d{2}-\d{2}T(?:[01]\d|2[0-3]):[0-5]\d:[0-5]\d(?:\.\d+)?(?:Z|[+-](?:[01]\d|2[0-3]):[0-5]\d)$/i;
    const days = legacy.test(from) && legacy.test(to);
    if (!days && !(instant.test(from) && instant.test(to))) return null;
    for (const value of [from, to]) {
        const day = value.slice(0, 10);
        const date = new Date(day + 'T00:00:00Z');
        if (!Number.isFinite(date.getTime()) || date.toISOString().slice(0, 10) !== day) return null;
    }
    const start = new Date(days ? from + 'T00:00:00' : from);
    const end = new Date(days ? to + 'T23:59:59.999' : to);
    return start <= end ? [start, end] : null;
}
