import { type FilterRule } from '@core/analytics/filter-rules';
import { computed, inject, Injector, signal, untracked } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { rxResource } from '@angular/core/rxjs-interop';
import { EmptyError, finalize, tap, throwIfEmpty } from 'rxjs';
import { formatCompactComparisonPeriod, previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { localeForLanguage } from '@core/i18n/duration-format';
import type { SiteStats } from '@models/analytics.types';
import { StatsService } from '@features/analytics/services/stats.service';

export interface StatsQueryRequest {
    siteId: string;
    from: string;
    to: string;
    comparison?: ComparisonPeriod | null;
    filters?: FilterRule<string>[];
    goalIds?: string[];
    funnelIds?: string[];
    view?: 'utm';
    mode?: StatsQueryMode;
    onSuccess?: (stats: SiteStats, result: StatsQueryResult) => void;
}

export type StatsQueryMode = 'blocking' | 'background';

export interface StatsQueryResult {
    mode: StatsQueryMode;
    sequence: number;
}

function cohortKey(request: StatsQueryRequest): string {
    return JSON.stringify([request.siteId, request.comparison === null ? 'live' : request.view, request.filters ?? [], request.goalIds ?? [], request.funnelIds ?? []]);
}

export function isStatsAccessFailure(error: unknown): boolean {
    // The auth interceptor can complete without a response while redirecting to login.
    return error instanceof EmptyError || (error instanceof HttpErrorResponse && (error.status === 401 || error.status === 403));
}

export function formatStatsPeriods(current: ComparisonPeriod | null, previous: ComparisonPeriod | null, language: string, versus: string): string | null {
    if (!current) return null;
    const locale = localeForLanguage(language);
    const period = formatCompactComparisonPeriod(current, locale);
    return previous ? `${period} ${versus} ${formatCompactComparisonPeriod(previous, locale)}` : period;
}

export class StatsQuery {
    private readonly loaded = signal<{ cohort: string; stats: SiteStats; period: ComparisonPeriod; comparison: ComparisonPeriod | null } | null>(null);
    readonly stats = computed(() => this.loaded()?.stats ?? null);
    readonly currentRange = computed(() => this.loaded()?.period ?? null);
    readonly comparisonRange = computed(() => this.loaded()?.comparison ?? null);
    readonly isLoading = signal(false);
    readonly isBackgroundRefreshing = signal(false);
    readonly failed = signal(false);
    readonly lastResult = signal<StatsQueryResult | null>(null);

    private readonly request = signal<StatsQueryRequest | undefined>(undefined);
    readonly reportRequest = this.request.asReadonly();
    private readonly query;
    private resultSequence = 0;

    constructor(
        private readonly statsService: StatsService,
        injector: Injector
    ) {
        this.query = rxResource({
            params: () => this.request(),
            stream: ({ params }) =>
                this.statsService.fetchStats(params.siteId, params.from, params.to, params.filters ?? [], params.goalIds ?? [], params.funnelIds ?? [], params.view, params.comparison).pipe(
                    throwIfEmpty(),
                    tap({
                        next: (stats) => {
                            if (this.request() !== params) return;
                            const result = { mode: params.mode ?? 'blocking', sequence: ++this.resultSequence };
                            const period = { from: params.from, to: params.to };
                            this.failed.set(false);
                            this.loaded.set({ cohort: cohortKey(params), stats, period, comparison: stats.comparison && params.comparison !== null ? (params.comparison ?? previousPeriod(period.from, period.to)) : null });
                            this.lastResult.set(result);
                            params.onSuccess?.(stats, result);
                        },
                        error: (error) => {
                            if (this.request() !== params) return;
                            if (isStatsAccessFailure(error)) this.loaded.set(null);
                            this.failed.set(true);
                            console.error(error);
                        }
                    }),
                    finalize(() => {
                        if (this.request() !== params) return;
                        if ((params.mode ?? 'blocking') === 'background') {
                            this.isBackgroundRefreshing.set(false);
                        } else {
                            this.isLoading.set(false);
                        }
                    })
                ),
            injector
        });
    }

    clear(): void {
        this.request.set(undefined);
        this.loaded.set(null);
        this.failed.set(false);
        this.isLoading.set(false);
        this.isBackgroundRefreshing.set(false);
    }

    load(request: StatsQueryRequest): void {
        const loaded = untracked(this.loaded);
        // Keep the warning alongside a retained snapshot until its replacement succeeds.
        if (!loaded || loaded.cohort !== cohortKey(request)) {
            this.loaded.set(null);
            this.failed.set(false);
        }
        const mode = request.mode ?? 'blocking';
        if (mode === 'background') {
            this.isLoading.set(false);
            this.isBackgroundRefreshing.set(true);
        } else {
            this.isBackgroundRefreshing.set(false);
            this.isLoading.set(true);
        }
        this.request.set({ ...request, mode });
    }
}

export function injectStatsQuery(): StatsQuery {
    return new StatsQuery(inject(StatsService), inject(Injector));
}
