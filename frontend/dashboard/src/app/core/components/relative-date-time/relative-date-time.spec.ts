import { TestBed } from '@angular/core/testing';
import { TranslocoService } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
import { of } from 'rxjs';
import { vi } from 'vitest';
import { RelativeDateTime } from './relative-date-time';

describe('RelativeDateTime', () => {
    afterEach(() => {
        vi.useRealTimers();
    });

    it.each([
        { value: '2026-12-27T05:23:15.716Z', refreshed: '7 seconds ago', nextTick: '47 seconds ago' },
        { value: '2026-12-27T05:23:35.000Z', refreshed: 'in 12 seconds', nextTick: '28 seconds ago' }
    ])('updates $value immediately and keeps the original clock interval', ({ value, refreshed, nextTick }) => {
        vi.useFakeTimers({ toFake: ['Date', 'setInterval', 'clearInterval'] });
        vi.setSystemTime(new Date('2026-12-27T05:23:03.000Z'));
        TestBed.configureTestingModule({
            imports: [RelativeDateTime],
            providers: [
                { provide: TranslocoService, useValue: { langChanges$: of('en'), getActiveLang: () => 'en' } },
                { provide: TranslocoLocaleService, useValue: { localeChanges$: of('en-US'), getLocale: () => 'en-US', localizeDate: (date: Date) => date.toISOString() } }
            ]
        });
        const fixture = TestBed.createComponent(RelativeDateTime);
        fixture.componentRef.setInput('value', '2026-12-27T05:22:33.000Z');
        fixture.detectChanges();
        const time = fixture.nativeElement.querySelector('time') as HTMLTimeElement;
        expect(time.textContent?.trim()).toBe('30 seconds ago');

        vi.advanceTimersByTime(20_000);
        fixture.componentRef.setInput('value', value);
        fixture.detectChanges();
        expect(time.textContent?.trim()).toBe(refreshed);
        expect(time.dateTime).toBe(value);
        expect(time.getAttribute('aria-label')).toBe(`${refreshed}. ${value}`);
        expect(vi.getTimerCount()).toBe(1);

        vi.advanceTimersByTime(40_000);
        fixture.detectChanges();
        expect(time.textContent?.trim()).toBe(nextTick);
        fixture.destroy();
        expect(vi.getTimerCount()).toBe(0);
    });
});
