import { DOCUMENT } from '@angular/common';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { Subject } from 'rxjs';
import { vi } from 'vitest';

import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_OPPORTUNITY_KINDS, RealtimeEvent, RealtimeService } from '@services/realtime.service';

describe('RealtimeRefreshCoordinator', () => {
    let events: Subject<RealtimeEvent>;
    let isOpen: ReturnType<typeof signal<boolean>>;
    let activeSiteId: ReturnType<typeof signal<string | null>>;

    beforeEach(() => {
        vi.useFakeTimers();
        events = new Subject<RealtimeEvent>();
        isOpen = signal(true);
        activeSiteId = signal('site-1');
        TestBed.configureTestingModule({
            providers: [
                {
                    provide: RealtimeService,
                    useValue: {
                        events$: events.asObservable(),
                        isOpen,
                        activeSiteId
                    }
                },
                { provide: DOCUMENT, useValue: document }
            ]
        });
    });

    afterEach(() => {
        TestBed.resetTestingModule();
        vi.useRealTimers();
    });

    it('coalesces continuous matching events without postponing refresh indefinitely', () => {
        const coordinator = TestBed.inject(RealtimeRefreshCoordinator);
        const refresh = vi.fn();

        coordinator.register({
            siteId: () => 'site-1',
            kinds: ['hits'],
            refresh,
            refreshDuringBursts: true,
            debounceMs: 500
        });

        for (let i = 0; i < 20; i++) {
            events.next(changeEvent({ site_id: 'site-1', kinds: ['hits'] }));
            vi.advanceTimersByTime(100);
        }
        expect(refresh).toHaveBeenCalledTimes(4);
    });

    it('waits for quiet when a consumer has no in-flight coalescing', () => {
        const refresh = vi.fn();
        TestBed.inject(RealtimeRefreshCoordinator).register({ siteId: () => 'site-1', kinds: ['hits'], refresh, debounceMs: 500 });
        for (let i = 0; i < 20; i++) {
            events.next(changeEvent({ site_id: 'site-1', kinds: ['hits'] }));
            vi.advanceTimersByTime(100);
        }
        expect(refresh).not.toHaveBeenCalled();
        vi.advanceTimersByTime(400);
        expect(refresh).toHaveBeenCalledTimes(1);
    });

    it('refreshes saved opportunities without rereading or delaying them for incoming traffic', () => {
        const refresh = vi.fn();
        TestBed.inject(RealtimeRefreshCoordinator).register({ siteId: activeSiteId, kinds: REALTIME_OPPORTUNITY_KINDS, refresh, debounceMs: 1000 });

        events.next(changeEvent({ kinds: ['hits', 'events', 'ecommerce', 'web_vitals', 'ai_fetch'] }));
        vi.advanceTimersByTime(1500);
        expect(refresh).not.toHaveBeenCalled();

        events.next(changeEvent({ kinds: ['opportunities'], counts: { opportunities: 0 } }));
        vi.advanceTimersByTime(500);
        events.next(changeEvent({ kinds: ['hits'] }));
        vi.advanceTimersByTime(500);
        expect(refresh).toHaveBeenCalledTimes(1);

        events.next(changeEvent({ type: 'analytics.resync', kinds: [] }));
        vi.advanceTimersByTime(1000);
        expect(refresh).toHaveBeenCalledTimes(2);
    });

    it('ignores unrelated sites and kinds', () => {
        const coordinator = TestBed.inject(RealtimeRefreshCoordinator);
        const refresh = vi.fn();

        coordinator.register({
            siteId: () => 'site-1',
            kinds: ['hits'],
            refresh,
            debounceMs: 1
        });

        events.next(changeEvent({ site_id: 'site-2', kinds: ['hits'] }));
        events.next(changeEvent({ site_id: 'site-1', kinds: ['events'] }));
        vi.runOnlyPendingTimers();

        expect(refresh).not.toHaveBeenCalled();
    });

    it('retains every affected family across bursts and restores a hidden tab once', () => {
        const refresh = vi.fn();
        const visible = vi.spyOn(document, 'visibilityState', 'get').mockReturnValue('visible');
        try {
            TestBed.inject(RealtimeRefreshCoordinator).register({
                siteId: activeSiteId,
                kinds: ['hits', 'events', 'ai_fetch'],
                refresh,
                refreshDuringBursts: true
            });
            events.next(changeEvent({ kinds: ['hits'] }));
            events.next(changeEvent({ kinds: ['ai_fetch'] }));
            vi.advanceTimersByTime(500);
            expect(refresh).toHaveBeenLastCalledWith(new Set(['hits', 'ai_fetch']));
            events.next(changeEvent({ kinds: ['events'] }));
            visible.mockReturnValue('hidden');
            vi.advanceTimersByTime(500);
            events.next(changeEvent({ kinds: ['hits'] }));
            events.next(changeEvent({ kinds: ['hits'] }));
            vi.advanceTimersByTime(2000);
            expect(refresh).toHaveBeenCalledTimes(1);
            visible.mockReturnValue('visible');
            document.dispatchEvent(new Event('visibilitychange'));
            document.dispatchEvent(new Event('visibilitychange'));
            expect(refresh).toHaveBeenCalledTimes(2);
            expect(refresh).toHaveBeenLastCalledWith(new Set(['events', 'hits']));
            events.next(changeEvent({ type: 'analytics.resync', kinds: [] }));
            vi.advanceTimersByTime(500);
            expect(refresh).toHaveBeenLastCalledWith(new Set(['hits', 'events', 'ai_fetch']));
            events.next(changeEvent({ kinds: ['events'] }));
            activeSiteId.set('site-2');
            vi.advanceTimersByTime(500);
            expect(refresh).toHaveBeenCalledTimes(3);
        } finally {
            visible.mockRestore();
        }
    });

    it('falls back to centralized polling only when the realtime stream is unavailable', () => {
        const coordinator = TestBed.inject(RealtimeRefreshCoordinator);
        const refresh = vi.fn();

        coordinator.register({
            siteId: () => 'site-1',
            kinds: ['hits'],
            refresh,
            debounceMs: 1
        });

        vi.advanceTimersByTime(30000);
        vi.runOnlyPendingTimers();
        expect(refresh).not.toHaveBeenCalled();

        isOpen.set(false);
        vi.advanceTimersByTime(30000);
        vi.runOnlyPendingTimers();
        expect(refresh).toHaveBeenCalledTimes(1);
    });
});

function changeEvent(overrides: Partial<RealtimeEvent>): RealtimeEvent {
    return {
        type: 'analytics.changed',
        site_id: 'site-1',
        kinds: ['hits'],
        changed_at: '2026-06-01T12:00:00Z',
        bucket_start: '2026-06-01T12:00:00Z',
        counts: {},
        ...overrides
    };
}
