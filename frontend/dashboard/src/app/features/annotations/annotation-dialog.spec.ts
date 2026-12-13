import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { vi } from 'vitest';
import { AnnotationDialog } from '@features/annotations/annotation-dialog';
import { SiteAnnotationsService, type AnnotationDraft } from '@features/annotations/site-annotations.service';
import de from '../../../../public/i18n/de.json';
import en from '../../../../public/i18n/en.json';

describe('AnnotationDialog', () => {
    let fixture: ComponentFixture<AnnotationDialog>;
    let notes: {
        draft: ReturnType<typeof signal<AnnotationDraft | null>>;
        canWrite: ReturnType<typeof signal<boolean>>;
        save: ReturnType<typeof vi.fn>;
        remove: ReturnType<typeof vi.fn>;
        restoreFocus: ReturnType<typeof vi.fn>;
        close: ReturnType<typeof vi.fn>;
    };

    const dialog = () => fixture.componentInstance as unknown as { save: () => Promise<void>; remove: () => Promise<void> };
    const body = () => document.body.querySelector<HTMLTextAreaElement>('#annotation-body');
    const field = (id: string) => document.getElementById('annotation-' + id)!;

    async function enter(id: string, value: string) {
        const input = field(id) as HTMLInputElement | HTMLTextAreaElement;
        input.value = value;
        input.dispatchEvent(new Event('input', { bubbles: true }));
        await fixture.whenStable();
    }

    beforeEach(async () => {
        notes = {
            draft: signal<AnnotationDraft | null>(null),
            canWrite: signal(true),
            save: vi.fn().mockResolvedValue(undefined),
            remove: vi.fn().mockResolvedValue(undefined),
            restoreFocus: vi.fn(),
            close: vi.fn(() => notes.draft.set(null))
        };
        await TestBed.configureTestingModule({
            imports: [AnnotationDialog, TranslocoTestingModule.forRoot({ langs: { en, de }, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true }, preloadLangs: true })],
            providers: [{ provide: SiteAnnotationsService, useValue: notes }, provideTranslocoLocale({ defaultLocale: 'en-US', langToLocaleMapping: { en: 'en-US', de: 'de-DE' } })]
        }).compileComponents();
        fixture = TestBed.createComponent(AnnotationDialog);
        await fixture.whenStable();
    });

    async function open(draft: Partial<AnnotationDraft> = {}) {
        notes.draft.set({ startsAt: new Date('2026-09-10T00:00:00Z'), endsAt: null, body: '', granularity: 'day', ...draft });
        await fixture.whenStable();
    }

    function pendingRequest() {
        let succeed!: () => void;
        let fail!: () => void;
        const promise = new Promise<void>((resolve, reject) => {
            succeed = resolve;
            fail = () => reject(new Error('Failed'));
        });
        return { promise, succeed, fail };
    }

    it('refuses an empty note without calling the API', async () => {
        await open({ body: '   ' });
        await dialog().save();
        expect(notes.save).not.toHaveBeenCalled();
    });

    it('saves a day range as UTC bucket starts and closes', async () => {
        await open({ body: ' Campaign ', endsAt: new Date('2026-09-14T00:00:00Z') });
        await dialog().save();
        expect(notes.save).toHaveBeenCalledWith(expect.objectContaining({ granularity: 'day' }), { starts_at: '2026-09-10T00:00:00.000Z', ends_at: '2026-09-14T00:00:00.000Z', body: 'Campaign' });
        expect(notes.close).toHaveBeenCalled();
    });

    it('keeps a timed range intact on a daily chart when only its text changes', async () => {
        const original = { starts_at: '2026-10-25T00:45:15.123456Z', ends_at: '2026-10-25T01:15:10.654321Z' };
        await open({ id: 'n1', startsAt: new Date(original.starts_at), endsAt: new Date(original.ends_at), original, body: 'Before' });
        expect(field('start-time').getAttribute('aria-describedby')).toContain('annotation-zone');
        expect(field('end-time').getAttribute('aria-label')).toBe(en.annotations.dialog.endTimeLabel);
        expect(field('zone').textContent).toContain(Intl.DateTimeFormat().resolvedOptions().timeZone);
        await enter('body', 'After');
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(field('zone').textContent).toContain(de.annotations.dialog.localZone.split('{{zone}}')[0]);
        await dialog().save();
        expect(notes.save).toHaveBeenCalledWith(expect.objectContaining({ id: 'n1' }), { ...original, body: 'After' });
    });

    it('edits local time and date on a daily chart without rounding the unchanged end', async () => {
        const endsAt = new Date(2026, 8, 11, 12, 45, 19, 230);
        await open({ id: 'n1', startsAt: new Date(2026, 8, 10, 9), endsAt, body: 'Rollout' });
        await enter('start-date', '2026-09-11');
        await enter('start-time', '12:46');
        expect(field('end-time').getAttribute('aria-invalid')).toBe('true');
        expect(field('end-error').textContent).toContain(en.annotations.dialog.errors.endBeforeStart);
        await dialog().save();
        expect(notes.save).not.toHaveBeenCalled();
        await enter('start-time', '12:15:30');
        await dialog().save();
        expect(notes.save).toHaveBeenCalledWith(expect.objectContaining({ id: 'n1' }), { starts_at: new Date(2026, 8, 11, 12, 15, 30).toISOString(), ends_at: endsAt.toISOString(), body: 'Rollout' });
    });

    it('retains UTC calendar dates for a day range opened on an hourly chart', async () => {
        await open({ id: 'n1', body: 'Launch', granularity: 'hour', endsAt: new Date('2026-09-14T00:00:00Z') });
        expect(field('start-time')).toBeNull();
        expect((field('start-date') as HTMLInputElement).value).toBe('2026-09-10');
        expect(field('zone').textContent).toContain(en.annotations.dialog.utcDates);
        await enter('end-date', '2026-09-12');
        await dialog().save();
        expect(notes.save).toHaveBeenCalledWith(expect.objectContaining({ id: 'n1' }), { starts_at: '2026-09-10T00:00:00.000Z', ends_at: '2026-09-12T00:00:00.000Z', body: 'Launch' });
    });

    it('keeps a timed end editable even when the start is midnight UTC and allows removing the range', async () => {
        await open({ id: 'n1', body: 'Release', endsAt: new Date('2026-09-10T00:30:00Z') });
        expect(field('end-time')).toBeTruthy();
        await enter('end-time', '');
        expect(field('end-error').textContent).toContain(en.annotations.dialog.errors.invalidDateTime);
        await dialog().save();
        expect(notes.save).not.toHaveBeenCalled();
        await enter('end-date', '');
        await dialog().save();
        expect(notes.save).toHaveBeenCalledWith(expect.objectContaining({ id: 'n1' }), { starts_at: '2026-09-10T00:00:00.000Z', ends_at: undefined, body: 'Release' });
    });

    it('allows a UTC midnight point to be edited as local time, keeping pending text', async () => {
        await open({ id: 'n1', body: 'Before' });
        await enter('body', 'After');
        const action = Array.from(document.body.querySelectorAll('button')).find((button) => button.textContent?.includes(en.annotations.dialog.setTime));
        action!.click();
        await fixture.whenStable();
        expect(field('start-time')).toBeTruthy();
        await enter('start-date', '2026-09-11');
        await enter('start-time', '14:25');
        await dialog().save();
        expect(notes.save).toHaveBeenCalledWith(expect.objectContaining({ id: 'n1' }), { starts_at: new Date(2026, 8, 11, 14, 25).toISOString(), ends_at: undefined, body: 'After' });
    });

    it('keeps the dialog open with an error when saving fails', async () => {
        notes.save.mockRejectedValueOnce(new Error('boom'));
        await open({ body: 'Launch' });
        await dialog().save();
        await fixture.whenStable();
        expect(notes.close).not.toHaveBeenCalled();
        expect(document.body.textContent).toContain(en.annotations.dialog.errors.saveFailed);
    });

    it('asks for a second click before deleting', async () => {
        await open({ id: 'n1', body: 'Launch' });
        await dialog().remove();
        expect(notes.remove).not.toHaveBeenCalled();
        await dialog().remove();
        expect(notes.remove).toHaveBeenCalledWith(expect.objectContaining({ id: 'n1' }));
    });

    it('shows the note read-only to people who cannot write', async () => {
        notes.canWrite.set(false);
        await open({ id: 'n1', body: 'Outage' });
        expect(body()).toBeNull();
        expect(document.body.textContent).toContain('Outage');
        await dialog().save();
        await dialog().remove();
        await dialog().remove();
        expect(notes.save).not.toHaveBeenCalled();
        expect(notes.remove).not.toHaveBeenCalled();
    });

    it('checks write access again when confirming a deletion', async () => {
        await open({ id: 'n1', body: 'Release' });
        await dialog().remove();
        notes.canWrite.set(false);
        await dialog().remove();
        expect(notes.remove).not.toHaveBeenCalled();
    });

    it('requires a fresh confirmation after the note has been edited', async () => {
        await open({ id: 'n1', body: 'Release' });
        await dialog().remove();
        await enter('body', 'Revised');
        await dialog().remove();
        expect(notes.remove).not.toHaveBeenCalled();
    });

    it.each(['save', 'remove'] as const)('ignores a late %s success while a replacement is saving', async (action) => {
        const first = pendingRequest();
        const second = pendingRequest();
        notes[action].mockReturnValueOnce(first.promise);
        notes.save.mockReturnValueOnce(second.promise);
        await open({ id: 'n1', body: 'Initial' });
        if (action === 'remove') await dialog().remove();
        const old = dialog()[action]();
        await open({ id: 'n1', body: 'Reopened' });
        const current = dialog().save();
        first.succeed();
        await old;
        await fixture.whenStable();
        expect(notes.close).not.toHaveBeenCalled();
        expect(body()?.value).toBe('Reopened');
        expect(body()?.matches(':disabled')).toBe(true);
        await dialog().save();
        await dialog().remove();
        await dialog().remove();
        expect(notes.save).toHaveBeenCalledTimes(action === 'save' ? 2 : 1);
        expect(notes.remove).toHaveBeenCalledTimes(action === 'remove' ? 1 : 0);
        second.succeed();
        await current;
        expect(notes.close).toHaveBeenCalledTimes(1);
    });

    it.each(['save', 'remove'] as const)('keeps a late %s error and delete confirmation out of a replacement', async (action) => {
        const first = pendingRequest();
        notes[action].mockReturnValueOnce(first.promise);
        await open({ id: 'n1', body: 'First' });
        if (action === 'remove') await dialog().remove();
        const old = dialog()[action]();
        await open({ id: 'n2', body: 'Second' });
        first.fail();
        await old;
        await fixture.whenStable();
        expect(notes.close).not.toHaveBeenCalled();
        expect(body()?.value).toBe('Second');
        expect(document.body.textContent).not.toContain(en.annotations.dialog.errors.saveFailed);
        expect(document.body.textContent).not.toContain(en.annotations.dialog.errors.deleteFailed);
        await dialog().remove();
        expect(notes.remove).toHaveBeenCalledTimes(action === 'remove' ? 1 : 0);
    });

    it('resets failed writes and touched state when starting a new draft', async () => {
        await open({ id: 'n1', body: 'Release' });
        notes.remove.mockRejectedValueOnce(new Error('Failed'));
        await dialog().remove();
        await dialog().remove();
        await fixture.whenStable();
        expect(document.body.textContent).toContain(en.annotations.dialog.errors.deleteFailed);
        await enter('body', '');
        await dialog().save();
        await fixture.whenStable();
        expect(body()?.getAttribute('aria-invalid')).toBe('true');
        await open();
        expect(document.body.textContent).not.toContain(en.annotations.dialog.errors.deleteFailed);
        expect(body()?.getAttribute('aria-invalid')).not.toBe('true');
    });
});
