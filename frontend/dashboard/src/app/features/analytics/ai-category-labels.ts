import { TranslocoService } from '@jsverse/transloco';

/** Canonical display order for AI bot categories across analytics surfaces. */
export const AI_CATEGORY_ORDER = ['ai_training_crawler', 'ai_search_indexer', 'ai_assistant', 'ai_agent', 'ai_coding_agent', 'other_ai'] as const;

export type AICategory = (typeof AI_CATEGORY_ORDER)[number];

/** Translated label for an AI bot category; unknown categories keep their raw value. */
export function aiCategoryLabel(transloco: TranslocoService, value: string): string {
    const key = `common.aiCategories.${value.trim()}`;
    const translated = transloco.translate(key);
    return translated === key ? value : translated;
}
