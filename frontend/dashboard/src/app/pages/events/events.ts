import { ChartLoadError } from '@features/analytics/components/chart-load-error';
import { InvalidFilterNotice } from '@components/filter-chip-row/invalid-filter-notice';
import { HttpErrorResponse } from '@angular/common/http';
import { isTransientReportError } from '@core/analytics/transient-report-error';
import { injectRouteFilters } from '@core/analytics/route-filters';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, effect, inject, signal, untracked } from '@angular/core';
import { FormsModule, ReactiveFormsModule } from '@angular/forms';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { SelectModule } from '@openng/optimus-ui/select';
import { CardModule } from '@openng/optimus-ui/card';
import { ButtonModule } from '@openng/optimus-ui/button';
import { SkeletonModule } from '@openng/optimus-ui/skeleton';
import { DocsLink } from '@components/docs-link/docs-link';
import { MessageModule } from '@openng/optimus-ui/message';
import { SiteService } from '@features/sites/services/site.service';
import { toggleDimensionFilter } from '@core/analytics/filter-utils';
import { ReportExport, type FullReportExport } from '@components/export-split-button/report-export';
import { downloadReport, type ReportFileFormat } from '@core/export/report-file';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';
import { AnalyticsService, EventDimensionFilter, eventReportParams } from '@core/services/analytics.service';
import { MetricCardConfig, MetricCardGroup, MetricCardGroupRowClick, MetricCardGroupTab } from '@features/analytics/components/metric-card-group';
import { ReportRangeToolbar } from '@components/report-range-toolbar/report-range-toolbar';
import { SeriesChart, SeriesDefinition, SeriesChartPoint } from '@features/analytics/components/series-chart';
import { MetricStat, EventSeriesPoint, EventAudience } from '@models/analytics.types';
import { catchError, EMPTY, finalize, forkJoin, of, throwError, throwIfEmpty } from 'rxjs';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { formatCompactComparisonPeriod, isIntradayPeriod, previousPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { KpiComparisonDialog } from '@features/analytics/components/kpi-comparison-dialog';
import { KpiComparisonTrigger } from '@features/analytics/components/kpi-comparison-trigger';
import { kpiBaseline, type KpiComparisonCard, kpiDelta } from '@features/analytics/components/kpi-comparison-metric';
import { RealtimeRefreshCoordinator } from '@services/realtime-refresh-coordinator.service';
import { REALTIME_EVENT_KINDS } from '@services/realtime.service';
import { injectReportRange } from '@services/report-range-preferences.service';
import { SetupStateService } from '@services/setup-state.service';
import type { FilterChipItem } from '@components/filter-chip-row/filter-chip-row';
import { ReportFilterToolbar } from '@features/segments/report-filter-toolbar';
import { AnimatedNumber } from '@components/animated-number/animated-number';
import { NoSiteSelected } from '@components/no-site-selected/no-site-selected';
import { SetupCallout } from '@components/setup-callout/setup-callout';

type EventDimensionFilterType = 'path' | 'referrer' | 'device' | 'country' | 'city' | 'provider' | 'asn';
type EventMetricFilterType = 'propertyValue' | EventDimensionFilterType;

interface EventOption {
    label: string;
    value: string;
    isAutomatic: boolean;
    icon: string;
}

const AUTOMATIC_EVENT_META: Record<string, { icon: string }> = {
    outbound_click: { icon: 'pi pi-external-link' },
    tel_click: { icon: 'pi pi-phone' },
    mailto_click: { icon: 'pi pi-envelope' },
    file_download: { icon: 'pi pi-download' },
    form_submit: { icon: 'pi pi-send' }
};
const AUTOMATIC_EVENT_NAMES = Object.keys(AUTOMATIC_EVENT_META);

@Component({
    selector: 'app-events',
    imports: [
        ReportExport,
        ChartLoadError,
        InvalidFilterNotice,
        FormsModule,
        ReactiveFormsModule,
        TranslocoPipe,
        SelectModule,
        ButtonModule,
        CardModule,
        SkeletonModule,
        DocsLink,
        MessageModule,
        MetricCardGroup,
        ReportFilterToolbar,
        ReportRangeToolbar,
        SeriesChart,
        AnimatedNumber,
        KpiComparisonDialog,
        KpiComparisonTrigger,
        NoSiteSelected,
        SetupCallout
    ],
    templateUrl: './events.html',
    styleUrl: './events.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class Events {
    protected readonly addEventsDocsUrl = 'https://hitkeep.com/guides/tracking/automatic-events/';
    protected readonly customEventsDocsUrl = 'https://hitkeep.com/guides/tracking/custom-events/';
    private readonly share = inject(ShareService);
    private readonly embed = inject(EmbedService);
    private siteService = inject(SiteService);
    private analyticsService = inject(AnalyticsService);
    private transloco = inject(TranslocoService);
    private destroyRef = inject(DestroyRef);
    private realtimeRefresh = inject(RealtimeRefreshCoordinator);
    private readonly setupState = inject(SetupStateService);
    protected readonly reportRange = injectReportRange();
    private readonly activeLanguage = injectActiveLang();

    protected eventNames = signal<string[]>([]);
    protected readonly namesFailed = signal(false);
    private readonly namesRetry = signal(0);
    /** Only names observed in the report window, before adding the automatic options. */
    protected readonly reportedEventNames = signal<string[] | null>(null);
    private realtimeRefreshKey = signal(0);
    protected selectedEvent = signal<string | null>(null);
    protected propertyKeys = signal<string[]>([]);
    protected selectedPropertyKey = signal<string | null>(null);
    protected selectedPropertyValue = signal<string | null>(null);
    protected breakdown = signal<MetricStat[]>([]);
    protected eventSeries = signal<EventSeriesPoint[]>([]);
    protected comparisonEventSeries = signal<EventSeriesPoint[]>([]);
    protected audience = signal<EventAudience | null>(null);
    // The chart, audience and property breakdown can each finish for a different window.
    protected readonly audienceExportContext = signal<Record<string, string>>({});
    private readonly breakdownExportContext = signal<Record<string, string>>({});
    protected readonly routeFilters = injectRouteFilters();
    protected readonly audienceDimFilters = this.routeFilters.rules;

    protected isLoadingNames = signal(false);
    protected isLoadingKeys = signal(false);
    protected isLoadingBreakdown = signal(false);
    protected isLoadingEventSeries = signal(false);
    protected isLoadingAudience = signal(false);

    private readonly seriesRetry = signal(0);
    private seriesScope = '';
    protected readonly seriesFailed = signal(false);
    protected readonly seriesRange = signal<ComparisonPeriod | null>(null);
    protected readonly retainedPeriod = computed(() => {
        const range = this.seriesRange();
        return range ? formatCompactComparisonPeriod(range, localeForLanguage(this.activeLanguage())) : null;
    });
    protected readonly comparisonRange = signal<ComparisonPeriod | null>(null);
    protected readonly isShortRange = computed(() => isIntradayPeriod(this.seriesRange()));

    protected readonly eventSeriesChart = computed<SeriesChartPoint[]>(() => this.eventSeries().map((p) => ({ time: p.time, count: p.count })));
    protected readonly comparisonEventSeriesChart = computed<SeriesChartPoint[]>(() => this.comparisonEventSeries().map((p) => ({ time: p.time, count: p.count })));
    protected readonly totalEventCount = computed(() => this.eventSeries().reduce((sum, p) => sum + p.count, 0));
    protected readonly comparisonTotalCount = computed(() => this.comparisonEventSeries().reduce((sum, p) => sum + p.count, 0));
    protected readonly totalEventKpi = computed<KpiComparisonCard>(() => {
        this.activeLanguage();
        return {
            id: 'total_events',
            label: this.transloco.translate('events.kpis.totalEvents'),
            value: this.totalEventCount(),
            loading: this.isLoadingEventSeries(),
            previous: kpiBaseline(this.comparisonRange(), this.comparisonTotalCount())
        };
    });
    protected readonly totalEventDelta = computed(() => kpiDelta(this.totalEventKpi()));
    protected readonly isLoading = computed(() => this.isLoadingNames() || this.isLoadingEventSeries());
    protected readonly showEventTotalSkeleton = computed(() => this.isLoadingEventSeries() && !this.seriesRange());

    protected readonly activeSite = computed(() => this.siteService.activeSite());
    protected readonly noSite = computed(() => !this.activeSite());

    /**
     * True only once the shared setup state confirms the site never sent a
     * custom event. Empty ranges on an instrumented site keep the regular empty
     * states, and the automatic events stay reachable there.
     */
    protected readonly needsSetup = computed(() => {
        const reported = this.reportedEventNames();
        return this.setupState.needsSetup(this.activeSite()?.id, 'has_custom_events', reported ? reported.length : null, this.isLoadingNames());
    });
    protected eventOptions = computed<EventOption[]>(() =>
        this.eventNames().map((name) => {
            const meta = AUTOMATIC_EVENT_META[name];
            return {
                label: name,
                value: name,
                isAutomatic: !!meta,
                icon: meta?.icon ?? ''
            };
        })
    );
    protected propertyOptions = computed(() => this.propertyKeys().map((key) => ({ label: key, value: key })));

    protected readonly eventSeriesConfig = computed<SeriesDefinition[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'count',
                label: this.transloco.translate('events.kpis.totalEvents'),
                color: '#6366f1'
            }
        ];
    });

    // Unified filter chips — property value + audience dimension filter
    protected readonly filterChips = computed<FilterChipItem[]>(() => {
        this.activeLanguage();
        const chips: FilterChipItem[] = [];
        const propKey = this.selectedPropertyKey();
        const propValue = this.selectedPropertyValue();
        if (propKey && propValue) {
            chips.push({ key: `property:${propKey}:${propValue}`, label: `${propKey}: ${propValue}`, remove: () => this.selectedPropertyValue.set(null) });
        }
        return [...chips, ...this.routeFilters.chips()];
    });

    protected readonly hasActiveFilters = computed(() => this.filterChips().length > 0);

    protected readonly eventExport = computed<FullReportExport | undefined>(() => {
        const site = this.activeSite();
        const name = this.selectedEvent();
        const range = this.seriesRange();
        if (!site || !name || !range || this.share.isShareMode() || this.embed.isEmbedMode() || this.seriesFailed() || this.routeFilters.invalid().length) return undefined;
        const key = this.selectedPropertyKey();
        const value = this.selectedPropertyValue();
        const params = eventReportParams(range.from, range.to, name, key && value ? key : undefined, key && value ? value : undefined, this.audienceDimFilters());
        return {
            url: `/api/sites/${site.id}/events/export?${params.toString()}`,
            title: [site.domain, name, this.retainedPeriod(), ...this.filterChips().map((chip) => chip.label)].join(' · '),
            domain: site.domain,
            dataset: 'events'
        };
    });

    protected exportNames(format: ReportFileFormat): void {
        const names = this.reportedEventNames();
        if (!names?.length || this.isLoadingNames()) return;
        downloadReport('event-names', format, [['event_name'], ...names.map((name) => [name])]);
    }

    protected readonly metricCardTabs = computed<MetricCardGroupTab<EventMetricFilterType>[]>(() => {
        this.activeLanguage();
        const audience = this.audience();
        const loading = this.isLoadingAudience();
        const contentCards: MetricCardConfig<EventMetricFilterType>[] = [];
        if (this.selectedEvent() && this.selectedPropertyKey() && !this.audienceDimFilters().length) {
            contentCards.push({
                id: 'property-breakdown',
                title: this.transloco.translate('events.breakdown.title'),
                icon: 'pi-list',
                data: this.breakdown(),
                exportContext: this.breakdownExportContext(),
                isLoading: this.isLoadingBreakdown(),
                isRowClickable: true,
                activeValue: this.selectedPropertyValue(),
                filterType: 'propertyValue'
            });
        }
        if (this.selectedEvent()) {
            contentCards.push({
                id: 'top-pages',
                title: this.transloco.translate('common.metrics.topPages'),
                icon: 'pi-file',
                data: audience?.top_pages ?? [],
                linkMode: 'path',
                siteDomain: this.activeSite()?.domain ?? null,
                isLoading: loading,
                isRowClickable: true,
                activeValue: this.activeDimensionFilterValue('path'),
                filterType: 'path'
            });
        }
        return [
            {
                id: 'content',
                label: this.transloco.translate('common.metricGroups.content'),
                icon: 'pi-file',
                cards: contentCards
            },
            {
                id: 'acquisition',
                label: this.transloco.translate('common.metricGroups.acquisition'),
                icon: 'pi-link',
                cards: [
                    {
                        id: 'sources',
                        title: this.transloco.translate('common.metrics.topSources'),
                        icon: 'pi-link',
                        data: audience?.top_referrers ?? [],
                        linkMode: 'url',
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('referrer'),
                        filterType: 'referrer'
                    }
                ]
            },
            {
                id: 'audience',
                label: this.transloco.translate('common.metricGroups.audience'),
                icon: 'pi-users',
                cards: [
                    {
                        id: 'devices',
                        title: this.transloco.translate('common.metrics.devices'),
                        icon: 'pi-mobile',
                        data: audience?.top_devices ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('device'),
                        filterType: 'device'
                    }
                ]
            },
            {
                id: 'location',
                label: this.transloco.translate('common.metricGroups.location'),
                icon: 'pi-map',
                cards: [
                    {
                        id: 'countries',
                        title: this.transloco.translate('common.metrics.countries'),
                        icon: 'pi-globe',
                        data: audience?.top_countries ?? [],
                        isLoading: loading,
                        showCountryFlags: true,
                        showCountryNames: true,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('country'),
                        filterType: 'country'
                    },
                    {
                        id: 'cities',
                        title: this.transloco.translate('common.metrics.cities'),
                        icon: 'pi-map-marker',
                        data: audience?.top_cities ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('city'),
                        filterType: 'city'
                    },
                    {
                        id: 'providers',
                        title: this.transloco.translate('common.metrics.providers'),
                        icon: 'pi-server',
                        data: audience?.top_providers ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('provider'),
                        filterType: 'provider'
                    },
                    {
                        id: 'asns',
                        title: this.transloco.translate('common.metrics.asns'),
                        icon: 'pi-sitemap',
                        data: audience?.top_asns ?? [],
                        isLoading: loading,
                        isRowClickable: true,
                        activeValue: this.activeDimensionFilterValue('asn'),
                        filterType: 'asn'
                    }
                ]
            }
        ];
    });

    constructor() {
        // Load event names when site/range changes; reconcile selection
        effect((onCleanup) => {
            const site = this.activeSite();
            this.reportRange.selectedRange();
            this.realtimeRefreshKey();
            if (!site) return;
            const dates = this.getCurrentDateRange();
            if (!dates) return;
            this.namesRetry();
            const request = this.loadEventNames(site.id, dates.from, dates.to);
            onCleanup(() => request.unsubscribe());
        });

        // Load property keys when selected event or range changes; reconcile selection
        effect((onCleanup) => {
            const site = this.activeSite();
            const eventName = this.selectedEvent();
            this.reportRange.selectedRange();
            this.realtimeRefreshKey();
            if (!site || !eventName || this.routeFilters.invalid().length) {
                this.propertyKeys.set([]);
                untracked(() => {
                    this.selectedPropertyKey.set(null);
                    this.selectedPropertyValue.set(null);
                });
                return;
            }
            const dates = this.getCurrentDateRange();
            if (!dates) return;
            const request = this.loadPropertyKeys(site.id, dates.from, dates.to, eventName);
            onCleanup(() => request.unsubscribe());
        });

        // Reset property value filter when property key changes
        effect(() => {
            this.selectedPropertyKey();
            untracked(() => this.selectedPropertyValue.set(null));
        });

        // Load event timeseries (primary + comparison) when event/range/propertyFilter/dimFilter changes
        effect((onCleanup) => {
            const site = this.activeSite();
            const eventName = this.selectedEvent();
            const propKey = this.selectedPropertyKey();
            const propValue = this.selectedPropertyValue();
            const dimFilters = this.audienceDimFilters();
            this.realtimeRefreshKey();
            this.seriesRetry();

            const dates = this.getCurrentDateRange();
            if (!site || !eventName || !dates || this.routeFilters.invalid().length) {
                this.clearSeries();
                return;
            }

            const filterKey = propKey && propValue ? propKey : undefined;
            const filterVal = propKey && propValue ? propValue : undefined;
            const request = this.loadEventTimeseries(site.id, dates.from, dates.to, eventName, filterKey, filterVal, dimFilters);
            onCleanup(() => request.unsubscribe());
        });

        // Load breakdown when event/propertyKey/range changes
        effect((onCleanup) => {
            const site = this.activeSite();
            const eventName = this.selectedEvent();
            const propertyKey = this.selectedPropertyKey();
            this.reportRange.selectedRange();
            this.realtimeRefreshKey();
            if (!site || !eventName || !propertyKey || this.audienceDimFilters().length || this.routeFilters.invalid().length) {
                this.breakdown.set([]);
                return;
            }
            const dates = this.getCurrentDateRange();
            if (!dates) return;
            const request = this.loadBreakdown(site.id, dates.from, dates.to, eventName, propertyKey);
            onCleanup(() => request.unsubscribe());
        });

        // Load audience panels when event/property filter/dimension filter/range changes
        effect((onCleanup) => {
            const site = this.activeSite();
            const eventName = this.selectedEvent();
            const propKey = this.selectedPropertyKey();
            const propValue = this.selectedPropertyValue();
            const dimFilters = this.audienceDimFilters();
            this.reportRange.selectedRange();
            this.realtimeRefreshKey();

            if (!site || !eventName || this.routeFilters.invalid().length) {
                this.audience.set(null);
                return;
            }
            const dates = this.getCurrentDateRange();
            if (!dates) return;

            const filterKey = propKey && propValue ? propKey : undefined;
            const filterVal = propKey && propValue ? propValue : undefined;
            const request = this.loadAudience(site.id, dates.from, dates.to, eventName, filterKey, filterVal, dimFilters);
            onCleanup(() => request.unsubscribe());
        });
        this.realtimeRefresh.registerSignalUntilDestroyed(this.destroyRef, {
            siteId: () => this.activeSite()?.id ?? null,
            kinds: REALTIME_EVENT_KINDS,
            enabled: () => !!this.activeSite() && !!this.getCurrentDateRange(),
            signal: this.realtimeRefreshKey,
            debounceMs: 700
        });
    }

    protected selectEvent(name: string | null) {
        this.selectedEvent.set(name);
        this.selectedPropertyKey.set(null);
        this.selectedPropertyValue.set(null);
    }

    protected clearAllFilters() {
        this.selectedPropertyValue.set(null);
        this.routeFilters.set([]);
    }

    protected togglePropertyValueFilter(value: string) {
        const current = this.selectedPropertyValue();
        this.selectedPropertyValue.set(current === value ? null : value);
    }

    protected toggleAudienceDimFilter(type: EventDimensionFilterType, item: MetricStat) {
        return this.routeFilters.set(toggleDimensionFilter(this.audienceDimFilters(), type, item.name));
    }

    protected onMetricCardClick(event: MetricCardGroupRowClick) {
        if (event.filterType === 'propertyValue') {
            this.togglePropertyValueFilter(event.metric.name);
            return;
        }
        if (!this.isEventDimensionFilterType(event.filterType)) return;
        return this.toggleAudienceDimFilter(event.filterType, event.metric);
    }

    protected activeDimensionFilterValue(type: EventDimensionFilterType): string | null {
        return this.audienceDimFilters().find((filter) => (filter.operator ?? 'eq') === 'eq' && filter.type === type)?.value ?? null;
    }

    private isEventDimensionFilterType(value: string): value is EventDimensionFilterType {
        return value === 'path' || value === 'referrer' || value === 'device' || value === 'country' || value === 'city' || value === 'provider' || value === 'asn';
    }

    protected getCurrentDateRange(): { from: string; to: string } | null {
        return this.reportRange.currentDateRange();
    }

    private namesWindow: string | null = null;

    private loadEventNames(siteId: string, from: string, to: string) {
        this.isLoadingNames.set(true);
        this.namesFailed.set(false);
        const windowKey = JSON.stringify([siteId, from, to]);
        if (this.namesWindow !== windowKey) {
            this.namesWindow = windowKey;
            this.eventNames.set([]);
            this.reportedEventNames.set(null);
        }
        return this.analyticsService
            .getEventNames(siteId, from, to)
            .pipe(
                catchError(() => {
                    this.eventNames.set([]);
                    this.reportedEventNames.set(null);
                    this.namesFailed.set(true);
                    return EMPTY;
                }),
                finalize(() => this.isLoadingNames.set(false))
            )
            .subscribe((names) => {
                this.reportedEventNames.set(names);
                const mergedNames = this.mergeAutomaticEventNames(names);
                this.eventNames.set(mergedNames);
                const currentSelection = untracked(this.selectedEvent);
                this.selectedEvent.set(currentSelection && mergedNames.includes(currentSelection) ? currentSelection : null);
            });
    }

    private mergeAutomaticEventNames(names: string[]): string[] {
        const automaticNames = AUTOMATIC_EVENT_NAMES.filter((name) => !names.includes(name));
        return [...automaticNames, ...names];
    }

    private loadPropertyKeys(siteId: string, from: string, to: string, eventName: string) {
        this.isLoadingKeys.set(true);
        return this.analyticsService
            .getEventPropertyKeys(siteId, from, to, eventName)
            .pipe(
                catchError(() => EMPTY),
                finalize(() => this.isLoadingKeys.set(false))
            )
            .subscribe((keys) => {
                this.propertyKeys.set(keys);
                const currentPropertyKey = untracked(this.selectedPropertyKey);
                this.selectedPropertyKey.set(currentPropertyKey && keys.includes(currentPropertyKey) ? currentPropertyKey : null);
            });
    }

    private loadBreakdown(siteId: string, from: string, to: string, eventName: string, propertyKey: string) {
        this.breakdown.set([]);
        this.isLoadingBreakdown.set(true);
        return this.analyticsService
            .getEventPropertyBreakdown(siteId, from, to, eventName, propertyKey)
            .pipe(
                catchError(() => EMPTY),
                finalize(() => this.isLoadingBreakdown.set(false))
            )
            .subscribe((data) => {
                this.breakdown.set(data);
                this.breakdownExportContext.set({ event_name: eventName, from, to });
            });
    }

    protected retryNames(): void {
        this.namesRetry.update((revision) => revision + 1);
    }

    protected retrySeries(): void {
        this.seriesRetry.update((revision) => revision + 1);
    }

    private clearSeries(): void {
        this.eventSeries.set([]);
        this.comparisonEventSeries.set([]);
        this.seriesRange.set(null);
        this.comparisonRange.set(null);
        this.seriesFailed.set(false);
    }

    private loadEventTimeseries(siteId: string, from: string, to: string, eventName: string, propertyKey?: string, propertyValue?: string, filters: EventDimensionFilter[] = []) {
        const scope = JSON.stringify([siteId, eventName, propertyKey, propertyValue, filters]);
        if (scope !== this.seriesScope) this.clearSeries();
        this.seriesScope = scope;
        this.isLoadingEventSeries.set(true);
        const comparison = previousPeriod(from, to, this.reportRange.selectedRange().value);
        return forkJoin({
            current: this.analyticsService.getEventTimeseries(siteId, from, to, eventName, propertyKey, propertyValue, filters),
            previous: this.analyticsService
                .getEventTimeseries(siteId, comparison.from, comparison.to, eventName, propertyKey, propertyValue, filters)
                .pipe(catchError((error) => (error instanceof HttpErrorResponse && (error.status === 401 || error.status === 403) ? throwError(() => error) : of(null))))
        })
            .pipe(
                throwIfEmpty(),
                finalize(() => this.isLoadingEventSeries.set(false))
            )
            .subscribe({
                next: ({ current, previous }) => {
                    this.seriesFailed.set(false);
                    this.eventSeries.set(current ?? []);
                    this.comparisonEventSeries.set(previous ?? []);
                    this.seriesRange.set({ from, to });
                    this.comparisonRange.set(previous ? comparison : null);
                },
                error: (error) => {
                    if (!isTransientReportError(error)) this.clearSeries();
                    this.seriesFailed.set(true);
                }
            });
    }

    private loadAudience(siteId: string, from: string, to: string, eventName: string, propertyKey?: string, propertyValue?: string, filters: EventDimensionFilter[] = []) {
        this.isLoadingAudience.set(true);
        return this.analyticsService
            .getEventAudience(siteId, from, to, eventName, propertyKey, propertyValue, filters)
            .pipe(finalize(() => this.isLoadingAudience.set(false)))
            .subscribe({
                next: (data) => {
                    this.audience.set(data);
                    this.audienceExportContext.set({ event_name: eventName, from, to });
                },
                error: () => this.audience.set(null)
            });
    }
}
