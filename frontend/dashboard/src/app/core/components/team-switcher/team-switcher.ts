import { ChangeDetectionStrategy, Component, computed, effect, inject, input, output, signal } from '@angular/core';
import { FormControl, ReactiveFormsModule } from '@angular/forms';
import { compatForm } from '@angular/forms/signals/compat';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { SelectModule } from '@openng/optimus-ui/select';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { Team } from '@models/analytics.types';
import { teamLogoUrl } from '@core/utils/team-avatar';

@Component({
    selector: 'app-team-switcher',
    imports: [ReactiveFormsModule, SelectModule, SkeletonModule, TranslocoPipe],
    templateUrl: './team-switcher.html',
    styleUrl: './team-switcher.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class TeamSwitcher {
    private readonly transloco = inject(TranslocoService);
    private readonly teamFormModel = signal({
        selectedTeam: new FormControl<Team | null>(null)
    });

    teams = input.required<Team[]>();
    currentTeamId = input<string>('');
    loading = input<boolean>(false);
    switching = input<boolean>(false);
    showBrand = input<boolean>(true);
    showAdd = input<boolean>(false);
    compact = input<boolean>(false);
    beforeSwitch = input<((nextTeam: Team) => boolean | Promise<boolean>) | undefined>(undefined);

    teamSelected = output<Team>();
    addClicked = output<void>();

    protected readonly teamForm = compatForm(this.teamFormModel);
    protected readonly isCheckingSwitch = signal(false);
    protected readonly activeTeam = computed(() => this.teams().find((team) => team.id === this.currentTeamId()) ?? this.teams()[0] ?? null);
    protected readonly activeTeamId = computed(() => this.activeTeam()?.id ?? '');
    protected readonly activeTeamName = computed(() => this.activeTeam()?.name ?? this.transloco.translate('teams.switcher.placeholder'));
    protected readonly interactionDisabled = computed(() => this.switching() || this.isCheckingSwitch());

    constructor() {
        effect(() => {
            this.switching();
            this.teamForm.selectedTeam().control().setValue(this.activeTeam(), { emitEvent: false });
        });

        effect(() => {
            const control = this.teamForm.selectedTeam().control();
            if (this.interactionDisabled()) {
                control.disable({ emitEvent: false });
                return;
            }
            control.enable({ emitEvent: false });
        });
    }

    protected async onTeamChange(team: Team | null) {
        if (!team || this.interactionDisabled() || team.id === this.activeTeamId()) {
            return;
        }

        this.isCheckingSwitch.set(true);
        try {
            const proceed = await this.canSwitchTeam(team);
            if (!proceed) {
                this.teamForm.selectedTeam().control().setValue(this.activeTeam(), { emitEvent: false });
                return;
            }

            this.teamSelected.emit(team);
        } finally {
            this.isCheckingSwitch.set(false);
        }
    }

    protected onCreateTeam() {
        if (!this.showAdd() || this.interactionDisabled()) {
            return;
        }
        this.addClicked.emit();
    }

    protected teamLogoUrl(team: Team | null): string {
        return teamLogoUrl(team);
    }

    protected roleLabel(role: string): string {
        return this.transloco.translate(`teams.roles.${role}`);
    }

    private async canSwitchTeam(nextTeam: Team): Promise<boolean> {
        const checker = this.beforeSwitch();
        if (!checker) {
            return true;
        }
        const allowed = checker(nextTeam);
        return typeof (allowed as Promise<boolean>)?.then === 'function' ? await allowed : Boolean(allowed);
    }
}
