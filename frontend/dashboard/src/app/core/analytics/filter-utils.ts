/** One value per dimension; selecting the active value toggles it off. */
export function toggleDimensionFilter<T extends string>(filters: { type: T; value: string }[], type: T, value: string): { type: T; value: string }[] {
    if (!value) return filters;
    const index = filters.findIndex((filter) => filter.type === type);
    if (index < 0) return [...filters, { type, value }];
    if (filters[index].value === value) return filters.filter((_, i) => i !== index);
    const next = [...filters];
    next[index] = { type, value };
    return next;
}

/** Shared clickable cell pill styling across traffic and journey tables. */
export function tableFilterPillClass(active: boolean, extra = ''): string {
    const base = `inline-flex max-w-full cursor-pointer items-center rounded-md border px-2 py-0.5 text-start transition-colors focus-visible:outline-2 focus-visible:outline-[var(--p-primary-color)]${extra ? ` ${extra}` : ''}`;
    return active
        ? `${base} border-[var(--p-primary-color)] bg-[color-mix(in_srgb,var(--p-primary-color)_12%,transparent)] font-medium text-[var(--p-text-color)]`
        : `${base} border-transparent hover:border-[var(--p-primary-color)]/45 hover:bg-[color-mix(in_srgb,var(--p-primary-color)_8%,transparent)] hover:text-[var(--p-primary-color)]`;
}
