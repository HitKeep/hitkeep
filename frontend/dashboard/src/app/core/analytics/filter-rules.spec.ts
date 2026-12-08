import { decodeFilters, encodeFilter, filterOperators, reportFilterParams } from './filter-rules';
import { toggleDimensionFilter } from './filter-utils';

describe('analytics filter URLs', () => {
    it('round-trips repeated dimensions and literal punctuation through URL parameters', () => {
        const literal = "/雪/%_+' &#[x]:https://host/";
        const tokens = ['path:contains:/city/', 'path[contains]:' + literal, 'path[not_contains]:preview', 'path[eq]:contains:/city/'];
        const params = new URLSearchParams(tokens.map((value) => ['filter', value]));
        const decoded = decodeFilters(new URLSearchParams(params.toString()).getAll('filter'));
        expect(decoded.invalid).toEqual([]);
        expect(decoded.rules.map(encodeFilter)).toEqual(tokens.slice(0, 3));
        expect(decodeFilters(decoded.rules.map(encodeFilter))).toEqual(decoded);
    });
    it('encodes filter values for Go without dropping semicolons or changing literal plus signs', () => {
        const value = '/city;name=a+b&x=%2F';
        const query = reportFilterParams([
            { type: 'path', operator: 'contains', value },
            { type: 'country', value: 'DE' }
        ]).toString();
        expect(query).toContain('%3B');
        expect(new URLSearchParams(query).getAll('filter')).toEqual(['path[contains]:' + value, 'country:DE']);
    });
    it('retains bad rules for explicit removal and ignores empty tokens', () => {
        const invalid = ['country[contains]:de', 'path[]:x', 'path[neq]x:x', 'unknown:x', 'path: ', 'qr_code_id[neq]:bad', 'qr_code_id[neq]:URN:UUID:01234567-1234-1234-1234-0123456789ab'];
        expect(decodeFilters(['', 'path:/ok', ...invalid])).toEqual({ rules: [{ type: 'path', value: '/ok' }], invalid });
        expect(filterOperators('device')).toEqual(['eq', 'neq']);
    });
    it('replaces and toggles table equality while preserving other rules', () => {
        const { rules } = decodeFilters(['path[eq]:/manual', 'path[contains]:city', 'path:/one', 'path[neq]:/two']);
        const replaced = toggleDimensionFilter(rules, 'path', '/two');
        expect(replaced.map(encodeFilter)).toEqual(['path[eq]:/manual', 'path[contains]:city', 'path:/two', 'path[neq]:/two']);
        expect(toggleDimensionFilter(replaced, 'path', '/two').map(encodeFilter)).toEqual(['path[eq]:/manual', 'path[contains]:city', 'path[neq]:/two']);
    });
});
