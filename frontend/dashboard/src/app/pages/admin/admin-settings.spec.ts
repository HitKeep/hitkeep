import { signal } from '@angular/core';
import { provideHttpClient } from '@angular/common/http';
import { HttpErrorResponse } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { provideRouter } from '@angular/router';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { vi } from 'vitest';

import en from '../../../../public/i18n/en.json';
import nl from '../../../../public/i18n/nl.json';

import { INSTANCE_CAPABILITIES } from '@core/access/capabilities';
import { AccessService } from '@services/access.service';
import { UserProfileService } from '@services/user-profile.service';
import { PermissionService } from '@services/permission.service';
import { AdminSettings } from './admin-settings';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { SiteService } from '@features/sites/services/site.service';
import { TableRowActionItem } from '@components/table-row-actions/table-row-actions';

interface AdminSettingsTestAccess {
    siteActions(site: { id: string; domain: string; user_id: string; created_at: string }): TableRowActionItem[];
    openAddSiteDialog(): void;
    handleDeleteUserError(err: unknown, user: { email: string }): boolean;
    resolveDeleteErrorKey(err: unknown, fallbackKey: string): string;
    confirmDeleteUser(user: { id: string; email: string; instance_role: string; created_at: string }): void;
    confirmDeleteSite(site: { id: string; domain: string; user_id: string; created_at: string }): void;
    deleteUserBlock(): {
        email: string;
        teams: string[];
    } | null;
    deleteUserBlockMessage(): string;
    userActionStatus: {
        set(
            value: {
                severity: 'success' | 'error';
                key: string;
                params?: Record<string, string | number>;
            } | null
        ): void;
    };
    userActionStatusMessage(): string;
    siteActionStatus(): {
        severity: 'success' | 'error';
        key: string;
        params?: Record<string, string | number>;
    } | null;
    siteActionStatusMessage(): string;
    deletingSiteId(): string;
    isRefreshingSpam(): boolean;
    refreshSpamFilter(): void;
    spamActionStatus(): {
        severity: 'success' | 'error';
        key: string;
        params?: Record<string, string | number>;
    } | null;
    spamActionStatusMessage(): string;
    systemDatabase: {
        set(value: { recovery_enabled: boolean; automatic_wal_recovery_enabled: boolean; recovery_bundle_available: boolean; removed_unsafe_indexes: number; checkpoint_interval_min: number }): void;
    };
    isCheckpointingDatabase(): boolean;
    isLoadingDatabaseOverview(): boolean;
    duckdbMemoryRows(): { tag: string; percent: number; share: string; bytes: number }[];
    duckdbMemoryTotalBytes(): number;
    loadSystemDatabase(): void;
    loadSystemIngest(): void;
    loadSystemBackups(refreshReport?: boolean): void;
    loadSystemReport(): void;
    systemReport(): string;
    backupBadge(): { key: string; status: string } | null;
    recentHits(): number | null;
    statusSeverity(status: string): string;
    loadSystemDatabaseOverview(): void;
    checkpointDatabase(): void;
    databaseActionStatus(): {
        severity: 'success' | 'error';
        key: string;
    } | null;
    databaseActionStatusMessage(): string;
    isRunningImportCleanup(): boolean;
    runImportStageCleanup(): void;
    importCleanupActionStatus(): {
        severity: 'success' | 'error';
        key: string;
        params?: Record<string, string | number>;
    } | null;
    importCleanupActionStatusMessage(): string;
    canRunMaintenance(): boolean;
    canViewActivation(): boolean;
    isLoadingSearchConsole(): boolean;
    loadSearchConsoleStatus(): void;
    isLoadingAIStatus(): boolean;
    loadSystemAIStatus(): void;
    systemAIStatus(): {
        status: string;
        enabled: boolean;
        configured: boolean;
        requests_used: number;
        request_limit: number;
        tokens_used: number;
        token_limit: number;
        budget_window_minutes: number;
        budget_exhausted: boolean;
    } | null;
    aiTokenUsageMetric(): string;
    aiRequestUsageMetric(): string;
    aiTokenBudgetPercent(): number;
    aiRequestBudgetPercent(): number;
    aiProviderModelLabel(): string;
    aiSummaryKey(): string;
    systemSearchConsole(): {
        status: string;
        credentials_status: string;
        worker_status: string;
        sync_status: string;
        connected_teams: number;
        mapped_sites: number;
        pending_syncs: number;
        running_syncs: number;
        failed_syncs: number;
        needs_attention_syncs: number;
    } | null;
    searchConsoleSyncIssueCount(): number;
    canDisableUserMfa(): boolean;
    currentUserId: { set(value: string): void };
    users: {
        set(
            value: {
                id: string;
                email: string;
                instance_role: 'owner' | 'admin' | 'user';
                created_at: string;
            }[]
        ): void;
    };
}

