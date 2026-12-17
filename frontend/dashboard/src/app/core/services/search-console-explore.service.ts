import { HttpClient, HttpHeaders, HttpParams } from '@angular/common/http';
import { inject, Service } from '@angular/core';

export type WebScope = 'overall' | 'generativeAi';
export type Breakdown = 'queries' | 'pages' | 'countries' | 'devices' | 'appearance';
export type ExactFilters = Partial<Record<'query' | 'page' | 'country' | 'device', string>>;

export interface PacificRange {
    from: string;
    to: string;
}

export interface WebMetrics {
    clicks: number;
    impressions: number;
    ctr: number | null;
    average_position: number | null;
}

export interface ReportTable {
    table: Breakdown;
    sort: keyof WebMetrics | 'value';
    direction: 'asc' | 'desc';
    offset: number;
    limit: 25 | 50 | 100;
}

export interface ReportCoverage {
    dataset: Breakdown | 'property' | 'audience' | 'detail';
    covered_days: number;
    missing_days: number;
    unsupported_days: number;
    empty_days: number;
    truncated: boolean;
    partial: boolean;
    last_imported_at: string | null;
    last_published_at: string | null;
}

export interface WebReport extends PacificRange {
    mapping_revision: string;
    data_source: 'google_search_console';
    scope: WebScope;
    coverage: ReportCoverage;
    overview: WebMetrics | null;
    series: { date: string; status: 'available' | 'empty' | 'missing' | 'unsupported' | 'no_match'; metrics: WebMetrics | null }[];
    previous: (PacificRange & { overview: WebMetrics }) | null;
    table: {
        name: Breakdown;
        limit: number;
        offset: number;
        has_more: boolean;
        coverage: ReportCoverage;
        rows: (WebMetrics & { value: string })[];
    } | null;
}

export interface SearchContextRange extends PacificRange {
    mapping_revision: string;
}

export interface SearchContext extends SearchContextRange {
    series: { date: string; sessions: number | null; ai_referrals: number | null; ai_requests: number | null }[];
}

export interface LandingSelection extends PacificRange {
    site: string;
    page: string;
    mapping_revision: string;
}

export interface LandingPeriod extends PacificRange {
    sessions: number;
    one_page_sessions: number;
    one_page_rate: number | null;
    goal_sessions: number | null;
}

export interface LandingReport {
    data_source: 'hitkeep';
    mapping_revision: string;
    goal_id: string | null;
    current: LandingPeriod;
    previous: LandingPeriod | null;
}

function encodeExactFilter(value: string): string {
    return btoa(String.fromCharCode(...new TextEncoder().encode(value)))
        .replaceAll('+', '-')
        .replaceAll('/', '_')
        .replace(/=+$/, '');
}

interface RefreshIdentity {
    scope: WebScope;
    mapping_revision: string;
}

export type RefreshStep = RefreshIdentity & ({ start_date: string; end_date: string; replace_generation?: string } | { generation: string });

export interface RefreshStatus extends RefreshIdentity {
    site_id: string;
    property_uri: string;
    min_date?: string;
    max_date: string;
    state: 'idle' | 'pending' | 'failed' | 'succeeded';
    generation?: string;
    start_date?: string;
    end_date?: string;
    scheduled?: boolean;
    completed_cells: number;
    total_cells: number;
    error_category?: string;
    next_retry_at?: string;
}

@Service()
export class SearchConsoleExploreService {
    private readonly http = inject(HttpClient);

    performance(site: string, scope: WebScope, range: PacificRange, filters: ExactFilters, table?: ReportTable) {
        let params = new HttpParams({ fromObject: { scope, from: range.from, to: range.to, ...table } });
        for (const key of ['country', 'device'] as const) {
            const value = filters[key];
            if (value) params = params.set(key, value);
        }
        // Exact pages may include query strings. Keep both out of access logs.
        let headers = new HttpHeaders();
        for (const [key, name] of [
            ['query', 'X-HitKeep-Search-Query'],
            ['page', 'X-HitKeep-Search-Page']
        ] as const) {
            const value = filters[key];
            if (value) headers = headers.set(name, encodeExactFilter(value));
        }
        return this.http.get<WebReport>(`/api/sites/${encodeURIComponent(site)}/search-console/performance`, { params, headers, transferCache: false });
    }

    context(site: string, { from, to, mapping_revision }: SearchContextRange) {
        // Site-wide traffic shares only the Pacific calendar and mapping with Search.
        return this.http.get<SearchContext>(`/api/sites/${encodeURIComponent(site)}/search-console/context`, { params: { from, to, mapping_revision }, transferCache: false });
    }

    landings(selection: LandingSelection, goalId: string | null) {
        // This is a native site/path read. No Search filters apply to it.
        const { site, page, from, to, mapping_revision } = selection;
        let params = new HttpParams({ fromObject: { from, to, mapping_revision } });
        if (goalId) params = params.set('goal_id', goalId);
        const headers = new HttpHeaders().set('X-HitKeep-Search-Page', encodeExactFilter(page));
        return this.http.get<LandingReport>(`/api/sites/${encodeURIComponent(site)}/search-console/landings`, { params, headers, transferCache: false });
    }

    status(site: string, scope: WebScope) {
        return this.http.get<RefreshStatus>(this.refreshUrl(site), { params: { scope } });
    }

    refresh(site: string, step: RefreshStep) {
        return this.http.post<RefreshStatus>(this.refreshUrl(site), step);
    }

    private refreshUrl(site: string) {
        return `/api/sites/${encodeURIComponent(site)}/integrations/google-search-console/sync-v2`;
    }
}
