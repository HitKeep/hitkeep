import { DOCUMENT } from '@angular/common';
import { HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, DestroyRef, computed, effect, inject, signal, untracked } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, Router, RouterLink } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { Observable, Subscription, exhaustMap, takeWhile, timer } from 'rxjs';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CheckboxModule } from '@openng/optimus-ui/checkbox';
import { MessageModule } from '@openng/optimus-ui/message';
import { ProgressBarModule } from '@openng/optimus-ui/progressbar';
import { TagModule } from '@openng/optimus-ui/tag';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { PageState } from '@components/page-state/page-state';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { SiteService } from '@features/sites/services/site.service';
import { MainLayoutContextService } from '@layout/main-layout-context.service';
import { formatBytes } from '@pages/ai-agents/ai-agents-page.utils';
import { AccessService } from '@services/access.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { PermissionService } from '@services/permission.service';
import { MigrationDirectory, MigrationJob, MigrationSite, MigrationsService } from './migrations.service';

@Component({
    selector: 'app-migration',
    imports: [ButtonModule, CheckboxModule, DialogShell, FormsModule, MessageModule, PageState, ProgressBarModule, RouterLink, TagModule, TranslocoPipe],
    templateUrl: './migration.html',
    styleUrl: '../transfer.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class MigrationPage {
    private readonly service = inject(MigrationsService);
    private readonly sites = inject(SiteService);
    private readonly access = inject(AccessService);
    private readonly bootstrap = inject(DashboardBootstrapService);
    private readonly permissions = inject(PermissionService);
    private readonly router = inject(Router);
    private readonly route = inject(ActivatedRoute);
    private readonly language = injectActiveLang();
    private readonly locale = computed(() => localeForLanguage(this.language()));
    private readonly number = computed(() => new Intl.NumberFormat(this.locale()));
    private readonly dates = computed(() => new Intl.DateTimeFormat(this.locale(), { dateStyle: 'medium', timeStyle: 'short' }));
    private readonly requests = new Subscription();
    private operation?: Subscription;
    private poll?: Subscription;
    protected readonly layout = inject(MainLayoutContextService, { optional: true });
    protected readonly host = inject(DOCUMENT).location.host;
    protected readonly cloud = computed(() => this.bootstrap.status()?.cloud);
    protected readonly team = this.service.team;
    protected readonly directory = signal<MigrationDirectory | null>(null);
    protected readonly job = signal<MigrationJob | null>(null);
    protected readonly inbound = signal(false);
    protected readonly file = signal<File | null>(null);
    protected readonly busy = signal(false);
    protected readonly error = signal('');
    protected readonly confirm = signal<'discard' | 'start' | null>(null);
    protected readonly selected = signal<string[]>([]);
    protected readonly transferSite = computed(() => {
        const site = this.sites.activeSite();
        return site && this.access.canSite(site.id, SITE_CAPABILITIES.manageTeam) ? site : null;
    });
    protected readonly rows = computed(() => {
        const job = this.job();
        if (job?.status === 'completed' && job.direction === 'import') return job.sites.filter((site) => site.status === 'completed');
        if (job) return job.sites ?? [];
        return this.inbound() ? [] : (this.directory()?.sites ?? []);
    });
    protected readonly review = computed(() => {
        const job = this.job();
        if (!job) return !this.inbound();
        return job.direction === 'import' && ['review', 'partial', 'failed'].includes(job.status) && this.rows().length > 0;
    });
    protected readonly eligible = computed(() =>
        this.rows()
            .filter((site) => this.allowed(site))
            .map((site) => site.id)
    );
    protected readonly selection = computed(() => this.rows().filter((site) => this.selected().includes(site.id) && this.allowed(site)));
    protected readonly exceedsLimit = computed(() => {
        const directory = this.directory();
        if (!this.inbound() || !directory || directory.max_sites <= 0) return false;
        // A partial import can create sites after the directory was loaded.
        const occupied = new Set(directory.sites.map((site) => site.id));
        for (const site of this.job()?.sites ?? []) {
            if (site.new_site_id) occupied.add(site.new_site_id);
        }
        return occupied.size + this.selection().length > directory.max_sites;
    });
    protected readonly canStart = computed(() => this.review() && !this.busy() && !this.error() && this.selection().length > 0 && !this.exceedsLimit());
    protected readonly download = computed(() => {
        const job = this.job();
        const team = this.team();
        return team && job?.direction === 'export' && job.status === 'ready' ? this.service.download(team.id, job.id) : '';
    });

    constructor() {
        effect((cleanup) => {
            const team = this.team();
            untracked(() => {
                this.clear();
                this.directory.set(null);
                if (team) this.load();
            });
            cleanup(() => {
                this.operation?.unsubscribe();
                this.poll?.unsubscribe();
            });
        });
        inject(DestroyRef).onDestroy(() => this.requests.unsubscribe());
    }

    protected count(value: number): string {
        return this.number().format(value);
    }
    protected size(bytes: number): string {
        return formatBytes(bytes, this.locale());
    }
    protected date(time: string): string {
        return this.dates().format(new Date(time));
    }

    protected allowed(site: MigrationSite): boolean {
        return !this.job() || site.status === 'ready' || site.status === 'failed';
    }

    protected selectAll(): void {
        this.selected.set(this.selection().length === this.eligible().length ? [] : this.eligible());
    }

    protected load(): void {
        const team = this.team();
        if (!team) return;
        this.operation?.unsubscribe();
        this.poll?.unsubscribe();
        this.busy.set(true);
        this.error.set('');
        const jobId = this.job()?.id ?? this.route.snapshot.queryParamMap.get('job');
        this.operation = this.service.list(team.id).subscribe({
            next: (directory) => {
                if (team !== this.team()) return;
                this.busy.set(false);
                this.directory.set(directory);
                if (jobId) {
                    const job = directory.jobs.find((item) => item.id === jobId);
                    if (job) this.accept(job);
                    else {
                        this.job.set(null);
                        this.error.set('expired');
                    }
                    return;
                }
                this.choose(!directory.sites.length || this.route.snapshot.queryParamMap.get('direction') === 'import');
            },
            error: (error) => this.failed(error)
        });
    }

    protected choose(inbound: boolean): void {
        if (this.job() || this.busy()) return;
        this.inbound.set(inbound);
        this.file.set(null);
        this.error.set('');
        const current = this.sites.activeSite()?.id;
        this.selected.set(!inbound && current && this.eligible().includes(current) ? [current] : []);
    }

    protected pick(input: HTMLInputElement): void {
        const file = input.files?.[0];
        input.value = '';
        this.file.set(null);
        if (!file) return;
        if (!file.size || !file.name.toLowerCase().endsWith('.hitkeep.zip') || (this.job() && file.size !== this.job()?.size_bytes)) {
            this.error.set('archiveOnly');
            return;
        }
        this.error.set('');
        this.file.set(file);
    }

    protected upload(): void {
        const team = this.team();
        const file = this.file();
        const job = this.job();
        if (!team || !file || this.busy() || !this.inbound() || (job && job.status !== 'uploading')) return;
        this.run(this.service.upload(team.id, file, job ?? undefined));
    }

    protected start(): void {
        const team = this.team();
        if (!team || !this.canStart()) return;
        const ids = this.selection().map((site) => site.id);
        const job = this.job();
        if (job) {
            if (this.confirm() !== 'start') {
                this.confirm.set('start');
                return;
            }
            this.confirm.set(null);
            this.run(this.service.start(team.id, job.id, ids));
        } else {
            this.run(this.service.createArchive(team.id, ids));
        }
    }

    protected discard(): void {
        const team = this.team();
        const job = this.job();
        if (!team || !job || this.confirm() !== 'discard') return;
        this.confirm.set(null);
        this.operation?.unsubscribe();
        this.poll?.unsubscribe();
        this.busy.set(true);
        this.operation = this.service.discard(team.id, job.id).subscribe({
            next: () => this.reset(),
            error: (error) => this.failed(error)
        });
    }

    protected reset(): void {
        this.clear();
        void this.router.navigate(['/import-export/migration'], { replaceUrl: true }).then(() => {
            if (!this.requests.closed) this.load();
        });
    }

    private clear(): void {
        this.operation?.unsubscribe();
        this.poll?.unsubscribe();
        this.job.set(null);
        this.confirm.set(null);
        this.file.set(null);
        this.error.set('');
        this.busy.set(false);
        this.selected.set([]);
    }

    private run(operation: Observable<MigrationJob>): void {
        const team = this.team();
        this.busy.set(true);
        this.error.set('');
        this.operation = operation.subscribe({
            next: (job) => {
                if (team && team === this.team()) this.accept(job);
            },
            complete: () => this.busy.set(false),
            error: (error) => this.failed(error)
        });
    }

    private accept(job: MigrationJob): void {
        const team = this.team();
        if (!team) return;
        this.job.set(job);
        this.inbound.set(job.direction === 'import');
        if (job.status === 'uploading') return;
        this.file.set(null);
        if (this.review()) {
            const failed = this.rows().filter((site) => site.status === 'failed');
            this.selected.set(job.status === 'review' ? this.eligible() : failed.map((site) => site.id));
        } else {
            this.selected.set([]);
        }
        if (job.status === 'running' || job.status === 'validating') {
            if (this.poll && !this.poll.closed) return;
            this.poll = timer(1500, 2000)
                .pipe(
                    exhaustMap(() => this.service.get(team.id, job.id)),
                    takeWhile((next) => next.status === 'running' || next.status === 'validating', true)
                )
                .subscribe({
                    next: (next) => {
                        if (team === this.team()) this.accept(next);
                    },
                    error: (error) => this.failed(error)
                });
        }
        if (job.direction === 'import' && (job.status === 'completed' || job.status === 'partial')) {
            this.requests.add(
                this.bootstrap.fetch({}).subscribe({
                    next: (data) => {
                        if (this.team() !== team || data.teams.active_team_id !== team.id) return;
                        this.sites.applySites(data.sites);
                        this.permissions.applyPermissions(data.permissions);
                    },
                    error: () => this.error.set('error')
                })
            );
        }
    }

    private failed(error: unknown): void {
        this.busy.set(false);
        const status = error instanceof HttpErrorResponse ? error.status : 0;
        if (status === 404) {
            this.clear();
            this.error.set('expired');
            return;
        }
        if (status === 403 || status === 401) {
            this.clear();
            this.directory.set(null);
            this.error.set('permission');
            return;
        }
        this.error.set(status === 409 ? 'conflict' : status === 507 ? 'space' : status === 413 ? 'tooLarge' : status === 400 ? 'invalid' : 'error');
    }
}
