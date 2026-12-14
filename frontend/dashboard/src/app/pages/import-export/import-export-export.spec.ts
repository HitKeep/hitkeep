import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { vi } from 'vitest';

import { SiteService } from '@features/sites/services/site.service';
import { PermissionService } from '@services/permission.service';
import en from '../../../../public/i18n/en.json';
import de from '../../../../public/i18n/de.json';
import { ImportExportExportPage } from './import-export-export';

const site = { id: 'site-1', domain: 'example.org', user_id: 'user', created_at: '' };
const second = { ...site, id: 'site-2', domain: 'other.org' };

describe('ImportExportExportPage', () => {
    let fixture: ComponentFixture<ImportExportExportPage>;
    let http: HttpTestingController;
    let page: ImportExportExportPage;
    let element: HTMLElement;

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [
                ImportExportExportPage,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true },
                    preloadLangs: true
                })
            ],
            providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()]
        });
        TestBed.inject(SiteService).applySites([site, second]);
        TestBed.inject(SiteService).selectSite(site);
        http = TestBed.inject(HttpTestingController);
        fixture = TestBed.createComponent(ImportExportExportPage);
        page = fixture.componentInstance;
        element = fixture.nativeElement;
        vi.spyOn(URL, 'createObjectURL').mockReturnValue('blob:test-url');
        vi.spyOn(URL, 'revokeObjectURL').mockImplementation(() => undefined);
        vi.spyOn(HTMLAnchorElement.prototype, 'click').mockImplementation(() => undefined);
        fixture.detectChanges();
    });

    afterEach(() => {
        http.verify();
        vi.restoreAllMocks();
    });

    it('preselects the active site, preserves XLSX and prevents duplicate requests', () => {
        expect(page['siteId']()).toBe(site.id);
        expect(element.textContent).toContain(en.imports.ga4.takeout);
        expect(element.textContent).toMatch(/example-org-takeout-.*\.xlsx/);
        page['download']();
        page['download']();
        expect(page['busy']()).toBe(true);
        http.expectOne('/api/sites/site-1/takeout?format=xlsx').flush(new Blob([]));
        fixture.detectChanges();
        expect(element.textContent).toContain(en.importExport.export.started);
        expect(HTMLAnchorElement.prototype.click).toHaveBeenCalledOnce();
        expect(URL.revokeObjectURL).toHaveBeenCalledOnce();
    });

    it('keeps the chosen site local and clears incompatible compression', () => {
        page['siteId'].set(second.id);
        page['format'].set('csv');
        page['compressed'].set(true);
        expect(page['filename']()).toMatch(/other-org-.*\.csv\.gz$/);
        page['download']();
        http.expectOne('/api/sites/site-2/takeout?format=csv.gz').flush(new Blob([]));
        expect(TestBed.inject(SiteService).activeSite()).toEqual(site);
        page['format'].set('xlsx');
        expect(page['compressed']()).toBe(false);
        expect(page['state']()).toBe('idle');
        page['format'].set('parquet');
        expect(page['output']()).toBe('parquet');
        page['compressed'].set(true);
        expect(page['output']()).toBe('parquet-zstd');
        expect(page['filename']()).toMatch(/\.parquet$/);
    });

    it('checks account scope across teams and requires explicit confirmation', async () => {
        page['chooseScope'](true);
        fixture.detectChanges();
        page['download']();
        http.expectOne('/api/sites/by-team').flush([{ sites: [site] }, { sites: [second] }, { sites: [] }]);
        await fixture.whenStable();
        page['download']();
        expect(page['confirming']()).toBe(true);
        expect(page['accountCounts']()).toEqual({ sites: '2', teams: '2' });
        http.expectNone('/api/user/takeout?format=xlsx');
        page['download']();
        page['download']();
        http.expectOne('/api/user/takeout?format=xlsx').flush(new Blob([]));
        expect(page['confirming']()).toBe(false);
        expect(page['state']()).toBe('success');
    });

    it('warns instance administrators about sites outside their memberships', () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'admin', permissions: {} });
        page['chooseScope'](true);
        fixture.detectChanges();
        http.expectNone('/api/sites/by-team');
        expect(element.textContent).toContain(en.importExport.export.instanceNotice);
        page['download']();
        expect(page['confirming']()).toBe(true);
    });

    it('shows the separate DuckDB download only for data managers of the selected site', () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', permissions: { 'site-1': 'admin', 'site-2': 'viewer' } });
        fixture.detectChanges();
        expect(element.querySelector('a[download]')?.getAttribute('href')).toBe('/api/sites/site-1/takeout/duckdb');
        page['siteId'].set(second.id);
        fixture.detectChanges();
        expect(element.querySelector('a[download]')).toBeNull();
    });

    it('shows a recoverable failure and recomputes preview labels after switching languages', async () => {
        page['download']();
        http.expectOne('/api/sites/site-1/takeout?format=xlsx').flush(new Blob([]), { status: 500, statusText: 'Failed' });
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(element.textContent).toContain(de.importExport.export.siteExports.error);
        expect(element.textContent).toContain(de.importExport.export.uses.xlsx);
        expect(page['busy']()).toBe(false);
    });
});
