import { ReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportFileFormat } from '@core/export/report-file';
import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, linkedSignal, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { catchError, EMPTY, finalize, map, Subject, switchMap, takeUntil } from 'rxjs';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';
import { SiteService } from '@features/sites/services/site.service';
import { PageState } from '@components/page-state/page-state';
import { PageFrame } from '@components/page-frame/page-frame';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { INSTANCE_CAPABILITIES, SITE_CAPABILITIES } from '@core/access/capabilities';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { AdminSystemService, SystemAIStatus } from '@services/admin-system.service';
import { Opportunity, OpportunityStatus, OpportunitiesService, OpportunityWindow } from '@services/opportunities.service';
import { AccessService } from '@services/access.service';
import { ShareService } from '@services/share.service';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_OPPORTUNITY_KINDS } from '@services/realtime.service';
import { NavigationNoticeService } from '@services/navigation-notice.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { OpportunityCard } from './opportunity-card';
import { OpportunityDetailDrawer } from './opportunity-detail-drawer';
import { OpportunityFilterRail } from './opportunity-filter-rail';
import { OpportunityEvidenceView, OpportunityFilter, OpportunityFilterItem, OpportunityView, StatusFilter, TagSeverity } from './opportunity-view';

@Component({
    selector: 'app-opportunities',
    imports: [ReportExport, TranslocoPipe, ButtonModule, MessageModule, TagModule, PageFrame, PageState, ReportRangeToolbar, OpportunityFilterRail, OpportunityCard, OpportunityDetailDrawer],
    templateUrl: './opportunities.html',
    styleUrl: './opportunities.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class OpportunitiesPage {
    protected readonly siteService = inject(SiteService);
    private readonly opportunitiesService = inject(OpportunitiesService);
    private readonly adminSystemService = inject(AdminSystemService);
    private readonly access = inject(AccessService);
    private readonly share = inject(ShareService);
    private readonly transloco = inject(TranslocoService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly realtimeRefresh = inject(RealtimeRefreshCoordinator);
    private readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();

    protected readonly typeFilter = signal<OpportunityFilter>('all');
    protected readonly statusFilter = signal<StatusFilter>('all');
    protected readonly selectedOpportunityId = signal<string | null>(null);
    protected readonly isDetailOpen = signal(false);
    protected readonly isLoading = signal(false);
    protected readonly isGenerating = signal(false);
    protected readonly loadFailed = signal(false);
    protected readonly errorState = signal<'idle' | 'generate' | 'status'>('idle');
    protected readonly inboxReady = computed(() => !this.isLoading() && !this.isGenerating() && !this.loadFailed() && this.errorState() === 'idle');
    protected readonly aiStatus = signal<SystemAIStatus | null>(null);
    protected readonly pendingStatusId = signal<string | null>(null);
    private readonly failedStatusId = signal<string | null>(null);
    protected readonly detailStatusError = computed(() => this.errorState() === 'status' && this.isDetailOpen() && this.failedStatusId() === this.selectedOpportunityId());

    protected readonly typeFilters = ['all', 'conversion', 'traffic', 'performance', 'ai', 'search', 'setup'] as const;
    protected readonly statusFilters = ['all', 'new', 'saved', 'done'] as const;
    protected readonly opportunities = signal<Opportunity[]>([]);
    private readonly realtimeRefreshKey = signal(0);
    private readonly siteId = computed(() => this.siteService.activeSite()?.id);
    private readonly inbox = computed(() => ({ siteId: this.siteId(), token: this.share.token() }));
    private readonly leaveInbox = new Subject<void>();
    private readonly nextList = new Subject<void>();

    protected readonly canManageActiveSite = computed(() => !this.share.isShareMode() && this.access.canActiveSite(SITE_CAPABILITIES.manageData));

    protected readonly aiStatusLabel = computed(() => {
        this.activeLanguage();
        const status = this.aiStatus();
        if (!status?.enabled) {
            return this.transloco.translate('opportunities.aiStatus.disabled');
        }
        if (!status.configured) {
            return this.transloco.translate('opportunities.aiStatus.notConfigured');
        }
        if (status.config_mode === 'cloud_managed') {
            return this.transloco.translate('opportunities.aiStatus.cloudManaged');
        }
        return this.transloco.translate('opportunities.aiStatus.selfHosted', {
            provider: status.provider || this.transloco.translate('opportunities.aiStatus.providerUnknown'),
            model: status.model || this.transloco.translate('opportunities.aiStatus.modelUnknown')
        });
    });

    protected readonly aiStatusSeverity = computed<TagSeverity>(() => {
        const status = this.aiStatus();
        if (!status?.enabled) return 'secondary';
        if (!status.configured || status.budget_exhausted) return 'warn';
        return status.config_mode === 'cloud_managed' ? 'info' : 'success';
    });

    protected readonly aiStatusIcon = computed(() => {
        const status = this.aiStatus();
        if (!status?.enabled) return 'pi pi-power-off';
        if (status.config_mode === 'cloud_managed') return 'pi pi-cloud';
        return 'pi pi-server';
    });

    protected readonly aiStatusMessageKey = computed(() => {
        const status = this.aiStatus();
        if (!status) return null;
        if (!status.enabled) return null;
        if (!status.configured) return 'opportunities.aiStatus.notConfiguredHint';
        if (status.budget_exhausted) return 'opportunities.aiStatus.budgetExhaustedHint';
        return null;
    });

    protected readonly visibleOpportunities = computed(() =>
        this.opportunities().filter((opportunity) => {
            if (opportunity.status === 'dismissed') {
                return false;
            }

            const matchesType = this.typeFilter() === 'all' || opportunity.kind === this.typeFilter();
            const matchesStatus = this.statusFilter() === 'all' || opportunity.status === this.statusFilter();
            return matchesType && matchesStatus;
        })
    );

    protected readonly visibleOpportunityViews = computed(() => {
        this.activeLanguage();
        return this.visibleOpportunities().map((opportunity) => this.toOpportunityView(opportunity));
    });

    protected readonly selectedOpportunityView = computed(() => {
        this.activeLanguage();
        const id = this.selectedOpportunityId();
        const opportunity = this.opportunities().find((item) => item.id === id) ?? this.visibleOpportunities()[0] ?? null;
        return opportunity ? this.toOpportunityView(opportunity) : null;
    });

    protected readonly typeCounts = computed(() => {
        const counts = new Map<OpportunityFilter, number>([['all', 0]]);
        for (const opportunity of this.opportunities()) {
            if (opportunity.status === 'dismissed') {
                continue;
            }
            counts.set('all', (counts.get('all') ?? 0) + 1);
            counts.set(opportunity.kind, (counts.get(opportunity.kind) ?? 0) + 1);
        }
        return counts;
    });

    protected readonly statusCounts = computed(() => {
        const counts = new Map<StatusFilter, number>([['all', 0]]);
        for (const opportunity of this.opportunities()) {
            const status = opportunity.status;
            if (status === 'dismissed') {
                continue;
            }
            counts.set('all', (counts.get('all') ?? 0) + 1);
            counts.set(status, (counts.get(status) ?? 0) + 1);
        }
        return counts;
    });

    protected readonly typeFilterItems = computed<OpportunityFilterItem<OpportunityFilter>[]>(() => {
        this.activeLanguage();
        const counts = this.typeCounts();
        const active = this.typeFilter();
        return this.typeFilters.map((filter) => ({
            value: filter,
            label: this.filterLabel(filter),
            count: counts.get(filter) ?? 0,
            active: active === filter
        }));
    });

    protected readonly statusFilterItems = computed<OpportunityFilterItem<StatusFilter>[]>(() => {
        this.activeLanguage();
        const counts = this.statusCounts();
        const active = this.statusFilter();
        return this.statusFilters.map((filter) => ({
            value: filter,
            label: this.statusLabel(filter),
            count: counts.get(filter) ?? 0,
            active: active === filter
        }));
    });

    constructor() {
        const route = inject(ActivatedRoute);
        const router = inject(Router);
        const notice = inject(NavigationNoticeService);
        const linkedSite = toSignal(route.queryParamMap.pipe(map((params) => params.get('site'))));
        const pendingSite = linkedSignal(linkedSite);
        const ready = computed(() => this.share.isShareMode() || !pendingSite());

        // Consume the brief's site once, before opening the inbox. A later manual switch owns the link.
        effect(() => {
            if (this.share.isShareMode()) return;
            const requested = pendingSite();
            if (requested) {
                const sites = this.siteService.sites();
                if (!sites.length) return;
                const target = sites.find((site) => site.id === requested);
                if (!target) {
                    notice.show('sites.settings.notices.siteUnavailable', { preserveNextNavigation: true });
                    void router.navigate(['/overview'], { replaceUrl: true });
                    return;
                }
                pendingSite.set(null);
                if (this.siteId() !== requested) this.siteService.selectSite(target);
                return;
            }
            const site = this.siteId();
            if (site && linkedSite() && site !== linkedSite()) {
                void router.navigate([], { relativeTo: route, queryParams: { site }, queryParamsHandling: 'merge', replaceUrl: true });
            }
        });
        effect((onCleanup) => {
            this.inbox();
            this.opportunities.set([]);
            this.loadFailed.set(false);
            this.selectedOpportunityId.set(null);
            this.isDetailOpen.set(false);
            this.errorState.set('idle');
            onCleanup(() => this.leaveInbox.next());
        });
        effect(() => {
            const { siteId } = this.inbox();
            this.realtimeRefreshKey();
            if (siteId && ready()) this.loadOpportunities(siteId);
        });
        this.realtimeRefresh.registerSignalUntilDestroyed(this.destroyRef, {
            siteId: () => this.siteService.activeSite()?.id ?? null,
            kinds: REALTIME_OPPORTUNITY_KINDS,
            enabled: () => !!this.siteService.activeSite(),
            signal: this.realtimeRefreshKey,
            debounceMs: 1000
        });

        effect((onCleanup) => {
            if (this.share.isShareMode() || !this.access.hasInstance(INSTANCE_CAPABILITIES.viewSystem)) {
                this.aiStatus.set(null);
                return;
            }
            const request = this.adminSystemService.getAI().subscribe({
                next: (status) => this.aiStatus.set(status),
                error: () => this.aiStatus.set(null)
            });
            onCleanup(() => request.unsubscribe());
        });
    }

    protected exportOpportunities(format: ReportFileFormat): void {
        const site = this.siteService.activeSite();
        if (!site || !this.inboxReady()) return;
        const rows = this.visibleOpportunityViews().filter((row) => row.source.site_id === site.id);
        if (!rows.length) return;
        downloadReport('opportunities', format, [
            ['generated_at', 'type', 'status', 'title', 'summary', 'action', 'confidence', 'impact', 'score', 'observation'],
            ...rows.map((row) => [row.source.generated_at, row.typeLabel, row.statusLabel, row.title, row.summary, row.action, row.confidenceLabel, row.impactValue, row.score, row.observation])
        ]);
    }

    protected setTypeFilter(filter: OpportunityFilter) {
        this.typeFilter.set(filter);
    }

    protected setStatusFilter(filter: StatusFilter) {
        this.statusFilter.set(filter);
    }

    protected openOpportunity(opportunity: OpportunityView) {
        this.selectedOpportunityId.set(opportunity.id);
        this.isDetailOpen.set(true);
    }

    protected retryInbox(): void {
        const siteId = this.siteId();
        if (siteId && !this.isLoading()) this.loadOpportunities(siteId);
    }

    protected refreshOpportunities() {
        const site = this.siteService.activeSite();
        const range = this.getCurrentDateRange();
        if (!site || !range || this.isGenerating() || !this.canManageActiveSite()) return;

        this.isGenerating.set(true);
        this.errorState.set('idle');
        this.opportunitiesService
            .generate(site.id, range.from, range.to)
            .pipe(
                // The POST returns new alerts only. A quiet refresh can still change saved measurements.
                switchMap(() => this.readInbox(site.id)),
                takeUntil(this.leaveInbox),
                finalize(() => this.isGenerating.set(false))
            )
            .subscribe({
                next: (response) => {
                    if (this.siteService.activeSite()?.id !== site.id) return;
                    this.replaceInbox(response.opportunities);
                },
                error: () => this.errorState.set('generate')
            });
    }

    protected setStatus(opportunity: OpportunityView, status: OpportunityStatus, event?: Event) {
        event?.stopPropagation();
        const site = this.siteService.activeSite();
        if (!site || opportunity.source.site_id !== site.id || this.pendingStatusId() || !this.canManageActiveSite() || opportunity.status === status) return;

        this.pendingStatusId.set(opportunity.id);
        this.errorState.set('idle');
        this.opportunitiesService
            .updateStatus(site.id, opportunity.id, status)
            .pipe(
                takeUntil(this.leaveInbox),
                finalize(() => this.pendingStatusId.set(null))
            )
            .subscribe({
                next: (updated) => {
                    // A concurrent list can predate this save, or already contain fresher measurements.
                    const overlap = this.isLoading() || !this.opportunities().includes(opportunity.source);
                    this.opportunities.update((items) =>
                        items.map((item) => {
                            if (item.id !== updated.id) return item;
                            return overlap ? { ...item, status: updated.status } : updated;
                        })
                    );
                    if (overlap) this.loadOpportunities(site.id);
                    if (updated.status === 'dismissed' && this.selectedOpportunityId() === updated.id) {
                        this.isDetailOpen.set(false);
                        this.selectedOpportunityId.set(this.visibleOpportunities()[0]?.id ?? null);
                    }
                },
                error: () => {
                    this.failedStatusId.set(opportunity.id);
                    this.errorState.set('status');
                }
            });
    }

    private statusFor(opportunity: Opportunity): OpportunityStatus {
        return opportunity.status;
    }

    private severityFor(opportunity: Opportunity): TagSeverity {
        if (opportunity.score >= 88) return 'danger';
        if (opportunity.kind === 'performance') return 'warn';
        if (opportunity.kind === 'ai') return 'success';
        if (opportunity.kind === 'search') return 'warn';
        if (opportunity.kind === 'setup') return 'secondary';
        return 'info';
    }

    private titleFor(opportunity: Opportunity): string {
        return this.transloco.translate(opportunity.title_key, opportunity.copy_params);
    }

    private summaryFor(opportunity: Opportunity): string {
        return this.transloco.translate(opportunity.summary_key, opportunity.copy_params);
    }

    private actionFor(opportunity: Opportunity): string {
        return this.transloco.translate(opportunity.action_key, opportunity.copy_params);
    }

    private impactLabelFor(opportunity: Opportunity): string {
        return this.transloco.translate(opportunity.impact_label_key, opportunity.copy_params);
    }

    private routeLabelFor(opportunity: Opportunity): string {
        return this.transloco.translate(opportunity.route_label_key, opportunity.route_params);
    }

    private evidenceLabelFor(evidence: Opportunity['evidence'][number]): string {
        return this.transloco.translate(evidence.label_key, evidence.detail_params);
    }

    private evidenceDetailFor(evidence: Opportunity['evidence'][number]): string | null {
        if (!evidence.detail_key) return null;
        return this.transloco.translate(evidence.detail_key, evidence.detail_params ?? {});
    }

    private filterLabel(filter: OpportunityFilter): string {
        return this.transloco.translate(`opportunities.filters.types.${filter}`);
    }

    private statusLabel(status: OpportunityStatus | StatusFilter): string {
        return this.transloco.translate(`opportunities.filters.statuses.${status}`);
    }

    private confidenceLabel(opportunity: Opportunity): string {
        return this.transloco.translate(`opportunities.confidence.${opportunity.confidence}`);
    }

    private typeLabel(opportunity: Opportunity): string {
        return this.transloco.translate(`opportunities.filters.types.${opportunity.kind}`);
    }

    private searchQueryParams(opportunity: Opportunity): Record<string, string> | null {
        if (opportunity.kind !== 'search' || this.share.isShareMode() || this.siteService.activeSite()?.id !== opportunity.site_id || !this.access.canSite(opportunity.site_id, SITE_CAPABILITIES.view)) return null;
        const observation = opportunity.observation;
        const range = observation?.state === 'observed' ? observation : observation?.last_observed;
        const day = (value: string) => new Date(value).toISOString().slice(0, 10);
        return range ? { tab: 'performance', from: day(range.from), to: day(range.to) } : { tab: 'explore' };
    }

    private searchObservationFor(observation: Opportunity['observation']): string {
        const coverage = this.transloco.translate('opportunities.observation.search.coverage');
        if (!observation) return coverage;
        // The report uses the UTC date of each bound as a Pacific calendar date, without shifting the instant to Pacific time.
        const dates = new Intl.DateTimeFormat(localeForLanguage(this.activeLanguage()), { dateStyle: 'medium', timeZone: 'UTC' });
        const period = (range: OpportunityWindow) => dates.formatRange(new Date(range.from), new Date(range.to));
        const requested = period(observation);
        const labels = [this.transloco.translate(`opportunities.observation.search.${observation.state}`, { period: requested })];
        const earlier = observation.last_observed && period(observation.last_observed);
        if (earlier && earlier !== requested) labels.push(this.transloco.translate('opportunities.observation.search.earlier', { period: earlier }));
        return [...labels, coverage].join(' ');
    }

    private observationFor({ kind, observation }: Opportunity): string {
        if (kind === 'search') return this.searchObservationFor(observation);
        if (!observation) return '';
        const locale = localeForLanguage(this.activeLanguage());
        const dates = new Intl.DateTimeFormat(locale, { dateStyle: 'medium', timeStyle: 'short', timeZone: 'UTC' });
        const period = (range: OpportunityWindow) => dates.formatRange(new Date(range.from), new Date(range.to));
        const labels = [this.transloco.translate(`opportunities.observation.${observation.state}`, { period: period(observation) })];
        const { previous, last_observed: last } = observation;
        if (last) labels.push(this.transloco.translate('opportunities.observation.observed', { period: period(last) }));
        if (previous) labels.push(this.transloco.translate('opportunities.observation.previous', { period: period(previous), count: new Intl.NumberFormat(locale).format(previous.impact_value) }));
        return labels.join(' · ');
    }

    private toOpportunityView(opportunity: Opportunity): OpportunityView {
        const queryParams = this.searchQueryParams(opportunity);
        return {
            source: opportunity,
            id: opportunity.id,
            kind: opportunity.kind,
            status: opportunity.status,
            title: this.titleFor(opportunity),
            summary: this.summaryFor(opportunity),
            action: this.actionFor(opportunity),
            typeLabel: this.typeLabel(opportunity),
            confidenceLabel: this.confidenceLabel(opportunity),
            statusLabel: this.statusLabel(this.statusFor(opportunity)),
            impactValue: opportunity.impact_value,
            impactLabel: this.impactLabelFor(opportunity),
            routeLabel: queryParams ? this.transloco.translate('searchConsole.sections.topQueries') : this.routeLabelFor(opportunity),
            queryParams,
            observation: this.observationFor(opportunity),
            severity: this.severityFor(opportunity),
            score: opportunity.score,
            evidence: opportunity.evidence.map((evidence): OpportunityEvidenceView => ({
                id: evidence.id,
                label: this.evidenceLabelFor(evidence),
                value: evidence.value,
                detail: this.evidenceDetailFor(evidence)
            }))
        };
    }

    private replaceInbox(items: Opportunity[]): void {
        // Saving one cached card cannot confirm that the rest of the inbox is current.
        this.loadFailed.set(false);
        this.opportunities.set(items);
        const visible = this.visibleOpportunities();
        if (this.isDetailOpen() && visible.some((item) => item.id === this.selectedOpportunityId())) return;

        this.isDetailOpen.set(false);
        this.selectedOpportunityId.set(visible[0]?.id ?? null);
    }

    private readInbox(siteId: string) {
        // A quiet refresh and a realtime notification can both reload the same site.
        this.nextList.next();
        this.errorState.set('idle');
        this.isLoading.set(true);
        return this.opportunitiesService.list(siteId).pipe(
            takeUntil(this.nextList),
            catchError(() => {
                // A failed read after generation must not invite another generation.
                this.loadFailed.set(true);
                return EMPTY;
            }),
            finalize(() => this.isLoading.set(false))
        );
    }

    private loadOpportunities(siteId: string) {
        this.readInbox(siteId)
            .pipe(takeUntil(this.leaveInbox))
            .subscribe((response) => this.replaceInbox(response.opportunities));
    }

    private getCurrentDateRange() {
        return this.reportRange.currentDateRange();
    }
}
