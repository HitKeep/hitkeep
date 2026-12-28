import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, DestroyRef, ElementRef, Injector, afterNextRender, computed, effect, inject, signal, untracked } from '@angular/core';
import { rxResource, toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { EMPTY, Subscription, catchError, finalize, switchMap, tap } from 'rxjs';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { ButtonModule } from '@openng/optimus-ui/button';
import { ChipModule } from '@openng/optimus-ui/chip';
import { ConfirmDialogModule } from '@openng/optimus-ui/confirmdialog';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { MultiSelectModule } from '@openng/optimus-ui/multiselect';
import { SelectModule } from '@openng/optimus-ui/select';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { TagModule } from '@openng/optimus-ui/tag';
import { CrudDialog } from '@components/crud-dialog/crud-dialog';
import { dialogCancelButton, dialogDangerButton } from '@components/dialog-actions/dialog-actions';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { PageFrame } from '@components/page-frame/page-frame';
import { PageState } from '@components/page-state/page-state';
import { SiteScopeSummary, SiteScopeSummaryItem } from '@components/site-scope-summary/site-scope-summary';
import { AppTable, AppTableCell, AppTableColumn, AppTableSlot } from '@components/table/table';
import { TableRowActionItem, TableRowActions } from '@components/table-row-actions/table-row-actions';
import { SiteSelectOption } from '@features/sites/components/site-select-option';
import { SiteService } from '@features/sites/services/site.service';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { ReportDefinition, ReportDefinitionInput, ReportDelivery, ReportFrequency, ReportPreset, ReportPreview, ReportRecipient, ReportRecipientKind, ReportRun, ReportScope, ReportStatus, TeamMember } from '@models/analytics.types';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { ReportDefinitionsService } from '@services/report-definitions.service';
import { TeamService } from '@services/team.service';
import { UserProfileService } from '@services/user-profile.service';
import { ReportEmailPreview } from './report-email-preview';

interface ReportFeedback {
    key: string;
    severity: 'error' | 'success';
}

interface ReportTableRow {
    report: ReportDefinition;
    name: string;
    preset: string;
    scope: string;
    sites: string;
    recipients: string;
    schedule: string;
    status: string;
    nextRun: string;
    nextRunAt: number | null;
    lastOutcome: string;
}

@Component({
    selector: 'app-report-settings',
    imports: [
        FormsModule,
        RouterLink,
        ButtonModule,
        ChipModule,
        ConfirmDialogModule,
        InputTextModule,
        MessageModule,
        MultiSelectModule,
        SelectModule,
        SkeletonModule,
        TagModule,
        CrudDialog,
        DialogShell,
        PageFrame,
        PageState,
        SiteScopeSummary,
        SiteSelectOption,
        TableRowActions,
        AppTable,
        AppTableCell,
        AppTableSlot,
        ReportEmailPreview,
        TranslocoPipe
    ],
    providers: [ConfirmationService],
    templateUrl: './report-settings.html',
    styleUrl: './report-settings.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ReportSettings {
    private readonly service = inject(ReportDefinitionsService);
    private readonly bootstrap = inject(DashboardBootstrapService);
    private readonly teamService = inject(TeamService);
    private readonly profileService = inject(UserProfileService);
    private readonly siteService = inject(SiteService);
    private readonly transloco = inject(TranslocoService);
    private readonly activeLanguage = injectActiveLang();
    private readonly dates = computed(() => new Intl.DateTimeFormat(localeForLanguage(this.activeLanguage()), { dateStyle: 'medium', timeStyle: 'short' }));
    private readonly route = inject(ActivatedRoute);
    private readonly injector = inject(Injector);
    private readonly elementRef = inject<ElementRef<HTMLElement>>(ElementRef);
    private readonly confirmationService = inject(ConfirmationService);

    protected readonly reports = this.service.reports;
    protected readonly isLoading = this.service.isLoading;
    protected readonly mailAvailable = computed(() => this.bootstrap.status()?.mail_delivery?.available === true);
    protected readonly currentUserID = computed(() => this.profileService.profile()?.id ?? '');
    protected readonly canCreateTeamReport = computed(() => ['owner', 'admin'].includes(this.teamService.activeTeam()?.role ?? ''));
    protected readonly externalRecipientsLocked = computed(() => this.externalRecipientsLockedForTeam(this.draft().scope === 'team' ? this.draft().tenant_id : undefined));
    protected readonly members = signal<TeamMember[]>([]);
    // Match both kinds by address, even while the member directory is loading.
    private readonly optedOutEmails = computed(() => {
        const recipients = this.editingReport()?.recipients ?? [];
        return new Set(recipients.filter((recipient) => recipient.opted_out_at).map((recipient) => recipient.email.trim().toLocaleLowerCase('en-US')));
    });
    protected readonly memberOptions = computed(() => {
        const unsubscribed = new Set(
            this.editingReport()
                ?.recipients.filter((recipient) => recipient.opted_out_at)
                .map((recipient) => recipient.user_id)
        );
        return this.members().map((member) => ({
            label: this.recipientOptionLabel(member.email, unsubscribed.has(member.user_id)),
            value: member.user_id
        }));
    });
    protected readonly editorVisible = signal(false);
    protected readonly historyVisible = signal(false);
    private readonly editingReport = signal<ReportDefinition | null>(null);
    protected readonly editingReportID = computed(() => this.editingReport()?.id ?? null);
    protected readonly preview = signal<ReportPreview | null>(null);
    protected readonly runs = signal<ReportRun[]>([]);
    protected readonly historyReport = signal<ReportDefinition | null>(null);
    private listRequest?: Subscription;
    private historyRequest?: Subscription;
    protected readonly saveState = signal<'idle' | 'saving'>('idle');
    protected readonly reportActionID = signal<string | null>(null);
    protected readonly historyActionID = signal<string | null>(null);
    protected readonly historyLoading = signal(false);
    protected readonly previewLoading = signal(false);
    protected readonly previewAudience = signal<ReportRecipientKind>('member');
    protected readonly hasExternalRecipients = computed(() => this.draft().external_recipient_emails.length > 0);
    protected readonly externalScopeChanged = computed(() => {
        const saved = this.editingReport();
        if (!saved || !this.hasExternalRecipients()) return false;
        const draft = this.draft();
        return (
            saved.preset !== draft.preset || saved.schedule.frequency !== draft.schedule.frequency || saved.site_mode !== draft.site_mode || saved.sites.length !== draft.site_ids.length || saved.sites.some((site) => !draft.site_ids.includes(site.id))
        );
    });
    protected readonly externalEditBlocked = computed(() => {
        if (!this.externalRecipientsLocked() || !this.hasExternalRecipients()) return false;
        const saved = this.editingReport();
        if (!saved || this.externalScopeChanged()) return true;
        const addresses = new Set(saved.recipients.filter((recipient) => recipient.kind === 'external').map((recipient) => recipient.email.trim().toLowerCase()));
        return this.draft().external_recipient_emails.some((email) => !addresses.has(email.trim().toLowerCase()));
    });
    protected readonly effectivePreviewAudience = computed<ReportRecipientKind>(() => (this.hasExternalRecipients() ? this.previewAudience() : 'member'));
    /** Identifies the draft and audience a preview was rendered for. */
    private readonly previewKey = computed(() => JSON.stringify([this.editingReportID(), this.draft(), this.effectivePreviewAudience(), this.externalRecipientsLocked()]));
    private previewRequest?: Subscription;
    private readonly renderedPreviewKey = signal('');
    protected readonly previewStale = computed(() => this.preview() !== null && this.renderedPreviewKey() !== this.previewKey());
    protected readonly membersLoading = signal(false);
    protected readonly membersError = signal(false);
    protected readonly initialLoadError = signal(false);
    protected readonly listFeedback = signal<ReportFeedback | null>(null);
    protected readonly dialogFeedback = signal<ReportFeedback | null>(null);
    protected readonly historyFeedback = signal<ReportFeedback | null>(null);
    protected readonly draft = signal<ReportDefinitionInput>(this.emptyDraft());
    // The report list spans memberships. The global site picker only holds the active team's sites.
    protected readonly otherTeamID = computed(() => {
        const draft = this.draft();
        return draft.scope === 'team' && draft.tenant_id !== this.teamService.activeTeamId() ? draft.tenant_id : undefined;
    });
    protected readonly otherTeamName = computed(() => this.teamService.teams().find((team) => team.id === this.otherTeamID())?.name);
    protected readonly siteDirectory = rxResource({
        params: () => (this.editorVisible() ? this.otherTeamID() : undefined),
        stream: () => this.siteService.fetchSitesByTeam()
    });
    protected readonly sites = computed(() => {
        const id = this.otherTeamID();
        if (!id) return this.siteService.sites();
        if (this.siteDirectory.isLoading() || !this.siteDirectory.hasValue()) return [];
        return this.siteDirectory.value().find((team) => team.id === id)?.sites ?? [];
    });
    protected readonly externalEmailInput = signal('');
    protected readonly externalEmailError = signal('');
    private readonly query = toSignal(this.route.queryParamMap, { initialValue: this.route.snapshot.queryParamMap });
    private readonly reportsLoaded = signal(false);
    protected readonly focusedReportID = computed(() => (this.reportsLoaded() ? this.query().get('report') : null));
    protected readonly linkedMemberReport = computed(() => {
        const id = this.focusedReportID();
        const row = id && this.reportTableRows().find((candidate) => candidate.report.id === id);
        return row && !this.canManage(row.report) ? row : null;
    });

    // Keep the email preview live: re-render shortly after the draft settles.
    private readonly autoPreview = effect((onCleanup) => {
        if (!this.editorVisible() || !this.formValid()) return;
        const key = this.previewKey();
        const timer = setTimeout(() => {
            if (this.renderedPreviewKey() !== key) this.previewReport();
        }, 600);
        onCleanup(() => {
            clearTimeout(timer);
            this.previewRequest?.unsubscribe();
        });
    });
    private memberRequest?: Subscription;
    protected readonly reportColumns: AppTableColumn<ReportTableRow>[] = [
        { field: 'name', headerKey: 'common.columns.name', frozen: true },
        { field: 'scope', headerKey: 'settings.reports.scopeSites', type: 'enum', groupable: true, exportValue: (row) => [row.scope, row.sites].filter(Boolean).join(' · ') },
        { field: 'recipients', headerKey: 'settings.reports.recipients.label' },
        { field: 'schedule', headerKey: 'settings.reports.schedule.label' },
        { field: 'nextRunAt', headerKey: 'settings.reports.nextRun', type: 'date', exportValue: (row) => row.nextRun },
        { field: 'lastOutcome', headerKey: 'settings.reports.lastOutcome', type: 'enum' }
    ];
    protected readonly reportRowActions = (row: ReportTableRow) => this.reportActions(row.report);
    protected readonly isFocusedReport = (row: ReportTableRow) => row.report.id === this.focusedReportID();
    protected readonly reportActionLoading = (row: ReportTableRow) => this.reportActionID() === row.report.id;

    protected readonly reportTableRows = computed<ReportTableRow[]>(() => {
        this.activeLanguage();
        return this.reports().map((report) => ({
            report,
            name: report.name,
            preset: this.presetLabel(report.preset),
            scope: this.transloco.translate(`settings.reports.scope.${report.scope}`),
            sites: this.siteLabel(report),
            recipients: this.recipientLabel(report),
            schedule: `${this.cadenceLabel(report)} ${report.schedule.local_time} ${report.schedule.timezone}`,
            status: this.transloco.translate(`settings.reports.status.${report.status}`),
            nextRun: this.formatDate(report.next_run_at),
            nextRunAt: report.next_run_at ? Date.parse(report.next_run_at) : null,
            lastOutcome: report.last_outcome ? this.transloco.translate(`settings.reports.runStatus.${report.last_outcome.status}`) : this.transloco.translate('settings.reports.notAvailable')
        }));
    });
    protected readonly reportStatusOptions = computed(() => {
        this.activeLanguage();
        return (['draft', 'active', 'paused'] as const).map((value) => ({ label: this.transloco.translate(`settings.reports.status.${value}`), value }));
    });
    protected readonly timeOptions = Array.from({ length: 96 }, (_, index) => {
        const hour = Math.floor(index / 4)
            .toString()
            .padStart(2, '0');
        const minute = ((index % 4) * 15).toString().padStart(2, '0');
        const value = `${hour}:${minute}`;
        return { label: value, value };
    });
    protected readonly timezoneOptions = this.buildTimezoneOptions();
    protected readonly weekdayOptions = computed(() => {
        this.activeLanguage();
        return Array.from({ length: 7 }, (_, value) => ({ label: this.transloco.translate(`settings.reports.weekdays.${value}`), value }));
    });
    protected readonly monthDayOptions = Array.from({ length: 28 }, (_, index) => ({ label: String(index + 1), value: index + 1 }));

    constructor() {
        inject(DestroyRef).onDestroy(() => {
            this.listRequest?.unsubscribe();
            this.historyRequest?.unsubscribe();
            this.memberRequest?.unsubscribe();
        });
        effect(() => {
            const id = this.focusedReportID();
            // Changing the list or closing the editor must not reopen the same link.
            if (id) untracked(() => this.openDeepLinkedReport(id));
        });
        this.loadReports();
    }

    protected refresh(): void {
        if (this.isLoading()) return;
        this.loadReports();
    }

    protected openCreate(): void {
        this.editingReport.set(null);
        this.draft.set(this.emptyDraft());
        this.resetEditorState();
        this.loadMembers();
        this.editorVisible.set(true);
    }

    protected openEdit(report: ReportDefinition): void {
        this.editingReport.set(report);
        this.draft.set({
            name: report.name,
            scope: report.scope,
            tenant_id: report.tenant_id,
            preset: report.preset,
            site_mode: report.site_mode,
            site_ids: report.sites.map((site) => site.id),
            recipient_user_ids: report.recipients.filter((recipient) => recipient.kind === 'member' && !!recipient.user_id).map((recipient) => recipient.user_id!),
            external_recipient_emails: report.recipients.filter((recipient) => recipient.kind === 'external').map((recipient) => recipient.email),
            schedule: { ...report.schedule },
            status: report.status
        });
        this.resetEditorState();
        this.loadMembers(report.tenant_id);
        this.editorVisible.set(true);
    }

    protected duplicate(report: ReportDefinition): void {
        // The cached list may predate an unsubscribe. A new team report needs an explicit audience.
        this.openEdit(report.scope === 'team' ? { ...report, recipients: [] } : report);
        this.editingReport.set(null);
        this.draft.update((draft) => ({ ...draft, name: this.transloco.translate('settings.reports.copyName', { name: report.name }), status: 'draft' }));
    }

    protected onEditorVisibleChange(visible: boolean): void {
        this.editorVisible.set(visible);
        if (!visible) this.dialogFeedback.set(null);
    }

    protected closeEditor(): void {
        if (this.saveState() === 'saving') return;
        this.editorVisible.set(false);
        this.dialogFeedback.set(null);
    }

    protected onHistoryVisibleChange(visible: boolean): void {
        this.historyVisible.set(visible);
        if (visible) return;
        this.historyRequest?.unsubscribe();
        this.historyFeedback.set(null);
        this.runs.set([]);
    }

    protected restoreHistoryFocus(): void {
        const report = this.historyReport();
        if (this.historyVisible() || !report) return;
        this.historyReport.set(null);
        // Desktop and mobile rows coexist. Only the visible action button takes focus.
        for (const row of this.reportRows(report.id)) {
            const button = row.querySelector<HTMLButtonElement>('app-table-row-actions button');
            button?.focus();
            if (button?.matches(':focus')) return;
        }
    }

    private reportRows(reportID: string): HTMLElement[] {
        const rows = this.elementRef.nativeElement.querySelectorAll<HTMLElement>('[data-row-key], [data-report-id]');
        return Array.from(rows).filter((row) => (row.dataset['rowKey'] ?? row.dataset['reportId']) === reportID);
    }

    protected setField<K extends keyof ReportDefinitionInput>(key: K, value: ReportDefinitionInput[K]): void {
        this.draft.update((draft) => ({ ...draft, [key]: value }));
    }

    protected setScheduleField(key: keyof ReportDefinitionInput['schedule'], value: string | number | undefined): void {
        this.draft.update((draft) => ({ ...draft, schedule: { ...draft.schedule, [key]: value } }));
    }

    protected setScope(scope: ReportScope): void {
        if (this.editingReport()) return;
        const userID = this.currentUserID();
        const teamID = this.teamService.activeTeamId();
        this.draft.update((draft) => ({
            ...draft,
            scope,
            tenant_id: scope === 'team' ? teamID : undefined,
            site_mode: scope === 'team' ? 'selected' : draft.site_mode,
            site_ids: this.otherTeamID() ? [] : draft.site_ids,
            recipient_user_ids: userID ? [userID] : [],
            external_recipient_emails: []
        }));
        this.loadMembers(this.draft().tenant_id);
    }

    protected setPreset(preset: ReportPreset): void {
        this.draft.update((draft) => {
            const siteIDs = draft.site_ids.length ? [draft.site_ids[0]!] : this.sites()[0] ? [this.sites()[0]!.id] : [];
            const schedule = { ...draft.schedule };
            if (preset === 'opportunity_brief' && schedule.frequency === 'monthly') {
                schedule.frequency = 'weekly';
                schedule.weekly_day = 1;
                delete schedule.monthly_day;
            }
            return {
                ...draft,
                preset,
                site_mode: preset === 'portfolio_digest' ? draft.site_mode : 'selected',
                site_ids: preset === 'portfolio_digest' ? draft.site_ids : siteIDs,
                schedule
            };
        });
    }

    protected setFrequency(frequency: ReportFrequency): void {
        this.draft.update((draft) => {
            const schedule = { frequency, timezone: draft.schedule.timezone, local_time: draft.schedule.local_time } as ReportDefinitionInput['schedule'];
            if (frequency === 'weekly') schedule.weekly_day = draft.schedule.weekly_day ?? 1;
            if (frequency === 'monthly') schedule.monthly_day = draft.schedule.monthly_day ?? 1;
            return { ...draft, schedule };
        });
    }

    protected selectedSiteID(): string {
        return this.draft().site_ids[0] ?? '';
    }

    protected setSelectedSite(siteID: string): void {
        this.setField('site_ids', siteID ? [siteID] : []);
    }

    protected previewReport(): void {
        if (!this.formValid() || this.previewLoading()) return;
        if (this.dialogFeedback()?.key === 'settings.reports.errors.preview') this.dialogFeedback.set(null);
        this.previewLoading.set(true);
        const requestKey = this.previewKey();
        this.previewRequest = this.service
            .preview({ ...this.draft(), status: 'draft' }, this.editingReportID() ?? undefined, this.effectivePreviewAudience())
            .pipe(finalize(() => this.previewLoading.set(false)))
            .subscribe({
                next: (preview) => {
                    if (!this.editorVisible() || this.previewKey() !== requestKey) return;
                    this.preview.set(preview);
                    this.renderedPreviewKey.set(requestKey);
                },
                error: () => {
                    if (this.editorVisible() && this.previewKey() === requestKey && !this.dialogFeedback()) this.dialogFeedback.set({ key: 'settings.reports.errors.preview', severity: 'error' });
                }
            });
    }

    protected save(): void {
        const draft = this.draft();
        const status = draft.status;
        if (!this.formValid() || (status === 'active' && !this.mailAvailable())) return;
        this.saveState.set('saving');
        this.dialogFeedback.set(null);
        const original = this.editingReport();
        const request = original
            ? this.service.update(original.id, {
                  expected_updated_at: original.updated_at,
                  name: draft.name,
                  preset: draft.preset,
                  site_mode: draft.site_mode,
                  site_ids: draft.site_ids,
                  recipient_user_ids: draft.recipient_user_ids,
                  external_recipient_emails: draft.external_recipient_emails,
                  schedule: draft.schedule,
                  status: draft.status
              })
            : this.service.create(draft);
        request.pipe(finalize(() => this.saveState.set('idle'))).subscribe({
            next: () => {
                this.editorVisible.set(false);
                this.listFeedback.set({ key: 'settings.reports.saved', severity: 'success' });
            },
            error: (error: unknown) => this.dialogFeedback.set(this.updateError(error, 'settings.reports.errors.save'))
        });
    }

    protected toggle(report: ReportDefinition): void {
        const status: ReportStatus = report.status === 'active' ? 'paused' : 'active';
        if (status === 'active' && !this.mailAvailable()) return;
        this.beginReportAction(report.id);
        this.service
            .update(report.id, status === 'paused' ? { status } : { status, expected_updated_at: report.updated_at })
            .pipe(finalize(() => this.reportActionID.set(null)))
            .subscribe({
                next: () => this.listFeedback.set({ key: 'settings.reports.saved', severity: 'success' }),
                error: (error: unknown) => this.listFeedback.set(this.updateError(error, 'settings.reports.errors.action'))
            });
    }

    protected confirmRemove(report: ReportDefinition): void {
        this.confirmationService.confirm({
            message: this.transloco.translate('settings.reports.deleteConfirm', { name: report.name }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('common.actions.delete')),
            accept: () => this.remove(report)
        });
    }

    protected testSend(report: ReportDefinition): void {
        if (!this.mailAvailable()) return;
        this.beginReportAction(report.id);
        this.service
            .testSend(report.id)
            .pipe(finalize(() => this.reportActionID.set(null)))
            .subscribe({
                next: () => this.listFeedback.set({ key: 'settings.reports.testAccepted', severity: 'success' }),
                error: () => this.listFeedback.set({ key: 'settings.reports.errors.test', severity: 'error' })
            });
    }

    protected openHistory(report: ReportDefinition): void {
        this.historyRequest?.unsubscribe();
        this.historyReport.set(report);
        this.historyVisible.set(true);
        this.reloadHistory();
    }

    protected reloadHistory(): void {
        const report = this.historyReport();
        if (!report || !this.historyVisible() || this.historyLoading() || this.historyActionID()) return;
        this.historyFeedback.set(null);
        this.historyRequest = this.loadHistory(report.id).subscribe();
    }

    private loadHistory(reportID: string) {
        this.runs.set([]);
        this.historyLoading.set(true);
        return this.service.runs(reportID).pipe(
            tap((runs) => this.runs.set(runs.filter((run) => run.report_id === reportID))),
            catchError(() => {
                this.historyFeedback.set({ key: 'settings.reports.errors.history', severity: 'error' });
                return EMPTY;
            }),
            finalize(() => this.historyLoading.set(false))
        );
    }

    protected canRetry(run: ReportRun): boolean {
        const report = this.historyReport();
        return this.historyVisible() && report?.status === 'active' && run.report_id === report.id && (run.status === 'failed' || run.status === 'partial') && this.canManage(report);
    }

    protected retry(run: ReportRun): void {
        if (!this.canRetry(run) || !this.mailAvailable() || this.historyActionID() || !this.runs().includes(run)) return;
        this.historyFeedback.set(null);
        this.historyActionID.set(run.id);
        this.historyRequest = this.service
            .retry(run.id)
            .pipe(
                switchMap(() => {
                    this.historyFeedback.set({ key: 'settings.reports.retryQueued', severity: 'success' });
                    return this.loadHistory(run.report_id);
                }),
                finalize(() => this.historyActionID.set(null))
            )
            .subscribe({
                error: (error: unknown) => {
                    const empty = error instanceof HttpErrorResponse && error.status === 409 && error.error?.code === 'no_retryable_deliveries';
                    this.historyFeedback.set({ key: empty ? 'settings.reports.retryUnavailable' : 'settings.reports.errors.action', severity: 'error' });
                }
            });
    }

    protected resubscribe(report: ReportDefinition): void {
        this.beginReportAction(report.id);
        this.service
            .resubscribe(report.id, this.currentUserID())
            .pipe(finalize(() => this.reportActionID.set(null)))
            .subscribe({
                next: () => {
                    this.loadReports();
                    this.listFeedback.set({ key: 'settings.reports.resubscribed', severity: 'success' });
                },
                error: () => this.listFeedback.set({ key: 'settings.reports.errors.action', severity: 'error' })
            });
    }

    protected addExternalRecipient(): void {
        if (this.externalRecipientsLocked()) {
            this.externalEmailError.set(this.transloco.translate('settings.reports.recipients.proRequired'));
            return;
        }
        const email = this.externalEmailInput().trim().toLocaleLowerCase('en-US');
        this.externalEmailError.set('');
        if (!this.validEmail(email)) {
            this.externalEmailError.set(this.transloco.translate('settings.reports.recipients.invalidEmail'));
            return;
        }
        const member = this.members().find((candidate) => candidate.email.trim().toLocaleLowerCase('en-US') === email);
        if (member) {
            this.draft.update((draft) => ({
                ...draft,
                recipient_user_ids: [...new Set([...draft.recipient_user_ids, member.user_id])],
                external_recipient_emails: draft.external_recipient_emails.filter((candidate) => candidate !== email)
            }));
            this.externalEmailInput.set('');
            return;
        }
        if (this.draft().external_recipient_emails.includes(email)) {
            this.externalEmailInput.set('');
            return;
        }
        if (this.draft().external_recipient_emails.length >= 25) {
            this.externalEmailError.set(this.transloco.translate('settings.reports.recipients.limit'));
            return;
        }
        this.draft.update((draft) => ({ ...draft, external_recipient_emails: [...draft.external_recipient_emails, email] }));
        this.externalEmailInput.set('');
    }

    protected removeExternalDraft(email: string): void {
        this.draft.update((draft) => ({ ...draft, external_recipient_emails: draft.external_recipient_emails.filter((candidate) => candidate !== email) }));
        this.externalEmailError.set('');
    }

    protected resendConfirmation(report: ReportDefinition, recipient: ReportRecipient): void {
        if (!this.mailAvailable()) return;
        if (this.externalRecipientsLockedForTeam(report.tenant_id)) {
            this.listFeedback.set({ key: 'settings.reports.recipients.proRequired', severity: 'error' });
            return;
        }
        this.beginReportAction(report.id);
        this.service
            .resendConfirmation(report.id, recipient.id, report.updated_at)
            .pipe(finalize(() => this.reportActionID.set(null)))
            .subscribe({
                next: () => {
                    this.loadReports();
                    this.listFeedback.set({ key: 'settings.reports.recipients.resent', severity: 'success' });
                },
                error: (error: unknown) => {
                    if (error instanceof HttpErrorResponse && error.status === 502 && error.error?.code === 'smtp_send_failed') {
                        // The server can record a failed invitation. Invalidate an older list read or refresh now.
                        if (this.isLoading()) this.reports.update((reports) => [...reports]);
                        else this.loadReports();
                    }
                    this.listFeedback.set(this.updateError(error, 'settings.reports.recipients.resendFailed'));
                }
            });
    }

    protected confirmRemoveExternalRecipient(report: ReportDefinition, recipient: ReportRecipient): void {
        this.confirmationService.confirm({
            message: this.transloco.translate('settings.reports.recipients.removeConfirm', { email: recipient.email }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('common.actions.remove')),
            accept: () => this.removeExternalRecipient(report, recipient)
        });
    }

    protected isOptedOut(report: ReportDefinition): boolean {
        return report.recipients.some((recipient) => recipient.user_id === this.currentUserID() && !!recipient.opted_out_at);
    }

    protected canManage(report: ReportDefinition): boolean {
        if (report.scope === 'personal') return report.owner_user_id === this.currentUserID();
        return ['owner', 'admin'].includes(this.teamService.teams().find((team) => team.id === report.tenant_id)?.role ?? '');
    }

    protected formValid(): boolean {
        const draft = this.draft();
        const saved = this.editingReport();
        if (saved && (!this.canManage(saved) || saved.scope !== draft.scope || saved.tenant_id !== draft.tenant_id)) return false;
        if (this.otherTeamID() && draft.site_ids.some((id) => !this.sites().some((site) => site.id === id))) return false;
        const sitesValid = draft.site_mode === 'all_accessible' ? draft.scope === 'personal' : draft.site_ids.length > 0;
        const externalRecipientsValid = !this.hasExternalRecipients() || (draft.scope === 'team' && !this.externalEditBlocked());
        const recipientsValid =
            externalRecipientsValid && draft.recipient_user_ids.length + draft.external_recipient_emails.length > 0 && draft.external_recipient_emails.length <= 25 && draft.external_recipient_emails.every((email) => this.validEmail(email.trim()));
        return !!draft.name.trim() && sitesValid && recipientsValid && !!draft.schedule.timezone && /^([01]\d|2[0-3]):(00|15|30|45)$/.test(draft.schedule.local_time);
    }

    protected presetLabel(preset: ReportPreset): string {
        return this.transloco.translate(`settings.reports.presets.${preset}.title`);
    }

    protected cadenceLabel(report: ReportDefinition): string {
        return this.transloco.translate(`settings.reports.frequency.${report.schedule.frequency}.label`);
    }

    protected statusSeverity(status: string): 'success' | 'warn' | 'secondary' | 'danger' {
        if (status === 'active' || status === 'completed' || status === 'accepted') return 'success';
        if (status === 'failed' || status === 'partial') return 'danger';
        if (status === 'paused') return 'warn';
        return 'secondary';
    }

    protected reportStatusIconClass(status: ReportStatus): string {
        if (status === 'active') return 'pi pi-check-circle hk-status-icon hk-status-icon--ok';
        if (status === 'paused') return 'pi pi-pause-circle hk-status-icon hk-status-icon--warn';
        return 'pi pi-pencil hk-status-icon hk-status-icon--muted';
    }

    protected lastOutcomeIconClass(status?: string): string {
        if (status === 'completed' || status === 'accepted') return 'pi pi-check-circle hk-status-icon hk-status-icon--ok';
        if (status === 'failed' || status === 'partial') return 'pi pi-times-circle hk-status-icon hk-status-icon--error';
        if (status === 'queued' || status === 'running' || status === 'sending') return 'pi pi-clock hk-status-icon hk-status-icon--warn';
        if (status === 'skipped') return 'pi pi-ban hk-status-icon hk-status-icon--muted';
        return 'pi pi-minus-circle hk-status-icon hk-status-icon--muted';
    }

    protected recipientStateIconClass(recipient: ReportRecipient): string {
        const state = this.recipientState(recipient);
        if (state === 'confirmed') return 'pi pi-check-circle hk-status-icon hk-status-icon--ok';
        if (state === 'invitation_failed') return 'pi pi-times-circle hk-status-icon hk-status-icon--error';
        if (state === 'pending_confirmation') return 'pi pi-clock hk-status-icon hk-status-icon--warn';
        return 'pi pi-ban hk-status-icon hk-status-icon--muted';
    }

    protected formatDate(value?: string): string {
        if (!value) return this.transloco.translate('settings.reports.notAvailable');
        return this.dates().format(new Date(value));
    }

    protected siteLabel(report: ReportDefinition): string {
        if (report.site_mode === 'all_accessible') return this.transloco.translate('settings.reports.allAccessibleSites');
        return report.sites.map((site) => site.domain).join(', ');
    }

    protected siteScopeSummaryItems(report: ReportDefinition): SiteScopeSummaryItem[] {
        if (report.site_mode === 'all_accessible') {
            return [{ id: 'all-accessible', label: this.transloco.translate('settings.reports.allAccessibleSites') }];
        }
        return report.sites.map((site) => ({ id: site.id, label: site.domain }));
    }

    protected siteScopeCountLabel(report: ReportDefinition): string {
        return this.transloco.translate('settings.reports.siteCount', { count: report.sites.length });
    }

    protected recipientOptionLabel(email: string, memberOptedOut = false): string {
        if (!memberOptedOut && !this.optedOutEmails().has(email.trim().toLocaleLowerCase('en-US'))) return email;
        this.activeLanguage();
        return email + ' (' + this.transloco.translate('settings.reports.recipientStatus.opted_out') + ')';
    }

    protected recipientLabel(report: ReportDefinition): string {
        return report.recipients.map((recipient) => recipient.email).join(', ');
    }

    protected visibleRecipients(report: ReportDefinition): ReportRecipient[] {
        return report.recipients.slice(0, 2);
    }

    protected deliveryRecipientLabel(delivery: ReportDelivery): string {
        return delivery.recipient_email || this.transloco.translate('settings.reports.history.unavailable');
    }

    protected recipientState(recipient: ReportRecipient): string {
        if (recipient.status === 'opted_out') return 'opted_out';
        if (recipient.invitation_state === 'failed') return 'invitation_failed';
        if (recipient.status === 'pending_confirmation' && recipient.confirmation_expires_at && new Date(recipient.confirmation_expires_at).getTime() <= Date.now()) return 'expired';
        return recipient.status;
    }

    protected reportActions(report: ReportDefinition): TableRowActionItem[] {
        const actions: TableRowActionItem[] = [
            {
                label: this.transloco.translate('settings.reports.actions.history'),
                icon: 'pi pi-history',
                command: () => this.openHistory(report)
            }
        ];
        if (this.isOptedOut(report)) {
            actions.push({
                label: this.transloco.translate('settings.reports.resubscribe'),
                icon: 'pi pi-bell',
                command: () => this.resubscribe(report)
            });
        }
        if (!this.canManage(report)) return actions;

        actions.push(
            { separator: true },
            {
                label: this.transloco.translate('settings.reports.actions.test'),
                icon: 'pi pi-send',
                disabled: !this.mailAvailable(),
                command: () => this.testSend(report)
            },
            {
                label: this.transloco.translate('common.actions.edit'),
                icon: 'pi pi-pencil',
                command: () => this.openEdit(report)
            },
            {
                label: this.transloco.translate('settings.reports.actions.duplicate'),
                icon: 'pi pi-copy',
                command: () => this.duplicate(report)
            },
            {
                label: this.transloco.translate(report.status === 'active' ? 'settings.reports.actions.pause' : 'settings.reports.actions.resume'),
                icon: report.status === 'active' ? 'pi pi-pause' : 'pi pi-play',
                disabled: report.status !== 'active' && !this.mailAvailable(),
                command: () => this.toggle(report)
            }
        );

        const externalRecipients = report.recipients.filter((recipient) => recipient.kind === 'external');
        if (externalRecipients.length > 0) {
            actions.push({ separator: true });
            for (const recipient of externalRecipients) {
                if (this.recipientState(recipient) !== 'confirmed') {
                    const address = recipient.status === 'opted_out' ? `${recipient.email} (${this.transloco.translate('settings.reports.recipientStatus.opted_out')})` : recipient.email;
                    actions.push({
                        label: `${this.transloco.translate('settings.reports.recipients.resend')} · ${address}`,
                        icon: 'pi pi-refresh',
                        disabled: !this.mailAvailable() || this.externalRecipientsLockedForTeam(report.tenant_id),
                        command: () => this.resendConfirmation(report, recipient)
                    });
                }
                actions.push({
                    label: `${this.transloco.translate('common.actions.remove')} · ${recipient.email}`,
                    icon: 'pi pi-times',
                    danger: true,
                    command: () => this.confirmRemoveExternalRecipient(report, recipient)
                });
            }
        }

        actions.push(
            { separator: true },
            {
                label: this.transloco.translate('common.actions.delete'),
                icon: 'pi pi-trash',
                danger: true,
                command: () => this.confirmRemove(report)
            }
        );
        return actions;
    }

    private loadReports(): void {
        if (this.isLoading()) return;
        this.listFeedback.set(null);
        this.initialLoadError.set(false);
        this.listRequest = this.service.load().subscribe({
            next: () => {
                this.initialLoadError.set(false);
                this.reportsLoaded.set(true);
            },
            error: () => {
                if (this.reports().length === 0) this.initialLoadError.set(true);
                else this.listFeedback.set({ key: 'settings.reports.errors.load', severity: 'error' });
            }
        });
    }

    private updateError(error: unknown, fallback: string): ReportFeedback {
        const changed = error instanceof HttpErrorResponse && error.status === 409 && error.error?.code === 'report_changed';
        return { key: changed ? 'settings.reports.reportChanged' : fallback, severity: 'error' };
    }

    private beginReportAction(reportID: string): void {
        this.listFeedback.set(null);
        this.reportActionID.set(reportID);
    }

    private remove(report: ReportDefinition): void {
        this.beginReportAction(report.id);
        this.service
            .delete(report.id)
            .pipe(finalize(() => this.reportActionID.set(null)))
            .subscribe({
                next: () => this.listFeedback.set({ key: 'settings.reports.deleted', severity: 'success' }),
                error: () => this.listFeedback.set({ key: 'settings.reports.errors.action', severity: 'error' })
            });
    }

    private removeExternalRecipient(report: ReportDefinition, recipient: ReportRecipient): void {
        const emails = report.recipients.filter((candidate) => candidate.kind === 'external' && candidate.id !== recipient.id).map((candidate) => candidate.email);
        this.beginReportAction(report.id);
        this.service
            .update(report.id, { external_recipient_emails: emails, expected_updated_at: report.updated_at })
            .pipe(finalize(() => this.reportActionID.set(null)))
            .subscribe({
                next: () => this.listFeedback.set({ key: 'settings.reports.recipients.removed', severity: 'success' }),
                error: (error: unknown) => this.listFeedback.set(this.updateError(error, 'settings.reports.errors.action'))
            });
    }

    private resetEditorState(): void {
        this.previewRequest?.unsubscribe();
        this.preview.set(null);
        this.renderedPreviewKey.set('');
        this.previewAudience.set('member');
        this.previewLoading.set(false);
        this.saveState.set('idle');
        this.dialogFeedback.set(null);
        this.membersError.set(false);
        this.externalEmailInput.set('');
        this.externalEmailError.set('');
    }

    private emptyDraft(): ReportDefinitionInput {
        const userID = this.profileService.profile()?.id ?? '';
        const firstSiteID = this.siteService.sites()[0]?.id;
        return {
            name: '',
            scope: 'personal',
            preset: 'site_summary',
            site_mode: 'selected',
            site_ids: firstSiteID ? [firstSiteID] : [],
            recipient_user_ids: userID ? [userID] : [],
            external_recipient_emails: [],
            schedule: {
                frequency: 'daily',
                timezone: this.detectTimezone(),
                local_time: '08:00'
            },
            status: 'draft'
        };
    }

    private loadMembers(teamID?: string): void {
        this.memberRequest?.unsubscribe();
        this.members.set([]);
        this.membersError.set(false);
        if (!teamID) return;
        this.membersLoading.set(true);
        this.memberRequest = this.teamService
            .listTeamMembers(teamID)
            .pipe(finalize(() => this.membersLoading.set(false)))
            .subscribe({
                next: (members) => this.members.set(members),
                error: () => this.membersError.set(true)
            });
    }

    private externalRecipientsLockedForTeam(teamID?: string): boolean {
        if (!this.bootstrap.cloudHosted() || !teamID) return false;
        return this.teamService.teams().find((team) => team.id === teamID)?.entitlements?.allow_external_report_recipients === false;
    }

    private detectTimezone(): string {
        return Intl.DateTimeFormat().resolvedOptions().timeZone || 'UTC';
    }

    private buildTimezoneOptions(): { label: string; value: string }[] {
        const detected = this.detectTimezone();
        const supported = typeof Intl.supportedValuesOf === 'function' ? Intl.supportedValuesOf('timeZone') : [];
        const zones = [detected, 'UTC', ...supported.filter((timezone) => timezone !== detected && timezone !== 'UTC')];
        return [...new Set(zones)].map((timezone) => ({ label: timezone, value: timezone }));
    }

    private validEmail(email: string): boolean {
        return /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(email) && email.length <= 254;
    }

    private openDeepLinkedReport(reportID: string): void {
        const report = this.reports().find((candidate) => candidate.id === reportID);
        if (!report || this.editorVisible() || this.historyVisible()) return;
        afterNextRender(
            () => {
                if (this.focusedReportID() !== reportID) return;
                const visible = this.reportRows(reportID).find((row) => row.getClientRects().length > 0);
                if (!visible) return;
                if (!this.editorVisible() && !this.historyVisible()) {
                    const doc = visible.ownerDocument;
                    if (doc.activeElement !== doc.body && !doc.activeElement?.closest('app-report-settings app-table-row-actions')) return;
                    visible.querySelector<HTMLButtonElement>('app-table-row-actions button')?.focus({ preventScroll: true });
                }
                visible.scrollIntoView({ block: 'center' });
            },
            { injector: this.injector }
        );
        if (this.canManage(report)) this.openEdit(report);
    }
}
