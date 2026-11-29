import { TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';

import { buildAIMetricCardTabs } from '@features/analytics/ai-metric-cards';
import { emptySiteStats } from '@testing/empty-site-stats';
import { emptyAIActivityReport } from '@testing/empty-ai-activity-report';

describe('buildAIMetricCardTabs', () => {
    let transloco: TranslocoService;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: {
                                metricGroups: { ai: 'AI' },
                                metrics: { aiBots: 'AI agents', aiBotCategories: 'Agent categories', aiSources: 'AI referrers' }
                            }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
                    preloadLangs: true
                })
            ]
        }).compileComponents();

        transloco = TestBed.inject(TranslocoService);
    });

    const noFilters = () => null;

    it('builds a single AI group from the stats breakdowns without a separate bots card', () => {
        const stats = emptySiteStats({
            top_ai_bots: [{ name: 'GPTBot', value: 12 }],
            top_ai_bot_categories: [{ name: 'ai_training_crawler', value: 12 }],
            top_ai_sources: [{ name: 'chatgpt.com', value: 4 }],
            top_ai_bots_by_category: { ai_training_crawler: [{ name: 'GPTBot', value: 12 }] }
        });

        const tabs = buildAIMetricCardTabs(transloco, stats, null, false, false, noFilters);
        expect(tabs.map((tab) => tab.id)).toEqual(['ai']);
        const cards = tabs[0].cards;

        expect(cards.map((card) => card.id)).toEqual(['ai-bots', 'ai-bot-categories', 'ai-sources']);
        expect(cards.map((card) => card.title)).toEqual(['AI agents', 'Agent categories', 'AI referrers']);
        expect(cards.map((card) => card.data)).toEqual([[{ name: 'GPTBot', value: 12 }], [{ name: 'ai_training_crawler', value: 12 }], [{ name: 'chatgpt.com', value: 4 }]]);
        expect(cards[0].aiIconKind).toBe('agent');
        expect(cards[1].showAICategoryNames).toBe(true);
        expect(cards[2].aiIconKind).toBe('source');
    });

    it('wires filter types and the active value from the required lookup', () => {
        const tabs = buildAIMetricCardTabs(transloco, emptySiteStats(), null, false, false, (type) => (type === 'ai_bot' ? 'GPTBot' : null));
        const aiCards = tabs.find((tab) => tab.id === 'ai')?.cards ?? [];

        expect(aiCards.map((card) => card.filterType)).toEqual(['ai_bot', 'ai_bot_category', 'ai_source']);
        expect(aiCards.map((card) => card.activeValue)).toEqual(['GPTBot', null, null]);
        expect(aiCards.every((card) => card.isRowClickable === true)).toBe(true);
    });

    it('uses unified activity rows and exposes their provenance on the dashboard', () => {
        const activity = emptyAIActivityReport({
            top_agents: [{ name: 'GPTBot', value: 12, tracked_hits: 3, fetch_count: 9 }],
            top_categories: [{ name: 'ai_training_crawler', value: 12, tracked_hits: 3, fetch_count: 9 }],
            top_sources: [{ name: 'chatgpt.com', value: 4, tracked_hits: 4, fetch_count: 0 }]
        });

        const tabs = buildAIMetricCardTabs(transloco, emptySiteStats(), activity, false, false, noFilters);
        expect(tabs.map((tab) => tab.id)).toEqual(['ai']);
        const aiCards = tabs[0].cards;

        expect(aiCards[0].data).toEqual(activity.top_agents);
        expect(aiCards[0].showProvenance).toBe(true);
        expect(aiCards[1].data).toEqual(activity.top_categories);
        expect(aiCards[2].data).toEqual(activity.top_sources);
    });
});
