import { HttpClient, HttpContext, HttpErrorResponse } from '@angular/common/http';
import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { catchError, map, of, switchMap, timeout } from 'rxjs';

import { SKIP_AUTH_REDIRECT } from '@core/interceptors/auth.interceptor';
import { getBaseLanguage } from '@core/i18n/locale-utils';
import { DASHBOARD_LANGUAGE_CODES } from '@core/i18n/supported-locales';
import { cloudBillingReviewUrl, cloudPurchaseIntent } from '@core/utils/cloud-purchase-intent';
import { AnalyticsService } from '@services/analytics.service';
import { ApplicationErrorNavigationService, ROUTE_CRITICAL_REQUEST_TIMEOUT_MS } from '@services/application-error-navigation.service';
import { AuthService } from '@services/auth.service';
import { preparePublicAuth } from '@services/public-auth-startup';

export const cloudSignupGuard: CanActivateFn = (route, state) => {
    const http = inject(HttpClient);
    const router = inject(Router);
    const auth = inject(AuthService);
    const applicationErrors = inject(ApplicationErrorNavigationService);
    const context = new HttpContext().set(SKIP_AUTH_REDIRECT, true);

    const startup = preparePublicAuth(route, inject(AnalyticsService), auth);
    return startup.status.pipe(
        switchMap((status) => {
            if (status.cloud?.hosted && status.cloud.signup_enabled) {
                const signup = route.routeConfig?.path === 'signup';
                if (signup) startup.social.subscribe();
                return http.get('/api/user/profile', { context }).pipe(
                    timeout({ first: ROUTE_CRITICAL_REQUEST_TIMEOUT_MS }),
                    map(() => {
                        auth.markAuthenticated();
                        const query = route.queryParamMap;
                        if (signup && query.get('oauth') !== '1' && !query.has('returnUrl')) {
                            const region = query.get('region')?.trim().toUpperCase();
                            const intent = cloudPurchaseIntent(query.get('plan'), query.get('billing'));
                            if (intent.plan !== 'free' && (!region || region === status.cloud?.jurisdiction?.toUpperCase())) return router.parseUrl(cloudBillingReviewUrl(intent));
                        }
                        return router.createUrlTree(['/dashboard']);
                    }),
                    catchError((error: unknown) => {
                        if (error instanceof HttpErrorResponse && error.status === 401) {
                            auth.markUnauthenticated();
                            return of(true);
                        }
                        return of(applicationErrors.fromHttp(error, 'cloud-signup-profile', state.url));
                    })
                );
            }
            if (status.needs_setup) {
                return of(router.createUrlTree(['/setup']));
            }
            const language = getBaseLanguage(route.queryParamMap?.get('lang') ?? '');
            const lang = DASHBOARD_LANGUAGE_CODES.find((code) => code === language);
            return of(router.createUrlTree(['/login'], { queryParams: lang ? { lang } : null }));
        }),
        catchError((error: unknown) => of(applicationErrors.fromHttp(error, 'cloud-signup-status', state.url)))
    );
};
