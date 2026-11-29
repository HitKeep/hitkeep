import { ChangeDetectionStrategy, Component, computed, effect, inject, input, output, signal } from '@angular/core';
import { FormControl, FormsModule, NgModel, ReactiveFormsModule } from '@angular/forms';
import { compatForm } from '@angular/forms/signals/compat';
import { PromotionPriceDisplay } from '@components/promotion-price/promotion-price';
import { BillingPromotionService } from '@services/billing-promotion.service';
import { RouterLink } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { DatePickerModule } from '@openng/optimus-ui/datepicker';
import { Popover, PopoverModule } from '@openng/optimus-ui/popover';
import { RadioButtonModule } from '@openng/optimus-ui/radiobutton';
import { SelectModule } from '@openng/optimus-ui/select';
import { SelectButtonModule } from '@openng/optimus-ui/selectbutton';
import { TooltipModule } from '@openng/optimus-ui/tooltip';
import { formatCompactComparisonPeriod, previousPeriod, sameWeekdayLastWeek, type ComparisonMode, type ComparisonSelection } from '@core/analytics/comparison-period';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';
import { resolveDateRange, type RangeOption, type RangeValue } from './range-options';
import { translateRangeLabel, translateRangeShortLabel } from './range-labels';

export { DEFAULT_RANGE_OPTIONS, DEFAULT_RANGE_VALUE, findLinkedPreset, isShortRange, resolveDateRange, selectDefaultRange } from './range-options';
export { translateRangeLabel, translateRangeShortLabel } from './range-labels';
export type { DateRange, RangeOption, RangeValue } from './range-options';

export interface RangeSelectEvent {
    value: RangeOption;
    customRange?: Date[] | null;
}

interface ToolbarRangeOption extends RangeOption {
    label: string;
    shortLabel: string;
    quick: boolean;
}

const VISIBLE_PRESET_ORDER: readonly RangeValue[] = ['today', 'yesterday', '24h', '7d', '28d'];
const VISIBLE_PRESET_VALUES = new Set<RangeValue>(VISIBLE_PRESET_ORDER);

