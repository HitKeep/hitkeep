import { reportFilterParams, type FilterRule } from '@core/analytics/filter-rules';
import { HttpClient } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, inject, input, linkedSignal, output } from '@angular/core';
import { NgTemplateOutlet } from '@angular/common';
import { rxResource } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { CardModule } from '@openng/optimus-ui/card';
import { SelectModule } from '@openng/optimus-ui/select';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { AppTable, AppTableCell, type AppTableColumn } from '@components/table/table';
import { SiteFavicon } from '@features/sites/components/site-favicon';
import { tableFilterPillClass } from '@core/analytics/filter-utils';
import { CompactDurationPipe } from '@core/i18n/compact-duration.pipe';
import { injectActiveLang } from '@core/i18n/active-lang';
import { formatCompactDuration, localeForLanguage } from '@core/i18n/duration-format';
import { type ReportWindow, reportWindowBounds } from '@components/range-toolbar/range-options';
import type { GoalStats } from '@models/analytics.types';
import { refreshWhenIdle } from '@services/realtime-refresh-coordinator.service';

interface JourneyScope {
    siteId: string;
    window: ReportWindow;
    filters: FilterRule<string>[];
    subject: { kind: 'goal' | 'funnel'; id: string } | null;
}

interface Journey {
    entry_source: string;
    landing_path: string;
    next_path: string | null;
    sessions: number;
    completions: number;
    conversion_rate: number;
    median_duration_seconds?: number | null;
}

interface JourneyRow extends Journey {
    id: string;
}

@Component({
    selector: 'app-entry-journeys-card',
    imports: [FormsModule, NgTemplateOutlet, CardModule, CompactDurationPipe, SelectModule, SiteFavicon, AppTable, AppTableCell, TranslocoPipe],
    templateUrl: './entry-journeys-card.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class EntryJourneysCard {
    readonly scope = input.required<JourneyScope>();
    readonly goals = input.required<GoalStats[]>();
    readonly framed = input(true);
    readonly filter = output<{ type: 'entry_source' | 'path'; value: string }>();
    readonly refreshKey = input(0);
    readonly goalRefreshKey = input(0);

    protected readonly goal = linkedSignal({ source: () => this.scope().siteId, computation: () => '' });
    private readonly http = inject(HttpClient);
    private readonly transloco = inject(TranslocoService);
    protected readonly lang = injectActiveLang();

    protected readonly counts = computed(() => new Intl.NumberFormat(localeForLanguage(this.lang())));

    protected sourceDomain(source: string | null | undefined): string | null {
        const trimmed = source?.trim() ?? '';
        if (!trimmed || trimmed.toLowerCase() === 'direct' || trimmed.toLowerCase() === '(direct)' || /\s/.test(trimmed)) return null;
        try {
            const host = new URL(trimmed.includes('://') ? trimmed : `https://${trimmed}`).hostname;
            return host.includes('.') ? host : null;
        } catch {
            return null;
        }
    }
    protected readonly percent = computed(() => new Intl.NumberFormat(localeForLanguage(this.lang()), { style: 'percent', maximumFractionDigits: 1 }));

    protected readonly goalOptions = computed(() => {
        this.lang();
        return [{ label: this.transloco.translate('dashboard.journeys.none'), value: '' }, ...this.goals().map((item) => ({ label: item.name, value: item.goal_id }))];
    });

    protected readonly columns = computed<AppTableColumn<JourneyRow>[]>(() => {
        const hasGoal = Boolean(this.goal());
        return [
            { field: 'entry_source', headerKey: 'dashboard.journeys.source', frozen: true },
            { field: 'landing_path', headerKey: 'dashboard.journeys.landing' },
            { field: 'sessions', headerKey: 'dashboard.journeys.sessions', type: 'number', align: 'end', filterable: false },
            hasGoal
                ? { field: 'completions', headerKey: 'dashboard.journeys.completions', type: 'number', align: 'end', filterable: false }
                : {
                      field: 'next_path',
                      headerKey: 'dashboard.journeys.next',
                      exportValue: (row) => row.next_path ?? this.transloco.translate('dashboard.journeys.exit')
                  },
            {
                field: 'conversion_rate',
                headerKey: hasGoal ? 'common.kpis.conversionRate' : 'dashboard.journeys.sessionShare',
                type: 'number',
                align: 'end',
                filterable: false,
                exportValue: (row) => this.percent().format(row.conversion_rate / 100)
            },
            {
                field: 'median_duration_seconds',
                headerKey: 'dashboard.journeys.medianTime',
                type: 'number',
                align: 'end',
                filterable: false,
                exportValue: (row) => (row.median_duration_seconds == null ? '—' : formatCompactDuration(row.median_duration_seconds, this.lang()))
            }
        ];
    });

    protected readonly report = rxResource({
        params: () => ({ scope: this.scope(), goal: this.goal() }),
        stream: ({ params: { scope, goal } }) =>
            this.http.get<{ rows: Journey[] }>(`/api/sites/${scope.siteId}/entry-journeys`, {
                params: reportFilterParams(scope.filters).appendAll({
                    ...reportWindowBounds(scope.window),
                    ...(goal ? { goal_id: goal } : {}),
                    ...(scope.subject ? { [scope.subject.kind === 'goal' ? 'cohort_goal_id' : 'funnel_id']: scope.subject.id } : {})
                })
            })
    });

    constructor() {
        let lastTraffic = 0;
        const changes = computed(() => this.refreshKey() + this.goalRefreshKey());
        refreshWhenIdle(
            changes,
            () => this.report.isLoading(),
            () => {
                const traffic = this.refreshKey();
                if (traffic !== lastTraffic || this.goal()) this.report.reload();
                lastTraffic = traffic;
            }
        );
    }

    protected readonly rows = computed<JourneyRow[]>(() => {
        if (!this.report.hasValue()) return [];
        return this.report.value().rows.map((row) => ({
            ...row,
            id: `${row.entry_source}\u0000${row.landing_path}\u0000${row.next_path ?? ''}`
        }));
    });

    protected readonly isRowSelected = (row: JourneyRow): boolean => this.isFilterActive('entry_source', row.entry_source) || this.isFilterActive('path', row.landing_path);

    protected onRowSelect(row: JourneyRow): void {
        this.filter.emit({ type: 'entry_source', value: row.entry_source });
    }

    protected emitCellFilter(event: Event, type: 'entry_source' | 'path', value: string): void {
        event.stopPropagation();
        this.filter.emit({ type, value });
    }

    protected isFilterActive(type: 'entry_source' | 'path', value: string | null): boolean {
        return Boolean(value) && this.scope().filters.some((item) => item.type === type && (item.operator ?? 'eq') === 'eq' && item.value === value);
    }

    protected filterButtonClass(type: 'entry_source' | 'path', value: string | null): string {
        return tableFilterPillClass(this.isFilterActive(type, value), '-mx-2 -my-0.5');
    }
}
