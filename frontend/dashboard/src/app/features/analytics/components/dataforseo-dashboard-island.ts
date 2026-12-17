import { ChangeDetectionStrategy, Component, computed, effect, inject, input, output, signal } from '@angular/core';
import { RouterLink } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoDecimalPipe } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { TagModule } from '@openng/optimus-ui/tag';
import { first, Subscription } from 'rxjs';
import { buildSparkline, citedUrlPath, type DataForSEOSparkline } from '@core/analytics/dataforseo-ui.utils';
import { DataForSEOCitationSnapshot, DataForSEOCitedPromptRow, DataForSEOKeywordVolumeRow, DataForSEOService } from '@services/dataforseo.service';

interface PromptDisplayRow {
    prompt: DataForSEOCitedPromptRow;
    path: string | null;
}

interface KeywordDisplayRow {
    item: DataForSEOKeywordVolumeRow;
    sparkline: DataForSEOSparkline | null;
}

@Component({
    selector: 'app-dataforseo-dashboard-island',
    imports: [RouterLink, TranslocoPipe, TranslocoDecimalPipe, ButtonModule, TagModule],
    templateUrl: './dataforseo-dashboard-island.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class DataForSEODashboardIsland {
    readonly siteId = input.required<string>();
    readonly activePath = input<string | null>(null);
    readonly framed = input(true);
    readonly section = input<'all' | 'citations' | 'queries'>('all');
    readonly connected = input(false);
    readonly pathSelected = output<string>();
    readonly hasDataChange = output<boolean>();

    private readonly api = inject(DataForSEOService);
    private readonly snapshots = signal<DataForSEOCitationSnapshot[]>([]);
    private readonly prompts = signal<DataForSEOCitedPromptRow[]>([]);
    private readonly keywords = signal<DataForSEOKeywordVolumeRow[]>([]);

    protected readonly showCitations = computed(() => this.section() === 'all' || this.section() === 'citations');
    protected readonly showQueries = computed(() => this.section() === 'all' || this.section() === 'queries');

    protected readonly latestCitations = computed<DataForSEOCitationSnapshot[]>(() => {
        const byPlatform = new Map<'google' | 'chat_gpt', DataForSEOCitationSnapshot>();
        for (const row of this.snapshots()) {
            if (!byPlatform.has(row.platform)) byPlatform.set(row.platform, row);
        }
        return Array.from(byPlatform.values());
    });

    protected readonly visiblePrompts = computed<PromptDisplayRow[]>(() => {
        const pathFilter = this.activePath();
        const mapped = this.prompts().map((prompt) => ({ prompt, path: citedUrlPath(prompt.cited_url) }));
        const filtered = pathFilter ? mapped.filter((entry) => entry.path === pathFilter) : mapped;
        return filtered.slice(0, this.section() === 'citations' ? 4 : 3);
    });

    protected readonly topKeywords = computed<KeywordDisplayRow[]>(() => {
        const seen = new Set<string>();
        const rows: KeywordDisplayRow[] = [];
        const limit = this.section() === 'queries' ? 5 : 3;
        for (const item of [...this.keywords()].sort((a, b) => b.ai_search_volume - a.ai_search_volume)) {
            const key = item.keyword.toLowerCase();
            if (seen.has(key)) continue;
            seen.add(key);
            rows.push({ item, sparkline: buildSparkline(item.monthly) });
            if (rows.length >= limit) break;
        }
        return rows;
    });

    protected readonly hasCitationsData = computed(() => this.latestCitations().length > 0 || this.prompts().length > 0);
    protected readonly hasQueriesData = computed(() => this.topKeywords().length > 0);
    protected readonly hasData = computed(() => {
        switch (this.section()) {
            case 'citations':
                return this.hasCitationsData();
            case 'queries':
                return this.hasQueriesData();
            default:
                return this.hasCitationsData() || this.hasQueriesData();
        }
    });
    protected readonly visible = computed(() => this.hasData() || this.connected());

    constructor() {
        effect(() => {
            this.hasDataChange.emit(this.hasData());
        });
        effect((onCleanup) => {
            const id = this.siteId();
            const mode = this.section();
            this.snapshots.set([]);
            this.prompts.set([]);
            this.keywords.set([]);
            if (!id) return;
            const subs = new Subscription();
            if (mode === 'all' || mode === 'citations') {
                subs.add(
                    this.api
                        .listCitations(id, 10)
                        .pipe(first())
                        .subscribe({
                            next: ({ snapshots }) => {
                                if (this.siteId() === id) this.snapshots.set(snapshots);
                            },
                            error: () => {
                                if (this.siteId() === id) this.snapshots.set([]);
                            }
                        })
                );
                subs.add(
                    this.api
                        .listPrompts(id, 20)
                        .pipe(first())
                        .subscribe({
                            next: (rows) => {
                                if (this.siteId() === id) this.prompts.set(rows);
                            },
                            error: () => {
                                if (this.siteId() === id) this.prompts.set([]);
                            }
                        })
                );
            }
            if (mode === 'all' || mode === 'queries') {
                subs.add(
                    this.api
                        .listKeywordVolumes(id, 20)
                        .pipe(first())
                        .subscribe({
                            next: (rows) => {
                                if (this.siteId() === id) this.keywords.set(rows);
                            },
                            error: () => {
                                if (this.siteId() === id) this.keywords.set([]);
                            }
                        })
                );
            }
            onCleanup(() => subs.unsubscribe());
        });
    }
}
