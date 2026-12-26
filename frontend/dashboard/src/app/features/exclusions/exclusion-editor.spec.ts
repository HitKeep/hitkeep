import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import en from '../../../../public/i18n/en.json';
import { ExclusionEditor } from './exclusion-editor';

const scopes = [
    { kind: 'site', id: 'a', name: 'example.org', url: '/api/sites/a/exclusions' },
    { kind: 'team', id: 'b', name: 'Acme', url: '/api/user/teams/b/exclusions' },
    { kind: 'instance', name: '', url: '/api/admin/exclusions' }
] as const;

describe('Path exclusion preview', () => {
    let fixture: ComponentFixture<ExclusionEditor>;
    let editor: ExclusionEditor;
    let http: HttpTestingController;
    const dialog = () => document.querySelector<HTMLElement>('[role="dialog"]')!;
    const submit = () => dialog().querySelectorAll<HTMLButtonElement>('.dialog-shell-footer button')[1];
    const previewURL = '/api/user/exclusions/path-preview';

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [ExclusionEditor, TranslocoTestingModule.forRoot({ langs: { en }, translocoConfig: { availableLangs: ['en'], defaultLang: 'en' }, preloadLangs: true })],
            providers: [provideHttpClient(), provideHttpClientTesting(), provideTranslocoLocale({ langToLocaleMapping: { en: 'en-US' } })]
        }).compileComponents();
        http = TestBed.inject(HttpTestingController);
        fixture = TestBed.createComponent(ExclusionEditor);
        editor = fixture.componentInstance;
        http.expectOne('/api/user/current-ip').flush({ cidr: '192.0.2.1/32' });
    });

    afterEach(() => http.verify());

    async function selectScope(scope: (typeof scopes)[number]) {
        fixture.componentRef.setInput('scope', scope);
        TestBed.tick();
        http.expectOne((request) => request.method === 'GET' && request.url === scope.url).flush([]);
        await fixture.whenStable();
    }

    async function openPath(path: string) {
        editor['openAddDialog']();
        editor['form'].patchValue({ type: 'path', path });
        await fixture.whenStable();
        http.expectNone(previewURL);
        expect(submit().textContent).toContain(en.exclusionPath.preview);
        submit().click();
        const preview = http.expectOne({ method: 'POST', url: previewURL });
        expect(preview.request.body).toEqual({ path });
        return preview;
    }

    it.each(scopes)('requires confirmation for every root spelling in the $kind scope', async (scope) => {
        await selectScope(scope);
        for (const path of ['/', 'https://example.org', '/admin/..']) {
            const preview = await openPath(path);
            preview.flush({ path: '/' });
            await fixture.whenStable();
            expect(dialog().textContent).toContain(en.exclusionPath[scope.kind].replace('{{name}}', scope.name));
            expect(dialog().textContent).toContain(en.exclusionPath.warning);
            expect(dialog().querySelector('code')?.textContent).toBe('/');
            expect(submit().disabled).toBe(true);
            editor['addRule']();
            http.expectNone(scope.url);
            const checkbox = dialog().querySelector<HTMLInputElement>('input[type="checkbox"]')!;
            expect(document.activeElement).toBe(checkbox);
            checkbox.click();
            await fixture.whenStable();
            expect(submit().disabled).toBe(false);
            if (path !== '/admin/..') {
                dialog().querySelector<HTMLButtonElement>('.dialog-shell-footer button')!.click();
                await fixture.whenStable();
                http.expectNone(scope.url);
                continue;
            }
            submit().click();
            const create = http.expectOne({ method: 'POST', url: scope.url });
            expect(create.request.body).toMatchObject({ type: 'path', path: '/' });
            create.flush({ id: 'new', type: 'path', path: '/', created_at: '2026-04-05T00:00:00Z' });
        }
    });

    it.each(scopes)('shows and submits the normalized subtree without all-page confirmation for $kind', async (scope) => {
        await selectScope(scope);
        const preview = await openPath('/admin//users/..');
        preview.flush({ path: '/admin' });
        await fixture.whenStable();
        expect(dialog().textContent).toContain(en.exclusionPath.descendants);
        expect(dialog().querySelector('code')?.textContent).toBe('/admin');
        expect(dialog().querySelector('input[type="checkbox"]')).toBeNull();
        submit().click();
        const create = http.expectOne({ method: 'POST', url: scope.url });
        expect(create.request.body).toMatchObject({ type: 'path', path: '/admin' });
        create.flush({ id: 'new', type: 'path', path: '/admin', created_at: '2026-04-05T00:00:00Z' });
    });

    it('cancels obsolete previews and clears consent on edits and scope changes', async () => {
        await selectScope(scopes[0]);
        const stale = await openPath('/admin');
        editor['form'].controls.path.setValue('/');
        expect(stale.cancelled).toBe(true);
        editor['addRule']();
        http.expectOne(previewURL).flush({ path: '/' });
        await fixture.whenStable();
        dialog().querySelector<HTMLInputElement>('input[type="checkbox"]')!.click();
        editor['form'].controls.path.setValue('/admin/..');
        expect(editor['form'].controls.confirmAllPaths.value).toBe(false);
        editor['addRule']();
        const pending = http.expectOne(previewURL);
        await selectScope(scopes[1]);
        expect(pending.cancelled).toBe(true);
        expect(editor['isAddDialogVisible']()).toBe(false);
        expect(editor['pathPreview']()).toBe('');
    });

    it('keeps the editor open and blocks creation when preview fails', async () => {
        await selectScope(scopes[0]);
        const preview = await openPath('?query');
        preview.flush('untrusted error', { status: 400, statusText: 'Invalid' });
        await fixture.whenStable();
        expect(dialog().textContent).toContain(en.exclusionPath.failed);
        expect(dialog().textContent).not.toContain('untrusted error');
        expect(submit().textContent).toContain(en.exclusionPath.preview);
        submit().click();
        const pending = http.expectOne(previewURL);
        dialog().querySelector<HTMLButtonElement>('.dialog-shell-footer button')!.click();
        expect(pending.cancelled).toBe(true);
    });
});
