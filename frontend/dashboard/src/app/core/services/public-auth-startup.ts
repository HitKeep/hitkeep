import type { ActivatedRouteSnapshot } from '@angular/router';
import { catchError, defer, Observable, of, shareReplay, timeout } from 'rxjs';
import type { SystemStatus } from '@models/analytics.types';
import type { AnalyticsService } from './analytics.service';
import { ROUTE_CRITICAL_REQUEST_TIMEOUT_MS } from './application-error-navigation.service';
import type { AuthService, SocialProvidersResponse, SSOAvailability } from './auth.service';

interface PublicAuthStartup {
    status: Observable<SystemStatus>;
    social: Observable<SocialProvidersResponse>;
    sso: Observable<SSOAvailability>;
}

// The guard and the lazy page share a snapshot. A new navigation gets fresh eligibility and methods.
const startups = new WeakMap<ActivatedRouteSnapshot, PublicAuthStartup>();

export function preparePublicAuth(route: ActivatedRouteSnapshot, analytics: AnalyticsService, auth: AuthService): PublicAuthStartup {
    // The router unsubscribes on the first guard result. Keep these bounded, single-response reads
    // alive through component creation, including the fallback when optional discovery fails.
    const startup = {
        status: analytics.getSystemStatus().pipe(shareReplay(1)),
        social: defer(() => auth.getSocialProviders()).pipe(
            timeout({ first: ROUTE_CRITICAL_REQUEST_TIMEOUT_MS }),
            catchError(() => of({ providers: [], signup_enabled: false })),
            shareReplay(1)
        ),
        sso: defer(() => auth.getSSOAvailability()).pipe(
            timeout({ first: ROUTE_CRITICAL_REQUEST_TIMEOUT_MS }),
            catchError(() => of({ enabled: false })),
            shareReplay(1)
        )
    };
    startups.set(route, startup);
    return startup;
}

export function publicAuthStartup(route: ActivatedRouteSnapshot): PublicAuthStartup | undefined {
    return startups.get(route);
}
