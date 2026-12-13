import { annotationTimestamp, annotationZone, compareAnnotationTimes, formatAnnotationWhen, isUtcDay, toDateTimeInputs } from '@features/annotations/annotation-dates';

describe('annotation dates', () => {
    it('round-trips day notes through UTC calendar days so they land on a bucket', () => {
        const bucket = new Date('2026-09-10T00:00:00Z');
        const inputs = toDateTimeInputs(bucket, 'day');
        expect(inputs).toEqual({ date: '2026-09-10', time: '' });
        expect(annotationTimestamp(inputs, 'day')).toBe('2026-09-10T00:00:00.000Z');
    });

    it('round-trips hour notes through the local clock', () => {
        const bucket = new Date(2026, 8, 10, 14, 0);
        const inputs = toDateTimeInputs(bucket, 'hour');
        expect(inputs).toEqual({ date: '2026-09-10', time: '14:00' });
        expect(annotationTimestamp(inputs, 'hour')).toBe(bucket.toISOString());
    });

    it('keeps both original instants during a repeated hour, including precision beyond the form fields', () => {
        for (const original of ['2026-10-25T00:30:36.123456Z', '2026-10-25T01:30:36.123456Z']) {
            const inputs = toDateTimeInputs(new Date(original), 'hour');
            expect(annotationTimestamp(inputs, 'hour', original)).toBe(original);
        }
    });

    it('shows the offsets in endpoint order across both DST transitions', () => {
        expect(annotationZone('en-GB', '2026-03-29T00:30:00Z', '2026-03-29T01:30:00Z', 'Europe/Berlin')).toContain('GMT+1 → GMT+2');
        expect(annotationZone('en-GB', '2026-10-25T00:30:00Z', '2026-10-25T01:30:00Z', 'Europe/Berlin')).toContain('GMT+2 → GMT+1');
    });

    it('separates submillisecond ranges from equivalent UTC day boundaries', () => {
        const midnight = '2026-09-10T00:00:00Z';
        const after = '2026-09-10T00:00:00.000001Z';
        expect(compareAnnotationTimes(midnight, '2026-09-10T00:00:00.000Z')).toBe(0);
        expect(compareAnnotationTimes(after, midnight)).toBeGreaterThan(0);
        expect(compareAnnotationTimes(after, '2026-09-10T00:00:00.000002Z')).toBeLessThan(0);
        expect(isUtcDay(new Date(after), after)).toBe(false);
    });

    it('honors local edits with seconds and rejects missing or silently normalized dates and times', () => {
        const original = new Date(2026, 8, 10, 15, 12, 21).toISOString();
        const input = { date: '2026-09-10', time: '15:13:22' };
        expect(annotationTimestamp(input, 'hour', original)).toBe(new Date(2026, 8, 10, 15, 13, 22).toISOString());
        expect(annotationTimestamp({ ...input, date: '2026-02-30' }, 'day')).toBeNull();
        expect(annotationTimestamp({ ...input, time: '24:00' }, 'hour')).toBeNull();
        expect(annotationTimestamp({ ...input, time: '' }, 'hour')).toBeNull();
    });

    it('formats points and ranges', () => {
        expect(formatAnnotationWhen({ starts_at: '2026-09-10T00:00:00Z' }, 'day', 'en-US')).toBe('Sep 10');
        expect(formatAnnotationWhen({ starts_at: '2026-09-10T00:00:00Z', ends_at: '2026-09-14T00:00:00Z' }, 'day', 'en-US')).toMatch(/^Sep 10\s*–\s*14$/);
    });
});
