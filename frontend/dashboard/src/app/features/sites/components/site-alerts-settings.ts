import { HttpClient } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, linkedSignal, signal } from '@angular/core';
import { rxResource, takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { TagModule } from '@openng/optimus-ui/tag';
import { ToggleSwitchModule } from '@openng/optimus-ui/toggleswitch';
import { finalize } from 'rxjs';
import { SettingsCard } from '@features/settings/components/settings-card';
import { SiteService } from '@features/sites/services/site.service';

const fields = ['enabled', 'spike_enabled', 'drop_enabled', 'outage_enabled', 'notify_email', 'notify_webhook'] as const;
type Rule = Record<(typeof fields)[number], boolean>;
interface Settings {
    allowed: boolean;
    rule: Rule;
}

@Component({
    selector: 'app-site-alerts-settings',
    imports: [ButtonModule, FormsModule, MessageModule, RouterLink, SettingsCard, SkeletonModule, TagModule, ToggleSwitchModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: `
        <app-settings-card [title]="'sites.settings.tabs.alerts' | transloco" icon="pi pi-bell">
            @if (settings.hasValue() && !settings.value().allowed) {
                <div settings-card-header>
                    <p-tag severity="secondary" value="Pro" />
                </div>
            }

            <div settings-card-body class="grid gap-4">
                @if (settings.isLoading() && !settings.hasValue()) {
                    <div class="grid gap-3" role="status" [attr.aria-label]="'common.loading' | transloco">
                        <p-skeleton height="2.25rem" />
                        <p-skeleton height="2.25rem" />
                        <p-skeleton height="2.25rem" />
                    </div>
                } @else if (settings.hasValue()) {
                    @let data = settings.value();
                    @if (data.allowed) {
                        <div class="site-settings-toggle-list">
                            @for (field of fields; track field) {
                                <div class="site-settings-toggle-row" [class.opacity-65]="field !== 'enabled' && !data.rule.enabled">
                                    <div class="site-settings-toggle-row__text">
                                        <label [id]="'alert-' + field + '-label'" [for]="'alert-' + field + '-switch'" class="site-settings-toggle-row__title">
                                            {{ 'dashboard.alerts.' + field | transloco }}
                                        </label>
                                    </div>
                                    <p-toggleswitch
                                        [inputId]="'alert-' + field + '-switch'"
                                        [ariaLabelledBy]="'alert-' + field + '-label'"
                                        styleClass="shrink-0"
                                        [ngModel]="data.rule[field]"
                                        [ngModelOptions]="{ standalone: true }"
                                        [disabled]="saving() || settings.isLoading()"
                                        (ngModelChange)="toggle(field, data.rule)"
                                    />
                                </div>
                            }
                        </div>
                    } @else {
                        <a pButton routerLink="/admin/team/overview" severity="secondary" size="small" class="justify-self-start">
                            <span pButtonLabel>{{ 'cloud.dpa.upgrade' | transloco }}</span>
                            <i class="pi pi-arrow-right" aria-hidden="true"></i>
                        </a>
                    }
                }
                @if (settings.error() && !settings.isLoading()) {
                    <p-message severity="error" styleClass="w-full">{{ 'applicationError.client.title' | transloco }}</p-message>
                    <p-button [label]="'common.actions.retry' | transloco" severity="secondary" icon="pi pi-refresh" size="small" [outlined]="true" (onClick)="settings.reload()" />
                } @else if (failed()) {
                    <p-message severity="error" styleClass="w-full">{{ 'dashboard.onboarding.intents.failed' | transloco }}</p-message>
                }
            </div>
        </app-settings-card>
    `
})
export class SiteAlertsSettings {
    protected readonly fields = fields;
    private readonly site = inject(SiteService).activeSite;
    private readonly siteId = computed(() => this.site()?.id);
    private readonly http = inject(HttpClient);
    private readonly destroyRef = inject(DestroyRef);
    private readonly pendingSites = signal<string[]>([]);
    protected readonly saving = computed(() => this.pendingSites().includes(this.siteId() ?? ''));
    private readonly unconfirmed = linkedSignal({ source: this.siteId, computation: (): { field: keyof Rule; value: boolean } | null => null });
    protected readonly settings = rxResource({ params: this.siteId, stream: ({ params }) => this.http.get<Settings>(`/api/sites/${params}/traffic-alerts`) });

    protected readonly failed = computed(() => {
        const change = this.unconfirmed();
        if (!change || this.settings.isLoading() || !this.settings.hasValue()) return false;
        const { allowed, rule } = this.settings.value();
        return !allowed || rule[change.field] !== change.value;
    });

    protected toggle(field: keyof Rule, rule: Rule): void {
        const id = this.siteId();
        if (!id || this.saving() || this.settings.isLoading()) return;
        this.unconfirmed.set(null);
        this.pendingSites.update((sites) => [...sites, id]);
        const url = `/api/sites/${id}/traffic-alerts`;
        const value = !rule[field];
        this.settings.update((current) => (current ? { ...current, rule: { ...rule, [field]: value } } : current));
        this.http
            .patch<Settings>(url, { [field]: value })
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.pendingSites.update((sites) => sites.filter((siteId) => siteId !== id)))
            )
            .subscribe({
                next: (data) => {
                    if (id === this.siteId()) this.settings.set(data);
                },
                error: () => {
                    if (id !== this.siteId()) return;
                    this.unconfirmed.set({ field, value });
                    this.settings.reload();
                }
            });
    }
}
