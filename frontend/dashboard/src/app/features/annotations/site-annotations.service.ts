import { computed, DOCUMENT, inject, linkedSignal, signal, Service } from '@angular/core';
import { HttpClient, httpResource } from '@angular/common/http';
import { firstValueFrom } from 'rxjs';
import { SITE_CAPABILITIES } from '@core/access/capabilities';
import type { Annotation, AnnotationInput } from '@models/analytics.types';
import { AccessService } from '@services/access.service';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';
import { SiteService } from '@features/sites/services/site.service';

/** Day charts pin notes to UTC bucket starts; hour charts keep the local clock time. */
export type AnnotationGranularity = 'day' | 'hour';

/** What the note dialog opens on: a new note (no id) or an existing one. */
export interface AnnotationDraft {
    id?: string;
    startsAt: Date;
    endsAt: Date | null;
    body: string;
    granularity: AnnotationGranularity;
    original?: Pick<Annotation, 'starts_at' | 'ends_at'>;
}

const TIMELINE_START = '2000-01-01T00:00:00Z';
const TIMELINE_LOOKAHEAD_MS = 400 * 86_400_000;

/**
 * The active site's notes for every chart on the page. One request covers the
 * site's whole timeline so charts with different windows share it and filter
 * locally. Share links are for outside readers, so notes stay off there.
 */
@Service()
export class SiteAnnotationsService {
    private readonly http = inject(HttpClient);
    private readonly sites = inject(SiteService);
    private readonly share = inject(ShareService);
    private readonly embed = inject(EmbedService);
    private readonly access = inject(AccessService);

    readonly siteId = computed(() => {
        if (this.share.isShareMode() || this.embed.isEmbedMode()) return null;
        const siteId = this.sites.activeSite()?.id;
        return siteId && this.access.canSite(siteId, SITE_CAPABILITIES.view) ? siteId : null;
    });

    /** Set by the first chart, so pages without charts never ask for notes. */
    private readonly wanted = signal(false);

    // ponytail: whole-timeline list per site; page by the chart window if a site collects thousands of notes.
    private readonly list = httpResource<Annotation[]>(() => {
        const siteId = this.siteId();
        if (!siteId || !this.wanted()) {
            return undefined;
        }
        return {
            url: `/api/sites/${siteId}/annotations`,
            params: { from: TIMELINE_START, to: new Date(Date.now() + TIMELINE_LOOKAHEAD_MS).toISOString() }
        };
    });

    readonly annotations = computed<Annotation[]>(() => {
        const siteId = this.siteId();
        return siteId && this.list.hasValue() ? this.list.value().filter((note) => note.site_id === siteId) : [];
    });

    readonly canWrite = computed(() => {
        const siteId = this.siteId();
        return !!siteId && this.access.canSite(siteId, SITE_CAPABILITIES.manageAnnotations);
    });

    /** Charts call this so notes load once the first one is on screen. */
    load(): void {
        this.wanted.set(true);
    }

    private readonly document = inject(DOCUMENT);

    /** Invalidate the draft and its return focus together on a site or permission change. */
    private readonly editor = linkedSignal({
        source: () => ({ siteId: this.siteId(), canWrite: this.canWrite() }),
        computation: (): { draft: AnnotationDraft | null; trigger: HTMLElement | null; closingFocus?: Element | null } => ({ draft: null, trigger: null })
    });
    readonly draft = computed(() => this.editor().draft);

    restoreFocus(): void {
        const { draft, trigger, closingFocus } = this.editor();
        // A previous hide animation can finish after the next editor has opened.
        if (draft || !trigger) return;
        this.editor.set({ draft: null, trigger: null });
        const active = this.document.activeElement;
        if (trigger.isConnected && (!active || active === this.document.body || active === closingFocus)) trigger.focus({ preventScroll: true });
    }

    open(draft: AnnotationDraft, trigger?: HTMLElement | null): void {
        if (this.canWrite()) this.openDraft(draft, trigger);
    }

    openExisting(annotation: Annotation, granularity: AnnotationGranularity, trigger?: HTMLElement | null): void {
        if (annotation.site_id !== this.siteId()) return;
        this.openDraft(
            {
                id: annotation.id,
                startsAt: new Date(annotation.starts_at),
                endsAt: annotation.ends_at ? new Date(annotation.ends_at) : null,
                body: annotation.body,
                granularity,
                original: { starts_at: annotation.starts_at, ends_at: annotation.ends_at }
            },
            trigger
        );
    }

    private openDraft(draft: AnnotationDraft, trigger?: HTMLElement | null): void {
        const active = this.document.activeElement;
        // Every opening has its own identity, even when reopening the same note.
        this.editor.set({ draft: { ...draft }, trigger: trigger ?? (active instanceof HTMLElement ? active : null) });
    }

    close(): void {
        this.editor.update((editor) => ({ ...editor, draft: null, closingFocus: this.document.activeElement }));
    }

    async save(draft: AnnotationDraft, input: AnnotationInput): Promise<void> {
        const siteId = this.writableSite(draft);
        const url = `/api/sites/${siteId}/annotations`;
        await firstValueFrom(draft.id ? this.http.put<Annotation>(`${url}/${draft.id}`, input) : this.http.post<Annotation>(url, input));
        if (this.siteId() === siteId) this.list.reload();
    }

    async remove(draft: AnnotationDraft): Promise<void> {
        const siteId = this.writableSite(draft);
        if (!draft.id) throw new Error('Cannot delete an unsaved annotation');
        await firstValueFrom(this.http.delete<void>(`/api/sites/${siteId}/annotations/${draft.id}`));
        if (this.siteId() === siteId) this.list.reload();
    }

    private writableSite(draft: AnnotationDraft): string {
        const siteId = this.siteId();
        if (!siteId || draft !== this.draft() || !this.canWrite()) {
            throw new Error('Annotation draft is no longer writable');
        }
        return siteId;
    }
}
