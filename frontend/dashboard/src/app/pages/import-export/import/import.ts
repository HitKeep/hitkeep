import { ActivatedRoute, RouterLink } from '@angular/router';
import { formatBytes } from '@pages/ai-agents/ai-agents-page.utils';
import { localeForLanguage } from '@core/i18n/duration-format';
import { DatePipe, DecimalPipe } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, computed, effect, inject, input, signal, untracked, viewChild } from '@angular/core';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { Subscription, exhaustMap, firstValueFrom, takeWhile, timer } from 'rxjs';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { FileUpload, FileUploadHandlerEvent, FileUploadModule, FileRemoveEvent, FileSelectEvent } from '@openng/optimus-ui/fileupload';
import { MessageModule } from '@openng/optimus-ui/message';
import { ProgressBarModule } from '@openng/optimus-ui/progressbar';
import { TagModule } from '@openng/optimus-ui/tag';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { PageState } from '@components/page-state/page-state';
import { AppTable, AppTableCell, AppTableColumn, AppTableSlot } from '@components/table/table';
import { SiteService } from '@features/sites/services/site.service';
import { TeamService } from '@services/team.service';
import { AccessService } from '@services/access.service';
import { ImportJob, ImportManifest, ImportProviderDescriptor, ImportsService } from '@services/imports.service';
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

@Component({
    selector: 'app-imports',
    imports: [RouterLink, DatePipe, DecimalPipe, TranslocoPipe, ButtonModule, CardModule, FileUploadModule, MessageModule, ProgressBarModule, TagModule, PageState, AppTable, AppTableCell, AppTableSlot, DialogShell, Ga4History],
    templateUrl: './import.html',
    styleUrls: ['../transfer.css', './import.css'],
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ImportPage {
    readonly historyOnly = input(false);
    private readonly historyTitle = viewChild<ElementRef<HTMLElement>>('historyTitle');
    protected readonly uploadingName = signal('');
    protected readonly acknowledged = signal(0);
    private requestedJob = inject(ActivatedRoute).snapshot.queryParamMap.get('job');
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
    protected readonly selectedFiles = signal<File[]>([]);
    protected readonly currentJob = signal<ImportJob | null>(null);
    protected readonly history = signal<ImportJob[]>([]);
    protected readonly isBusy = signal(false);
    protected readonly isLoadingProviders = signal(false);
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
        return (job?.status === 'validated' || (job?.provider === 'ga4' && job.status === 'completed')) && (this.loadingHistory() || this.historyFailed());
    });
    private historyRequest?: Subscription;
    private pollRequest?: Subscription;
    private dialogOrigin?: { scope: ImportScope; jobId: string; trigger: HTMLButtonElement };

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

    protected readonly selectedFileBytes = computed(() => this.selectedFiles().reduce((sum, file) => sum + file.size, 0));
    protected readonly manifest = computed(() => this.currentJob()?.manifest ?? null);
    protected readonly additions = computed(() => Math.max(0, (this.manifest()?.rows_accepted ?? 0) - (this.manifest()?.overlap?.estimated_skipped_rows ?? 0)));
    protected readonly manifestDatasets = computed(() => safeList(this.manifest()?.datasets));
    protected readonly eventNamesPreview = computed(() => previewList(this.manifest()?.event_coverage?.event_names, 8));
    protected readonly eventPropertyKeysPreview = computed(() => previewList(this.manifest()?.event_property_coverage?.attributed_property_keys, 8));
    protected readonly availableEventDimensionsPreview = computed(() => previewList(this.manifest()?.event_dimension_coverage?.available, 10));
    protected readonly unavailableEventDimensionsPreview = computed(() => previewList(this.manifest()?.event_dimension_coverage?.unavailable, 10));
    protected readonly showDatasetEventsColumn = computed(() => importManifestHasDatasetEvents(this.manifest()));
    protected readonly datasetColumns = computed<AppTableColumn[]>(() => [
        { field: 'name', headerKey: 'imports.datasets.dataset', frozen: true },
        { field: 'rows_accepted', headerKey: 'imports.datasets.rows', type: 'number', align: 'end', total: true },
        { field: 'pageviews', headerKey: 'imports.datasets.pageviews', type: 'number', align: 'end', total: true },
        ...(this.showDatasetEventsColumn() ? [{ field: 'events', headerKey: 'imports.datasets.events', type: 'number', align: 'end', total: true } satisfies AppTableColumn] : [])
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
                this.isLoadingProviders.set(!!scope);
                this.isBusy.set(false);
                this.deletingId.set('');
                this.pendingDelete.set(null);
                if (!scope) return;

                const providers = this.loadImporters(scope);
                this.refreshHistory();
                onCleanup(() => {
                    providers.unsubscribe();
                    this.historyRequest?.unsubscribe();
                    this.pollRequest?.unsubscribe();
                });
            });
        });
    }

    // Resolve Activity links against the current site's authorized history.
    // Do not accept a job ID from the URL as authority to start an import.
    private openRequestedJob(scope: ImportScope): void {
        if (this.historyOnly() || !this.requestedJob || this.isLoadingProviders() || this.loadingHistory()) return;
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

    protected canOpenGa4(job: ImportJob): boolean {
        return job.provider === 'ga4' && job.status === 'completed' && this.ga4Available() && job.site_id === this.scope()?.siteId && job.id !== this.deletingId();
    }

    protected selectProvider(provider: ImportProviderDescriptor) {
        if (this.isBusy() || this.currentJob() || !this.providers().some((item) => item.key === provider.key)) return;
        this.selectedProvider.set(provider.key);
        this.selectedFiles.set([]);
        this.errorMessage.set('');
        this.ga4Notice.set(null);
        this.uploadProgress.set(0);
        this.fileUpload()?.clear();
    }

    protected changeProvider() {
        if (this.isBusy() || this.currentJob()) return;
        this.selectedProvider.set('');
        this.selectedFiles.set([]);
        this.errorMessage.set('');
        this.ga4Notice.set(null);
        this.uploadProgress.set(0);
        this.fileUpload()?.clear();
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
        this.fileUpload()?.clear();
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
        if (job.status !== 'validated') this.ga4Notice.set(null);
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
        if (this.pendingDelete() !== job || (job.provider === 'ga4' && job.status === 'completed' && !this.originalRange(job))) return;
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

    private loadImporters(scope: ImportScope) {
        return this.imports.listImporters(scope.siteId).subscribe({
            next: (providers) => {
                if (!this.isCurrent(scope)) return;
                this.providers.set(providers.filter((provider) => provider.key !== 'ga4' || (provider.capabilities?.includes('ga4_web_views') && provider.accepted_extensions.includes('.json'))));
                this.isLoadingProviders.set(false);
                this.openRequestedJob(scope);
            },
            error: () => {
                if (!this.isCurrent(scope)) return;
                this.isLoadingProviders.set(false);
                this.errorMessage.set(this.transloco.translate('imports.errors.loadImporters'));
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
