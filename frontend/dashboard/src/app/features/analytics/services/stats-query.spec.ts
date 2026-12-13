import { Injector } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { Subject } from 'rxjs';
import { vi } from 'vitest';

import { previousPeriod } from '@core/analytics/comparison-period';
import type { SiteStats } from '@models/analytics.types';
import { StatsQuery, type StatsQueryRequest } from '@features/analytics/services/stats-query';
import { StatsService } from '@features/analytics/services/stats.service';
import { emptySiteStats } from '@testing/empty-site-stats';

describe('StatsQuery', () => {
    interface Harness {
        query: StatsQuery;
        responses: Subject<SiteStats>[];
        fetchStats: ReturnType<typeof vi.fn>;
    }

    const request: StatsQueryRequest = {
        siteId: 'site-1',
        from: '2026-06-01T00:00:00.000Z',
        to: '2026-06-02T00:00:00.000Z'
    };

    function createQuery(): Harness {
        TestBed.configureTestingModule({});
        const responses: Subject<SiteStats>[] = [];
        const fetchStats = vi.fn(() => {
            const response = new Subject<SiteStats>();
            responses.push(response);
            return response.asObservable();
        });
        const statsService = {
            fetchStats
        } as unknown as StatsService;

        return { query: new StatsQuery(statsService, TestBed.inject(Injector)), responses, fetchStats };
    }

    function load(query: StatsQuery, value: StatsQueryRequest): void {
        query.load(value);
        TestBed.tick();
    }

    it('keeps visible loading off for background refreshes and sequences successful results', () => {
        const { query, responses } = createQuery();
        const onSuccess = vi.fn();

        load(query, { ...request, mode: 'background', onSuccess });

        expect(query.isLoading()).toBe(false);
        expect(query.isBackgroundRefreshing()).toBe(true);

        const stats = emptySiteStats({ total_pageviews: 12 });
        responses[0].next(stats);
        responses[0].complete();

        expect(query.stats()).toBe(stats);
        expect(query.lastResult()).toEqual({ mode: 'background', sequence: 1 });
        expect(onSuccess).toHaveBeenCalledWith(stats, { mode: 'background', sequence: 1 });
        expect(query.isLoading()).toBe(false);
        expect(query.isBackgroundRefreshing()).toBe(false);
    });

    it('cancels a stale request before starting the next one', () => {
        const { query, responses } = createQuery();

        load(query, { ...request, siteId: 'site-1' });
        expect(responses[0].observed).toBe(true);

        load(query, { ...request, siteId: 'site-2' });
        expect(responses[0].observed).toBe(false);
        expect(responses[1].observed).toBe(true);

        const fresh = emptySiteStats({ total_pageviews: 22 });
        responses[0].next(emptySiteStats({ total_pageviews: 11 }));
        responses[1].next(fresh);

        expect(query.stats()).toBe(fresh);
        expect(query.lastResult()).toEqual({ mode: 'blocking', sequence: 1 });
    });

    it('preserves the last successful value and skips the success hook after an error', () => {
        const { query, responses } = createQuery();
        vi.spyOn(console, 'error').mockImplementation(() => undefined);

        load(query, request);
        const successful = emptySiteStats({ total_pageviews: 8 });
        responses[0].next(successful);
        responses[0].complete();

        const onSuccess = vi.fn();
        load(query, { ...request, mode: 'background', onSuccess });
        responses[1].error(new Error('unavailable'));

        expect(query.failed()).toBe(true);
        expect(query.stats()).toBe(successful);
        expect(query.lastResult()).toEqual({ mode: 'blocking', sequence: 1 });
        expect(onSuccess).not.toHaveBeenCalled();
        expect(query.isBackgroundRefreshing()).toBe(false);
    });

    it('pins the loaded period through a failed range change and retry, then accepts genuine zero activity', () => {
        const { query, responses } = createQuery();
        vi.spyOn(console, 'error').mockImplementation(() => undefined);
        load(query, request);
        responses[0].next(emptySiteStats({ total_pageviews: 8 }));
        responses[0].complete();

        const changed = { ...request, to: '2026-06-03T00:00:00.000Z' };
        load(query, changed);
        responses[1].error(new Error('unavailable'));
        expect(query.failed()).toBe(true);
        expect(query.isLoading()).toBe(false);
        expect(query.currentRange()?.to).toBe(request.to);
        expect(query.stats()?.total_pageviews).toBe(8);

        load(query, changed);
        expect(query.failed()).toBe(true);
        responses[2].next(emptySiteStats({ total_pageviews: 0 }));
        responses[2].complete();
        expect(query.failed()).toBe(false);
        expect(query.currentRange()?.to).toBe(changed.to);
        expect(query.stats()?.total_pageviews).toBe(0);
        expect(query.comparisonRange()).toBeNull();
    });

    it('cancels pending requests and clears the snapshot when the selection disappears', () => {
        const { query, responses } = createQuery();
        load(query, request);
        responses[0].next(emptySiteStats({ total_pageviews: 8 }));
        responses[0].complete();
        load(query, { ...request, mode: 'background' });
        query.clear();
        TestBed.tick();

        expect(responses[1].observed).toBe(false);
        expect(query.reportRequest()).toBeUndefined();
        expect(query.currentRange()).toBeNull();
        expect(query.stats()).toBeNull();
        expect(query.failed()).toBe(false);
        expect(query.isBackgroundRefreshing()).toBe(false);
    });

    it('keeps loaded endpoints with the visible response while a different range is pending', () => {
        const { query, responses } = createQuery();
        load(query, request);
        expect(query.currentRange()).toBeNull();
        expect(query.comparisonRange()).toBeNull();

        const previous = { ...emptySiteStats(), total_conversions: 0 };
        const loaded = emptySiteStats({ comparison: previous, total_pageviews: 7 });
        responses[0].next(loaded);
        responses[0].complete();

        const changed = { ...request, to: '2026-06-03T00:00:00.000Z' };
        load(query, changed);
        expect(query.stats()).toBe(loaded);
        expect(query.currentRange()).toEqual({ from: request.from, to: request.to });
        expect(query.comparisonRange()).toEqual(previousPeriod(request.from, request.to));

        responses[1].next(emptySiteStats());
        expect(query.currentRange()).toEqual({ from: changed.from, to: changed.to });
        expect(query.comparisonRange()).toBeNull();
    });

    it('clears the previous cohort before fetching filtered page statistics', () => {
        const { query, responses } = createQuery();
        load(query, request);
        responses[0].next(emptySiteStats({ top_pages: [{ name: '/all-traffic', value: 3 }] }));
        responses[0].complete();

        load(query, { ...request, filters: [{ type: 'country', value: 'DE' }], goalIds: ['goal'] });
        expect(query.stats()).toBeNull();
        expect(query.isLoading()).toBe(true);
    });

    it('clears the displayed rows when switching between tagged and all traffic on the same site', () => {
        const { query, responses, fetchStats } = createQuery();
        for (const view of ['utm', undefined, 'utm'] as const) {
            load(query, { ...request, view });
            expect(fetchStats).toHaveBeenLastCalledWith(request.siteId, request.from, request.to, [], [], [], view, undefined);
            expect(query.stats()).toBeNull();
            const current = responses.at(-1)!;
            current.next(emptySiteStats({ total_pageviews: view === 'utm' ? 2 : 10 }));
            current.complete();
        }
    });

    it.each([401, 403, 'session ended'])('clears visible page statistics when a refresh loses access (%s)', (status) => {
        const { query, responses } = createQuery();
        vi.spyOn(console, 'error').mockImplementation(() => undefined);
        load(query, request);
        responses[0].next(emptySiteStats({ top_pages: [{ name: '/private', value: 3 }] }));
        responses[0].complete();

        load(query, { ...request, mode: 'background' });
        if (typeof status === 'number') responses[1].error(new HttpErrorResponse({ status }));
        else responses[1].complete();
        expect(query.failed()).toBe(true);
        expect(query.stats()).toBeNull();
        expect(query.currentRange()).toBeNull();
        expect(query.isBackgroundRefreshing()).toBe(false);
    });

    it('keeps loading flags aligned when the refresh mode changes mid-flight', () => {
        const { query } = createQuery();

        load(query, request);
        expect(query.isLoading()).toBe(true);

        load(query, { ...request, mode: 'background' });
        expect(query.isLoading()).toBe(false);
        expect(query.isBackgroundRefreshing()).toBe(true);

        load(query, request);
        expect(query.isLoading()).toBe(true);
        expect(query.isBackgroundRefreshing()).toBe(false);
    });

    it('forwards filters and tears down the active observable with its injector', () => {
        const { query, responses, fetchStats } = createQuery();
        load(query, {
            ...request,
            filters: [{ type: 'country', value: 'DE' }],
            goalIds: ['goal-1'],
            funnelIds: ['funnel-1']
        });

        expect(fetchStats).toHaveBeenCalledWith(request.siteId, request.from, request.to, [{ type: 'country', value: 'DE' }], ['goal-1'], ['funnel-1'], undefined, undefined);
        expect(responses[0].observed).toBe(true);

        TestBed.resetTestingModule();
        expect(responses[0].observed).toBe(false);
    });
});
