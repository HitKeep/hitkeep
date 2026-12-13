import { ChangeDetectionStrategy, Component, computed, effect, inject, linkedSignal, untracked } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { FormField, form, maxLength, validate } from '@angular/forms/signals';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoLocaleService } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { annotationTimestamp, annotationZone, compareAnnotationTimes, formatAnnotationWhen, isUtcDay, toDateTimeInputs } from '@features/annotations/annotation-dates';
import { SiteAnnotationsService, type AnnotationDraft, type AnnotationGranularity } from '@features/annotations/site-annotations.service';

const ANNOTATION_BODY_LIMIT = 280;

interface AnnotationFormModel {
    body: string;
    granularity: AnnotationGranularity;
    startDate: string;
    startTime: string;
    endDate: string;
    endTime: string;
}

function toFormModel(draft: AnnotationDraft | null): AnnotationFormModel {
    if (!draft) {
        return { body: '', granularity: 'day', startDate: '', startTime: '', endDate: '', endTime: '' };
    }
    const day = isUtcDay(draft.startsAt, draft.original?.starts_at) && (!draft.endsAt || isUtcDay(draft.endsAt, draft.original?.ends_at));
    const granularity = draft.id ? (day ? 'day' : 'hour') : draft.granularity;
    const start = toDateTimeInputs(draft.startsAt, granularity);
    const end = draft.endsAt ? toDateTimeInputs(draft.endsAt, granularity) : { date: '', time: '' };
    return { body: draft.body, granularity, startDate: start.date, startTime: start.time, endDate: end.date, endTime: end.time };
}

