import { computed, inject, signal } from '@angular/core';
import { rxResource } from '@angular/core/rxjs-interop';
import { TranslocoService } from '@jsverse/transloco';
import { first, forkJoin, map, type Observable } from 'rxjs';
import type { DateRange } from '@components/range-toolbar/range-options';
import { isIntradayPeriod } from '@core/analytics/comparison-period';
import { injectActiveLang } from '@core/i18n/active-lang';
import type { MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import type { SeriesDefinition } from '@features/analytics/components/series-chart';
import type { QRCode, QRCodeOpenSeriesPoint, QRCodeSummary } from '@models/analytics.types';

// Resolve rolling bounds once per request. A change of subject, range or refresh
// invalidates both responses together, including either half still in flight.
export function injectQRAnalytics<T extends { qr: QRCode; period: DateRange }>(
    request: () => T | undefined,
    read: (params: T) => { summary: Observable<QRCodeSummary>; opens: Observable<QRCodeOpenSeriesPoint[]> }
) {
    const revision = signal(0);
    const report = rxResource({
        params: () => {
            revision();
            return request();
        },
        stream: ({ params }) => {
            const { qr, period } = params;
            return forkJoin(read(params)).pipe(
                first(),
                map(({ summary, opens: points }) => {
                    if (summary.qr_code.id !== qr.id || summary.qr_code.site_id !== qr.site_id) {
                        throw new Error('QR summary does not match the selected campaign');
                    }
                    return { summary, series: points.map(({ time, opens }) => ({ time, opens })), period, intraday: isIntradayPeriod(period) };
                })
            );
        }
    });
    const snapshot = computed(() => (report.hasValue() ? report.value() : null));
    const transloco = inject(TranslocoService);
    const activeLanguage = injectActiveLang();
    const kpis = computed(() => {
        activeLanguage();
        const summary = snapshot()?.summary;
        const loading = report.isLoading();
        return [
            { label: transloco.translate('qrCodes.kpis.opens'), value: summary?.open_count ?? '', loading },
            { label: transloco.translate('dashboard.kpis.pageviews'), value: summary?.pageviews ?? '', loading },
            { label: transloco.translate('dashboard.traffic.visitors'), value: summary?.visitors ?? '', loading }
        ];
    });
    const seriesConfig = computed<SeriesDefinition[]>(() => {
        activeLanguage();
        return [
            {
                key: 'opens',
                label: transloco.translate('qrCodes.kpis.opens'),
                color: '#2563eb',
                gradientFrom: 'rgba(37, 99, 235, 0.22)',
                gradientTo: 'rgba(37, 99, 235, 0.02)'
            }
        ];
    });
    const metricTabs = computed<MetricCardGroupTab[]>(() => {
        activeLanguage();
        const summary = snapshot()?.summary;
        const loading = report.isLoading();
        return [
            {
                id: 'qr',
                label: transloco.translate('qrCodes.analytics.fullAnalytics'),
                icon: 'pi-chart-line',
                cards: [
                    { id: 'pages', title: transloco.translate('common.metrics.topPages'), icon: 'pi-file', data: summary?.top_pages ?? [], isLoading: loading },
                    { id: 'referrers', title: transloco.translate('common.metrics.topReferrers'), icon: 'pi-link', data: summary?.top_referrers ?? [], isLoading: loading },
                    { id: 'devices', title: transloco.translate('common.metrics.devices'), icon: 'pi-desktop', data: summary?.top_devices ?? [], isLoading: loading },
                    { id: 'countries', title: transloco.translate('common.metrics.countries'), icon: 'pi-globe', data: summary?.top_countries ?? [], isLoading: loading, showCountryFlags: true, showCountryNames: true }
                ]
            }
        ];
    });

    return {
        snapshot,
        kpis,
        seriesConfig,
        metricTabs,
        loading: report.isLoading,
        error: report.error,
        refresh: () => revision.update((value) => value + 1)
    };
}
