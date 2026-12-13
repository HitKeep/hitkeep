import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, input, linkedSignal, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { SplitButtonModule } from '@openng/optimus-ui/splitbutton';
import { TagModule } from '@openng/optimus-ui/tag';
import { MenuItem } from '@openng/optimus-ui/api';
import { buildTakeoutExportMenuItems, TakeoutExportFormat } from '@core/export/export-formats';
import { CopyControl } from '@components/copy-control/copy-control';
import { PageState } from '@components/page-state/page-state';
import { DEFAULT_RANGE_OPTIONS, findLinkedPreset, RangeOption, RangeToolbar, resolveDateRange, selectDefaultRange } from '@components/range-toolbar/range-toolbar';
import { KpiCard } from '@features/analytics/components/kpi-card';
import { MetricCardGroup } from '@features/analytics/components/metric-card-group';
import { SeriesChart } from '@features/analytics/components/series-chart';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { QRCodePreview } from '@features/qr/qr-code-preview';
import { QRCode } from '@models/analytics.types';
import { injectQRAnalytics } from '@pages/utm/qr-codes/qr-analytics';
import { QRCodesService, buildQRCodeDestination } from '@services/qr-codes.service';
import { first } from 'rxjs';

@Component({
    selector: 'app-qr-share-page',
    standalone: true,
    imports: [TranslocoPipe, ButtonModule, SplitButtonModule, TagModule, CopyControl, PageState, RangeToolbar, KpiCard, MetricCardGroup, SeriesChart, QRCodePreview],
    // A QR-only link bypasses the dashboard share guard. Never use a signed-in viewer's site notes.
    providers: [
        {
            provide: SiteAnnotationsService,
            useValue: { annotations: signal([]), canWrite: signal(false), load: () => undefined } satisfies Pick<SiteAnnotationsService, 'annotations' | 'canWrite' | 'load'>
        }
    ],
    templateUrl: './qr-share.html',
    styleUrl: './qr-share.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class QRSharePage {
    private readonly service = inject(QRCodesService);
    private readonly transloco = inject(TranslocoService);
    private readonly destroyRef = inject(DestroyRef);
    protected readonly token = input<string>();
    protected readonly range = input<string>();

    protected readonly qr = linkedSignal({ source: this.token, computation: (): QRCode | null => null });
    protected readonly loading = signal(true);
    protected readonly takeoutFailed = signal(false);
    private readonly metadataRevision = signal(0);

    protected readonly timeRanges = signal<RangeOption[]>(DEFAULT_RANGE_OPTIONS);
    protected readonly selectedRange = linkedSignal(() => findLinkedPreset(this.timeRanges(), this.range()) ?? selectDefaultRange(this.timeRanges()));
    protected readonly customRangeDates = signal<Date[] | null>(null);
    protected readonly stats = injectQRAnalytics(
        () => {
            const token = this.token()?.trim();
            const qr = this.qr();
            const period = resolveDateRange(this.selectedRange(), this.customRangeDates());
            return token && qr && period ? { token, qr, period } : undefined;
        },
        ({ token, period }) => ({
            summary: this.service.qrShareSummary(token, period.from, period.to),
            opens: this.service.qrShareOpenSeries(token, period.from, period.to)
        })
    );
    protected readonly assetURL = computed(() => {
        const token = this.token()?.trim();
        return token && this.qr()?.has_asset ? this.service.qrShareAssetURL(token) : null;
    });
    protected readonly finalDestination = computed(() => {
        const qr = this.qr();
        if (!qr) return '';
        return buildQRCodeDestination(
            {
                destination_url: qr.destination_url,
                utm_source: qr.utm_source ?? '',
                utm_medium: qr.utm_medium ?? '',
                utm_campaign: qr.utm_campaign ?? '',
                utm_term: qr.utm_term ?? '',
                utm_content: qr.utm_content ?? '',
                custom_params: qr.custom_params ?? {}
            },
            qr.id
        );
    });

    constructor() {
        effect((onCleanup) => {
            this.metadataRevision();
            const token = this.token()?.trim();
            this.takeoutFailed.set(false);
            this.loading.set(true);
            if (!token) {
                this.loading.set(false);
                return;
            }

            const subscription = this.service
                .getQRShare(token)
                .pipe(first())
                .subscribe({
                    next: (qr) => {
                        if (this.token()?.trim() !== token) return;
                        this.qr.set(qr);
                        this.loading.set(false);
                    },
                    error: () => this.loading.set(false)
                });
            onCleanup(() => subscription.unsubscribe());
        });
    }

    protected retryMetadata(): void {
        this.metadataRevision.update((revision) => revision + 1);
    }

    protected exportTakeout(format: TakeoutExportFormat): void {
        const token = this.token()?.trim();
        const qr = this.qr();
        if (!token || !qr) return;
        this.takeoutFailed.set(false);
        this.service
            .downloadQRShareTakeout(token, qr, format)
            .pipe(takeUntilDestroyed(this.destroyRef))
            .subscribe({
                error: () => {
                    if (this.token()?.trim() === token && this.qr() === qr) this.takeoutFailed.set(true);
                }
            });
    }

    protected takeoutMenuItems(): MenuItem[] {
        return buildTakeoutExportMenuItems(this.transloco, (format) => this.exportTakeout(format));
    }
}
