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
import { formatCompactComparisonPeriod, resolveComparison, type ComparisonMode, type ComparisonSelection } from '@core/analytics/comparison-period';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';
import { resolveDateRange, type RangeOption, type RangeValue } from './range-options';
import { translateRangeLabel, translateRangeShortLabel } from './range-labels';

export { DEFAULT_RANGE_OPTIONS, DEFAULT_RANGE_VALUE, findLinkedPreset, resolveDateRange, selectDefaultRange } from './range-options';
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
    readonly dateOnly = input(false);
    readonly calendarHint = input<string>();
    readonly showComparison = input(false);
    readonly comparison = input<ComparisonSelection>({ mode: 'previous', customCompareDates: null });
    readonly comparisonChange = output<ComparisonSelection>();
    protected readonly draftMode = signal<ComparisonMode>('previous');
    protected readonly draftDates = signal<Date[] | null>(null);
    private readonly comparisonOpenedAt = signal(new Date());
    private readonly previewRange = computed(() => resolveDateRange(this.selectedRange(), this.customRangeDates(), this.comparisonOpenedAt()));
    protected readonly currentPeriodPreview = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        const current = this.previewRange();
        return current ? formatCompactComparisonPeriod(current, locale) : null;
    });
    protected readonly comparisonModeOptions = computed(() => {
        const locale = localeForLanguage(this.activeLanguage());
        const current = this.previewRange();
        const draft = this.draftDates()?.filter(Boolean) ?? [];
        const preset = this.selectedRange().value;
        const preview = (mode: ComparisonMode) => (current ? formatCompactComparisonPeriod(resolveComparison(current, { mode, customCompareDates: draft }, preset), locale) : null);
        return [
            { mode: 'previous' as const, labelKey: 'comparison.previousPeriod', preview: preview('previous') },
            { mode: 'same_weekday' as const, labelKey: 'comparison.same_weekday', preview: preview('same_weekday') },
            { mode: 'custom' as const, labelKey: 'comparison.custom', preview: draft[0] ? preview('custom') : null }
        ];
    });
    protected readonly comparisonLabel = computed(() => {
        this.activeLanguage();
        const { mode, customCompareDates } = this.comparison();
        if (mode === 'same_weekday') return this.transloco.translate('comparison.same_weekday');
        if (mode === 'custom' && customCompareDates?.[0]) {
            const dates = new Intl.DateTimeFormat(this.localeService.getLocale(), { year: 'numeric', month: 'short', day: 'numeric' });
            return this.transloco.translate('comparison.vsLabel') + ' ' + dates.formatRange(customCompareDates[0], customCompareDates[1] ?? customCompareDates[0]);
        }
        return this.transloco.translate('comparison.compare');
    });

    protected editComparison(event: Event, popover: Popover): void {
        this.comparisonOpenedAt.set(new Date());
        this.draftMode.set(this.comparison().mode);
        this.draftDates.set(this.comparison().customCompareDates);
        popover.toggle(event);
    }

    protected cancelComparison(popover: Popover): void {
        this.draftMode.set(this.comparison().mode);
        this.draftDates.set(this.comparison().customCompareDates);
        popover.hide();
        popover.target?.focus();
    }

    protected applyComparison(popover: Popover, mode = this.draftMode()): void {
        const customCompareDates = mode === 'custom' ? (this.draftDates()?.filter(Boolean) ?? null) : null;
        if (mode === 'custom' && !customCompareDates?.length) return;
        this.comparisonChange.emit({ mode, customCompareDates });
        popover.hide();
        popover.target?.focus();
    }

    loading = input<boolean>(false);

    selectedRangeChange = output<RangeOption>();
    customRangeDatesChange = output<Date[] | null>();
    rangeChange = output<RangeSelectEvent>();
    refresh = output<void>();

    private customRangeTrigger?: HTMLElement;
    protected readonly calendarSpace = signal<number | null>(null);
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

        const locale = this.localeService.getLocale();
        if (this.dateOnly()) return new Intl.DateTimeFormat(locale, { year: 'numeric', month: 'short', day: 'numeric' }).formatRange(dates[0], dates[1]);
        return formatCompactComparisonPeriod({ from: dates[0].toISOString(), to: dates[1].toISOString() }, locale);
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
        if (this.dateOnly()) return [start, start];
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
        effect(() => this.restoreCustomRange());
    }

    private restoreCustomRange(): void {
        const dates = this.customRangeDates();
        const { customStart, customEnd } = this.rangeModel();
        // compatForm tracks valueChanges to keep Apply in sync with the date pickers.
        customStart.setValue(dates?.[0] ?? null);
        customEnd.setValue(dates?.[1] ?? null);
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
            this.restoreCustomRange();
            popover.show(event, anchor);
            return;
        }
        this.selectPresetValue(value);
    }

    protected toggleCustomRange(event: Event, popover: Popover) {
        this.restoreCustomRange();
        popover.toggle(event);
    }

    protected applyCustomRange(popover: Popover) {
        const selected = this.customOption();
        const customRange = this.customRangeSelection();
        if (!selected || !customRange) return;
        this.customRangeDatesChange.emit(customRange);
        this.selectedRangeChange.emit(selected);
        this.rangeChange.emit({ value: selected, customRange });
        this.closeCustomRange(popover);
    }

    protected cancelCustomRange(popover: Popover) {
        this.restoreCustomRange();
        this.closeCustomRange(popover);
    }

    protected focusCustomRange(popover: Popover, title: HTMLElement): void {
        // Optimus clears the anchor before onHide. The preset dropdown anchors to the whole range group.
        const target: HTMLElement | undefined = popover.target;
        this.customRangeTrigger = target?.querySelector<HTMLElement>('[role="combobox"]') ?? target;
        title.focus();
    }

    protected measureCalendarSpace(event: Event): void {
        if (!(event.target instanceof HTMLInputElement)) return;
        // Optimus places the panel above or below the field. It overlaps the field if neither side fits.
        const { top, bottom } = event.target.getBoundingClientRect();
        this.calendarSpace.set(Math.max(top, window.innerHeight - bottom));
    }

    protected onCustomRangeHide(editor: HTMLElement): void {
        // A scroll or zoom can dismiss the editor while focus is still inside.
        if (editor.contains(editor.ownerDocument.activeElement)) this.customRangeTrigger?.focus({ preventScroll: true });
        this.customRangeTrigger = undefined;
    }

    private closeCustomRange(popover: Popover): void {
        popover.hide();
        this.customRangeTrigger?.focus();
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
