import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { CardModule } from '@openng/optimus-ui/card';
import { MessageModule } from '@openng/optimus-ui/message';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { SiteFavicon } from '@features/sites/components/site-favicon';
import { Site } from '@models/analytics.types';

export type OverviewSiteStatus = 'loading' | 'ready' | 'error';

export type OverviewSparkline = { kind: 'dot'; y: number } | { kind: 'line'; points: string; areaPoints: string };

export interface OverviewSiteRow {
    site: Site;
    teamId: string;
    status: OverviewSiteStatus;
    pageviews: number;
    visitors: number;
    baselineNote: string | null;
    metrics: { label: string; value: string; delta: string | null; deltaClass: string }[];
    sparkline: OverviewSparkline | null;
    sparklineAria: string;
    hasTraffic: boolean;
    quiet: boolean;
    searchText: string;
}

@Component({
    selector: 'app-overview-site-card',
    host: { '[class.quiet]': 'row().quiet' },
    imports: [CardModule, MessageModule, SiteFavicon, SkeletonModule, TranslocoPipe],
    templateUrl: './overview-site-card.html',
    styleUrl: './overview-site-card.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class OverviewSiteCard {
    readonly row = input.required<OverviewSiteRow>();
    readonly grouped = input(false);
    readonly disabled = input(false);
    readonly pending = input(false);
    readonly statsLoading = input(false);
    readonly openSite = output<void>();

    protected onKeydown(event: KeyboardEvent): void {
        if (event.key !== 'Enter' && event.key !== ' ') {
            return;
        }
        event.preventDefault();
        this.openSite.emit();
    }
}
