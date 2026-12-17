import { HttpClient } from '@angular/common/http';
import { ChangeDetectionStrategy, Component, computed, DestroyRef, inject, input, linkedSignal, output, signal } from '@angular/core';
import { rxResource, takeUntilDestroyed } from '@angular/core/rxjs-interop';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { SelectModule } from '@openng/optimus-ui/select';
import { SplitButtonModule } from '@openng/optimus-ui/splitbutton';
import { finalize, map, of } from 'rxjs';
import { DialogShell } from '@components/dialog-shell/dialog-shell';
import { TAKEOUT_EXPORT_MENU_OPTIONS, buildTakeoutExportFilename, withTakeoutExportFormat, type TakeoutExportFormat } from '@core/export/export-formats';
import type { ReportFileFormat } from '@core/export/report-file';
import { injectActiveLang } from '@core/i18n/active-lang';
import { localeForLanguage } from '@core/i18n/duration-format';
import { EmbedService } from '@services/embed.service';
import { TakeoutDownloadService } from '@services/takeout-download.service';

export interface FullReportExport {
    url: string;
    domain?: string;
    dataset: 'events' | 'hits';
    title: string;
    /** A paginated report already knows its size. Events count native records on demand. */
    total?: number;
}

@Component({
    selector: 'app-report-export-dialog',
    imports: [DialogShell, FormsModule, SelectModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: `
        <app-dialog-shell
            [visible]="true"
            width="32rem"
            [title]="'common.reportExport.title' | transloco"
            [busy]="busy()"
            [secondaryLabel]="'common.actions.cancel' | transloco"
            [primaryLabel]="'common.reportExport.download' | transloco"
            primaryIcon="pi pi-download"
            [primaryDisabled]="all() && (!matches.hasValue() || !matches.value())"
            (primaryAction)="download()"
            (visibleChange)="!$event && closed.emit()"
        >
            <div class="flex flex-col gap-4">
                <p class="m-0 wrap-anywhere text-sm text-muted-color">{{ full().title }}</p>
                <div class="grid gap-2">
                    @for (option of [false, true]; track option) {
                        <label class="flex min-h-11 cursor-pointer items-center gap-3 rounded-border border border-surface px-3 py-2 text-sm">
                            <input type="radio" name="exportScope" [checked]="all() === option" (change)="setScope(option)" />
                            <span class="grow">{{ option ? ('common.reportExport.all' | transloco) : label() }}</span>
                            @if (!option) {
                                <strong class="tabular-nums">{{ number().format(count()) }}</strong>
                            } @else if (matches.hasValue()) {
                                <strong class="tabular-nums">{{ number().format(matches.value()) }}</strong>
                            } @else if (matches.isLoading()) {
                                <span role="status">{{ 'common.loading' | transloco }}</span>
                            }
                        </label>
                    }
                </div>
                <p class="m-0 text-sm text-muted-color">{{ (all() ? (full().dataset === 'events' ? 'common.reportExport.native' : 'common.reportExport.hits') : 'common.reportExport.local') | transloco }}</p>
                <p-select [ariaLabel]="'common.reportExport.format' | transloco" [options]="formats()" [ngModel]="format()" (ngModelChange)="format.set($event)" optionLabel="label" optionValue="format" appendTo="body" class="w-full" />
                @if (failed() || (all() && matches.error())) {
                    <p class="m-0 text-sm text-red-600 dark:text-red-300" role="alert">{{ 'dashboard.exportStatus.error' | transloco }}</p>
                }
            </div>
        </app-dialog-shell>
    `
})
export class ReportExportDialog {
    readonly full = input.required<FullReportExport>();
    readonly label = input.required<string>();
    readonly count = input.required<number>();
    readonly closed = output<void>();
    readonly local = output<ReportFileFormat>();
    readonly success = output<void>();
    private readonly http = inject(HttpClient);
    private readonly files = inject(TakeoutDownloadService);
    private readonly embed = inject(EmbedService);
    private readonly transloco = inject(TranslocoService);
    private readonly language = injectActiveLang();
    private readonly untilDestroyed = takeUntilDestroyed<string>();
    protected readonly busy = signal(false);
    protected readonly failed = signal(false);
    protected readonly all = signal(false);
    protected readonly format = signal<TakeoutExportFormat>('csv');
    protected readonly number = computed(() => new Intl.NumberFormat(localeForLanguage(this.language())));
    protected readonly matches = rxResource({
        params: () => this.full(),
        stream: ({ params }) =>
            params.total !== undefined
                ? of(params.total)
                : this.http.head(params.url, { observe: 'response' }).pipe(
                      map((response) => {
                          const count = response.headers.get('X-Total-Count');
                          if (!count || !/^\d+$/.test(count)) throw new Error('Invalid report count');
                          return Number(count);
                      })
                  )
    });
    protected readonly formats = computed(() => {
        this.language();
        return TAKEOUT_EXPORT_MENU_OPTIONS.filter(({ format }) => this.all() || format === 'csv' || format === 'tsv').map(({ format, labelKey }) => ({ format, label: this.transloco.translate(labelKey) }));
    });

    protected setScope(all: boolean): void {
        this.all.set(all);
        this.failed.set(false);
        if (!all && this.format() !== 'tsv') this.format.set('csv');
    }

    protected download(): void {
        if (this.busy() || this.embed.isEmbedMode()) return;
        const format = this.format();
        if (!this.all()) {
            if (format === 'csv' || format === 'tsv') this.local.emit(format);
            this.closed.emit();
            return;
        }
        if (!this.matches.hasValue() || !this.matches.value()) return;
        const { url, domain, dataset } = this.full();
        this.busy.set(true);
        this.failed.set(false);
        this.files
            .downloadFromUrl(withTakeoutExportFormat(url, format), buildTakeoutExportFilename(domain, dataset, format))
            .pipe(
                this.untilDestroyed,
                finalize(() => this.busy.set(false))
            )
            .subscribe({
                next: () => {
                    this.success.emit();
                    this.closed.emit();
                },
                error: () => this.failed.set(true)
            });
    }
}

@Component({
    selector: 'app-report-export',
    imports: [ButtonModule, SplitButtonModule, ReportExportDialog, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'inline-flex items-center' },
    template: `
        @if (!embed.isEmbedMode()) {
            @if (full(); as report) {
                <p-button size="small" icon="pi pi-download" [text]="true" [label]="'common.reportExport.title' | transloco" [disabled]="disabled()" (onClick)="open.set(true)" />
                @if (open() && !disabled()) {
                    <app-report-export-dialog [label]="label()" [full]="report" [count]="count()" (local)="save($event)" (success)="done.set(true)" (closed)="open.set(false)" />
                }
                @if (done()) {
                    <span role="status" class="text-xs text-muted-color">{{ 'dashboard.exportStatus.success' | transloco }}</span>
                }
            } @else {
                <p-splitButton
                    icon="pi pi-download"
                    size="small"
                    [text]="true"
                    severity="secondary"
                    appendTo="body"
                    [label]="compact() ? undefined : label()"
                    [tooltip]="primaryLabel()"
                    [buttonProps]="{ ariaLabel: primaryLabel() }"
                    [expandAriaLabel]="('common.actions.otherFormats' | transloco) + ' · ' + label()"
                    [disabled]="disabled() || checking()"
                    [model]="options()"
                    (onClick)="save('csv')"
                />
                @if (denied()) {
                    <span role="alert" class="text-xs text-muted-color">{{ 'dashboard.exportStatus.error' | transloco }}</span>
                }
            }
        }
    `
})
export class ReportExport {
    readonly label = input.required<string>();
    readonly compact = input(false);
    readonly disabled = input(false);
    readonly count = input(0);
    readonly full = input<FullReportExport>();
    readonly checkExport = input<() => Promise<boolean>>();
    readonly local = output<ReportFileFormat>();
    private readonly destroyRef = inject(DestroyRef);
    protected readonly checking = signal(false);
    protected readonly denied = signal(false);
    protected readonly embed = inject(EmbedService);
    protected readonly open = linkedSignal(() => {
        this.full();
        return false;
    });
    protected readonly done = linkedSignal(() => {
        this.full();
        return false;
    });
    private readonly transloco = inject(TranslocoService);
    private readonly language = injectActiveLang();
    protected readonly primaryLabel = computed(() => `${this.label()} · CSV`);
    protected readonly options = computed(() => {
        this.language();
        return (['csv', 'tsv'] as const).map((format) => ({
            label: this.transloco.translate('common.exportFormats.' + format),
            icon: 'pi pi-file',
            command: () => this.save(format)
        }));
    });

    protected async save(format: ReportFileFormat): Promise<void> {
        if (this.disabled() || this.embed.isEmbedMode() || this.checking()) return;
        const check = this.checkExport();
        if (check) {
            this.checking.set(true);
            this.denied.set(false);
            try {
                if (!(await check())) {
                    this.denied.set(true);
                    return;
                }
            } finally {
                this.checking.set(false);
            }
        }
        if (!this.destroyRef.destroyed && !this.disabled() && !this.embed.isEmbedMode()) this.local.emit(format);
    }
}
