import { DEFAULT_RANGE_OPTIONS, resolveDateRange, type DateRange, type RangeOption, type RangeValue } from '@components/range-toolbar/range-options';

const intraday = new Set<RangeValue>(['30m', '1h', '6h', '24h']);
const pacific = new Intl.DateTimeFormat('sv-SE', { timeZone: 'America/Los_Angeles' });
export const SEARCH_CONSOLE_RANGES = DEFAULT_RANGE_OPTIONS.filter(({ value }) => !intraday.has(value));

export function isSearchConsolePreset(value?: RangeValue): boolean {
    return !!value && value !== 'custom' && !intraday.has(value);
}

// Read the dates the user picked, regardless of their UTC offset or time of day.
export function searchConsoleDates(dates?: Date[] | null): DateRange | null {
    if (dates?.length !== 2 || !dates[0] || !dates[1] || !(dates[0] <= dates[1])) return null;
    const label = (date: Date) => {
        const day = new Date(0);
        day.setUTCFullYear(date.getFullYear(), date.getMonth(), date.getDate());
        return day.toISOString().slice(0, 10);
    };
    return { from: label(dates[0]), to: label(dates[1]) };
}

// The legacy API accepts instants and compares their UTC dates inclusively.
// Midnight UTC carries Google's Pacific date label independently of the browser's DST.
export function searchConsoleRange(range: RangeOption, custom: Date[] | null, now = new Date()): DateRange | null {
    const midnight = (date: string) => date + 'T00:00:00.000Z';
    if (range.value === 'custom') {
        const dates = searchConsoleDates(custom);
        return dates && { from: midnight(dates.from), to: midnight(dates.to) };
    }

    const to = midnight(pacific.format(now));
    if (intraday.has(range.value)) {
        // A dashboard interval can cross Pacific midnight. Include the dates it touches.
        const interval = resolveDateRange(range, null, now)!;
        return { from: midnight(pacific.format(new Date(interval.from))), to };
    }

    // Calendar arithmetic on UTC labels keeps a skipped local midnight from
    // extending a completed week or month into the next one.
    const today = new Date(to);
    const year = today.getUTCFullYear();
    const month = today.getUTCMonth();
    const day = today.getUTCDate();
    const monday = day - ((today.getUTCDay() + 6) % 7);
    const date = (y: number, m: number, d: number) => new Date(Date.UTC(y, m, d)).toISOString();
    switch (range.value) {
        case 'today':
            return { from: to, to };
        case 'yesterday': {
            const yesterday = date(year, month, day - 1);
            return { from: yesterday, to: yesterday };
        }
        case 'thisWeek':
            return { from: date(year, month, monday), to };
        case 'lastWeek':
            return { from: date(year, month, monday - 7), to: date(year, month, monday - 1) };
        case 'thisMonth':
            return { from: date(year, month, 1), to };
        case 'lastMonth':
            return { from: date(year, month - 1, 1), to: date(year, month, 0) };
        case 'thisYear':
            return { from: date(year, 0, 1), to };
        case '1y': {
            const lastDay = new Date(Date.UTC(year - 1, month + 1, 0)).getUTCDate();
            return { from: date(year - 1, month, Math.min(day, lastDay) + 1), to };
        }
        default:
            if (!range.value.endsWith('d')) return null;
            return { from: date(year, month, day - parseInt(range.value, 10) + 1), to };
    }
}