/** The one note editor for every chart; opened through SiteAnnotationsService. */
@Component({
    selector: 'app-annotation-dialog',
    changeDetection: ChangeDetectionStrategy.OnPush,
    // The note field borrows the input styles without an OptimusUI directive: pTextarea throws under Signal Forms,
    // and pInputText would show the empty field as invalid before the reader has typed anything.
    imports: [DialogShell, FormField, ButtonModule, InputTextModule, TranslocoPipe],
    template: `
        <app-dialog-shell
            [title]="title() | transloco"
            [visible]="draft() !== null"
            (visibleChange)="$event || close()"
            (closed)="annotations.restoreFocus()"
            [secondaryLabel]="(canWrite() ? 'common.actions.cancel' : 'common.actions.close') | transloco"
            [primaryLabel]="'common.actions.save' | transloco"
            [showPrimary]="canWrite()"
            [primaryDisabled]="noteForm().invalid()"
            [primaryLoading]="pending() === 'save'"
            [busy]="busy()"
            width="30rem"
            (primaryAction)="save()"
        >
            @if (canWrite() && draft()) {
                <form novalidate (submit)="save($event)" (input)="clearFeedback()" [attr.aria-busy]="busy()">
                    <fieldset [disabled]="busy()" class="flex min-w-0 flex-col gap-5 pt-1">
                        <div class="flex flex-col gap-2">
                            <label for="annotation-body" class="text-sm font-semibold text-[var(--p-text-color)]">{{ 'annotations.dialog.bodyLabel' | transloco }}</label>
                            <textarea
                                id="annotation-body"
                                rows="3"
                                class="p-inputtext p-component w-full resize-none"
                                [class.p-invalid]="showBodyError()"
                                [formField]="noteForm.body"
                                [placeholder]="'annotations.dialog.bodyPlaceholder' | transloco"
                                [attr.aria-describedby]="showBodyError() ? 'annotation-body-error' : 'annotation-body-hint'"
                                [attr.aria-invalid]="showBodyError() || null"
                                (keydown.control.enter)="save($event)"
                                (keydown.meta.enter)="save($event)"
                            ></textarea>
                            <div class="flex justify-between gap-3 text-xs text-[var(--p-text-muted-color)]">
                                @if (showBodyError()) {
                                    <span id="annotation-body-error" class="text-[var(--p-red-500)]" role="alert">{{ 'annotations.dialog.errors.bodyRequired' | transloco }}</span>
                                } @else {
                                    <span id="annotation-body-hint">{{ 'annotations.dialog.bodyHint' | transloco }}</span>
                                }
                                <span class="tabular-nums" [attr.aria-live]="remaining() <= 20 ? 'polite' : null">{{ 'annotations.dialog.remaining' | transloco: { count: remaining() } }}</span>
                            </div>
                        </div>

                        <fieldset class="grid min-w-0 grid-cols-1 gap-3 sm:grid-cols-2">
                            <legend class="sr-only">{{ 'annotations.dialog.whenLegend' | transloco }}</legend>
                            <div class="col-span-full flex flex-wrap items-center justify-between gap-2">
                                <small id="annotation-zone" class="text-[var(--p-text-muted-color)] [overflow-wrap:anywhere]">{{ zoneLabel() | transloco: { zone: zone() } }}</small>
                                @if (!hourly() && draft()?.id) {
                                    <p-button
                                        type="button"
                                        size="small"
                                        [text]="true"
                                        [label]="'annotations.dialog.setTime' | transloco"
                                        [disabled]="noteForm.startDate().invalid() || noteForm.endDate().invalid()"
                                        (onClick)="editTime(); startDate.focus()"
                                    />
                                }
                            </div>
                            <div class="flex min-w-0 flex-col gap-2">
                                <label for="annotation-start-date" class="text-sm font-semibold text-[var(--p-text-color)]">{{ 'annotations.dialog.startLabel' | transloco }}</label>
                                <input
                                    #startDate
                                    pInputText
                                    id="annotation-start-date"
                                    type="date"
                                    class="min-w-0 w-full"
                                    [formField]="noteForm.startDate"
                                    [attr.aria-invalid]="!startsAt() || null"
                                    [attr.aria-describedby]="startsAt() ? 'annotation-zone' : 'annotation-zone annotation-start-error'"
                                />
                                @if (hourly()) {
                                    <input
                                        pInputText
                                        id="annotation-start-time"
                                        type="time"
                                        step="1"
                                        class="min-w-0 w-full"
                                        [formField]="noteForm.startTime"
                                        [attr.aria-label]="'annotations.dialog.startTimeLabel' | transloco"
                                        [attr.aria-invalid]="!startsAt() || null"
                                        [attr.aria-describedby]="startsAt() ? 'annotation-zone' : 'annotation-zone annotation-start-error'"
                                    />
                                }
                                @if (!startsAt()) {
                                    <small id="annotation-start-error" class="text-[var(--p-red-500)]" role="alert">{{ 'annotations.dialog.errors.invalidDateTime' | transloco }}</small>
                                }
                            </div>
                            <div class="flex min-w-0 flex-col gap-2">
                                <label for="annotation-end-date" class="text-sm font-semibold text-[var(--p-text-color)]">
                                    {{ 'annotations.dialog.endLabel' | transloco }}
                                    <span class="font-normal text-[var(--p-text-muted-color)]">{{ 'annotations.dialog.optional' | transloco }}</span>
                                </label>
                                <input
                                    pInputText
                                    id="annotation-end-date"
                                    type="date"
                                    class="min-w-0 w-full"
                                    [formField]="noteForm.endDate"
                                    [attr.aria-invalid]="!!endError() || null"
                                    [attr.aria-describedby]="endError() ? 'annotation-zone annotation-end-error' : 'annotation-zone'"
                                />
                                @if (hourly() && noteForm.endDate().value()) {
                                    <input
                                        pInputText
                                        id="annotation-end-time"
                                        type="time"
                                        step="1"
                                        class="min-w-0 w-full"
                                        [formField]="noteForm.endTime"
                                        [attr.aria-label]="'annotations.dialog.endTimeLabel' | transloco"
                                        [attr.aria-invalid]="!!endError() || null"
                                        [attr.aria-describedby]="endError() ? 'annotation-zone annotation-end-error' : 'annotation-zone'"
                                    />
                                }
                                @if (endError(); as message) {
                                    <small id="annotation-end-error" class="text-[var(--p-red-500)]" role="alert">{{ message | transloco }}</small>
                                }
                            </div>
                        </fieldset>

                        @if (error()) {
                            <p class="m-0 text-sm text-[var(--p-red-500)]" role="alert">{{ error()! | transloco }}</p>
                        }

                        @if (draft()?.id) {
                            <div class="flex items-center gap-2 border-t border-[var(--p-content-border-color)] pt-4">
                                <p-button
                                    type="button"
                                    severity="danger"
                                    [text]="!confirmingDelete()"
                                    size="small"
                                    icon="pi pi-trash"
                                    [label]="(confirmingDelete() ? 'annotations.dialog.confirmDelete' : 'annotations.dialog.delete') | transloco"
                                    [loading]="pending() === 'delete'"
                                    (onClick)="remove()"
                                />
                                @if (confirmingDelete()) {
                                    <p-button type="button" [text]="true" severity="secondary" size="small" [label]="'common.actions.cancel' | transloco" (onClick)="confirmingDelete.set(false)" />
                                }
                            </div>
                        }
                    </fieldset>
                </form>
            } @else if (draft(); as note) {
                <div class="flex flex-col gap-2 pt-1">
                    <p class="m-0 text-xs font-medium uppercase tracking-wide text-[var(--p-text-muted-color)]">{{ readOnlyWhen() }}</p>
                    <small class="text-[var(--p-text-muted-color)] [overflow-wrap:anywhere]">{{ zoneLabel() | transloco: { zone: zone() } }}</small>
                    <p class="m-0 whitespace-pre-line break-words text-[var(--p-text-color)]">{{ note.body }}</p>
                </div>
            }
        </app-dialog-shell>
    `
})
export class AnnotationDialog {
    protected readonly annotations = inject(SiteAnnotationsService);
    private readonly locales = inject(TranslocoLocaleService);
    private readonly locale = toSignal(this.locales.localeChanges$, { initialValue: this.locales.getLocale() });

    protected readonly draft = this.annotations.draft;
    protected readonly canWrite = this.annotations.canWrite;
    protected readonly pending = linkedSignal({ source: this.draft, computation: (): 'save' | 'delete' | null => null });
    protected readonly busy = computed(() => this.pending() !== null);
    protected readonly error = linkedSignal({ source: this.draft, computation: (): string | null => null });
    protected readonly confirmingDelete = linkedSignal({ source: this.draft, computation: () => false });

