import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, OnInit, output, signal } from '@angular/core';
import { takeUntilDestroyed, toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { SelectModule } from '@openng/optimus-ui/select';
import { TagModule } from '@openng/optimus-ui/tag';
import { first, Subscription, throwIfEmpty, timeout } from 'rxjs';
import { citedUrlPath } from '@core/analytics/dataforseo-ui.utils';
import { localeForLanguage } from '@core/i18n/duration-format';
import { AnalyticsService } from '@services/analytics.service';
import { DataForSEOCitedPromptRow, DataForSEOService } from '@services/dataforseo.service';
import { LandingPeriod, LandingReport, LandingSelection, SearchConsoleExploreService } from '@services/search-console-explore.service';

// The auth interceptor can finish a 401 without emitting a response.
const emptySession = () => new HttpErrorResponse({ status: 401 });

@Component({
    selector: 'app-explore-landings',
    imports: [ButtonModule, FormsModule, RouterLink, SelectModule, TagModule, TranslocoPipe],
    templateUrl: './explore-landings.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ExploreLandings implements OnInit {
    readonly selection = input.required<LandingSelection>();
    readonly invalidated = output<'denied' | 'changed'>();

    private readonly analytics = inject(AnalyticsService);
    private readonly api = inject(SearchConsoleExploreService);
    private readonly dataforseo = inject(DataForSEOService);
    private readonly destroyRef = inject(DestroyRef);
    private readonly i18n = inject(TranslocoService);
    private readonly language = toSignal(this.i18n.langChanges$, { initialValue: this.i18n.getActiveLang() });
    private request?: Subscription;
    private goalsRequest?: Subscription;
    private rejected = false;
    protected readonly goals = signal<{ label: string; value: string }[] | null>(null);
    protected readonly citedPrompts = signal<DataForSEOCitedPromptRow[]>([]);
    protected readonly goalError = signal(false);
    protected readonly goal = signal('');
    protected readonly result = signal<LandingReport | null>(null);
    protected readonly error = signal<string | null>(null);
    protected readonly needsNewSelection = computed(() => this.error() === 'searchConsole.landings.invalid' || this.error() === 'searchConsole.landings.insufficient');
    protected readonly goalOptions = computed(() => {
        this.language();
        return [{ label: this.i18n.translate('searchConsole.landings.none'), value: '' }, ...(this.goals() ?? [])];
    });
    protected readonly formats = computed(() => {
        const locale = localeForLanguage(this.language());
        return {
            date: new Intl.DateTimeFormat(locale, { timeZone: 'UTC', dateStyle: 'medium' }),
            count: new Intl.NumberFormat(locale),
            rate: new Intl.NumberFormat(locale, { style: 'percent', maximumFractionDigits: 1 })
        };
    });
    protected readonly periods = computed(() => {
        const report = this.result();
        if (!report) return [];
        return report.previous ? [report.current, report.previous] : [report.current];
    });
    protected readonly path = computed(() => {
        const url = new URL(this.selection().page);
        return url.hostname.replace(/^www\./i, '') + url.pathname;
    });
    protected readonly pathname = computed(() => citedUrlPath(this.selection().page));
    protected readonly matchedCitedPrompts = computed(() => {
        const targetPath = this.pathname();
        if (!targetPath) return [];
        return this.citedPrompts()
            .filter((prompt) => citedUrlPath(prompt.cited_url) === targetPath)
            .slice(0, 3);
    });

    // The parent mounts a new panel only on explicit activation and destroys
    // it on close or a change of report, access, site, page or date range.
    ngOnInit() {
        this.load();
        if (!this.rejected && !this.needsNewSelection()) this.loadGoals();
        this.loadCitedPrompts();
    }

    private loadCitedPrompts() {
        const { site } = this.selection();
        this.dataforseo
            .listPrompts(site, 50)
            .pipe(first(), takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (rows) => this.citedPrompts.set(rows),
                error: () => this.citedPrompts.set([])
            });
    }

    protected dates(period: LandingPeriod): string {
        return this.formats().date.formatRange(new Date(period.from), new Date(period.to));
    }

    protected loadGoals() {
        const { site } = this.selection();
        this.goalError.set(false);
        this.goalsRequest?.unsubscribe();
        this.goalsRequest = this.analytics
            .getGoals(site)
            .pipe(timeout(30000), throwIfEmpty(emptySession), takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (goals) => {
                    if (!Array.isArray(goals)) {
                        this.goalError.set(true);
                        return;
                    }
                    this.goals.set(
                        goals.filter((goal) => goal.site_id === site && goal.id !== '00000000-0000-0000-0000-000000000000' && /^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i.test(goal.id)).map(({ id, name }) => ({ label: name, value: id }))
                    );
                },
                error: (reason: unknown) => {
                    if (!this.lostAccess(reason)) this.goalError.set(true);
                }
            });
    }

    protected chooseGoal(id: string) {
        if (id === this.goal() || !this.goalOptions().some((option) => option.value === id)) return;
        this.goal.set(id);
        this.load();
    }

    protected load() {
        this.request?.unsubscribe();
        this.result.set(null);
        this.error.set(null);
        const selection = this.selection();
        const goalId = this.goal() || null;
        this.request = this.api
            .landings(selection, goalId)
            .pipe(timeout(30000), throwIfEmpty(emptySession), takeUntilDestroyed(this.destroyRef))
            .subscribe({
                next: (report) => {
                    if (selection !== this.selection() || goalId !== (this.goal() || null)) return;
                    if (!report?.current) {
                        this.error.set('searchConsole.landings.failed');
                        return;
                    }
                    if (report.mapping_revision !== selection.mapping_revision) {
                        this.reject('changed');
                        return;
                    }
                    if (report.data_source !== 'hitkeep' || report.goal_id !== goalId || report.current.from !== selection.from || report.current.to !== selection.to) {
                        this.error.set('searchConsole.landings.failed');
                        return;
                    }
                    this.result.set(report);
                },
                error: (reason: unknown) => {
                    if (this.lostAccess(reason)) return;
                    const status = reason instanceof HttpErrorResponse ? reason.status : 0;
                    if (status === 404 && goalId) {
                        // Clear a removed goal without triggering an unrequested fallback read.
                        this.goals.update((items) => items?.filter((item) => item.value !== goalId) ?? []);
                        this.goal.set('');
                        this.error.set('goals.notices.unavailable');
                    } else if (status === 400) this.error.set('searchConsole.landings.invalid');
                    else if (status === 422) this.error.set('searchConsole.landings.insufficient');
                    else if (status === 429) this.error.set('searchConsole.landings.limited');
                    else this.error.set('searchConsole.landings.failed');
                }
            });
    }

    private lostAccess(reason: unknown): boolean {
        if (!(reason instanceof HttpErrorResponse) || ![401, 403, 412].includes(reason.status)) return false;
        this.reject(reason.status === 412 ? 'changed' : 'denied');
        return true;
    }

    private reject(reason: 'denied' | 'changed') {
        this.rejected = true;
        this.request?.unsubscribe();
        this.goalsRequest?.unsubscribe();
        this.result.set(null);
        this.goals.set(null);
        this.invalidated.emit(reason);
    }
}
