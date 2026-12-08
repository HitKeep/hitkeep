import { ChangeDetectionStrategy, Component, computed, inject, input, output, viewChild } from '@angular/core';
import { FilterChipRow, type FilterChipItem, type FilterScopeChip } from '@components/filter-chip-row/filter-chip-row';
import { FilterRuleEditor } from '@components/filter-chip-row/filter-rule-editor';
import type { ReportWindow } from '@components/range-toolbar/range-options';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { encodeFilter, type FilterRule } from '@core/analytics/filter-rules';
import type { injectRouteFilters } from '@core/analytics/route-filters';
import { SiteService } from '@features/sites/services/site.service';
import { AccessService } from '@services/access.service';
import { EmbedService } from '@services/embed.service';
import { ShareService } from '@services/share.service';
import { SegmentPicker } from './segment-picker';

@Component({
    selector: 'app-report-filter-toolbar',
    imports: [FilterChipRow, FilterRuleEditor, SegmentPicker],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'flex min-w-0 flex-wrap items-center gap-2' },
    template: `
        @for (currentSite of [site()]; track currentSite?.id) {
            <app-filter-rule-editor [siteId]="currentSite?.id ?? null" [window]="window()" (applied)="apply($event)" />
            @if (currentSite && privateReport()) {
                <app-segment-picker class="min-w-0 max-w-full" [site]="currentSite.id" [editable]="editable()" [rules]="filters().rules()" (applied)="filters().set($event)" />
            }
        }
        <app-filter-chip-row [scopeChips]="scopeChips()" [chips]="editableChips()" (clearAll)="clearAll.emit()" />
    `
})
export class ReportFilterToolbar {
    readonly filters = input.required<ReturnType<typeof injectRouteFilters>>();
    readonly window = input.required<ReportWindow | null>();
    readonly chips = input.required<FilterChipItem[]>();
    readonly scopeChips = input<FilterScopeChip[]>([]);
    readonly clearAll = output<void>();
    protected readonly site = inject(SiteService).activeSite;
    private readonly share = inject(ShareService);
    private readonly embed = inject(EmbedService);
    private readonly access = inject(AccessService);
    protected readonly privateReport = computed(() => !this.share.isShareMode() && !this.embed.isEmbedMode());
    protected readonly editable = computed(() => !!this.site() && this.access.canSite(this.site()!.id, SITE_CAPABILITIES.manageSegments));
    readonly editor = viewChild.required(FilterRuleEditor);
    protected readonly editableChips = computed(() => this.chips().map((chip) => (chip.rule && !chip.edit ? { ...chip, edit: (event: MouseEvent) => this.editor().open(chip.rule, event) } : chip)));
    protected apply({ original, rule }: { original?: FilterRule; rule: FilterRule }) {
        const filters = this.filters();
        filters.set(original ? filters.rules().map((f) => (encodeFilter(f) === encodeFilter(original) ? rule : f)) : [...filters.rules(), rule]);
    }
}
