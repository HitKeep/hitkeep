import { computed, inject, Service } from '@angular/core';
import { injectActiveLang } from '@core/i18n/active-lang';
import { Router } from '@angular/router';
import { MenuItem } from '@openng/optimus-ui/api';
import { TranslocoService } from '@jsverse/transloco';
import { formatDurationInterval, localeForLanguage } from '@core/i18n/duration-format';
import { AuthService } from '@services/auth.service';
import { catchError, of } from 'rxjs';

@Service()
export class UserMenuService {
    private router = inject(Router);
    private auth = inject(AuthService);
    private transloco = inject(TranslocoService);
    readonly signingOut = this.auth.signingOut;
    readonly signOutFailed = this.auth.signOutFailed;
    private activeLanguage = injectActiveLang();

    readonly menuItems = computed<MenuItem[]>(() => {
        const language = this.activeLanguage();
        const session = this.auth.session();
        const expiry = session?.remembered && session.remember_expires_at ? Date.parse(session.remember_expires_at) : NaN;
        const sessionItems: MenuItem[] = session
            ? [
                  {
                      label: Number.isFinite(expiry)
                          ? this.transloco.translate('userMenu.rememberedSessionStatus', {
                                expiry: new Intl.DateTimeFormat(localeForLanguage(language), { dateStyle: 'medium', timeStyle: 'short' }).format(expiry)
                            })
                          : this.transloco.translate('userMenu.sessionStatus', {
                                remaining: formatDurationInterval(this.auth.sessionDisplayRemainingSeconds(), language)
                            }),
                      icon: 'pi pi-clock',
                      disabled: true
                  },
                  {
                      label: this.transloco.translate('userMenu.extendSession'),
                      icon: 'pi pi-refresh',
                      disabled: this.auth.sessionExtending() || !session.extendable,
                      command: () => this.extendSession()
                  }
              ]
            : [];

        return [
            {
                label: this.transloco.translate('userMenu.userSettings'),
                icon: 'pi pi-user',
                command: () => this.router.navigate(['/settings'])
            },
            {
                label: this.transloco.translate('oauth.applicationsTitle'),
                icon: 'pi pi-link',
                command: () => this.router.navigate(['/settings/connected-applications'])
            },
            ...sessionItems,
            { separator: true },
            {
                label: this.transloco.translate('userMenu.signOut'),
                icon: 'pi pi-sign-out',
                command: () => this.signOut()
            }
        ];
    });

    signOut() {
        this.auth.logout().subscribe({ error: () => undefined });
    }

    private extendSession() {
        if (this.auth.sessionExtending()) return;
        this.auth
            .extendSession()
            .pipe(catchError(() => of(null)))
            .subscribe();
    }
}
