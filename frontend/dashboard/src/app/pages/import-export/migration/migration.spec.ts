import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { SiteService } from '@features/sites/services/site.service';
import { PermissionService } from '@services/permission.service';
import { TeamService } from '@services/team.service';
import en from '../../../../../public/i18n/en.json';
import { MigrationPage } from './migration';
import { MigrationJob, MigrationSite, MigrationsService } from './migrations.service';

const root = '/api/user/teams/team/migrations';
const site: MigrationSite = { id: 'one', domain: 'one.example', rows: 15, status: 'ready' };
const job: MigrationJob = {
    id: 'upload',
    direction: 'import',
    status: 'uploading',
    sites: [],
    created_at: '2026-01-01T12:00:00Z',
    expires_at: '2026-01-02T12:00:00Z',
    size_bytes: 4,
    received_bytes: 0
};

describe('Migration', () => {
    let fixture: ComponentFixture<MigrationPage>;
    let http: HttpTestingController;
    let page: MigrationPage;
    let permissions: PermissionService;

    beforeEach(() => {
        TestBed.configureTestingModule({
            imports: [
                MigrationPage,
                TranslocoTestingModule.forRoot({
                    langs: { en },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
                    preloadLangs: true
                })
            ],
            providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting()]
        });
        http = TestBed.inject(HttpTestingController);
        const teams = TestBed.inject(TeamService);
        teams.teams.set([{ id: 'team', name: 'Test', role: 'owner', logo_url: '', created_at: '' }]);
        teams.activeTeamId.set('team');
        permissions = TestBed.inject(PermissionService);
        permissions.applyPermissions({ active_team_id: 'team', active_team_role: 'owner', instance_role: 'user', permissions: {} });
        fixture = TestBed.createComponent(MigrationPage);
        page = fixture.componentInstance;
    });

    afterEach(() => http.verify());

    function load(sites: MigrationSite[] = [], max = 2) {
        fixture.detectChanges();
        http.expectOne(root).flush({ jobs: [], sites, max_sites: max, retention_days: 90 });
        fixture.detectChanges();
    }

    it('denies stale team ownership even to an instance administrator', () => {
        permissions.applyPermissions({ active_team_id: 'team', active_team_role: 'admin', instance_role: 'owner', permissions: { one: 'owner' } });
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain(en.importExport.migration.permission);
        http.expectNone(root);
    });

    it('exports explicit team sites and exposes a ready browser download', () => {
        TestBed.inject(SiteService).applySites([{ id: site.id, domain: site.domain, user_id: 'user', created_at: '' }]);
        load([site, { ...site, id: 'two', domain: 'two.example' }]);
        expect(page['selected']()).toEqual(['one']);
        page['selectAll']();
        page['start']();
        const create = http.expectOne({ url: root, method: 'POST' });
        expect(create.request.body).toEqual({ direction: 'export', site_ids: ['one', 'two'] });
        create.flush({ ...job, direction: 'export', status: 'ready' });
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('a[download]').getAttribute('href')).toBe(root + '/upload/download');
        permissions.permissions.set(null);
        fixture.detectChanges();
        expect(page['job']()).toBeNull();
        expect(fixture.nativeElement.querySelector('a[download]')).toBeNull();
    });

    it('allows a team with zero sites to stage files, excludes conflicts and checks capacity before confirmation', () => {
        load([], 1);
        expect(page['inbound']()).toBe(true);
        page['file'].set(new File(['test'], 'sites.hitkeep.zip'));
        page['upload']();
        const create = http.expectOne(root);
        expect(create.request.body).toEqual({ direction: 'import', size_bytes: 4 });
        create.flush(job);
        const chunk = http.expectOne(root + '/upload/chunks?offset=0');
        expect(chunk.request.body.size).toBe(4);
        chunk.flush({ ...job, received_bytes: 4 });
        http.expectOne(root + '/upload/validate').flush({
            ...job,
            status: 'review',
            sites: [site, { ...site, id: 'two' }, { ...site, id: 'three', status: 'exists' }, { ...site, id: 'four', status: 'retention' }]
        });
        fixture.detectChanges();
        expect(page['selected']()).toEqual(['one', 'two']);
        expect(page['canStart']()).toBe(false);
        expect(fixture.nativeElement.textContent).toContain(en.importExport.migration.retention);
        page['selected'].set(['one', 'three', 'four']);
        page['start']();
        http.expectNone(root + '/upload/start');
        expect(page['confirm']()).toBe('start');
        page['start']();
        const start = http.expectOne(root + '/upload/start');
        expect(start.request.body).toEqual({ site_ids: ['one'] });
        start.flush(null, { status: 403, statusText: 'Forbidden' });
        expect(page['job']()).toBeNull();
        expect(page['directory']()).toBeNull();
    });

    it('counts new sites exactly once when retrying a partial import', () => {
        load([], 1);
        const created = { ...site, id: 'dest' };
        page['job'].set({
            ...job,
            status: 'partial',
            sites: [
                { ...site, status: 'completed', new_site_id: created.id },
                { ...site, id: 'two', status: 'failed' }
            ]
        });
        page['selected'].set(['two']);
        expect(page['canStart']()).toBe(false);
        page['directory'].set({ sites: [created], jobs: [], max_sites: 2, retention_days: 90 });
        expect(page['canStart']()).toBe(true);
    });

    it('compares an interrupted prefix again and never validates a rejected chunk', () => {
        let failed = false;
        TestBed.inject(MigrationsService)
            .upload('team', new File(['test'], 'sites.hitkeep.zip'), { ...job, received_bytes: 4 })
            .subscribe({ error: () => (failed = true) });
        http.expectOne(root + '/upload/chunks?offset=0').flush(null, { status: 409, statusText: 'Conflict' });
        expect(failed).toBe(true);
        http.expectNone(root + '/upload/validate');
    });

    it('cancels active uploads when the owner leaves the team', () => {
        load();
        page['file'].set(new File(['test'], 'sites.hitkeep.zip'));
        page['upload']();
        http.expectOne(root).flush(job);
        const chunk = http.expectOne(root + '/upload/chunks?offset=0');
        TestBed.inject(TeamService).isSwitching.set(true);
        fixture.detectChanges();
        expect(chunk.cancelled).toBe(true);
        expect(page['file']()).toBeNull();
    });
});
