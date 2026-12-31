import { ActivatedRoute, RouterLink } from '@angular/router';
import { formatBytes } from '@pages/ai-agents/ai-agents-page.utils';
import { localeForLanguage } from '@core/i18n/duration-format';
import { DOCUMENT, NgTemplateOutlet } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, computed, effect, inject, input, signal, untracked, viewChild } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoDatePipe, TranslocoDecimalPipe } from '@jsverse/transloco-locale';
import { Subscription, exhaustMap, firstValueFrom, takeWhile, timer } from 'rxjs';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { FileUpload, FileUploadHandlerEvent, FileUploadModule, FileRemoveEvent, FileSelectEvent } from '@openng/optimus-ui/fileupload';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { ProgressBarModule } from '@openng/optimus-ui/progressbar';
import { SelectModule } from '@openng/optimus-ui/select';
import { TagModule } from '@openng/optimus-ui/tag';
import { CopyControl } from '@components/copy-control/copy-control';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { PageState } from '@components/page-state/page-state';
import { AppTable, AppTableCell, AppTableColumn, AppTableSlot } from '@components/table/table';
import { SiteService } from '@features/sites/services/site.service';
import { TeamService } from '@services/team.service';
import { AccessService } from '@services/access.service';
import { Ga4OAuthStatus, Ga4PropertyDetails, Ga4PropertySummary, ImportJob, ImportManifest, ImportProviderDescriptor, ImportsService } from '@services/imports.service';
import { injectActiveLang } from '@core/i18n/active-lang';
import { DOCS_LINKS, localizedDocsUrl } from '@core/config/docs-links';
import { DEFAULT_DASHBOARD_LANGUAGE } from '@core/i18n/supported-locales';
import { ga4Conflict, type Ga4Notice } from './ga4-conflict';
import { Ga4History } from './ga4-history';
import { GA4_FILENAME, isGa4Selection, readGa4Snapshot } from './ga4-snapshot';

interface ImportScope {
    siteId: string;
    teamId: string;
}

type ImportStep = 'driver' | 'files' | 'review' | 'import' | 'complete';

const ALL_GA4_HOSTS = '*';

// Match the GA4 importer's hostname rules, including www subdomains.
function validGa4Host(host: string): boolean {
    if (!host || host.length > 253 || !host.includes('.') || /\.\d+$/.test(host)) return false;
    return host.split('.').every((label) => /^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$/.test(label));
}

const importGuides = new Map<string, keyof typeof DOCS_LINKS>([
    ['ga4', 'importGa4'],
    ['plausible', 'importPlausible'],
    ['simpleanalytics', 'importSimpleAnalytics']
]);

export function importGuideUrl(providerKey: string, language: string = DEFAULT_DASHBOARD_LANGUAGE): string {
    const guide = importGuides.get(providerKey);
    return guide ? localizedDocsUrl(guide, language) : '';
}

export function acceptsImportFileExtension(provider: ImportProviderDescriptor | null, filename: string): boolean {
    if (!provider) return false;
    if (provider.key === 'ga4') return filename === GA4_FILENAME;
    const name = filename.trim().toLowerCase();
    if (name.endsWith('.hitkeep.zip')) return false;
    const extensionIndex = name.lastIndexOf('.');
    const extension = extensionIndex >= 0 ? name.slice(extensionIndex) : '';
    return provider.accepted_extensions.includes(extension);
}

export function importManifestHasDatasetEvents(manifest: ImportManifest | null | undefined): boolean {
    return Array.isArray(manifest?.datasets) && manifest.datasets.some((dataset) => (dataset.events ?? 0) > 0);
}

export function importManifestHasEventCoverage(manifest: ImportManifest | null | undefined): boolean {
    const coverage = manifest?.event_coverage;
    if (!coverage) return false;
    return coverage.rows_scanned > 0 || coverage.rows_accepted > 0 || coverage.events > 0 || listLength(coverage.event_names) > 0 || listLength(coverage.property_keys) > 0;
}

export function importManifestHasEventProperties(manifest: ImportManifest | null | undefined): boolean {
    const coverage = manifest?.event_property_coverage;
    if (!coverage) return false;
    return (
        coverage.attributed_rows > 0 ||
        coverage.unattributed_rows > 0 ||
        coverage.attributed_events > 0 ||
        coverage.unattributed_events > 0 ||
        listLength(coverage.attributed_property_keys) > 0 ||
        listLength(coverage.unattributed_property_keys) > 0 ||
        !!coverage.unavailable_relationship_message
    );
}

export function importManifestHasEventDimensions(manifest: ImportManifest | null | undefined): boolean {
    const coverage = manifest?.event_dimension_coverage;
    if (!coverage) return false;
    return (importManifestHasEventCoverage(manifest) || importManifestHasEventProperties(manifest)) && (listLength(coverage.available) > 0 || listLength(coverage.unavailable) > 0 || !!coverage.reason);
}

function listLength(value: readonly unknown[] | null | undefined): number {
    return Array.isArray(value) ? value.length : 0;
}

function previewList<T>(value: readonly T[] | null | undefined, limit: number): T[] {
    return Array.isArray(value) ? value.slice(0, limit) : [];
}

function safeList<T>(value: readonly T[] | null | undefined): T[] {
    return Array.isArray(value) ? [...value] : [];
}

