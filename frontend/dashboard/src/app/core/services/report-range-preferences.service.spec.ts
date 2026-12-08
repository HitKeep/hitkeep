import { DestroyRef } from '@angular/core';
import { ActivatedRoute, convertToParamMap, provideRouter, Router } from '@angular/router';
import { BehaviorSubject } from 'rxjs';
import { vi } from 'vitest';
import { TestBed } from '@angular/core/testing';

import { DEFAULT_RANGE_OPTIONS, RangeOption } from '@components/range-toolbar/range-toolbar';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';

const STORAGE_KEY = 'hitkeep.reportRange';

describe('ReportRangePreferencesService', () => {
    let service: ReportRangePreferencesService;
    let initialPathname: string;

    beforeEach(() => {
        initialPathname = window.location.pathname;
        localStorage.clear();
        TestBed.configureTestingModule({ providers: [provideRouter([])] });
        service = TestBed.inject(ReportRangePreferencesService);
    });

    afterEach(() => {
        window.history.replaceState({}, '', initialPathname);
        localStorage.clear();
    });

    it('falls back to the supplied default when no range is stored', () => {
        const fallback = DEFAULT_RANGE_OPTIONS.find((option) => option.value === '30d') as RangeOption;

        expect(service.initialSelection(DEFAULT_RANGE_OPTIONS, fallback)).toEqual({ range: fallback, customRangeDates: null });
    });

    it.each(['7d', '28d', '30d'])('restores the stored %s preset', (value) => {
        localStorage.setItem(STORAGE_KEY, JSON.stringify({ value }));

        expect(service.initialSelection().range.value).toBe(value);
    });

    it('uses a linked preset for this view and restores the stored preference afterward', () => {
        localStorage.setItem(STORAGE_KEY, JSON.stringify({ value: '28d' }));
        service.initialize(undefined, '30d');
        expect(service.selectedRange().value).toBe('30d');

        service.initialize();
        expect(service.selectedRange().value).toBe('28d');
    });

    it('hydrates exact offsets or legacy local day edges without saving them', () => {
        service.initialize(undefined, '7d', '2026-10-25T02:00:00+02:00', '2026-10-25T02:00:00+01:00');
        expect(service.currentDateRange()).toEqual({ from: '2026-10-25T00:00:00.000Z', to: '2026-10-25T01:00:00.000Z' });
        service.initialize(undefined, null, '2026-03-29', '2026-03-29');
        expect(service.customRangeDates()).toEqual([new Date(2026, 2, 29), new Date(2026, 2, 29, 23, 59, 59, 999)]);
        expect(localStorage.getItem(STORAGE_KEY)).toBeNull();
    });

    it.each([
        ['2026-02-31', '2026-03-05'],
        ['2026-02-31T00:00:00Z', '2026-03-05T00:00:00Z'],
        ['2026-03-01', null],
        ['2026-03-01', '2026-03-02T00:00:00Z'],
        ['2026-03-01T12:00:00', '2026-03-02T12:00:00'],
        ['2026-03-02', '2026-03-01']
    ])('rejects invalid pair %s / %s and falls back to a valid preset', (from, to) => {
        service.initialize(undefined, '7d', from, to);
        expect(service.window()).toBe('7d');
    });

    it('restores a live preset after nested drags without saving the zoom', () => {
        service.selectRange({ value: { value: '7d' } });
        const range = { from: '2026-07-01T10:00:00Z', to: '2026-07-02T10:00:00Z' };
        service.zoom(range);
        service.zoom({ ...range, to: '2026-07-01T13:00:00Z' });
        expect(service.initialSelection().range.value).toBe('7d');
        service.resetZoom();
        expect(service.window()).toBe('7d');
        expect(service.preZoom()).toBeNull();
        service.zoom(range);
        service.selectRange({ value: { value: '30d' } });
        expect(service.preZoom()).toBeNull();
    });

    it('merges exact bounds, replaces nested drags, and drops reset on an external date link', () => {
        const params = new BehaviorSubject(convertToParamMap({ range: '7d', filter: 'country:DE' }));
        const route = { queryParamMap: params } as unknown as ActivatedRoute;
        const router = TestBed.inject(Router);
        const navigate = vi.spyOn(router, 'navigate').mockResolvedValue(true);
        service.bind(route, router, TestBed.inject(DestroyRef));
        const first = { from: '2026-10-25T00:00:00.000Z', to: '2026-10-25T03:00:00.000Z' };
        service.zoom(first);
        expect(navigate).toHaveBeenLastCalledWith([], expect.objectContaining({ relativeTo: route, queryParamsHandling: 'merge', queryParams: { ...first, range: null }, replaceUrl: false }));
        service.zoom({ ...first, to: '2026-10-25T02:00:00.000Z' });
        expect(navigate.mock.lastCall?.[1]?.replaceUrl).toBe(true);
        service.resetZoom();
        expect(navigate.mock.lastCall?.[1]?.queryParams).toEqual({ range: '7d', from: null, to: null });
        service.zoom(first);
        params.next(convertToParamMap({ ...first, filter: 'country:DE' }));
        expect(service.preZoom()).toBeNull();
        expect(service.currentDateRange()).toEqual(first);
        expect(service.initialSelection().range.value).toBe('today');
    });

    it('restores a stored custom range', () => {
        localStorage.setItem(
            STORAGE_KEY,
            JSON.stringify({
                value: 'custom',
                customRange: ['2026-07-01T00:00:00.000Z', '2026-07-02T00:00:00.000Z']
            })
        );

        const selection = service.initialSelection();

        expect(selection.range.value).toBe('custom');
        expect(selection.customRangeDates?.map((date) => date.toISOString())).toEqual(['2026-07-01T00:00:00.000Z', '2026-07-02T00:00:00.000Z']);
    });

    it.each([['xx'], [[null, null]], [['2026-07-02T00:00:00.000Z', '2026-07-01T00:00:00.000Z']]])('ignores invalid stored ranges', (customRange) => {
        localStorage.setItem(STORAGE_KEY, JSON.stringify({ value: 'custom', customRange }));

        expect(service.initialSelection().range.value).toBe('today');
        expect(service.initialSelection().customRangeDates).toBeNull();
    });

    it('persists a selected preset range', () => {
        const range = DEFAULT_RANGE_OPTIONS.find((option) => option.value === '14d') as RangeOption;

        expect(service.saveSelection({ value: range })).toBeNull();
        expect(JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}')).toEqual({ value: '14d' });
    });

    it('persists a selected custom range', () => {
        const range = DEFAULT_RANGE_OPTIONS.find((option) => option.value === 'custom') as RangeOption;
        const customRange = [new Date('2026-07-01T00:00:00.000Z'), new Date('2026-07-02T00:00:00.000Z')];

        expect(service.saveSelection({ value: range, customRange })?.map((date) => date.toISOString())).toEqual(['2026-07-01T00:00:00.000Z', '2026-07-02T00:00:00.000Z']);
        expect(JSON.parse(localStorage.getItem(STORAGE_KEY) ?? '{}')).toEqual({
            value: 'custom',
            customRange: ['2026-07-01T00:00:00.000Z', '2026-07-02T00:00:00.000Z']
        });
    });

    it('does not persist report ranges on public share routes', () => {
        window.history.replaceState({}, '', '/share/token/dashboard');
        const range = DEFAULT_RANGE_OPTIONS.find((option) => option.value === '7d') as RangeOption;

        service.saveSelection({ value: range });

        expect(localStorage.getItem(STORAGE_KEY)).toBeNull();
        expect(service.initialSelection().range.value).toBe('today');
    });
});
