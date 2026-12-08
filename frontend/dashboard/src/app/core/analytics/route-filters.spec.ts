import { Location } from '@angular/common';
import { provideLocationMocks } from '@angular/common/testing';
import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { injectRouteFilters } from './route-filters';

it('retains unrelated URL parameters and restores ordered rules through history and fresh report state', async () => {
    TestBed.configureTestingModule({ imports: [TranslocoTestingModule.forRoot({ langs: { en: {} }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' } })], providers: [provideRouter([]), provideLocationMocks()] });
    const router = TestBed.inject(Router);
    router.setUpLocationChangeListener();
    await router.navigate([], { queryParams: { goal: 'signup', from: '2026-01-01', filter: 'path:/old' } });
    const state = TestBed.runInInjectionContext(injectRouteFilters);
    await state.set([...state.rules(), { type: 'path', operator: 'contains', value: 'city' }]);
    const bookmarked = router.url;
    const restored = TestBed.runInInjectionContext(injectRouteFilters);
    expect(restored.rules()).toEqual(state.rules());
    const location = TestBed.inject(Location);
    location.back();
    await expect.poll(() => restored.rules()).toEqual([{ type: 'path', value: '/old' }]);
    location.forward();
    await expect.poll(() => router.url).toBe(bookmarked);
    expect(router.parseUrl(router.url).queryParams).toMatchObject({ goal: 'signup', from: '2026-01-01', filter: ['path:/old', 'path[contains]:city'] });
});
