import type { Annotation } from '@models/analytics.types';
import type { AnnotationGranularity } from '@features/annotations/site-annotations.service';

export interface DateTimeInputs {
    date: string;
    time: string;
}

const pad = (value: number) => String(value).padStart(2, '0');

/**
 * Day buckets start at UTC midnight, so day notes are edited and shown as UTC
 * calendar days and land exactly on a bucket. Hour charts label buckets in
 * the reader's clock, so hour notes use local date and time.
 */
export function toDateTimeInputs(date: Date, granularity: AnnotationGranularity): DateTimeInputs {
    if (granularity === 'day') {
        return { date: date.toISOString().slice(0, 10), time: '' };
    }
    return {
        date: `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())}`,
        time: `${pad(date.getHours())}:${pad(date.getMinutes())}` + (date.getSeconds() ? `:${pad(date.getSeconds())}` : '')
    };
}

// RFC 3339 can carry more precision than Date. Pad trailing zeros so two
// representations of the same instant compare equally.
function fractionalNanoseconds(instant?: string): number {
    return Number((instant?.match(/\.(\d+)/)?.[1] ?? '').padEnd(9, '0'));
}

export function compareAnnotationTimes(left: string, right: string): number {
    return Date.parse(left) - Date.parse(right) || fractionalNanoseconds(left) - fractionalNanoseconds(right);
}

// The API has no day flag. Only a point or range entirely on UTC day boundaries
// can be a day note. A timed end makes the whole range editable in local time.
export function isUtcDay(date: Date, original?: string): boolean {
    return date.getTime() % 86_400_000 === 0 && fractionalNanoseconds(original) === 0;
}

/** Keep the stored precision and the correct occurrence of a repeated local hour. */
export function annotationTimestamp(inputs: DateTimeInputs, granularity: AnnotationGranularity, original?: string): string | null {
    const time = granularity === 'day' ? '' : inputs.time.replace(/^(\d\d:\d\d):00$/, '$1');
    if (!inputs.date || (granularity === 'hour' && !time)) return null;

    const matches = (date: Date) => {
        if (!Number.isFinite(date.getTime())) return false;
        const fields = toDateTimeInputs(date, granularity);
        return fields.date === inputs.date && fields.time === time;
    };
    const previous = original ? new Date(original) : null;
    if (original && previous && matches(previous) && (granularity === 'hour' || isUtcDay(previous, original))) return original;

    const date = new Date(granularity === 'day' ? `${inputs.date}T00:00:00Z` : `${inputs.date}T${time}`);
    // Date silently advances nonexistent local times through a spring-forward gap.
    if (!matches(date)) return null;
    if (previous && granularity === 'hour' && previous.getTimezoneOffset() !== date.getTimezoneOffset()) {
        // An edit within the second occurrence should stay on that offset if possible.
        const candidate = new Date(date.getTime() + (previous.getTimezoneOffset() - date.getTimezoneOffset()) * 60_000);
        if (matches(candidate)) return candidate.toISOString();
    }
    return date.toISOString();
}

export function annotationZone(locale: string, start: string | null, end: string | null, timeZone = Intl.DateTimeFormat().resolvedOptions().timeZone): string {
    const formatter = new Intl.DateTimeFormat(locale, { timeZone, timeZoneName: 'shortOffset' });
    const offsets = new Set<string>();
    for (const instant of [start, end]) {
        if (!instant) continue;
        const offset = formatter.formatToParts(new Date(instant)).find((part) => part.type === 'timeZoneName')?.value;
        if (offset) offsets.add(offset);
    }
    return offsets.size ? `${timeZone} · ${[...offsets].join(' → ')}` : timeZone;
}

export function formatAnnotationWhen(annotation: Pick<Annotation, 'starts_at' | 'ends_at'>, granularity: AnnotationGranularity, locale: string): string {
    const format = new Intl.DateTimeFormat(locale, granularity === 'day' ? { month: 'short', day: 'numeric', timeZone: 'UTC' } : { month: 'short', day: 'numeric', hour: 'numeric', minute: '2-digit' });
    const start = new Date(annotation.starts_at);
    if (!annotation.ends_at) {
        return format.format(start);
    }
    return format.formatRange(start, new Date(annotation.ends_at));
}
