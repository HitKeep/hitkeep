import { inject, linkedSignal, signal, Service } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { defer, finalize, tap } from 'rxjs';
import { TeamService } from '@services/team.service';

export interface OnboardingStep {
    key: 'create_site' | 'connect_agent' | 'verify_tracking' | 'automatic_events' | 'invite_teammate' | 'schedule_report' | 'import_plausible' | 'create_goal';
    complete: boolean;
    current?: number;
    target?: number;
    site_id?: string;
    site_domain?: string;
}

export interface UserOnboarding {
    intent?: string;
    dismissed: boolean;
    complete: boolean;
    steps: OnboardingStep[];
}

@Service()
export class OnboardingService {
    private http = inject(HttpClient);
    private teams = inject(TeamService);
    private pendingLoads = 0;
    private loadRequestID = 0;
    private dismissedLocally = false;

    readonly onboarding = linkedSignal<string, UserOnboarding | null>({
        source: this.teams.activeTeamId,
        computation: () => null
    });
    readonly isLoading = signal(false);
    readonly loadFailed = linkedSignal<string, boolean>({
        source: this.teams.activeTeamId,
        computation: () => false
    });

    load() {
        return defer(() => {
            const requestID = ++this.loadRequestID;
            const teamID = this.teams.activeTeamId();
            const isCurrent = () => requestID === this.loadRequestID && teamID === this.teams.activeTeamId();
            this.loadFailed.set(false);
            this.pendingLoads += 1;
            this.isLoading.set(true);
            return this.http.get<UserOnboarding>('/api/user/onboarding').pipe(
                tap({
                    next: (onboarding) => {
                        if (isCurrent()) this.onboarding.set(this.dismissedLocally ? { ...onboarding, dismissed: true } : onboarding);
                    },
                    error: () => {
                        if (isCurrent() && !this.dismissedLocally && !this.onboarding()) this.loadFailed.set(true);
                    }
                }),
                finalize(() => {
                    this.pendingLoads = Math.max(this.pendingLoads - 1, 0);
                    this.isLoading.set(this.pendingLoads > 0);
                })
            );
        });
    }

    chooseIntent(intent: string) {
        return this.http.put('/api/user/preferences', { onboarding_intent: intent });
    }

    dismiss() {
        return this.http.post<void>('/api/user/onboarding/dismiss', {}).pipe(
            tap(() => {
                this.dismissedLocally = true;
                this.loadRequestID += 1;
                const current = this.onboarding();
                if (current) {
                    this.onboarding.set({ ...current, dismissed: true });
                }
            })
        );
    }
}
