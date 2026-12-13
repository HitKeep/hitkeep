import { ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal, signal, untracked } from '@angular/core';
import { HttpErrorResponse } from '@angular/common/http';
import { FormsModule } from '@angular/forms';
import { toSignal } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { ButtonModule } from '@openng/optimus-ui/button';
import { ConfirmDialogModule } from '@openng/optimus-ui/confirmdialog';
import { MessageModule } from '@openng/optimus-ui/message';
import { SelectModule } from '@openng/optimus-ui/select';
import { TagModule } from '@openng/optimus-ui/tag';
import { TooltipModule } from '@openng/optimus-ui/tooltip';
import { finalize, Observable, Subscription, timeout } from 'rxjs';

import { dialogCancelButton, dialogDangerButton } from '@components/dialog-actions/dialog-actions';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { RelativeDateTime } from '@components/relative-date-time/relative-date-time';
import { SettingsCard } from '@features/settings/components/settings-card';
import { injectSearchConsoleMapping, injectSearchConsoleScope, SearchConsoleScope, syncFailureKey } from '@services/search-console-state';
import { GoogleSearchConsoleProperty, GoogleSearchConsoleService, GoogleSearchConsoleSiteMapping, GoogleSearchConsoleStatus } from '@services/google-search-console.service';

interface GoogleSearchConsoleNotice {
    kind: 'success' | 'warning';
    key: string;
}

