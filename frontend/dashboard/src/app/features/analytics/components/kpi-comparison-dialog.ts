import { ChangeDetectionStrategy, Component, computed, inject, input, signal } from '@angular/core';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { formatComparisonPeriod, previousPeriodKind, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { ComparisonPeriods } from './comparison-periods';
import { KPI_DELTA_FORMAT, type KpiComparisonCard, kpiDelta, kpiDeltaClass } from './kpi-comparison-metric';

@Component({
    selector: 'app-kpi-comparison-dialog',
    imports: [ComparisonPeriods, DialogShell, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: `
        <app-dialog-shell
            [title]="metric()?.label ?? ''"
            [visible]="open() && metric() !== null"
            (visibleChange)="$event || open.set(false)"
            (closed)="restoreFocus()"
            [secondaryLabel]="'common.actions.close' | transloco"
            [showPrimary]="false"
            width="32rem"
        >
            @if (metric(); as metric) {
                <div class="flex flex-col gap-3.5 text-sm" data-testid="kpi-comparison">
                    <app-comparison-periods [current]="currentPeriod()" [previous]="metric.previousPeriod" [currentValue]="metric.current" [previousValue]="metric.previous" />

                    <dl class="m-0 grid grid-cols-2 divide-x divide-[var(--p-content-border-color)] rounded-xl border border-[var(--p-content-border-color)] bg-[var(--p-content-background)]">
                        <div class="flex flex-col gap-1 px-3.5 py-3">
                            <dt class="text-xs font-medium text-[var(--p-text-muted-color)]">{{ 'comparison.absoluteChange' | transloco }}</dt>
                            <dd class="m-0 tabular-nums" [class]="metric.absolute === null ? 'text-sm font-medium text-[var(--p-text-muted-color)]' : 'text-base font-semibold text-[var(--p-text-color)]'">
                                {{ metric.absolute ?? ('comparison.unavailable' | transloco) }}
                            </dd>
                        </div>
                        <div class="flex flex-col gap-1 px-3.5 py-3">
                            <dt class="text-xs font-medium text-[var(--p-text-muted-color)]">{{ 'comparison.relativeChange' | transloco }}</dt>
                            <dd class="m-0 flex items-center tabular-nums">
                                @if (metric.relative !== null) {
                                    <span [class]="metric.deltaClass">{{ metric.relative }}</span>
                                } @else {
                                    <span class="text-sm font-medium text-[var(--p-text-muted-color)]">{{ 'comparison.unavailable' | transloco }}</span>
                                }
                            </dd>
                        </div>
                    </dl>

                    @if (metric.zeroBaseline) {
                        <div class="flex items-start gap-2 rounded-lg bg-[var(--p-content-hover-background)]/60 px-3 py-2 text-xs text-[var(--p-text-muted-color)]">
                            <i class="pi pi-info-circle mt-0.5 shrink-0 text-[var(--p-text-muted-color)]" aria-hidden="true"></i>
                            <p class="m-0 leading-relaxed">{{ 'comparison.zeroBaseline' | transloco }}</p>
                        </div>
                    }

                    @if (metric.exactPeriods.length) {
                        <details class="group rounded-xl border border-[var(--p-content-border-color)] bg-[var(--p-content-background)] px-3.5 py-2.5 text-xs text-[var(--p-text-muted-color)]">
                            <summary class="flex cursor-pointer list-none items-center justify-between gap-2 font-medium text-[var(--p-text-color)] select-none [&::-webkit-details-marker]:hidden">
                                <span>{{ 'comparison.exactTimes' | transloco }}</span>
                                <i class="pi pi-chevron-down text-[0.7rem] text-[var(--p-text-muted-color)] transition-transform group-open:rotate-180" aria-hidden="true"></i>
                            </summary>
                            <dl class="m-0 mt-2.5 grid gap-1.5 border-t border-[var(--p-content-border-color)] pt-2.5">
                                @for (entry of metric.exactPeriods; track entry.label) {
                                    <div class="flex flex-col gap-0.5 sm:flex-row sm:items-baseline sm:justify-between sm:gap-3">
                                        <dt class="font-medium text-[var(--p-text-color)]">{{ entry.label | transloco }}</dt>
                                        <dd class="m-0 tabular-nums text-[var(--p-text-muted-color)]">{{ entry.exact }}</dd>
                                    </div>
                                }
                            </dl>
                            @if (metric.previousPeriodKind) {
                                <p class="m-0 mt-2 leading-relaxed text-[var(--p-text-muted-color)]">{{ periodNotes[metric.previousPeriodKind] | transloco }}</p>
                            }
                        </details>
                    }
                </div>
            }
        </app-dialog-shell>
    `
})
export class KpiComparisonDialog {
    protected readonly periodNotes = { contiguous: 'comparison.sameElapsedTime', yesterday: 'comparison.sameTimeYesterday', calendar: 'comparison.previousCalendar' } as const;
    cards = input.required<readonly KpiComparisonCard[]>();
    currentPeriod = input.required<ComparisonPeriod | null>();

    private readonly activeLanguage = injectActiveLang();
    private readonly transloco = inject(TranslocoService);
    private readonly selection = signal<{ id: string; trigger: HTMLButtonElement } | null>(null);
    protected readonly open = signal(false);

    protected readonly metric = computed(() => {
        const currentPeriod = this.currentPeriod();
        const card = this.cards().find(({ id }) => id === this.selection()?.id);
        if (!currentPeriod || !card || typeof card.value !== 'number' || !Number.isFinite(card.value)) return null;
        const locale = localeForLanguage(this.activeLanguage());
        const previous = card.previous;
        const previousPeriod = previous?.period ?? null;
        const delta = kpiDelta(card);
        const kind = previousPeriodKind(currentPeriod, previousPeriod);
        const exactPeriods = [
            { label: 'comparison.currentPeriod', period: currentPeriod },
            { label: previousPeriod && !kind ? 'comparison.baseline' : 'comparison.previousPeriod', period: previousPeriod }
        ]
            .filter((entry): entry is { label: string; period: ComparisonPeriod } => entry.period !== null)
            .map(({ label, period }) => ({ label, exact: formatComparisonPeriod(period, locale) }));
        return {
            label: card.label,
            current: this.formatValue(card, card.value, locale),
            previous: previous ? this.formatValue(card, previous.value, locale) : null,
            previousPeriod,
            absolute: previous ? this.formatValue(card, card.value - previous.value, locale, true) : null,
            relative: delta === null ? null : new Intl.NumberFormat(locale, KPI_DELTA_FORMAT).format(delta / 100),
            deltaClass: kpiDeltaClass(delta, card.invertDelta ?? false),
            zeroBaseline: previous?.value === 0,
            exactPeriods,
            previousPeriodKind: kind
        };
    });

    show(id: string, trigger: HTMLButtonElement): void {
        this.selection.set({ id, trigger });
        this.open.set(true);
    }

    protected restoreFocus(): void {
        const trigger = this.selection()?.trigger;
        if (trigger?.isConnected) trigger.focus({ preventScroll: true });
        this.open.set(false);
        this.selection.set(null);
    }

    private formatValue(card: KpiComparisonCard, value: number, locale: string, difference = false): string {
        const signDisplay = difference ? 'exceptZero' : 'auto';
        if (card.duration) {
            if (difference) {
                return new Intl.NumberFormat(locale, { style: 'unit', unit: 'second', unitDisplay: 'short', signDisplay, maximumFractionDigits: 1 }).format(value);
            }
            const wholeSeconds = Math.floor(value);
            const minutes = Math.floor(wholeSeconds / 60);
            const seconds = wholeSeconds % 60;
            return this.transloco.translate(minutes > 0 ? 'common.durationMinutesSeconds' : 'common.durationSeconds', { minutes, seconds });
        }
        if (card.suffix === '%' && !difference) {
            return new Intl.NumberFormat(locale, { ...card.format, style: 'percent' }).format(value / 100);
        }
        const formatted = new Intl.NumberFormat(locale, { ...card.format, signDisplay }).format(value);
        return card.suffix === '%' ? this.transloco.translate('comparison.percentagePoints', { value: formatted }) : `${card.prefix ?? ''}${formatted}${card.suffix ?? ''}`;
    }
}
