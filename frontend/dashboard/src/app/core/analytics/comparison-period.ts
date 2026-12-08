export interface ComparisonPeriod {
    from: string;
    to: string;
}

export type ComparisonMode = 'previous' | 'same_weekday' | 'custom';

export interface ComparisonSelection {
    mode: ComparisonMode;
    customCompareDates: Date[] | null;
}

function shiftCalendarDays(from: string, to: string, days: number): ComparisonPeriod {
    function shift(iso: string): string {
        const date = new Date(iso);
        date.setDate(date.getDate() + days);
        return date.toISOString();
    }
    return { from: shift(from), to: shift(to) };
}

export function sameWeekdayLastWeek(from: string, to: string): ComparisonPeriod {
    return shiftCalendarDays(from, to, -7);
}

export function resolveComparison(period: ComparisonPeriod, selection: ComparisonSelection, today: boolean): ComparisonPeriod {
    if (selection.mode === 'same_weekday') return sameWeekdayLastWeek(period.from, period.to);
    const dates = selection.customCompareDates;
    if (selection.mode !== 'custom' || !dates?.[0]) return previousPeriod(period.from, period.to, today);
    const start = new Date(dates[0]);
    const end = new Date(dates[1] ?? start);
    start.setHours(0, 0, 0, 0);
    end.setHours(23, 59, 59, 999);
    if (today && end.toDateString() === start.toDateString()) {
        const elapsed = new Date(period.to);
        end.setHours(elapsed.getHours(), elapsed.getMinutes(), elapsed.getSeconds(), elapsed.getMilliseconds());
    }
    return { from: start.toISOString(), to: end.toISOString() };
}

/** Both endpoints are inclusive. Resolve calendar presets before calling this. */
export function previousPeriod(from: string, to: string, today = false): ComparisonPeriod {
    if (today) return shiftCalendarDays(from, to, -1);
    const start = Date.parse(from);
    const duration = Date.parse(to) - start;
    const end = start - 1;
    return { from: new Date(end - duration).toISOString(), to: new Date(end).toISOString() };
}

export function previousPeriodKind(current: ComparisonPeriod | null, comparison: ComparisonPeriod | null): 'contiguous' | 'yesterday' | null {
    if (!current || !comparison) return null;
    const matches = (expected: ComparisonPeriod) => Date.parse(expected.from) === Date.parse(comparison.from) && Date.parse(expected.to) === Date.parse(comparison.to);
    if (matches(previousPeriod(current.from, current.to))) return 'contiguous';
    if (new Date(current.from).toDateString() === new Date(current.to).toDateString() && matches(previousPeriod(current.from, current.to, true))) return 'yesterday';
    return null;
}

export function isPreviousPeriod(current: ComparisonPeriod | null, comparison: ComparisonPeriod | null): boolean {
    return previousPeriodKind(current, comparison) !== null;
}

export function isIntradayPeriod(period: ComparisonPeriod | null): boolean {
    return !!period && Date.parse(period.to) - Date.parse(period.from) < 48 * 60 * 60 * 1000;
}

export function formatCompactComparisonPeriod(period: ComparisonPeriod, locale: string, timeZone?: string): string {
    const from = new Date(period.from);
    const to = new Date(period.to);
    const dateOptions = { timeZone, year: 'numeric', month: 'short', day: 'numeric' } as const;
    const dates = new Intl.DateTimeFormat(locale, dateOptions);
    // At an inclusive calendar boundary, the adjacent millisecond belongs to a different local date, even across DST.
    if (dates.format(from) !== dates.format(from.getTime() - 1) && dates.format(to) !== dates.format(to.getTime() + 1)) {
        return dates.formatRange(from, to);
    }

    const minutes = new Intl.DateTimeFormat(locale, { ...dateOptions, hour: '2-digit', minute: '2-digit' });
    if (from.getTime() !== to.getTime() && dates.format(from) === dates.format(to)) {
        const offset = new Intl.DateTimeFormat(locale, { timeZone, timeZoneName: 'shortOffset' });
        if (offset.format(from) !== offset.format(to) || minutes.format(from) === minutes.format(to)) return formatComparisonPeriod(period, locale, timeZone);
    }
    return minutes.formatRange(from, to);
}

export function formatComparisonPeriod(period: ComparisonPeriod, locale: string, timeZone?: string): string {
    const from = new Date(period.from);
    const to = new Date(period.to);
    const fractionalSecondDigits = from.getMilliseconds() || to.getMilliseconds() ? 3 : undefined;
    const formatter = new Intl.DateTimeFormat(locale, {
        timeZone,
        year: 'numeric',
        month: 'short',
        day: 'numeric',
        hour: '2-digit',
        minute: '2-digit',
        second: '2-digit',
        fractionalSecondDigits,
        timeZoneName: 'shortOffset'
    });
    // Formatting endpoints separately preserves both offsets when clocks change.
    return `${formatter.format(from)} – ${formatter.format(to)}`;
}
