import { HttpClient, HttpHeaders, HttpParams, HttpUrlEncodingCodec } from '@angular/common/http';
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

interface RefreshIdentity {
    scope: WebScope;
    mapping_revision: string;
}

export type RefreshStep = RefreshIdentity & ({ start_date: string; end_date: string } | { generation: string });

export interface RefreshStatus extends RefreshIdentity {
    site_id: string;
    property_uri: string;
    min_date?: string;
    max_date: string;
    state: 'idle' | 'pending' | 'failed' | 'succeeded';
    generation?: string;
    start_date?: string;
    end_date?: string;
    completed_cells: number;
    total_cells: number;
    error_category?: string;
    next_retry_at?: string;
}

// HttpParams normally leaves semicolons literal. The report endpoint
// rejects unescaped semicolons, including those inside exact page URLs.
class ReportParamCodec extends HttpUrlEncodingCodec {
    override encodeValue(value: string) {
        return encodeURIComponent(value);
    }
}

@Service()
export class SearchConsoleExploreService {
    private readonly http = inject(HttpClient);

    performance(site: string, scope: WebScope, range: PacificRange, filters: ExactFilters, table?: ReportTable) {
        let params = new HttpParams({ encoder: new ReportParamCodec(), fromObject: { scope, from: range.from, to: range.to, ...table } });
        for (const key of ['page', 'country', 'device'] as const) {
            const value = filters[key];
            if (value) params = params.set(key, value);
        }
        // Keep the exact query out of URLs, including when it contains URL syntax.
        let headers = new HttpHeaders();
        if (filters.query) {
            const bytes = new TextEncoder().encode(filters.query);
            const encoded = btoa(String.fromCharCode(...bytes))
                .replaceAll('+', '-')
                .replaceAll('/', '_')
                .replace(/=+$/, '');
            headers = headers.set('X-HitKeep-Search-Query', encoded);
        }
        return this.http.get<WebReport>(`/api/sites/${encodeURIComponent(site)}/search-console/performance`, { params, headers, transferCache: false });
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
