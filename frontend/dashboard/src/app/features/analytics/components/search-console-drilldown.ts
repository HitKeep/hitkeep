import { ChangeDetectionStrategy, Component, computed, effect, inject, input, linkedSignal, output, signal, untracked, viewChild, TemplateRef, WritableSignal } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { RouterLink } from '@angular/router';
import { map, Observable, Subscription, timeout } from 'rxjs';
import { injectSearchConsoleMapping, injectSearchConsoleScope, scopeRejected, syncFailureKey } from '@services/search-console-state';
import { encodeFilter } from '@core/analytics/filter-rules';
import { isSearchConsolePreset } from '@core/analytics/search-console-calendar';
import type { DateRange, RangeValue } from '@components/range-toolbar/range-options';
import { RelativeDateTime } from '@components/relative-date-time/relative-date-time';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';

import { MetricStat } from '@models/analytics.types';
import { GoogleSearchConsoleService, SearchConsoleDimensionRow, SearchConsoleMetricPoint, SearchConsoleOverview, SearchConsoleReportFilters } from '@services/google-search-console.service';
import { KPI_ONE_DECIMAL_FORMAT, KPI_PERCENT_FORMAT, KpiCard } from './kpi-card';
import { MetricCardGroup, MetricCardGroupTab } from './metric-card-group';
import { SeriesChart, SeriesChartPoint, SeriesDefinition } from './series-chart';

type Panel = 'overview' | 'series' | 'queries' | 'pages' | 'countries' | 'devices';

interface KpiCardData {
    label: string;
    value: string | number;
    format?: Intl.NumberFormatOptions;
    suffix?: string;
}

const DAY_MS = 86_400_000;
// Custom dates can come from a link. Bound the daily grid independently of
// the requested interval, without clipping totals or joining distant points.
const MAX_TREND_DAYS = 3660;

function dayStart(value: string | null | undefined): number | null {
    if (!value || !/^\d{4}-\d{2}-\d{2}(?:T|$)/.test(value)) return null;
    const label = value.slice(0, 10);
    const time = Date.parse(label);
    return Number.isFinite(time) && new Date(time).toISOString().slice(0, 10) === label ? time : null;
}

function dailyPoints(rows: SearchConsoleMetricPoint[], from: string | null, to: string | null): SeriesChartPoint[] | null {
    if (!rows.length) return [];
    const start = dayStart(from);
    const end = dayStart(to);
    if (start === null || end === null || end < start) return null;
    const length = (end - start) / DAY_MS + 1;
    if (length > MAX_TREND_DAYS) return null;

    const points = Array.from({ length }, (_, index): SeriesChartPoint => ({
        time: new Date(start + index * DAY_MS).toISOString().slice(0, 10),
        clicks: null,
        impressions: null
    }));
    for (const row of rows) {
        const day = dayStart(row.date);
        if (day === null || day < start || day > end) continue;
        const point = points[(day - start) / DAY_MS];
        point['clicks'] = row.clicks;
        point['impressions'] = row.impressions;
    }
    return points;
}

// The shared path list rebuilds every link on one HTTPS origin. Use it only
// when that reproduces every original URL, otherwise keep full text labels.
function matchesSitePage(value: string, origin: string): boolean {
    if (!value.startsWith(origin + '/') || !URL.canParse(value)) return false;
    const url = new URL(value);
    return url.origin === origin && url.href === value;
}

