import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';

@Component({
    selector: 'app-page-state',
    imports: [ButtonModule, TranslocoPipe],
    template: `
        <section class="page-state" [class.page-state--compact]="compact()" [attr.aria-labelledby]="titleId()">
            <span class="page-state__icon"><i [class]="icon()" aria-hidden="true"></i></span>
            <h2 [id]="titleId()">{{ titleKey() | transloco }}</h2>
            @if (messageKey()) {
                <p>{{ messageKey() | transloco }}</p>
            }
            @if (actionLabelKey()) {
                <p-button [label]="actionLabelKey()! | transloco" [icon]="actionIcon()" [outlined]="true" size="small" (onClick)="actionClicked.emit()" />
            }
        </section>
    `,
    styleUrl: './page-state.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class PageState {
    private static nextID = 0;
    private readonly defaultTitleID = `page-state-${PageState.nextID++}`;

    titleKey = input.required<string>();
    messageKey = input('');
    icon = input('pi pi-info-circle');
    compact = input(false);
    titleId = input(this.defaultTitleID);
    actionLabelKey = input<string>();
    actionIcon = input('pi pi-arrow-right');
    actionClicked = output<void>();
}
