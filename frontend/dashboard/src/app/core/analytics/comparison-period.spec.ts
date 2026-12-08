import { DEFAULT_RANGE_OPTIONS, resolveDateRange } from '@components/range-toolbar/range-options';
import { sameWeekdayLastWeek, resolveComparison, formatCompactComparisonPeriod, formatComparisonPeriod, previousPeriod, isPreviousPeriod, isIntradayPeriod } from '@core/analytics/comparison-period';

describe('report comparison periods', () => {
    it.each([
        [11, 8],
        [2, 29], // European spring-forward day
        [9, 25] // European fall-back day
    ])('compares Today through 14:37:33.524 with the same local clock time on the previous day (%i/%i)', (month, day) => {
        const period = { from: new Date(2026, month, day).toISOString(), to: new Date(2026, month, day, 14, 37, 33, 524).toISOString() };
        const expected = { from: new Date(2026, month, day - 1).toISOString(), to: new Date(2026, month, day - 1, 14, 37, 33, 524).toISOString() };
        expect(previousPeriod(period.from, period.to, 'today')).toEqual(expected);
        expect(resolveComparison(period, { mode: 'previous', customCompareDates: null }, 'today')).toEqual(expected);
        expect(resolveComparison(period, { mode: 'custom', customCompareDates: null }, 'today')).toEqual(expected);
        expect(isPreviousPeriod(period, expected)).toBe(true);
        expect(isPreviousPeriod(period, { ...expected, to: expected.from })).toBe(false);
    });

    it.each([
        ['24h', '2026-12-07T14:37:33.524Z'],
        ['7d', '2026-12-01T14:37:33.524Z'],
        ['custom', '2026-12-08T00:00:00.000Z'],
        ['zoom', '2026-12-08T14:07:33.524Z']
    ])('keeps an inclusive, contiguous previous period for %s', (_preset, from) => {
        const period = { from, to: '2026-12-08T14:37:33.524Z' };
        const comparison = resolveComparison(period, { mode: 'previous', customCompareDates: null }, 'custom');
        expect(Date.parse(comparison.to)).toBe(Date.parse(from) - 1);
        expect(Date.parse(comparison.to) - Date.parse(comparison.from)).toBe(Date.parse(period.to) - Date.parse(from));
        expect(isPreviousPeriod(period, comparison)).toBe(true);
    });

    it('compares calendar days across offset changes and unrelated dates', () => {
        const from = new Date(2026, 2, 31),
            to = new Date(2026, 2, 31, 14, 30);
        const period = { from: from.toISOString(), to: to.toISOString() };
        expect(sameWeekdayLastWeek(period.from, period.to)).toEqual({ from: new Date(2026, 2, 24).toISOString(), to: new Date(2026, 2, 24, 14, 30).toISOString() });
        const custom = { mode: 'custom' as const, customCompareDates: [new Date(2026, 1, 11)] };
        expect(resolveComparison(period, custom, 'today').to).toBe(new Date(2026, 1, 11, 14, 30).toISOString());
        expect(resolveComparison(period, custom, 'custom').to).toBe(new Date(2026, 1, 11, 23, 59, 59, 999).toISOString());
        custom.customCompareDates.push(new Date(2026, 1, 14));
        expect(resolveComparison(period, custom, 'today')).toEqual({ from: new Date(2026, 1, 11).toISOString(), to: new Date(2026, 1, 14, 23, 59, 59, 999).toISOString() });
    });

    it.each([
        ['yesterday', new Date(2026, 2, 30), new Date(2026, 2, 28), new Date(2026, 2, 28, 23, 59, 59, 999)],
        ['thisWeek', new Date(2026, 2, 31, 14), new Date(2026, 2, 23), new Date(2026, 2, 24, 14)],
        ['lastWeek', new Date(2026, 2, 31), new Date(2026, 2, 16), new Date(2026, 2, 22, 23, 59, 59, 999)],
        ['thisMonth', new Date(2026, 2, 31, 15), new Date(2026, 1, 1), new Date(2026, 1, 28, 15)],
        ['lastMonth', new Date(2026, 2, 31), new Date(2026, 0, 1), new Date(2026, 0, 31, 23, 59, 59, 999)],
        ['thisYear', new Date(2024, 1, 29, 16), new Date(2023, 0, 1), new Date(2023, 1, 28, 16)]
    ] as const)('compares %s against the corresponding prior calendar period', (value, now, start, end) => {
        const current = resolveDateRange({ value }, null, now)!;
        const previous = resolveComparison(current, { mode: 'previous', customCompareDates: null }, value);
        expect(previous).toEqual({ from: start.toISOString(), to: end.toISOString() });
        expect(isPreviousPeriod(current, previous)).toBe(true);
    });

    it.each(DEFAULT_RANGE_OPTIONS.filter(({ value }) => /^[0-9]/.test(value)))('keeps rolling $value intervals contiguous', ({ value }) => {
        const current = resolveDateRange({ value }, null, new Date(2024, 1, 29, 12))!;
        const previous = previousPeriod(current.from, current.to, value);
        expect(Date.parse(previous.to) + 1).toBe(Date.parse(current.from));
        expect(Date.parse(previous.to) - Date.parse(previous.from)).toBe(Date.parse(current.to) - Date.parse(current.from));
        if (value === '1y') expect(current.from).toBe(new Date(2023, 1, 28, 12).toISOString());
    });

    it.each(['today', '30m', '1h', '6h', '24h', 'thisWeek', 'thisMonth', 'thisYear', '3d'] as const)('uses the actual %s interval to select intraday chart labels', (value) => {
        const friday = new Date(2027, 0, 1, 16);
        const range = resolveDateRange({ value }, null, friday);
        expect(isIntradayPeriod(range)).toBe(value !== 'thisWeek' && value !== '3d');
    });

    it('keeps a zoom across the repeated hour in chronological order when shifted by a week', () => {
        const baseline = sameWeekdayLastWeek('2026-10-25T00:50:00Z', '2026-10-25T01:10:00Z');
        expect(Date.parse(baseline.to) - Date.parse(baseline.from)).toBe(20 * 60_000);
    });

    it('places a 30-minute baseline immediately before the selected window', () => {
        const previous = previousPeriod('2027-01-01T00:10:00.000Z', '2027-01-01T00:40:00.000Z');
        expect(previous).toEqual({ from: '2026-12-31T23:39:59.999Z', to: '2027-01-01T00:09:59.999Z' });

        const label = formatComparisonPeriod(previous, 'en-GB', 'UTC');
        expect(label).toContain('31 Dec 2026');
        expect(label).toContain('1 Jan 2027');
        expect(label).toContain('23:39:59.999');
        expect(label).toContain('00:09:59.999');
    });

    it('keeps elapsed time through DST and formats each endpoint with its own offset', () => {
        const current = { from: '2026-03-28T23:00:00.000Z', to: '2026-03-29T21:59:59.999Z' };
        const previous = previousPeriod(current.from, current.to);
        expect(previous).toEqual({ from: '2026-03-28T00:00:00.000Z', to: '2026-03-28T22:59:59.999Z' });

        const english = formatComparisonPeriod(current, 'en-GB', 'Europe/Berlin');
        expect(english).toMatch(/GMT\+1.*GMT\+2/);
        expect(english).toContain('29 Mar 2026');
        const french = formatComparisonPeriod(current, 'fr-FR', 'Europe/Berlin');
        expect(french).toContain('29 mars 2026');
        expect(french).toContain('23:59:59,999');
        expect(formatCompactComparisonPeriod(current, 'en-GB', 'Europe/Berlin')).toBe('29 Mar 2026');
        expect(formatCompactComparisonPeriod(previous, 'en-GB', 'Europe/Berlin')).toMatch(/01:00.*23:59/);
    });

    it('omits clocks only when both inclusive endpoints cover full local calendar days', () => {
        const from = '2026-11-11T23:00:00.000Z';
        const to = '2026-11-18T22:59:59.999Z';
        const format = (start: string, end: string) => formatCompactComparisonPeriod({ from: start, to: end }, 'de-DE', 'Europe/Berlin');

        expect(format(from, to)).toMatch(/12\D+18\D+Nov\D+2026/);
        expect(format(from, to)).not.toContain(':');
        expect(format('2026-11-12T05:00:00.000Z', '2026-11-13T04:59:59.999Z')).toMatch(/12\..*06:00.*13\..*05:59/);
        expect(format(from, '2026-11-18T22:59:59.998Z')).toContain('23:59');
    });

    it('shows both calendar dates and years across a partial midnight boundary', () => {
        const period = { from: '2026-12-31T23:40:00.000Z', to: '2027-01-01T00:10:00.000Z' };
        expect(formatCompactComparisonPeriod(period, 'en-GB', 'UTC')).toMatch(/31 Dec 2026.*23:40.*1 Jan 2027.*00:10/);
    });

    it('retains distinct offsets and fractional seconds when compact times overlap', () => {
        const period = { from: '2026-10-25T00:30:20.123Z', to: '2026-10-25T01:30:20.456Z' };
        expect(formatCompactComparisonPeriod(period, 'de-DE', 'Europe/Berlin')).toMatch(/02:30:20,123 GMT\+2.*02:30:20,456 GMT\+1/);
        expect(formatComparisonPeriod(period, 'de-DE', 'Europe/Berlin')).toMatch(/02:30:20,123 GMT\+2.*02:30:20,456 GMT\+1/);

        const backwardClock = { from: '2026-10-25T00:50:00Z', to: '2026-10-25T01:10:00Z' };
        expect(formatCompactComparisonPeriod(backwardClock, 'de-DE', 'Europe/Berlin')).toMatch(/02:50:00 GMT\+2.*02:10:00 GMT\+1/);
        expect(formatComparisonPeriod(backwardClock, 'de-DE', 'Europe/Berlin')).toMatch(/02:50:00 GMT\+2.*02:10:00 GMT\+1/);
    });
});
