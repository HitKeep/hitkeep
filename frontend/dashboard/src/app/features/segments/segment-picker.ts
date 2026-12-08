import { NgTemplateOutlet } from '@angular/common';
import { HttpClient, HttpErrorResponse } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, ElementRef, inject, input, output, signal } from '@angular/core';
import { takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe } from '@jsverse/transloco';
import { AutoFocus } from '@openng/optimus-ui/autofocus';
import { ButtonModule } from '@openng/optimus-ui/button';
import { Message } from '@openng/optimus-ui/message';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { Observable, Subscription } from 'rxjs';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { FilterRule } from '@core/analytics/filter-rules';

interface Segment {
    id: string;
    name: string;
    filters: FilterRule[];
    revision: number;
}

type Action = 'save' | 'rename' | 'update' | 'delete';

@Component({
    selector: 'app-segment-picker',
    imports: [AutoFocus, ButtonModule, DialogShell, FormsModule, InputTextModule, Message, NgTemplateOutlet, TranslocoPipe],
    templateUrl: './segment-picker.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SegmentPicker {
    readonly site = input.required<string>();
    readonly editable = input(false);
    readonly rules = input.required<FilterRule[]>();
    readonly ruleLabel = input.required<(rule: FilterRule) => string>();
    readonly applied = output<FilterRule[]>();
    private readonly http = inject(HttpClient);
    private readonly destroyRef = inject(DestroyRef);
    private readonly host = inject<ElementRef<HTMLElement>>(ElementRef);
    protected readonly visible = signal(false);
    protected readonly list = signal<Segment[] | null>(null);
    protected readonly search = signal('');
    protected readonly matches = computed(() => (this.list() ?? []).filter((s) => s.name.toLocaleLowerCase().includes(this.search().trim().toLocaleLowerCase())));
    protected readonly action = signal<Action | null>(null);
    protected readonly selected = signal<Segment | null>(null);
    protected readonly draft = signal('');
    private readonly pendingKind = signal<'read' | 'write' | null>(null);
    protected readonly busy = computed(() => this.pendingKind() !== null);
    private pending?: Subscription;
    protected readonly writing = computed(() => this.pendingKind() === 'write');
    protected readonly needsReload = signal(false);
    protected readonly error = signal('');
    protected readonly preview = computed(() => (this.action() === 'rename' || this.action() === 'delete' ? (this.selected()?.filters ?? []) : this.rules()));
    protected readonly canSave = computed(() => this.rules().length > 0 && this.rules().length <= 12);
    protected readonly nameTooLong = computed(() => [...this.draft().trim()].length > 80);
    protected readonly canSubmit = computed(() => {
        if (!this.editable() || this.busy() || this.needsReload()) return false;
        const action = this.action();
        if ((action === 'save' || action === 'rename') && (!this.draft().trim() || this.nameTooLong())) return false;
        return action === 'save' || action === 'update' ? this.canSave() : action !== null;
    });

    private get url() {
        return `/api/sites/${this.site()}/segments`;
    }

    protected open() {
        this.visible.set(true);
        this.search.set('');
        this.load();
    }
    protected changeVisibility(visible: boolean) {
        this.visible.set(visible);
        if (!visible) {
            this.pending?.unsubscribe();
            this.pendingKind.set(null);
        }
    }
    protected restoreFocus() {
        this.host.nativeElement.querySelector('button')?.focus();
    }
    protected load() {
        this.action.set(null);
        this.selected.set(null);
        this.needsReload.set(false);
        this.list.set(null);
        this.request(this.http.get<Segment[]>(this.url), (items) => this.list.set(items));
    }
    protected retry() {
        const selected = this.selected();
        if (selected && this.needsReload() && this.error() !== 'missing') {
            this.request(this.http.get<Segment>(this.url + '/' + selected.id), (current) => {
                this.needsReload.set(false);
                this.selected.set(current);
                if (this.action() !== 'rename') this.draft.set(current.name);
            });
        } else {
            this.load();
        }
    }
    protected apply(segment: Segment) {
        this.request(this.http.get<Segment>(this.url + '/' + segment.id), (current) => {
            this.applied.emit(current.filters);
            this.visible.set(false);
        });
    }
    protected edit(action: Action, segment: Segment | null = null) {
        this.error.set('');
        this.needsReload.set(false);
        this.action.set(action);
        this.selected.set(segment);
        this.draft.set(segment?.name ?? '');
    }
    protected submit() {
        const action = this.action();
        if (!this.canSubmit()) return;
        const selected = this.selected();
        const refresh = () => this.load();
        if (action === 'save') {
            this.request(this.http.post<Segment>(this.url, { name: this.draft(), filters: this.rules() }), refresh, 'write');
        } else if (selected) {
            const url = this.url + '/' + selected.id;
            if (action === 'delete') {
                this.request(this.http.delete(url, { params: { revision: selected.revision } }), refresh, 'write');
            } else {
                this.request(this.http.put<Segment>(url, { name: this.draft(), filters: this.preview(), revision: selected.revision }), refresh, 'write');
            }
        }
    }
    private request<T>(req: Observable<T>, done: (result: T) => void, kind: 'read' | 'write' = 'read') {
        if (this.busy()) return;
        this.pendingKind.set(kind);
        this.error.set('');
        this.pending = req.pipe(takeUntilDestroyed(this.destroyRef)).subscribe({
            next: (result) => {
                this.pendingKind.set(null);
                done(result);
            },
            error: (error: HttpErrorResponse) => {
                this.pendingKind.set(null);
                const code = error.error?.error;
                if (code === 'stale' || code === 'missing') this.needsReload.set(true);
                this.error.set(['duplicate', 'stale', 'quota', 'missing', 'invalid'].includes(code) ? code : 'unavailable');
            }
        });
    }
}
