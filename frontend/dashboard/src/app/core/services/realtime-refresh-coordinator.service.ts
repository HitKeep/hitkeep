import { DOCUMENT } from '@angular/common';
import { DestroyRef, Signal, WritableSignal, effect, inject, Service, untracked } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { RealtimeEvent, RealtimeKind, RealtimeService } from '@services/realtime.service';

interface RealtimeRegistration extends Required<RealtimeRefreshOptions> {
    timer: ReturnType<typeof setTimeout> | null;
    pending: { siteId: string; kinds: Set<RealtimeKind> } | null;
}

export interface RealtimeRefreshOptions {
    siteId: () => string | null;
    kinds: readonly RealtimeKind[];
    refresh: (kinds: ReadonlySet<RealtimeKind>) => void;
    enabled?: () => boolean;
    debounceMs?: number;
    /** Use a fixed window for consumers that coalesce invalidations while fetching. */
    refreshDuringBursts?: boolean;
}

export interface RealtimeRefreshSignalOptions extends Omit<RealtimeRefreshOptions, 'refresh'> {
    signal: WritableSignal<number>;
}

const FALLBACK_REFRESH_MS = 30000;
const DEFAULT_DEBOUNCE_MS = 500;

export function refreshWhenIdle(key: Signal<number>, pending: () => boolean, refresh: () => void): void {
    let lastRefresh = 0;
    effect(() => {
        const next = key();
        if (next === lastRefresh || pending()) return;
        lastRefresh = next;
        untracked(refresh);
    });
}

@Service()
export class RealtimeRefreshCoordinator {
    private readonly realtime = inject(RealtimeService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly document = inject(DOCUMENT);
    private readonly registrations = new Set<RealtimeRegistration>();
    private readonly fallbackTimer = setInterval(() => this.runFallbackRefresh(), FALLBACK_REFRESH_MS);

    constructor() {
        this.realtime.events$.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((event) => this.handleEvent(event));
        const restore = () => {
            if (!this.isDocumentVisible()) return;
            for (const registration of this.registrations) {
                if (registration.pending && registration.timer === null) this.flush(registration);
            }
        };
        this.document.addEventListener('visibilitychange', restore);
        this.destroyRef.onDestroy(() => {
            this.document.removeEventListener('visibilitychange', restore);
            clearInterval(this.fallbackTimer);
            for (const registration of this.registrations) {
                this.clearRegistrationTimer(registration);
            }
            this.registrations.clear();
        });
    }

    register(options: RealtimeRefreshOptions): () => void {
        const registration: RealtimeRegistration = {
            siteId: options.siteId,
            kinds: options.kinds,
            refresh: options.refresh,
            enabled: options.enabled ?? (() => true),
            debounceMs: options.debounceMs ?? DEFAULT_DEBOUNCE_MS,
            refreshDuringBursts: options.refreshDuringBursts ?? false,
            pending: null,
            timer: null
        };
        this.registrations.add(registration);
        return () => {
            this.clearRegistrationTimer(registration);
            this.registrations.delete(registration);
        };
    }

    registerUntilDestroyed(destroyRef: DestroyRef, options: RealtimeRefreshOptions): void {
        const unregister = this.register(options);
        destroyRef.onDestroy(unregister);
    }

    registerSignal(options: RealtimeRefreshSignalOptions): () => void {
        return this.register({
            ...options,
            refresh: () => options.signal.update((key) => key + 1)
        });
    }

    registerSignalUntilDestroyed(destroyRef: DestroyRef, options: RealtimeRefreshSignalOptions): void {
        const unregister = this.registerSignal(options);
        destroyRef.onDestroy(unregister);
    }

    private handleEvent(event: RealtimeEvent): void {
        for (const registration of this.registrations) {
            if (!this.shouldRefresh(registration, event)) continue;
            this.scheduleRefresh(registration, event.type === 'analytics.resync' ? registration.kinds : event.kinds);
        }
    }

    private shouldRefresh(registration: RealtimeRegistration, event: RealtimeEvent): boolean {
        if (!registration.enabled()) return false;
        if (registration.siteId() !== event.site_id) return false;
        if (event.type === 'analytics.resync') return true;
        return registration.kinds.some((kind) => event.kinds.includes(kind));
    }

    private scheduleRefresh(registration: RealtimeRegistration, kinds: readonly RealtimeKind[]): void {
        const siteId = registration.siteId();
        if (!siteId) return;
        if (registration.pending?.siteId !== siteId) registration.pending = { siteId, kinds: new Set() };
        for (const kind of kinds) registration.pending.kinds.add(kind);
        if (!this.isDocumentVisible()) return;
        if (registration.refreshDuringBursts && registration.timer !== null) return;
        this.clearRegistrationTimer(registration);
        registration.timer = setTimeout(() => {
            registration.timer = null;
            this.flush(registration);
        }, registration.debounceMs);
    }

    private flush(registration: RealtimeRegistration): void {
        if (!this.isDocumentVisible()) return;
        const pending = registration.pending;
        registration.pending = null;
        if (pending && registration.enabled() && registration.siteId() === pending.siteId) registration.refresh(pending.kinds);
    }

    private runFallbackRefresh(): void {
        if (this.realtime.isOpen()) return;
        const activeSiteId = this.realtime.activeSiteId();
        if (!activeSiteId) return;
        for (const registration of this.registrations) {
            if (registration.enabled() && registration.siteId() === activeSiteId) {
                this.scheduleRefresh(registration, registration.kinds);
            }
        }
    }

    private clearRegistrationTimer(registration: RealtimeRegistration): void {
        if (registration.timer) {
            clearTimeout(registration.timer);
            registration.timer = null;
        }
    }

    private isDocumentVisible(): boolean {
        return this.document.visibilityState !== 'hidden';
    }
}
