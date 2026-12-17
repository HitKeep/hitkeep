import { inject, signal, Service } from '@angular/core';
import { HttpClient, HttpContext } from '@angular/common/http';
import { finalize, tap } from 'rxjs';
import { DashboardLanguageService } from '@core/i18n/dashboard-language.service';
import { SKIP_AUTH_REDIRECT } from '@core/interceptors/auth.interceptor';

export interface UserPreferences {
    default_locale: string;
    dismissed_onboarding_at?: string;
    metric_card_orders?: Record<string, string[]>;
    metric_card_spans?: Record<string, Record<string, number>>;
}

@Service()
export class UserPreferencesService {
    private http = inject(HttpClient);
    private language = inject(DashboardLanguageService);

    readonly preferences = signal<UserPreferences | null>(null);
    readonly isLoading = signal(false);
    readonly isSaving = signal(false);

    load(options?: { skipAuthRedirect?: boolean }) {
        this.isLoading.set(true);
        const context = options?.skipAuthRedirect ? new HttpContext().set(SKIP_AUTH_REDIRECT, true) : undefined;
        return this.http.get<UserPreferences>('/api/user/preferences', { context }).pipe(
            tap((prefs) => this.applyPreferences(prefs)),
            finalize(() => {
                this.isLoading.set(false);
            })
        );
    }

    save(preferences: UserPreferences) {
        this.isSaving.set(true);
        return this.http.put<UserPreferences>('/api/user/preferences', preferences).pipe(
            tap((prefs) => this.applyPreferences({ ...this.preferences(), ...prefs })),
            finalize(() => {
                this.isSaving.set(false);
            })
        );
    }

    saveMetricCardOrder(layoutKey: string, order: string[]) {
        return this.saveMetricCardLayout(layoutKey, { order });
    }

    saveMetricCardSpans(layoutKey: string, spans: Record<string, number>) {
        return this.saveMetricCardLayout(layoutKey, { spans });
    }

    saveMetricCardLayout(layoutKey: string, patch: { order?: string[]; spans?: Record<string, number> }) {
        const body: Partial<UserPreferences> = {};
        if (patch.order !== undefined) body.metric_card_orders = { [layoutKey]: patch.order };
        if (patch.spans !== undefined) body.metric_card_spans = { [layoutKey]: patch.spans };
        this.isSaving.set(true);
        return this.http.put<UserPreferences>('/api/user/preferences', body).pipe(
            tap((prefs) => {
                const current = this.preferences();
                let nextOrders = current?.metric_card_orders;
                if (patch.order !== undefined) {
                    const merged = { ...(current?.metric_card_orders ?? {}), ...(prefs.metric_card_orders ?? {}) };
                    if (!patch.order.length) {
                        delete merged[layoutKey];
                    } else if (!prefs.metric_card_orders?.[layoutKey]) {
                        merged[layoutKey] = patch.order;
                    }
                    nextOrders = Object.keys(merged).length ? merged : undefined;
                } else if (prefs.metric_card_orders) {
                    nextOrders = prefs.metric_card_orders;
                }

                let nextSpans = current?.metric_card_spans;
                if (patch.spans !== undefined) {
                    const merged = { ...(current?.metric_card_spans ?? {}), ...(prefs.metric_card_spans ?? {}) };
                    if (!Object.keys(patch.spans).length) {
                        delete merged[layoutKey];
                    } else if (!prefs.metric_card_spans?.[layoutKey]) {
                        merged[layoutKey] = patch.spans;
                    }
                    nextSpans = Object.keys(merged).length ? merged : undefined;
                } else if (prefs.metric_card_spans) {
                    nextSpans = prefs.metric_card_spans;
                }

                this.preferences.set({
                    ...(current ?? { default_locale: prefs.default_locale }),
                    ...prefs,
                    metric_card_orders: nextOrders,
                    metric_card_spans: nextSpans
                });
            }),
            finalize(() => {
                this.isSaving.set(false);
            })
        );
    }

    applyPreferences(prefs: UserPreferences) {
        this.preferences.set(prefs);
        if (prefs.default_locale) {
            this.language.activate(prefs.default_locale);
        }
    }
}