@Component({
    selector: 'app-google-search-console-page',
    imports: [FormsModule, InputTextModule, RelativeDateTime, SettingsCard, ButtonModule, ConfirmDialogModule, MessageModule, SelectModule, TagModule, TooltipModule, TranslocoPipe],
    providers: [ConfirmationService],
    templateUrl: './google-search-console.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class GoogleSearchConsolePage {
    private transloco = inject(TranslocoService);
    private confirmation = inject(ConfirmationService);
    private integration = inject(GoogleSearchConsoleService);
    private activeLanguage = toSignal(this.transloco.langChanges$, { initialValue: this.transloco.getActiveLang() });

    private readonly access = injectSearchConsoleScope();
    protected readonly scope = computed(() => {
        const scope = this.access();
        return scope?.manageTeam || scope?.manageSite ? scope : null;
    });
    private readonly refresh = signal(0);
    private mutations = new Subscription();
    protected readonly status = linkedSignal({ source: this.scope, computation: (): GoogleSearchConsoleStatus | null => null });
    protected readonly properties = signal<GoogleSearchConsoleProperty[]>([]);
    protected readonly selectedPropertyURI = signal('');
    protected readonly loading = signal(false);
    protected readonly propertyLoading = signal(false);
    protected readonly actionBusy = signal(false);
    protected readonly propertyActionBusy = signal(false);
    protected readonly syncActionBusy = signal(false);
    protected readonly errorKey = signal<string | null>(null);
    protected readonly propertyErrorKey = signal<string | null>(null);
    protected readonly syncActionErrorKey = signal<string | null>(null);
    protected readonly notice = signal<GoogleSearchConsoleNotice | null>(null);
    protected readonly busy = computed(() => this.actionBusy() || this.propertyActionBusy() || this.syncActionBusy());
    private readonly state = injectSearchConsoleMapping(
        this.scope,
        this.refresh,
        computed(() => !this.busy())
    );
    protected readonly mapping = this.state.mapping;
    protected readonly mappingLoading = this.state.loading;
    protected readonly mappingError = this.state.error;

    protected readonly docsURL = 'https://hitkeep.com/guides/integrations/google-search-console/';
    protected readonly activeSite = computed(() => this.scope()?.site);

    protected readonly statusKey = computed(() => {
        if (this.loading() && !this.status()) {
            return 'integration.googleSearchConsole.status.loading';
        }
        const state = this.status()?.status;
        return state === 'connected' || state === 'credentials_missing' ? 'integration.googleSearchConsole.status.' + state : 'integration.googleSearchConsole.status.disconnected';
    });

    protected readonly stateMessageKey = computed(() => {
        const status = this.status();
        if (status?.status === 'credentials_missing' || (status?.status === 'connected' && !status.configured)) {
            return 'integration.googleSearchConsole.states.missingCredentials';
        }
        if (!status?.status || status.status === 'connected') {
            return null;
        }
        return 'integration.googleSearchConsole.states.disconnected';
    });

    protected readonly mappingMessageKey = computed(() => {
        if (this.mappingLoading()) {
            return 'integration.googleSearchConsole.states.loadingMapping';
        }
        if (this.mapping()?.mapped) {
            return 'integration.googleSearchConsole.states.propertyMapped';
        }
        if (this.showPropertyPicker() && this.scope()?.manageTeam && this.properties().length === 0 && !this.propertyLoading() && !this.propertyErrorKey()) {
            return 'integration.googleSearchConsole.states.noProperties';
        }
        if (this.showPropertyPicker() && this.scope()?.manageTeam && this.compatibleProperties().length === 0 && !this.propertyLoading() && !this.propertyErrorKey()) {
            return 'integration.googleSearchConsole.states.noMatchingProperties';
        }
        return 'integration.googleSearchConsole.states.propertyUnmapped';
    });

    protected readonly canManageMapping = computed(() => !!this.scope()?.manageSite && !!this.mapping()?.can_manage && !this.mappingError() && !this.mappingLoading() && (!this.scope()?.manageTeam || !!this.status()?.connected));
    protected readonly domainProperty = computed(() => (this.mapping()?.property_uri || this.selectedPropertyURI()).toLowerCase().startsWith('sc-domain:'));
    protected readonly showPropertyPicker = computed(() => Boolean(this.canManageMapping() && !this.mapping()?.mapped));
    protected readonly compatibleProperties = computed(() => filterGoogleSearchConsolePropertiesForSite(this.properties(), this.activeSite()?.domain));
    protected readonly propertyOptions = computed(() => this.compatibleProperties().map((property) => ({ label: property.uri, value: property.uri })));
    protected readonly canMapSelectedProperty = computed(() => {
        const selected = this.selectedPropertyURI();
        if (!this.showPropertyPicker() || this.propertyLoading()) return false;
        if (!this.scope()?.manageTeam) return googleSearchConsolePropertyMatchesSite(this.activeSite()?.domain, selected);
        return Boolean(selected && this.compatibleProperties().some((property) => property.uri === selected));
    });

    protected readonly syncStatus = computed(() => this.mapping()?.sync_status ?? null);
    protected readonly syncLastSuccessAt = computed(() => this.syncStatus()?.last_success_at ?? null);
    protected readonly syncLastAttemptAt = computed(() => this.syncStatus()?.last_attempt_at ?? null);
    protected readonly syncNextRetryAt = computed(() => this.syncStatus()?.next_retry_at ?? null);

    protected readonly syncStatusKey = computed(() => {
        const state = this.syncStatus()?.state;
        return 'integration.googleSearchConsole.sync.' + (state && ['pending', 'running', 'succeeded', 'failed', 'needs_attention'].includes(state) ? state : 'idle');
    });

    protected readonly syncInProgress = computed(() => {
        const state = this.syncStatus()?.state;
        return state === 'pending' || state === 'running';
    });

    protected readonly syncButtonKey = computed(() => {
        if (this.syncActionBusy()) {
            return 'integration.googleSearchConsole.actions.syncRequesting';
        }
        if (this.syncStatus()?.state === 'pending') {
            return 'integration.googleSearchConsole.actions.syncQueued';
        }
        if (this.syncStatus()?.state === 'running') {
            return 'integration.googleSearchConsole.actions.syncRunning';
        }
        return 'integration.googleSearchConsole.actions.syncNow';
    });

    protected readonly syncFeedbackKey = computed(() => {
        const state = this.syncStatus()?.state;
        if (state === 'pending') {
            return 'integration.googleSearchConsole.sync.queuedFeedback';
        }
        if (state === 'running') {
            return 'integration.googleSearchConsole.sync.runningFeedback';
        }
        return null;
    });

    protected readonly syncSummaryKey = computed(() => {
        const syncStatus = this.syncStatus();
        if (!syncStatus) {
            return this.mapping()?.mapped ? 'searchConsole.states.waiting' : 'integration.googleSearchConsole.sync.noHistory';
        }
        if (syncStatus.state === 'pending' && syncStatus.manual) {
            return 'integration.googleSearchConsole.sync.manualPending';
        }
        if (syncStatus.imported_start_date && syncStatus.imported_end_date) {
            return 'integration.googleSearchConsole.sync.succeededWithRange';
        }
        return 'integration.googleSearchConsole.sync.noHistory';
    });

    protected readonly syncSummaryParams = computed(() => ({
        start: this.formatDateOnly(this.syncStatus()?.imported_start_date),
        end: this.formatDateOnly(this.syncStatus()?.imported_end_date)
    }));

    protected readonly syncImportedRangeLabel = computed(() => {
        const start = this.formatDateOnly(this.syncStatus()?.imported_start_date);
        const end = this.formatDateOnly(this.syncStatus()?.imported_end_date);
        if (!start && !end) {
            return '—';
        }
        return `${start || '-'} - ${end || '-'}`;
    });

    protected readonly syncErrorKey = computed(() => syncFailureKey(this.syncStatus()));

    protected readonly showReconnectHint = computed(() => {
        const category = this.syncStatus()?.last_error_category;
        return category === 'authorization_revoked' || category === 'token_refresh_failed' || category === 'credentials_invalid';
    });

    constructor() {
        effect((cleanup) => {
            this.scope();
            this.mutations = new Subscription();
            cleanup(() => {
                this.mutations.unsubscribe();
                this.confirmation.close();
            });
            this.notice.set(null);
            this.propertyErrorKey.set(null);
            this.syncActionErrorKey.set(null);
            this.selectedPropertyURI.set('');
        });

        effect((cleanup) => {
            const scope = this.scope();
            this.refresh();
            this.errorKey.set(null);
            this.status.set(null);
            this.loading.set(!!scope?.manageTeam);
            if (!scope?.manageTeam) return;
            const request = untracked(() =>
                this.integration
                    .getStatus(scope.teamId)
                    .pipe(
                        timeout(30000),
                        finalize(() => this.loading.set(false))
                    )
                    .subscribe({
                        next: (status) => {
                            if (scope === this.scope()) this.status.set(status);
                        },
                        error: () => this.errorKey.set('integration.googleSearchConsole.errors.load')
                    })
            );
            cleanup(() => request.unsubscribe());
        });

        effect((cleanup) => {
            const scope = this.scope();
            const list = !!scope?.manageTeam && this.showPropertyPicker() && !!this.status()?.can_manage;
            this.properties.set([]);
            this.propertyLoading.set(list);
            if (!scope || !list) return;
            this.selectedPropertyURI.set('');
            this.propertyErrorKey.set(null);
            const request = untracked(() =>
                this.integration
                    .listProperties(scope.teamId)
                    .pipe(
                        timeout(30000),
                        finalize(() => this.propertyLoading.set(false))
                    )
                    .subscribe({
                        next: (response) => {
                            if (scope !== this.scope()) return;
                            this.properties.set(response.properties);
                            this.selectedPropertyURI.set(this.compatibleProperties()[0]?.uri ?? '');
                        },
                        error: (error: unknown) => this.propertyErrorKey.set(googleSearchConsolePropertyErrorKey(error))
                    })
            );
            cleanup(() => request.unsubscribe());
        });
    }

    protected loadStatus(): void {
        if (this.busy()) return;
        this.propertyErrorKey.set(null);
        this.syncActionErrorKey.set(null);
        this.refresh.update((value) => value + 1);
    }

    protected connect(): void {
        const scope = this.scope();
        if (!scope?.manageTeam || !this.status()?.can_manage || !this.status()?.configured || this.busy()) return;
        this.actionBusy.set(true);
        this.errorKey.set(null);
        this.mutations.add(
            this.integration
                .connect(scope.teamId, '/search-console?tab=connection')
                .pipe(
                    timeout(30000),
                    finalize(() => this.actionBusy.set(false))
                )
                .subscribe({
                    next: (response) => {
                        if (scope === this.scope()) window.location.assign(response.auth_url);
                    },
                    error: () => this.errorKey.set('integration.googleSearchConsole.errors.connect')
                })
        );
    }

    protected confirmDisconnect(): void {
        const scope = this.scope();
        if (!scope?.manageTeam || !this.status()?.can_manage || !this.status()?.connected || this.busy()) return;
        this.confirmation.confirm({
            message: this.transloco.translate('integration.googleSearchConsole.confirm.disconnectMessage'),
            header: this.transloco.translate('integration.googleSearchConsole.actions.confirmDisconnect'),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('integration.googleSearchConsole.confirm.disconnectAccept')),
            accept: () => {
                if (scope !== this.scope() || !this.status()?.can_manage || !this.status()?.connected || this.busy()) return;
                this.actionBusy.set(true);
                this.errorKey.set(null);
                this.mutations.add(
                    this.integration
                        .disconnect(scope.teamId)
                        .pipe(
                            timeout(30000),
                            finalize(() => this.actionBusy.set(false))
                        )
                        .subscribe({
                            next: () => {
                                if (scope !== this.scope()) return;
                                this.notice.set({ kind: 'success', key: 'integration.googleSearchConsole.states.disconnectSuccess' });
                                this.refresh.update((value) => value + 1);
                            },
                            error: () => this.errorKey.set('integration.googleSearchConsole.errors.disconnect')
                        })
                );
            }
        });
    }

    protected selectProperty(propertyURI: string): void {
        this.selectedPropertyURI.set(propertyURI?.trim() ?? '');
    }

    protected mapSelectedProperty(): void {
        const scope = this.scope();
        if (!scope || !this.canMapSelectedProperty() || this.busy()) return;
        this.updateMapping(scope, this.integration.mapSiteProperty(scope.site.id, this.selectedPropertyURI()), 'mapProperty');
    }

    protected confirmRemoveMapping(): void {
        const scope = this.scope();
        const mapping = this.mapping();
        if (!scope || !mapping?.mapped || !this.canManageMapping() || this.busy()) return;
        this.confirmation.confirm({
            message: this.transloco.translate('integration.googleSearchConsole.confirm.removeMappingMessage'),
            header: this.transloco.translate('integration.googleSearchConsole.actions.confirmRemoveMapping'),
            icon: 'pi pi-exclamation-triangle',
            rejectButtonProps: dialogCancelButton(this.transloco.translate('common.actions.cancel')),
            acceptButtonProps: dialogDangerButton(this.transloco.translate('integration.googleSearchConsole.confirm.removeMappingAccept')),
            accept: () => {
                if (scope !== this.scope() || mapping.property_uri !== this.mapping()?.property_uri || mapping.mapped_at !== this.mapping()?.mapped_at || !this.canManageMapping() || this.busy()) return;
                this.updateMapping(scope, this.integration.unmapSiteProperty(scope.site.id), 'unmapProperty');
            }
        });
    }

    protected requestSync(): void {
        const scope = this.scope();
        if (!scope || !this.mapping()?.mapped || !this.canManageMapping() || this.busy() || this.syncInProgress()) return;
        this.updateMapping(scope, this.integration.requestSync(scope.site.id), 'sync');
    }

    private updateMapping(scope: SearchConsoleScope, request: Observable<GoogleSearchConsoleSiteMapping>, action: 'sync' | 'mapProperty' | 'unmapProperty'): void {
        const busy = action === 'sync' ? this.syncActionBusy : this.propertyActionBusy;
        const error = action === 'sync' ? this.syncActionErrorKey : this.propertyErrorKey;
        const previous = this.mapping();
        busy.set(true);
        this.propertyErrorKey.set(null);
        this.syncActionErrorKey.set(null);
        this.notice.set(null);
        // Manual sync runs in the request and can outlast a normal mapping edit.
        this.mutations.add(
            request
                .pipe(
                    timeout(action === 'sync' ? 300000 : 30000),
                    finalize(() => busy.set(false))
                )
                .subscribe({
                    next: (mapping) => {
                        if (scope !== this.scope()) return;
                        if (action === 'sync' && (previous?.property_uri !== mapping.property_uri || previous?.mapped_at !== mapping.mapped_at)) {
                            this.refresh.update((value) => value + 1);
                            return;
                        }
                        this.state.receive(scope, mapping);
                        if (this.mappingError()) return;
                        this.selectedPropertyURI.set('');
                        if (action === 'sync' && !this.syncErrorKey()) {
                            this.notice.set({ kind: 'success', key: 'integration.googleSearchConsole.states.syncRequested' });
                        }
                    },
                    error: (reason: unknown) => {
                        if (scope !== this.scope()) return;
                        if (reason instanceof HttpErrorResponse && reason.status === 403) {
                            this.state.reject();
                            this.errorKey.set('searchConsole.states.denied');
                            return;
                        }
                        if (reason instanceof HttpErrorResponse && reason.status === 412) {
                            this.refresh.update((value) => value + 1);
                            // A replacement can already exist. Let the refreshed mapping
                            // decide whether to show the missing-property guidance.
                            if (reason.error?.code !== 'not_mapped') error.set('searchConsole.states.teamSetup');
                            return;
                        }
                        error.set('integration.googleSearchConsole.errors.' + action);
                    }
                })
        );
    }

    private formatDateOnly(value: string | null | undefined): string {
        const raw = value?.trim();
        if (!raw) {
            return '';
        }
        this.activeLanguage();
        const date = new Date(`${raw}T00:00:00Z`);
        if (Number.isNaN(date.getTime())) {
            return '';
        }
        return new Intl.DateTimeFormat(this.transloco.getActiveLang(), { dateStyle: 'medium', timeZone: 'UTC' }).format(date);
    }
}

