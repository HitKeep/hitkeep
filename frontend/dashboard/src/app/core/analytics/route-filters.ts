import type { FilterChipItem } from '@components/filter-chip-row/filter-chip-row';
import { injectActiveLang } from '@core/i18n/active-lang';
import { TranslocoService } from '@jsverse/transloco';
import { computed, inject } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { ActivatedRoute, Router } from '@angular/router';
import { distinctUntilChanged, map } from 'rxjs';
import { decodeFilters, encodeFilter, type FilterRule } from './filter-rules';

export function injectRouteFilters() {
    const lang = injectActiveLang();
    const i18n = inject(TranslocoService);
    const route = inject(ActivatedRoute);
    const router = inject(Router);
    const state = toSignal(
        route.queryParamMap.pipe(
            map((params) => params.getAll('filter')),
            distinctUntilChanged((a, b) => a.length === b.length && a.every((token, i) => token === b[i])),
            map(decodeFilters)
        ),
        { initialValue: decodeFilters([]) }
    );
    const rules = computed(() => state().rules);
    const invalid = computed(() => state().invalid);
    function set(next: FilterRule[]) {
        const tokens = decodeFilters(next.map(encodeFilter)).rules.map(encodeFilter);
        return router.navigate([], { relativeTo: route, queryParams: { filter: tokens.length ? tokens : null }, queryParamsHandling: 'merge' });
    }
    function chip(rule: FilterRule, displayValue = rule.value): FilterChipItem {
        lang();
        const parts = {
            dimension: i18n.translate('common.filters.dimensions.' + rule.type),
            operator: i18n.translate('common.filters.operators.' + (rule.operator ?? 'eq')),
            value: rule.type === 'channel' ? i18n.translate('common.channels.' + displayValue) : displayValue
        };
        return { rule, parts, key: encodeFilter(rule), label: i18n.translate('common.filters.ruleLabel', parts), remove: () => remove(rule) };
    }
    function remove(rule: FilterRule) {
        set(rules().filter((f) => encodeFilter(f) !== encodeFilter(rule)));
    }
    const chips = computed(() => rules().map((rule) => chip(rule)));
    return { rules, invalid, set, chip, remove, chips };
}
