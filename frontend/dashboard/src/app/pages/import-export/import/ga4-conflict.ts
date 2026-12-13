export interface Ga4Notice {
    key: string;
    id?: string;
    date?: string;
}

// Only structured, recognizable conflicts can identify another import. Never
// infer a date collision from a 409 on its own or expose the server message.
export function ga4Conflict(body: unknown): Ga4Notice {
    const retry = { key: 'imports.ga4.retry' };
    if (!body || typeof body !== 'object' || !('code' in body) || !('conflicting_import_id' in body)) return retry;
    const id = body.conflicting_import_id;
    if (typeof id !== 'string' || !/^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i.test(id)) return retry;

    if (body.code === 'import_duplicate_source') return { key: 'imports.ga4.duplicate', id };
    if (body.code !== 'ga4_date_conflict' || !('conflicting_date' in body)) return retry;
    const date = body.conflicting_date;
    if (typeof date !== 'string' || !/^\d{4}-\d{2}-\d{2}$/.test(date)) return retry;
    const day = new Date(date);
    if (!Number.isFinite(day.getTime()) || day.toISOString().slice(0, 10) !== date) return retry;
    return { key: 'imports.ga4.dateConflict', id, date };
}
