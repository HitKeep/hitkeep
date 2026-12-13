import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { DASHBOARD_LOCALE_MAPPING } from '@core/i18n/supported-locales';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { SiteService } from '@features/sites/services/site.service';
import type { Annotation } from '@models/analytics.types';
import { EmbedService } from '@services/embed.service';
import { PermissionService } from '@services/permission.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';
import { DashboardComparisonNotes } from './comparison-notes';

describe('Dashboard comparison notes', () => {
    const at = (ms: number) => new Date(Date.UTC(2026, 0, 12, 12) + ms).toISOString();
    const interval = (from: number, to: number) => ({ from: at(from), to: at(to) });
    const baseline = interval(0, 899999);
    const gap = interval(900000, 1799999);
    const current = interval(1800000, 2699999);
    const periods = { siteId: 'a', baseline, current };
    const site = { id: 'a', user_id: 'user', domain: 'example.com', created_at: at(0) };
    const embedded = signal(false);
    let fixture: ComponentFixture<DashboardComparisonNotes>;
    let root: HTMLElement;
    let http: HttpTestingController;
    let notes: SiteAnnotationsService;

    function note(id: string, starts_at: string, ends_at?: string): Annotation {
        return { id, site_id: 'a', starts_at, ends_at, body: 'Site note ' + id, created_at: at(0) };
    }

    beforeEach(() => {
        embedded.set(false);
        TestBed.configureTestingModule({
            imports: [DashboardComparisonNotes, TranslocoTestingModule.forRoot({ langs: { en, de }, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true }, preloadLangs: true })],
            providers: [provideHttpClient(), provideHttpClientTesting(), provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: DASHBOARD_LOCALE_MAPPING }), { provide: EmbedService, useValue: { isEmbedMode: embedded } }]
        });
        http = TestBed.inject(HttpTestingController);
        TestBed.inject(SiteService).activeSite.set(site);
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { a: 'viewer', b: 'viewer' } });
        notes = TestBed.inject(SiteAnnotationsService);
        fixture = TestBed.createComponent(DashboardComparisonNotes);
        fixture.componentRef.setInput('periods', periods);
        root = fixture.nativeElement;
        TestBed.tick();
        // Only a chart can initiate the shared timeline request.
        http.expectNone(() => true);
    });

    afterEach(() => http.verify());

    const summary = () => root.querySelector('summary');
    const chips = () => Array.from(root.querySelectorAll<HTMLButtonElement>('app-annotation-strip button'));
    const timeline = (id: string) => http.expectOne((req) => req.method === 'GET' && req.url === '/api/sites/' + id + '/annotations');

    async function load(items: Annotation[]) {
        notes.load();
        TestBed.tick();
        timeline('a').flush(items);
        await fixture.whenStable();
    }

    it.each([
        { instant: at(-1), label: null },
        { instant: baseline.from, label: en.comparison.baseline },
        { instant: baseline.to, label: en.comparison.baseline },
        { instant: gap.from, label: en.comparison.betweenPeriods },
        { instant: gap.to, label: en.comparison.betweenPeriods },
        { instant: current.from, label: en.comparison.currentPeriod },
        { instant: current.to, label: en.comparison.currentPeriod },
        { instant: at(2700000), label: null }
    ])('uses inclusive loaded bounds at $instant without extending an intraday bucket to a day', async ({ instant, label }) => {
        await load([note('point', instant)]);
        if (!label) {
            expect(summary()).toBeNull();
            return;
        }
        expect(summary()?.textContent).toContain(label);
        expect(summary()?.querySelectorAll('.tabular-nums')).toHaveLength(1);
        expect(chips()).toHaveLength(1);
    });

    it('lists a spanning range only once, keeps chronological order and opens the original note for a viewer', async () => {
        const spanning = note('range', at(-1000), at(3000000));
        await load([note('later', current.from), spanning, note('outside', at(-2000), at(-1)), note('invalid', current.to, baseline.from), note('bad', 'invalid'), note('bad-end', current.from, 'invalid')]);
        expect(summary()?.textContent).toContain(en.comparison.reviewSiteNotes);
        expect(summary()?.textContent).not.toContain(spanning.body);
        expect(Array.from(summary()!.querySelectorAll('.tabular-nums'), (element) => element.textContent)).toEqual([baseline, gap, current].map((period) => formatCompactComparisonPeriod(period, 'en-US')));
        summary()!.click();
        const [range, point] = chips();
        expect(chips()).toHaveLength(2);
        expect(range.getAttribute('aria-label')).toContain(spanning.body);
        expect(range.querySelector('.annotation-chip__mark--range')).not.toBeNull();
        expect(point.querySelector('.annotation-chip__mark--range')).toBeNull();
        range.focus();
        range.click();
        expect(notes.canWrite()).toBe(false);
        expect(notes.draft()).toMatchObject({ id: spanning.id, body: spanning.body, startsAt: new Date(spanning.starts_at), endsAt: new Date(spanning.ends_at!) });
        http.expectNone(() => true);
    });

    it('handles later custom baselines, adjacent periods and overlap without inventing a gap or repeating a note', async () => {
        fixture.componentRef.setInput('periods', { siteId: 'a', current: baseline, baseline: current });
        await load([note('late', current.from)]);
        expect(summary()?.textContent).toContain(en.comparison.baseline);
        expect(summary()?.textContent).not.toContain(en.comparison.currentPeriod);
        for (const earlier of [interval(0, 1799999), interval(0, 1800000), interval(0, 3000000)]) {
            fixture.componentRef.setInput('periods', { ...periods, baseline: earlier });
            await fixture.whenStable();
            expect(summary()?.textContent).toContain(en.comparison.currentPeriod);
            expect(summary()?.textContent).not.toContain(en.comparison.betweenPeriods);
            expect(summary()?.querySelectorAll('.tabular-nums')).toHaveLength(earlier.to === gap.to ? 1 : 2);
            expect(chips()).toHaveLength(1);
        }
    });

    it('includes ranges touching the outer bounds and hides malformed or reversed report windows', async () => {
        await load([note('left', at(-1000), baseline.from), note('right', current.to, at(3000000))]);
        expect(chips()).toHaveLength(2);
        expect(summary()?.textContent).not.toContain(en.comparison.betweenPeriods);
        for (const invalid of [interval(1, 0), { from: 'invalid', to: current.to }]) {
            fixture.componentRef.setInput('periods', { ...periods, current: invalid });
            await fixture.whenStable();
            expect(summary()).toBeNull();
        }
    });

    it('shows localized gap dates and fits long notes on a narrow display', async () => {
        root.style.width = '240px';
        await load([{ ...note('gap', gap.from, gap.to), body: 'X'.repeat(280) }]);
        expect(summary()?.textContent).toContain(formatCompactComparisonPeriod(gap, 'en-US'));
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(summary()?.textContent).toContain(de.comparison.reviewSiteNotes);
        expect(summary()?.textContent).toContain(de.comparison.betweenPeriods);
        expect(summary()?.textContent).toContain(formatCompactComparisonPeriod(gap, 'de-DE'));
        summary()!.click();
        const button = chips()[0];
        expect(button.getBoundingClientRect().height).toBeGreaterThanOrEqual(40);
        expect(root.scrollWidth).toBeLessThanOrEqual(root.clientWidth + 1);
    });

    it('ignores mismatched notes and guards a stale selection before a site switch renders', async () => {
        await load([note('a', gap.from), { ...note('b', current.from), site_id: 'b' }]);
        expect(chips()).toHaveLength(1);
        expect(summary()?.textContent).not.toContain(en.comparison.currentPeriod);
        const stale = chips()[0];
        TestBed.inject(SiteService).activeSite.set({ ...site, id: 'b' });
        stale.click();
        expect(notes.draft()).toBeNull();
        TestBed.tick();
        expect(summary()).toBeNull();
        timeline('b').flush([{ ...note('b', current.from), site_id: 'b' }]);
        await fixture.whenStable();
        expect(summary()).toBeNull();
        fixture.componentRef.setInput('periods', { ...periods, siteId: 'b' });
        await fixture.whenStable();
        expect(summary()?.textContent).toContain(en.comparison.currentPeriod);
        expect(summary()?.textContent).not.toContain(en.comparison.betweenPeriods);
    });

    it.each(['share', 'embed', 'revoked', 'switching'])('removes a loaded hint and blocks the old note on %s', async (mode) => {
        await load([note('a', gap.to)]);
        const stale = chips()[0];
        if (mode === 'share') TestBed.inject(ShareService).setToken('fixture');
        if (mode === 'embed') embedded.set(true);
        if (mode === 'revoked') TestBed.inject(PermissionService).permissions.set(null);
        if (mode === 'switching') TestBed.inject(TeamService).isSwitching.set(true);
        stale.click();
        await fixture.whenStable();
        expect(notes.draft()).toBeNull();
        expect(root.querySelector('details, button')).toBeNull();
        http.expectNone(() => true);
    });

    it('stays silent while notes are unavailable', async () => {
        notes.load();
        TestBed.tick();
        expect(summary()).toBeNull();
        timeline('a').flush({}, { status: 403, statusText: 'Forbidden' });
        await fixture.whenStable();
        expect(summary()).toBeNull();
        http.expectNone(() => true);
    });
});
