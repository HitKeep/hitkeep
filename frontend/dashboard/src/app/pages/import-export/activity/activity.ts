import { ChangeDetectionStrategy, Component, computed, inject, signal } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { ActivatedRoute, RouterLink } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { SiteService } from '@features/sites/services/site.service';
import { AccessService } from '@services/access.service';
import { ImportPage } from '../import/import';
import { MigrationsService } from '../migration/migrations.service';

@Component({
    selector: 'app-transfer-activity',
    imports: [ButtonModule, ImportPage, MessageModule, RouterLink, TagModule, TranslocoPipe],
    templateUrl: './activity.html',
    styleUrl: '../transfer.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ActivityPage {
    private readonly migrations = inject(MigrationsService);
    private readonly access = inject(AccessService);
    private readonly sites = inject(SiteService);
    private readonly language = injectActiveLang();
    protected readonly team = this.migrations.team;
    protected readonly site = computed(() => {
        const site = this.sites.activeSite();
        return site && this.access.canManageImports(site.id) ? site : null;
    });
    protected readonly filter = signal(inject(ActivatedRoute).snapshot.queryParamMap.get('type') ?? 'all');
    protected readonly directory = rxResource({
        params: () => this.team()?.id,
        stream: ({ params }) => this.migrations.list(params)
    });
    protected readonly dates = computed(() => new Intl.DateTimeFormat(localeForLanguage(this.language()), { dateStyle: 'medium', timeStyle: 'short' }));
    protected date(time: string): string {
        return this.dates().format(new Date(time));
    }
}
