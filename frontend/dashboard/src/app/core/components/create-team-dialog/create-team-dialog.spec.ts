import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { CreateTeamDialog } from './create-team-dialog';

describe('CreateTeamDialog', () => {
    let component: CreateTeamDialog;
    let fixture: ComponentFixture<CreateTeamDialog>;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                CreateTeamDialog,
                TranslocoTestingModule.forRoot({
                    langs: { en: {} },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([])]
        }).compileComponents();

        fixture = TestBed.createComponent(CreateTeamDialog);
        component = fixture.componentInstance;
        component.visible.set(true);
        await fixture.whenStable();
    });

    it('clears the previous team name on reset', () => {
        const input = document.querySelector<HTMLInputElement>('#team-name')!;
        input.value = 'Old team';
        input.dispatchEvent(new Event('input'));
        component.resetForm();
        fixture.detectChanges();

        expect(input.value).toBe('');
    });

    it('keeps the dialog open and explains why an empty name cannot be submitted', async () => {
        const input = document.querySelector<HTMLInputElement>('#team-name')!;
        input.form!.requestSubmit();
        await fixture.whenStable();

        TestBed.inject(HttpTestingController).expectNone('/api/user/teams');
        expect(component.visible()).toBe(true);
        expect(input.form?.textContent).toContain('teams.createDialog.nameRequired');
    });
});