const SEARCH_CONSOLE_ALPHA3_TO_ALPHA2 = new Map(
    [
        'abw:AW',
        'afg:AF',
        'ago:AO',
        'aia:AI',
        'ala:AX',
        'alb:AL',
        'and:AD',
        'are:AE',
        'arg:AR',
        'arm:AM',
        'asm:AS',
        'ata:AQ',
        'atf:TF',
        'atg:AG',
        'aus:AU',
        'aut:AT',
        'aze:AZ',
        'bdi:BI',
        'bel:BE',
        'ben:BJ',
        'bes:BQ',
        'bfa:BF',
        'bgd:BD',
        'bgr:BG',
        'bhr:BH',
        'bhs:BS',
        'bih:BA',
        'blm:BL',
        'blr:BY',
        'blz:BZ',
        'bmu:BM',
        'bol:BO',
        'bra:BR',
        'brb:BB',
        'brn:BN',
        'btn:BT',
        'bvt:BV',
        'bwa:BW',
        'can:CA',
        'cck:CC',
        'caf:CF',
        'civ:CI',
        'cmr:CM',
        'cod:CD',
        'cog:CG',
        'cok:CK',
        'che:CH',
        'chl:CL',
        'chn:CN',
        'col:CO',
        'com:KM',
        'cpv:CV',
        'cri:CR',
        'cub:CU',
        'cuw:CW',
        'cxr:CX',
        'cym:KY',
        'cyp:CY',
        'cze:CZ',
        'deu:DE',
        'dji:DJ',
        'dma:DM',
        'dnk:DK',
        'dom:DO',
        'dza:DZ',
        'ecu:EC',
        'egy:EG',
        'eri:ER',
        'esh:EH',
        'esp:ES',
        'est:EE',
        'eth:ET',
        'fin:FI',
        'fji:FJ',
        'flk:FK',
        'fra:FR',
        'fro:FO',
        'fsm:FM',
        'gab:GA',
        'gbr:GB',
        'geo:GE',
        'ggy:GG',
        'gha:GH',
        'gib:GI',
        'gin:GN',
        'glp:GP',
        'gmb:GM',
        'gnb:GW',
        'gnq:GQ',
        'grc:GR',
        'grd:GD',
        'grl:GL',
        'gtm:GT',
        'guf:GF',
        'gum:GU',
        'guy:GY',
        'hkg:HK',
        'hmd:HM',
        'hnd:HN',
        'hrv:HR',
        'hti:HT',
        'hun:HU',
        'idn:ID',
        'imn:IM',
        'ind:IN',
        'iot:IO',
        'irl:IE',
        'irn:IR',
        'irq:IQ',
        'isl:IS',
        'isr:IL',
        'ita:IT',
        'jam:JM',
        'jey:JE',
        'jor:JO',
        'jpn:JP',
        'kaz:KZ',
        'ken:KE',
        'kgz:KG',
        'khm:KH',
        'kir:KI',
        'kna:KN',
        'kor:KR',
        'kwt:KW',
        'lao:LA',
        'lbn:LB',
        'lbr:LR',
        'lby:LY',
        'lca:LC',
        'lie:LI',
        'lka:LK',
        'lso:LS',
        'ltu:LT',
        'lux:LU',
        'lva:LV',
        'mac:MO',
        'maf:MF',
        'mar:MA',
        'mco:MC',
        'mda:MD',
        'mdg:MG',
        'mdv:MV',
        'mex:MX',
        'mhl:MH',
        'mkd:MK',
        'mli:ML',
        'mlt:MT',
        'mmr:MM',
        'mne:ME',
        'mng:MN',
        'mnp:MP',
        'moz:MZ',
        'mrt:MR',
        'msr:MS',
        'mtq:MQ',
        'mus:MU',
        'mwi:MW',
        'mys:MY',
        'myt:YT',
        'nam:NA',
        'ncl:NC',
        'ner:NE',
        'nfk:NF',
        'nga:NG',
        'nic:NI',
        'niu:NU',
        'nld:NL',
        'nor:NO',
        'npl:NP',
        'nru:NR',
        'nzl:NZ',
        'omn:OM',
        'pak:PK',
        'pan:PA',
        'pcn:PN',
        'per:PE',
        'phl:PH',
        'plw:PW',
        'png:PG',
        'pol:PL',
        'pri:PR',
        'prk:KP',
        'prt:PT',
        'pry:PY',
        'pse:PS',
        'pyf:PF',
        'qat:QA',
        'reu:RE',
        'rou:RO',
        'rwa:RW',
        'rus:RU',
        'sau:SA',
        'sdn:SD',
        'sen:SN',
        'sgp:SG',
        'sgs:GS',
        'shn:SH',
        'sjm:SJ',
        'slb:SB',
        'sle:SL',
        'slv:SV',
        'smr:SM',
        'som:SO',
        'spm:PM',
        'srb:RS',
        'ssd:SS',
        'stp:ST',
        'sur:SR',
        'svk:SK',
        'svn:SI',
        'swe:SE',
        'swz:SZ',
        'sxm:SX',
        'syc:SC',
        'syr:SY',
        'tca:TC',
        'tcd:TD',
        'tgo:TG',
        'tha:TH',
        'tjk:TJ',
        'tkl:TK',
        'tkm:TM',
        'tls:TL',
        'ton:TO',
        'tto:TT',
        'tun:TN',
        'tur:TR',
        'tuv:TV',
        'twn:TW',
        'tza:TZ',
        'uga:UG',
        'ukr:UA',
        'umi:UM',
        'ury:UY',
        'usa:US',
        'uzb:UZ',
        'vat:VA',
        'vct:VC',
        'ven:VE',
        'vgb:VG',
        'vir:VI',
        'vnm:VN',
        'vut:VU',
        'wlf:WF',
        'wsm:WS',
        'yem:YE',
        'zaf:ZA',
        'zmb:ZM',
        'zwe:ZW'
    ].map((entry) => {
        const [alpha3, alpha2] = entry.split(':');
        return [alpha3, alpha2] as const;
    })
);

