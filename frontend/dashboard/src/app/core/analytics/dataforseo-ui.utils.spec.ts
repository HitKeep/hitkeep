import { buildSparkline, citedUrlPath, isAiSqueeze, loadRememberedMarketKey, saveRememberedMarketKey } from './dataforseo-ui.utils';

describe('dataforseo-ui.utils', () => {
    it('extracts normalized pathnames from http(s) cited URLs and rejects unsafe schemes', () => {
        expect(citedUrlPath('https://hitkeep.com/guides/vs/plausible/?ref=x#top')).toBe('/guides/vs/plausible/');
        expect(citedUrlPath('http://www.hitkeep.com')).toBe('/');
        expect(citedUrlPath('javascript:alert(1)')).toBeNull();
        expect(citedUrlPath('')).toBeNull();
    });

    it('builds chronological sparkline coordinates and direction', () => {
        const spark = buildSparkline([
            { year: 2026, month: 11, ai_search_volume: 1450 },
            { year: 2025, month: 12, ai_search_volume: 750 },
            { year: 2026, month: 5, ai_search_volume: 1020 }
        ]);
        expect(spark).not.toBeNull();
        expect(spark!.first).toBe(750);
        expect(spark!.last).toBe(1450);
        expect(spark!.deltaPct).toBe(93);
        expect(spark!.direction).toBe('up');
        expect(spark!.firstPeriod).toBe('2025-12');
        expect(spark!.lastPeriod).toBe('2026-11');
        expect(spark!.points.split(' ')).toHaveLength(3);
    });

    it('flags AI squeeze only when impressions, low CTR, and AI volume align', () => {
        expect(isAiSqueeze(1200, 0.008, 900)).toBe(true);
        expect(isAiSqueeze(1200, 0.05, 900)).toBe(false);
        expect(isAiSqueeze(50, 0.005, 900)).toBe(false);
        expect(isAiSqueeze(1200, 0.008, 80)).toBe(false);
    });

    it('persists and restores a valid market key per site', () => {
        saveRememberedMarketKey('site-abc', { location_code: 2276, language_code: 'de' });
        expect(loadRememberedMarketKey('site-abc')).toBe('2276:de');
        localStorage.removeItem('hk:dataforseo:market:site-abc');
    });
});
