import { HttpErrorResponse } from '@angular/common/http';
import { computed, effect, inject, linkedSignal, signal, untracked } from '@angular/core';
import { catchError, map, switchMap, throwError, timeout } from 'rxjs';
import { GoogleSearchConsoleService } from '@services/google-search-console.service';
import { Breakdown, ExactFilters, PacificRange, ReportTable, SearchConsoleExploreService, WebReport, WebScope } from '@services/search-console-explore.service';
import { injectSearchConsoleMapping, injectSearchConsoleScope, scopeRejected } from '@services/search-console-state';

export function settledWeek(now = new Date()): PacificRange {
    const today = new Intl.DateTimeFormat('sv-SE', { timeZone: 'America/Los_Angeles' }).format(now);
    // UTC arithmetic on date labels avoids losing or gaining a day across DST.
    const before = (days: number) => new Date(Date.parse(today) - days * 86400000).toISOString().slice(0, 10);
    return { from: before(9), to: before(3) };
}

export function validRange({ from, to }: PacificRange, max: string, min?: string): boolean {
    const span = Date.parse(to) - Date.parse(from);
    return from.length === 10 && to.length === 10 && span >= 0 && span < 90 * 86400000 && to <= max && (!min || from >= min);
}

export interface ExploreTarget {
    site: string;
    property: string;
    revision: string;
    scope: WebScope;
    manager: boolean;
}

const filterKeys = { pages: 'page', queries: 'query', devices: 'device', countries: 'country' } as const;

