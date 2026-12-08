import { TranslocoService } from '@jsverse/transloco';

import { AI_CATEGORY_ORDER, aiCategoryLabel } from '@features/analytics/ai-category-labels';

function translocoStub(translations: Record<string, string>): TranslocoService {
    return {
        translate: (key: string) => translations[key] ?? key
    } as unknown as TranslocoService;
}

describe('ai category labels', () => {
    it('exposes the canonical AI category display order', () => {
        expect([...AI_CATEGORY_ORDER]).toEqual(['ai_training_crawler', 'ai_search_indexer', 'ai_assistant', 'ai_agent', 'ai_coding_agent', 'other_ai']);
    });

    it('translates a category token', () => {
        const transloco = translocoStub({ 'common.aiCategories.ai_assistant': 'AI assistants' });

        expect(aiCategoryLabel(transloco, 'ai_assistant')).toBe('AI assistants');
    });

    it('trims the token before looking up the translation', () => {
        const transloco = translocoStub({ 'common.aiCategories.other_ai': 'Other AI' });

        expect(aiCategoryLabel(transloco, '  other_ai  ')).toBe('Other AI');
    });

    it('falls back to the raw value when there is no translation', () => {
        const transloco = translocoStub({});

        expect(aiCategoryLabel(transloco, 'brand_new_category')).toBe('brand_new_category');
        expect(aiCategoryLabel(transloco, '  spaced  ')).toBe('  spaced  ');
    });

    it('provides a translation for every category in the canonical order', () => {
        const transloco = translocoStub(Object.fromEntries(AI_CATEGORY_ORDER.map((category) => [`common.aiCategories.${category}`, `label:${category}`])));

        expect(AI_CATEGORY_ORDER.map((category) => aiCategoryLabel(transloco, category))).toEqual(AI_CATEGORY_ORDER.map((category) => `label:${category}`));
    });
});
