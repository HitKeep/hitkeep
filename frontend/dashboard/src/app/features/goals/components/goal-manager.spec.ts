import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { page } from 'vitest/browser';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { By } from '@angular/platform-browser';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { Dialog } from '@openng/optimus-ui/dialog';
import { of, throwError } from 'rxjs';
import { vi } from 'vitest';
import { GoalManager } from './goal-manager';
import { AnalyticsService } from '@services/analytics.service';
import { Goal } from '@models/analytics.types';

describe('GoalManager', () => {
    let fixture: ComponentFixture<GoalManager>;
    const goal: Goal = { id: 'goal-1', site_id: 'site-1', name: 'Signup', type: 'event', value: 'signup', created_at: '2026-01-01T00:00:00Z' };
    const analytics = { createGoal: vi.fn(() => of(void 0)), updateGoal: vi.fn(() => of(goal)) };

    beforeEach(async () => {
        vi.clearAllMocks();
        await TestBed.configureTestingModule({
            imports: [
                GoalManager,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: { actions: { cancel: 'Cancel' }, columns: { name: 'Name', type: 'Type' } },
                            goals: {
                                manager: {
                                    addTitle: 'Add goal',
                                    editTitle: 'Edit goal',
                                    createAction: 'Create',
                                    saveAction: 'Save',
                                    namePlaceholder: 'Name',
                                    typePagePath: 'Path',
                                    typeCustomEvent: 'Event',
                                    urlPathLabel: 'Path',
                                    eventNameLabel: 'Event',
                                    urlPathPlaceholder: '/done',
                                    eventNamePlaceholder: 'signup',
                                    suggestionsHelp: 'Suggestions',
                                    errors: { save: 'Save failed' }
                                }
                            }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }
                })
            ],
            providers: [provideHttpClient(), provideHttpClientTesting(), { provide: AnalyticsService, useValue: analytics }]
        }).compileComponents();
        fixture = TestBed.createComponent(GoalManager);
        fixture.componentRef.setInput('window', { from: 'from', to: 'to' });
        fixture.componentRef.setInput('siteId', 'site-1');
        fixture.componentRef.setInput('visible', true);
        fixture.detectChanges();
        await fixture.whenStable();
    });

    afterEach(() => document.querySelectorAll('.p-dialog-mask, .p-dialog').forEach((element) => element.remove()));

    it('opens one CRUD dialog populated for an edit', async () => {
        fixture.componentRef.setInput('goal', goal);
        fixture.detectChanges();
        await fixture.whenStable();
        expect(document.body.textContent).toContain('Edit goal');
        expect((document.body.querySelector('#goal-name') as HTMLInputElement).value).toBe('Signup');
        expect(document.body.querySelectorAll('.p-dialog').length).toBe(1);
    });

    it('keeps the path lookup when typing starts before the dialog finishes opening', async () => {
        const http = TestBed.inject(HttpTestingController);
        const dialog = fixture.debugElement.query(By.directive(Dialog)).componentInstance as Dialog;
        await expect.poll(() => document.activeElement?.id).toBe('goal-name');
        const path = document.getElementById('goal-value') as HTMLInputElement;
        vi.useFakeTimers();
        try {
            path.focus();
            path.value = '/de';
            path.dispatchEvent(new Event('input', { bubbles: true }));
            // Replay the dialog's enter callback while the autocomplete is debouncing.
            dialog.onAfterEnter();
            vi.runOnlyPendingTimers();
            fixture.detectChanges();
            expect(document.activeElement).toBe(path);
            http.expectOne((req) => req.url === '/api/sites/site-1/breakdown' && req.params.get('search') === '/de').flush({ total: 0, items: [] });
            http.verify();
        } finally {
            vi.useRealTimers();
        }
    });

    it('saves a path selected from the site breakdown', async () => {
        const http = TestBed.inject(HttpTestingController);
        const input = page.getByRole('combobox', { name: 'Path', exact: true });
        await input.fill('/de');
        await vi.waitFor(() => http.expectOne((req) => req.url === '/api/sites/site-1/breakdown' && req.params.get('search') === '/de' && req.params.get('dimension') === 'page').flush({ total: 1, items: [{ name: '/deep/path' }] }));
        await page.getByRole('option', { name: '/deep/path' }).click();
        await page.getByLabelText('Name', { exact: true }).fill('Deep path');
        fixture.componentInstance['saveGoal']();
        expect(analytics.createGoal).toHaveBeenCalledWith('site-1', { name: 'Deep path', type: 'path', value: '/deep/path' });
    });

    it('keeps a failed form open with local feedback', async () => {
        analytics.createGoal.mockReturnValueOnce(throwError(() => new Error('failed')));
        (document.body.querySelector('#goal-name') as HTMLInputElement).value = 'Signup';
        (document.body.querySelector('#goal-name') as HTMLInputElement).dispatchEvent(new Event('input'));
        const value = document.body.querySelector('#goal-value') as HTMLInputElement;
        value.value = '/done';
        value.dispatchEvent(new Event('input'));
        fixture.detectChanges();
        (fixture.componentInstance as unknown as { saveGoal: () => void }).saveGoal();
        fixture.detectChanges();
        await fixture.whenStable();
        expect(document.body.textContent).toContain('Save failed');
        expect(document.body.querySelector('.p-dialog')).not.toBeNull();
    });
});
