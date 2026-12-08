import { ChangeDetectionStrategy, Component, output } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { MessageModule } from '@openng/optimus-ui/message';

@Component({
    selector: 'app-invalid-filter-notice',
    imports: [ButtonModule, MessageModule, TranslocoPipe],
    changeDetection: ChangeDetectionStrategy.OnPush,
    template: `
        <p-message severity="error">
            <div class="flex flex-wrap items-center gap-2">
                <span>{{ 'common.filters.invalid' | transloco }}</span>
                <p-button severity="secondary" size="small" [outlined]="true" [label]="'common.actions.remove' | transloco" (onClick)="remove.emit()" />
            </div>
        </p-message>
    `
})
export class InvalidFilterNotice {
    readonly remove = output<void>();
}
