import { vi } from 'vitest';
import { TestBed } from '@angular/core/testing';
import { Subject } from 'rxjs';
import { AskAIStreamEvent } from '@models/analytics.types';
import { AskAIService } from '@services/ask-ai.service';
import { SiteService } from '@features/sites/services/site.service';
import { AskAISession, askAIToolLabelKey } from './ask-ai-session';

describe('AskAISession', () => {
    it('drops preamble text when an analytics tool starts and labels the tool', () => {
        const events = new Subject<AskAIStreamEvent>();
        const askStream = vi.fn(() => events);
        TestBed.configureTestingModule({
            providers: [AskAISession, { provide: AskAIService, useValue: { askStream } }, { provide: SiteService, useValue: { activeSite: () => ({ id: 'site-1' }) } }]
        });
        const session = TestBed.inject(AskAISession);
        session.submit('site-1', 'Which page led?', '/dashboard?filter=path[contains]:%2FCity%2F&filter=path[not_contains]:preview', {});
        expect(askStream).toHaveBeenCalledWith(
            'site-1',
            expect.objectContaining({
                filters: [
                    { type: 'path', operator: 'contains', value: '/City/' },
                    { type: 'path', operator: 'not_contains', value: 'preview' }
                ]
            })
        );

        events.next({ type: 'delta', delta_markdown: 'Let me check. ' } as AskAIStreamEvent);
        expect(session.partialAnswer()).toBe('Let me check. ');

        events.next({ type: 'progress', status: 'tool_call_start', tool_name: 'hitkeep_get_breakdown', tool_call_id: 'call-1' } as AskAIStreamEvent);
        expect(session.partialAnswer()).toBe('');
        expect(session.toolProgress()[0]?.labelKey).toBe('askAi.tools.breakdown');
        const report = { type: 'progress', tool_name: 'hitkeep_get_breakdown' } as const;
        events.next({ ...report, status: 'tool_call_start', tool_call_id: 'call-2' });
        events.next({ ...report, status: 'tool_call_failed', tool_call_id: 'call-2' });
        events.next({ ...report, status: 'tool_call_finish', tool_call_id: 'call-1' });
        expect(session.toolProgress().map((item) => item.state)).toEqual(['done', 'failed']);

        events.next({ type: 'delta', delta_markdown: '/pricing led.' } as AskAIStreamEvent);
        expect(session.partialAnswer()).toBe('/pricing led.');

        expect(session.submit('site-1', 'Which page?', '/dashboard?filter=invalid', {})).toBe(false);
        expect(askStream).toHaveBeenCalledTimes(1);
        expect(session.errorKey()).toBe('common.filters.invalid');
    });

    it('maps hitkeep_get_entry_journeys to the entry journeys tool label', () => {
        expect(askAIToolLabelKey('hitkeep_get_entry_journeys')).toBe('dashboard.journeys.title');
    });
});
