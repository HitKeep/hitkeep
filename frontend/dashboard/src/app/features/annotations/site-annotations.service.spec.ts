import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { vi } from 'vitest';

import type { Annotation } from '@models/analytics.types';
import { EmbedService } from '@services/embed.service';
import { PermissionService } from '@services/permission.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';
import { SiteService } from '@features/sites/services/site.service';
import { SiteAnnotationsService, type AnnotationDraft } from './site-annotations.service';

describe('SiteAnnotationsService', () => {
    const activeSite = signal({ id: 'a' });
    const permissions = signal({ instance_role: 'user', permissions: { a: 'editor', b: 'editor' } });
    const share = signal(false);
    const embed = signal(false);
    const timestamp = '2026-10-25T01:30:00.123456Z';
    const note: Annotation = { id: 'n1', site_id: 'a', starts_at: timestamp, created_at: timestamp, body: 'Release' };
    const input = { starts_at: timestamp, body: 'Revised' };
    const draft: AnnotationDraft = { body: '', startsAt: new Date(timestamp), endsAt: null, granularity: 'hour' };
    let notes: SiteAnnotationsService;
    let http: HttpTestingController;
    let trigger: HTMLButtonElement;

    function role(a: 'editor' | 'viewer') {
        permissions.set({ instance_role: 'user', permissions: { a, b: 'editor' } });
    }

    beforeEach(() => {
        activeSite.set({ id: 'a' });
        role('editor');
        share.set(false);
        embed.set(false);
        TestBed.configureTestingModule({
            providers: [
                provideHttpClient(),
                provideHttpClientTesting(),
                { provide: SiteService, useValue: { activeSite } },
                { provide: PermissionService, useValue: { permissions } },
                { provide: TeamService, useValue: {} },
                { provide: ShareService, useValue: { isShareMode: share } },
                { provide: EmbedService, useValue: { isEmbedMode: embed } }
            ]
        });
        notes = TestBed.inject(SiteAnnotationsService);
        http = TestBed.inject(HttpTestingController);
        trigger = document.createElement('button');
        document.body.appendChild(trigger);
    });

    afterEach(() => {
        trigger.remove();
        http.verify();
    });

    it('allows a viewer to read an existing site note but never write it or create a draft', async () => {
        role('viewer');
        notes.open(draft);
        expect(notes.draft()).toBeNull();
        notes.openExisting(note, 'day');
        const existing = notes.draft()!;
        expect(existing.body).toBe(note.body);
        expect(notes.canWrite()).toBe(false);
        await expect(notes.save(existing, input)).rejects.toThrow();
        await expect(notes.remove(existing)).rejects.toThrow();
        permissions.set({ instance_role: 'user', permissions: { a: '', b: 'editor' } });
        expect(notes.draft()).toBeNull();
        notes.openExisting(note, 'day');
        expect(notes.draft()).toBeNull();
    });

    it('allows an editor to create, edit and remove only the active draft', async () => {
        notes.open(draft);
        const create = notes.save(notes.draft()!, input);
        const post = http.expectOne({ method: 'POST', url: '/api/sites/a/annotations' });
        expect(post.request.body).toEqual(input);
        post.flush(note);
        await create;

        notes.openExisting(note, 'day');
        const original = notes.draft()!;
        expect(original.original?.starts_at).toBe(timestamp);
        notes.openExisting(note, 'hour');
        await expect(notes.save(original, input)).rejects.toThrow();
        await expect(notes.remove(original)).rejects.toThrow();
        const update = notes.save(notes.draft()!, input);
        http.expectOne({ method: 'PUT', url: '/api/sites/a/annotations/n1' }).flush(note);
        await update;
        const remove = notes.remove(notes.draft()!);
        http.expectOne({ method: 'DELETE', url: '/api/sites/a/annotations/n1' }).flush(null);
        await remove;
    });

    it('drops a stale marker and ignores a late write after loading another site', async () => {
        notes.load();
        TestBed.tick();
        http.expectOne((request) => request.url === '/api/sites/a/annotations').flush([note]);
        notes.openExisting(note, 'day', trigger);
        const original = notes.draft()!;
        const writing = notes.save(original, input);
        const pending = http.expectOne({ method: 'PUT', url: '/api/sites/a/annotations/n1' });
        activeSite.set({ id: 'b' });
        TestBed.tick();
        http.expectOne((request) => request.url === '/api/sites/b/annotations').flush([]);
        notes.openExisting(note, 'day');
        expect(notes.draft()).toBeNull();
        expect(notes.annotations()).toEqual([]);
        await expect(notes.remove(original)).rejects.toThrow();
        pending.flush(note);
        await writing;
        TestBed.tick();
        http.expectNone((request) => request.url === '/api/sites/b/annotations');
    });

    it.each(['permission', 'site', 'share', 'embed'] as const)('invalidates the draft and focus target on a %s change', async (change) => {
        const focus = vi.spyOn(trigger, 'focus');
        notes.openExisting(note, 'day', trigger);
        const original = notes.draft()!;
        if (change === 'permission') role('viewer');
        if (change === 'site') activeSite.set({ id: 'b' });
        if (change === 'share') share.set(true);
        if (change === 'embed') embed.set(true);
        expect(notes.draft()).toBeNull();
        await expect(notes.save(original, input)).rejects.toThrow();
        await expect(notes.remove(original)).rejects.toThrow();
        notes.restoreFocus();
        expect(focus).not.toHaveBeenCalled();
    });

    it('restores focus once for the closed draft and skips stale or detached targets', () => {
        const focus = vi.spyOn(trigger, 'focus');
        notes.open(draft, trigger);
        notes.close();
        notes.openExisting(note, 'hour', trigger);
        notes.restoreFocus();
        expect(focus).not.toHaveBeenCalled();
        notes.close();
        notes.restoreFocus();
        notes.restoreFocus();
        expect(focus).toHaveBeenCalledExactlyOnceWith({ preventScroll: true });
        notes.open(draft, trigger);
        notes.close();
        trigger.remove();
        notes.restoreFocus();
        expect(focus).toHaveBeenCalledTimes(1);
    });

    it('leaves focus alone if the reader moved elsewhere during the hide animation', () => {
        const next = document.createElement('button');
        document.body.appendChild(next);
        try {
            notes.open(draft, trigger);
            notes.close();
            next.focus();
            notes.restoreFocus();
            expect(document.activeElement).toBe(next);
        } finally {
            next.remove();
        }
    });
});
