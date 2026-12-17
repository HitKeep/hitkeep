import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { FormControl, ReactiveFormsModule, Validators } from '@angular/forms';
import { Router } from '@angular/router';
import { compatForm } from '@angular/forms/signals/compat';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { CrudDialog } from '@components/crud-dialog/crud-dialog';
import { dialogCancelButton, dialogDangerButton } from '@components/dialog-actions/dialog-actions';
import { AppTable, AppTableCell, AppTableColumn, AppTableSlot } from '@components/table/table';
import { TableRowActionItem } from '@components/table-row-actions/table-row-actions';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { Site } from '@models/analytics.types';
import { AccessService } from '@services/access.service';
import { TeamService } from '@services/team.service';
import { SiteService } from '@features/sites/services/site.service';
import { SettingsCard } from '@features/settings/components/settings-card';
import { NavigationNoticeService } from '@services/navigation-notice.service';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { ButtonModule } from '@openng/optimus-ui/button';
import { ConfirmDialogModule } from '@openng/optimus-ui/confirmdialog';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { SelectModule } from '@openng/optimus-ui/select';

interface SiteMember {
    id: string;
    user_id: string;
    email: string;
    role: string;
    added_at: string;
}

@Component({
    selector: 'app-site-team-settings',
    imports: [ReactiveFormsModule, ConfirmDialogModule, ButtonModule, SelectModule, InputTextModule, MessageModule, CrudDialog, AppTable, AppTableCell, AppTableSlot, SettingsCard, TranslocoPipe],
    providers: [ConfirmationService],
    changeDetection: ChangeDetectionStrategy.OnPush,
    templateUrl: './site-team-settings.html'
})
export class SiteTeamSettings {
    private http = inject(HttpClient);
    private confirmationService = inject(ConfirmationService);
    private transloco = inject(TranslocoService);
    private teamService = inject(TeamService);
    private siteService = inject(SiteService);
    private router = inject(Router);
    private navigationNotice = inject(NavigationNoticeService);
    private access = inject(AccessService);
    private activeLanguage = toSignal(this.transloco.langChanges$, { initialValue: this.transloco.getActiveLang() });

    site = input.required<Site | null>();

    protected members = signal<SiteMember[]>([]);
    protected isLoading = signal(false);
    protected isAdding = signal(false);
    protected isAddMemberDialogVisible = signal(false);
    protected isTransferring = signal(false);
    protected memberErrorKey = signal<string | null>(null);
    protected memberSuccessKey = signal<string | null>(null);
    protected transferErrorKey = signal<string | null>(null);
    protected transferSuccessKey = signal<string | null>(null);

    private readonly memberFormModel = signal({
        email: new FormControl('', { nonNullable: true, validators: [Validators.required, Validators.email] }),
        role: new FormControl('viewer', { nonNullable: true, validators: [Validators.required] })
    });
    protected readonly memberForm = compatForm(this.memberFormModel);
    private readonly transferFormModel = signal({
        teamId: new FormControl('', { nonNullable: true, validators: [Validators.required] })
    });
    protected readonly transferForm = compatForm(this.transferFormModel);

    protected roleOptions = computed(() => {
        this.activeLanguage();
        return [
            { label: this.transloco.translate('roles.owner'), value: 'owner' },
            { label: this.transloco.translate('roles.admin'), value: 'admin' },
            { label: this.transloco.translate('roles.editor'), value: 'editor' },
            { label: this.transloco.translate('roles.viewer'), value: 'viewer' }
        ];
    });
    protected readonly memberColumns = computed<AppTableColumn<SiteMember>[]>(() => [
        { field: 'email', headerKey: 'common.columns.email', frozen: true },
        { field: 'role', headerKey: 'common.columns.role', type: 'enum', groupable: true, options: this.roleOptions() },
        { field: 'added_at', headerKey: 'common.columns.added', type: 'date' }
    ]);
    protected readonly availableTransferTeams = computed(() => {
        if (!this.canManageTeam()) return [];
        this.activeLanguage();
        const currentTeamId = this.teamService.activeTeamId();
        return this.teamService
            .teams()
            .filter((team) => team.id !== currentTeamId && (team.role === 'owner' || team.role === 'admin'))
            .map((team) => ({
                label: team.name,
                value: team.id
            }));
    });
    protected readonly canManageTeam = computed(() => {
        const currentSite = this.site();
        return !!currentSite && this.access.canSite(currentSite.id, SITE_CAPABILITIES.manageTeam);
    });

    constructor() {
        // Automatically reload members whenever the 'site' input signal changes
        effect(() => {
            const currentSite = this.site();
            if (currentSite) {
                this.loadMembers(currentSite.id);
            } else {
                this.members.set([]);
            }
        });
    }

    loadMembers(siteId: string) {
        this.isLoading.set(true);
        this.http.get<SiteMember[]>(`/api/sites/${siteId}/members`).subscribe({
            next: (members) => {
                this.members.set(members);
                this.isLoading.set(false);
            },
            error: (err) => {
                console.error('Failed to load members', err);
                this.isLoading.set(false);
            }
        });
    }

