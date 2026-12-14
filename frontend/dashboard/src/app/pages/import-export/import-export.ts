import { ChangeDetectionStrategy, Component, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router, RouterOutlet } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { filter, map, startWith } from 'rxjs';
import { TabsModule } from '@openng/optimus-ui/tabs';
import { PageFrame } from '@components/page-frame/page-frame';

const tabs = ['import', 'export', 'migration', 'activity'] as const;
type ImportExportTab = (typeof tabs)[number];

@Component({
    selector: 'app-import-export-page',
    imports: [PageFrame, RouterOutlet, TabsModule, TranslocoPipe],
    templateUrl: './import-export.html',
    styleUrl: './import-export.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class ImportExportPage {
    private readonly router = inject(Router);
    protected readonly activeTab = toSignal(
        this.router.events.pipe(
            filter((event): event is NavigationEnd => event instanceof NavigationEnd),
            startWith(null),
            map(() => this.tabFromUrl(this.router.url))
        ),
        { initialValue: this.tabFromUrl(this.router.url) }
    );

    protected onTabChange(value: string | number | undefined): void {
        const tab = tabs.find((tab) => tab === value);
        if (!tab || tab === this.activeTab()) return;
        void this.router.navigate(['/import-export', tab]);
    }

    private tabFromUrl(url: string): ImportExportTab {
        return tabs.find((tab) => url.split(/[?#]/)[0].endsWith('/import-export/' + tab)) ?? 'import';
    }
}
