import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';

import { Setup } from '@pages/setup/setup';

describe('Setup', () => {
    let component: Setup;
    let fixture: ComponentFixture<Setup>;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                Setup,
                TranslocoTestingModule.forRoot({
                    langs: { en: {} },
                    translocoConfig: {
                        availableLangs: ['en'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [provideHttpClient(), provideRouter([])]
        }).compileComponents();

        fixture = TestBed.createComponent(Setup);
        component = fixture.componentInstance;
        fixture.detectChanges();
    });

    it('announces setup errors', async () => {
        component['errorMessage'].set('setup.errors.unexpected');

        await fixture.whenStable();

        const element = fixture.nativeElement as HTMLElement;
        expect(element.querySelector('[role="alert"]')?.textContent).toContain('setup.errors.unexpected');
        const help = element.querySelector('#setup-password-help');
        expect(help?.textContent).toContain('password.reset.minimumLength');
        expect(help?.getAttribute('role')).not.toBe('alert');
    });
});
