import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, input, OnInit, signal } from '@angular/core';
import { takeUntilDestroyed, toSignal } from '@angular/core/rxjs-interop';

import { DecimalPipe, DOCUMENT } from '@angular/common';
import { FormControl, ReactiveFormsModule, Validators } from '@angular/forms';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { ConfirmDialogModule } from '@openng/optimus-ui/confirmdialog';
import { ButtonModule } from '@openng/optimus-ui/button';
import { SelectModule } from '@openng/optimus-ui/select';
import { TabsModule } from '@openng/optimus-ui/tabs';
import { IconFieldModule } from '@openng/optimus-ui/iconfield';
import { InputIconModule } from '@openng/optimus-ui/inputicon';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';
import { TooltipModule } from '@openng/optimus-ui/tooltip';
import { HttpClient } from '@angular/common/http';
import { HttpErrorResponse } from '@angular/common/http';
import { Router, RouterLink } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { dialogCancelButton, dialogDangerButton, dialogWarnButton } from '@components/dialog-actions/dialog-actions';
import { CopyControl } from '@components/copy-control/copy-control';
import { RelativeDateTime } from '@components/relative-date-time/relative-date-time';
import { SocialProviderIcon } from '@core/components/social-provider-icon/social-provider-icon';
import type { SocialProviderID } from '@services/auth.service';
import { AppTable, AppTableCell, AppTableColumn } from '@components/table/table';
import { TableRowActionItem } from '@components/table-row-actions/table-row-actions';
import { INSTANCE_CAPABILITIES, SITE_CAPABILITIES } from '@core/access/capabilities';
import type { InstanceRole } from '@core/access/capabilities';
import { formatDurationInterval } from '@core/i18n/duration-format';
import { AccessService } from '@services/access.service';
import { PermissionService } from '@services/permission.service';
import { TeamService } from '@services/team.service';
import { UserProfileService } from '@services/user-profile.service';
import { AdminPageFrame } from './components/admin-page-frame';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { AdminItemList, type AdminItemListEntry } from './components/admin-item-list';
import { AdminPanel } from './components/admin-panel';
import { SystemStatusCard } from './components/system-status-card';
import { SystemAudit } from './components/system-audit';
import {
    ActivationStatus,
    AdminSystemService,
    SystemActivationResponse,
    SystemActivationRow,
    SystemFeatureStatus,
    SystemInfo,
    SystemHealth,
    SystemSearchConsoleStatus,
    SystemAIStatus,
    SystemStorage,
    SystemIngestStats,
    SystemBackupStatus,
    SystemDatabaseStatus,
    SystemSpamStatus,
    SystemImportStageCleanupStatus,
    SystemCacheStatus,
    SystemMailStatus
} from '@services/admin-system.service';
import { formatBytes } from '@pages/ai-agents/ai-agents-page.utils';
import { finalize, type Subscription } from 'rxjs';

type AdminStatusTab = 'runtime' | 'operations' | 'activation' | 'audit';
type AdminSettingsTab = 'users' | 'sites' | 'teams';

interface User {
    id: string;
    email: string;
    instance_role: InstanceRole;
    created_at: string;
}

interface Site {
    id: string;
    domain: string;
    user_id: string;
    owner_email?: string;
    created_at: string;
}

interface DeleteUserBlockedResponse {
    consequence_hash?: string;
    can_force?: boolean;
    sites?: { id: string; team_id: string; user_id: string; domain: string }[];
    status: string;
    code: string;
    message: string;
    teams: {
        id: string;
        name: string;
    }[];
}

interface DeleteUserBlockState {
    email: string;
    teams: string[];
}

interface DisableUserMFAResponse {
    status: string;
    totp_disabled: boolean;
    passkeys_deleted: number;
    sessions_invalidated: number;
}

interface AdminTeam {
    id: string;
    name: string;
    is_default: boolean;
    is_archived: boolean;
    member_count: number;
    site_count: number;
    created_at: string;
}

interface StatusState {
    severity: 'success' | 'error';
    key: string;
    params?: Record<string, string | number>;
}

@Component({
    selector: 'app-admin-settings',
    imports: [
        DecimalPipe,
        ReactiveFormsModule,
        RouterLink,
        ConfirmDialogModule,
        ButtonModule,
        SelectModule,
        TabsModule,
        IconFieldModule,
        InputIconModule,
        InputTextModule,
        MessageModule,
        TagModule,
        TooltipModule,
        AdminPageFrame,
        AdminItemList,
        AdminPanel,
        SystemStatusCard,
        SystemAudit,
        CopyControl,
        RelativeDateTime,
        SocialProviderIcon,
        AppTable,
        AppTableCell,
        TranslocoPipe
    ],
    templateUrl: './admin-settings.html',
    styleUrl: './admin-settings.css',
    changeDetection: ChangeDetectionStrategy.OnPush,
    providers: [ConfirmationService]
})
export class AdminSettings implements OnInit {
    private http = inject(HttpClient);
    private confirmationService = inject(ConfirmationService);
    private readonly document = inject(DOCUMENT);
    private transloco = inject(TranslocoService);
    private router = inject(Router);
    private destroyRef = inject(DestroyRef);
    private profile = inject(UserProfileService);
    protected perms = inject(PermissionService);
    private access = inject(AccessService);
    private userTeamService = inject(TeamService);
    private system = inject(AdminSystemService);
    private layoutContext = inject(MainLayoutContextService);
    private activeLanguage = toSignal(this.transloco.langChanges$, { initialValue: this.transloco.getActiveLang() });

    protected activeAdminTab = signal<AdminStatusTab>('runtime');
    protected activeSettingsTab = signal<AdminSettingsTab>('users');
    protected readonly adminPage = input<'status' | 'settings'>();
    private loadedRuntime = signal(false);
    private loadedOperations = signal(false);
    private loadedActivation = signal(false);
    private loadedSettings = signal(false);

    // System console data
    protected systemInfo = signal<SystemInfo | null>(null);
    protected systemHealth = signal<SystemHealth | null>(null);
    protected systemSearchConsole = signal<SystemSearchConsoleStatus | null>(null);
    protected systemAIStatus = signal<SystemAIStatus | null>(null);
    protected systemStorage = signal<SystemStorage | null>(null);
    protected systemIngest = signal<SystemIngestStats | null>(null);
    protected systemBackups = signal<SystemBackupStatus | null>(null);
    protected readonly backupBadge = computed(() => {
        const backup = this.systemBackups();
        if (!backup) return null;
        const freshness = backup.freshness ?? 'unknown';
        // A later failure leaves the previous snapshot current. A successful retry clears last_error but retains the failure counter.
        if (backup.enabled && backup.last_error && (freshness === 'current' || freshness === 'pending')) {
            return { key: 'admin.system.backups.backupFailed', status: 'failed' };
        }
        return { key: 'admin.system.backups.freshness.' + freshness, status: freshness };
    });
    protected systemDatabase = signal<SystemDatabaseStatus | null>(null);
    protected systemSpam = signal<SystemSpamStatus | null>(null);
    protected systemImportCleanup = signal<SystemImportStageCleanupStatus | null>(null);
    protected systemCaches = signal<SystemCacheStatus | null>(null);
    protected systemMail = signal<SystemMailStatus | null>(null);
    protected systemActivation = signal<SystemActivationResponse | null>(null);
    protected systemReport = signal<string>('');
    private reportRequest?: Subscription;

    protected isLoadingSystem = signal(false);
    protected isLoadingHealth = signal(false);
    protected isLoadingSearchConsole = signal(false);
    protected isLoadingAIStatus = signal(false);
    protected isLoadingStorage = signal(false);
    protected isLoadingIngest = signal(false);
    protected isLoadingBackups = signal(false);
    protected isLoadingDatabase = signal(false);
    protected isLoadingSpam = signal(false);
    protected isLoadingImportCleanup = signal(false);
    protected isLoadingCaches = signal(false);
    protected isLoadingMail = signal(false);
    protected isLoadingActivation = signal(false);
    protected isCheckpointingDatabase = signal(false);
    protected isRefreshingSpam = signal(false);
    protected isRunningImportCleanup = signal(false);
    protected isTestingMail = signal(false);
    protected activationStatusFilter = signal('');
    protected activationTeamFilter = signal('');
    protected activationDomainFilter = signal('');
    protected activationCopyStatus = signal<'idle' | 'success' | 'error'>('idle');
    protected openingActivationTeamId = signal('');
    protected activationStatusControl = new FormControl<ActivationStatus | ''>('', { nonNullable: true });
    private activationCopyResetTimer: ReturnType<typeof setTimeout> | null = null;
    private activationRequestID = 0;

