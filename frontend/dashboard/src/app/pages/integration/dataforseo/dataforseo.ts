import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, ElementRef, computed, effect, inject, signal, untracked, viewChild } from '@angular/core';
import { FormField, form, required, validate } from '@angular/forms/signals';
import { Router } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoDatePipe } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';
import { Observable, Subscription, first } from 'rxjs';

import { PageFrame } from '@components/page-frame/page-frame';
import { TEAM_CAPABILITIES } from '@core/access/capabilities';
import { SettingsCard } from '@features/settings/components/settings-card';
import { AccessService } from '@services/access.service';
import { AuthService } from '@services/auth.service';
import { DataForSEOService, DataForSEOStatus } from '@services/dataforseo.service';
import { TeamService } from '@services/team.service';

type Operation = 'load' | 'test' | 'save' | 'disconnect';
type Mode = 'summary' | 'edit' | 'confirm';

@Component({
    selector: 'app-dataforseo-page',
    imports: [PageFrame, SettingsCard, TranslocoPipe, TranslocoDatePipe, FormField, ButtonModule, InputTextModule, MessageModule, TagModule],
    templateUrl: './dataforseo.html',
    host: {
        class: 'block min-w-0',
        '(window:pagehide)': 'suspend()',
        '(window:pageshow)': 'resume()'
    },
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class DataForSEOPage {
    private readonly teams = inject(TeamService);
    private readonly access = inject(AccessService);
    private readonly auth = inject(AuthService);
    private readonly api = inject(DataForSEOService);
    private readonly router = inject(Router);
    private readonly suspended = signal(false);
    private readonly editor = viewChild<ElementRef<HTMLFormElement>>('editor');
    private request?: Subscription;

    // Use a fresh identity on every team or permission change. Reading the underlying
    // signals also catches A → B → A before Angular runs the effect again.
    protected readonly scope = computed(() => {
        if (this.suspended() || this.auth.status() !== 'authenticated' || this.auth.signingOut() || this.auth.sessionExpired()) return null;
        if (!this.access.canAdministerActiveTeam(TEAM_CAPABILITIES.manageIntegrations)) return null;
        const team = this.teams.activeTeam();
        return team && { id: team.id, name: team.name };
    });
    private loadedScope: { id: string; name: string } | null = null;

    private readonly status = signal<DataForSEOStatus | null>(null);
    protected readonly pending = signal<Operation | null>(null);
    protected readonly mode = signal<Mode>('summary');
    protected readonly error = signal('');
    protected readonly success = signal('');
    protected readonly attempted = signal(false);
    private readonly draft = signal({ login: '', password: '' });
    protected readonly fields = form(this.draft, (schema) => {
        required(schema.login);
        required(schema.password);
        validate(schema.login, ({ value }) => (validField(value(), 256) && !value().includes(':') ? undefined : { kind: 'invalidLogin' }));
        validate(schema.password, ({ value }) => (validField(value(), 512) ? undefined : { kind: 'invalidPassword' }));
    });

    constructor() {
        effect((onCleanup) => {
            const scope = this.scope();
            if (!scope) {
                // The layout normally returns to Overview when switching teams.
                // Also cover an in-place permission revocation on this route.
                if (!this.suspended() && this.auth.isAuthenticated() && !this.auth.signingOut() && !this.auth.sessionExpired() && !this.teams.isSwitching() && this.access.context()?.active_team_id === this.teams.activeTeamId()) {
                    void this.router.navigateByUrl('/dashboard', { replaceUrl: true });
                }
                return;
            }
            this.loadedScope = scope;
            untracked(() => this.reload());
            onCleanup(() => {
                this.loadedScope = null;
                untracked(() => this.reset());
            });
        });
    }

    protected suspend(): void {
        this.suspended.set(true);
        this.reset();
    }

    protected resume(): void {
        this.suspended.set(false);
    }

    protected reload(): void {
        const scope = this.scope();
        if (!scope || scope !== this.loadedScope || this.pending()) return;
        this.reset();
        this.run('load', this.api.getStatus(scope.id), (status) => {
            this.status.set(status);
            this.mode.set(status.available && !status.connected ? 'edit' : 'summary');
        });
    }

    protected changeMode(mode: Mode): void {
        const status = this.currentStatus();
        if (!status || this.pending() || (mode === 'edit' && !status.available) || (mode === 'confirm' && !status.connected)) return;
        this.clearDraft();
        this.mode.set(mode);
    }

    protected edited(): void {
        if (this.pending() === 'test') this.stopRequest();
        this.success.set('');
        this.error.set('');
    }

    protected cancel(): void {
        if (this.pending() === 'test') this.stopRequest();
        this.changeMode('summary');
    }

    protected submit(operation: 'test' | 'save'): void {
        const status = this.currentStatus();
        if (!status?.available || this.pending() || this.mode() !== 'edit') return;
        this.attempted.set(true);
        if (!this.fields().valid()) {
            const field = this.fields.login().invalid() ? '#dataforseo-login' : '#dataforseo-password';
            this.editor()?.nativeElement.querySelector<HTMLInputElement>(field)?.focus();
            return;
        }
        if (operation === 'test') {
            this.run('test', this.api.test(status, this.draft()), () => this.success.set('integration.dataforseo.tested'));
        } else {
            this.run('save', this.api.save(status, this.draft()), (result) => this.applyStatus(result, 'integration.dataforseo.saved'));
        }
    }

    protected disconnect(): void {
        const status = this.currentStatus();
        if (!status?.connected || this.pending() || this.mode() !== 'confirm') return;
        this.run('disconnect', this.api.disconnect(status), (result) => this.applyStatus(result, 'integration.dataforseo.removed'));
    }

    protected currentStatus(): DataForSEOStatus | null {
        return this.loadedScope === this.scope() ? this.status() : null;
    }

    private applyStatus(status: DataForSEOStatus, message: string): void {
        this.clearDraft();
        this.mode.set('summary');
        this.status.set(status);
        if (status.available || !status.connected) this.success.set(message);
    }

    private run<T>(operation: Operation, request: Observable<T>, accept: (result: T) => void): void {
        const scope = this.scope();
        const subscription = new Subscription();
        this.request = subscription;
        this.success.set('');
        this.error.set('');
        this.pending.set(operation);
        // first() also settles a stream completed without a body by the auth interceptor.
        subscription.add(
            request.pipe(first()).subscribe({
                next: (result) => {
                    if (this.scope() !== scope) return;
                    this.pending.set(null);
                    accept(result);
                },
                error: (error: unknown) => {
                    if (this.scope() !== scope) return;
                    this.pending.set(null);
                    this.failed(operation, error);
                }
            })
        );
    }

    private failed(operation: Operation, failure: unknown): void {
        const status = failure instanceof HttpErrorResponse ? failure.status : 0;
        const code = failure instanceof HttpErrorResponse ? failure.error?.code : undefined;
        if (status === 401 || status === 403) {
            this.reset();
            this.error.set('integration.dataforseo.errors.access');
        } else if (status === 429) {
            this.error.set('integration.dataforseo.errors.rateLimited');
        } else if ((status === 409 || code === 'stale_revision') && operation !== 'load') {
            this.reload();
            this.error.set('integration.dataforseo.errors.stale');
        } else if (code === 'encryption_unavailable') {
            if (operation !== 'load') {
                this.reload();
            } else {
                this.error.set('integration.dataforseo.errors.encryption');
            }
        } else if (code === 'credentials_rejected') {
            this.error.set('integration.dataforseo.errors.rejected');
        } else if (code === 'invalid_request') {
            this.error.set('integration.dataforseo.errors.invalid');
        } else if (code === 'provider_unavailable') {
            this.error.set('integration.dataforseo.errors.provider');
        } else {
            this.error.set('integration.dataforseo.errors.unavailable');
        }
    }

    private clearDraft(): void {
        // Also clear the DOM synchronously before detaching or entering the back/forward cache.
        this.editor()?.nativeElement.reset();
        this.draft.set({ login: '', password: '' });
        this.fields().reset();
        this.attempted.set(false);
        this.success.set('');
        this.error.set('');
    }

    private stopRequest(): void {
        this.request?.unsubscribe();
        this.request = undefined;
        this.pending.set(null);
    }

    private reset(): void {
        this.stopRequest();
        this.clearDraft();
        this.mode.set('summary');
        this.status.set(null);
    }
}

function validField(value: string, maxBytes: number): boolean {
    return value.length > 0 && value.trim() === value && !/\p{Cc}/u.test(value) && new TextEncoder().encode(value).length <= maxBytes;
}
