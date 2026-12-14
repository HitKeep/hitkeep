import { ReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportFileFormat } from '@core/export/report-file';
import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, ElementRef, Injector, Signal, afterNextRender, computed, effect, inject, linkedSignal, signal, untracked, viewChild } from '@angular/core';
import { FormField, form, required, validate } from '@angular/forms/signals';
import { Router } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoDatePipe, TranslocoDecimalPipe } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';
import { Observable, Subscription, first } from 'rxjs';

import { PageFrame } from '@components/page-frame/page-frame';
import { SITE_CAPABILITIES, TEAM_CAPABILITIES } from '@core/access/capabilities';
import { injectActiveLang } from '@core/i18n/active-lang';
import { getBaseLanguage } from '@core/i18n/locale-utils';
import { DASHBOARD_LANGUAGE_CODES } from '@core/i18n/supported-locales';
import { SettingsCard } from '@features/settings/components/settings-card';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { AccessService } from '@services/access.service';
import { AuthService } from '@services/auth.service';
import { DashboardBootstrap, DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { DataForSEOCitations, DataForSEOMarket, DataForSEOSelection, DataForSEOService, DataForSEOStatus } from '@services/dataforseo.service';
import { EmbedService } from '@services/embed.service';
import { SessionEndNavigationService } from '@services/session-end-navigation.service';
import { UserProfileService } from '@services/user-profile.service';
import { DataForSEOMarkets } from './dataforseo-markets';

type Operation = 'load' | 'test' | 'save' | 'disconnect' | 'markets' | 'citations';
type Mode = 'summary' | 'edit' | 'confirm';

@Component({
    selector: 'app-dataforseo-page',
    imports: [ReportExport, PageFrame, SettingsCard, TranslocoPipe, TranslocoDatePipe, TranslocoDecimalPipe, FormField, ButtonModule, InputTextModule, MessageModule, TagModule, DataForSEOMarkets],
    templateUrl: './dataforseo.html',
    host: {
        class: 'block min-w-0',
        '(window:pagehide)': 'suspend()',
        '(window:pageshow)': 'resume()'
    },
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class DataForSEOPage {
    private readonly layout = inject(MainLayoutContextService);
    private readonly teams = this.layout.teamService;
    private readonly access = inject(AccessService);
    private readonly auth = inject(AuthService);
    private readonly embed = inject(EmbedService);
    private readonly bootstrap = inject(DashboardBootstrapService);
    private readonly language = injectActiveLang();
    private readonly profile = inject(UserProfileService);
    private readonly sessionEnd = inject(SessionEndNavigationService);
    private readonly api = inject(DataForSEOService);
    private readonly router = inject(Router);
    private readonly injector = inject(Injector);
    private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
    private readonly suspended = signal(false);
    private readonly editor = viewChild<ElementRef<HTMLFormElement>>('editor');
    private readonly login = viewChild<ElementRef<HTMLInputElement>>('login');
    private readonly editButton = viewChild<ElementRef<HTMLButtonElement>>('editButton');
    private readonly disconnectButton = viewChild<ElementRef<HTMLButtonElement>>('disconnectButton');
    private readonly cancelButton = viewChild<ElementRef<HTMLButtonElement>>('cancelButton');
    private readonly reviewButton = viewChild<ElementRef<HTMLButtonElement>>('reviewButton');
    private readonly guidance = viewChild<unknown, ElementRef<HTMLElement>>('guidance', { read: ElementRef });
    private request?: Subscription;

    protected readonly docsURL = computed(() => {
        const language = getBaseLanguage(this.language());
        const prefix = DASHBOARD_LANGUAGE_CODES.find((code) => code === language && code !== 'en');
        return `https://hitkeep.com${prefix ? '/' + prefix : ''}/guides/integrations/dataforseo/`;
    });

    // Use a fresh identity on every team or permission change. Reading the underlying
    // signals also catches A → B → A before Angular runs the effect again.
    private readonly context = computed(() => {
        if (this.suspended() || this.auth.status() !== 'authenticated' || this.auth.signingOut() || this.auth.sessionExpired()) return null;
        if (this.embed.isEmbedMode() || this.layout.shareService.isShareMode() || this.layout.isTeamSwitchPending() || this.teams.isSwitching()) return null;
        return { id: this.teams.activeTeamId(), team: this.teams.activeTeam(), permissions: this.access.context(), userId: this.profile.profile()?.id };
    });
    protected readonly refreshing = linkedSignal({ source: this.context, computation: () => false });
    protected readonly needsAccess = computed(() => {
        const context = this.context();
        return !!context && (!context.id || context.permissions?.active_team_id !== context.id);
    });
    protected readonly scope = computed(() => {
        const team = this.context()?.team;
        if (!team || !this.access.canAdministerActiveTeam(TEAM_CAPABILITIES.manageIntegrations)) return null;
        return { id: team.id, name: team.name };
    });
    private loadedScope: { id: string; name: string } | null = null;

    private readonly status = signal<DataForSEOStatus | null>(null);
    protected readonly markets = signal<DataForSEOMarket[] | null>(null);
    protected readonly citationSite = computed(() => {
        if (!this.markets() || this.layout.isContextPending()) return null;
        const status = this.currentStatus();
        const site = this.layout.siteService.activeSite();
        if (!status?.connected || !status.available) return null;
        if (!site?.domain || !this.access.canSite(site.id, SITE_CAPABILITIES.manageTeam) || typeof crypto.randomUUID !== 'function') return null;
        return { id: site.id, domain: site.domain };
    });
    protected readonly selection = linkedSignal({ source: this.citationSite, computation: (): DataForSEOSelection | null => null });
    protected readonly citations = linkedSignal({ source: this.selection, computation: (): 'review' | DataForSEOCitations | null => null });
    protected readonly citationFailed = linkedSignal({ source: () => [this.context(), this.layout.siteService.activeSite(), this.markets()], computation: () => false });
    protected exportCitations(format: ReportFileFormat): void {
        const site = this.citationSite();
        const choice = this.selection();
        const result = this.citations();
        if (!site || !choice || !result || result === 'review' || this.pending()) return;
        downloadReport('dataforseo-citations', format, [
            ['domain', 'market', 'language', 'platform', 'mentions', 'ai_search_volume', 'cost_usd'],
            [site.domain, choice.market.location_name, choice.market.language_code, choice.platform, result.mentions, result.ai_search_volume, result.cost_usd]
        ]);
    }

    protected readonly marketLanguage = computed(() => {
        const code = this.selection()?.market.language_code;
        return code && new Intl.DisplayNames(this.language(), { type: 'language' }).of(code);
    });
    protected readonly usd = computed(() => new Intl.NumberFormat(this.language(), { style: 'currency', currency: 'USD', currencyDisplay: 'code', minimumFractionDigits: 3, maximumFractionDigits: 8 }));
    protected readonly pending = signal<Operation | null>(null);
    protected readonly mode = signal<Mode>('summary');
    private readonly error = signal('');
    protected readonly encryptionGuidance = computed(() => {
        const hosted = this.bootstrap.cloudHosted();
        const status = this.status();
        if (status?.connected && !status.available) return hosted ? 'integration.dataforseo.cloudUnreadable' : 'integration.dataforseo.unreadable';
        return hosted ? 'integration.dataforseo.errors.cloudEncryption' : 'integration.dataforseo.errors.encryption';
    });
    protected readonly errorKey = computed(() => (this.error() === 'encryption_unavailable' ? this.encryptionGuidance() : this.error()));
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
        // Site changes invalidate paid work without interrupting team settings or the free catalog.
        effect((onCleanup) => {
            if (!this.citationSite()) return;
            onCleanup(() => {
                if (untracked(this.pending) === 'citations') {
                    this.stopRequest();
                    this.citationFailed.set(true);
                }
            });
        });
        // The template can detach the editor before the scope cleanup reads its view query.
        effect((onCleanup) => {
            const form = this.editor()?.nativeElement;
            if (form) onCleanup(() => form.reset());
        });
        effect((onCleanup) => {
            const context = this.context();
            if (!context) return;
            if (this.refreshing()) {
                const read = untracked(() =>
                    this.bootstrap
                        .fetch({ cache: 'no-store', transferCache: false })
                        .pipe(first())
                        .subscribe({
                            next: (result) => {
                                if (context !== this.context()) return;
                                this.refreshing.set(false);
                                this.restoreTeam(result, context.userId);
                            },
                            error: () => {
                                if (context === this.context()) this.refreshing.set(false);
                            }
                        })
                );
                onCleanup(() => read.unsubscribe());
                return;
            }
            const scope = this.scope();
            if (!scope) {
                // The layout normally returns to Overview when switching teams.
                // Also cover an in-place permission revocation on this route.
                if (!this.needsAccess()) {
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

    protected retry(): void {
        if (!this.context() || this.refreshing() || this.pending() || this.currentStatus()) return;
        if (!this.needsAccess() && (!this.scope() || !this.error())) return;
        this.layout.perms.permissions.set(null);
        this.refreshing.set(true);
    }

    private restoreTeam(result: DashboardBootstrap, userId: string | undefined): void {
        if (!result?.profile?.id || !userId) return;
        if (result.profile.id !== userId) {
            this.auth.markUnauthenticated();
            this.sessionEnd.restartAfterAccountChange();
            return;
        }
        const id = result.teams?.active_team_id;
        if (!id || id !== result.permissions?.active_team_id || !Array.isArray(result.teams.teams) || !result.teams.teams.some((team) => team?.id === id) || !Array.isArray(result.sites)) return;
        this.teams.applyTeams(result.teams);
        this.layout.siteService.applySites(result.sites);
        this.layout.perms.applyPermissions(result.permissions);
    }

    private reload(failure?: 'encryption_unavailable'): void {
        const scope = this.scope();
        if (!scope || scope !== this.loadedScope || this.pending()) return;
        this.reset();
        this.run('load', this.api.getStatus(scope.id), (status) => {
            this.status.set(status);
            this.mode.set(status.available && !status.connected ? 'edit' : 'summary');
            // A recovered status should not silently hide the failed action.
            if (failure && status.available) this.error.set(failure);
        });
    }

    protected loadMarkets(): void {
        const status = this.currentStatus();
        if (!status?.connected || !status.available || this.mode() !== 'summary' || this.pending() || this.markets()) return;
        this.run('markets', this.api.loadMarkets(status), (markets) => this.markets.set(markets));
    }

    protected closeMarkets(): void {
        if (this.pending() === 'citations') return;
        if (this.pending() === 'markets') this.stopRequest();
        this.markets.set(null);
    }

    protected reviewCitations(review: boolean): void {
        if (this.pending() || !this.selection()) return;
        this.citations.set(review ? 'review' : null);
        this.focusAfterRender(review ? this.cancelButton : this.reviewButton);
    }

    protected confirmCitations(): void {
        const status = this.currentStatus();
        const site = this.citationSite();
        const selection = this.selection();
        if (this.pending() || this.citations() !== 'review' || !status || !site || !selection) return;
        if (!this.markets()?.includes(selection.market) || !selection.market.platforms.includes(selection.platform)) return;
        this.citations.set(null);
        this.citationFailed.set(false);
        this.run('citations', this.api.checkCitations(status, site, selection), (result) => {
            if (this.selection() !== selection) {
                this.citationFailed.set(true);
                return;
            }
            this.citations.set(result);
            this.focusAfterRender(this.reviewButton);
        });
    }

    protected changeMode(mode: Mode): void {
        const status = this.currentStatus();
        if (!status || (mode === 'edit' && !status.available) || (mode === 'confirm' && !status.connected)) return;
        this.closeMarkets();
        if (this.pending()) return;
        const previous = this.mode();
        this.clearDraft();
        this.mode.set(mode);
        if (mode === 'edit') this.focusAfterRender(this.login);
        else if (mode === 'confirm') this.focusAfterRender(this.cancelButton);
        else this.focusAfterRender(previous === 'confirm' ? this.disconnectButton : this.editButton);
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
        this.markets.set(null);
        this.clearDraft();
        this.mode.set('summary');
        this.status.set(status);
        if (status.available || !status.connected) this.success.set(message);
        this.focusAfterRender(status.available ? this.editButton : this.guidance);
    }

    private focusAfterRender(target: Signal<ElementRef<HTMLElement> | undefined>): void {
        const scope = this.scope();
        afterNextRender(
            {
                write: () => {
                    if (this.scope() !== scope || !this.currentStatus()) return;
                    const host = this.host.nativeElement;
                    const { activeElement, body } = host.ownerDocument;
                    // A slow save must not pull focus back from the navigation.
                    if (activeElement && activeElement !== body && !host.contains(activeElement)) return;
                    target()?.nativeElement.focus();
                }
            },
            { injector: this.injector }
        );
    }

    private run<T>(operation: Operation, request: Observable<T>, accept: (result: T) => void): void {
        const scope = operation === 'citations' ? this.citationSite : this.scope;
        const current = scope();
        const subscription = new Subscription();
        this.request = subscription;
        this.success.set('');
        this.error.set('');
        this.pending.set(operation);
        // first() also settles a stream completed without a body by the auth interceptor.
        subscription.add(
            request.pipe(first()).subscribe({
                next: (result) => {
                    if (scope() !== current) return;
                    this.pending.set(null);
                    accept(result);
                },
                error: (error: unknown) => {
                    if (scope() !== current) return;
                    this.pending.set(null);
                    this.failed(operation, error);
                }
            })
        );
    }

    private failed(operation: Operation, failure: unknown): void {
        const status = failure instanceof HttpErrorResponse ? failure.status : 0;
        const code = failure instanceof HttpErrorResponse ? failure.error?.code : undefined;
        if (operation === 'citations') {
            if (status === 401 || status === 403) {
                this.reset();
                this.layout.perms.permissions.set(null);
            } else if (code === 'stale_revision' || code === 'encryption_unavailable') {
                this.reload();
                this.error.set(code === 'stale_revision' ? 'integration.dataforseo.errors.stale' : code);
            } else if (status === 400 && code === 'invalid_request') {
                // HitKeep rejected the domain or market before reserving a paid task.
                this.closeMarkets();
                this.error.set('integration.dataforseo.citations.invalid');
                return;
            } else {
                this.focusAfterRender(this.reviewButton);
            }
            this.citationFailed.set(true);
        } else if (status === 401 || status === 403) {
            this.reset();
            this.layout.perms.permissions.set(null);
        } else if (status === 429) {
            this.error.set('integration.dataforseo.errors.rateLimited');
        } else if ((status === 409 || code === 'stale_revision') && operation !== 'load') {
            this.reload();
            this.error.set('integration.dataforseo.errors.stale');
        } else if (code === 'encryption_unavailable') {
            if (operation === 'load') this.error.set('encryption_unavailable');
            else this.reload('encryption_unavailable');
        } else if (code === 'credentials_rejected') {
            this.error.set('integration.dataforseo.errors.rejected');
        } else if (code === 'invalid_request' && operation !== 'markets') {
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
        this.markets.set(null);
        this.clearDraft();
        this.mode.set('summary');
        this.status.set(null);
    }
}

function validField(value: string, maxBytes: number): boolean {
    return value.length > 0 && value.trim() === value && !/\p{Cc}/u.test(value) && new TextEncoder().encode(value).length <= maxBytes;
}
