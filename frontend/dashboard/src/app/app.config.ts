import { ApplicationConfig, inject, isDevMode, provideAppInitializer, provideBrowserGlobalErrorListeners, provideEnvironmentInitializer, provideZonelessChangeDetection } from '@angular/core';
import { provideRouter, withComponentInputBinding, withNavigationErrorHandler, withPreloading } from '@angular/router';
import { provideOptimus } from '@openng/optimus-ui/config';
import { en } from '@openng/optimus-ui-locale/js/en.js';

import { routes } from './app.routes';
import { provideHttpClient, withInterceptors } from '@angular/common/http';
import { authInterceptor } from '@core/interceptors/auth.interceptor';
import { basePathInterceptor } from '@core/interceptors/base-path.interceptor';
import { shareInterceptor } from '@core/interceptors/share.interceptor';
import { embedInterceptor } from '@core/interceptors/embed.interceptor';
import { provideTransloco } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { TranslocoHttpLoader } from './transloco-loader';
import { providePreloadUserLang } from '@core/i18n/preload-user-lang';
import { OptimusLocaleSyncService } from '@core/i18n/optimus-locale-sync.service';
import { DASHBOARD_LANGUAGE_CODES, DASHBOARD_LOCALE_MAPPING, DEFAULT_DASHBOARD_LANGUAGE, SOURCE_LOCALE } from '@core/i18n/supported-locales';
import { DashboardTitleService } from '@services/dashboard-title.service';
import { PreferencesService } from '@services/preferences.service';
import { ThemeManagerService } from '@services/theme-manager.service';
import { HitKeepPreset } from '@core/theme/hitkeep-preset';
import { ApplicationErrorNavigationService } from '@services/application-error-navigation.service';
import { SelectivePreloadingStrategy } from '@services/selective-preloading-strategy';

export const appConfig: ApplicationConfig = {
    providers: [
        provideBrowserGlobalErrorListeners(),
        provideZonelessChangeDetection(),
        provideHttpClient(withInterceptors([embedInterceptor, shareInterceptor, authInterceptor, basePathInterceptor])),
        provideRouter(
            routes,
            withPreloading(SelectivePreloadingStrategy),
            withComponentInputBinding({ unmatchedInputBehavior: 'undefinedIfStale' }),
            withNavigationErrorHandler((error) => inject(ApplicationErrorNavigationService).fromNavigation(error))
        ),
        provideOptimus({
            translation: en,
            theme: {
                preset: HitKeepPreset,
                options: { darkModeSelector: '.p-dark' }
            }
        }),
        provideTransloco({
            config: {
                availableLangs: DASHBOARD_LANGUAGE_CODES,
                defaultLang: DEFAULT_DASHBOARD_LANGUAGE,
                fallbackLang: DEFAULT_DASHBOARD_LANGUAGE,
                reRenderOnLangChange: true,
                flatten: {
                    aot: !isDevMode()
                },
                prodMode: !isDevMode()
            },
            loader: TranslocoHttpLoader
        }),
        provideTranslocoLocale({
            defaultLocale: SOURCE_LOCALE,
            langToLocaleMapping: DASHBOARD_LOCALE_MAPPING
        }),
        provideEnvironmentInitializer(() => inject(PreferencesService)),
        provideEnvironmentInitializer(() => inject(ThemeManagerService)),
        // Select the URL/browser language before the first catalog subscribers run.
        providePreloadUserLang(),
        provideAppInitializer(() => {
            inject(OptimusLocaleSyncService);
            inject(DashboardTitleService);
        })
    ]
};