@Component({
    selector: 'app-range-toolbar',
    imports: [PromotionPriceDisplay, FormsModule, ReactiveFormsModule, RouterLink, DatePickerModule, PopoverModule, RadioButtonModule, ButtonModule, SelectButtonModule, SelectModule, TooltipModule, TranslocoPipe],
    templateUrl: './range-toolbar.html',
    styleUrl: './range-toolbar.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class RangeToolbar {
    private readonly transloco = inject(TranslocoService);
    private readonly localeService = inject(TranslocoLocaleService);
    private readonly activeLanguage = injectActiveLang();
    protected readonly campaign = inject(BillingPromotionService);
    private readonly bootstrap = inject(DashboardBootstrapService);
    private readonly share = inject(ShareService);
    private readonly teamService = inject(TeamService);

    timeRanges = input.required<RangeOption[]>();
    selectedRange = input.required<RangeOption>();
    customRangeDates = input<Date[] | null>(null);
    readonly showComparison = input(false);
    readonly comparison = input<ComparisonSelection>({ mode: 'previous', customCompareDates: null });
    readonly comparisonChange = output<ComparisonSelection>();
    protected readonly draftMode = signal<ComparisonMode>('previous');
    protected readonly draftDates = signal<Date[] | null>(null);
    protected readonly currentPeriodPreview = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        const current = resolveDateRange(this.selectedRange(), this.customRangeDates());
        return current ? formatCompactComparisonPeriod(current, locale) : null;
    });
    protected readonly comparisonModeOptions = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        const current = resolveDateRange(this.selectedRange(), this.customRangeDates());
        const draft = this.draftDates()?.filter(Boolean) ?? [];
        let customPreview: string | null = null;
        if (draft[0]) {
            const start = new Date(draft[0]);
            const end = new Date(draft[1] ?? draft[0]);
            start.setHours(0, 0, 0, 0);
            end.setHours(23, 59, 59, 999);
            customPreview = formatCompactComparisonPeriod({ from: start.toISOString(), to: end.toISOString() }, locale);
        }
        return [
            {
                mode: 'previous' as const,
                labelKey: 'comparison.previousPeriod',
                preview: current ? formatCompactComparisonPeriod(previousPeriod(current.from, current.to), locale) : null
            },
            {
                mode: 'same_weekday' as const,
                labelKey: 'comparison.same_weekday',
                preview: current ? formatCompactComparisonPeriod(sameWeekdayLastWeek(current.from, current.to), locale) : null
            },
            {
                mode: 'custom' as const,
                labelKey: 'comparison.custom',
                preview: customPreview
            }
        ];
    });
    protected readonly comparisonLabel = computed(() => {
        this.activeLanguage();
        const { mode, customCompareDates } = this.comparison();
        if (mode === 'same_weekday') return this.transloco.translate('comparison.same_weekday');
        if (mode === 'custom' && customCompareDates?.[0]) {
            const dates = new Intl.DateTimeFormat(this.localeService.getLocale(), { month: 'short', day: 'numeric' });
            return this.transloco.translate('comparison.vsLabel') + ' ' + dates.formatRange(customCompareDates[0], customCompareDates[1] ?? customCompareDates[0]);
        }
        return this.transloco.translate('comparison.compare');
    });

    protected editComparison(event: Event, popover: Popover): void {
        this.draftMode.set(this.comparison().mode);
        this.draftDates.set(this.comparison().customCompareDates);
        popover.toggle(event);
    }

    protected cancelComparison(popover: Popover): void {
        this.draftMode.set(this.comparison().mode);
        this.draftDates.set(this.comparison().customCompareDates);
        popover.hide();
    }

    protected applyComparison(popover: Popover, mode = this.draftMode()): void {
        const customCompareDates = mode === 'custom' ? (this.draftDates()?.filter(Boolean) ?? null) : null;
        if (mode === 'custom' && !customCompareDates?.length) return;
        this.comparisonChange.emit({ mode, customCompareDates });
        popover.hide();
    }

    loading = input<boolean>(false);

    selectedRangeChange = output<RangeOption>();
    customRangeDatesChange = output<Date[] | null>();
    rangeChange = output<RangeSelectEvent>();
    refresh = output<void>();

    private readonly rangeModel = signal({
        customStart: new FormControl<Date | null>(null),
        customEnd: new FormControl<Date | null>(null)
    });
    protected readonly rangeForm = compatForm(this.rangeModel);
    protected readonly translatedTimeRanges = computed(() => {
        this.activeLanguage();
        return this.timeRanges().map((option) => ({
            ...option,
            label: option.label ?? this.defaultLabel(option.value),
            shortLabel: this.shortLabel(option.value),
            quick: VISIBLE_PRESET_VALUES.has(option.value)
        })) satisfies ToolbarRangeOption[];
    });
    protected readonly visiblePresetRanges = computed(() => {
        const byValue = new Map(this.translatedTimeRanges().map((option) => [option.value, option]));
        return VISIBLE_PRESET_ORDER.map((value) => byValue.get(value)).filter((option): option is ToolbarRangeOption => option !== undefined);
    });
    protected readonly customOption = computed(() => this.translatedTimeRanges().find((option) => option.value === 'custom'));
    protected readonly customRangeSummary = computed(() => {
        this.activeLanguage();
        if (!this.isCustomActive()) {
            return null;
        }

        const dates = this.customRangeDates();
        if (!dates || !dates[0] || !dates[1]) {
            return null;
        }

        const from = this.localeService.localizeDate(dates[0], undefined, {
            month: 'short',
            day: 'numeric',
            hour: '2-digit',
            minute: '2-digit'
        });
        const to = this.localeService.localizeDate(dates[1], undefined, {
            month: 'short',
            day: 'numeric',
            hour: '2-digit',
            minute: '2-digit'
        });

        return this.transloco.translate('common.timeRanges.customRangeSummary', { start: from, end: to });
    });
    protected readonly customButtonLabel = computed(() => {
        this.activeLanguage();
        return this.transloco.translate('common.timeRanges.customShort');
    });
    protected readonly allRangesLabel = computed(() => {
        this.activeLanguage();
        return this.transloco.translate('common.timeRanges.allRanges');
    });
    protected readonly searchRangesLabel = computed(() => {
        this.activeLanguage();
        return this.transloco.translate('common.timeRanges.searchRanges');
    });
    protected readonly datePickerHourFormat = computed<'12' | '24'>(() => {
        this.activeLanguage();
        return this.uses12HourClock(this.localeService.getLocale()) ? '12' : '24';
    });
    protected readonly customRangeSelection = computed(() => {
        const start = this.rangeForm.customStart().value();
        const end = this.rangeForm.customEnd().value();
        if (!start) return null;
        if (end) return end >= start ? [start, end] : null;
        if (!this.showComparison()) return null;
        const from = new Date(start),
            to = new Date(start);
        from.setHours(0, 0, 0, 0);
        to.setHours(23, 59, 59, 999);
        return [from, to];
    });
    protected readonly isCustomActive = computed(() => this.selectedRange().value === 'custom');

    // Custom opens the editor on every activation, even when its dates are already applied.
    protected readonly dropdownPreset = computed(() => (this.isCustomActive() ? null : this.selectedRange().value));
    protected readonly isDropdownPresetActive = computed(() => !this.isCustomActive() && !VISIBLE_PRESET_VALUES.has(this.selectedRange().value));

    /** Free-plan retention cap in days when the selected range reaches past it, else null. */
    protected readonly retentionHintDays = computed(() => {
        const team = this.teamService.activeTeam();
        const retentionDays = team?.entitlements?.max_retention_days ?? 0;
        if (!this.bootstrap.cloudHosted() || this.share.isShareMode() || team?.plan?.code !== 'free' || retentionDays <= 0) {
            return null;
        }

        const range = resolveDateRange(this.selectedRange(), this.customRangeDates());
        if (!range) {
            return null;
        }

        const retainedFrom = new Date();
        retainedFrom.setDate(retainedFrom.getDate() - retentionDays);
        return new Date(range.from).getTime() < retainedFrom.getTime() ? retentionDays : null;
    });

    constructor() {
        effect(() => {
            const dates = this.customRangeDates();
            this.rangeForm
                .customStart()
                .control()
                .setValue(dates?.[0] ?? null, { emitEvent: false });
            this.rangeForm
                .customEnd()
                .control()
                .setValue(dates?.[1] ?? null, { emitEvent: false });
        });
    }

    protected selectPresetValue(value: RangeValue) {
        const option = this.translatedTimeRanges().find((range) => range.value === value);
        if (!option || value === 'custom' || this.selectedRange().value === value) {
            return;
        }
        this.selectedRangeChange.emit(option);
        this.rangeChange.emit({ value: option });
    }

    protected selectDropdownRange(value: RangeValue, event: Event | undefined, model: NgModel, popover: Popover, anchor: HTMLElement) {
        if (value === 'custom' && this.customOption()) {
            model.control.setValue(this.dropdownPreset());
            popover.show(event, anchor);
            return;
        }
        this.selectPresetValue(value);
    }

    protected toggleCustomRange(event: Event, popover: Popover) {
        popover.toggle(event);
    }

    protected applyCustomRange(popover: Popover) {
        const selected = this.customOption();
        const customRange = this.customRangeSelection();
        if (!selected || !customRange) return;
        this.customRangeDatesChange.emit(customRange);
        this.selectedRangeChange.emit(selected);
        this.rangeChange.emit({ value: selected, customRange });
        popover.hide();
    }

    protected cancelCustomRange(popover: Popover) {
        const dates = this.customRangeDates();
        this.rangeForm
            .customStart()
            .control()
            .setValue(dates?.[0] ?? null, { emitEvent: false });
        this.rangeForm
            .customEnd()
            .control()
            .setValue(dates?.[1] ?? null, { emitEvent: false });
        popover.hide();
    }

    protected isPresetActive(value: string) {
        return this.selectedRange().value === value;
    }

    private defaultLabel(value: RangeValue): string {
        return translateRangeLabel(this.transloco, value);
    }

    private shortLabel(value: RangeValue): string {
        return translateRangeShortLabel(this.transloco, value);
    }

    private uses12HourClock(locale: string): boolean {
        return new Intl.DateTimeFormat(locale, { hour: 'numeric' }).resolvedOptions().hour12 ?? false;
    }
}
