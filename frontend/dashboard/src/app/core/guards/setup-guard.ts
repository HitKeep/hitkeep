import { inject } from '@angular/core';
import { CanActivateFn, Router } from '@angular/router';
import { catchError, map, of } from 'rxjs';

import { AnalyticsService } from '@services/analytics.service';
import { ApplicationErrorNavigationService } from '@services/application-error-navigation.service';
import { AuthService } from '@services/auth.service';
import { preparePublicAuth } from '@services/public-auth-startup';

export const setupGuard: CanActivateFn = (route, state) => {
    const analytics = inject(AnalyticsService);
    const router = inject(Router);
    const applicationErrors = inject(ApplicationErrorNavigationService);

    // Check if we are already on the setup page to avoid redirect loops
    const isSetupRoute = state.url.startsWith('/setup');

    const login = route.routeConfig?.path === 'login' ? preparePublicAuth(route, analytics, inject(AuthService)) : null;
    login?.social.subscribe();
    login?.sso.subscribe();
    const statusRequest = login?.status ?? analytics.getSystemStatus();
    return statusRequest.pipe(
        map((status) => {
            if (status.needs_setup) {
                return isSetupRoute ? true : router.createUrlTree(['/setup']);
            }
            return isSetupRoute ? router.createUrlTree(['/login']) : true;
        }),
        catchError((error: unknown) => of(applicationErrors.fromHttp(error, 'setup-status', state.url)))
    );
};