    protected databaseActionStatus = signal<StatusState | null>(null);
    protected spamActionStatus = signal<StatusState | null>(null);
    protected importCleanupActionStatus = signal<StatusState | null>(null);
    protected mailTestResult = signal<{ severity: 'success' | 'error'; message: string } | null>(null);
    protected mailTestRecipient = new FormControl('', { nonNullable: true, validators: [Validators.required, Validators.email, Validators.maxLength(320)] });

    protected readonly cacheRows = computed(() => {
        this.activeLanguage();
        const caches = this.systemCaches();
        if (!caches) return [];
        return [
            {
                name: this.transloco.translate('admin.system.caches.permissions'),
                size: caches.permissions_cache.size,
                maxSize: caches.permissions_cache.max_size,
                ttl: caches.permissions_cache.ttl,
                pressure: this.cachePressure(caches.permissions_cache.size, caches.permissions_cache.max_size)
            },
            {
                name: this.transloco.translate('admin.system.caches.apiClients'),
                size: caches.api_client_cache.size,
                maxSize: caches.api_client_cache.max_size,
                ttl: caches.api_client_cache.ttl,
                pressure: this.cachePressure(caches.api_client_cache.size, caches.api_client_cache.max_size)
            },
            {
                name: this.transloco.translate('admin.system.caches.rateLimiter'),
                size: caches.rate_limiter_cache.size,
                maxSize: caches.rate_limiter_cache.max_size,
                ttl: caches.rate_limiter_cache.ttl,
                pressure: this.cachePressure(caches.rate_limiter_cache.size, caches.rate_limiter_cache.max_size)
            }
        ];
    });
    protected readonly enabledFeatureRows = computed(() => {
        this.activeLanguage();
        const info = this.systemInfo();
        if (!info) return [];

        return (info.enabled_features ?? [])
            .filter((feature) => feature.key !== 'mcp' && feature.key !== 'mcp_docs')
            .map((feature) => ({
                label: this.featureLabel(feature),
                detail: this.featureDetail(feature),
                value: this.transloco.translate(feature.enabled ? 'common.enabled' : 'common.disabled'),
                enabled: feature.enabled,
                socialProvider: this.featureSocialProvider(feature.key),
                iconSrc: this.featureIconSrc(feature)
            }));
    });

    protected aiProviderIconSrc(provider: string | null | undefined): string | null {
        const key = provider?.trim().toLowerCase() ?? '';
        switch (key) {
            case 'openai':
            case 'openai-compatible':
                return 'icons/brands/openai.svg';
            case 'anthropic':
                return 'icons/brands/anthropic.svg';
            case 'google':
            case 'gemini':
                return 'icons/brands/gemini.svg';
            case 'bedrock':
                return 'icons/brands/aws.svg';
            case 'mistral':
                return 'icons/brands/mistral.svg';
            case 'ollama':
                return 'icons/brands/ollama.svg';
            case 'openrouter':
                return 'icons/brands/openrouter.svg';
            case 'deepseek':
                return 'icons/brands/deepseek.svg';
            default:
                return null;
        }
    }

    private featureSocialProvider(key: string): SocialProviderID | null {
        switch (key) {
            case 'social_google':
                return 'google';
            case 'social_github':
                return 'github';
            case 'social_microsoft':
                return 'microsoft';
            case 'social_apple':
                return 'apple';
            default:
                return null;
        }
    }

    private featureIconSrc(feature: SystemFeatureStatus): string | null {
        switch (feature.key) {
            case 'dataforseo':
                return 'icons/brands/dataforseo.png';
            case 'billing':
                return 'icons/brands/stripe.svg';
            case 'mail_delivery':
                return feature.detail?.toLowerCase().includes('resend') ? 'icons/brands/resend.svg' : null;
            default:
                return null;
        }
    }
    protected readonly mcpServerFeature = computed(() => this.findFeature('mcp'));
    protected readonly mcpDocsFeature = computed(() => this.findFeature('mcp_docs'));
    protected readonly mcpEndpoint = computed(() => this.resolvePublicURL(this.mcpServerFeature()?.detail ?? ''));
    protected readonly mcpDocsURL = computed(() => this.mcpDocsFeature()?.detail?.trim() ?? '');
    protected readonly mcpSummaryKey = computed(() => {
        const server = this.mcpServerFeature();
        if (!server) return 'admin.system.mcp.summary.unknown';
        if (!server.enabled) return 'admin.system.mcp.summary.disabled';
        return this.mcpDocsFeature()?.enabled ? 'admin.system.mcp.summary.readyWithDocs' : 'admin.system.mcp.summary.ready';
    });
    protected readonly isManagedCloud = computed(() => {
        const features = this.systemInfo()?.enabled_features ?? [];
        return features.some((feature) => feature.key === 'managed_cloud' && feature.enabled);
    });
    protected readonly diskUsedPercent = computed(() => {
        const storage = this.systemStorage();
        if (!storage || storage.disk_total_bytes <= 0) return 0;
        const used = Math.max(storage.disk_total_bytes - storage.disk_available_bytes, 0);
        return Math.round((used / storage.disk_total_bytes) * 100);
    });
    protected readonly recentHits = computed(() => {
        const ingest = this.systemIngest();
        return ingest?.counts_available ? ingest.recent_hits : null;
    });
    protected readonly tenantDatabaseItems = computed<readonly AdminItemListEntry[]>(() => {
        this.activeLanguage();
        const sizeLabel = this.transloco.translate('admin.system.storage.columns.size');
        return (this.systemStorage()?.tenant_dbs ?? []).map((database) => ({
            id: database.tenant_id,
            label: database.name,
            description: database.path,
            descriptionMonospace: true,
            copyValue: database.path,
            meta: this.formatBytesValue(database.bytes),
            metaLabel: sizeLabel
        }));
    });
    private readonly memoryUsage = computed(() => (this.systemStorage()?.duckdb_memory ?? []).filter((stat) => Number.isFinite(stat.memory_bytes) && stat.memory_bytes > 0).sort((a, b) => b.memory_bytes - a.memory_bytes));
    protected readonly duckdbMemoryRows = computed(() => {
        const format = new Intl.NumberFormat(this.activeLanguage(), { style: 'percent', maximumSignificantDigits: 3 });
        const stats = this.memoryUsage();
        const total = this.duckdbMemoryTotalBytes();
        if (total === 0) return [];
        const top = stats.slice(0, 5).map((stat, index) => ({
            tag: stat.tag,
            bytes: stat.memory_bytes,
            percent: (stat.memory_bytes / total) * 100,
            share: format.format(stat.memory_bytes / total),
            swatch: index
        }));
        const restBytes = stats.slice(5).reduce((sum, stat) => sum + stat.memory_bytes, 0);
        if (restBytes > 0) {
            top.push({ tag: this.transloco.translate('admin.system.storage.memoryOther'), bytes: restBytes, percent: (restBytes / total) * 100, share: format.format(restBytes / total), swatch: 5 });
        }
        return top;
    });
    protected readonly duckdbMemoryTotalBytes = computed(() => this.memoryUsage().reduce((sum, stat) => sum + stat.memory_bytes, 0));
    protected readonly isLoadingDatabaseOverview = computed(() => this.isLoadingDatabase() || this.isLoadingStorage());
    private static readonly memorySwatchColors = ['var(--p-indigo-500)', 'var(--p-teal-600)', 'var(--p-amber-600)', 'var(--p-blue-500)', 'var(--p-rose-500)', 'var(--p-text-muted-color)'];

