import { FormControl } from '@angular/forms';
import { TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { ConversionSubjectCard } from './conversion-subject-card';

describe('ConversionSubjectCard', () => {
    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                ConversionSubjectCard,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            subject: { label: 'Funnel' },
                            common: { searchPlaceholder: 'Search...' }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }
                })
            ]
        }).compileComponents();
    });

    it('shows and clears the current selection in the searchable report filter bar', async () => {
        const fixture = TestBed.createComponent(ConversionSubjectCard);
        fixture.componentRef.setInput('labelKey', 'subject.label');
        fixture.componentRef.setInput('description', '4 steps · / → /pricing → /signup → trial_started');
        fixture.componentRef.setInput('options', [
            { label: 'All funnels', value: null },
            { label: 'Acquisition Funnel', value: 'funnel-1' }
        ]);
        fixture.componentRef.setInput('control', new FormControl<string | null>('funnel-1'));
        fixture.componentRef.setInput('controlId', 'funnel-subject');
        fixture.componentRef.setInput('headingId', 'funnel-subject-heading');
        fixture.detectChanges();

        await fixture.whenStable();
        const bar = fixture.nativeElement as HTMLElement;
        const selector = bar.querySelector<HTMLElement>('[role="combobox"]')!;
        expect(bar.classList.contains('hk-report-filter-bar')).toBe(true);
        expect(bar.textContent).toContain('4 steps · / → /pricing → /signup → trial_started');
        expect(selector.textContent).toContain('Acquisition Funnel');
        expect(selector.getAttribute('aria-labelledby')).toBe('funnel-subject-heading');

        let selected: string | null | undefined;
        fixture.componentInstance.subjectChanged.subscribe((value) => (selected = value));
        selector.dispatchEvent(new KeyboardEvent('keydown', { code: 'Delete', bubbles: true }));
        fixture.detectChanges();
        expect(selected).toBeNull();
        expect(selector.textContent).toContain('All funnels');
    });
});
