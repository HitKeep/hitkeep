import { DEFAULT_RANGE_OPTIONS, resolveDateRange } from '@components/range-toolbar/range-options';
import { SEARCH_CONSOLE_RANGES, searchConsoleDates, searchConsoleRange } from './search-console-calendar';

describe('Search Console Performance calendar', () => {
    const dates = (from: string, to = from) => ({ from: from + 'T00:00:00.000Z', to: to + 'T00:00:00.000Z' });

    it.each(['3d', '7d', '14d', '28d', '30d', '60d', '90d', '180d'] as const)('counts exactly %s inclusive dates across Pacific DST and year boundaries', (value) => {
        for (const instant of ['2026-03-09T07:00:00Z', '2026-11-02T08:00:00Z', '2027-01-01T08:00:00Z']) {
            const { from, to } = searchConsoleRange({ value }, null, new Date(instant))!;
            expect(to).toBe(instant.slice(0, 10) + 'T00:00:00.000Z');
            expect((Date.parse(to) - Date.parse(from)) / 86400000 + 1).toBe(parseInt(value, 10));
        }
    });

    for (const [value, instant, from, to] of [
        ['28d', '2026-12-13T08:00:00Z', '2026-11-16', '2026-12-13'],
        ['today', '2026-03-09T06:59:59Z', '2026-03-08', '2026-03-08'],
        ['today', '2026-03-09T00:15:00+14:00', '2026-03-08', '2026-03-08'],
        ['today', '2026-03-08T23:00:00-10:00', '2026-03-09', '2026-03-09'],
        ['yesterday', '2026-11-02T07:59:59Z', '2026-10-31', '2026-10-31'],
        ['thisWeek', '2026-03-09T06:59:59Z', '2026-03-02', '2026-03-08'],
        ['lastWeek', '2026-11-02T08:00:00Z', '2026-10-26', '2026-11-01'],
        ['lastWeek', '2026-09-06T18:00:00Z', '2026-08-24', '2026-08-30'],
        ['thisMonth', '2026-11-01T06:59:59Z', '2026-10-01', '2026-10-31'],
        ['lastMonth', '2024-03-01T08:00:00Z', '2024-02-01', '2024-02-29'],
        ['thisYear', '2027-01-01T07:59:59Z', '2026-01-01', '2026-12-31'],
        ['1y', '2024-02-29T08:00:00Z', '2023-03-01', '2024-02-29']
    ] as const) {
        it(`resolves ${value} by Pacific date at ${instant}`, () => {
            expect(searchConsoleRange({ value }, null, new Date(instant))).toEqual(dates(from, to));
        });
    }

    it('keeps picker dates on the same calendar day through local offset changes', () => {
        for (const day of ['2026-03-08', '2026-03-29', '2026-10-25', '2026-11-01']) {
            const custom = [new Date(day + 'T00:00:00'), new Date(day + 'T23:59:59.999')];
            expect(searchConsoleDates(custom)).toEqual({ from: day, to: day });
            expect(searchConsoleRange({ value: 'custom' }, custom)).toEqual(dates(day));
            expect(searchConsoleRange({ value: 'custom' }, custom.slice(0, 1))).toBeNull();
            expect(searchConsoleRange({ value: 'custom' }, [custom[1], custom[0]])).toBeNull();
        }
    });

    it('expands inherited intraday presets to Pacific dates without changing dashboard options or elapsed time', () => {
        const now = new Date('2026-03-09T07:15:00Z');
        expect(searchConsoleRange({ value: '30m' }, null, now)).toEqual(dates('2026-03-08', '2026-03-09'));
        expect(searchConsoleRange({ value: '24h' }, null, now)).toEqual(dates('2026-03-07', '2026-03-09'));
        expect(resolveDateRange({ value: '24h' }, null, now)?.from).toBe('2026-03-08T07:15:00.000Z');
        expect(DEFAULT_RANGE_OPTIONS.filter((option) => !SEARCH_CONSOLE_RANGES.includes(option)).map(({ value }) => value)).toEqual(['30m', '1h', '6h', '24h']);
    });
});