function defaultGa4To(): string {
    const d = new Date();
    d.setUTCDate(d.getUTCDate() - 1);
    return d.toISOString().slice(0, 10);
}

function defaultGa4From(): string {
    const d = new Date();
    d.setUTCFullYear(d.getUTCFullYear() - 1);
    return d.toISOString().slice(0, 10);
}

@Component({
    selector: 'app-imports',
    imports: [
        RouterLink,
        FormsModule,
        NgTemplateOutlet,
        TranslocoPipe,
        TranslocoDatePipe,
        TranslocoDecimalPipe,
        ButtonModule,
        CardModule,
        FileUploadModule,
        InputTextModule,
        MessageModule,
        ProgressBarModule,
        SelectModule,
        TagModule,
        CopyControl,
        PageState,
        AppTable,
        AppTableCell,
        AppTableSlot,
        DialogShell,
        Ga4History
    ],
    templateUrl: './import.html',
    styleUrls: ['../transfer.css', './import.css'],
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ImportPage {
    readonly historyOnly = input(false);
    private readonly historyTitle = viewChild<ElementRef<HTMLElement>>('historyTitle');
    protected readonly uploadingName = signal('');
    protected readonly acknowledged = signal(0);
    private readonly route = inject(ActivatedRoute);
    private readonly document = inject(DOCUMENT);
    private requestedJob = this.route.snapshot.queryParamMap.get('job');
    private requestedProvider = this.route.snapshot.queryParamMap.get('provider');
    private requestedGa4OAuth = this.route.snapshot.queryParamMap.get('ga4_oauth');
    private readonly fileUpload = viewChild<FileUpload>('fileUpload');
    private readonly imports = inject(ImportsService);
    private readonly siteService = inject(SiteService);
    private readonly teams = inject(TeamService);
    private readonly access = inject(AccessService);
    private readonly transloco = inject(TranslocoService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly activeLanguage = injectActiveLang();

    protected readonly team = this.teams.activeTeam;
    protected readonly activeSite = computed(() => this.siteService.activeSite());
    private readonly scope = computed<ImportScope | null>(() => {
        const site = this.activeSite();
        const teamId = this.teams.activeTeamId();
        const permissionTeam = this.access.context()?.active_team_id;
        if (!site || this.teams.isSwitching() || (permissionTeam && teamId && permissionTeam !== teamId) || !this.access.canManageImports(site.id)) return null;
        return { siteId: site.id, teamId };
    });
    protected readonly canImport = computed(() => !!this.scope());
    protected readonly providers = signal<ImportProviderDescriptor[]>([]);
    protected readonly selectedProvider = signal('');
    protected readonly ga4Filename = GA4_FILENAME;
    protected readonly isGa4 = computed(() => this.selectedProvider() === 'ga4');
    protected readonly ga4Notice = signal<Ga4Notice | null>(null);
    protected readonly ga4OAuthStatus = signal<Ga4OAuthStatus | null>(null);
    protected readonly ga4OAuthConfigured = computed(() => this.ga4OAuthStatus()?.configured ?? false);
    protected readonly ga4OAuthConnected = computed(() => this.ga4OAuthStatus()?.connected ?? false);
    protected readonly ga4OAuthLoading = signal(false);
    protected readonly ga4OAuthError = signal('');
    protected readonly ga4Properties = signal<Ga4PropertySummary[] | null>(null);
    protected readonly ga4PropertiesLoading = signal(false);
    protected readonly ga4SelectedPropertyId = signal('');
    protected readonly ga4PropertyDetails = signal<(Ga4PropertyDetails & { scope: ImportScope }) | null>(null);
    protected readonly ga4DetailsLoading = signal(false);
    protected readonly ga4SelectedHost = signal<string | null>(null);
    protected readonly ga4From = signal(defaultGa4From());
    protected readonly ga4To = signal(defaultGa4To());
    protected readonly ga4RangeValid = computed(() => {
        // Match ga4.ImportParams.Validate. Date inputs parse as UTC midnight.
        const from = Date.parse(this.ga4From());
        const to = Date.parse(this.ga4To());
        return from >= Date.UTC(2015, 0, 1) && to >= from && to <= Date.now() && to - from <= 1830 * 86_400_000;
    });
    protected readonly ga4Importing = signal(false);
    protected readonly ga4PropertyOptions = computed(() =>
        (this.ga4Properties() ?? []).map((p) => ({
            value: p.property_id,
            label: p.account_name ? `${p.display_name} (${p.account_name} · ${p.property_id})` : `${p.display_name} (${p.property_id})`
        }))
    );
    protected readonly ga4HostOptions = computed(() => {
        const details = this.ga4PropertyDetails();
        if (!details || details.scope !== this.scope() || details.property_id !== this.ga4SelectedPropertyId()) return [];
        this.activeLanguage();
        const opts: { value: string; label: string }[] = [];
        const seen = new Set<string>();
        for (const stream of details.streams) {
            const host = stream.host?.toLowerCase();
            if (validGa4Host(host) && !seen.has(host)) {
                seen.add(host);
                opts.push({ value: host, label: `${host} (${stream.display_name})` });
            }
        }
        opts.push({ value: ALL_GA4_HOSTS, label: this.transloco.translate('imports.ga4.oauth.allHosts') });
        return opts;
    });
    protected readonly ga4Review = computed(() => {
        if (!this.isGa4() || !this.ga4OAuthConnected() || this.ga4OAuthLoading() || this.ga4DetailsLoading() || this.currentJob()) return null;
        const selection = this.ga4HostOptions().find((option) => option.value === this.ga4SelectedHost());
        const from = this.ga4From();
        const to = this.ga4To();
        if (!selection || !this.ga4RangeValid()) return null;
        const dates = new Intl.DateTimeFormat(localeForLanguage(this.activeLanguage()), { dateStyle: 'medium', timeZone: 'UTC' });
        const host = selection.value === ALL_GA4_HOSTS ? '' : selection.value;
        return {
            request: { property_id: this.ga4SelectedPropertyId(), host, from, to },
            scope: host || selection.label,
            range: dates.formatRange(new Date(from), new Date(to))
        };
    });
    private ga4OAuthRequest?: Subscription;
    protected readonly selectedFiles = signal<File[]>([]);
    protected readonly currentJob = signal<ImportJob | null>(null);
    protected readonly history = signal<ImportJob[]>([]);
    protected readonly isBusy = signal(false);
    protected readonly providerState = signal<'loading' | 'ready' | 'failed'>('loading');
    protected readonly uploadProgress = signal(0);
    protected readonly errorMessage = signal('');

    protected readonly pendingDelete = signal<ImportJob | null>(null);
    protected readonly deletingId = signal('');
    protected readonly historyId = signal('');
    protected readonly ga4Available = computed(() => this.providers().some((provider) => provider.key === 'ga4'));
    protected readonly historyJob = computed(() => this.history().find((job) => job.id === this.historyId() && this.canOpenGa4(job)));
    protected readonly conflictingJob = computed(() => this.history().find((job) => job.id === this.ga4Notice()?.id && this.canOpenGa4(job)));
    protected readonly pollFailed = signal(false);
    protected readonly historyFailed = signal(false);
    protected readonly loadingHistory = signal(false);
    protected readonly awaitingHistory = computed(() => {
        const job = this.currentJob();
        return (job?.status === 'validated' || (this.isSeparateGa4History(job) && job?.status === 'completed')) && (this.loadingHistory() || this.historyFailed());
    });
    private providerRequest?: Subscription;
    private historyRequest?: Subscription;
    private pollRequest?: Subscription;
    private dialogOrigin?: { scope: ImportScope; jobId: string; trigger: HTMLButtonElement };

    protected readonly importCutoff = computed(() => {
        const days = this.activeSite()?.data_retention_days;
        if (!days || days < 1 || (this.step() !== 'files' && this.step() !== 'review')) return null;
        const cutoff = new Date();
        cutoff.setUTCDate(cutoff.getUTCDate() - days);
        return new Intl.DateTimeFormat(localeForLanguage(this.activeLanguage()), { dateStyle: 'medium', timeZone: 'UTC' }).format(cutoff);
    });

    protected readonly step = computed<ImportStep>(() => {
        const job = this.currentJob();
        if (!this.selectedProvider()) return 'driver';
        if (!job) return 'files';
        if (job.status === 'validated') return 'review';
        if (['queued', 'running', 'validating', 'uploading'].includes(job.status)) return 'import';
        return 'complete';
    });
    protected readonly selectedProviderDescriptor = computed(() => this.providers().find((provider) => provider.key === this.selectedProvider()) ?? null);
    protected readonly acceptedFileInput = computed(() => this.selectedProviderDescriptor()?.accepted_extensions.join(',') ?? '');
    protected readonly acceptedFileHint = computed(() => this.acceptedFileInput().replaceAll(',', ', '));
    protected readonly selectedProviderName = computed(() => {
        this.activeLanguage();
        return this.selectedProviderDescriptor()?.name ?? this.transloco.translate('imports.providerFallback');
    });
    protected importGuideUrl(providerKey: string): string {
        return importGuideUrl(providerKey, this.activeLanguage());
    }
    protected providerIconSrc(providerKey: string): string | null {
        if (providerKey === 'ga4' || providerKey === 'plausible' || providerKey === 'simpleanalytics') {
            return `icons/importers/${providerKey}.svg`;
        }
        return null;
    }

    protected readonly selectedFileBytes = computed(() => this.selectedFiles().reduce((sum, file) => sum + file.size, 0));
    protected readonly manifest = computed(() => this.currentJob()?.manifest ?? null);
    protected readonly importEstimate = computed(() => {
        const manifest = this.manifest();
        const locale = localeForLanguage(this.activeLanguage());
        // One Plausible event can add both dimension and property rows to the skipped count.
        if (manifest?.provider === 'plausible' && manifest.event_property_coverage?.attributed_rows > 0 && manifest.overlap?.estimated_skipped_events > 0) {
            return this.transloco.translate('imports.actions.startImport');
        }
        const count = Math.max(0, (manifest?.rows_accepted ?? 0) - (manifest?.overlap?.estimated_skipped_rows ?? 0));
        const key = new Intl.PluralRules(locale).select(count) === 'one' ? 'importExport.import.estimateOne' : 'importExport.import.estimate';
        return this.transloco.translate(key, { count: new Intl.NumberFormat(locale).format(count) });
    });
    protected readonly manifestDatasets = computed(() => safeList(this.manifest()?.datasets));
    protected readonly eventNamesPreview = computed(() => previewList(this.manifest()?.event_coverage?.event_names, 8));
    protected readonly eventPropertyKeysPreview = computed(() => previewList(this.manifest()?.event_property_coverage?.attributed_property_keys, 8));
    protected readonly availableEventDimensionsPreview = computed(() => previewList(this.manifest()?.event_dimension_coverage?.available, 10));
    protected readonly unavailableEventDimensionsPreview = computed(() => previewList(this.manifest()?.event_dimension_coverage?.unavailable, 10));
    protected readonly showDatasetEventsColumn = computed(() => importManifestHasDatasetEvents(this.manifest()));

    private canTotalDatasetMetric(metric: 'pageviews' | 'events'): boolean {
        // Breakdowns can repeat the same activity. Property counts alone do not represent events.
        const sources = this.manifestDatasets().filter((dataset) => (dataset[metric] ?? 0) > 0);
        return sources.length === 1 && (metric === 'pageviews' || sources[0]?.key === 'custom_events');
    }

    protected readonly datasetColumns = computed<AppTableColumn[]>(() => [
        { field: 'name', headerKey: 'imports.datasets.dataset', frozen: true },
        { field: 'rows_accepted', headerKey: 'imports.datasets.rows', type: 'number', align: 'end', total: true },
        { field: 'pageviews', headerKey: 'imports.datasets.pageviews', type: 'number', align: 'end', total: this.canTotalDatasetMetric('pageviews') },
        ...(this.showDatasetEventsColumn() ? [{ field: 'events', headerKey: 'imports.datasets.events', type: 'number', align: 'end', total: this.canTotalDatasetMetric('events') } satisfies AppTableColumn] : [])
    ]);
    protected readonly historyColumns: AppTableColumn<ImportJob>[] = [
        { field: 'provider', headerKey: 'imports.history.importer', frozen: true },
        { field: 'status', headerKey: 'imports.history.status', type: 'enum', groupable: true, labelKeyPrefix: 'imports.status.' },
        { field: 'rows_imported', headerKey: 'imports.history.rows', type: 'number', align: 'end' },
        { field: 'created_at', headerKey: 'common.columns.created', type: 'date' }
    ];
    protected readonly showEventCoverage = computed(() => importManifestHasEventCoverage(this.manifest()));
    protected readonly showEventProperties = computed(() => importManifestHasEventProperties(this.manifest()));
    protected readonly showEventDimensions = computed(() => importManifestHasEventDimensions(this.manifest()));
    protected readonly showEventValidationDetails = computed(() => this.showEventCoverage() || this.showEventProperties() || this.showEventDimensions());
    protected readonly hasOverlapEstimate = computed(() => {
        const overlap = this.manifest()?.overlap;
        return !!overlap && (overlap.native_traffic_days > 0 || overlap.native_event_keys > 0 || overlap.estimated_skipped_rows > 0);
    });

    constructor() {
        effect((onCleanup) => {
            const scope = this.scope();
            untracked(() => {
                this.resetFlow();
                this.providers.set([]);
                this.history.set([]);
                this.dialogOrigin = undefined;
                this.historyId.set('');
                this.historyFailed.set(false);
                this.loadingHistory.set(false);
                this.isBusy.set(false);
                this.deletingId.set('');
                this.pendingDelete.set(null);
                if (!scope) return;

                this.loadImporters(scope);
                this.refreshHistory();
                onCleanup(() => {
                    this.providerRequest?.unsubscribe();
                    this.historyRequest?.unsubscribe();
                    this.pollRequest?.unsubscribe();
                    this.ga4OAuthRequest?.unsubscribe();
                });
            });
        });
    }

    // Resolve Activity links against the current site's authorized history.
    // Do not accept a job ID from the URL as authority to start an import.
    private openRequestedJob(scope: ImportScope): void {
        if (this.historyOnly() || !this.requestedJob || this.providerState() !== 'ready' || this.loadingHistory() || this.historyFailed()) return;
        const job = this.history().find((item) => item.id === this.requestedJob);
        this.requestedJob = null;
        if (!job || job.status === 'uploading' || this.selectedProvider() || !this.providers().some((item) => item.key === job.provider)) return;
        this.selectedProvider.set(job.provider);
        this.reconcileJob(scope, job);
    }

    // Object identity also invalidates an operation when switching away and back.
    private isCurrent(scope: ImportScope): boolean {
        return !this.destroyRef.destroyed && this.scope() === scope;
    }

    protected isSeparateGa4History(job: ImportJob | null | undefined): boolean {
        return !!job && job.provider === 'ga4' && (!job.manifest?.overlap?.policy || job.manifest.overlap.policy === 'separate_history');
    }

    protected canOpenGa4(job: ImportJob): boolean {
        return this.isSeparateGa4History(job) && job.status === 'completed' && this.ga4Available() && job.site_id === this.scope()?.siteId && job.id !== this.deletingId();
    }

    protected selectProvider(provider: ImportProviderDescriptor) {
        if (this.isBusy() || this.currentJob() || !this.providers().some((item) => item.key === provider.key)) return;
        this.selectedProvider.set(provider.key);
        this.selectedFiles.set([]);
        this.errorMessage.set('');
        this.ga4Notice.set(null);
        this.uploadProgress.set(0);
        this.fileUpload()?.clear();
        if (provider.key === 'ga4') {
            this.loadGa4OAuthStatus();
        }
    }

    protected changeProvider() {
        if (this.isBusy() || this.currentJob()) return;
        this.resetFlow();
    }

    protected onFilesSelected(event: FileSelectEvent) {
        if (this.isBusy() || this.currentJob()) return;
        this.ga4Notice.set(null);
        if (this.isGa4() && (!isGa4Selection(event.files) || !isGa4Selection(event.currentFiles))) {
            this.rejectGa4File();
            return;
        }
        this.errorMessage.set(event.currentFiles.some((file) => file.name.toLowerCase().endsWith('.hitkeep.zip')) ? this.transloco.translate('importExport.migration.archiveOnly') : '');
        this.selectedFiles.set(event.currentFiles.filter((file) => this.isAcceptedFile(file)));
    }

    private rejectGa4File() {
        this.fileUpload()?.clear();
        this.selectedFiles.set([]);
        this.ga4Notice.set({ key: 'imports.ga4.invalid' });
    }

    protected onFileRemoved(event: FileRemoveEvent) {
        this.ga4Notice.set(null);
        this.selectedFiles.update((files) => files.filter((file) => file !== event.file));
    }

    protected onFilesCleared() {
        this.ga4Notice.set(null);
        this.selectedFiles.set([]);
    }

    protected resetFlow() {
        this.pollRequest?.unsubscribe();
        this.pollFailed.set(false);
        this.currentJob.set(null);
        this.selectedProvider.set('');
        this.selectedFiles.set([]);
        this.uploadProgress.set(0);
        this.errorMessage.set('');
        this.ga4Notice.set(null);
        this.ga4OAuthStatus.set(null);
        this.ga4OAuthLoading.set(false);
        this.ga4Properties.set(null);
        this.ga4PropertiesLoading.set(false);
        this.onGa4PropertySelected('');
        this.ga4Importing.set(false);
        this.fileUpload()?.clear();
    }

    protected loadGa4OAuthStatus(): void {
        const scope = this.scope();
        if (!scope || this.ga4OAuthLoading() || this.isBusy() || !this.isGa4() || this.currentJob()) return;
        this.ga4OAuthRequest?.unsubscribe();
        this.ga4OAuthLoading.set(true);
        this.ga4OAuthError.set('');
        this.ga4OAuthRequest = this.imports
            .ga4OAuthStatus(scope.siteId)
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (status) => {
                    if (!this.isCurrent(scope)) return;
                    this.ga4OAuthLoading.set(false);
                    this.ga4OAuthStatus.set(typeof status?.configured === 'boolean' && typeof status?.connected === 'boolean' ? status : null);
                    if (this.ga4OAuthConnected()) {
                        this.loadGa4Properties();
                    }
                },
                error: () => {
                    if (!this.isCurrent(scope)) return;
                    this.ga4OAuthLoading.set(false);
                    this.ga4OAuthStatus.set(null);
                }
            });
    }

    protected async connectGa4OAuth(): Promise<void> {
        const scope = this.scope();
        if (!scope || this.ga4OAuthLoading()) return;
        this.ga4OAuthLoading.set(true);
        this.ga4OAuthError.set('');
        try {
            const { auth_url } = await firstValueFrom(this.imports.ga4OAuthConnect(scope.siteId));
            if (!this.isCurrent(scope)) return;
            this.document.defaultView?.location.assign(auth_url);
        } catch (error) {
            if (!this.isCurrent(scope)) return;
            this.ga4OAuthLoading.set(false);
            this.ga4OAuthError.set(this.describeError(error));
        }
    }

    protected async disconnectGa4OAuth(): Promise<void> {
        const scope = this.scope();
        if (!scope || this.ga4OAuthLoading() || this.ga4Importing()) return;
        this.ga4OAuthLoading.set(true);
        this.ga4OAuthError.set('');
        try {
            await firstValueFrom(this.imports.ga4OAuthDisconnect(scope.siteId));
            if (!this.isCurrent(scope)) return;
            this.ga4OAuthStatus.set({ configured: this.ga4OAuthConfigured(), connected: false });
            this.ga4Properties.set(null);
            this.onGa4PropertySelected('');
        } catch (error) {
            if (!this.isCurrent(scope)) return;
            this.ga4OAuthError.set(this.describeError(error));
        } finally {
            if (this.isCurrent(scope)) this.ga4OAuthLoading.set(false);
        }
    }

    protected loadGa4Properties(): void {
        const scope = this.scope();
        if (!scope || !this.ga4OAuthConnected() || this.ga4OAuthLoading() || this.ga4PropertiesLoading() || this.ga4PropertyOptions().length) return;
        this.ga4OAuthRequest?.unsubscribe();
        this.ga4PropertiesLoading.set(true);
        this.ga4OAuthError.set('');
        this.ga4OAuthRequest = this.imports
            .ga4OAuthProperties(scope.siteId)
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (response) => {
                    if (!this.isCurrent(scope)) return;
                    this.ga4PropertiesLoading.set(false);
                    this.ga4Properties.set(Array.isArray(response?.properties) ? response.properties : null);
                },
                error: (error) => {
                    if (!this.isCurrent(scope)) return;
                    this.ga4PropertiesLoading.set(false);
                    this.ga4Properties.set(null);
                    if (error instanceof HttpErrorResponse && error.status === 401) {
                        this.ga4OAuthStatus.set({ configured: this.ga4OAuthConfigured(), connected: false });
                    }
                }
            });
    }

    protected onGa4PropertySelected(propertyId: string): void {
        const scope = this.scope();
        this.ga4OAuthRequest?.unsubscribe();
        this.ga4SelectedPropertyId.set(propertyId ?? '');
        this.ga4PropertyDetails.set(null);
        this.ga4SelectedHost.set(null);
        this.ga4OAuthError.set('');
        this.ga4DetailsLoading.set(false);
        if (!scope || !propertyId) return;
        this.ga4DetailsLoading.set(true);
        this.ga4OAuthRequest = this.imports
            .ga4OAuthPropertyDetails(scope.siteId, propertyId)
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (details) => {
                    if (!this.isCurrent(scope) || this.ga4SelectedPropertyId() !== propertyId) return;
                    this.ga4DetailsLoading.set(false);
                    if (details?.property_id !== propertyId || !Array.isArray(details.streams)) return;
                    this.ga4PropertyDetails.set({ ...details, scope });
                    const domain = this.activeSite()?.domain?.toLowerCase();
                    if (domain && this.ga4HostOptions().some((option) => option.value === domain)) this.ga4SelectedHost.set(domain);
                },
                error: (error) => {
                    if (!this.isCurrent(scope) || this.ga4SelectedPropertyId() !== propertyId) return;
                    this.ga4DetailsLoading.set(false);
                    if (error instanceof HttpErrorResponse && error.status === 401) {
                        this.ga4OAuthStatus.set({ configured: this.ga4OAuthConfigured(), connected: false });
                    }
                }
            });
    }

    protected async runGa4OAuthImport(): Promise<void> {
        const scope = this.scope();
        const review = this.ga4Review();
        if (!scope || !review || this.isBusy()) return;
        this.ga4Importing.set(true);
        this.isBusy.set(true);
        this.ga4OAuthError.set('');
        try {
            const job = await firstValueFrom(this.imports.ga4OAuthImport(scope.siteId, review.request));
            if (!this.isCurrent(scope)) return;
            this.currentJob.set(job);
            this.refreshHistory();
        } catch (error) {
            if (!this.isCurrent(scope)) return;
            if (error instanceof HttpErrorResponse && error.status === 401) {
                this.ga4OAuthStatus.set({ configured: this.ga4OAuthConfigured(), connected: false });
            }
            this.ga4OAuthError.set(this.describeError(error));
        } finally {
            if (this.isCurrent(scope)) {
                this.ga4Importing.set(false);
                this.isBusy.set(false);
            }
        }
    }

    protected async uploadAndValidate(event: FileUploadHandlerEvent) {
        const scope = this.scope();
        const provider = this.selectedProvider();
        if (!scope || !this.selectedProviderDescriptor() || this.currentJob() || this.isBusy()) return;
        let files = event.files.filter((file) => this.isAcceptedFile(file));
        if (!this.isGa4() && files.length === 0) return;

        this.isBusy.set(true);
        this.errorMessage.set('');
        this.ga4Notice.set(null);
        this.uploadProgress.set(0);
        this.uploadingName.set('');
        this.acknowledged.set(0);
        try {
            if (this.isGa4()) {
                // Check the entire selection before creating an upload, even if
                // the file picker already applied its extension filter.
                const snapshot = await readGa4Snapshot(event.files);
                if (!this.isCurrent(scope)) return;
                if (!snapshot) {
                    this.rejectGa4File();
                    return;
                }
                files = [snapshot];
            }
            this.selectedFiles.set(files);
            const upload = await firstValueFrom(
                this.imports.createUpload(
                    scope.siteId,
                    provider,
                    files.map((file) => ({ filename: file.name, size_bytes: file.size }))
                )
            );

            if (!this.isCurrent(scope)) return;
            let uploadedBytes = 0;
            for (let i = 0; i < files.length; i++) {
                const file = files[i]!;
                this.uploadingName.set(file.name);
                const target = upload.files[i]!;
                const chunkSize = upload.chunk_size || 8 * 1024 * 1024;
                for (let offset = 0; offset < file.size; offset += chunkSize) {
                    const chunk = file.slice(offset, Math.min(offset + chunkSize, file.size), provider === 'ga4' ? 'application/octet-stream' : '');
                    await firstValueFrom(this.imports.uploadChunk(scope.siteId, upload.import_id, target.id, offset, chunk));
                    if (!this.isCurrent(scope)) return;
                    uploadedBytes += chunk.size;
                    this.acknowledged.set(uploadedBytes);
                    this.uploadProgress.set(Math.round((uploadedBytes / this.selectedFileBytes()) * 100));
                }
            }

            const job = await firstValueFrom(this.imports.validate(scope.siteId, upload.import_id));
            if (!this.isCurrent(scope)) return;
            this.currentJob.set(job);
            this.fileUpload()?.clear();
            this.refreshHistory();
        } catch (error) {
            if (!this.isCurrent(scope)) return;
            if (provider === 'ga4') {
                if (error instanceof HttpErrorResponse && error.status === 409) {
                    const notice = ga4Conflict(error.error);
                    this.ga4Notice.set(notice);
                    if (notice.id) this.refreshHistory();
                } else {
                    const rejected = error instanceof HttpErrorResponse && (error.status === 400 || error.status === 413);
                    this.ga4Notice.set({ key: rejected ? 'imports.ga4.rejected' : 'imports.errors.generic' });
                }
            } else {
                this.errorMessage.set(this.describeError(error));
            }
        } finally {
            if (this.isCurrent(scope)) this.isBusy.set(false);
        }
    }

    protected async startImport() {
        const scope = this.scope();
        const job = this.currentJob();
        if (!scope || job?.site_id !== scope.siteId || job.status !== 'validated' || this.isBusy() || this.deletingId() === job.id || this.awaitingHistory()) return;

        this.isBusy.set(true);
        this.errorMessage.set('');
        this.ga4Notice.set(null);
        try {
            const started = await firstValueFrom(this.imports.start(scope.siteId, job.id));
            if (!this.isCurrent(scope)) return;
            this.currentJob.set(started);
            if (['queued', 'running', 'validating'].includes(started.status)) {
                this.pollImport(scope, job.id);
            } else {
                this.refreshHistory();
            }
        } catch (error) {
            if (!this.isCurrent(scope)) return;
            // A lost response can still mean the runner accepted the job.
            if (job.provider === 'ga4') this.ga4Notice.set({ key: 'imports.ga4.retry' });
            else this.errorMessage.set(this.describeError(error));
            this.refreshHistory();
        } finally {
            if (this.isCurrent(scope)) this.isBusy.set(false);
        }
    }

    protected refreshHistory() {
        const scope = this.scope();
        if (!scope) return;
        const current = this.currentJob();
        this.historyRequest?.unsubscribe();
        this.loadingHistory.set(true);
        this.historyFailed.set(false);
        this.historyRequest = this.imports.list(scope.siteId).subscribe({
            next: (response) => {
                if (!this.isCurrent(scope)) return;
                const jobs = response.imports.filter((job) => job.site_id === scope.siteId && job.status !== 'deleted');
                this.history.set(jobs);
                const pending = this.pendingDelete();
                if (pending && !jobs.some((job) => job.id === pending.id && job.provider === pending.provider && job.status === pending.status)) this.pendingDelete.set(null);
                if (!this.historyJob()) this.historyId.set('');
                this.loadingHistory.set(false);
                if (current && this.currentJob() === current) {
                    this.reconcileJob(
                        scope,
                        jobs.find((job) => job.id === current.id && job.provider === current.provider)
                    );
                } else this.openRequestedJob(scope);
            },
            error: () => {
                if (!this.isCurrent(scope)) return;
                this.history.set([]);
                this.historyId.set('');
                this.loadingHistory.set(false);
                this.pendingDelete.set(null);
                this.historyFailed.set(true);
            }
        });
    }

    private reconcileJob(scope: ImportScope, job: ImportJob | undefined) {
        if (!job) {
            this.resetFlow();
            return;
        }

        this.currentJob.set(job);
        if (job.status !== 'validated') {
            this.ga4Notice.set(null);
            this.errorMessage.set('');
        }
        this.pollFailed.set(false);
        if (['queued', 'running', 'validating'].includes(job.status)) {
            if (!this.pollRequest || this.pollRequest.closed) this.pollImport(scope, job.id);
        } else {
            this.pollRequest?.unsubscribe();
        }
    }

    protected originalRange(job: ImportJob): string {
        const start = job.manifest?.date_start?.slice(0, 10);
        const end = job.manifest?.date_end?.slice(0, 10);
        return start && end ? `${start} – ${end}` : '';
    }

    private rememberOrigin(job: ImportJob, event?: MouseEvent) {
        const scope = this.scope();
        const trigger = event?.target instanceof Element ? event.target.closest('button') : null;
        this.dialogOrigin = scope && trigger ? { scope, jobId: job.id, trigger } : undefined;
    }

    protected restoreFocus() {
        const origin = this.dialogOrigin;
        if (!origin || this.historyJob() || this.pendingDelete()) return;
        this.dialogOrigin = undefined;
        if (!this.isCurrent(origin.scope)) return;

        // After deletion the table may reuse the same button for another row.
        if (origin.trigger.isConnected && !origin.trigger.disabled && this.history().some((job) => job.id === origin.jobId)) {
            origin.trigger.focus({ preventScroll: true });
        } else {
            this.historyTitle()?.nativeElement.focus();
        }
    }

    protected openHistory(job: ImportJob, event: MouseEvent) {
        this.rememberOrigin(job, event);
        this.historyId.set(job.id);
    }

    protected requestDelete(job: ImportJob, event?: MouseEvent) {
        this.rememberOrigin(job, event);
        this.pendingDelete.set(job);
    }

    protected async deleteImport(job: ImportJob) {
        const scope = this.scope();
        if (!scope || job.site_id !== scope.siteId || this.deletingId() || this.isBusy() || ['queued', 'running', 'validating'].includes(job.status)) return;
        if (this.pendingDelete() !== job || (this.isSeparateGa4History(job) && job.status === 'completed' && !this.originalRange(job))) return;
        this.deletingId.set(job.id);
        if (this.historyId() === job.id) this.historyId.set('');
        this.errorMessage.set('');
        this.ga4Notice.set(null);
        try {
            await firstValueFrom(this.imports.delete(scope.siteId, job.id));
            if (!this.isCurrent(scope)) return;
            if (this.currentJob()?.id === job.id) this.resetFlow();
            this.history.update((jobs) => jobs.filter((item) => item.id !== job.id));
            this.refreshHistory();
        } catch (error) {
            if (!this.isCurrent(scope)) return;
            if (job.provider === 'ga4') this.ga4Notice.set({ key: 'imports.ga4.retry' });
            else this.errorMessage.set(this.describeError(error));
        } finally {
            if (this.isCurrent(scope)) {
                this.deletingId.set('');
                this.pendingDelete.set(null);
            }
        }
    }

    protected statusSeverity(status: string): 'success' | 'info' | 'warn' | 'danger' | 'secondary' {
        switch (status) {
            case 'completed':
            case 'validated':
                return 'success';
            case 'queued':
            case 'running':
            case 'validating':
                return 'info';
            case 'failed':
            case 'validation_failed':
                return 'danger';
            case 'deleted':
                return 'secondary';
            default:
                return 'warn';
        }
    }

    protected formatBytes(bytes: number): string {
        return formatBytes(bytes, localeForLanguage(this.activeLanguage()));
    }

    protected isZipFile(file: File): boolean {
        return file.name.toLowerCase().endsWith('.zip');
    }

    protected listLength(value: readonly unknown[] | null | undefined): number {
        return listLength(value);
    }

    private isAcceptedFile(file: File): boolean {
        return acceptsImportFileExtension(this.selectedProviderDescriptor(), file.name);
    }

    protected retryImporters(): void {
        const scope = this.scope();
        if (scope && this.providerState() === 'failed') this.loadImporters(scope);
    }

    private loadImporters(scope: ImportScope) {
        this.providerState.set('loading');
        this.providerRequest = this.imports.listImporters(scope.siteId).subscribe({
            next: (providers) => {
                if (!this.isCurrent(scope)) return;
                this.providers.set(providers.filter((provider) => provider.key !== 'ga4' || (provider.capabilities?.includes('ga4_web_views') && provider.accepted_extensions.includes('.json'))));
                this.providerState.set('ready');
                this.openRequestedJob(scope);
                if (!this.historyOnly() && !this.selectedProvider() && this.requestedProvider === 'ga4') {
                    const ga4Provider = this.providers().find((provider) => provider.key === 'ga4');
                    this.requestedProvider = null;
                    const oauthOutcome = this.requestedGa4OAuth;
                    this.requestedGa4OAuth = null;
                    if (ga4Provider) {
                        this.selectProvider(ga4Provider);
                        if (oauthOutcome === 'error') {
                            this.ga4OAuthError.set(this.transloco.translate('imports.ga4.oauth.callbackError'));
                        }
                    }
                }
            },
            error: () => {
                if (!this.isCurrent(scope)) return;
                this.providerState.set('failed');
            }
        });
    }

    protected retryPoll() {
        const scope = this.scope();
        const job = this.currentJob();
        if (scope && job?.site_id === scope.siteId && this.pollFailed()) this.pollImport(scope, job.id);
    }

    private pollImport(scope: ImportScope, importId: string) {
        this.pollFailed.set(false);
        this.pollRequest?.unsubscribe();
        this.pollRequest = timer(1500, 2000)
            .pipe(
                exhaustMap(() => this.imports.get(scope.siteId, importId)),
                takeWhile((job) => ['queued', 'running', 'validating'].includes(job.status), true)
            )
            .subscribe({
                next: (job) => {
                    if (!this.isCurrent(scope)) return;
                    this.currentJob.set(job);
                    this.refreshHistory();
                },
                error: () => {
                    if (!this.isCurrent(scope)) return;
                    this.pollFailed.set(true);
                }
            });
    }

    // File import jobs carry a message, not a code. Only map the two exact server diagnostics.
    protected failureKey(job: ImportJob): string | null {
        if (job.provider === 'ga4') return 'imports.ga4.failed';
        if (job.provider !== 'plausible' || job.status !== 'failed') return null;
        switch (job.error) {
            case 'Plausible files could not be matched to the preview. Upload and validate the export again.':
                return 'imports.errors.plausiblePreview';
            case 'Plausible files could not be matched to the preview. Rows from the interrupted import may remain. Deleting this import removes those rows.':
                return 'imports.errors.plausibleInterrupted';
            default:
                return null;
        }
    }

    private describeError(error: unknown): string {
        if (error instanceof HttpErrorResponse && error.status === 409) return this.transloco.translate('imports.ga4.retry');
        if (this.isGa4()) return this.transloco.translate('imports.errors.generic');
        if (typeof error === 'object' && error && 'error' in error) {
            const body = (error as { error?: unknown }).error;
            if (typeof body === 'string' && body.trim()) return body.trim();
        }
        return this.transloco.translate('imports.errors.generic');
    }
}
