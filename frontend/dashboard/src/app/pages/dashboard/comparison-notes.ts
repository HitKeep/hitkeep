import { ChangeDetectionStrategy, Component, computed, inject, input } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { formatCompactComparisonPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { AnnotationStrip } from '@features/annotations/annotation-strip';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import type { Annotation } from '@models/analytics.types';
import { AccessService } from '@services/access.service';
import { TeamService } from '@services/team.service';

interface Periods {
    siteId: string;
    current: ComparisonPeriod;
    baseline: ComparisonPeriod;
}

@Component({
    selector: 'app-dashboard-comparison-notes',
    imports: [AnnotationStrip, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'block min-w-0' },
    template: `
        @if (summary(); as notes) {
            <details class="group mb-4 min-w-0 rounded-lg border border-surface bg-[var(--p-content-background)]">
                <summary class="flex min-h-11 cursor-pointer list-none items-start gap-2 rounded-lg px-3 py-2.5 text-sm focus-visible:outline-2 focus-visible:outline-primary [&::-webkit-details-marker]:hidden">
                    <i class="pi pi-bookmark mt-0.5 shrink-0 text-muted-color" aria-hidden="true"></i>
                    <span class="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-4 gap-y-1 wrap-anywhere">
                        <span class="font-medium">{{ 'comparison.reviewSiteNotes' | transloco }}</span>
                        @for (period of notes.periods; track period.label) {
                            <span class="min-w-0 text-xs text-muted-color"> {{ period.label | transloco }} <span class="font-medium tabular-nums">{{ period.dates }}</span> </span>
                        }
                    </span>
                    <i class="pi pi-chevron-down mt-1 shrink-0 text-xs text-muted-color group-open:rotate-180" aria-hidden="true"></i>
                </summary>
                <app-annotation-strip class="block min-w-0 px-3 pb-3" [annotations]="notes.items" granularity="hour" (selected)="open($event)" />
            </details>
        }
    `,
    styles: `
        /* Keep the chart's note controls usable on narrow screens, including timed ranges. */
        :host ::ng-deep app-annotation-strip .annotation-chip {
            max-width: min(100%, 18rem);
            min-height: 2.75rem;
        }
        :host ::ng-deep app-annotation-strip .annotation-chip .tabular-nums {
            max-width: 80%;
            overflow-wrap: anywhere;
            text-align: start;
        }
    `
})
export class DashboardComparisonNotes {
    readonly periods = input.required<Periods>();
    private readonly language = injectActiveLang();
    private readonly access = inject(AccessService);
    private readonly teams = inject(TeamService);
    private readonly notes = inject(SiteAnnotationsService);

    protected readonly summary = computed(() => {
        const { siteId, current, baseline } = this.periods();
        // The chart owns loading. The timeline has no active site on shares or embeds.
        if (this.teams.isSwitching() || this.notes.siteId() !== siteId || !this.access.canSite(siteId, SITE_CAPABILITIES.view)) return null;
        const annotations = this.notes.annotations();
        if (!Array.isArray(annotations) || !annotations.length) return null;

        const windows = [
            { label: 'comparison.currentPeriod', from: Date.parse(current.from), to: Date.parse(current.to) },
            { label: 'comparison.baseline', from: Date.parse(baseline.from), to: Date.parse(baseline.to) }
        ].sort((a, b) => a.from - b.from);
        if (windows.some(({ from, to }) => !Number.isFinite(from) || !Number.isFinite(to) || from > to)) return null;

        // Both endpoints are inclusive. A custom comparison can also be later
        // than the current period, overlap it or have no intervening time.
        const [first, second] = windows;
        if (second.from > first.to + 1) windows.splice(1, 0, { label: 'comparison.betweenPeriods', from: first.to + 1, to: second.from - 1 });

        const end = Math.max(first.to, second.to);
        const matches = annotations
            .filter((note) => note?.site_id === siteId)
            .map((note) => {
                const from = Date.parse(note.starts_at);
                return { note, from, to: note.ends_at == null ? from : Date.parse(note.ends_at) };
            })
            .filter(({ from, to }) => from <= to && from <= end && to >= first.from)
            .sort((a, b) => a.from - b.from);
        if (!matches.length) return null;

        const locale = localeForLanguage(this.language());
        const periods = windows
            .filter((window) => matches.some(({ from, to }) => from <= window.to && to >= window.from))
            .map(({ label, from, to }) => ({ label, dates: formatCompactComparisonPeriod({ from: new Date(from).toISOString(), to: new Date(to).toISOString() }, locale) }));
        return { items: matches.map(({ note }) => note), periods };
    });

    protected open(note: Annotation): void {
        if (this.summary()?.items.includes(note)) this.notes.openExisting(note, 'hour');
    }
}
