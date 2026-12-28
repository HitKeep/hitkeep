import { HttpErrorResponse } from '@angular/common/http';
import { Signal, WritableSignal, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { Router, provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { Subject, of, throwError } from 'rxjs';
import { onTestFinished, vi } from 'vitest';
import { page } from 'vitest/browser';
import { ReportDefinition, ReportDefinitionInput, ReportRun, ReportScope, Site, Team, TeamSites } from '@models/analytics.types';
import { SiteService } from '@features/sites/services/site.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { ReportDefinitionsService } from '@services/report-definitions.service';
import { TeamService } from '@services/team.service';
import { UserProfileService } from '@services/user-profile.service';
import { ReportSettings } from './report-settings';

describe('ReportSettings', () => {
    let fixture: ComponentFixture<ReportSettings>;
    let reports: WritableSignal<ReportDefinition[]>;
    let mailStatus: WritableSignal<{ mail_delivery: { available: boolean } }>;
    let serviceMock: {
        reports: WritableSignal<ReportDefinition[]>;
        isLoading: WritableSignal<boolean>;
        load: ReturnType<typeof vi.fn>;
        create: ReturnType<typeof vi.fn>;
        update: ReturnType<typeof vi.fn>;
        delete: ReturnType<typeof vi.fn>;
        preview: ReturnType<typeof vi.fn>;
        testSend: ReturnType<typeof vi.fn>;
        runs: ReturnType<typeof vi.fn>;
        retry: ReturnType<typeof vi.fn>;
        resubscribe: ReturnType<typeof vi.fn>;
        resendConfirmation: ReturnType<typeof vi.fn>;
    };
    let listTeamMembers: ReturnType<typeof vi.fn>;

    type TestAccess = ReportSettings & {
        draft: WritableSignal<ReportDefinitionInput>;
        externalEmailInput: WritableSignal<string>;
        externalEmailError: WritableSignal<string>;
        externalRecipientsLocked: Signal<boolean>;
        openCreate(): void;
        openEdit(report: ReportDefinition): void;
        duplicate(report: ReportDefinition): void;
        removeExternalDraft(email: string): void;
        formValid(): boolean;
        sites: Signal<Site[]>;
        setSelectedSite(id: string): void;
        previewAudience: WritableSignal<'member' | 'external'>;
        setScope(scope: ReportScope): void;
        addExternalRecipient(): void;
        reportActions(report: ReportDefinition): { label?: string; items?: unknown; disabled?: boolean; icon?: string }[];
        save(): void;
        toggle(report: ReportDefinition): void;
        confirmRemoveExternalRecipient(report: ReportDefinition, recipient: ReportDefinition['recipients'][number]): void;
        resubscribe(report: ReportDefinition): void;
        resendConfirmation(report: ReportDefinition, recipient: ReportDefinition['recipients'][number]): void;
        listFeedback: Signal<{ key: string } | null>;
        refresh(): void;
        previewReport(): void;
        openHistory(report: ReportDefinition): void;
        onHistoryVisibleChange(visible: boolean): void;
        reloadHistory(): void;
        retry(run: ReportRun): void;
        runs: Signal<ReportRun[]>;
        historyActionID: Signal<string | null>;
        historyFeedback: Signal<{ key: string } | null>;
        previewLoading: Signal<boolean>;
        memberOptions: Signal<{ label: string; value: string }[]>;
        membersError: Signal<boolean>;
        historyLoading: Signal<boolean>;
        initialLoadError: Signal<boolean>;
    };

    const teamID = '00000000-0000-0000-0000-000000000001';
    const userID = '00000000-0000-0000-0000-000000000002';
    const siteID = '00000000-0000-0000-0000-000000000003';
    const freeTeam: Team = {
        id: teamID,
        name: 'Free team',
        logo_url: '',
        role: 'owner',
        created_at: '2026-07-19T00:00:00Z',
        entitlements: {
            max_sites_per_team: 3,
            max_team_members: 3,
            max_retention_days: 60,
            allow_sso: false,
            allow_custom_branding: false,
            allow_external_report_recipients: false
        },
        plan: { code: 'free', name: 'Free' }
    };

    beforeEach(async () => {
        reports = signal([]);
        mailStatus = signal({ mail_delivery: { available: true } });
        listTeamMembers = vi.fn(() => of([]));
        serviceMock = {
            reports,
            isLoading: signal(false),
            load: vi.fn(() => of([])),
            create: vi.fn((draft: ReportDefinitionInput) => of(reportFixture({ ...draft, id: 'report-created' }))),
            update: vi.fn((id: string, draft: Partial<ReportDefinitionInput>) => of(reportFixture({ ...draft, id }))),
            delete: vi.fn(() => of(undefined)),
            preview: vi.fn(),
            testSend: vi.fn(),
            runs: vi.fn(() => of([])),
            retry: vi.fn(() => of(undefined)),
            resubscribe: vi.fn(() => of(undefined)),
            resendConfirmation: vi.fn(() => of(undefined))
        };

        await TestBed.configureTestingModule({
            imports: [
                ReportSettings,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: {
                                actions: { cancel: 'Cancel', close: 'Close', delete: 'Delete', edit: 'Edit', more: 'More actions', refresh: 'Refresh', remove: 'Remove', save: 'Save' },
                                columns: { actions: 'Actions', name: 'Name', sites: 'Sites', status: 'Status' },
                                searchPlaceholder: 'Search...'
                            },
                            settings: {
                                reports: {
                                    saved: 'Report saved.',
                                    reportChanged: 'The report or recipient preferences changed. Reload the page and review the recipients before trying again.',
                                    retryQueued: 'Delivery retry queued.',
                                    retryUnavailable: 'No failed deliveries in this run can be retried.',
                                    emptyFiltered: 'No reports match your search.',
                                    notAvailable: 'Not available',
                                    nextRun: 'Next run',
                                    scopeSites: 'Scope and sites',
                                    scope: { team: 'Team', personal: 'Personal' },
                                    allAccessibleSites: 'All accessible sites',
                                    siteCount: '{{count}} sites',
                                    sites: { label: 'Sites' },
                                    status: { draft: 'Draft', active: 'Active', paused: 'Paused' },
                                    runStatus: { failed: 'Failed', running: 'Sending', completed: 'Accepted by mail server' },
                                    history: {
                                        title: 'Delivery history',
                                        loading: 'Loading delivery history for {{name}}…',
                                        unavailable: 'Recipient unavailable',
                                        periodChanged: 'The schedule now covers different dates.',
                                        delivery: 'delivery',
                                        attempt: 'attempt'
                                    },
                                    actions: { retry: 'Retry' },
                                    emailPreview: {
                                        restricted: 'Remove all external addresses or keep the saved report scope.',
                                        deliveryPaused: 'External delivery is paused on Free.',
                                        reconfirm: 'External recipients must confirm again.'
                                    },
                                    recipientStatus: { confirmed: 'Confirmed', opted_out: 'Opted out' },
                                    filteredEmpty: { title: 'No matching reports' },
                                    errors: {
                                        loadTitle: 'Reports are unavailable',
                                        load: 'Reports could not be loaded.',
                                        save: 'The report could not be saved.',
                                        preview: 'The preview could not be generated.',
                                        members: 'Team members could not be loaded.',
                                        history: 'Delivery history could not be loaded.'
                                    },
                                    recipients: {
                                        externalHint: 'Saving a draft can send confirmation emails. Add up to 25 external recipients. Each must confirm before receiving reports.',
                                        proNudge: 'External recipients are available on Pro and Business.',
                                        proRequired: 'External report recipients require the Pro plan or higher.',
                                        resend: 'Resend invitation',
                                        removeEmail: 'Remove {{ email }}',
                                        upgradeToPro: 'Upgrade to Pro'
                                    }
                                }
                            }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }
                })
            ],
            providers: [
                provideRouter([]),
                { provide: ReportDefinitionsService, useValue: serviceMock },
                { provide: DashboardBootstrapService, useValue: { cloudHosted: signal(true), status: mailStatus } },
                {
                    provide: TeamService,
                    useValue: {
                        activeTeam: signal(freeTeam),
                        teams: signal([freeTeam]),
                        activeTeamId: signal(teamID),
                        listTeamMembers
                    }
                },
                { provide: UserProfileService, useValue: { profile: signal({ id: userID }) } },
                { provide: SiteService, useValue: { sites: signal([{ id: siteID, domain: 'example.test' }]), fetchSitesByTeam: vi.fn(() => of([])) } }
            ]
        }).compileComponents();

        fixture = TestBed.createComponent(ReportSettings);
        await fixture.whenStable();
    });

    afterEach(() => {
        document.querySelectorAll('.p-dialog-mask, .p-dialog, .p-confirmdialog').forEach((element) => element.remove());
        localStorage.clear();
    });

    it('shows the Pro nudge and prevents adding an external address on Free', async () => {
        const component = fixture.componentInstance as TestAccess;
        component.openCreate();
        component.setScope('team');
        component.externalEmailInput.set('client@example.test');
        component.addExternalRecipient();
        await fixture.whenStable();

        const nudge = document.body.querySelector('[data-testid="external-recipient-pro-nudge"]') as HTMLElement | null;
        const externalInput = document.body.querySelector('[data-testid="report-external-recipient"]');
        expect(component.externalRecipientsLocked()).toBe(true);
        expect(component.draft().external_recipient_emails).toEqual([]);
        expect(component.externalEmailError()).toBe('External report recipients require the Pro plan or higher.');
        expect(nudge?.textContent).toContain('Upgrade to Pro');
        expect(externalInput).toBeNull();
    });

    it('renders reports in the established searchable table with row actions', async () => {
        reports.set([reportFixture()]);
        await fixture.whenStable();

        expect(fixture.nativeElement.querySelector('[data-testid="report-table"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="report-table"] [data-testid="table-search"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('app-table-row-actions')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('article.report-card')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="report-mobile-row"]')).not.toBeNull();
        expect(fixture.nativeElement.textContent).toContain('Morning growth report');
    });

    it.each(['data-row-key', 'data-report-id'])('centers the visible %s for a linked team report without editing it as a member', async (attribute) => {
        const { innerWidth, innerHeight } = window;
        onTestFinished(() => page.viewport(innerWidth, innerHeight));
        await page.viewport(attribute === 'data-row-key' ? 1280 : 390, 800);
        fixture.destroy();
        await TestBed.inject(Router).navigateByUrl('/?report=report-2');
        TestBed.inject(TeamService).teams.set([{ ...freeTeam, role: 'member' }]);
        const loaded = new Subject<ReportDefinition[]>();
        serviceMock.load.mockReturnValueOnce(loaded);
        fixture = TestBed.createComponent(ReportSettings);
        reports.set([reportFixture(), reportFixture({ id: 'report-2', scope: 'team', tenant_id: teamID })]);
        await fixture.whenStable();

        // A cached list can show both rows while the server confirms the recipient's access.
        const host = fixture.nativeElement as HTMLElement;
        const target = host.querySelector<HTMLElement>(`[${attribute}="report-2"]`)!;
        expect(target.getClientRects().length).toBeGreaterThan(0);
        const scroll = vi.spyOn(target, 'scrollIntoView');
        loaded.next(reports());
        loaded.complete();
        await fixture.whenStable();

        expect(scroll).toHaveBeenCalledWith({ block: 'center' });
        expect(document.activeElement).toBe(target.querySelector('app-table-row-actions button'));
        expect(target.matches('.app-table__row--selected, .report-row--focused')).toBe(true);
        expect(document.querySelector('.p-dialog')).toBeNull();
    });

    it.each(['filter', 'page'])('keeps linked member actions reachable outside the saved %s and follows the current URL', async (mode) => {
        const key = 'hitkeep.table.v1.scheduled-reports';
        const filters = mode === 'filter' ? { global: { value: 'Alpha', matchMode: 'contains' } } : undefined;
        localStorage.setItem(key, JSON.stringify({ first: 0, rows: 10, filters }));
        TestBed.inject(TeamService).teams.set([{ ...freeTeam, role: 'member' }]);
        const report = (id: string, name: string) => reportFixture({ id, name, scope: 'team', tenant_id: teamID });
        const count = mode === 'filter' ? 1 : 10;
        reports.set([...Array.from({ length: count }, (_, i) => report(`row-${i}`, `Alpha ${i}`)), report('target', 'Zulu')]);
        await fixture.whenStable();

        const host = fixture.nativeElement as HTMLElement;
        const router = TestBed.inject(Router);
        await router.navigateByUrl('/?report=target');
        await fixture.whenStable();
        expect(host.querySelector('article[data-report-id="target"]')).toBeNull();
        const linked = host.querySelector('.linked-report') as HTMLElement;
        expect(linked.textContent).toContain('Zulu');
        expect(document.activeElement).toBe(linked.querySelector('app-table-row-actions button'));
        expect(host.querySelectorAll('tr.app-table__row')).toHaveLength(count);
        expect(document.querySelector('.p-dialog')).toBeNull();

        await router.navigateByUrl('/?report=row-0');
        await fixture.whenStable();
        expect(host.querySelector('article.report-row--focused')?.textContent).toContain('Alpha 0');
        await router.navigateByUrl('/');
        await fixture.whenStable();
        expect(host.querySelector('.linked-report, .report-row--focused')).toBeNull();
        expect((host.querySelector('[data-testid="table-search"]') as HTMLInputElement).value).toBe(mode === 'filter' ? 'Alpha' : '');
    });

    it('cancels the pending report list when leaving so Back can load its linked report', () => {
        fixture.destroy();
        const pending = new Subject<ReportDefinition[]>();
        serviceMock.load.mockReturnValueOnce(pending);
        fixture = TestBed.createComponent(ReportSettings);
        expect(pending.observed).toBe(true);
        fixture.destroy();
        expect(pending.observed).toBe(false);
    });

    it('reuses the shared site-scope summary for report sites', async () => {
        reports.set([
            {
                ...reportFixture(),
                sites: [
                    { id: siteID, domain: 'example.test' },
                    { id: 'site-2', domain: 'docs.example.test' }
                ]
            }
        ]);
        await fixture.whenStable();

        const summaries = fixture.nativeElement.querySelectorAll('app-site-scope-summary');
        expect(summaries.length).toBeGreaterThan(0);
        expect(summaries[0].textContent).toContain('2 sites');
        expect(summaries[0].querySelector('.pi-sitemap')).not.toBeNull();
    });

    it('keeps the report sites with their scope in the downloaded table', async () => {
        const portfolio = { ...reportFixture({ id: 'portfolio', preset: 'portfolio_digest', site_mode: 'all_accessible' }), sites: [] };
        reports.set([externalReport(), portfolio]);
        await fixture.whenStable();

        onTestFinished(() => {
            vi.restoreAllMocks();
        });
        const create = vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:reports');
        vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
        vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
        fixture.nativeElement.querySelector('[data-testid="table-export"] button').click();
        const csv = await (create.mock.calls.at(-1)![0] as Blob).text();
        expect(csv).toContain('"Scope and sites"');
        expect(csv).toContain('"Team · example.test, docs.example.test"');
        expect(csv).toContain('"Personal · All accessible sites"');
    });

    it('uses the established compact status and outcome indicators in the desktop table', async () => {
        reports.set([
            {
                ...reportFixture({ status: 'active' }),
                last_outcome: {
                    run_id: 'run-1',
                    status: 'completed',
                    scheduled_at: '2026-07-20T08:00:00Z',
                    completed_at: '2026-07-20T08:01:00Z'
                }
            }
        ]);
        await fixture.whenStable();

        const desktopTable = fixture.nativeElement.querySelector('[data-testid="report-table"]') as HTMLElement;
        const status = desktopTable.querySelector('[data-testid="report-status-indicator"]') as HTMLElement;
        const outcome = desktopTable.querySelector('[data-testid="report-outcome-indicator"]') as HTMLElement;
        const recipient = desktopTable.querySelector('[data-testid="report-recipient-status-indicator"]') as HTMLElement;

        expect(status.classList).toContain('hk-status-icon--ok');
        expect(status.getAttribute('aria-label')).toBe('Active');
        expect(status.getAttribute('title')).toBe('Active');
        expect(outcome.classList).toContain('hk-status-icon--ok');
        expect(outcome.getAttribute('aria-label')).toBe('Accepted by mail server');
        expect(outcome.getAttribute('title')).toBe('Accepted by mail server');
        expect(recipient.classList).toContain('hk-status-icon--ok');
        expect(recipient.getAttribute('aria-label')).toBe('Confirmed');
        expect(recipient.getAttribute('title')).toBe('Confirmed');
        expect(desktopTable.querySelectorAll('thead th').length).toBe(7);
    });

    it.each(['portfolio', 'Paused', 'catalog.example.test'])('shares report search for %s between desktop rows and mobile cards', async (query) => {
        reports.set([reportFixture(), { ...reportFixture({ id: 'report-2', name: 'Weekly portfolio review', status: 'paused' }), sites: [{ id: 'site-2', domain: 'catalog.example.test' }] }]);
        await fixture.whenStable();

        const search = fixture.nativeElement.querySelector('[data-testid="table-search"]') as HTMLInputElement;
        search.value = query;
        search.dispatchEvent(new Event('input'));
        await new Promise((resolve) => setTimeout(resolve, 300));
        fixture.detectChanges();
        await fixture.whenStable();

        expect(fixture.nativeElement.querySelectorAll('[data-testid="report-mobile-row"]').length).toBe(1);
        expect(fixture.nativeElement.querySelectorAll('tr.app-table__row').length).toBe(1);
        expect(fixture.nativeElement.textContent).toContain('Weekly portfolio review');
        expect(fixture.nativeElement.textContent).not.toContain('Morning growth report');
    });

    it('sorts next runs chronologically without restoring old text filters on the new date column', async () => {
        localStorage.setItem('hitkeep.table.v1.reports', JSON.stringify({ first: 0, rows: 10, filters: { nextRun: [{ value: 'Jan', matchMode: 'contains', operator: 'and' }] } }));
        reports.set([
            { ...reportFixture({ name: 'Alpha' }), next_run_at: '2026-12-12T08:00:00Z' },
            { ...reportFixture({ id: 'report-2', name: 'Zulu' }), next_run_at: '2026-01-23T08:00:00Z' }
        ]);
        await fixture.whenStable();

        const table = fixture.nativeElement.querySelector('[data-testid="report-table"]') as HTMLElement;
        const column = Array.from(table.querySelectorAll('thead th')).find((header) => header.textContent?.includes('Next run')) as HTMLElement;
        column.click();
        await fixture.whenStable();

        expect(table.querySelectorAll('tr.app-table__row')).toHaveLength(2);
        expect(table.querySelector('tr.app-table__row')?.textContent).toContain('Zulu');
        expect(table.querySelector('[data-testid="report-mobile-row"]')?.textContent).toContain('Zulu');
    });

    it('wraps long report identity, domains, and recipient addresses into the mobile summary', async () => {
        const longDomain = 'analytics-for-a-very-long-client-domain-that-must-wrap.example.test';
        const longEmail = 'a-very-long-recipient-address-that-must-wrap@example.test';
        reports.set([
            {
                ...reportFixture({ name: 'A report name that remains reachable on a very narrow screen' }),
                sites: [{ id: siteID, domain: longDomain }],
                recipients: [{ id: 'recipient-long', kind: 'external', email: longEmail, status: 'pending_confirmation' }]
            }
        ]);
        await fixture.whenStable();

        const mobile = fixture.nativeElement.querySelector('[data-testid="report-mobile-row"]') as HTMLElement;
        expect(mobile.textContent).toContain(longDomain);
        expect(mobile.textContent).toContain(longEmail);
    });

    it('uses the searchable shared site option in the report dialog', async () => {
        const component = fixture.componentInstance as TestAccess;
        component.openCreate();
        await fixture.whenStable();

        const siteSelect = document.body.querySelector('[data-testid="report-sites"]') as HTMLElement | null;
        siteSelect?.querySelector<HTMLButtonElement>('.p-select-dropdown')?.click();
        await fixture.whenStable();

        expect(siteSelect).not.toBeNull();
        expect(document.body.querySelector('.p-select-filter')).not.toBeNull();
        expect(document.body.querySelector('app-site-select-option')).not.toBeNull();
    });

    it('keeps external recipient controls as flat, interactive row actions', () => {
        const component = fixture.componentInstance as TestAccess;
        const report = {
            ...reportFixture({ scope: 'team' }),
            tenant_id: teamID,
            recipients: [
                { id: 'recipient-1', kind: 'member' as const, user_id: userID, email: 'owner@example.test', status: 'confirmed' as const },
                { id: 'recipient-2', kind: 'external' as const, email: 'client@example.test', status: 'pending_confirmation' as const }
            ]
        };

        const actions = component.reportActions(report);

        expect(actions.every((action) => action.items === undefined)).toBe(true);
        expect(actions.some((action) => action['label']?.includes('client@example.test'))).toBe(true);
        expect(actions.some((action) => action['label'] === 'Edit')).toBe(true);
    });

    it('uses the shared removable chip with a recipient-specific accessible label', async () => {
        const component = fixture.componentInstance as TestAccess;
        component.openCreate();
        component.draft.update((draft) => ({
            ...draft,
            scope: 'team',
            tenant_id: teamID,
            external_recipient_emails: ['client@example.test']
        }));
        await fixture.whenStable();

        const remove = document.body.querySelector('.external-recipient-chip .p-chip-remove-icon') as HTMLElement | null;
        expect(remove?.getAttribute('aria-label')).toBe('Remove client@example.test');
        remove?.dispatchEvent(new MouseEvent('click', { bubbles: true }));
        expect(component.draft().external_recipient_emails).toEqual([]);
    });

    it('keeps save errors inline inside the report dialog', async () => {
        serviceMock.update.mockReturnValueOnce(throwError(() => new Error('save failed')));
        const component = fixture.componentInstance as TestAccess;
        component.openEdit(reportFixture());
        component.save();
        await fixture.whenStable();

        const feedback = document.body.querySelector('[data-testid="report-dialog-feedback"]') as HTMLElement | null;
        expect(feedback?.textContent).toContain('The report could not be saved.');
        expect(document.body.querySelector('[role="dialog"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="report-list-feedback"]')).toBeNull();
    });

    it('keeps the draft visible and explains a consent conflict', async () => {
        const error = new HttpErrorResponse({ status: 409, error: { code: 'report_changed', message: 'Untrusted text' } });
        serviceMock.update.mockReturnValueOnce(throwError(() => error));
        const component = fixture.componentInstance as TestAccess;
        const original = { ...reportFixture(), updated_at: '2026-07-19T00:00:00.123456Z' };
        component.openEdit(original);
        component.draft.update((draft) => ({ ...draft, name: 'My draft' }));
        reports.set([{ ...original, status: 'paused', updated_at: '2026-07-19T00:00:00.123457Z' }]);
        component.save();
        await fixture.whenStable();

        expect(serviceMock.update).toHaveBeenCalledExactlyOnceWith(original.id, expect.objectContaining({ name: 'My draft', expected_updated_at: original.updated_at }));
        expect(component.draft().name).toBe('My draft');
        const feedback = document.body.querySelector('[data-testid="report-dialog-feedback"]');
        expect(feedback?.textContent).toContain('Reload the page and review the recipients');
        expect(feedback?.textContent).not.toContain('Untrusted text');
        expect(document.body.querySelector('[role="dialog"]')).not.toBeNull();
    });

    it('identifies opted-out recipients in the menu and only resends when mail is available', () => {
        (TestBed.inject(DashboardBootstrapService).cloudHosted as WritableSignal<boolean>).set(false);
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        const recipient = report.recipients[2]!;
        recipient.status = 'opted_out';
        recipient.opted_out_at = '2026-07-19T00:00:00Z';
        const resend = () => component.reportActions(report).find((action) => action['icon'] === 'pi pi-refresh' && action['label']?.includes(recipient.email));
        expect(resend()?.['label']).toBe('Resend invitation · second@example.test (Opted out)');
        mailStatus.set({ mail_delivery: { available: false } });
        expect(resend()?.['disabled']).toBe(true);
        component.resendConfirmation(report, recipient);
        expect(serviceMock.resendConfirmation).not.toHaveBeenCalled();

        mailStatus.set({ mail_delivery: { available: true } });
        expect(resend()?.['disabled']).toBe(false);
        serviceMock.load.mockClear();
        component.resendConfirmation(report, recipient);
        expect(serviceMock.resendConfirmation).toHaveBeenCalledExactlyOnceWith(report.id, recipient.id, report.updated_at);
        expect(serviceMock.load).toHaveBeenCalledTimes(1);
        expect(component.listFeedback()?.key).toBe('settings.reports.recipients.resent');
    });

    it('refreshes a failed invitation without resending or losing an opt-out', () => {
        (TestBed.inject(DashboardBootstrapService).cloudHosted as WritableSignal<boolean>).set(false);
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        const recipient = report.recipients[2]!;
        recipient.status = 'opted_out';
        recipient.opted_out_at = '2026-07-19T00:00:00Z';
        reports.set([report]);
        serviceMock.load.mockClear();
        const failed = new HttpErrorResponse({ status: 502, error: { code: 'smtp_send_failed' } });
        serviceMock.resendConfirmation.mockReturnValueOnce(throwError(() => failed));
        component.resendConfirmation(report, recipient);

        expect(serviceMock.resendConfirmation).toHaveBeenCalledTimes(1);
        expect(serviceMock.load).toHaveBeenCalledTimes(1);
        expect(component.listFeedback()?.key).toBe('settings.reports.recipients.resendFailed');
        expect(recipient.status).toBe('opted_out');

        serviceMock.isLoading.set(true);
        const earlier = reports();
        serviceMock.resendConfirmation.mockReturnValueOnce(throwError(() => failed));
        component.resendConfirmation(report, recipient);
        expect(reports()).not.toBe(earlier);
        expect(reports()).toEqual(earlier);
        expect(serviceMock.load).toHaveBeenCalledTimes(1);
        expect(serviceMock.resendConfirmation).toHaveBeenCalledTimes(2);
    });

    it('uses the displayed revision for resend and refreshes after a personal resubscription', () => {
        (TestBed.inject(DashboardBootstrapService).cloudHosted as WritableSignal<boolean>).set(false);
        const component = fixture.componentInstance as TestAccess;
        const report = { ...externalReport(), updated_at: '2026-07-19T00:00:00.123456Z' };
        const conflict = new HttpErrorResponse({ status: 409, error: { code: 'report_changed' } });
        serviceMock.resendConfirmation.mockReturnValueOnce(throwError(() => conflict));
        component.resendConfirmation(report, report.recipients[2]!);
        expect(serviceMock.resendConfirmation).toHaveBeenCalledExactlyOnceWith(report.id, 'recipient-3', report.updated_at);
        expect(component.listFeedback()?.key).toBe('settings.reports.reportChanged');

        serviceMock.load.mockClear();
        component.resubscribe(report);
        expect(serviceMock.load).toHaveBeenCalledTimes(1);
    });

    it('guards resume and recipient removal with the cached revision but allows a status-only pause', () => {
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        component.toggle(report);
        expect(serviceMock.update).toHaveBeenCalledWith(report.id, { status: 'paused' });

        const conflict = new HttpErrorResponse({ status: 409, error: { code: 'report_changed' } });
        serviceMock.update.mockReturnValueOnce(throwError(() => conflict));
        component.toggle({ ...report, status: 'paused' });
        expect(serviceMock.update).toHaveBeenLastCalledWith(report.id, { status: 'active', expected_updated_at: report.updated_at });
        expect(component.listFeedback()?.key).toBe('settings.reports.reportChanged');

        const confirm = vi.spyOn(fixture.debugElement.injector.get(ConfirmationService), 'confirm').mockReturnThis();
        serviceMock.update.mockReturnValueOnce(throwError(() => conflict));
        component.confirmRemoveExternalRecipient(report, report.recipients[1]!);
        confirm.mock.calls[0]![0].accept?.();
        expect(serviceMock.update).toHaveBeenLastCalledWith(report.id, { external_recipient_emails: ['second@example.test'], expected_updated_at: report.updated_at });
        expect(component.listFeedback()?.key).toBe('settings.reports.reportChanged');
        expect(serviceMock.update).toHaveBeenCalledTimes(3);
    });

    it('shows save success inline with the report list', async () => {
        reports.set([reportFixture()]);
        const component = fixture.componentInstance as TestAccess;
        component.openEdit(reportFixture());
        component.save();
        await fixture.whenStable();

        const feedback = fixture.nativeElement.querySelector('[data-testid="report-list-feedback"]') as HTMLElement | null;
        expect(feedback?.textContent).toContain('Report saved.');
        expect(document.body.querySelector('[data-testid="report-dialog-feedback"]')).toBeNull();
    });

    it('allows saved addresses to stay on a downgraded report when renaming, rescheduling or pausing', async () => {
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        serviceMock.preview.mockReturnValue(of());
        component.openEdit(report);
        component.setScope('personal');
        expect(component.draft().scope).toBe('team');
        component.draft.update((draft) => ({
            ...draft,
            name: 'Updated',
            site_ids: [...draft.site_ids].reverse(),
            schedule: { ...draft.schedule, timezone: 'UTC', local_time: '10:15', weekly_day: 3 },
            status: 'paused'
        }));
        component.removeExternalDraft('second@example.test');
        component.externalEmailInput.set('new@example.test');
        component.addExternalRecipient();
        expect(component.draft().external_recipient_emails).toEqual(['client@example.test']);
        expect(component.formValid()).toBe(true);
        await fixture.whenStable();
        expect(document.body.textContent).toContain('External delivery is paused on Free.');
        component.previewReport();
        component.previewAudience.set('external');
        component.previewReport();
        expect(serviceMock.preview).toHaveBeenCalledWith(expect.objectContaining({ name: 'Updated' }), report.id, 'member');
        expect(serviceMock.preview).toHaveBeenCalledWith(expect.objectContaining({ external_recipient_emails: ['client@example.test'] }), report.id, 'external');
        component.save();
        expect(serviceMock.update).toHaveBeenCalledWith(
            report.id,
            expect.objectContaining({
                name: 'Updated',
                status: 'paused',
                schedule: { frequency: 'weekly', timezone: 'UTC', local_time: '10:15', weekly_day: 3 },
                external_recipient_emails: ['client@example.test']
            })
        );
    });

    describe('reports managed outside the active team', () => {
        const other = { ...freeTeam, id: 'other-team', name: 'Other team' };
        const sites = ['first', 'second'].map((id) => ({ id, user_id: userID, domain: id + '.example.test', created_at: other.created_at }));
        const directory = [
            { ...freeTeam, sites: [] },
            { ...other, sites }
        ];
        const report = { ...reportFixture({ scope: 'team', tenant_id: other.id }), sites: [sites[0]!], updated_at: '2026-07-19T00:00:00.123456Z' };

        beforeEach(() => {
            TestBed.inject(TeamService).teams.set([freeTeam, other]);
            serviceMock.preview.mockReturnValue(of());
        });

        it('uses the report team for site changes, preview and save without switching the dashboard', async () => {
            const component = fixture.componentInstance as TestAccess;
            const service = TestBed.inject(SiteService);
            vi.mocked(service.fetchSitesByTeam).mockReturnValue(of(directory));
            component.openEdit(report);
            await fixture.whenStable();
            expect(component.sites()).toEqual(sites);
            expect(document.querySelector('[data-testid="external-recipient-pro-nudge"] a')).toBeNull();
            expect(document.querySelector('[data-testid="report-sites-team"]')?.textContent).toContain(other.name);
            component.setSelectedSite(sites[1]!.id);
            component.previewReport();
            component.save();
            expect(serviceMock.preview).toHaveBeenCalledWith(expect.objectContaining({ tenant_id: other.id, site_ids: ['second'] }), report.id, 'member');
            expect(serviceMock.update).toHaveBeenCalledExactlyOnceWith(report.id, expect.objectContaining({ expected_updated_at: report.updated_at, site_ids: ['second'] }));
            expect(TestBed.inject(TeamService).activeTeamId()).toBe(teamID);
            expect(service.sites().map((site) => site.id)).toEqual([siteID]);
        });

        it('retains the portfolio selection on lookup failure and retries only the lookup', async () => {
            const component = fixture.componentInstance as TestAccess;
            const lookup = vi.mocked(TestBed.inject(SiteService).fetchSitesByTeam);
            lookup.mockReturnValueOnce(throwError(() => new Error('offline'))).mockReturnValueOnce(of(directory));
            component.openEdit({ ...report, preset: 'portfolio_digest' });
            await fixture.whenStable();
            expect(component.sites()).toEqual([]);
            component.previewReport();
            component.save();
            expect(serviceMock.preview).not.toHaveBeenCalled();
            expect(serviceMock.update).not.toHaveBeenCalled();
            document.querySelector<HTMLButtonElement>('[data-testid="report-sites-retry"] button')?.click();
            await fixture.whenStable();
            expect(lookup).toHaveBeenCalledTimes(2);
            expect(component.sites()).toEqual(sites);
            expect(component.draft().site_ids).toEqual(['first']);
            expect(component.formValid()).toBe(true);
            expect(serviceMock.update).not.toHaveBeenCalled();
        });

        it('drops a slow lookup and never carries another team’s sites into an active-team draft', async () => {
            const component = fixture.componentInstance as TestAccess;
            const lookup = vi.mocked(TestBed.inject(SiteService).fetchSitesByTeam);
            const pending = new Subject<TeamSites[]>();
            lookup.mockReturnValueOnce(pending).mockReturnValueOnce(of(directory));
            component.openEdit(report);
            fixture.detectChanges();
            await vi.waitFor(() => expect(pending.observed).toBe(true));
            expect(component.formValid()).toBe(false);
            component.openEdit(reportFixture({ scope: 'team', tenant_id: teamID }));
            await fixture.whenStable();
            expect(pending.observed).toBe(false);
            pending.next(directory);
            expect(component.sites().map((site) => site.id)).toEqual([siteID]);
            expect(lookup).toHaveBeenCalledTimes(1);
            component.duplicate(report);
            await fixture.whenStable();
            expect(component.sites()).toEqual(sites);
            expect(component.draft().recipient_user_ids).toEqual([]);
            component.setScope('personal');
            component.setScope('team');
            expect(component.draft().site_ids).toEqual([]);
            expect(component.formValid()).toBe(false);
        });
    });

    it('keeps the recipient picker on the selected team during a slow request', () => {
        const component = fixture.componentInstance as TestAccess;
        const first = new Subject<{ user_id: string; email: string }[]>();
        listTeamMembers.mockReturnValueOnce(first).mockReturnValueOnce(of([{ user_id: 'next', email: 'next@example.test' }]));
        component.openEdit(reportFixture({ scope: 'team', tenant_id: teamID }));
        expect(first.observed).toBe(true);
        component.openEdit(reportFixture({ id: 'next', scope: 'team', tenant_id: 'next-team' }));
        first.next([{ user_id: userID, email: 'previous@example.test' }]);
        expect(component.memberOptions()).toEqual([{ label: 'next@example.test', value: 'next' }]);
        expect(first.observed).toBe(false);
    });

    it('shows the saved opt-out when an invited address joins the team and moves into the member picker', async () => {
        (TestBed.inject(DashboardBootstrapService).cloudHosted as WritableSignal<boolean>).set(false);
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        const recipient = report.recipients[2]!;
        recipient.status = 'opted_out';
        recipient.opted_out_at = '2026-07-19T00:00:00Z';
        recipient.invitation_state = 'sent';
        const joined = { user_id: 'joined', email: 'Second@example.test' };
        listTeamMembers.mockReturnValueOnce(of([joined]));
        serviceMock.preview.mockReturnValue(of());
        component.openEdit(report);
        await fixture.whenStable();

        const labels = Array.from(document.body.querySelectorAll('.external-recipient-chip .p-chip-label'), (chip) => chip.textContent?.trim());
        expect(labels).toEqual(['client@example.test', 'second@example.test (Opted out)']);
        component.externalEmailInput.set(joined.email);
        component.addExternalRecipient();
        expect(component.draft().recipient_user_ids).toContain(joined.user_id);
        expect(component.draft().external_recipient_emails).toEqual(['client@example.test']);
        expect(component.memberOptions()).toEqual([{ label: 'Second@example.test (Opted out)', value: joined.user_id }]);
        expect(serviceMock.resendConfirmation).not.toHaveBeenCalled();

        listTeamMembers.mockReturnValueOnce(of([joined]));
        component.duplicate(report);
        expect(component.memberOptions()).toEqual([{ label: joined.email, value: joined.user_id }]);
    });

    it('marks an opted-out member address typed while the member list is loading', async () => {
        (TestBed.inject(DashboardBootstrapService).cloudHosted as WritableSignal<boolean>).set(false);
        const component = fixture.componentInstance as TestAccess;
        const report = reportFixture({ scope: 'team', tenant_id: teamID });
        report.recipients[0] = { ...report.recipients[0]!, status: 'opted_out', opted_out_at: '2026-07-19T00:00:00Z' };
        const members = new Subject<{ user_id: string; email: string }[]>();
        listTeamMembers.mockReturnValueOnce(members);
        serviceMock.preview.mockReturnValue(of());
        component.openEdit(report);
        component.externalEmailInput.set('Owner@example.test');
        component.addExternalRecipient();
        await fixture.whenStable();

        expect(document.body.querySelector('.external-recipient-chip .p-chip-label')?.textContent?.trim()).toBe('owner@example.test (Opted out)');
        members.next([{ user_id: userID, email: 'owner@example.test' }]);
        members.complete();
        expect(component.memberOptions()[0]?.label).toBe('owner@example.test (Opted out)');
        expect(serviceMock.resendConfirmation).not.toHaveBeenCalled();
    });

    it('retains declined recipients when editing and omits them from a new team report', () => {
        const component = fixture.componentInstance as TestAccess;
        const report = reportFixture({ scope: 'team', tenant_id: teamID });
        const declined = { status: 'opted_out' as const, opted_out_at: '2026-07-18T04:00:00Z' };
        report.recipients = [{ ...report.recipients[0]!, ...declined }];
        listTeamMembers.mockReturnValueOnce(of([{ user_id: userID, email: 'owner@example.test' }]));
        component.openEdit(report);
        expect(component.memberOptions()[0]?.label).toContain('Opted out');
        expect(component.draft().recipient_user_ids).toEqual([userID]);
        expect(component.formValid()).toBe(true);

        report.recipients.push({ id: 'other', kind: 'external', email: 'other@example.test', ...declined });
        component.duplicate(report);
        expect(component.draft().recipient_user_ids).toEqual([]);
        expect(component.draft().external_recipient_emails).toEqual([]);
        expect(component.formValid()).toBe(false);
    });

    it('copies team settings without trusting recipient choices from a stale list', () => {
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        component.duplicate(report);
        expect(component.draft()).toMatchObject({
            scope: 'team',
            tenant_id: report.tenant_id,
            site_ids: report.sites.map((site) => site.id),
            schedule: report.schedule,
            status: 'draft',
            recipient_user_ids: [],
            external_recipient_emails: []
        });
        expect(component.formValid()).toBe(false);

        component.duplicate(reportFixture());
        expect(component.draft().recipient_user_ids).toEqual([userID]);
    });

    it('blocks expanded scopes and added addresses after a downgrade', async () => {
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        const preview = new Subject<never>();
        serviceMock.preview.mockReturnValue(preview);
        component.openEdit(report);
        await fixture.whenStable();
        const saved = component.draft();
        component.previewReport();
        for (const change of [
            { site_ids: [siteID] },
            { site_ids: [siteID, 'other'] },
            { site_ids: [...saved.site_ids, 'extra'] },
            { site_mode: 'all_accessible' as const },
            { preset: 'site_summary' as const },
            { schedule: { frequency: 'daily' as const, timezone: 'UTC', local_time: '08:00' } },
            { external_recipient_emails: ['new@example.test'] }
        ]) {
            component.draft.set({ ...saved, ...change });
            expect(component.formValid()).toBe(false);
            component.previewReport();
            component.save();
        }
        await fixture.whenStable();
        expect(preview.observed).toBe(false);
        expect(document.body.querySelector('[data-testid="report-email-preview-restricted"]')?.textContent).toContain('Remove all external addresses');
        expect(serviceMock.preview).toHaveBeenCalledTimes(1);
        expect(serviceMock.update).not.toHaveBeenCalled();
        component.duplicate(report);
        expect(component.formValid()).toBe(false);
        component.save();
        expect(serviceMock.create).not.toHaveBeenCalled();

        component.openEdit(report);
        component.draft.update((draft) => ({ ...draft, site_ids: [siteID] }));
        for (const email of saved.external_recipient_emails) component.removeExternalDraft(email);
        component.save();
        expect(serviceMock.update).toHaveBeenCalledWith(report.id, expect.objectContaining({ site_ids: [siteID], external_recipient_emails: [] }));
    });

    it.each(['paid', 'self-hosted'])('preserves external changes with reconfirmation for %s teams', async (plan) => {
        if (plan === 'paid') {
            const teams = TestBed.inject(TeamService).teams as WritableSignal<Team[]>;
            teams.set([{ ...freeTeam, entitlements: { ...freeTeam.entitlements!, allow_external_report_recipients: true } }]);
        } else {
            (TestBed.inject(DashboardBootstrapService).cloudHosted as WritableSignal<boolean>).set(false);
        }
        serviceMock.preview.mockReturnValue(of());
        const component = fixture.componentInstance as TestAccess;
        const report = externalReport();
        component.openEdit(report);
        component.externalEmailInput.set('new@example.test');
        component.addExternalRecipient();
        component.draft.update((draft) => ({ ...draft, site_ids: [siteID] }));
        await fixture.whenStable();
        const address = document.querySelector('[data-testid="report-external-recipient"]');
        const hint = document.getElementById(address?.getAttribute('aria-describedby') ?? '');
        expect(hint?.textContent).toContain('Saving a draft can send confirmation emails.');
        expect(document.body.textContent).toContain('External recipients must confirm again.');
        expect(component.externalRecipientsLocked()).toBe(false);
        component.previewReport();
        expect(serviceMock.preview).toHaveBeenCalledWith(expect.objectContaining({ site_ids: [siteID] }), report.id, 'member');
        component.save();
        expect(serviceMock.update).toHaveBeenCalledWith(report.id, expect.objectContaining({ external_recipient_emails: ['client@example.test', 'second@example.test', 'new@example.test'] }));
    });

    it('keeps site selection explicit when editing a team portfolio and saves the previewed sites', async () => {
        const component = fixture.componentInstance as TestAccess;
        const report = reportFixture({ scope: 'team', tenant_id: teamID, preset: 'portfolio_digest' });
        serviceMock.preview.mockReturnValue(of());
        component.openEdit(report);
        await fixture.whenStable();

        expect(document.body.querySelector('label[for="report-site-mode"]')).toBeNull();
        expect(document.body.querySelector('[data-testid="report-sites"]')).not.toBeNull();
        const name = document.querySelector<HTMLInputElement>('[data-testid="report-name"]')!;
        name.value = 'Team digest';
        name.dispatchEvent(new Event('input', { bubbles: true }));
        await fixture.whenStable();

        component.previewReport();
        const selection = { name: 'Team digest', site_mode: 'selected', site_ids: [siteID] };
        expect(serviceMock.preview).toHaveBeenCalledWith(expect.objectContaining(selection), report.id, 'member');
        const buttons = Array.from(document.querySelectorAll<HTMLButtonElement>('.dialog-shell-footer button'));
        buttons.find((button) => button.textContent?.includes('Save'))?.click();
        expect(serviceMock.update).toHaveBeenCalledExactlyOnceWith(report.id, expect.objectContaining({ ...selection, expected_updated_at: report.updated_at }));
    });

    it('blocks a stale all-sites choice for teams but preserves personal portfolios', async () => {
        const component = fixture.componentInstance as TestAccess;
        serviceMock.preview.mockReturnValue(of());
        component.openEdit(reportFixture({ scope: 'team', tenant_id: teamID, preset: 'portfolio_digest' }));
        component.draft.update((draft) => ({ ...draft, site_mode: 'all_accessible' }));
        component.previewReport();
        component.save();
        expect(serviceMock.preview).not.toHaveBeenCalled();
        expect(serviceMock.update).not.toHaveBeenCalled();

        const personal = { ...reportFixture({ preset: 'portfolio_digest', site_mode: 'all_accessible' }), sites: [] };
        component.openEdit(personal);
        await fixture.whenStable();
        expect(document.body.querySelector('label[for="report-site-mode"]')).not.toBeNull();
        component.previewReport();
        component.save();
        expect(serviceMock.preview).toHaveBeenCalledWith(expect.objectContaining({ site_mode: 'all_accessible' }), personal.id, 'member');
        expect(serviceMock.update).toHaveBeenCalledExactlyOnceWith(personal.id, expect.objectContaining({ site_mode: 'all_accessible', site_ids: [] }));
    });

    it('omits immutable scope fields from report updates', () => {
        const report = reportFixture({ scope: 'team', tenant_id: teamID });
        const component = fixture.componentInstance as TestAccess;
        component.openEdit(report);

        component.save();

        expect(serviceMock.update).toHaveBeenCalledTimes(1);
        const update = serviceMock.update.mock.calls[0]?.[1] as Record<string, unknown>;
        expect(update['scope']).toBeUndefined();
        expect(update['tenant_id']).toBeUndefined();
        expect(update['name']).toBe(report.name);
        expect(update['preset']).toBe(report.preset);
        expect(update['status']).toBe(report.status);
    });

    it('shows an actionable initial error separately from an empty collection', async () => {
        serviceMock.load.mockReturnValueOnce(throwError(() => new Error('load failed')));
        const component = fixture.componentInstance as TestAccess;
        component.refresh();
        await fixture.whenStable();

        expect(component.initialLoadError()).toBe(true);
        expect(fixture.nativeElement.textContent).toContain('Reports are unavailable');
        expect(fixture.nativeElement.querySelector('app-page-state button')).not.toBeNull();
    });

    it('keeps stale reports visible when refresh fails', async () => {
        reports.set([reportFixture()]);
        serviceMock.load.mockReturnValueOnce(throwError(() => new Error('refresh failed')));
        const component = fixture.componentInstance as TestAccess;
        component.refresh();
        await fixture.whenStable();

        expect(fixture.nativeElement.textContent).toContain('Morning growth report');
        expect(fixture.nativeElement.querySelector('[data-testid="report-list-feedback"]')?.textContent).toContain('Reports could not be loaded.');
    });

    it('prevents duplicate previews and keeps preview errors in the editor', async () => {
        const previewRequest = new Subject<never>();
        serviceMock.preview.mockReturnValue(previewRequest);
        const component = fixture.componentInstance as TestAccess;
        component.openCreate();
        component.draft.update((draft) => ({ ...draft, name: 'Preview test' }));
        component.previewReport();
        component.previewReport();
        expect(serviceMock.preview).toHaveBeenCalledTimes(1);
        expect(component.previewLoading()).toBe(true);

        previewRequest.error(new Error('preview failed'));
        await fixture.whenStable();
        expect(component.previewLoading()).toBe(false);
        expect(document.body.querySelector('[data-testid="report-dialog-feedback"]')?.textContent).toContain('The preview could not be generated.');
    });

    it('keeps the revision conflict visible through late and subsequent previews', async () => {
        const component = fixture.componentInstance as TestAccess;
        const late = new Subject<never>();
        serviceMock.preview.mockReturnValue(of()).mockReturnValueOnce(late);
        serviceMock.update.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 409, error: { code: 'report_changed' } })));
        component.openEdit(reportFixture());
        component.previewReport();
        component.save();
        late.error(new Error('Preview unavailable'));
        await fixture.whenStable();

        const feedback = () => document.body.querySelector('[data-testid="report-dialog-feedback"]')?.textContent;
        expect(feedback()).toContain('Reload the page and review the recipients');
        component.previewReport();
        await fixture.whenStable();
        expect(feedback()).toContain('Reload the page and review the recipients');
        expect(serviceMock.update).toHaveBeenCalledTimes(1);
    });

    it('re-renders the email preview shortly after the draft settles', () => {
        vi.useFakeTimers();
        try {
            serviceMock.preview.mockReturnValue(
                of({
                    subject: 'Live preview',
                    preset: 'site_summary',
                    schedule: { frequency: 'daily', timezone: 'UTC', local_time: '08:00' },
                    site_count: 1,
                    recipient_count: 1,
                    pending_recipient_count: 0,
                    period_start: '2026-09-28T00:00:00Z',
                    period_end: '2026-09-29T00:00:00Z',
                    suppressed: false,
                    scheduled_for: '2026-09-30T08:00:00Z',
                    audience: 'member',
                    from_name: 'HitKeep',
                    from_address: 'reports@hitkeep.example',
                    preheader: 'Live preview',
                    html: '<html><head></head><body>x</body></html>',
                    text: 'x'
                })
            );
            const component = fixture.componentInstance as TestAccess;
            component.openCreate();
            component.draft.update((draft) => ({ ...draft, name: 'Live preview' }));
            TestBed.tick();
            expect(serviceMock.preview).not.toHaveBeenCalled();

            vi.advanceTimersByTime(600);
            expect(serviceMock.preview).toHaveBeenCalledTimes(1);
            expect(serviceMock.preview.mock.calls[0][2]).toBe('member');

            component.draft.update((draft) => ({ ...draft, name: 'Live preview v2' }));
            TestBed.tick();
            vi.advanceTimersByTime(300);
            component.draft.update((draft) => ({ ...draft, name: 'Live preview v3' }));
            TestBed.tick();
            vi.advanceTimersByTime(600);
            expect(serviceMock.preview).toHaveBeenCalledTimes(2);
            expect(serviceMock.preview.mock.calls[1][0].name).toBe('Live preview v3');
        } finally {
            vi.useRealTimers();
        }
    });

    it('cancels a closed history request and ignores late results and errors after switching reports', async () => {
        const component = fixture.componentInstance as TestAccess;
        const a = reportFixture({ id: 'A', name: 'First' });
        const b = reportFixture({ id: 'B', name: 'Second' });
        const delayed = new Subject<ReportRun[]>();
        const lateError = new Subject<ReportRun[]>();
        const current = runFixture('B');
        serviceMock.runs
            .mockReturnValueOnce(delayed)
            .mockReturnValueOnce(of([current]))
            .mockReturnValueOnce(lateError)
            .mockReturnValueOnce(of([current]));
        component.openHistory(a);
        await fixture.whenStable();
        expect(document.body.querySelector('.p-dialog [role="status"]')?.textContent).toContain('Loading delivery history for First');
        component.onHistoryVisibleChange(false);
        expect(delayed.observed).toBe(false);
        expect(component.historyLoading()).toBe(false);
        component.openHistory(b);
        delayed.next([runFixture('A')]);
        expect(component.runs()).toEqual([current]);
        component.openHistory(a);
        component.openHistory(b);
        lateError.error(new Error('A failed'));
        expect(serviceMock.runs.mock.calls).toEqual([['A'], ['B'], ['A'], ['B']]);
        expect(component.historyFeedback()).toBeNull();
        expect(component.runs()).toEqual([current]);
        component.onHistoryVisibleChange(false);
        expect(component.runs()).toEqual([]);
    });

    it('never restores a removed delivery address from an older report list', async () => {
        const component = fixture.componentInstance as TestAccess;
        const cached = reportFixture({ scope: 'team', tenant_id: teamID });
        cached.recipients.push({ id: 'removed', kind: 'external', email: 'removed@example.test', status: 'confirmed' });
        const run = runFixture(cached.id);
        run.deliveries = [
            { id: 'previous', recipient_id: 'removed', recipient_kind: 'external', status: 'failed', attempt_count: 4 },
            { id: 'current', recipient_id: 'recipient-1', recipient_kind: 'member', recipient_email: 'current@example.test', status: 'accepted', attempt_count: 1 }
        ];
        serviceMock.runs.mockReturnValueOnce(of([run]));
        component.openHistory(cached);
        await fixture.whenStable();

        const row = document.body.querySelector('.history-row');
        expect(row?.textContent).toContain('Recipient unavailable');
        expect(row?.textContent).toContain('current@example.test');
        expect(row?.textContent).not.toContain('removed@example.test');
    });

    it('keeps paused report history readable without offering a retry or exposing internal IDs', async () => {
        const component = fixture.componentInstance as TestAccess;
        const run = runFixture('paused');
        run.deliveries = [
            {
                id: 'delivery',
                recipient_id: 'former-recipient-id',
                recipient_kind: 'member',
                status: 'skipped',
                attempt_count: 1,
                safe_error_code: 'report_period_changed'
            }
        ];
        serviceMock.runs.mockReturnValueOnce(of([run]));
        component.openHistory(reportFixture({ id: run.report_id, status: 'paused' }));
        await fixture.whenStable();
        const row = document.body.querySelector('.history-row');
        expect(row?.textContent).toContain('Recipient unavailable');
        expect(row?.textContent).not.toContain('former-recipient-id');
        expect(row?.textContent).toContain('The schedule now covers different dates.');
        expect(row?.textContent).toContain('1 delivery');
        expect(row?.textContent).toContain('1 attempt');
        expect(row?.querySelector('button')).toBeNull();
        component.retry(run);
        expect(serviceMock.retry).not.toHaveBeenCalled();
    });

    it('identifies each retry button by its displayed run date', async () => {
        const component = fixture.componentInstance as TestAccess;
        const first = runFixture('A');
        const second = { ...first, id: 'older', scheduled_for: '2026-07-19T08:00:00Z' };
        serviceMock.runs.mockReturnValueOnce(of([first, second]));
        component.openHistory(reportFixture({ id: 'A', status: 'active' }));
        await fixture.whenStable();

        const rows = Array.from(document.body.querySelectorAll('.history-row'));
        expect(rows).toHaveLength(2);
        for (const row of rows) {
            expect(row.querySelector('button')?.getAttribute('aria-label')).toBe('Retry · ' + row.querySelector('strong')?.textContent);
        }
    });

    it('refreshes the selected history after a retry and replaces the failed row', async () => {
        const component = fixture.componentInstance as TestAccess;
        const failed = runFixture('A');
        const refresh = new Subject<ReportRun[]>();
        serviceMock.runs.mockReturnValueOnce(of([failed])).mockReturnValueOnce(refresh);
        component.openHistory(reportFixture({ id: 'A', status: 'active' }));
        await fixture.whenStable();
        document.body.querySelector<HTMLButtonElement>('.history-row button')!.click();
        await fixture.whenStable();

        expect(serviceMock.runs.mock.calls).toEqual([['A'], ['A']]);
        expect(document.body.querySelector('[data-testid="report-history-loading"]')).not.toBeNull();
        expect(document.body.querySelector('.history-row button')).toBeNull();
        refresh.next([{ ...failed, status: 'running' }, runFixture('B')]);
        refresh.complete();
        await fixture.whenStable();

        expect(document.body.querySelector('[data-testid="report-history-feedback"]')?.textContent).toContain('Delivery retry queued.');
        expect(document.body.querySelectorAll('.history-row')).toHaveLength(1);
        expect(document.body.querySelector('.history-row')?.textContent).toContain('Sending');
        expect(document.body.querySelector('.history-row button')).toBeNull();
        component.retry(failed);
        expect(serviceMock.retry).toHaveBeenCalledExactlyOnceWith(failed.id);
    });

    it('offers a history refresh instead of repeating the retry when the follow-up read fails', async () => {
        const component = fixture.componentInstance as TestAccess;
        const run = runFixture('A');
        serviceMock.runs
            .mockReturnValueOnce(of([run]))
            .mockReturnValueOnce(throwError(() => new Error('history failed')))
            .mockReturnValueOnce(of([{ ...run, status: 'completed' }]));
        component.openHistory(reportFixture({ id: 'A', status: 'active' }));
        component.retry(run);
        await fixture.whenStable();
        expect(document.body.querySelector('[data-testid="report-history-feedback"]')?.textContent).toContain('Delivery history could not be loaded.');
        expect(document.body.querySelector('.history-row button')).toBeNull();
        document.body.querySelector<HTMLButtonElement>('.history-error-action button')!.click();
        await fixture.whenStable();
        expect(document.body.querySelector('.history-row')?.textContent).toContain('Accepted by mail server');
        expect(serviceMock.retry).toHaveBeenCalledTimes(1);
    });

    it.each(['success', 'error'])('ignores a late %s from the history refresh after switching reports', async (result) => {
        const component = fixture.componentInstance as TestAccess;
        const failed = runFixture('A');
        const refresh = new Subject<ReportRun[]>();
        serviceMock.runs
            .mockReturnValueOnce(of([failed]))
            .mockReturnValueOnce(refresh)
            .mockReturnValueOnce(of([{ ...runFixture('B'), status: 'completed' }]));
        component.openHistory(reportFixture({ id: 'A', status: 'active' }));
        component.retry(failed);
        expect(refresh.observed).toBe(true);
        component.openHistory(reportFixture({ id: 'B', status: 'active' }));
        expect(refresh.observed).toBe(false);
        if (result === 'success') refresh.next([failed]);
        else refresh.error(new Error('Old history failed'));
        await fixture.whenStable();

        expect(component.historyActionID()).toBeNull();
        expect(document.body.querySelector('[data-testid="report-history-feedback"]')).toBeNull();
        expect(document.body.querySelector('.history-row')?.textContent).toContain('Accepted by mail server');
        expect(document.body.querySelector('.history-row button')).toBeNull();
    });

    it.each(['success', 'error'])('only retries listed failures for the selected report and isolates a late retry %s', async (result) => {
        const component = fixture.componentInstance as TestAccess;
        const a = runFixture('A');
        const b = runFixture('B');
        const pending = new Subject<void>();
        serviceMock.runs.mockReturnValueOnce(of([a])).mockReturnValueOnce(of([a, b]));
        serviceMock.retry.mockReturnValueOnce(pending);
        component.openHistory(reportFixture({ id: 'A', status: 'active' }));
        await fixture.whenStable();
        expect(document.body.querySelector('.history-row button')?.textContent).toContain('Retry');
        component.retry(a);
        component.retry(a);
        component.onHistoryVisibleChange(false);
        component.openHistory(reportFixture({ id: 'B', status: 'active' }));
        expect(component.historyActionID()).toBeNull();
        expect(component.runs()).toEqual([b]);
        component.retry(a);
        component.retry(b);
        if (result === 'success') pending.next();
        else pending.error(new Error('A failed'));
        await fixture.whenStable();
        expect(serviceMock.runs.mock.calls).toEqual([['A'], ['B'], ['B']]);
        expect(document.body.querySelector('[data-testid="report-history-feedback"]')?.textContent).toContain('Delivery retry queued.');
        expect(serviceMock.retry.mock.calls).toEqual([['run-A'], ['run-B']]);
        expect(component.historyFeedback()?.key).toBe('settings.reports.retryQueued');
    });

    it('explains an empty retry in the selected history without rendering server text', async () => {
        const component = fixture.componentInstance as TestAccess;
        const run = runFixture('A');
        serviceMock.runs.mockReturnValueOnce(of([run]));
        const conflict = (code: string) => throwError(() => new HttpErrorResponse({ status: 409, error: { code, message: 'Untrusted text' } }));
        serviceMock.retry.mockReturnValueOnce(conflict('no_retryable_deliveries')).mockReturnValueOnce(conflict('mail_unavailable'));
        component.openHistory(reportFixture({ id: 'A', status: 'active' }));
        component.retry(run);
        await fixture.whenStable();
        const feedback = document.body.querySelector('[data-testid="report-history-feedback"][role="alert"]');
        expect(feedback?.textContent).toContain('No failed deliveries in this run can be retried.');
        expect(feedback?.textContent).not.toContain('Untrusted text');
        expect(component.historyActionID()).toBeNull();
        component.retry(run);
        expect(component.historyFeedback()?.key).toBe('settings.reports.errors.action');
    });

    it('allows a viewer to refresh a failed history load but never retry delivery', async () => {
        const component = fixture.componentInstance as TestAccess;
        const report = { ...reportFixture({ status: 'active' }), owner_user_id: 'another-user' };
        const run = runFixture(report.id);
        serviceMock.runs.mockReturnValueOnce(throwError(() => new Error('unavailable'))).mockReturnValueOnce(of([run]));
        component.openHistory(report);
        await fixture.whenStable();
        expect(document.body.querySelector('[data-testid="report-history-feedback"][role="alert"]')?.textContent).toContain(report.name);
        component.reloadHistory();
        await fixture.whenStable();
        expect(document.body.querySelector('.history-row')).not.toBeNull();
        expect(document.body.querySelector('.history-row button')).toBeNull();
        component.retry(run);
        expect(serviceMock.retry).not.toHaveBeenCalled();
    });

    it('surfaces team-member and history loading failures locally', async () => {
        listTeamMembers.mockReturnValueOnce(throwError(() => new Error('members failed'))).mockReturnValueOnce(throwError(() => new Error('members failed')));
        serviceMock.runs.mockReturnValueOnce(throwError(() => new Error('history failed')));
        const component = fixture.componentInstance as TestAccess;
        component.openCreate();
        component.setScope('team');
        component.openHistory(reportFixture());
        await fixture.whenStable();

        expect(component.membersError()).toBe(true);
        expect(document.body.querySelector('[data-testid="report-members-error"]')?.textContent).toContain('Team members could not be loaded.');
        expect(component.historyLoading()).toBe(false);
        expect(document.body.querySelector('[data-testid="report-history-feedback"]')?.textContent).toContain('Delivery history could not be loaded.');
    });

    function externalReport(): ReportDefinition {
        const report = reportFixture({ scope: 'team', tenant_id: teamID, preset: 'portfolio_digest', status: 'active' });
        return {
            ...report,
            schedule: { frequency: 'weekly', weekly_day: 1, timezone: 'Europe/Berlin', local_time: '08:00' },
            sites: [...report.sites, { id: 'site-2', domain: 'docs.example.test' }],
            recipients: [...report.recipients, { id: 'recipient-2', kind: 'external', email: 'client@example.test', status: 'confirmed' }, { id: 'recipient-3', kind: 'external', email: 'second@example.test', status: 'pending_confirmation' }]
        };
    }

    function runFixture(reportID: string): ReportRun {
        return {
            id: 'run-' + reportID,
            report_id: reportID,
            scheduled_for: '2026-07-20T08:00:00Z',
            period_start: '2026-07-19T00:00:00Z',
            period_end: '2026-07-19T23:59:59Z',
            status: 'failed',
            deliveries: []
        };
    }

    function reportFixture(overrides: Partial<ReportDefinitionInput> & { id?: string } = {}): ReportDefinition {
        return {
            id: overrides.id ?? 'report-1',
            owner_user_id: userID,
            tenant_id: overrides.tenant_id,
            name: overrides.name ?? 'Morning growth report',
            scope: overrides.scope ?? 'personal',
            preset: overrides.preset ?? 'site_summary',
            site_mode: overrides.site_mode ?? 'selected',
            sites: [{ id: siteID, domain: 'example.test' }],
            recipients: [{ id: 'recipient-1', kind: 'member', user_id: userID, email: 'owner@example.test', status: 'confirmed' }],
            schedule: overrides.schedule ?? { frequency: 'daily', timezone: 'Europe/Berlin', local_time: '08:00' },
            status: overrides.status ?? 'draft',
            consent_version: 1,
            created_at: '2026-07-19T00:00:00Z',
            updated_at: '2026-07-19T00:00:00Z'
        };
    }
});
