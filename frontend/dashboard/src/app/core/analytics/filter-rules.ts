import { HttpParams } from '@angular/common/http';
import dimensions from './filter-dimensions.json';
export const ACQUISITION_CHANNELS = ['email', 'affiliates', 'paid_search', 'paid_social', 'paid_other', 'organic_social', 'organic_search', 'referral', 'ai_assistants', 'direct', 'unassigned'];
export type FilterDimension = keyof typeof dimensions;
export const FILTER_DIMENSIONS = Object.keys(dimensions) as FilterDimension[];
export type FilterOperator = 'eq' | 'neq' | 'contains' | 'not_contains';
export interface FilterRule<T extends string = FilterDimension> {
    type: T;
    operator?: FilterOperator;
    value: string;
}

export function filterOperators(type: FilterDimension): FilterOperator[] {
    return dimensions[type] ? ['eq', 'neq', 'contains', 'not_contains'] : ['eq', 'neq'];
}

/** Router and HTTP parameter APIs perform the escaping once, after this step. */
export function encodeFilter(rule: FilterRule<string>): string {
    return rule.type + (rule.operator ? '[' + rule.operator + ']' : '') + ':' + rule.value;
}

// Go's query parser discards parameters with unescaped semicolons. Angular's default codec leaves them literal.
const queryCodec = { encodeKey: encodeURIComponent, encodeValue: encodeURIComponent, decodeKey: decodeURIComponent, decodeValue: decodeURIComponent };

export function reportFilterParams(filters: readonly FilterRule<string>[] = []): HttpParams {
    return new HttpParams({ encoder: queryCodec, fromObject: { filter: filters.map(encodeFilter) } });
}

function validQRID(value: string): boolean {
    const canonical = /^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$/i;
    if (value.startsWith('{') && value.endsWith('}')) return canonical.test(value.slice(1, -1));
    if (value.startsWith('urn:uuid:')) return canonical.test(value.slice(9));
    return canonical.test(value) || /^[0-9a-f]{32}$/i.test(value);
}

export function normalizeFilter(dimension: string, operatorName: string | undefined, operand: string): FilterRule | null {
    const type = FILTER_DIMENSIONS.find((d) => d === dimension);
    const operator = type && filterOperators(type).find((op) => op === (operatorName ?? 'eq'));
    const value = operand.trim();
    if (!type || !operator || !value || (type === 'channel' && !ACQUISITION_CHANNELS.includes(value)) || (type === 'qr_code_id' && operator === 'neq' && !validQRID(value))) return null;
    return operatorName === undefined ? { type, value } : { type, operator, value };
}

export function decodeFilters(tokens: readonly string[]): { rules: FilterRule[]; invalid: string[] } {
    const rules: FilterRule[] = [];
    const invalid: string[] = [];
    const seen = new Set<string>();
    for (const raw of tokens) {
        if (!raw.trim()) continue;
        const colon = raw.indexOf(':');
        const token = raw
            .slice(0, colon)
            .trim()
            .toLowerCase()
            .match(/^([a-z_]+)(?:\[([a-z_]+)\])?$/);
        const rule = colon > 0 && token ? normalizeFilter(token[1], token[2], raw.slice(colon + 1)) : null;
        if (!rule) {
            invalid.push(raw);
            continue;
        }
        const key = rule.operator === 'eq' ? encodeFilter({ type: rule.type, value: rule.value }) : encodeFilter(rule);
        if (!seen.has(key)) rules.push(rule);
        seen.add(key);
    }
    return { rules, invalid };
}
