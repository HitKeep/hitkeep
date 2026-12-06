import { DASHBOARD_LANG_LOCALES, SOURCE_LOCALE } from '@core/i18n/supported-locales';

type DurationUnit = 'year' | 'month' | 'week' | 'day' | 'hour' | 'minute' | 'second';

const DURATION_UNITS: readonly { unit: DurationUnit; seconds: number }[] = [
    { unit: 'year', seconds: 365 * 24 * 60 * 60 },
    { unit: 'month', seconds: 30 * 24 * 60 * 60 },
    { unit: 'week', seconds: 7 * 24 * 60 * 60 },
    { unit: 'day', seconds: 24 * 60 * 60 },
    { unit: 'hour', seconds: 60 * 60 },
    { unit: 'minute', seconds: 60 },
    { unit: 'second', seconds: 1 }
];

const LANGUAGE_LOCALES: Record<string, string> = DASHBOARD_LANG_LOCALES;

export function localeForLanguage(language: string): string {
    return LANGUAGE_LOCALES[language] ?? (language || SOURCE_LOCALE);
}

export function formatDurationInterval(totalSeconds: number, languageOrLocale: string, unitDisplay: Intl.NumberFormatOptions['unitDisplay'] = 'long'): string {
    const seconds = Math.max(0, Math.ceil(totalSeconds));
    const selected = DURATION_UNITS.find((unit) => seconds >= unit.seconds) ?? DURATION_UNITS[DURATION_UNITS.length - 1];
    const value = selected.unit === 'second' ? seconds : Math.ceil(seconds / selected.seconds);

    return new Intl.NumberFormat(localeForLanguage(languageOrLocale), {
        style: 'unit',
        unit: selected.unit,
        unitDisplay,
        maximumFractionDigits: 0
    }).format(value);
}

const compactUnitFormatters = new Map<string, Record<'hour' | 'minute' | 'second', Intl.NumberFormat>>();

function compactFormatters(locale: string): Record<'hour' | 'minute' | 'second', Intl.NumberFormat> {
    let entry = compactUnitFormatters.get(locale);
    if (!entry) {
        const make = (unit: 'hour' | 'minute' | 'second') => new Intl.NumberFormat(locale, { style: 'unit', unit, unitDisplay: 'narrow', maximumFractionDigits: 0 });
        entry = { hour: make('hour'), minute: make('minute'), second: make('second') };
        compactUnitFormatters.set(locale, entry);
    }
    return entry;
}

export function formatCompactDuration(totalSeconds: number, languageOrLocale: string): string {
    const format = compactFormatters(localeForLanguage(languageOrLocale));
    const seconds = totalSeconds < 1 ? 0 : Math.round(totalSeconds);
    if (seconds < 60) return format.second.format(seconds);
    const minutes = Math.floor(seconds / 60);
    if (minutes < 60) return seconds % 60 ? `${format.minute.format(minutes)} ${format.second.format(seconds % 60)}` : format.minute.format(minutes);
    return minutes % 60 ? `${format.hour.format(Math.floor(minutes / 60))} ${format.minute.format(minutes % 60)}` : format.hour.format(Math.floor(minutes / 60));
}