describe('AdminSettings', () => {
    let component: AdminSettingsTestAccess;
    let httpMock: HttpTestingController;
    let confirmationServiceMock: {
        confirm: ReturnType<typeof vi.fn>;
    };
    let hasInstanceMock: ReturnType<typeof vi.fn>;
    const permissionServiceMock = {
        isInstanceOwner: signal(false),
        isInstanceAdmin: signal(false),
        permissions: signal(null)
    };

    beforeEach(() => {
        confirmationServiceMock = {
            confirm: vi.fn()
        };
        hasInstanceMock = vi.fn(() => true);

        TestBed.configureTestingModule({
            imports: [
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            admin: {
                                confirmForceDeleteUser: 'Delete {{email}} and archive teams:\n{{teams}}\nDelete sites:\n{{sites}}',
                                deleteUserReviewSite: '{{domain}} (site {{site}}, team {{team}}, owner {{owner}})',
                                errors: {
                                    deleteUserBlockedOwnership: 'Cannot delete {{email}} until ownership is transferred for: {{teams}}.',
                                    deleteSiteFailed: 'Could not delete site {{domain}}.',
                                    deleteForbidden: 'You do not have permission to delete this resource.',
                                    deleteNotFound: 'This resource no longer exists.',
                                    deleteUnavailable: 'Deletion is only available on the active instance node.',
                                    deleteDefaultTeam: 'The default team cannot be deleted.',
                                    deleteTeamNotArchived: 'Archive the team before deleting it.',
                                    deleteTeamHasSites: 'Transfer or delete all sites before deleting this team.'
                                },
                                status: {
                                    deleteUserSuccess: 'Deleted user {{email}}.',
                                    deleteSiteSuccess: 'Deleted site {{domain}}.'
                                },
                                system: {
                                    database: {
                                        checkpointSuccess: 'Database checkpoint completed.',
                                        checkpointFailed: 'Database checkpoint failed.',
                                        statusUnavailable: 'Database status is unavailable while recovery is running or requires operator attention.'
                                    },
                                    spam: {
                                        refreshTriggered: 'Spam filter refreshed.',
                                        refreshFailed: 'Could not refresh the spam filter.'
                                    },
                                    importCleanup: {
                                        runSuccess: 'Cleaned {{files}} staged file(s), freeing {{bytes}}.',
                                        runFailed: 'Could not clean staged import files.'
                                    }
                                }
                            }
                        }
                    },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                {
                    provide: MainLayoutContextService,
                    useFactory: () => ({
                        isAddSiteVisible: signal(false),
                        isContextPending: signal(false),
                        siteService: TestBed.inject(SiteService),
                        onSiteSelected: vi.fn(),
                        openSiteSettings: vi.fn(),
                        openAddSite: vi.fn(),
                        registerPageHeader: () => undefined,
                        clearPageHeader: () => undefined
                    })
                },
                {
                    provide: ConfirmationService,
                    useValue: confirmationServiceMock
                },
                {
                    provide: UserProfileService,
                    useValue: {
                        profile: signal({ id: 'admin-user', email: 'admin@example.com' }),
                        loadProfile: vi.fn()
                    }
                },
                {
                    provide: PermissionService,
                    useValue: permissionServiceMock
                },
                {
                    provide: AccessService,
                    useValue: {
                        hasInstance: hasInstanceMock,
                        canSite: () => true
                    }
                }
            ]
        });

        permissionServiceMock.isInstanceOwner.set(false);
        permissionServiceMock.isInstanceAdmin.set(false);
        permissionServiceMock.permissions.set(null);
        httpMock = TestBed.inject(HttpTestingController);
        component = TestBed.runInInjectionContext(() => new AdminSettings()) as unknown as AdminSettingsTestAccess;
    });

    afterEach(() => {
        httpMock.verify();
    });

    it('offers Settings only for canonical sites and rejects a stale menu during switching', () => {
        const current = { id: 'current', domain: 'current.example.test', user_id: 'owner', created_at: '' };
        const foreign = { ...current, id: 'foreign' };
        const sites = TestBed.inject(SiteService);
        const context = TestBed.inject(MainLayoutContextService);
        sites.applySites([current]);
        expect(component.siteActions(foreign).some((item) => item['icon'] === 'pi pi-cog')).toBe(false);
        expect(component.siteActions(foreign).some((item) => item['icon'] === 'pi pi-trash')).toBe(true);
        const settings = component.siteActions(current).find((item) => item['icon'] === 'pi pi-cog')!;
        settings['command']?.();
        expect(context.onSiteSelected).toHaveBeenCalledWith(current);
        expect(context.openSiteSettings).toHaveBeenCalled();
        vi.mocked(context.onSiteSelected).mockClear();
        vi.mocked(context.openSiteSettings).mockClear();
        (context.isContextPending as unknown as { set(value: boolean): void }).set(true);
        settings['command']?.();
        expect(context.onSiteSelected).not.toHaveBeenCalled();
        sites.applySites([]);
        (context.isContextPending as unknown as { set(value: boolean): void }).set(false);
        settings['command']?.();
        expect(context.openSiteSettings).not.toHaveBeenCalled();
    });

    it('delegates contextual site creation to the guarded owner', () => {
        const context = TestBed.inject(MainLayoutContextService);
        component.openAddSiteDialog();
        expect(context.openAddSite).toHaveBeenCalled();
        expect(context.isAddSiteVisible()).toBe(false);
    });

    it('stores blocking team details for sole-owner delete errors', () => {
        const handled = component.handleDeleteUserError(
            new HttpErrorResponse({
                status: 409,
                error: {
                    status: 'error',
                    code: 'user_owns_teams',
                    message: 'Transfer ownership before deleting this user.',
                    teams: [
                        { id: 'team-1', name: 'Acme' },
                        { id: 'team-2', name: 'Northwind Studio' }
                    ]
                }
            }),
            { email: 'owner@example.com' }
        );

        expect(handled).toBe(true);
        expect(component.deleteUserBlock()).toEqual({
            email: 'owner@example.com',
            teams: ['Acme', 'Northwind Studio']
        });
        expect(component.deleteUserBlockMessage()).toContain('owner@example.com');
        expect(component.deleteUserBlockMessage()).toContain('Acme, Northwind Studio');
    });

    it('requires a second exact review and sends only its hash without retrying changed consequences', () => {
        const user = { id: '11111111-1111-4111-8111-111111111111', email: 'owner@example.test', instance_role: 'user', created_at: '' };
        const team = '22222222-2222-4222-8222-222222222222';
        const site = '33333333-3333-4333-8333-333333333333';
        const review = {
            status: 'error',
            code: 'user_owns_teams',
            message: 'Review',
            consequence_hash: 'a'.repeat(64),
            can_force: true,
            teams: [{ id: team, name: '<b>Reviewed team</b>' }],
            sites: [{ id: site, team_id: team, user_id: user.id, domain: 'review.example.test' }]
        };
        component.confirmDeleteUser(user);
        confirmationServiceMock.confirm.mock.calls.at(-1)![0].accept();
        const initial = httpMock.expectOne(`/api/admin/users/${user.id}`);
        expect(initial.request.body).toBeNull();
        initial.flush(review, { status: 409, statusText: 'Conflict' });
        expect(confirmationServiceMock.confirm).toHaveBeenCalledTimes(2);
        const confirm = confirmationServiceMock.confirm.mock.calls.at(-1)![0];
        expect(confirm.message).toContain('&lt;b&gt;Reviewed team&lt;/b&gt;');
        expect(confirm.message).toContain(site);
        expect(confirm.message).toContain('review.example.test');
        httpMock.expectNone(`/api/admin/users/${user.id}?force=true`);
        confirm.accept();
        const forced = httpMock.expectOne(`/api/admin/users/${user.id}?force=true`);
        expect(forced.request.body).toEqual({ consequence_hash: 'a'.repeat(64) });
        forced.flush({ ...review, code: 'delete_consequences_changed', consequence_hash: 'b'.repeat(64) }, { status: 409, statusText: 'Conflict' });
        expect(confirmationServiceMock.confirm).toHaveBeenCalledTimes(2);
        httpMock.expectNone(`/api/admin/users/${user.id}?force=true`);
    });

    it.each([false, undefined])('does not offer force deletion without an affirmative policy and complete review (%s)', (canForce) => {
        const user = { id: '11111111-1111-4111-8111-111111111111', email: 'owner@example.test', instance_role: 'user', created_at: '' };
        component.confirmDeleteUser(user);
        confirmationServiceMock.confirm.mock.calls.at(-1)![0].accept();
        httpMock
            .expectOne(`/api/admin/users/${user.id}`)
            .flush({ status: 'error', code: 'user_owns_teams', teams: [{ id: 'team-1', name: 'Blocked' }], sites: [], can_force: canForce, consequence_hash: 'a'.repeat(64) }, { status: 409, statusText: 'Conflict' });
        expect(confirmationServiceMock.confirm).toHaveBeenCalledTimes(1);
        httpMock.expectNone(`/api/admin/users/${user.id}?force=true`);
    });

    it('ignores unrelated delete errors', () => {
        const handled = component.handleDeleteUserError(
            new HttpErrorResponse({
                status: 500,
                error: {
                    status: 'error',
                    code: 'unexpected',
                    message: 'Unexpected failure'
                }
            }),
            { email: 'owner@example.com' }
        );

        expect(handled).toBe(false);
        expect(component.deleteUserBlock()).toBeNull();
    });

    it('renders inline admin action feedback messages', () => {
        component.userActionStatus.set({
            severity: 'success',
            key: 'admin.status.deleteUserSuccess',
            params: { email: 'owner@example.com' }
        });

        expect(component.userActionStatusMessage()).toBe('Deleted user owner@example.com.');
    });

    it('maps delete errors to specific in-place messages when the API gives useful context', () => {
        expect(component.resolveDeleteErrorKey(new HttpErrorResponse({ status: 403 }), 'fallback')).toBe('admin.errors.deleteForbidden');
        expect(component.resolveDeleteErrorKey(new HttpErrorResponse({ status: 404 }), 'fallback')).toBe('admin.errors.deleteNotFound');
        expect(component.resolveDeleteErrorKey(new HttpErrorResponse({ status: 503 }), 'fallback')).toBe('admin.errors.deleteUnavailable');
        expect(component.resolveDeleteErrorKey(new HttpErrorResponse({ status: 400, error: 'Default team cannot be deleted.' }), 'fallback')).toBe('admin.errors.deleteDefaultTeam');
        expect(component.resolveDeleteErrorKey(new HttpErrorResponse({ status: 400, error: 'Archive the team before deleting it.' }), 'fallback')).toBe('admin.errors.deleteTeamNotArchived');
        expect(component.resolveDeleteErrorKey(new HttpErrorResponse({ status: 400, error: 'Transfer or delete all sites before deleting this team.' }), 'fallback')).toBe('admin.errors.deleteTeamHasSites');
        expect(component.resolveDeleteErrorKey(new HttpErrorResponse({ status: 500, error: 'Unexpected failure' }), 'fallback')).toBe('fallback');
    });

    it('shows in-place success feedback after deleting a site', () => {
        confirmationServiceMock.confirm.mockImplementation((options: { accept?: () => void }) => options.accept?.());

        component.confirmDeleteSite({
            id: 'site-1',
            domain: 'example.com',
            user_id: 'user-1',
            created_at: '2026-03-10T00:00:00Z'
        });

        expect(component.deletingSiteId()).toBe('site-1');
        const deleteRequest = httpMock.expectOne('/api/admin/sites/site-1');
        expect(deleteRequest.request.method).toBe('DELETE');
        deleteRequest.flush({ status: 'ok' });

        const reloadRequest = httpMock.expectOne('/api/admin/sites');
        reloadRequest.flush([]);

        expect(component.deletingSiteId()).toBe('');
        expect(component.siteActionStatus()).toEqual({
            severity: 'success',
            key: 'admin.status.deleteSiteSuccess',
            params: { domain: 'example.com' }
        });
        expect(component.siteActionStatusMessage()).toBe('Deleted site example.com.');
    });

    it('shows in-place error feedback when deleting a site fails', () => {
        const consoleSpy = vi.spyOn(console, 'error').mockImplementation(() => undefined);
        confirmationServiceMock.confirm.mockImplementation((options: { accept?: () => void }) => options.accept?.());

        component.confirmDeleteSite({
            id: 'site-1',
            domain: 'example.com',
            user_id: 'user-1',
            created_at: '2026-03-10T00:00:00Z'
        });

        const deleteRequest = httpMock.expectOne('/api/admin/sites/site-1');
        deleteRequest.flush('Failed to delete site', { status: 500, statusText: 'Server Error' });

        expect(component.deletingSiteId()).toBe('');
        expect(component.siteActionStatus()).toEqual({
            severity: 'error',
            key: 'admin.errors.deleteSiteFailed',
            params: { domain: 'example.com' }
        });
        expect(component.siteActionStatusMessage()).toBe('Could not delete site example.com.');

        consoleSpy.mockRestore();
    });

    it('shows in-place success feedback after refreshing the spam filter', () => {
        component.refreshSpamFilter();

        expect(component.isRefreshingSpam()).toBe(true);
        const refreshRequest = httpMock.expectOne('/api/admin/system/spam-filter/refresh');
        expect(refreshRequest.request.method).toBe('POST');
        refreshRequest.flush({ status: 'ok', message: 'refreshed' });

        const reloadRequest = httpMock.expectOne('/api/admin/system/spam-filter');
        reloadRequest.flush({
            db_path: '/tmp/spam-filter.json',
            rule_count: 10,
            auto_update: true
        });

        expect(component.isRefreshingSpam()).toBe(false);
        expect(component.spamActionStatus()).toEqual({
            severity: 'success',
            key: 'admin.system.spam.refreshTriggered'
        });
        expect(component.spamActionStatusMessage()).toBe('Spam filter refreshed.');
    });

    it('distinguishes measured zero traffic, unavailable counts and an overdue backup', () => {
        component.loadSystemIngest();
        httpMock.expectOne('/api/admin/system/ingest').flush({ counts_available: true, recent_hits: 0 });
        expect(component.recentHits()).toBe(0);
        component.loadSystemIngest();
        httpMock.expectOne('/api/admin/system/ingest').flush({ counts_available: false, recent_hits: 0 });
        expect(component.recentHits()).toBeNull();
        expect(component.statusSeverity('overdue')).toBe('danger');
        expect(component.statusSeverity('current')).toBe('success');
    });

    it('flags the latest failed backup separately from snapshot age and previous failures', () => {
        const refresh = (status: Record<string, unknown>) => {
            component.loadSystemBackups();
            httpMock.expectOne('/api/admin/system/backups').flush({ enabled: true, interval_min: 15, retention: 4, recent_failures: 0, ...status });
            return component.backupBadge();
        };
        const success = { freshness: 'current', last_backup: '2026-05-03T12:00:00.000001Z' };
        const failure = { last_failed_at: '2026-05-03T12:00:00.000002Z', recent_failures: 1, last_error: 'export: network' };
        const failed = { key: 'admin.system.backups.backupFailed', status: 'failed' };
        expect(refresh(success)?.status).toBe('current');
        expect(refresh({ ...success, ...failure })).toEqual(failed);
        expect(refresh({ freshness: 'pending', ...failure })).toEqual(failed);
        expect(refresh({ ...success, ...failure, freshness: 'overdue' })?.status).toBe('overdue');
        expect(refresh({ ...success, freshness: 'unknown' })?.status).toBe('unknown');
        expect(refresh({ ...success, last_backup: '2026-05-03T12:00:00.000003Z', last_failed_at: failure.last_failed_at, recent_failures: 1 })?.status).toBe('current');
        expect(refresh({ freshness: 'pending' })?.status).toBe('pending');
        expect(refresh({ enabled: false, freshness: 'disabled' })?.status).toBe('disabled');
        expect(refresh({})?.key).toBe('admin.system.backups.freshness.unknown');

        component.loadSystemBackups();
        httpMock.expectOne('/api/admin/system/backups').flush(null, { status: 503, statusText: 'Unavailable' });
        expect(component.backupBadge()).toBeNull();
    });

    it('invalidates the copied report as soon as an operator refreshes backups', () => {
        component.loadSystemReport();
        httpMock.expectOne('/api/admin/system/report').flush('Previous success');
        component.loadSystemBackups();
        httpMock.expectOne('/api/admin/system/backups').flush({ enabled: true, freshness: 'current' });
        httpMock.expectNone('/api/admin/system/report');

        component.loadSystemBackups(true);
        expect(component.systemReport()).toBe('');
        httpMock.expectNone('/api/admin/system/report');
        httpMock.expectOne('/api/admin/system/backups').flush({ enabled: true, freshness: 'current', last_error: 'export failed' });
        expect(component.backupBadge()?.status).toBe('failed');
        httpMock.expectOne('/api/admin/system/report').flush('Latest backup attempt: failed');
        expect(component.systemReport()).toBe('Latest backup attempt: failed');
    });

    it('cannot copy an older report after an interrupted or failed backup refresh', () => {
        component.loadSystemReport();
        const previous = httpMock.expectOne('/api/admin/system/report');
        component.loadSystemBackups(true);
        expect(previous.cancelled).toBe(true);
        httpMock.expectOne('/api/admin/system/backups').flush(null, { status: 503, statusText: 'Unavailable' });
        expect(component.systemReport()).toBe('');
        httpMock.expectNone('/api/admin/system/report');

        component.loadSystemBackups(true);
        httpMock.expectOne('/api/admin/system/backups').flush({ enabled: true, freshness: 'current' });
        httpMock.expectOne('/api/admin/system/report').flush(null, { status: 503, statusText: 'Unavailable' });
        expect(component.systemReport()).toBe('');
    });

    it('keeps tiny memory categories proportional and groups the smallest allocations', () => {
        component.loadSystemDatabaseOverview();
        httpMock.expectOne('/api/admin/system/database').flush({});
        httpMock.expectOne('/api/admin/system/storage').flush({
            duckdb_memory: [1, 2, 0, 3, 4, 5, 9980, 5].map((memory_bytes, i) => ({ tag: 'group-' + i, memory_bytes }))
        });
        const rows = component.duckdbMemoryRows();
        expect(component.duckdbMemoryTotalBytes()).toBe(10000);
        expect(rows).toHaveLength(6);
        expect(rows[0]).toMatchObject({ tag: 'group-6', share: '99.8%' });
        expect(rows.at(-1)?.bytes).toBe(3);
        expect(rows.at(-1)?.percent).toBeCloseTo(0.03);
        expect(rows.reduce((sum, row) => sum + row.percent, 0)).toBeCloseTo(100);
    });

    it('loads recovery and storage status as one database overview', () => {
        component.loadSystemDatabaseOverview();

        expect(component.isLoadingDatabaseOverview()).toBe(true);

        const statusRequest = httpMock.expectOne('/api/admin/system/database');
        const storageRequest = httpMock.expectOne('/api/admin/system/storage');
        statusRequest.flush({
            recovery_enabled: true,
            automatic_wal_recovery_enabled: false,
            recovery_bundle_available: false,
            removed_unsafe_indexes: 0,
            checkpoint_interval_min: 5
        });
        storageRequest.flush({
            shared_db_path: '/data/hitkeep.db',
            shared_db_bytes: 1024,
            data_path: '/data',
            tenant_db_count: 1,
            tenant_dbs: [{ tenant_id: 'team-1', name: 'Example team', is_default: false, bytes: 2048, path: '/data/tenants/team-1.db' }],
            spam_cache_path: '/data/spam.db',
            backup_path: '/data/backups',
            disk_available_bytes: 4096,
            disk_total_bytes: 8192,
            duckdb_memory: []
        });

        expect(component.isLoadingDatabaseOverview()).toBe(false);
    });

    it('runs a manual database checkpoint and refreshes the database overview', () => {
        component.systemDatabase.set({
            recovery_enabled: true,
            automatic_wal_recovery_enabled: false,
            recovery_bundle_available: false,
            removed_unsafe_indexes: 0,
            checkpoint_interval_min: 5
        });

        component.checkpointDatabase();

        expect(component.isCheckpointingDatabase()).toBe(true);
        const checkpointRequest = httpMock.expectOne('/api/admin/system/database/checkpoint');
        expect(checkpointRequest.request.method).toBe('POST');
        checkpointRequest.flush({ status: 'ok', message: 'completed' });

        const reloadRequest = httpMock.expectOne('/api/admin/system/database');
        const storageRequest = httpMock.expectOne('/api/admin/system/storage');
        reloadRequest.flush({
            recovery_enabled: true,
            automatic_wal_recovery_enabled: false,
            recovery_bundle_available: false,
            removed_unsafe_indexes: 0,
            checkpoint_interval_min: 5,
            last_checkpoint_at: '2026-07-16T12:00:00Z'
        });
        storageRequest.flush({
            shared_db_path: '/data/hitkeep.db',
            shared_db_bytes: 1024,
            data_path: '/data',
            tenant_db_count: 0,
            tenant_dbs: [],
            spam_cache_path: '/data/spam.db',
            backup_path: '/data/backups',
            disk_available_bytes: 4096,
            disk_total_bytes: 8192,
            duckdb_memory: []
        });

        expect(component.isCheckpointingDatabase()).toBe(false);
        expect(component.databaseActionStatus()).toEqual({
            severity: 'success',
            key: 'admin.system.database.checkpointSuccess'
        });
        expect(component.databaseActionStatusMessage()).toBe('Database checkpoint completed.');
    });

    it('shows an unavailable state when database status cannot be loaded', () => {
        component.loadSystemDatabase();

        const request = httpMock.expectOne('/api/admin/system/database');
        request.flush('recovering', { status: 503, statusText: 'Service Unavailable' });

        expect(component.databaseActionStatus()).toEqual({
            severity: 'error',
            key: 'admin.system.database.statusUnavailable'
        });
        expect(component.databaseActionStatusMessage()).toBe('Database status is unavailable while recovery is running or requires operator attention.');
    });

    it('shows in-place error feedback when refreshing the spam filter fails', () => {
        component.refreshSpamFilter();

        const refreshRequest = httpMock.expectOne('/api/admin/system/spam-filter/refresh');
        refreshRequest.flush('refresh failed', { status: 500, statusText: 'Server Error' });

        expect(component.isRefreshingSpam()).toBe(false);
        expect(component.spamActionStatus()).toEqual({
            severity: 'error',
            key: 'admin.system.spam.refreshFailed'
        });
        expect(component.spamActionStatusMessage()).toBe('Could not refresh the spam filter.');
    });

    it('shows in-place feedback after running import stage cleanup', () => {
        component.runImportStageCleanup();

        expect(component.isRunningImportCleanup()).toBe(true);
        const runRequest = httpMock.expectOne('/api/admin/system/import-stage-cleanup/run');
        expect(runRequest.request.method).toBe('POST');
        runRequest.flush({
            status: 'ok',
            message: 'completed',
            result: {
                imports_cleaned: 1,
                files_cleaned: 2,
                bytes_cleaned: 2048,
                imports_marked_failed: 1
            }
        });

        const reloadRequest = httpMock.expectOne('/api/admin/system/import-stage-cleanup');
        reloadRequest.flush({
            enabled: true,
            retention_days: 7,
            stale_imports: 0,
            stale_files: 0,
            stale_bytes: 0,
            recent_failures: 0,
            last_cleaned_imports: 1,
            last_cleaned_files: 2,
            last_cleaned_bytes: 2048,
            last_marked_failed: 1
        });

        expect(component.isRunningImportCleanup()).toBe(false);
        expect(component.importCleanupActionStatus()).toEqual({
            severity: 'success',
            key: 'admin.system.importCleanup.runSuccess',
            params: { files: 2, bytes: '2 KB' }
        });
        expect(component.importCleanupActionStatusMessage()).toBe('Cleaned 2 staged file(s), freeing 2 KB.');
    });

    it('shows in-place error feedback when import stage cleanup fails', () => {
        component.runImportStageCleanup();

        const runRequest = httpMock.expectOne('/api/admin/system/import-stage-cleanup/run');
        runRequest.flush('cleanup failed', { status: 500, statusText: 'Server Error' });

        expect(component.isRunningImportCleanup()).toBe(false);
        expect(component.importCleanupActionStatus()).toEqual({
            severity: 'error',
            key: 'admin.system.importCleanup.runFailed'
        });
        expect(component.importCleanupActionStatusMessage()).toBe('Could not clean staged import files.');
    });

    it('does not call maintenance endpoints without run-maintenance capability', () => {
        hasInstanceMock.mockImplementation((capability: string) => capability !== INSTANCE_CAPABILITIES.runMaintenance);

        expect(component.canRunMaintenance()).toBe(false);

        component.refreshSpamFilter();
        component.runImportStageCleanup();

        httpMock.expectNone('/api/admin/system/spam-filter/refresh');
        httpMock.expectNone('/api/admin/system/import-stage-cleanup/run');
    });

    it('loads Search Console system status for the runtime console', () => {
        component.loadSearchConsoleStatus();

        expect(component.isLoadingSearchConsole()).toBe(true);
        const request = httpMock.expectOne('/api/admin/system/search-console');
        expect(request.request.method).toBe('GET');
        request.flush({
            status: 'needs_attention',
            credentials_status: 'configured',
            worker_status: 'enabled',
            sync_status: 'needs_attention',
            connected_teams: 1,
            mapped_sites: 2,
            pending_syncs: 1,
            running_syncs: 0,
            failed_syncs: 1,
            needs_attention_syncs: 2
        });

        expect(component.isLoadingSearchConsole()).toBe(false);
        expect(component.systemSearchConsole()?.status).toBe('needs_attention');
        expect(component.searchConsoleSyncIssueCount()).toBe(3);
    });

    it('loads AI system status with token usage for the runtime console', () => {
        component.loadSystemAIStatus();

        expect(component.isLoadingAIStatus()).toBe(true);
        const request = httpMock.expectOne('/api/admin/system/ai');
        expect(request.request.method).toBe('GET');
        request.flush({
            status: 'configured',
            enabled: true,
            configured: true,
            config_mode: 'cloud_managed',
            provider: 'bedrock',
            model: 'amazon.nova-lite-v1:0',
            base_url_configured: false,
            requests_used: 7,
            request_limit: 100,
            tokens_used: 12345,
            token_limit: 100000,
            budget_window_minutes: 1440,
            budget_exhausted: false
        });

        expect(component.isLoadingAIStatus()).toBe(false);
        expect(component.systemAIStatus()?.tokens_used).toBe(12345);
        expect(component.systemAIStatus()?.token_limit).toBe(100000);
        expect(component.aiTokenUsageMetric()).toBe('12,345 / 100,000');
        expect(component.aiRequestUsageMetric()).toBe('7 / 100');
        expect(component.aiTokenBudgetPercent()).toBe(12);
        expect(component.aiRequestBudgetPercent()).toBe(7);
        expect(component.aiProviderModelLabel()).toBe('bedrock / amazon.nova-lite-v1:0');
        expect(component.aiSummaryKey()).toBe('ready');
    });

    it('allows MFA recovery actions when the current user is an instance owner', () => {
        permissionServiceMock.isInstanceOwner.set(true);

        expect(component.canDisableUserMfa()).toBe(true);
    });

    it('falls back to the loaded current user role for MFA recovery actions', () => {
        component.currentUserId.set('owner-user');
        component.users.set([
            {
                id: 'owner-user',
                email: 'owner@example.com',
                instance_role: 'owner',
                created_at: '2026-03-10T00:00:00Z'
            }
        ]);

        expect(component.canDisableUserMfa()).toBe(true);
    });

    it('uses view-activation capability instead of owner role for activation visibility', () => {
        hasInstanceMock.mockImplementation((capability: string) => capability === INSTANCE_CAPABILITIES.viewActivation);
        permissionServiceMock.isInstanceOwner.set(false);

        expect(component.canViewActivation()).toBe(true);
    });
});

