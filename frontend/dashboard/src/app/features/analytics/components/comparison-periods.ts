import { ChangeDetectionStrategy, Component, computed, input } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { isPreviousPeriod, formatCompactComparisonPeriod, type ComparisonPeriod } from '@core/analytics/comparison-period';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';

@Component({
    selector: 'app-comparison-periods',
    changeDetection: ChangeDetectionStrategy.OnPush,
    imports: [TranslocoPipe],
    host: { class: 'block' },
    template: `
        <dl class="m-0 grid grid-cols-1 gap-3 sm:grid-cols-2">
            @for (entry of periods(); track entry.label; let isCurrent = $first) {
                <div class="flex flex-col justify-between gap-2 rounded-xl border border-[var(--p-content-border-color)] p-3.5" [class]="isCurrent ? 'bg-[var(--p-content-hover-background)]/50' : 'bg-[var(--p-content-background)]'">
                    <dt class="flex flex-col gap-0.5">
                        <span class="text-xs font-semibold text-[var(--p-text-muted-color)]">{{ entry.label | transloco }}</span>
                        @if (entry.compact) {
                            <span class="text-xs tabular-nums text-[var(--p-text-muted-color)]/85">{{ entry.compact }}</span>
                        }
                    </dt>
                    <dd class="m-0 tabular-nums tracking-tight" [class]="entry.value === null ? 'text-base font-medium text-[var(--p-text-muted-color)]' : 'text-2xl font-bold text-[var(--p-text-color)]'">
                        {{ entry.value ?? ('comparison.unavailable' | transloco) }}
                    </dd>
                </div>
            }
        </dl>
    `
})
export class ComparisonPeriods {
    readonly current = input<ComparisonPeriod | null>(null);
    readonly previous = input<ComparisonPeriod | null>(null);
    readonly currentValue = input<string | null>(null);
    readonly previousValue = input<string | null>(null);
    private readonly activeLanguage = injectActiveLang();

    protected readonly isPreviousPeriod = computed(() => isPreviousPeriod(this.current(), this.previous()));
    protected readonly periods = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        return [
            { label: 'comparison.currentPeriod', period: this.current(), value: this.currentValue() },
            { label: this.previous() && !this.isPreviousPeriod() ? 'comparison.baseline' : 'comparison.previousPeriod', period: this.previous(), value: this.previousValue() }
        ].map(({ label, period, value }) => ({
            label,
            value,
            compact: period ? formatCompactComparisonPeriod(period, locale) : null
        }));
    });
}