    openAddMemberDialog() {
        if (!this.canManageTeam()) return;
        this.memberErrorKey.set(null);
        this.isAddMemberDialogVisible.set(true);
    }

    onAddMemberDialogVisibleChange(visible: boolean) {
        this.isAddMemberDialogVisible.set(visible);
        if (!visible) {
            this.resetMemberForm();
        }
    }

    addMember() {
        const siteId = this.site()?.id;
        const email = this.memberForm.email().value().trim();
        const role = this.memberForm.role().value();
        if (!siteId || !this.canManageTeam()) return;
        if (this.memberForm().invalid() || !email) {
            this.memberForm.email().markAsTouched();
            this.memberForm.role().markAsTouched();
            return;
        }

        this.isAdding.set(true);
        this.memberErrorKey.set(null);
        this.memberSuccessKey.set(null);
        this.http
            .post(`/api/sites/${siteId}/members`, {
                email,
                role
            })
            .subscribe({
                next: () => {
                    this.closeAddMemberDialog();
                    this.memberSuccessKey.set('sites.team.addMemberSuccess');
                    this.isAdding.set(false);
                    this.loadMembers(siteId);
                },
                error: (err: HttpErrorResponse) => {
                    this.isAdding.set(false);
                    this.memberErrorKey.set(err.error?.code === 'sso_domain_mismatch' ? 'admin.team.sso.policy.domainError' : 'sites.team.errors.addFailed');
                }
            });
    }

    transferSite() {
        const siteId = this.site()?.id;
        const teamId = this.transferForm.teamId().value().trim();
        if (!siteId || !teamId || !this.canManageTeam()) return;

        this.isTransferring.set(true);
        this.transferErrorKey.set(null);
        this.transferSuccessKey.set(null);

        this.http
            .post(`/api/sites/${siteId}/transfer-team`, {
                team_id: teamId
            })
            .subscribe({
                next: () => {
                    this.transferForm.teamId().control().reset('');
                    this.transferSuccessKey.set('sites.team.transfer.success');
                    this.siteService.sites.update((sites) => sites.filter((site) => site.id !== siteId));
                    if (this.siteService.activeSite()?.id === siteId) {
                        this.siteService.activeSite.set(null);
                    }
                    this.siteService.loadSites();
                    this.isTransferring.set(false);
                    void this.router.navigate(['/overview']).then((navigated) => {
                        if (navigated) this.navigationNotice.show('sites.settings.notices.siteTransferred');
                    });
                },
                error: (error: unknown) => {
                    if (error instanceof HttpErrorResponse && error.status === 403) {
                        this.transferErrorKey.set('sites.team.transfer.errors.forbidden');
                    } else {
                        this.transferErrorKey.set('sites.team.transfer.errors.generic');
                    }
                    this.isTransferring.set(false);
                }
            });
    }

    readonly memberActions = (member: SiteMember): TableRowActionItem[] => {
        this.activeLanguage();
        return [
            {
                label: this.transloco.translate('teams.management.removeAction'),
                icon: 'pi pi-trash',
                danger: true,
                command: () => this.confirmRemoveMember(member)
            }
        ];
    };

    confirmRemoveMember(member: SiteMember) {
        const siteId = this.site()?.id;
        if (!siteId || !this.canManageTeam()) return;

        this.confirmationService.confirm({
            message: this.transloco.translate('sites.team.confirmRemove', { email: member.email }),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('teams.management.removeAction')),
            accept: () => {
                this.memberErrorKey.set(null);
                this.memberSuccessKey.set(null);
                this.http.delete(`/api/sites/${siteId}/members/${member.user_id}`).subscribe({
                    next: () => {
                        this.memberSuccessKey.set('sites.team.removeMemberSuccess');
                        this.loadMembers(siteId);
                    },
                    error: (err) => {
                        console.error('Failed to remove member', err);
                        this.memberErrorKey.set('sites.team.errors.removeFailed');
                    }
                });
            }
        });
    }

    private closeAddMemberDialog() {
        this.isAddMemberDialogVisible.set(false);
        this.resetMemberForm();
    }

    private resetMemberForm() {
        this.memberForm.email().control().reset('');
        this.memberForm.role().control().reset('viewer');
    }

    getRoleLabel(role: string): string {
        return this.roleOptions().find((r) => r.value === role)?.label || role;
    }

    getRoleBadgeClass(role: string): string {
        switch (role) {
            case 'owner':
                return 'site-settings-role-chip site-settings-role-chip--owner';
            case 'admin':
                return 'site-settings-role-chip site-settings-role-chip--admin';
            case 'editor':
                return 'site-settings-role-chip site-settings-role-chip--editor';
            case 'viewer':
                return 'site-settings-role-chip site-settings-role-chip--viewer';
            default:
                return 'site-settings-role-chip site-settings-role-chip--viewer';
        }
    }
}