function googleSearchConsolePropertyErrorKey(error: unknown): string {
    if (error instanceof HttpErrorResponse && error.error && typeof error.error === 'object' && 'code' in error.error) {
        const code = String(error.error.code || '').trim();
        if (code === 'api_disabled') {
            return 'integration.googleSearchConsole.errors.apiDisabled';
        }
        if (code === 'authorization_revoked' || code === 'token_refresh_failed') {
            return 'integration.googleSearchConsole.errors.reconnect';
        }
        if (code === 'property_access_lost') {
            return 'integration.googleSearchConsole.errors.propertyAccess';
        }
    }
    return 'integration.googleSearchConsole.errors.properties';
}

function filterGoogleSearchConsolePropertiesForSite(properties: GoogleSearchConsoleProperty[], siteDomain: string | null | undefined): GoogleSearchConsoleProperty[] {
    return properties
        .filter((property) => googleSearchConsolePropertyMatchesSite(siteDomain, property.uri))
        .sort((left, right) => {
            const leftDomain = left.uri.trim().toLowerCase().startsWith('sc-domain:');
            const rightDomain = right.uri.trim().toLowerCase().startsWith('sc-domain:');
            if (leftDomain !== rightDomain) {
                return leftDomain ? -1 : 1;
            }
            return left.uri.localeCompare(right.uri);
        });
}

