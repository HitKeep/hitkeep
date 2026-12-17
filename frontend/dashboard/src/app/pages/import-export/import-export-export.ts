import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, DestroyRef, computed, inject, linkedSignal, signal } from '@angular/core';
import { rxResource, takeUntilDestroyed, toSignal } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { finalize, map } from 'rxjs';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CheckboxModule } from '@openng/optimus-ui/checkbox';
import { MessageModule } from '@openng/optimus-ui/message';
import { RadioButtonModule } from '@openng/optimus-ui/radiobutton';
import { SelectModule } from '@openng/optimus-ui/select';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { INSTANCE_CAPABILITIES, SITE_CAPABILITIES } from '@core/access/capabilities';
import { buildTakeoutExportFilename, TakeoutExportFormat } from '@core/export/export-formats';
import { injectActiveLang } from '@core/i18n/active-lang';
import { browserAppUrl } from '@core/interceptors/base-path.interceptor';
import { SiteService } from '@features/sites/services/site.service';
import { AccessService } from '@services/access.service';
import { TakeoutDownloadService } from '@services/takeout-download.service';
import { TeamService } from '@services/team.service';

const formats = [
    { id: 'xlsx', icon: 'pi-file-excel', iconSrc: 'icons/brands/excel.svg' },
    { id: 'csv', icon: 'pi-table', iconSrc: null },
    { id: 'tsv', icon: 'pi-list', iconSrc: null },
    { id: 'json', icon: 'pi-code', iconSrc: null },
    { id: 'ndjson', icon: 'pi-align-left', iconSrc: null },
    { id: 'parquet', icon: 'pi-database', iconSrc: 'icons/brands/parquet.svg' }
] as const;
type Format = (typeof formats)[number]['id'];

@Component({
    selector: 'app-import-export-export-page',
    imports: [ButtonModule, CheckboxModule, DialogShell, FormsModule, MessageModule, RadioButtonModule, RouterLink, SelectModule, TranslocoPipe],
    templateUrl: './import-export-export.html',
    styleUrl: './transfer.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ImportExportExportPage {
    private readonly destroyRef = inject(DestroyRef);
    private readonly document = inject(DOCUMENT);
    private readonly downloads = inject(TakeoutDownloadService);
    private readonly siteService = inject(SiteService);
    private readonly teams = inject(TeamService);
    private readonly access = inject(AccessService);
    private readonly language = injectActiveLang();
    private readonly accountLink = toSignal(inject(ActivatedRoute).queryParamMap.pipe(map((params) => params.get('scope') === 'account')));
    protected readonly account = linkedSignal(() => !!this.accountLink());
    protected readonly team = this.teams.activeTeam;
    protected readonly sites = this.siteService.sites;
    protected readonly siteId = linkedSignal(() => this.siteService.activeSite()?.id);
    protected readonly site = computed(() => this.sites().find((site) => site.id === this.siteId()));
    protected readonly loading = computed(() => this.teams.isSwitching() || this.siteService.isLoading());
    protected readonly duckdb = computed(() => {
        const site = this.site();
        if (this.account() || !site || this.loading() || !this.access.canSite(site.id, SITE_CAPABILITIES.manageData)) return '';
        return browserAppUrl(this.document, '/api/sites/' + encodeURIComponent(site.id) + '/takeout/duckdb');
    });
    protected readonly formats = formats;
    protected readonly format = signal<Format>('xlsx');
    protected readonly compressed = linkedSignal({ source: this.format, computation: () => false });
    protected readonly output = computed<TakeoutExportFormat>(() => {
        const format = this.format();
        if (this.compressed()) {
            if (format === 'csv') return 'csv.gz';
            if (format === 'ndjson') return 'ndjson.gz';
            if (format === 'parquet') return 'parquet-zstd';
        }
        return format;
    });
    protected readonly filename = computed(() => buildTakeoutExportFilename(this.account() ? 'user' : this.site()?.domain, 'takeout', this.output()));
    protected readonly busy = signal(false);
    // The team directory only contains memberships. An instance-wide viewer's
    // account file also includes sites outside that directory.
    protected readonly instanceWide = computed(() => this.access.hasInstance(INSTANCE_CAPABILITIES.viewAllSites));
    protected readonly confirming = linkedSignal({ source: () => [this.account(), this.instanceWide()], computation: () => false });
    protected readonly directory = rxResource({
        params: () => (this.account() && !this.instanceWide() ? this.teams.activeTeamId() : undefined),
        stream: () => this.siteService.fetchSitesByTeam()
    });
    protected readonly accountCounts = computed(() => {
        if (this.directory.isLoading() || !this.directory.hasValue()) return null;
        const teams = this.directory.value();
        const number = new Intl.NumberFormat(this.language());
        return {
            sites: number.format(teams.reduce((total, team) => total + team.sites.length, 0)),
            teams: number.format(teams.filter((team) => team.sites.length > 0).length)
        };
    });
    protected readonly state = linkedSignal<string, 'idle' | 'success' | 'error'>({ source: this.filename, computation: () => 'idle' });

    protected chooseScope(account: boolean): void {
        if (this.busy() || account === this.account()) return;
        this.account.set(account);
        this.state.set('idle');
    }

    protected download(): void {
        if (this.busy() || this.loading()) return;
        const site = this.site();
        if (this.account()) {
            if (!this.instanceWide() && !this.accountCounts()) return;
            if (!this.confirming()) {
                this.confirming.set(true);
                return;
            }
        } else if (!site) return;

        this.confirming.set(false);
        this.busy.set(true);
        this.state.set('idle');
        const name = this.filename();
        const request = this.account() ? this.downloads.downloadUserTakeout(this.output()) : this.downloads.downloadSiteTakeout(site!.id, site!.domain, this.output());
        request
            .pipe(
                takeUntilDestroyed(this.destroyRef),
                finalize(() => this.busy.set(false))
            )
            .subscribe({
                next: () => {
                    if (this.filename() === name) this.state.set('success');
                },
                error: () => {
                    if (this.filename() === name) this.state.set('error');
                }
            });
    }
}
