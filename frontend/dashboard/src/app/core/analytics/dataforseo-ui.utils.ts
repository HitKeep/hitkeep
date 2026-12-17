import type { DataForSEOMarket, DataForSEOMonthlyVolume } from '@services/dataforseo.service';

export interface DataForSEOSparkline {
    points: string;
    first: number;
    last: number;
    deltaPct: number | null;
    direction: 'up' | 'flat' | 'down';
    firstPeriod: string;
    lastPeriod: string;
}

const MARKET_STORAGE_PREFIX = 'hk:dataforseo:market:';

/**
 * Normalizes a cited HTTP(S) URL to its pathname (starting with `/`) so it can
 * be joined against HitKeep first-party paths and route filters.
 */
export function citedUrlPath(rawUrl: string | null | undefined): string | null {
    const trimmed = rawUrl?.trim();
    if (!trimmed) return null;
    try {
        const parsed = new URL(trimmed);
        if (parsed.protocol !== 'https:' && parsed.protocol !== 'http:') return null;
        return parsed.pathname.startsWith('/') ? parsed.pathname : `/${parsed.pathname}`;
    } catch {
        return null;
    }
}

export function loadRememberedMarketKey(siteId: string | null | undefined): string | null {
    if (!siteId || typeof localStorage === 'undefined') return null;
    try {
        const value = localStorage.getItem(MARKET_STORAGE_PREFIX + siteId);
        return value && /^\d+:[a-z]{2}(?:-[A-Z]{2})?$/.test(value) ? value : null;
    } catch {
        return null;
    }
}

export function saveRememberedMarketKey(siteId: string | null | undefined, market: Pick<DataForSEOMarket, 'location_code' | 'language_code'> | null | undefined): void {
    if (!siteId || !market || typeof localStorage === 'undefined') return;
    try {
        localStorage.setItem(MARKET_STORAGE_PREFIX + siteId, `${market.location_code}:${market.language_code}`);
    } catch {
        // Ignore storage quota / privacy mode errors.
    }
}

/**
 * Builds a compact 48x16 SVG polyline and 12-month delta summary from stored
 * monthly AI search volume points (ordered chronologically oldest -> newest).
 */
export function buildSparkline(monthly: readonly DataForSEOMonthlyVolume[] | null | undefined): DataForSEOSparkline | null {
    if (!monthly || monthly.length < 2) return null;
    const ordered = [...monthly].sort((a, b) => a.year - b.year || a.month - b.month);
    const values = ordered.map((item) => item.ai_search_volume);
    const min = Math.min(...values);
    const max = Math.max(...values);
    const span = max - min || 1;
    const lastIndex = values.length - 1;
    const points = values
        .map((v, i) => {
            const x = (i / lastIndex) * 46 + 1;
            const y = 14 - ((v - min) / span) * 11;
            return `${x.toFixed(1)},${y.toFixed(1)}`;
        })
        .join(' ');
    const first = values[0];
    const last = values[lastIndex];
    const deltaPct = first > 0 ? Math.round(((last - first) / first) * 100) : null;
    const direction: 'up' | 'flat' | 'down' = deltaPct !== null && deltaPct >= 15 ? 'up' : deltaPct !== null && deltaPct <= -15 ? 'down' : 'flat';
    const fmt = (m: DataForSEOMonthlyVolume) => `${m.year}-${String(m.month).padStart(2, '0')}`;
    return {
        points,
        first,
        last,
        deltaPct,
        direction,
        firstPeriod: fmt(ordered[0]),
        lastPeriod: fmt(ordered[lastIndex])
    };
}

export interface DataForSEOMarketOption {
    key: string;
    market: DataForSEOMarket;
    label: string;
}

export function formatDataForSEOMarketOptions(markets: readonly DataForSEOMarket[], language: string): DataForSEOMarketOption[] {
    const names = new Intl.DisplayNames(language, { type: 'language', fallback: 'none' });
    return markets.map((market) => {
        const lang = names.of(market.language_code);
        return {
            key: `${market.location_code}:${market.language_code}`,
            market,
            label: lang ? `${market.location_name} — ${lang} (${market.language_code})` : `${market.location_name} (${market.language_code})`
        };
    });
}

export function pickPreferredMarket(markets: readonly DataForSEOMarket[], siteId: string | null | undefined): DataForSEOMarket | null {
    if (!markets.length) return null;
    const remembered = loadRememberedMarketKey(siteId);
    const matched = remembered ? markets.find((m) => `${m.location_code}:${m.language_code}` === remembered) : null;
    return matched ?? markets.find((m) => m.location_code === 2840 && m.language_code === 'en') ?? markets[0];
}

/**
 * Flags a Search Console query experiencing AI-surface CTR squeeze: meaningful
 * organic impressions, low click-through rate, and substantial AI search volume.
 */
export function isAiSqueeze(impressions: number | null | undefined, ctr: number | null | undefined, aiVolume: number | null | undefined): boolean {
    return typeof impressions === 'number' && impressions >= 100 && typeof ctr === 'number' && ctr < 0.02 && typeof aiVolume === 'number' && aiVolume >= 200;
}
