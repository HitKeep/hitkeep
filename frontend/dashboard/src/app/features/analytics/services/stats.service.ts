import { inject, signal, Service } from '@angular/core';
import { HttpClient, HttpParams } from '@angular/common/http';
import { finalize, Observable } from 'rxjs';
import { SiteStats, SitesOverviewStatsResponse } from '@models/analytics.types';
import { previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';

import type { StatsQueryRequest } from './stats-query';

export interface DimensionPage {
    total: number;
    items: { name: string; pageviews: number; visitors: number }[];
}

@Service()
export class StatsService {
    private http = inject(HttpClient);

    readonly stats = signal<SiteStats | null>(null);
    readonly isLoading = signal<boolean>(false);
    readonly currentComparisonRange = signal<ComparisonPeriod | null>(null);

    loadStats(siteId: string, from: string, to: string, filters: { type: string; value: string }[] = [], goalIds: string[] = [], funnelIds: string[] = []) {
        this.isLoading.set(true);
        this.fetchStats(siteId, from, to, filters, goalIds, funnelIds)
            .pipe(finalize(() => this.isLoading.set(false)))
            .subscribe({
                next: (data) => {
                    this.stats.set(data);
                    this.currentComparisonRange.set(data.comparison ? previousPeriod(from, to) : null);
                },
                error: (e) => console.error(e)
            });
    }

    fetchStats(
        siteId: string,
        from: string,
        to: string,
        filters: { type: string; value: string }[] = [],
        goalIds: string[] = [],
        funnelIds: string[] = [],
        view?: 'utm',
        cmp: ComparisonPeriod | null = previousPeriod(from, to)
    ): Observable<SiteStats> {
        let params = this.reportParams({ siteId, from, to, filters, goalIds, funnelIds, view });
        if (cmp) params = params.set('compare_from', cmp.from).set('compare_to', cmp.to);
        return this.http.get<SiteStats>(`/api/sites/${siteId}/stats`, { params });
    }

    fetchBreakdown(request: StatsQueryRequest, dimension: string, search: string, offset: number, limit: number, sortField?: string, sortOrder?: 'asc' | 'desc') {
        let params = this.reportParams(request).set('dimension', dimension).set('search', search).set('offset', offset).set('limit', limit);
        if (sortField) {
            params = params.set('sort', sortField).set('order', sortOrder ?? 'desc');
        }
        return this.http.get<DimensionPage>(`/api/sites/${request.siteId}/breakdown`, { params });
    }

    private reportParams({ from, to, filters = [], goalIds = [], funnelIds = [], view }: StatsQueryRequest) {
        let params = new HttpParams().set('from', from).set('to', to);
        if (view) params = params.set('view', view);
        for (const filter of filters) {
            params = params.append('filter', `${filter.type}:${filter.value}`);
        }
        for (const id of goalIds) {
            params = params.append('goal_id', id);
        }
        for (const id of funnelIds) {
            params = params.append('funnel_id', id);
        }
        return params;
    }

    fetchSitesOverviewStats(from: string, to: string, scope: 'team' | 'teams' = 'team'): Observable<SitesOverviewStatsResponse> {
        let params = new HttpParams().set('from', from).set('to', to);
        if (scope === 'teams') params = params.set('scope', 'teams');
        return this.http.get<SitesOverviewStatsResponse>('/api/sites/overview', { params });
    }
}
