import { DOCUMENT } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { computed, effect, inject, linkedSignal, signal, untracked } from '@angular/core';
import { fromEvent, Subscription, timeout, timer } from 'rxjs';
import { PacificRange, RefreshStatus, RefreshStep, SearchConsoleExploreService } from '@services/search-console-explore.service';
import { syncFailureKey } from '@services/search-console-state';
import { ExploreTarget, injectExploreReport, validRange } from './explore-report';

function matches(target: ExploreTarget, value: RefreshStatus) {
    return value.site_id === target.site && value.property_uri === target.property && value.scope === target.scope && value.mapping_revision === target.revision;
}

function unfinished(value: RefreshStatus) {
    return value.state === 'pending' || value.state === 'failed';
}

function sameWindow(value: RefreshStatus, range: PacificRange) {
    return value.start_date === range.from && value.end_date === range.to;
}

function eligible(value: RefreshStatus, range: PacificRange) {
    return !value.scheduled && validRange(range, value.max_date, value.min_date) && (!value.next_retry_at || Date.parse(value.next_retry_at) <= Date.now());
}

export function injectExploreRefresh(view: ReturnType<typeof injectExploreReport>) {
    const document = inject(DOCUMENT);
    const api = inject(SearchConsoleExploreService);
    const status = linkedSignal({ source: view.target, computation: (): RefreshStatus | null => null });
    const notice = linkedSignal({ source: view.target, computation: (): string | null => null });
    const running = linkedSignal({ source: view.target, computation: () => false });
    const checking = signal(false);
    const checkKey = signal(0);
    let active: Subscription | undefined;

    function stop(key = 'searchConsole.explore.paused') {
        active?.unsubscribe();
        active = undefined;
        running.set(false);
        notice.set(key);
    }

    function pause() {
        stop();
        // An aborted step may still have committed. Require a fresh status.
        status.set(null);
    }

    function failed(reason: unknown) {
        const code = reason instanceof HttpErrorResponse ? reason.status : 0;
        if (code === 401 || code === 403 || code === 404) {
            stop();
            view.state.reject();
            return;
        }
        const wasRunning = running();
        if (wasRunning && (code === 409 || (code === 412 && reason instanceof HttpErrorResponse && reason.error?.code === 'stale_generation'))) {
            stop('searchConsole.explore.changed');
            status.set(null);
            checkKey.update((key) => key + 1);
            view.reload();
            return;
        }
        stop(code === 412 ? 'searchConsole.explore.disconnected' : wasRunning ? 'searchConsole.explore.interrupted' : 'integration.googleSearchConsole.errors.load');
        status.set(null);
        if (wasRunning) view.reload();
    }

    function check() {
        if (running() || checking()) return;
        notice.set(null);
        checkKey.update((key) => key + 1);
        view.reload();
    }

    // Automatic reads are local. Only start() below can create a write chain.
    effect((cleanup) => {
        const target = view.target();
        checkKey();
        // A tab reopened after Pacific midnight may have a new eligible day.
        view.latestDay();
        checking.set(false);
        if (!target?.manager) return;
        checking.set(true);
        const request = untracked(() =>
            api
                .status(target.site, target.scope)
                .pipe(timeout(30000))
                .subscribe({
                    next: (value) => {
                        if (view.target() !== target) return;
                        checking.set(false);
                        if (!matches(target, value)) {
                            view.state.reject();
                            return;
                        }
                        status.set(value);
                    },
                    error: (reason: unknown) => {
                        if (view.target() !== target) return;
                        checking.set(false);
                        failed(reason);
                    }
                })
        );
        cleanup(() => {
            request.unsubscribe();
            active?.unsubscribe();
            active = undefined;
        });
    });

    const pending = computed(() => {
        const value = status();
        return value && unfinished(value) ? value : null;
    });
    const resume = computed(() => {
        const value = pending();
        return !!value && sameWindow(value, view.range());
    });
    const inBounds = computed(() => {
        const value = status();
        return !!value && validRange(view.range(), value.max_date, value.min_date);
    });
    const failure = computed(() => {
        const value = status();
        return value?.state === 'failed' ? syncFailureKey({ state: 'failed', manual: true, last_error_category: value.error_category }) : null;
    });
    const waiting = signal(false);
    effect((cleanup) => {
        const retry = status()?.next_retry_at;
        const remaining = retry ? Date.parse(retry) - Date.now() : 0;
        waiting.set(remaining > 0);
        if (remaining > 0) {
            const alarm = timer(remaining).subscribe(() => waiting.set(false));
            cleanup(() => alarm.unsubscribe());
        }
    });

    function start() {
        const target = view.target();
        const known = status();
        const range = view.range();
        if (!target?.manager || !known || running() || checking() || document.hidden || !view.valid() || !eligible(known, range)) return;
        const chain = new Subscription();
        active = chain;
        running.set(true);
        notice.set(null);
        const deadline = Date.now() + 60000;
        chain.add(timer(60000).subscribe(pause));
        chain.add(
            fromEvent(document, 'visibilitychange').subscribe(() => {
                if (document.hidden) pause();
            })
        );

        function ready() {
            if (chain.closed || view.target() !== target) return false;
            if (document.hidden || Date.now() >= deadline || view.range() !== range) {
                pause();
                return false;
            }
            return true;
        }

        function onError(reason: unknown) {
            if (ready()) failed(reason);
        }

        const site = target.site;
        const identity = { scope: target.scope, mapping_revision: known.mapping_revision };

        function send(step: RefreshStep) {
            if (!ready()) return;
            chain.add(
                api.refresh(site, step).subscribe({
                    next: (value) => {
                        if (!ready() || !target) return;
                        if (!matches(target, value)) {
                            stop();
                            view.state.reject();
                            return;
                        }
                        if (!sameWindow(value, range) || !value.generation || ('generation' in step && value.generation !== step.generation)) {
                            failed(null);
                            return;
                        }
                        status.set(value);
                        if (value.state === 'succeeded') {
                            stop('searchConsole.explore.success');
                            view.reload();
                        } else if (value.state === 'pending' && eligible(value, range)) {
                            const generation = value.generation;
                            chain.add(timer(300).subscribe(() => send({ ...identity, generation })));
                        } else if (value.state === 'failed') {
                            stop('searchConsole.states.stale');
                        } else {
                            failed(null);
                        }
                    },
                    error: onError
                })
            );
        }

        // Recheck even on Resume. A different generation or new failure may
        // have appeared since selection. Never replace that work silently.
        chain.add(
            api
                .status(site, target.scope)
                .pipe(timeout(30000))
                .subscribe({
                    next: (value) => {
                        if (!ready()) return;
                        if (!matches(target, value)) {
                            stop();
                            view.state.reject();
                            return;
                        }
                        const changed =
                            unfinished(known) !== unfinished(value) || (unfinished(value) && (value.state !== known.state || value.generation !== known.generation || value.start_date !== known.start_date || value.end_date !== known.end_date));
                        status.set(value);
                        if (changed || !eligible(value, range)) {
                            stop('searchConsole.explore.changed');
                            view.reload();
                        } else if (unfinished(value) && sameWindow(value, range)) {
                            if (value.generation) send({ ...identity, generation: value.generation });
                            else failed(null);
                        } else if (value.state === 'idle') {
                            send({ ...identity, start_date: range.from, end_date: range.to });
                        } else if (unfinished(value) && value.generation) {
                            send({ ...identity, start_date: range.from, end_date: range.to, replace_generation: value.generation });
                        } else {
                            failed(null);
                        }
                    },
                    error: onError
                })
        );
    }

    function usePending() {
        const value = pending();
        if (value?.start_date && value.end_date && !running()) view.setRange({ from: value.start_date, to: value.end_date });
    }

    return { status, pending, resume, checking, running, notice, inBounds, waiting, failure, start, pause, check, usePending };
}
