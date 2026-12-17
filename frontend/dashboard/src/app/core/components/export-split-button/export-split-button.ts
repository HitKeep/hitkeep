import { ChangeDetectionStrategy, Component, computed, inject, input, output } from '@angular/core';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { MenuItem } from '@openng/optimus-ui/api';
import { SplitButtonModule } from '@openng/optimus-ui/splitbutton';
import { EmbedService } from '@services/embed.service';
import { injectActiveLang } from '@core/i18n/active-lang';
import { buildTakeoutExportMenuItems, DEFAULT_HITS_EXPORT_FORMAT, TakeoutExportFormat, TAKEOUT_EXPORT_FORMATS, TAKEOUT_EXPORT_MENU_OPTIONS } from '@core/export/export-formats';

export type ExportStatusState = 'idle' | 'success' | 'error';

/**
 * Takeout export split button: the primary action exports the default format,
 * the dropdown offers every supported takeout format.
 */
@Component({
    selector: 'app-export-split-button',
    imports: [SplitButtonModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { class: 'flex items-center gap-2' },
    template: `
        @if (!embed.isEmbedMode()) {
            <p-splitButton
                appendTo="body"
                icon="pi pi-download"
                [label]="isExporting() ? ('common.preparing' | transloco) : (labelKey() | transloco)"
                [expandAriaLabel]="'common.actions.otherFormats' | transloco"
                [model]="menuItems()"
                [disabled]="disabled() || isExporting()"
                [buttonProps]="{ ariaLabel: (labelKey() | transloco) + ' · ' + (scopeKey() | transloco) }"
                [tooltip]="scopeKey() | transloco"
                styleClass="p-button-outlined p-button-sm"
                (onClick)="requestDefaultFormat()"
            />
        }
    `
})
export class ExportSplitButton {
    readonly labelKey = input('common.actions.exportCsv');
    readonly formats = input<readonly TakeoutExportFormat[]>(TAKEOUT_EXPORT_FORMATS);
    readonly scopeKey = input('common.reportExport.all');
    protected readonly embed = inject(EmbedService);
    isExporting = input<boolean>(false);
    disabled = input<boolean>(false);
    export = output<TakeoutExportFormat>();

    private readonly transloco = inject(TranslocoService);
    private readonly activeLanguage = injectActiveLang();

    protected readonly menuItems = computed<MenuItem[]>(() => {
        this.activeLanguage();
        return buildTakeoutExportMenuItems(this.transloco, (format) => this.request(format)).filter((_, index) => this.formats().includes(TAKEOUT_EXPORT_MENU_OPTIONS[index].format));
    });

    protected requestDefaultFormat(): void {
        this.request(DEFAULT_HITS_EXPORT_FORMAT);
    }

    private request(format: TakeoutExportFormat): void {
        if (this.formats().includes(format) && !this.disabled() && !this.isExporting() && !this.embed.isEmbedMode()) this.export.emit(format);
    }
}

/** Success/error banner for the last takeout export attempt. */
@Component({
    selector: 'app-export-status-banner',
    imports: [TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: `
        @if (state() === 'success') {
            <div class="mb-6 rounded-md border border-green-200 bg-green-50 px-4 py-3 text-sm text-green-700">{{ successKey() | transloco }}</div>
        }
        @if (state() === 'error') {
            <div class="mb-6 rounded-md border border-red-200 bg-red-50 px-4 py-3 text-sm text-red-700">{{ errorKey() | transloco }}</div>
        }
    `
})
export class ExportStatusBanner {
    state = input<ExportStatusState>('idle');
    successKey = input.required<string>();
    errorKey = input.required<string>();
}
