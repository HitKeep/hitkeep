import { provideHttpClient } from '@angular/common/http';
import { TestBed } from '@angular/core/testing';
import { ActivatedRoute, convertToParamMap, provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';

import { ForgotPassword } from './forgot-password';
import { ResetPassword } from './reset-password';

const translocoTestingModule = TranslocoTestingModule.forRoot({
    langs: { en: {} },
    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
    preloadLangs: true
});

describe('Password auth surfaces', () => {
    it('announces forgot-password errors', async () => {
        await TestBed.configureTestingModule({
            imports: [ForgotPassword, translocoTestingModule],
            providers: [provideHttpClient(), provideRouter([])]
        }).compileComponents();
        const fixture = TestBed.createComponent(ForgotPassword);
        fixture.componentInstance['errorMessage'].set('password.forgot.errors.unexpected');

        await fixture.whenStable();

        const element = fixture.nativeElement as HTMLElement;
        expect(element.querySelector('[role="alert"]')?.textContent).toContain('password.forgot.errors.unexpected');
    });

    it('announces reset-password errors', async () => {
        await TestBed.configureTestingModule({
            imports: [ResetPassword, translocoTestingModule],
            providers: [
                provideHttpClient(),
                provideRouter([]),
                {
                    provide: ActivatedRoute,
                    useValue: { snapshot: { queryParamMap: convertToParamMap({ token: 'reset-token' }) } }
                }
            ]
        }).compileComponents();
        const fixture = TestBed.createComponent(ResetPassword);
        fixture.componentInstance['errorMessage'].set('password.reset.errors.resetFailed');

        await fixture.whenStable();

        const element = fixture.nativeElement as HTMLElement;
        expect(element.querySelector('[role="alert"]')?.textContent).toContain('password.reset.errors.resetFailed');
        const help = element.querySelector('#reset-password-help');
        expect(help?.textContent).toContain('password.reset.minimumLength');
        expect(help?.getAttribute('role')).not.toBe('alert');
    });
});