    private readonly model = linkedSignal<AnnotationFormModel>(() => toFormModel(this.draft()));
    protected readonly hourly = computed(() => this.model().granularity === 'hour');
    protected readonly startsAt = computed(() => {
        const { startDate, startTime, granularity } = this.model();
        const draft = this.draft();
        return annotationTimestamp({ date: startDate, time: startTime }, granularity, draft?.original?.starts_at ?? draft?.startsAt.toISOString());
    });
    private readonly endsAt = computed(() => {
        const { endDate, endTime, granularity } = this.model();
        const draft = this.draft();
        return annotationTimestamp({ date: endDate, time: endTime }, granularity, draft?.original?.ends_at ?? draft?.endsAt?.toISOString());
    });
    protected readonly endError = computed(() => {
        if (!this.model().endDate) return null;
        const start = this.startsAt();
        const end = this.endsAt();
        if (!end) return 'annotations.dialog.errors.invalidDateTime';
        return start && compareAnnotationTimes(end, start) < 0 ? 'annotations.dialog.errors.endBeforeStart' : null;
    });
    protected readonly zoneLabel = computed(() => (this.hourly() ? 'annotations.dialog.localZone' : 'annotations.dialog.utcDates'));
    protected readonly zone = computed(() => (this.hourly() ? annotationZone(this.locale(), this.startsAt(), this.endsAt()) : ''));

    protected readonly noteForm = form(this.model, (note) => {
        validate(note.body, ({ value }) => (value().trim() ? null : { kind: 'required' }));
        maxLength(note.body, ANNOTATION_BODY_LIMIT);
        validate(note.startDate, () => (this.startsAt() ? null : { kind: 'invalidDateTime' }));
        validate(note.endDate, () => (this.endError() ? { kind: 'invalidEnd' } : null));
    });

    protected readonly title = computed(() => {
        const draft = this.draft();
        if (!this.canWrite()) {
            return 'annotations.dialog.viewTitle';
        }
        return draft?.id ? 'annotations.dialog.editTitle' : 'annotations.dialog.addTitle';
    });
    protected readonly remaining = computed(() => ANNOTATION_BODY_LIMIT - this.model().body.length);
    protected readonly showBodyError = computed(() => this.noteForm.body().touched() && this.noteForm.body().invalid());
    protected readonly readOnlyWhen = computed(() => {
        const draft = this.draft();
        if (!draft) {
            return '';
        }
        return formatAnnotationWhen({ starts_at: draft.startsAt.toISOString(), ends_at: draft.endsAt?.toISOString() }, this.model().granularity, this.locale());
    });

    constructor() {
        // The shared form survives dialog openings. Clear touched and dirty flags per draft.
        effect(() => {
            this.draft();
            untracked(() => this.noteForm().reset());
        });
    }

    protected clearFeedback(): void {
        this.error.set(null);
        this.confirmingDelete.set(false);
    }

    protected editTime(): void {
        const start = this.startsAt();
        const end = this.endsAt();
        if (!start || this.endError() || this.hourly() || !this.canWrite() || this.busy()) return;
        this.clearFeedback();
        this.model.set(toFormModel({ body: this.model().body, startsAt: new Date(start), endsAt: end ? new Date(end) : null, granularity: 'hour' }));
    }

    protected close(): void {
        if (!this.busy()) this.annotations.close();
    }

    protected async save(event?: Event): Promise<void> {
        event?.preventDefault();
        const draft = this.draft();
        if (!draft || !this.canWrite() || this.busy()) {
            return;
        }
        const startsAt = this.startsAt();
        if (!startsAt || this.noteForm().invalid()) {
            this.noteForm.body().markAsTouched();
            return;
        }
        const endsAt = this.endsAt();
        await this.mutate(draft, 'save', () =>
            this.annotations.save(draft, {
                starts_at: startsAt,
                ends_at: endsAt && compareAnnotationTimes(endsAt, startsAt) !== 0 ? endsAt : undefined,
                body: this.model().body.trim()
            })
        );
    }

    protected async remove(): Promise<void> {
        const draft = this.draft();
        if (!draft?.id || !this.canWrite() || this.busy()) {
            return;
        }
        if (!this.confirmingDelete()) {
            this.confirmingDelete.set(true);
            return;
        }
        await this.mutate(draft, 'delete', () => this.annotations.remove(draft));
    }

    private async mutate(draft: AnnotationDraft, action: 'save' | 'delete', request: () => Promise<void>): Promise<void> {
        this.pending.set(action);
        this.clearFeedback();
        try {
            await request();
            if (this.draft() === draft && this.canWrite()) this.annotations.close();
        } catch {
            if (this.draft() === draft && this.canWrite()) {
                this.error.set(action === 'save' ? 'annotations.dialog.errors.saveFailed' : 'annotations.dialog.errors.deleteFailed');
            }
        } finally {
            if (this.draft() === draft) this.pending.set(null);
        }
    }
}
