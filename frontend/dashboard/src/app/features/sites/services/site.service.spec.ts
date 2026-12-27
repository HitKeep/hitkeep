import { TestBed } from '@angular/core/testing';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideHttpClient } from '@angular/common/http';
import { SiteService } from '@features/sites/services/site.service';
import { Site } from '@models/analytics.types';

describe('SiteService', () => {
    let service: SiteService;
    let httpMock: HttpTestingController;

    beforeEach(() => {
        TestBed.configureTestingModule({
            providers: [SiteService, provideHttpClient(), provideHttpClientTesting()]
        });
        service = TestBed.inject(SiteService);
        httpMock = TestBed.inject(HttpTestingController);
        localStorage.clear();
    });

    afterEach(() => {
        httpMock.verify();
    });

    it('should clear active site when the active team has no sites', () => {
        service.activeSite.set(site('site-1', 'example.com'));

        service.loadSites();

        const req = httpMock.expectOne('/api/sites');
        expect(req.request.method).toBe('GET');
        req.flush([]);

        expect(service.activeSite()).toBeNull();
        expect(service.sites()).toEqual([]);
    });

    it('exposes sites alphabetically by domain', () => {
        service.applySites([site('site-zeta', 'zeta.example.com'), site('site-alpha', 'alpha.example.com'), site('site-2', 'site2.example.com'), site('site-10', 'site10.example.com')]);

        expect(service.sites().map((entry) => entry.domain)).toEqual(['alpha.example.com', 'site2.example.com', 'site10.example.com', 'zeta.example.com']);
    });

    it('preserves API-order fallback active site while exposing an alphabetized list', () => {
        service.applySites([site('site-zeta', 'zeta.example.com'), site('site-alpha', 'alpha.example.com')]);

        expect(service.sites().map((entry) => entry.id)).toEqual(['site-alpha', 'site-zeta']);
        expect(service.activeSite()?.id).toBe('site-zeta');
    });

    it('adds created sites into the alphabetized list and selects the new site', () => {
        service.applySites([site('site-zeta', 'zeta.example.com'), site('site-alpha', 'alpha.example.com')]);

        service.createSite('middle.example.com').subscribe();

        const req = httpMock.expectOne('/api/sites');
        expect(req.request.method).toBe('POST');
        req.flush(site('site-middle', 'middle.example.com'));

        expect(service.sites().map((entry) => entry.domain)).toEqual(['alpha.example.com', 'middle.example.com', 'zeta.example.com']);
        expect(service.activeSite()?.id).toBe('site-middle');
    });

    it('renames a site domain and re-sorts the list and active site', () => {
        service.applySites([site('site-zeta', 'zeta.example.com'), site('site-alpha', 'alpha.example.com')]);
        service.selectSite(site('site-zeta', 'zeta.example.com'));

        service.renameSiteDomain('site-zeta', 'beta.example.com').subscribe();

        const req = httpMock.expectOne('/api/sites/site-zeta/domain');
        expect(req.request.method).toBe('PUT');
        expect(req.request.body).toEqual({ domain: 'beta.example.com' });
        req.flush(site('site-zeta', 'beta.example.com'));

        expect(service.sites().map((entry) => entry.domain)).toEqual(['alpha.example.com', 'beta.example.com']);
        expect(service.activeSite()?.domain).toBe('beta.example.com');
    });

    it('keeps the saved retention in the site list and updates only the matching selection', () => {
        const a = { ...site('a', 'a.example.com'), data_retention_days: 180, retention_synced_from_plan: true };
        const b = { ...site('b', 'b.example.com'), data_retention_days: 60 };
        service.applySites([a, b]);
        service.updateSiteRetention(a.id, 90).subscribe();
        const request = httpMock.expectOne('/api/sites/a/retention');
        expect(request.request.method).toBe('PUT');
        expect(request.request.body).toEqual({ days: 90 });
        expect(service.activeSite()).toEqual(a);
        request.flush(null);
        const saved = { ...a, data_retention_days: 90, retention_synced_from_plan: false };
        expect(service.activeSite()).toEqual(saved);
        expect(service.sites()).toEqual([saved, b]);

        service.updateSiteRetention(a.id, 80).subscribe();
        service.selectSite(b);
        httpMock.expectOne('/api/sites/a/retention').flush(null);
        expect(service.activeSite()).toEqual(b);
        expect(service.sites()).toEqual([{ ...saved, data_retention_days: 80 }, b]);
    });

    it('posts reset confirmation to the site stats reset endpoint', () => {
        service.resetSiteStats('site-1', 'example.com').subscribe((response) => {
            expect(response).toEqual({
                status: 'reset',
                rows_cleared: 12,
                imports_marked_deleted: 1,
                families_cleared: ['native']
            });
        });

        const req = httpMock.expectOne('/api/sites/site-1/stats/reset');
        expect(req.request.method).toBe('POST');
        expect(req.request.body).toEqual({ confirm_domain: 'example.com' });
        req.flush({
            status: 'reset',
            rows_cleared: 12,
            imports_marked_deleted: 1,
            families_cleared: ['native']
        });
    });

    it('loads site tracking domain options', () => {
        service.getTrackingDomainOptions('site-1').subscribe((response) => {
            expect(response.default_url).toBe('https://hitkeep.test/hk.js');
            expect(response.domains[0].hostname).toBe('analytics.example.com');
        });

        const req = httpMock.expectOne('/api/sites/site-1/tracking-domain-options');
        expect(req.request.method).toBe('GET');
        req.flush({
            site_id: 'site-1',
            team_id: 'team-1',
            default_url: 'https://hitkeep.test/hk.js',
            domains: [trackingDomain()]
        });
    });
});

function site(id: string, domain: string): Site {
    return {
        id,
        user_id: 'user-1',
        domain,
        created_at: '2026-01-01T00:00:00Z'
    };
}

function trackingDomain() {
    return {
        id: 'domain-1',
        team_id: 'team-1',
        hostname: 'analytics.example.com',
        verification_status: 'verified',
        target_status: 'verified',
        tls_mode: 'external',
        tls_status: 'verified',
        enabled: true,
        active: true,
        dns_txt_name: '_hitkeep-tracking.analytics.example.com',
        dns_txt_value: 'hitkeep-domain-verification=token',
        dns_target: 'hitkeep.test',
        created_at: '2026-01-01T00:00:00Z',
        updated_at: '2026-01-01T00:00:00Z'
    } as const;
}