    protected memorySwatchColor(index: number): string {
        return AdminSettings.memorySwatchColors[Math.min(index, AdminSettings.memorySwatchColors.length - 1)];
    }
    protected readonly importCleanupActionDisabled = computed(() => {
        const cleanup = this.systemImportCleanup();
        return !this.canRunMaintenance() || !cleanup?.enabled || cleanup.stale_files === 0;
    });
    protected readonly activationRows = computed(() => this.systemActivation()?.rows ?? []);
    protected readonly cacheColumns: AppTableColumn[] = [
        { field: 'name', headerKey: 'admin.system.caches.columns.cache', frozen: true },
        { field: 'size', headerKey: 'admin.system.caches.columns.size', type: 'number', align: 'end' },
        { field: 'maxSize', headerKey: 'admin.system.caches.columns.maxSize', type: 'number', align: 'end' },
        { field: 'ttl', headerKey: 'admin.system.caches.columns.ttl' },
        { field: 'pressure', headerKey: 'admin.system.console.pressure', type: 'number', align: 'end' }
    ];
    protected readonly activationColumns: AppTableColumn<SystemActivationRow>[] = [
        { field: 'site_domain', headerKey: 'common.columns.domain', frozen: true },
        { field: 'team_name', headerKey: 'admin.system.activation.columns.team', type: 'enum', groupable: true },
        {
            field: 'status',
            headerKey: 'common.columns.status',
            type: 'enum',
            groupable: true,
            options: (['waiting', 'live', 'dormant', 'domain_mismatch'] as const).map((status) => ({ value: status, labelKey: `admin.system.activation.status.${status}` }))
        },
        { field: 'last_hit_at', headerKey: 'admin.system.activation.columns.lastHit', type: 'date' },
        { field: 'last_event_at', headerKey: 'admin.system.activation.columns.lastEvent', type: 'date' },
        { field: 'hits_last_24h', headerKey: 'admin.system.activation.columns.hits24h', type: 'number', align: 'end', total: true },
        { field: 'hits_last_7d', headerKey: 'admin.system.activation.columns.hits7d', type: 'number', align: 'end', total: true },
        { field: 'events_last_7d', headerKey: 'admin.system.activation.columns.events7d', type: 'number', align: 'end', total: true }
    ];
    protected readonly activationActionLoading = (row: SystemActivationRow) => this.openingActivationTeamId() === row.team_id;
    protected readonly activationLiveSites = computed(() => this.activationRows().filter((row) => row.status === 'live').length);
    protected readonly activationStatusOptions = computed(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('admin.system.activation.filters.anyStatus'), value: '' },
            { label: this.transloco.translate('admin.system.activation.status.waiting'), value: 'waiting' },
            { label: this.transloco.translate('admin.system.activation.status.live'), value: 'live' },
            { label: this.transloco.translate('admin.system.activation.status.dormant'), value: 'dormant' },
            { label: this.transloco.translate('admin.system.activation.status.domain_mismatch'), value: 'domain_mismatch' }
        ];
    });
    protected readonly runtimeStatusKey = computed(() => {
        const health = this.systemHealth();
        if (this.isLoadingHealth() && !health) {
            return 'admin.system.console.status.loading';
        }
        if (!health) {
            return 'admin.system.console.status.unknown';
        }
        if (health.status === 'healthy' && health.database === 'ok' && health.workers === 'ok') {
            return 'admin.system.console.status.healthy';
        }
        return 'admin.system.console.status.attention';
    });
    protected readonly runtimeStatusSeverity = computed(() => {
        const health = this.systemHealth();
        if (!health) return 'secondary';
        return health.status === 'healthy' && health.database === 'ok' && health.workers === 'ok' ? 'success' : 'warn';
    });
    protected readonly searchConsoleSyncIssueCount = computed(() => {
        const status = this.systemSearchConsole();
        if (!status) return 0;
        return status.failed_syncs + status.needs_attention_syncs;
    });
    protected readonly aiTokenUsageMetric = computed(() => {
        const status = this.systemAIStatus();
        if (!status) return '-';
        return this.formatBudgetUsage(status.tokens_used, status.token_limit);
    });
    protected readonly aiRequestUsageMetric = computed(() => {
        const status = this.systemAIStatus();
        if (!status) return '-';
        return this.formatBudgetUsage(status.requests_used, status.request_limit);
    });
    protected readonly aiTokenBudgetPercent = computed(() => {
        const status = this.systemAIStatus();
        if (!status) return 0;
        return this.budgetPercent(status.tokens_used, status.token_limit);
    });
    protected readonly aiRequestBudgetPercent = computed(() => {
        const status = this.systemAIStatus();
        if (!status) return 0;
        return this.budgetPercent(status.requests_used, status.request_limit);
    });
    protected readonly aiProviderModelLabel = computed(() => {
        const status = this.systemAIStatus();
        if (!status) return '-';
        const provider = status.provider?.trim();
        const model = status.model?.trim();
        if (provider && model) return `${provider} / ${model}`;
        return provider || model || '-';
    });
    protected readonly aiSummaryKey = computed(() => {
        const status = this.systemAIStatus();
        if (!status) return 'unknown';
        if (status.budget_exhausted || status.status === 'budget_exhausted') return 'budgetExhausted';
        if (!status.enabled) return 'disabled';
        if (!status.configured) return 'notConfigured';
        if (status.status === 'needs_attention') return 'needsAttention';
        return 'ready';
    });
    protected readonly pageTitleKey = computed(() => (this.adminPage() === 'settings' ? 'nav.systemSettings' : 'nav.systemStatus'));
    protected readonly isSettingsPage = computed(() => this.adminPage() === 'settings');

    protected users = signal<User[]>([]);
    protected sites = signal<Site[]>([]);
    protected teams = signal<AdminTeam[]>([]);
    protected readonly siteRows = computed(() => this.sites().map((site) => ({ ...site, owner_email: this.siteOwnerEmail(site) })));
    protected readonly teamRows = computed(() => this.teams().map((team) => ({ ...team, status: team.is_default ? 'default' : team.is_archived ? 'archived' : 'active' })));
    protected readonly userColumns = computed<AppTableColumn<User>[]>(() => [
        { field: 'email', headerKey: 'common.columns.email', frozen: true },
        { field: 'instance_role', headerKey: 'common.columns.role', type: 'enum', groupable: true, options: this.roleOptions() },
        { field: 'created_at', headerKey: 'common.columns.created', type: 'date' }
    ]);
    protected readonly siteColumns: AppTableColumn<Site>[] = [
        { field: 'domain', headerKey: 'common.columns.domain', frozen: true },
        { field: 'owner_email', headerKey: 'common.columns.owner', type: 'enum', groupable: true },
        { field: 'created_at', headerKey: 'common.columns.created', type: 'date' }
    ];
    protected readonly teamColumns: AppTableColumn<AdminTeam & { status: string }>[] = [
        { field: 'name', headerKey: 'common.columns.name', frozen: true },
        { field: 'member_count', headerKey: 'common.columns.members', type: 'number', align: 'end' },
        { field: 'site_count', headerKey: 'common.columns.sites', type: 'number', align: 'end' },
        {
            field: 'status',
            headerKey: 'common.columns.status',
            type: 'enum',
            groupable: true,
            options: (['active', 'archived', 'default'] as const).map((status) => ({ value: status, labelKey: `admin.teams.status.${status}` }))
        },
        { field: 'created_at', headerKey: 'common.columns.created', type: 'date', hidden: true }
    ];
    protected readonly userActionLoading = (user: User) => this.isDisablingUser(user) || this.isDeletingUser(user);
    protected readonly siteActionLoading = (site: Site) => this.isDeletingSite(site);
    protected readonly teamActionLoading = (team: AdminTeam) => this.isDeletingTeam(team);
    protected isLoading = signal(false);
    protected isLoadingSites = signal(false);
    protected isLoadingTeams = signal(false);
    protected disablingUserId = signal('');
    protected deletingUserId = signal('');
    protected deletingSiteId = signal('');
    protected deletingTeamId = signal('');
    protected currentUserId = signal<string>('');
    protected roleControls = signal<Record<string, FormControl<InstanceRole>>>({});
    protected planControls = signal<Record<string, FormControl<string>>>({});
    protected deleteUserBlock = signal<DeleteUserBlockState | null>(null);
    protected userMfaStatus = signal<StatusState | null>(null);
    protected userActionStatus = signal<StatusState | null>(null);
    protected siteActionStatus = signal<StatusState | null>(null);
    protected teamActionStatus = signal<StatusState | null>(null);
    protected readonly usersByID = computed(() => new Map(this.users().map((user) => [user.id, user] as const)));
    protected readonly deleteUserBlockMessage = computed(() => {
        const block = this.deleteUserBlock();
        if (!block) {
            return '';
        }

        return this.transloco.translate('admin.errors.deleteUserBlockedOwnership', {
            email: block.email,
            teams: block.teams.join(', ')
        });
    });
    protected readonly userMfaStatusMessage = computed(() => {
        return this.actionStatusMessage(this.userMfaStatus());
    });
    protected readonly databaseActionStatusMessage = computed(() => this.actionStatusMessage(this.databaseActionStatus()));
    protected readonly spamActionStatusMessage = computed(() => this.actionStatusMessage(this.spamActionStatus()));
    protected readonly importCleanupActionStatusMessage = computed(() => this.actionStatusMessage(this.importCleanupActionStatus()));
    protected readonly userActionStatusMessage = computed(() => this.actionStatusMessage(this.userActionStatus()));
    protected readonly siteActionStatusMessage = computed(() => this.actionStatusMessage(this.siteActionStatus()));
    protected readonly teamActionStatusMessage = computed(() => this.actionStatusMessage(this.teamActionStatus()));
    protected readonly canManageExclusions = computed(() => this.access.hasInstance(INSTANCE_CAPABILITIES.manageSiteExclusions));

    protected readonly canManageUsers = computed(() => this.access.hasInstance(INSTANCE_CAPABILITIES.manageUsers));
    protected readonly canRunMaintenance = computed(() => this.access.hasInstance(INSTANCE_CAPABILITIES.runMaintenance));
    protected readonly canViewActivation = computed(() => this.access.hasInstance(INSTANCE_CAPABILITIES.viewActivation));
    protected readonly canDisableUserMfa = computed(() => this.canManageUsers() && (this.perms.isInstanceOwner() || this.usersByID().get(this.currentUserId())?.instance_role === 'owner'));

    protected roleOptions = computed(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('admin.roles.instanceOwner'), value: 'owner' },
            { label: this.transloco.translate('admin.roles.instanceAdmin'), value: 'admin' },
            { label: this.transloco.translate('admin.roles.user'), value: 'user' }
        ];
    });

    // Plan names are shown as-is everywhere else in the app (e.g. the team
    // upgrade dialog's plan_name from entitlements.CloudPlanName()) rather
    // than translated, so these labels intentionally aren't localized either.
    protected planOptions = [
        { label: 'Free', value: 'free' },
        { label: 'Pro', value: 'pro' },
        { label: 'Business', value: 'business' }
    ];

    protected readonly localeTag = computed(() => {
        const lang = this.activeLanguage();
        switch (lang) {
            case 'de':
                return 'de-DE';
            case 'es':
                return 'es-ES';
            case 'fr':
                return 'fr-FR';
            case 'it':
                return 'it-IT';
            default:
                return 'en-US';
        }
    });

    constructor() {
        this.activationStatusControl.valueChanges.pipe(takeUntilDestroyed(this.destroyRef)).subscribe((value) => {
            this.activationStatusFilter.set(value);
        });

        this.destroyRef.onDestroy(() => {
            if (this.activationCopyResetTimer) {
                clearTimeout(this.activationCopyResetTimer);
            }
        });

        effect(() => {
            const profile = this.profile.profile();
            this.currentUserId.set(profile?.id ?? '');
            if (profile?.email && (this.mailTestRecipient.pristine || !this.mailTestRecipient.value)) {
                this.mailTestRecipient.setValue(profile.email, { emitEvent: false });
            }
        });

        effect(() => {
            const currentId = this.currentUserId();
            const users = this.users();
            const controls = this.roleControls();

            for (const user of users) {
                const control = controls[user.id];
                if (!control) continue;

                const shouldDisable = user.id === currentId;
                if (shouldDisable && control.enabled) {
                    control.disable({ emitEvent: false });
                } else if (!shouldDisable && control.disabled) {
                    control.enable({ emitEvent: false });
                }
            }
        });

        effect(() => {
            if (this.isSettingsPage()) {
                this.activeSettingsTab.set('users');
                if (!this.loadedSettings()) {
                    this.loadedSettings.set(true);
                    this.loadUsers();
                    this.loadSites();
                    this.loadTeams();
                }
                return;
            }

            switch (this.activeAdminTab()) {
                case 'runtime':
                    if (!this.loadedRuntime()) {
                        this.loadedRuntime.set(true);
                        this.refreshRuntime();
                    }
                    break;
                case 'operations':
                    if (!this.loadedOperations()) {
                        this.loadedOperations.set(true);
                        this.refreshOperations();
                    }
                    break;
                case 'activation':
                    if (this.canViewActivation() && !this.loadedActivation()) {
                        this.loadedActivation.set(true);
                        this.loadSystemActivation();
                    }
                    break;
            }
        });
    }

    ngOnInit() {
        if (!this.profile.profile()) {
            this.profile
                .loadProfile()
                .pipe(takeUntilDestroyed(this.destroyRef))
                .subscribe({ error: (err) => console.error('Failed to load profile', err) });
        }
    }

    protected loadSystemInfo() {
        this.isLoadingSystem.set(true);
        this.system.getSystem().subscribe({
            next: (info) => {
                this.systemInfo.set(info);
                this.isLoadingSystem.set(false);
            },
            error: () => this.isLoadingSystem.set(false)
        });
    }

    protected loadSystemHealth() {
        this.isLoadingHealth.set(true);
        this.system.getHealth().subscribe({
            next: (h) => {
                this.systemHealth.set(h);
                this.isLoadingHealth.set(false);
            },
            error: () => this.isLoadingHealth.set(false)
        });
    }

    protected loadSearchConsoleStatus() {
        this.isLoadingSearchConsole.set(true);
        this.system
            .getSearchConsole()
            .pipe(finalize(() => this.isLoadingSearchConsole.set(false)))
            .subscribe({
                next: (status) => this.systemSearchConsole.set(status)
            });
    }

    protected loadSystemAIStatus() {
        this.isLoadingAIStatus.set(true);
        this.system
            .getAI()
            .pipe(finalize(() => this.isLoadingAIStatus.set(false)))
            .subscribe({
                next: (status) => this.systemAIStatus.set(status)
            });
    }

    protected loadSystemStorage() {
        this.isLoadingStorage.set(true);
        this.system.getStorage().subscribe({
            next: (s) => {
                this.systemStorage.set(s);
                this.isLoadingStorage.set(false);
            },
            error: () => this.isLoadingStorage.set(false)
        });
    }

    protected loadSystemIngest() {
        this.isLoadingIngest.set(true);
        this.system
            .getIngestStats()
            .pipe(finalize(() => this.isLoadingIngest.set(false)))
            .subscribe({
                next: (s) => this.systemIngest.set(s),
                error: () => this.systemIngest.set(null)
            });
    }

    protected loadSystemBackups(refreshReport = false) {
        if (refreshReport) {
            if (this.isLoadingBackups()) return;
            this.reportRequest?.unsubscribe();
            this.systemReport.set('');
        }
        this.isLoadingBackups.set(true);
        this.system
            .getBackups()
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.isLoadingBackups.set(false))
            )
            .subscribe({
                next: (b) => {
                    this.systemBackups.set(b);
                    if (refreshReport) this.loadSystemReport();
                },
                error: () => this.systemBackups.set(null)
            });
    }

    protected loadSystemDatabase() {
        this.isLoadingDatabase.set(true);
        this.system
            .getDatabase()
            .pipe(finalize(() => this.isLoadingDatabase.set(false)))
            .subscribe({
                next: (status) => {
                    this.systemDatabase.set(status);
                    if (this.databaseActionStatus()?.key === 'admin.system.database.statusUnavailable') {
                        this.databaseActionStatus.set(null);
                    }
                },
                error: () => {
                    this.systemDatabase.set(null);
                    this.databaseActionStatus.set({
                        severity: 'error',
                        key: 'admin.system.database.statusUnavailable'
                    });
                }
            });
    }

    protected loadSystemDatabaseOverview() {
        this.loadSystemDatabase();
        this.loadSystemStorage();
    }

    protected checkpointDatabase() {
        if (!this.canRunMaintenance() || !this.systemDatabase()) {
            return;
        }
        this.isCheckpointingDatabase.set(true);
        this.databaseActionStatus.set(null);
        this.system
            .checkpointDatabase()
            .pipe(finalize(() => this.isCheckpointingDatabase.set(false)))
            .subscribe({
                next: () => {
                    this.databaseActionStatus.set({
                        severity: 'success',
                        key: 'admin.system.database.checkpointSuccess'
                    });
                    this.loadSystemDatabaseOverview();
                },
                error: () => {
                    this.databaseActionStatus.set({
                        severity: 'error',
                        key: 'admin.system.database.checkpointFailed'
                    });
                }
            });
    }

    protected loadSystemSpam() {
        this.isLoadingSpam.set(true);
        this.system
            .getSpamFilter()
            .pipe(finalize(() => this.isLoadingSpam.set(false)))
            .subscribe({
                next: (s) => this.systemSpam.set(s)
            });
    }

    protected loadImportStageCleanup() {
        this.isLoadingImportCleanup.set(true);
        this.system
            .getImportStageCleanup()
            .pipe(finalize(() => this.isLoadingImportCleanup.set(false)))
            .subscribe({
                next: (s) => this.systemImportCleanup.set(s)
            });
    }

    protected loadSystemCaches() {
        this.isLoadingCaches.set(true);
        this.system
            .getCaches()
            .pipe(finalize(() => this.isLoadingCaches.set(false)))
            .subscribe({
                next: (c) => this.systemCaches.set(c)
            });
    }

    protected loadSystemMail() {
        this.isLoadingMail.set(true);
        this.system
            .getMail()
            .pipe(finalize(() => this.isLoadingMail.set(false)))
            .subscribe({
                next: (m) => this.systemMail.set(m)
            });
    }

    protected refreshSpamFilter() {
        if (!this.canRunMaintenance()) {
            return;
        }

        this.isRefreshingSpam.set(true);
        this.spamActionStatus.set(null);
        this.system
            .refreshSpamFilter()
            .pipe(finalize(() => this.isRefreshingSpam.set(false)))
            .subscribe({
                next: () => {
                    this.spamActionStatus.set({
                        severity: 'success',
                        key: 'admin.system.spam.refreshTriggered'
                    });
                    this.loadSystemSpam();
                },
                error: () => {
                    this.spamActionStatus.set({
                        severity: 'error',
                        key: 'admin.system.spam.refreshFailed'
                    });
                }
            });
    }

    protected runImportStageCleanup() {
        if (!this.canRunMaintenance()) {
            return;
        }

        this.isRunningImportCleanup.set(true);
        this.importCleanupActionStatus.set(null);
        this.system
            .runImportStageCleanup()
            .pipe(finalize(() => this.isRunningImportCleanup.set(false)))
            .subscribe({
                next: (res) => {
                    this.importCleanupActionStatus.set({
                        severity: 'success',
                        key: 'admin.system.importCleanup.runSuccess',
                        params: {
                            files: res.result.files_cleaned,
                            bytes: this.formatBytesValue(res.result.bytes_cleaned)
                        }
                    });
                    this.loadImportStageCleanup();
                },
                error: () => {
                    this.importCleanupActionStatus.set({
                        severity: 'error',
                        key: 'admin.system.importCleanup.runFailed'
                    });
                }
            });
    }

    protected testMail() {
        if (!this.canRunMaintenance()) {
            return;
        }

        this.mailTestRecipient.markAsTouched();
        if (this.mailTestRecipient.invalid) {
            this.mailTestResult.set({ severity: 'error', message: this.transloco.translate('admin.system.mail.recipientInvalid') });
            return;
        }

        const recipient = this.mailTestRecipient.value.trim();
        this.isTestingMail.set(true);
        this.mailTestResult.set(null);
        this.system
            .testMail(recipient)
            .pipe(finalize(() => this.isTestingMail.set(false)))
            .subscribe({
                next: (res) => {
                    this.mailTestResult.set({ severity: 'success', message: res.message });
                    this.loadSystemMail();
                },
                error: (err) => {
                    this.mailTestResult.set({ severity: 'error', message: err.error?.message || this.transloco.translate('admin.system.mail.testFailed') });
                }
            });
    }

    protected loadSystemReport() {
        this.reportRequest = this.system
            .getReport()
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (report) => this.systemReport.set(report),
                error: () => this.systemReport.set('')
            });
    }

    protected refreshRuntime() {
        this.loadSystemInfo();
        this.loadSystemHealth();
        this.loadSearchConsoleStatus();
        this.loadSystemAIStatus();
        this.loadSystemStorage();
        this.loadSystemIngest();
        this.loadSystemReport();
    }

    protected refreshOperations() {
        this.loadSystemDatabaseOverview();
        this.loadSystemBackups();
        this.loadSystemSpam();
        this.loadImportStageCleanup();
        this.loadSystemCaches();
        this.loadSystemMail();
    }

    protected loadSystemActivation(offset = 0) {
        if (!this.canViewActivation()) return;
        const requestID = ++this.activationRequestID;
        this.isLoadingActivation.set(true);
        this.system
            .getActivation({
                status: this.activationStatusFilter(),
                team: this.activationTeamFilter(),
                domain: this.activationDomainFilter(),
                limit: this.systemActivation()?.limit ?? 50,
                offset
            })
            .pipe(
                finalize(() => {
                    if (requestID === this.activationRequestID) {
                        this.isLoadingActivation.set(false);
                    }
                }),
                takeUntilDestroyed(this.destroyRef)
            )
            .subscribe({
                next: (activation) => {
                    if (requestID === this.activationRequestID) {
                        this.systemActivation.set(activation);
                        this.planControls.set(
                            activation.rows.reduce<Record<string, FormControl<string>>>((controls, row) => {
                                controls[row.team_id] = new FormControl<string>(row.plan_code || 'free', { nonNullable: true });
                                return controls;
                            }, {})
                        );
                    }
                },
                error: () => {
                    if (requestID === this.activationRequestID) {
                        this.systemActivation.set({ rows: [], total: 0, limit: 50, offset: 0, has_more: false });
                        this.planControls.set({});
                    }
                }
            });
    }

    protected applyActivationFilters() {
        this.loadSystemActivation(0);
    }

    protected clearActivationFilters() {
        this.activationStatusControl.setValue('', { emitEvent: false });
        this.activationStatusFilter.set('');
        this.activationTeamFilter.set('');
        this.activationDomainFilter.set('');
        this.loadSystemActivation(0);
    }

    protected previousActivationOffset(): number {
        const current = this.systemActivation();
        if (!current) return 0;
        return Math.max(current.offset - current.limit, 0);
    }

    protected filterActivationTeam(row: SystemActivationRow) {
        this.activationTeamFilter.set(row.team_name);
        this.loadSystemActivation(0);
    }

    protected copyActivationContext(row: SystemActivationRow) {
        const lines = [
            `Team: ${row.team_name} (${row.team_id})`,
            `Owner: ${row.owner_email || '-'}`,
            `Site: ${row.site_domain} (${row.site_id})`,
            `Status: ${row.status}`,
            `First hit: ${row.first_hit_at || '-'}`,
            `Last hit: ${row.last_hit_at || '-'}`,
            `Last event: ${row.last_event_at || '-'}${row.last_event_name ? ` (${row.last_event_name})` : ''}`,
            `Hits 24h: ${row.hits_last_24h}`,
            `Hits 7d: ${row.hits_last_7d}`,
            `Events 7d: ${row.events_last_7d}`,
            `Tracker: ${row.tracker_source || '-'}${row.tracker_version ? ` ${row.tracker_version}` : ''}`
        ].join('\n');
        const clipboard = navigator.clipboard;
        if (!clipboard) {
            this.setActivationCopyStatus('error');
            return;
        }
        this.activationCopyStatus.set('idle');
        clipboard
            .writeText(lines)
            .then(() => this.setActivationCopyStatus('success'))
            .catch(() => this.setActivationCopyStatus('error'));
    }

    protected openActivationTeam(row: SystemActivationRow) {
        if (!this.canViewActivation() || this.openingActivationTeamId()) return;
        this.openingActivationTeamId.set(row.team_id);
        this.userTeamService
            .setActiveTeam(row.team_id)
            .pipe(
                finalize(() => this.openingActivationTeamId.set('')),
                takeUntilDestroyed(this.destroyRef)
            )
            .subscribe({
                next: () => void this.router.navigate(['/admin/team']),
                error: () => undefined
            });
    }

    protected readonly userActions = (user: User): TableRowActionItem[] => {
        this.activeLanguage();
        const actions: TableRowActionItem[] = [];
        if (this.canDisableUserMfa()) {
            actions.push({
                label: this.transloco.translate('admin.users.disable2faAction'),
                icon: 'pi pi-shield',
                disabled: this.isDisablingUser(user),
                command: () => this.confirmDisableUserMfa(user)
            });
        }
        if (actions.length > 0) {
            actions.push({ separator: true });
        }
        actions.push({
            label: this.transloco.translate('share.dialog.deleteAction'),
            icon: 'pi pi-trash',
            danger: true,
            disabled: user.id === this.currentUserId() || this.isDeletingUser(user),
            command: () => this.confirmDeleteUser(user)
        });
        return actions;
    };

    protected readonly siteActions = (site: Site): TableRowActionItem[] => {
        this.activeLanguage();
        const actions: TableRowActionItem[] = [];
        if (this.layoutContext.siteService.sites().some((candidate) => candidate.id === site.id) && this.access.canSite(site.id, SITE_CAPABILITIES.view)) {
            actions.push(
                {
                    label: this.transloco.translate('sites.selector.siteSettingsAria'),
                    icon: 'pi pi-cog',
                    disabled: this.layoutContext.isContextPending(),
                    command: () => {
                        const current = this.layoutContext.siteService.sites().find((candidate) => candidate.id === site.id);
                        if (!current || this.layoutContext.isContextPending() || !this.access.canSite(current.id, SITE_CAPABILITIES.view)) return;
                        this.layoutContext.onSiteSelected(current);
                        this.layoutContext.openSiteSettings();
                    }
                },
                { separator: true }
            );
        }
        actions.push({
            label: this.transloco.translate('share.dialog.deleteAction'),
            icon: 'pi pi-trash',
            danger: true,
            disabled: this.isDeletingSite(site),
            command: () => this.confirmDeleteSite(site)
        });
        return actions;
    };

    protected openAddSiteDialog() {
        this.layoutContext.openAddSite();
    }

    protected readonly teamActions = (team: AdminTeam): TableRowActionItem[] => {
        if (team.is_default) {
            return [];
        }
        this.activeLanguage();
        return [
            {
                label: this.transloco.translate('share.dialog.deleteAction'),
                icon: 'pi pi-trash',
                danger: true,
                disabled: this.isDeletingTeam(team),
                command: () => this.confirmDeleteTeam(team)
            }
        ];
    };

    protected readonly activationRowActions = (row: SystemActivationRow): TableRowActionItem[] => {
        this.activeLanguage();
        return [
            {
                label: this.transloco.translate('admin.system.activation.actions.filterTeam'),
                icon: 'pi pi-filter',
                command: () => this.filterActivationTeam(row)
            },
            {
                label: this.transloco.translate('admin.system.activation.actions.copyContext'),
                icon: 'pi pi-copy',
                command: () => this.copyActivationContext(row)
            },
            {
                label: this.transloco.translate('admin.system.activation.actions.openTeam'),
                icon: 'pi pi-arrow-right',
                disabled: !!this.openingActivationTeamId(),
                command: () => this.openActivationTeam(row)
            }
        ];
    };

    private setActivationCopyStatus(status: 'success' | 'error') {
        this.activationCopyStatus.set(status);
        if (this.activationCopyResetTimer) {
            clearTimeout(this.activationCopyResetTimer);
        }
        this.activationCopyResetTimer = setTimeout(() => {
            this.activationCopyStatus.set('idle');
            this.activationCopyResetTimer = null;
        }, 3000);
    }

    protected activationStatusLabel(status: ActivationStatus): string {
        this.activeLanguage();
        return this.transloco.translate(`admin.system.activation.status.${status}`);
    }

    protected activationStatusSeverity(status: ActivationStatus): 'success' | 'danger' | 'warn' | 'secondary' | 'info' | 'contrast' {
        switch (status) {
            case 'live':
                return 'success';
            case 'domain_mismatch':
                return 'danger';
            case 'dormant':
                return 'warn';
            default:
                return 'secondary';
        }
    }

    protected formatBytesValue(value: number | null | undefined): string {
        return formatBytes(value ?? 0, this.localeTag());
    }

    protected formatMinutes(minutes: number | null | undefined): string {
        this.activeLanguage();
        if (!minutes || minutes <= 0) {
            return '-';
        }
        return formatDurationInterval(minutes * 60, this.localeTag(), 'short');
    }

    protected formatBudgetUsage(used: number | null | undefined, limit: number | null | undefined): string {
        const formatter = new Intl.NumberFormat(this.localeTag());
        const usedValue = formatter.format(Math.max(used ?? 0, 0));
        if (!limit || limit <= 0) {
            return usedValue;
        }
        return `${usedValue} / ${formatter.format(limit)}`;
    }

    protected budgetPercent(used: number | null | undefined, limit: number | null | undefined): number {
        if (!limit || limit <= 0) {
            return 0;
        }
        return Math.min(100, Math.round((Math.max(used ?? 0, 0) / limit) * 100));
    }

    protected statusSeverity(status: string | null | undefined): 'success' | 'danger' | 'warn' | 'secondary' | 'info' | 'contrast' {
        switch ((status ?? '').toLowerCase()) {
            case 'healthy':
            case 'current':
            case 'ok':
            case 'success':
            case 'active':
            case 'configured':
            case 'enabled':
                return 'success';
            case 'failed':
            case 'overdue':
            case 'failure':
            case 'error':
            case 'unhealthy':
            case 'needs_attention':
            case 'budget_exhausted':
                return 'danger';
            case 'warn':
            case 'warning':
            case 'pressure':
            case 'missing':
            case 'disabled':
            case 'not_configured':
            case 'pending':
            case 'running':
            case 'syncing':
            case 'degraded':
                return 'warn';
            case 'recovering':
                return 'info';
            default:
                return 'secondary';
        }
    }

    private cachePressure(size: number, maxSize: number): number {
        if (maxSize <= 0) return 0;
        return Math.round((size / maxSize) * 100);
    }

    private findFeature(key: string): SystemFeatureStatus | null {
        return this.systemInfo()?.enabled_features?.find((feature) => feature.key === key) ?? null;
    }

    private resolvePublicURL(value: string): string {
        const detail = value.trim();
        if (!detail) {
            return '';
        }
        if (/^https?:\/\//i.test(detail)) {
            return detail;
        }

        const publicURL = this.systemInfo()?.public_url?.trim();
        if (!publicURL) {
            return detail;
        }

        const base = publicURL.replace(/\/+$/, '');
        const path = detail.startsWith('/') ? detail : `/${detail}`;
        return `${base}${path}`;
    }

    private featureLabel(feature: SystemFeatureStatus): string {
        const key = `admin.system.features.${feature.key}.label`;
        const label = this.transloco.translate(key);
        return label === key ? feature.key.replaceAll('_', ' ') : label;
    }

    private featureDetail(feature: SystemFeatureStatus): string {
        const detail = feature.detail?.trim();
        if (!detail) {
            return '';
        }

        if (feature.key === 'automatic_backups') {
            const key = `admin.system.featureDetails.backup.${detail}`;
            const label = this.transloco.translate(key);
            return label === key ? detail : label;
        }
        if (feature.key === 'mail_delivery') {
            return this.transloco.translate('admin.system.featureDetails.driver', { driver: detail });
        }
        if (feature.key === 'spam_auto_update') {
            return this.transloco.translate('admin.system.featureDetails.interval', { interval: detail });
        }
        if (feature.key === 'billing' && detail === 'stripe') {
            return this.transloco.translate('admin.system.featureDetails.stripe');
        }
        if (feature.key === 'managed_cloud') {
            return this.transloco.translate('admin.system.featureDetails.plan', { plan: detail });
        }
        if (feature.key.startsWith('social_')) {
            const [state, risk] = detail.split(';');
            const parts: string[] = [];
            if (state) {
                const stateKey = `admin.system.featureDetails.social.${state}`;
                const translated = this.transloco.translate(stateKey);
                parts.push(translated === stateKey ? state : translated);
            }
            const soleUsers = Number(risk?.match(/^sole_method_users=(\d+)$/)?.[1] ?? 0);
            if (soleUsers > 0) {
                parts.push(this.transloco.translate(soleUsers === 1 ? 'admin.system.featureDetails.social.soleMethodUser' : 'admin.system.featureDetails.social.soleMethodUsers', { count: soleUsers }));
            }
            return parts.join(' · ');
        }

        return detail;
    }

    loadUsers() {
        this.isLoading.set(true);
        this.http.get<User[]>('/api/admin/users').subscribe({
            next: (users) => {
                this.deleteUserBlock.update((current) => {
                    if (!current) {
                        return null;
                    }
                    const stillExists = users.some((user) => user.email === current.email);
                    return stillExists ? current : null;
                });
                const normalizedUsers = users.map((user) => ({
                    ...user,
                    instance_role: this.normalizeInstanceRole(user.instance_role)
                }));
                this.users.set(normalizedUsers);
                this.roleControls.set(
                    normalizedUsers.reduce<Record<string, FormControl<InstanceRole>>>((controls, user) => {
                        controls[user.id] = new FormControl<InstanceRole>(
                            {
                                value: user.instance_role,
                                disabled: user.id === this.currentUserId()
                            },
                            { nonNullable: true }
                        );
                        return controls;
                    }, {})
                );
                this.isLoading.set(false);
            },
            error: (err) => {
                console.error('Failed to load users', err);
                this.isLoading.set(false);
            }
        });
    }

    loadSites() {
        this.isLoadingSites.set(true);
        this.http.get<Site[]>('/api/admin/sites').subscribe({
            next: (sites) => {
                this.sites.set(
                    sites.map((site) => ({
                        ...site,
                        owner_email: (site.owner_email ?? '').trim()
                    }))
                );
                this.isLoadingSites.set(false);
            },
            error: (err) => {
                console.error('Failed to load sites', err);
                this.isLoadingSites.set(false);
            }
        });
    }

    private updateUserRole(user: User, nextRole: InstanceRole, previousRole: InstanceRole): void {
        this.http
            .post(`/api/admin/users/${user.id}/role`, {
                role: nextRole
            })
            .subscribe({
                next: () => this.roleControl(user.id).setValue(nextRole, { emitEvent: false }),
                error: (err) => {
                    user.instance_role = previousRole;
                    this.roleControl(user.id).setValue(previousRole, { emitEvent: false });
                    console.error('Failed to update role', err);
                }
            });
    }

    protected roleControl(userId: string): FormControl<InstanceRole> {
        const existing = this.roleControls()[userId];
        if (existing) {
            return existing;
        }

        const fallback = new FormControl<InstanceRole>('user', { nonNullable: true });
        this.roleControls.update((controls) => ({ ...controls, [userId]: fallback }));
        return fallback;
    }

    protected onRoleChange(user: User, role: InstanceRole | null | undefined): void {
        if (!role || role === user.instance_role) {
            return;
        }

        const previousRole = user.instance_role;
        user.instance_role = role;
        this.updateUserRole(user, role, previousRole);
    }

    private updateTeamPlan(row: SystemActivationRow, nextPlan: string, previousPlan: string): void {
        this.system.setActivationTeamPlan(row.team_id, nextPlan).subscribe({
            next: (response) => {
                row.plan_code = response.plan_code;
                row.plan_name = response.plan_name;
                this.planControl(row.team_id).setValue(response.plan_code, { emitEvent: false });
            },
            error: (err) => {
                row.plan_code = previousPlan;
                this.planControl(row.team_id).setValue(previousPlan, { emitEvent: false });
                console.error('Failed to update team plan', err);
            }
        });
    }

    protected planControl(teamId: string): FormControl<string> {
        const existing = this.planControls()[teamId];
        if (existing) {
            return existing;
        }

        const fallback = new FormControl<string>('free', { nonNullable: true });
        this.planControls.update((controls) => ({ ...controls, [teamId]: fallback }));
        return fallback;
    }

    protected onPlanChange(row: SystemActivationRow, planCode: string | null | undefined): void {
        if (!planCode || planCode === row.plan_code) {
            return;
        }

        const previousPlan = row.plan_code || 'free';
        this.updateTeamPlan(row, planCode, previousPlan);
    }

    protected isCurrentUser(user: User): boolean {
        return user.id === this.currentUserId();
    }

    protected instanceRoleLabel(role: InstanceRole): string {
        switch (role) {
            case 'owner':
                return this.transloco.translate('admin.roles.instanceOwner');
            case 'admin':
                return this.transloco.translate('admin.roles.instanceAdmin');
            case 'user':
            default:
                return this.transloco.translate('admin.roles.user');
        }
    }

    protected isDisablingUser(user: User): boolean {
        return this.disablingUserId() === user.id;
    }

    protected isDeletingUser(user: User): boolean {
        return this.deletingUserId() === user.id;
    }

    protected isDeletingSite(site: Site): boolean {
        return this.deletingSiteId() === site.id;
    }

    protected isDeletingTeam(team: AdminTeam): boolean {
        return this.deletingTeamId() === team.id;
    }

    protected siteOwnerEmail(site: Site): string {
        return site.owner_email || this.usersByID().get(site.user_id)?.email || this.transloco.translate('admin.sites.ownerUnknown');
    }

    protected siteOwnerInstanceRole(site: Site): InstanceRole | null {
        return this.usersByID().get(site.user_id)?.instance_role ?? null;
    }

    protected roleLabel(role: InstanceRole): string {
        return this.roleOptions().find((entry) => entry.value === role)?.label ?? role;
    }

    private normalizeInstanceRole(role: string | null | undefined): InstanceRole {
        if (role === 'owner' || role === 'admin' || role === 'user') {
            return role;
        }
        return 'user';
    }

    protected confirmDisableUserMfa(user: User): void {
        if (!this.canDisableUserMfa() || this.isDisablingUser(user)) {
            return;
        }

        this.confirmationService.confirm({
            message: this.transloco.translate('admin.confirmDisable2fa', { email: user.email }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogWarnButton(this.transloco.translate('admin.users.disable2faAction')),
            accept: () => {
                this.userMfaStatus.set(null);
                this.disablingUserId.set(user.id);
                this.http
                    .post<DisableUserMFAResponse>(`/api/admin/users/${user.id}/disable-2fa`, {})
                    .pipe(finalize(() => this.disablingUserId.set('')))
                    .subscribe({
                        next: () => {
                            this.userMfaStatus.set({
                                severity: 'success',
                                key: 'admin.status.disable2faSuccess',
                                params: { email: user.email }
                            });
                        },
                        error: () => {
                            this.userMfaStatus.set({
                                severity: 'error',
                                key: 'admin.errors.disable2faFailed',
                                params: { email: user.email }
                            });
                        }
                    });
            }
        });
    }

    confirmDeleteUser(user: User) {
        if (user.id === this.currentUserId() || this.isDeletingUser(user)) return;
        this.confirmationService.confirm({
            message: this.transloco.translate('admin.confirmDeleteUser', { email: user.email }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('share.dialog.deleteAction')),
            accept: () => this.deleteUser(user)
        });
    }

    private confirmForceDeleteUser(user: User, review: DeleteUserBlockedResponse): void {
        const uuid = /^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$/;
        if (
            review.status !== 'error' ||
            !['user_owns_teams', 'delete_confirmation_required'].includes(review.code) ||
            review.can_force !== true ||
            !/^[a-f0-9]{64}$/.test(review.consequence_hash ?? '') ||
            !Array.isArray(review.teams) ||
            !Array.isArray(review.sites)
        )
            return;
        if (
            review.teams.some((team) => !team || !uuid.test(team.id) || typeof team.name !== 'string') ||
            review.sites.some((site) => !site || !uuid.test(site.id) || !uuid.test(site.team_id) || !uuid.test(site.user_id) || typeof site.domain !== 'string' || !site.domain)
        )
            return;
        const hash = review.consequence_hash!;
        const actor = this.currentUserId();
        const message = this.document.createElement('span');
        message.textContent = this.transloco.translate('admin.confirmForceDeleteUser', {
            email: user.email,
            teams: review.teams.map((team) => `${team.name} (${team.id})`).join('\n'),
            sites: review.sites.map((site) => this.transloco.translate('admin.deleteUserReviewSite', { domain: site.domain, site: site.id, team: site.team_id, owner: site.user_id })).join('\n')
        });
        this.confirmationService.confirm({
            message: message.innerHTML.replaceAll('\n', '<br>'),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('share.dialog.deleteAction')),
            accept: () => {
                if (this.currentUserId() === actor) this.deleteUser(user, hash);
            }
        });
    }

    private deleteUser(user: User, consequenceHash?: string): void {
        if (user.id === this.currentUserId() || this.isDeletingUser(user)) return;
        this.deleteUserBlock.set(null);
        this.userMfaStatus.set(null);
        this.userActionStatus.set(null);
        this.deletingUserId.set(user.id);
        this.http
            .delete(`/api/admin/users/${user.id}${consequenceHash ? '?force=true' : ''}`, { body: consequenceHash ? { consequence_hash: consequenceHash } : undefined })
            .pipe(finalize(() => this.deletingUserId.set('')))
            .subscribe({
                next: () => {
                    this.userActionStatus.set({ severity: 'success', key: 'admin.status.deleteUserSuccess', params: { email: user.email } });
                    this.loadUsers();
                },
                error: (err) => {
                    if (!consequenceHash && err instanceof HttpErrorResponse && err.status === 409 && err.error) this.confirmForceDeleteUser(user, err.error);
                    if (this.handleDeleteUserError(err, user)) return;
                    this.userActionStatus.set({ severity: 'error', key: this.resolveDeleteErrorKey(err, 'admin.errors.deleteUserFailed'), params: { email: user.email } });
                }
            });
    }

    confirmDeleteSite(site: Site) {
        if (this.isDeletingSite(site)) {
            return;
        }

        this.confirmationService.confirm({
            message: this.transloco.translate('admin.confirmDeleteSite', { domain: site.domain }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('share.dialog.deleteAction')),
            accept: () => {
                this.siteActionStatus.set(null);
                this.deletingSiteId.set(site.id);
                this.http
                    .delete(`/api/admin/sites/${site.id}`)
                    .pipe(finalize(() => this.deletingSiteId.set('')))
                    .subscribe({
                        next: () => {
                            this.siteActionStatus.set({
                                severity: 'success',
                                key: 'admin.status.deleteSiteSuccess',
                                params: { domain: site.domain }
                            });
                            this.loadSites();
                        },
                        error: (err) => {
                            this.siteActionStatus.set({
                                severity: 'error',
                                key: this.resolveDeleteErrorKey(err, 'admin.errors.deleteSiteFailed'),
                                params: { domain: site.domain }
                            });
                            console.error('Failed to delete site', err);
                        }
                    });
            }
        });
    }

    loadTeams() {
        this.isLoadingTeams.set(true);
        this.http.get<AdminTeam[]>('/api/admin/teams').subscribe({
            next: (teams) => {
                this.teams.set(teams);
                this.isLoadingTeams.set(false);
            },
            error: (err) => {
                console.error('Failed to load teams', err);
                this.isLoadingTeams.set(false);
            }
        });
    }

    confirmDeleteTeam(team: AdminTeam) {
        if (this.isDeletingTeam(team)) {
            return;
        }

        const messageKey = team.site_count > 0 ? 'admin.confirmDeleteTeamWithSites' : 'admin.confirmDeleteTeam';

        this.confirmationService.confirm({
            message: this.transloco.translate(messageKey, { name: team.name, sites: team.site_count }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('share.dialog.deleteAction')),
            accept: () => {
                this.teamActionStatus.set(null);
                this.deletingTeamId.set(team.id);
                this.http
                    .delete(`/api/admin/teams/${team.id}?force=true`)
                    .pipe(finalize(() => this.deletingTeamId.set('')))
                    .subscribe({
                        next: () => {
                            this.teamActionStatus.set({
                                severity: 'success',
                                key: 'admin.status.deleteTeamSuccess',
                                params: { name: team.name }
                            });
                            this.loadTeams();
                            this.loadSites();
                        },
                        error: (err) => {
                            this.teamActionStatus.set({
                                severity: 'error',
                                key: this.resolveDeleteErrorKey(err, 'admin.errors.deleteTeamFailed'),
                                params: { name: team.name }
                            });
                            console.error('Failed to delete team', err);
                        }
                    });
            }
        });
    }

    private actionStatusMessage(state: StatusState | null): string {
        this.activeLanguage();
        if (!state) {
            return '';
        }

        return this.transloco.translate(state.key, state.params);
    }

    private handleDeleteUserError(err: unknown, user: User): boolean {
        const httpErr = err instanceof HttpErrorResponse ? err : null;
        const response = httpErr?.error as DeleteUserBlockedResponse | undefined;
        if (!response || !['user_owns_teams', 'delete_confirmation_required', 'delete_consequences_changed', 'delete_policy_blocked'].includes(response.code) || !Array.isArray(response.teams)) {
            return false;
        }

        const teamNames = response.teams.map((team) => team?.name?.trim()).filter((name): name is string => !!name);

        if (teamNames.length === 0) {
            return false;
        }

        this.deleteUserBlock.set({
            email: user.email,
            teams: teamNames
        });
        return true;
    }

    private resolveDeleteErrorKey(err: unknown, fallbackKey: string): string {
        if (!(err instanceof HttpErrorResponse)) {
            return fallbackKey;
        }

        const detail = this.deleteErrorDetail(err);

        if (err.status === 403) {
            return 'admin.errors.deleteForbidden';
        }
        if (err.status === 404) {
            return 'admin.errors.deleteNotFound';
        }
        if (err.status === 503) {
            return 'admin.errors.deleteUnavailable';
        }
        if (detail.includes('default team')) {
            return 'admin.errors.deleteDefaultTeam';
        }
        if (detail.includes('archive the team')) {
            return 'admin.errors.deleteTeamNotArchived';
        }
        if (detail.includes('transfer or delete all sites')) {
            return 'admin.errors.deleteTeamHasSites';
        }

        return fallbackKey;
    }

    private deleteErrorDetail(err: HttpErrorResponse): string {
        if (typeof err.error === 'string') {
            return err.error.toLowerCase();
        }
        if (err.error && typeof err.error === 'object') {
            const body = err.error as Record<string, unknown>;
            return [body['message'], body['error'], body['code']]
                .filter((value): value is string => typeof value === 'string')
                .join(' ')
                .toLowerCase();
        }
        return '';
    }
}