export function canFilter(table: Breakdown, value: string): boolean {
    switch (table) {
        case 'appearance':
            return false;
        case 'countries':
            return /^[a-z]{2,3}$/i.test(value);
        case 'devices':
            return /^(desktop|mobile|tablet)$/i.test(value);
        case 'queries':
            return !!value && !/\p{Cc}/u.test(value) && new TextEncoder().encode(value).length <= 2048;
        case 'pages': {
            if (!/^https?:\/\//i.test(value) || /[\s\p{Cc}]/u.test(value) || new TextEncoder().encode(value).length > 4096 || !URL.canParse(value)) return false;
            const url = new URL(value);
            return !url.username && !url.password;
        }
    }
}

// AI pages and audience use separate datasets. No table or
// filter change may implicitly drop a constraint to cross those datasets.
function supportsTable(scope: WebScope, filters: ExactFilters, name: Breakdown): boolean {
    if (scope === 'overall') return name !== 'appearance' || !Object.keys(filters).length;
    if (filters.query) return false;
    if (name === 'pages') return !filters.country && !filters.device;
    return (name === 'countries' || name === 'devices') && !filters.page;
}

export function injectExploreReport() {
    const api = inject(SearchConsoleExploreService);
    const service = inject(GoogleSearchConsoleService);
    const access = injectSearchConsoleScope();
    const retryKey = signal(0);
    const state = injectSearchConsoleMapping(access, retryKey, signal(false));
    const scope = linkedSignal<WebScope>(() => {
        access();
        return 'overall';
    });
    const target = computed<ExploreTarget | null>(() => {
        const user = access();
        const mapping = state.mapping();
        if (!user || !mapping?.mapped || !mapping.property_uri || !mapping.mapping_revision) return null;
        return { site: user.site.id, property: mapping.property_uri, revision: mapping.mapping_revision, scope: scope(), manager: user.manageSite && mapping.can_manage };
    });

    // Repeated drags narrow the same calendar selection. Manual dates, presets
    // and changes of site, grant or Search scope start a new zoom history.
    const calendar = signal(settledWeek());
    const base = computed(() => ({ target: target(), calendar: calendar() }));
    const zoomRange = linkedSignal({ source: base, computation: (): PacificRange | null => null });
    const zoomed = computed(() => zoomRange() !== null);
    const range = computed(() => zoomRange() ?? calendar());
    const latestDay = signal(calendar().to);
    const valid = computed(() => validRange(range(), latestDay()));
    const filters = linkedSignal<ExactFilters>(() => {
        target();
        return {};
    });
    const table = linkedSignal<ReportTable>(() => ({
        table: target()?.scope === 'generativeAi' ? 'pages' : 'queries',
        sort: 'clicks',
        direction: 'desc',
        limit: 25,
        offset: 0
    }));
    // Keep the loaded chart mounted through a zoom, but never carry results
    // across another site, scope, filter or explicit calendar selection.
    const request = computed(() => ({ target: target(), range: range(), filters: filters(), table: table() }));
    const report = linkedSignal({ source: () => ({ base: base(), filters: filters() }), computation: (): WebReport | null => null });
    const page = linkedSignal({ source: request, computation: (): WebReport['table'] => null });
    const loading = signal(false);
    const error = signal(false);
    const refreshKey = signal(0);

    function reload() {
        latestDay.set(settledWeek().to);
        if (!target()) retryKey.update((key) => key + 1);
        else refreshKey.update((key) => key + 1);
    }

    effect((cleanup) => {
        const current = request();
        const user = access();
        const mapping = state.mapping();
        const selected = current.target;
        refreshKey();
        error.set(false);
        loading.set(false);
        if (!selected || !user || !mapping || !valid()) return;
        loading.set(true);
        const read = (options?: ReportTable) => api.performance(selected.site, selected.scope, current.range, current.filters, options).pipe(timeout(30000));
        const subscription = untracked(() =>
            read(current.table)
                .pipe(
                    catchError((reason: unknown) => {
                        if (scopeRejected(reason) || (reason instanceof HttpErrorResponse && reason.status === 429)) return throwError(() => reason);
                        return read();
                    }),
                    // A manager can reconnect the same property while the report is in flight.
                    switchMap((result) =>
                        service.getSiteMapping(selected.site).pipe(
                            timeout(30000),
                            map((latest) => ({ result, latest }))
                        )
                    )
                )
                .subscribe({
                    next: ({ result, latest }) => {
                        if (current !== request()) return;
                        loading.set(false);
                        if (
                            latest.site_id !== selected.site ||
                            latest.team_id !== user.teamId ||
                            !latest.mapped ||
                            latest.property_uri !== selected.property ||
                            latest.mapping_revision !== selected.revision ||
                            latest.mapped_at !== mapping.mapped_at ||
                            latest.can_manage !== mapping.can_manage
                        ) {
                            state.receive(user, latest);
                            return;
                        }
                        if (result.mapping_revision !== selected.revision) {
                            state.reject();
                            return;
                        }
                        if (
                            result.scope !== selected.scope ||
                            result.from !== current.range.from ||
                            result.to !== current.range.to ||
                            (result.table && (result.table.name !== current.table.table || result.table.offset !== current.table.offset || result.table.limit !== current.table.limit))
                        ) {
                            report.set(null);
                            page.set(null);
                            error.set(true);
                            return;
                        }
                        report.set(result);
                        page.set(result.table);
                    },
                    error: (reason: unknown) => {
                        if (current !== request()) return;
                        loading.set(false);
                        if (scopeRejected(reason)) state.reject();
                        else error.set(true);
                    }
                })
        );
        cleanup(() => subscription.unsubscribe());
    });

    function canSelectTable(name: Breakdown) {
        return supportsTable(scope(), filters(), name);
    }

    function changeTable(options: Partial<ReportTable>) {
        const next = { ...table(), offset: 0, ...options };
        if (!canSelectTable(next.table) || (scope() === 'generativeAi' && next.sort === 'average_position')) return;
        table.set(next);
    }

    function selectTable(name: Breakdown) {
        changeTable(scope() === 'generativeAi' ? { table: name } : { table: name, sort: 'clicks', direction: 'desc' });
    }

    function setRange(value: PacificRange) {
        latestDay.set(settledWeek().to);
        calendar.set({ ...value });
        changeTable({});
    }

    function zoom(value: PacificRange) {
        const loaded = report();
        if (loading() || error() || !loaded || loaded.from !== range().from || loaded.to !== range().to) return;
        if (!validRange(value, loaded.to, loaded.from) || value.from >= value.to || (value.from === loaded.from && value.to === loaded.to)) return;
        zoomRange.set(value);
        changeTable({});
    }

    function resetZoom() {
        if (loading() || !zoomed()) return;
        zoomRange.set(null);
        changeTable({});
    }

    function filter(dimension: Breakdown, value?: string) {
        if (dimension === 'appearance') return;
        const key = filterKeys[dimension];
        const next = { ...filters() };
        if (value === undefined) delete next[key];
        else if (canFilter(dimension, value)) next[key] = value;
        else return;
        if (!supportsTable(scope(), next, table().table)) return;
        filters.set(next);
        changeTable({});
    }

    function clearFilters() {
        filters.set({});
        changeTable({});
    }

    const activeFilters = computed(() =>
        (Object.keys(filterKeys) as (keyof typeof filterKeys)[]).flatMap((dimension) => {
            const value = filters()[filterKeys[dimension]];
            return value ? [{ dimension, value }] : [];
        })
    );

    return {
        state,
        target,
        scope,
        latestDay: latestDay.asReadonly(),
        range,
        valid,
        setRange,
        zoomed,
        zoom,
        resetZoom,
        activeFilters,
        filter,
        clearFilters,
        table: table.asReadonly(),
        canSelectTable,
        selectTable,
        changeTable,
        report,
        page,
        loading,
        error,
        reload
    };
}