@Component({
    selector: 'app-search-console-drilldown',
    imports: [RelativeDateTime, RouterLink, ButtonModule, CardModule, MessageModule, TagModule, TranslocoPipe, KpiCard, MetricCardGroup, SeriesChart],
    templateUrl: './search-console-drilldown.html',
    styleUrl: './search-console-drilldown.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SearchConsoleDrilldown {
    private readonly service = inject(GoogleSearchConsoleService);
    private readonly transloco = inject(TranslocoService);
    private readonly activeLanguage = toSignal(this.transloco.langChanges$, { initialValue: this.transloco.getActiveLang() });

    readonly compact = input(false);
    readonly active = input(true);
    readonly preset = input<RangeValue>();
    readonly from = input<string | null>(null);
    readonly to = input<string | null>(null);
    readonly path = input<string | null>(null);
    readonly country = input<string | null>(null);
    readonly device = input<string | null>(null);
    readonly shareMode = input(false);
    readonly refreshKey = input(0);
    readonly zoomed = input(false);
    readonly rangeZoom = output<DateRange>();
    readonly zoomReset = output<void>();
    // Use the actual rendered chart to keep reset available even on an empty or failed read.
    readonly trend = viewChild(SeriesChart);
    private readonly access = injectSearchConsoleScope();
    protected readonly scope = computed(() => (this.shareMode() ? null : this.access()));
    private readonly filters = computed<SearchConsoleReportFilters>(() => ({
        from: this.from() ?? undefined,
        to: this.to() ?? undefined,
        path: this.path(),
        country: this.country(),
        device: this.device()
    }));
    private readonly refresh = computed(() => ({ filters: this.filters(), refresh: this.refreshKey() }));
    private readonly state = injectSearchConsoleMapping(
        this.scope,
        this.refresh,
        computed(() => !this.compact()),
        this.active
    );
    protected readonly mapping = this.state.mapping;
    protected readonly validated = this.state.validated;
    protected readonly reportLink = computed(() => {
        const preset = this.preset();
        const { from, to, path, country, device } = this.filters();
        const filter = Object.entries({ path, country, device }).flatMap(([type, value]) => (value ? [encodeFilter({ type, value })] : []));
        // Calendar links must survive being opened in a different browser time zone.
        return { tab: 'performance', ...(isSearchConsolePreset(preset) ? { range: preset } : { from: from?.slice(0, 10), to: to?.slice(0, 10) }), filter };
    });
    protected readonly mappingError = this.state.error;
    protected readonly pending = this.state.pending;
    protected readonly pendingLabel = computed(() => (this.mapping()?.sync_status ? 'searchConsole.states.pending' : 'searchConsole.states.waiting'));
    protected readonly filterNotice = computed(() => {
        if (!this.visible()) return '';
        this.activeLanguage();
        const hints: string[] = [];
        const path = this.path()?.trim();
        if (this.mapping()?.property_uri?.toLowerCase().startsWith('sc-domain:') && (path || !this.compact())) {
            hints.push(this.transloco.translate(path ? 'searchConsole.states.domainPath' : 'searchConsole.states.domain'));
        }
        if (path && (this.country()?.trim() || this.device()?.trim())) {
            hints.push(this.transloco.translate('searchConsole.states.compound'));
        }
        return hints.join(' ');
    });
    protected readonly syncError = computed(() => syncFailureKey(this.mapping()?.sync_status));
    protected readonly setupCanManage = computed(() => this.scope()?.manageTeam || (this.scope()?.manageSite && this.mapping()?.can_manage));
    protected readonly visible = computed(() => this.mapping()?.mapped === true);
    protected readonly setupVisible = computed(() => this.mapping()?.mapped === false);
    protected readonly importedRange = computed(() => {
        const sync = this.mapping()?.sync_status;
        const from = dayStart(sync?.imported_start_date);
        const to = dayStart(sync?.imported_end_date);
        if (from === null || to === null || from > to) return '';
        return new Intl.DateTimeFormat(this.activeLanguage(), { dateStyle: 'medium', timeZone: 'UTC' }).formatRange(new Date(from), new Date(to));
    });
    protected readonly summaryMetrics = computed(() => {
        const overview = this.measuredOverview();
        if (!overview) return [];
        const number = new Intl.NumberFormat(this.activeLanguage());
        return [
            { label: 'searchConsole.kpis.clicks', value: number.format(overview.clicks) },
            { label: 'searchConsole.kpis.impressions', value: number.format(overview.impressions) }
        ];
    });

    // Refreshes and sync status changes keep the last good result for each
    // widget. A new scope, mapping revision or filter starts with no values.
    private readonly property = computed(() => {
        const mapping = this.mapping();
        return mapping?.mapped ? JSON.stringify([mapping.property_uri, mapping.mapping_revision, mapping.mapped_at, mapping.can_manage]) : null;
    });
    private readonly reportKey = computed(() => ({ scope: this.scope(), property: this.property(), filters: this.filters() }));
    protected readonly overview = this.panel<SearchConsoleOverview | null>(null);
    protected readonly series = this.panel<SearchConsoleMetricPoint[]>([]);
    private readonly queries = this.panel<SearchConsoleDimensionRow[]>([]);
    private readonly pages = this.panel<SearchConsoleDimensionRow[]>([]);
    private readonly countries = this.panel<SearchConsoleDimensionRow[]>([]);
    private readonly devices = this.panel<SearchConsoleDimensionRow[]>([]);
    private readonly waiting = signal<Panel[]>([]);
    protected readonly failures = this.panel<Panel[]>([]);
    protected readonly failedSections = computed(() => {
        const language = this.activeLanguage();
        const labels: Record<Panel, string> = {
            overview: 'nav.overview',
            series: 'searchConsole.sections.trend',
            queries: 'searchConsole.sections.topQueries',
            pages: 'searchConsole.sections.topPages',
            countries: 'searchConsole.sections.countries',
            devices: 'searchConsole.sections.devices'
        };
        return new Intl.ListFormat(language).format(this.failures().map((panel) => this.transloco.translate(labels[panel])));
    });
    private readonly unavailable = viewChild<TemplateRef<unknown>>('unavailable');
    readonly loading = computed(() => this.state.loading() || this.waiting().length > 0);
    protected readonly checkExport = this.state.checkExport;
    protected readonly exportable = computed(() => this.validated() && !!this.mapping()?.mapping_revision && !this.mappingError() && !this.loading() && !this.failures().length && !this.syncError());
    protected readonly exportContext = computed(() => ({
        property: this.mapping()?.property_uri,
        timezone: 'America/Los_Angeles',
        imported_from: this.mapping()?.sync_status?.imported_start_date,
        imported_to: this.mapping()?.sync_status?.imported_end_date,
        path: this.path(),
        device: this.device(),
        country: this.country()
    }));
    protected readonly exportCardContext = computed(() => ({ ...this.exportContext(), from: this.from(), to: this.to() }));

    private panel<T>(initial: T) {
        return linkedSignal({ source: this.reportKey, computation: (): T => initial });
    }

    protected panelLoading(panel: Panel): boolean {
        return this.waiting().includes(panel);
    }

    private widget(panel: Panel, rows: SearchConsoleDimensionRow[]) {
        return {
            showShare: false,
            isLoading: !rows.length && this.panelLoading(panel),
            body: !rows.length && this.failures().includes(panel) ? this.unavailable() : undefined
        };
    }

    protected readonly emptyReport = computed(() => {
        const overview = this.overview();
        return !this.loading() && !this.failures().length && !!overview && !overview.clicks && !overview.impressions && !this.series().length && !this.queries().length && !this.pages().length && !this.countries().length && !this.devices().length;
    });
    // The aggregate returns zero counts even when no rows matched. Only the
    // daily report uses the same slice and proves a measured all-zero result.
    // Never use a retained panel from an earlier refresh to confirm a zero.
    private readonly measuredOverview = computed(() => {
        const overview = this.overview();
        if (!overview || overview.clicks > 0 || overview.impressions > 0) return overview;
        if (this.compact() || this.panelLoading('series') || this.panelLoading('overview')) return null;
        if (this.failures().includes('series') || this.failures().includes('overview')) return null;
        const rows = this.series();
        return rows.length && rows.every((row) => row.clicks === 0 && row.impressions === 0) ? overview : null;
    });
    protected readonly kpiCards = computed<KpiCardData[]>(() => {
        this.activeLanguage();
        const overview = this.measuredOverview();
        return [
            {
                label: this.transloco.translate('searchConsole.kpis.clicks'),
                value: overview ? overview.clicks : '-'
            },
            {
                label: this.transloco.translate('searchConsole.kpis.impressions'),
                value: overview ? overview.impressions : '-'
            },
            {
                label: this.transloco.translate('searchConsole.kpis.ctr'),
                value: overview && overview.impressions > 0 ? overview.ctr * 100 : '-',
                format: KPI_PERCENT_FORMAT,
                suffix: '%'
            },
            {
                label: this.transloco.translate('searchConsole.kpis.position'),
                value: overview && overview.impressions > 0 && overview.average_position > 0 ? overview.average_position : '-',
                format: KPI_ONE_DECIMAL_FORMAT
            }
        ];
    });
    protected readonly chartData = computed(() => dailyPoints(this.series(), this.from(), this.to()));
    protected readonly chartPeriod = computed(() => {
        const points = this.chartData();
        if (!points?.length) return null;
        return { from: points[0].time + 'T00:00:00.000Z', to: points.at(-1)!.time + 'T23:59:59.999Z' };
    });
    protected readonly hasGaps = computed(() => this.chartData()?.some((point) => point['clicks'] === null));
    protected readonly chartSeries = computed<SeriesDefinition[]>(() => {
        this.activeLanguage();
        return [
            {
                key: 'clicks',
                label: this.transloco.translate('searchConsole.kpis.clicks'),
                color: '#2563eb'
            },
            {
                key: 'impressions',
                label: this.transloco.translate('searchConsole.kpis.impressions'),
                color: '#059669'
            }
        ];
    });
    protected readonly queryMetrics = computed<MetricStat[]>(() => this.rowsToMetricStats(this.queries()));
    private readonly pageList = computed(() => {
        const rows = this.pages();
        const domain = this.scope()?.site.domain;
        const origin = `https://${domain}`;
        if (domain && rows.every((row) => matchesSitePage(row.value, origin))) {
            return { data: this.rowsToMetricStats(rows, (value) => value.slice(origin.length)), linkMode: 'path' as const, siteDomain: domain };
        }
        return { data: this.rowsToMetricStats(rows) };
    });
    protected readonly countryMetrics = computed<MetricStat[]>(() => this.rowsToMetricStats(this.countries(), (value) => this.normalizeCountry(value)));
    protected readonly deviceMetrics = computed<MetricStat[]>(() => this.rowsToMetricStats(this.devices(), (value) => this.formatDevice(value)));
    protected readonly metricCardTabs = computed<MetricCardGroupTab[]>(() => {
        this.activeLanguage();
        const clicks = this.transloco.translate('searchConsole.kpis.clicks');
        return [
            {
                id: 'content',
                label: `${this.transloco.translate('common.metricGroups.content')} · ${clicks}`,
                icon: 'pi-file',
                cards: [
                    { id: 'queries', title: this.transloco.translate('searchConsole.sections.topQueries'), icon: 'pi-search', data: this.queryMetrics(), ...this.widget('queries', this.queries()) },
                    { id: 'pages', title: this.transloco.translate('searchConsole.sections.topPages'), icon: 'pi-file', ...this.pageList(), ...this.widget('pages', this.pages()) }
                ]
            },
            {
                id: 'audience',
                label: `${this.transloco.translate('common.metricGroups.audience')} · ${clicks}`,
                icon: 'pi-users',
                cards: [{ id: 'devices', title: this.transloco.translate('searchConsole.sections.devices'), icon: 'pi-mobile', data: this.deviceMetrics(), ...this.widget('devices', this.devices()) }]
            },
            {
                id: 'location',
                label: `${this.transloco.translate('common.metricGroups.location')} · ${clicks}`,
                icon: 'pi-map',
                cards: [
                    { id: 'countries', title: this.transloco.translate('searchConsole.sections.countries'), icon: 'pi-globe', data: this.countryMetrics(), ...this.widget('countries', this.countries()), showCountryFlags: true, showCountryNames: true }
                ]
            }
        ];
    });
    protected readonly contextTags = computed(() => {
        this.activeLanguage();
        const tags: string[] = [];
        const dateRange = this.dateRangeLabel();
        if (dateRange) {
            tags.push(dateRange);
        }
        const path = this.path();
        if (path) {
            tags.push(this.transloco.translate('common.filters.page', { value: path }));
        }
        const country = this.country();
        if (country) {
            tags.push(this.transloco.translate('common.filters.country', { value: this.countryDisplayName(this.normalizeCountry(country)) }));
        }
        const device = this.device();
        if (device) {
            tags.push(this.transloco.translate('common.filters.device', { value: this.formatDevice(device) }));
        }
        return tags;
    });

    private readonly reportVersion = computed(() => {
        const sync = this.mapping()?.sync_status;
        return JSON.stringify([sync?.state, sync?.last_success_at]);
    });

    constructor() {
        effect((cleanup) => {
            const key = this.reportKey();
            const compact = this.compact();
            this.reportVersion();
            this.refreshKey();
            if (!this.active() || !this.validated() || this.state.loading() || this.mappingError() || !key.scope || !key.property || !key.filters.from || !key.filters.to) {
                this.waiting.set([]);
                return;
            }
            const id = key.scope.site.id;
            const requests = new Subscription();
            cleanup(() => requests.unsubscribe());
            untracked(() => {
                const { filters } = key;
                const top = { ...filters, limit: 5 };
                this.waiting.set(compact ? ['overview'] : ['overview', 'series', 'queries', 'pages', 'countries', 'devices']);
                this.failures.set([]);
                const load = <T>(panel: Panel, source: Observable<T>, target: WritableSignal<T>) => {
                    if (requests.closed) return;
                    const settle = () => this.waiting.update((waiting) => waiting.filter((item) => item !== panel));
                    requests.add(
                        source.pipe(timeout(30000)).subscribe({
                            next: (value) => {
                                if (key !== this.reportKey()) return;
                                target.set(value);
                                settle();
                            },
                            error: (reason: unknown) => {
                                if (key !== this.reportKey()) return;
                                if (scopeRejected(reason)) {
                                    requests.unsubscribe();
                                    this.state.reject();
                                    return;
                                }
                                this.failures.update((items) => [...items, panel]);
                                settle();
                            }
                        })
                    );
                };
                load('overview', this.service.getOverview(id, filters), this.overview);
                if (compact) return;
                load('series', this.service.getSeries(id, filters).pipe(map((response) => response.series)), this.series);
                load('queries', this.service.getQueries(id, top).pipe(map((response) => response.rows)), this.queries);
                load('pages', this.service.getPages(id, top).pipe(map((response) => response.rows)), this.pages);
                load('countries', this.service.getBreakdown(id, 'country', top).pipe(map((response) => response.rows)), this.countries);
                load('devices', this.service.getBreakdown(id, 'device', top).pipe(map((response) => response.rows)), this.devices);
            });
        });
    }

    private rowsToMetricStats(rows: SearchConsoleDimensionRow[], label: (value: string) => string = (value) => value): MetricStat[] {
        return rows.map((row) => ({ name: label(row.value), value: row.clicks }));
    }

    private normalizeCountry(raw: string): string {
        const value = raw.trim();
        if (/^[a-z]{3}$/i.test(value)) {
            return SEARCH_CONSOLE_ALPHA3_TO_ALPHA2.get(value.toLowerCase()) ?? value.toUpperCase();
        }
        return value.toUpperCase();
    }

    private formatDevice(raw: string): string {
        const value = raw.trim().toLowerCase();
        if (!value) return raw;
        return `${value.charAt(0).toUpperCase()}${value.slice(1)}`;
    }

    protected readonly dateRangeLabel = computed(() => {
        const from = this.parseDate(this.from());
        const to = this.parseDate(this.to());
        if (!from || !to || from > to) return '';
        // Format the date labels carried at UTC midnight without shifting them again.
        const dates = new Intl.DateTimeFormat(this.activeLanguage(), { month: 'short', day: 'numeric', year: 'numeric', timeZone: 'UTC' });
        return this.transloco.translate('searchConsole.context.range', { value: dates.formatRange(from, to) });
    });

    private parseDate(value: string | null): Date | null {
        if (!value) return null;
        const parsed = new Date(value);
        return Number.isNaN(parsed.getTime()) ? null : parsed;
    }

    private countryDisplayName(value: string): string {
        const code = value.trim().toUpperCase();
        if (!/^[A-Z]{2}$/.test(code)) return value;
        try {
            const displayNames = new Intl.DisplayNames([this.activeLanguage()], { type: 'region' });
            return displayNames.of(code) ?? value;
        } catch {
            return value;
        }
    }
}