function googleSearchConsolePropertyMatchesSite(siteDomain: string | null | undefined, propertyURI: string): boolean {
    const siteHost = googleSearchConsoleNormalizeHost(siteDomain ?? '');
    if (!siteHost) {
        return false;
    }
    const property = propertyURI.trim().toLowerCase();
    if (property.startsWith('sc-domain:')) {
        const propertyDomain = googleSearchConsoleNormalizeHost(property.slice('sc-domain:'.length));
        return Boolean(propertyDomain && (siteHost === propertyDomain || siteHost.endsWith(`.${propertyDomain}`)));
    }
    if (!/^https?:\/\//.test(property)) return false;
    let propertyHost: string;
    try {
        propertyHost = googleSearchConsoleNormalizeHost(new URL(property).hostname);
    } catch {
        return false;
    }
    return Boolean(propertyHost && googleSearchConsoleHostWithoutWWW(siteHost) === googleSearchConsoleHostWithoutWWW(propertyHost));
}

function googleSearchConsoleNormalizeHost(value: string): string {
    const trimmed = value.trim().toLowerCase();
    if (!trimmed) {
        return '';
    }
    if (trimmed.includes('://')) {
        try {
            return new URL(trimmed).hostname.toLowerCase().replace(/\.$/, '');
        } catch {
            return '';
        }
    }
    return trimmed.replace(/\.$/, '');
}

function googleSearchConsoleHostWithoutWWW(host: string): string {
    return host.startsWith('www.') ? host.slice(4) : host;
}
