/** Percentage share of `numerator` in `denominator`, guarding divide-by-zero. */
export function safeRate(numerator: number, denominator: number): number {
    if (!Number.isFinite(denominator)) return 0;
    const rate = (numerator / denominator) * 100;
    return Number.isFinite(rate) ? rate : 0;
}

/** Percentage change against a previous period; `null` when there is no baseline. */
export function calcDelta(current: number, previous: number): number | null {
    const change = ((current - previous) / previous) * 100;
    return Number.isFinite(change) ? change : null;
}
