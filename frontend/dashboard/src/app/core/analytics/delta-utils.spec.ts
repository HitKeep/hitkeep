import { calcDelta, safeRate } from '@core/analytics/delta-utils';

describe('delta utils', () => {
    it('guards divide-by-zero in rates', () => {
        expect(safeRate(2, 0)).toBe(0);
        expect(safeRate(2, 5)).toBe(40);
    });

    it('returns a percentage share for non-zero denominators', () => {
        expect(safeRate(0, 5)).toBe(0);
        expect(safeRate(5, 5)).toBe(100);
    });

    it('returns null delta when there is no previous baseline', () => {
        expect(calcDelta(12, 0)).toBeNull();
        expect(calcDelta(15, 10)).toBe(50);
    });

    it.each([NaN, Infinity, -Infinity])('keeps nonfinite inputs out of percentages (%s)', (invalid) => {
        expect(safeRate(invalid, 1)).toBe(0);
        expect(safeRate(1, invalid)).toBe(0);
        expect(calcDelta(invalid, 1)).toBeNull();
        expect(calcDelta(1, invalid)).toBeNull();
    });

    it('distinguishes a missing baseline from a complete decline', () => {
        expect(calcDelta(0, 0)).toBeNull();
        expect(calcDelta(0, 15)).toBe(-100);
        expect(calcDelta(Number.MAX_VALUE, Number.MIN_VALUE)).toBeNull();
    });

    it('returns a negative delta when the current period declined', () => {
        expect(calcDelta(5, 10)).toBe(-50);
        expect(calcDelta(10, 10)).toBe(0);
    });
});