describe('AdminSettings rendered system status', () => {
    let httpMock: HttpTestingController;
    const renderedPermissionServiceMock = {
        isInstanceOwner: signal(false),
        isInstanceAdmin: signal(false),
        permissions: signal(null)
    };

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [
                AdminSettings,
                TranslocoTestingModule.forRoot({
                    langs: { en, nl },
                    preloadLangs: true,
                    translocoConfig: { availableLangs: ['en', 'nl'], defaultLang: 'en', reRenderOnLangChange: true }
                })
            ],
            providers: [
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                {
                    provide: MainLayoutContextService,
                    useValue: {
                        isAddSiteVisible: signal(false),
                        registerPageHeader: () => undefined,
                        clearPageHeader: () => undefined
                    }
                },
                {
                    provide: UserProfileService,
                    useValue: {
                        profile: signal({ id: 'admin-user', email: 'admin@example.com' }),
                        loadProfile: vi.fn()
                    }
                },
                {
                    provide: PermissionService,
                    useValue: renderedPermissionServiceMock
                },
                {
                    provide: AccessService,
                    useValue: {
                        hasInstance: vi.fn(() => true)
                    }
                }
            ]
        });

        renderedPermissionServiceMock.isInstanceOwner.set(false);
        renderedPermissionServiceMock.isInstanceAdmin.set(false);
        renderedPermissionServiceMock.permissions.set(null);
        httpMock = TestBed.inject(HttpTestingController);
    });

    afterEach(() => {
        httpMock.verify();
    });

    function flushRuntimeStatusRequests() {
        httpMock.expectOne('/api/admin/system').flush({
            version: 'test',
            runtime_mode: 'local',
            uptime: '1m',
            public_url: 'https://example.com',
            enabled_features: [{ key: 'automatic_backups', enabled: false }],
            config_flags: {}
        });
        httpMock.expectOne('/api/admin/system/health').flush({
            status: 'healthy',
            database: 'ok',
            workers: 'ok',
            is_leader: true
        });
        httpMock.expectOne('/api/admin/system/search-console').flush({
            status: 'degraded',
            credentials_status: 'configured',
            worker_status: 'disabled',
            sync_status: 'running',
            connected_teams: 1,
            mapped_sites: 7,
            pending_syncs: 2,
            running_syncs: 3,
            failed_syncs: 0,
            needs_attention_syncs: 0
        });
        httpMock.expectOne('/api/admin/system/ai').flush({
            status: 'disabled',
            enabled: false,
            configured: false,
            config_mode: 'self_hosted',
            base_url_configured: false,
            requests_used: 0,
            request_limit: 0,
            tokens_used: 0,
            token_limit: 0,
            budget_window_minutes: 1440,
            budget_exhausted: false
        });
        httpMock.expectOne('/api/admin/system/storage').flush({
            shared_db_path: '/tmp/hitkeep.db',
            shared_db_bytes: 1024,
            data_path: '/tmp',
            tenant_db_count: 0,
            tenant_dbs: [],
            spam_cache_path: '/tmp/spam-filter.json',
            backup_path: '/tmp/backups',
            disk_available_bytes: 1024,
            disk_total_bytes: 2048
        });
        httpMock.expectOne('/api/admin/system/ingest').flush({
            counts_available: true,
            recent_hits: 0,
            recent_events: 0,
            recent_rejections: 0,
            recent_spam: 0,
            hits_per_second: 0
        });
        httpMock.expectOne('/api/admin/system/report').flush('# HitKeep System Report');
    }

    it('labels disabled backups and queued or running Search Console syncs in Dutch', () => {
        const fixture = TestBed.createComponent(AdminSettings);
        fixture.detectChanges();
        flushRuntimeStatusRequests();
        fixture.detectChanges();
        const card = fixture.nativeElement.querySelector('[aria-labelledby="runtime-search-console-title"]') as HTMLElement;
        const valueFor = (label: string) => {
            const field = Array.from(card.querySelectorAll('dt, .admin-metric span')).find((item) => item.textContent?.trim() === label);
            return field?.nextElementSibling?.textContent?.trim();
        };
        const backupStatus = () => fixture.nativeElement.querySelector('[aria-labelledby="runtime-features-title"] .admin-feature p-tag')?.textContent?.trim();
        expect(backupStatus()).toBe('Disabled');
        expect(valueFor('Queued or running')).toBe('5');

        TestBed.inject(TranslocoService).setActiveLang('nl');
        fixture.detectChanges();
        expect(backupStatus()).toBe('Uitgeschakeld');
        expect(valueFor('In de wachtrij of bezig')).toBe('5');
        expect(valueFor('Gekoppelde sites')).toBe('7');
        expect(valueFor('Achtergrondproces')).toBe('Uitgeschakeld');
        expect(valueFor('Synchronisatie')).toBe('Bezig');
    });

    it('shows public IP2Location attribution on the runtime status card', () => {
        const fixture = TestBed.createComponent(AdminSettings);

        fixture.detectChanges();
        flushRuntimeStatusRequests();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('HitKeep uses the IP2Location LITE database for IP geolocation.');
        const link = fixture.nativeElement.querySelector('a[href="https://www.ip2location.com"]');
        expect(link?.textContent?.trim()).toBe('IP2Location');
        expect(link?.getAttribute('target')).toBe('_blank');
        expect(link?.getAttribute('rel')).toContain('noopener');
    });
});
