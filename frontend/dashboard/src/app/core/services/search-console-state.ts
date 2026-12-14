import { DOCUMENT } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { computed, effect, inject, linkedSignal, Signal, signal, untracked } from '@angular/core';
import { distinctUntilChanged, EMPTY, exhaustMap, firstValueFrom, fromEvent, map, startWith, switchMap, takeUntil, timeout, timer } from 'rxjs';
import { SITE_CAPABILITIES, TEAM_CAPABILITIES } from '@core/access/capabilities';
import type { Site } from '@models/analytics.types';
import type { FilterRule } from '@core/analytics/filter-rules';
import { SiteService } from '@features/sites/services/site.service';
import { AccessService } from './access.service';
import { GoogleSearchConsoleService, GoogleSearchConsoleSiteMapping, GoogleSearchConsoleSyncStatus } from './google-search-console.service';
import { ShareService } from './share.service';
import { TeamService } from './team.service';

export function supportsSearchConsoleFilters(rules: readonly FilterRule[]): boolean {
    return rules.every((f) => (f.operator ?? 'eq') === 'eq' && ['path', 'device', 'country'].includes(f.type)) && new Set(rules.map((f) => f.type)).size === rules.length;
}

export interface SearchConsoleScope {
    site: Site;
    teamId: string;
    manageSite: boolean;
    manageTeam: boolean;
}

export function injectSearchConsoleScope(): Signal<SearchConsoleScope | null> {
    const teams = inject(TeamService);
    const sites = inject(SiteService);
    const access = inject(AccessService);
    const share = inject(ShareService);
    return computed(() => {
        const site = sites.activeSite();
        const teamId = teams.activeTeamId();
        const permissions = access.context();
        if (!site || !teamId || share.isShareMode() || !permissions || (permissions.active_team_id && permissions.active_team_id !== teamId) || !access.canSite(site.id, SITE_CAPABILITIES.view)) return null;
        return {
            site,
            teamId,
            manageSite: access.canSite(site.id, SITE_CAPABILITIES.manageTeam),
            manageTeam: access.canActiveTeam(TEAM_CAPABILITIES.manageIntegrations)
        };
    });
}

function mappingMatches(scope: SearchConsoleScope, mapping: GoogleSearchConsoleSiteMapping): boolean {
    return mapping.site_id === scope.site.id && mapping.team_id === scope.teamId && (!mapping.mapped || !!mapping.property_uri);
}

export function scopeRejected(error: unknown): boolean {
    return error instanceof HttpErrorResponse && [401, 403, 404, 412].includes(error.status);
}

export function syncFailureKey(status?: GoogleSearchConsoleSyncStatus | null): string | null {
    if (!status || (status.state !== 'failed' && status.state !== 'needs_attention')) return null;
    const category = status.last_error_category ?? '';
    const known = ['quota_limited', 'authorization_revoked', 'token_refresh_failed', 'property_access_lost', 'credentials_invalid', 'credentials_missing', 'api_disabled', 'google_unavailable', 'invalid_report_request'];
    return 'integration.googleSearchConsole.sync.' + (known.includes(category) ? category : 'unknown');
}

// Component-local state. A changed scope invalidates the mapping synchronously,
// including the interval before the old HTTP subscriptions are torn down.
export function injectSearchConsoleMapping(scope: Signal<SearchConsoleScope | null>, refresh: Signal<unknown>, poll: Signal<boolean>, active?: Signal<boolean>) {
    const service = inject(GoogleSearchConsoleService);
    const document = inject(DOCUMENT);
    const mapping = linkedSignal({ source: scope, computation: (): GoogleSearchConsoleSiteMapping | null => null });
    // When returning from Connection, require a fresh mapping before painting
    // the cached widgets. Unmapping or replacing a property must hide them.
    const validated = linkedSignal({ source: () => ({ scope: scope(), active: active?.() }), computation: () => false });
    const loading = signal(false);
    const error = signal(false);
    const pending = computed(() => {
        const state = mapping()?.sync_status?.state;
        return (mapping()?.mapped === true && !state) || state === 'pending' || state === 'running';
    });

    function reject() {
        mapping.set(null);
        error.set(true);
    }

    function receive(current: SearchConsoleScope, value: GoogleSearchConsoleSiteMapping) {
        if (current !== scope()) return;
        if (!mappingMatches(current, value)) return reject();
        mapping.set(value);
        validated.set(true);
        error.set(false);
    }

    function fail(current: SearchConsoleScope, reason: unknown) {
        if (current !== scope()) return;
        if (!validated() || scopeRejected(reason) || (reason instanceof HttpErrorResponse && reason.status === 400)) mapping.set(null);
        error.set(true);
    }

    effect((cleanup) => {
        const current = scope();
        refresh();
        const enabled = !!current && (active?.() ?? true);
        loading.set(enabled);
        error.set(false);
        if (!current || !enabled) return;
        const request = untracked(() =>
            service
                .getSiteMapping(current.site.id)
                .pipe(timeout(30000))
                .subscribe({
                    next: (value) => {
                        receive(current, value);
                        loading.set(false);
                    },
                    error: (reason: unknown) => {
                        fail(current, reason);
                        loading.set(false);
                    }
                })
        );
        cleanup(() => request.unsubscribe());
    });

    // Only pending, visible workspace panels poll. A wall-clock deadline also
    // bounds a hidden tab and cancels an outstanding request when it expires.
    effect((cleanup) => {
        const current = scope();
        if (!current || active?.() === false || !poll() || loading() || error() || !pending()) return;
        const request = fromEvent(document, 'visibilitychange')
            .pipe(
                startWith(null),
                map(() => !document.hidden),
                distinctUntilChanged(),
                switchMap((visible) => (visible ? timer(5000, 5000).pipe(exhaustMap(() => service.getSiteMapping(current.site.id))) : EMPTY)),
                takeUntil(timer(60000))
            )
            .subscribe({
                next: (value) => receive(current, value),
                error: (reason: unknown) => fail(current, reason)
            });
        cleanup(() => request.unsubscribe());
    });

    // A report can stay open after a manager changes or disconnects its property.
    async function checkExport(): Promise<boolean> {
        const current = scope();
        const original = mapping();
        if (!current || !validated() || loading() || error() || !original?.mapped || !original.mapping_revision) return false;
        try {
            const latest = await firstValueFrom(service.getSiteMapping(current.site.id).pipe(timeout(30000)));
            if (scope() !== current || mapping() !== original || !validated() || loading() || error()) return false;
            if (
                !mappingMatches(current, latest) ||
                !latest.mapped ||
                latest.mapping_revision !== original.mapping_revision ||
                latest.property_uri !== original.property_uri ||
                latest.can_manage !== original.can_manage ||
                latest.mapped_at !== original.mapped_at
            ) {
                receive(current, latest);
                return false;
            }
            return !syncFailureKey(latest.sync_status);
        } catch (reason) {
            if (scopeRejected(reason)) fail(current, reason);
            return false;
        }
    }

    return { mapping, loading, validated, error, pending, receive, reject, checkExport };
}
