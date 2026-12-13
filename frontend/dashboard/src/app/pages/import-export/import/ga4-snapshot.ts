export const GA4_FILENAME = 'ga4-views-v1.json';

const fields = ['schema', 'source_sha256', 'host', 'time_zone', 'from', 'to', 'report', 'total_views', 'days'];
const report = { check: 'eventCount', dimension: 'date', event: 'page_view', metric: 'screenPageViews', platform: 'web' };
const dayFields = ['date', 'views'];

export function isGa4Selection(files: readonly File[]): boolean {
    return files.length === 1 && files[0].name === GA4_FILENAME && files[0].size > 0 && files[0].size <= 8192;
}

function hasOnly<K extends string>(value: unknown, keys: readonly K[]): value is Record<K, unknown> {
    return typeof value === 'object' && value !== null && !Array.isArray(value) && Object.keys(value).length === keys.length && keys.every((key) => Object.hasOwn(value, key));
}

function matches(value: unknown, pattern: RegExp): boolean {
    return typeof value === 'string' && pattern.test(value);
}

function isDate(value: unknown): boolean {
    return matches(value, /^\d{4}-\d{2}-\d{2}$/);
}

function isCount(value: unknown): boolean {
    return typeof value === 'number' && Number.isInteger(value) && value >= 0;
}

// A local safeguard against selecting credentials. The server validates the host,
// date window, exact int64 totals and conflicts against the destination site.
function isSnapshot(text: string): boolean {
    const data: unknown = JSON.parse(text);
    if (!hasOnly(data, fields) || data['schema'] !== 'hitkeep.ga4.views.v1') return false;
    const definition = data['report'];
    const days: unknown = data['days'];
    if (!hasOnly(definition, Object.keys(report)) || !Object.entries(report).every(([key, value]) => definition[key] === value)) return false;
    if (!Array.isArray(days) || days.length < 1 || days.length > 31) return false;

    // No permitted string contains a quote or colon. Reject duplicate keys that
    // JSON.parse would silently overwrite, including in reports and daily rows.
    const keyCount = text.match(/"\s*:/g)?.length;
    if (keyCount !== fields.length + Object.keys(report).length + days.length * dayFields.length) return false;

    return (
        matches(data['source_sha256'], /^[a-f0-9]{64}$/) &&
        matches(data['host'], /^[a-z0-9.-]{1,253}$/) &&
        matches(data['time_zone'], /^[A-Za-z0-9_+/-]{1,100}$/) &&
        isDate(data['from']) &&
        isDate(data['to']) &&
        isCount(data['total_views']) &&
        days.every((day: unknown) => hasOnly(day, dayFields) && isDate(day['date']) && isCount(day['views']))
    );
}

export async function readGa4Snapshot(files: readonly File[]): Promise<File | null> {
    if (!isGa4Selection(files)) return null;
    try {
        const bytes = await files[0].arrayBuffer();
        const text = new TextDecoder('utf-8', { fatal: true }).decode(bytes);
        if (!isSnapshot(text)) return null;
        // Send only the bytes inspected above. Re-encoding parsed counts can lose precision.
        return new File([bytes], GA4_FILENAME, { type: 'application/octet-stream' });
    } catch {
        return null;
    }
}
