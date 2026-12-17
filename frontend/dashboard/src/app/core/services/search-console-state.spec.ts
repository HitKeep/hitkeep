import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { of, Subject } from 'rxjs';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { GoogleSearchConsoleService, GoogleSearchConsoleSiteMapping } from './google-search-console.service';
import { injectSearchConsoleMapping, SearchConsoleScope, syncFailureKey } from './search-console-state';

describe('Search Console mapping lifecycle', () => {
    const scope: SearchConsoleScope = {
        site: { id: 'site', user_id: 'user', domain: 'example.test', created_at: '2026-01-01T00:00:00Z' },
        teamId: 'team',
        manageSite: false,
        manageTeam: false
    };
    const initial: GoogleSearchConsoleSiteMapping = { site_id: 'site', team_id: 'team', mapped: true, property_uri: 'sc-domain:example.test', can_manage: false };

    afterEach(() => {
        vi.restoreAllMocks();
        vi.useRealTimers();
    });

    it('polls only pending visible mappings and stops at the deadline even after a visibility change', () => {
        vi.useFakeTimers();
        const hidden = vi.spyOn(document, 'hidden', 'get').mockReturnValue(false);
        const inflight = new Subject<GoogleSearchConsoleSiteMapping>();
        const getSiteMapping = vi.fn().mockReturnValueOnce(of(initial)).mockReturnValueOnce(inflight).mockReturnValue(of(initial));
        TestBed.configureTestingModule({ providers: [{ provide: GoogleSearchConsoleService, useValue: { getSiteMapping } }] });
        const state = TestBed.runInInjectionContext(() => injectSearchConsoleMapping(signal(scope), signal(0), signal(true)));
        TestBed.tick();
        expect(state.pending()).toBe(true);
        vi.advanceTimersByTime(5000);
        expect(inflight.observed).toBe(true);
        hidden.mockReturnValue(true);
        document.dispatchEvent(new Event('visibilitychange'));
        expect(inflight.observed).toBe(false);
        vi.advanceTimersByTime(20000);
        expect(getSiteMapping).toHaveBeenCalledTimes(2);
        hidden.mockReturnValue(false);
        document.dispatchEvent(new Event('visibilitychange'));
        vi.advanceTimersByTime(5000);
        expect(getSiteMapping).toHaveBeenCalledTimes(3);
        vi.advanceTimersByTime(30000);
        const count = getSiteMapping.mock.calls.length;
        vi.advanceTimersByTime(60000);
        expect(getSiteMapping).toHaveBeenCalledTimes(count);
    });

    it('checks the property revision again before a report download, including a reconnect to the same property', async () => {
        const mapped = { ...initial, mapping_revision: 'original' };
        const getSiteMapping = vi
            .fn()
            .mockReturnValueOnce(of(mapped))
            .mockReturnValueOnce(of(mapped))
            .mockReturnValue(of({ ...mapped, mapping_revision: 'new' }));
        TestBed.configureTestingModule({ providers: [{ provide: GoogleSearchConsoleService, useValue: { getSiteMapping } }] });
        const state = TestBed.runInInjectionContext(() => injectSearchConsoleMapping(signal(scope), signal(0), signal(false)));
        TestBed.tick();
        expect(await state.checkExport()).toBe(true);
        expect(await state.checkExport()).toBe(false);
        expect(state.mapping()?.mapping_revision).toBe('new');
    });

    it('rejects another team’s mapping even if the site ID is unchanged', () => {
        const getSiteMapping = vi.fn(() => of({ ...initial, team_id: 'prior-team' }));
        TestBed.configureTestingModule({ providers: [{ provide: GoogleSearchConsoleService, useValue: { getSiteMapping } }] });
        const state = TestBed.runInInjectionContext(() => injectSearchConsoleMapping(signal(scope), signal(0), signal(true)));
        TestBed.tick();
        expect(state.mapping()).toBeNull();
        expect(state.error()).toBe(true);
    });

    it('uses only allowlisted categories for recovery guidance', () => {
        const failed = { state: 'needs_attention', manual: false } as const;
        expect(syncFailureKey({ ...failed, last_error_category: 'invalid_report_request' })).toBe('integration.googleSearchConsole.sync.invalid_report_request');
        expect(syncFailureKey({ ...failed, last_error_category: 'private raw text' })).toBe('integration.googleSearchConsole.sync.unknown');
        expect(syncFailureKey({ ...failed, state: 'succeeded', last_error_category: 'authorization_revoked' })).toBeNull();
    });
});
