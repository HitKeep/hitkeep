import { ChangeDetectionStrategy, Component, computed, input, output } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { CardModule } from '@openng/optimus-ui/card';
import { CopyControl } from '@components/copy-control/copy-control';

/**
 * Centred card shown when an analytics or integration page has no data because
 * the underlying feature was never set up. Supports an optional internal primary
 * CTA, a coding-assistant setup prompt, and an external guide link.
 */
@Component({
    selector: 'app-setup-callout',
    imports: [TranslocoPipe, ButtonModule, CardModule, CopyControl],
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { '[attr.data-testid]': 'testId()' },
    template: `
        <p-card class="shadow-sm border border-surface surface-card">
            <div class="flex flex-col items-center gap-3 py-8 text-center">
                <span class="flex size-14 items-center justify-center rounded-full bg-primary/10 text-primary">
                    <i [class]="iconClass()" aria-hidden="true"></i>
                </span>
                <h3 class="m-0 text-lg font-semibold text-color">{{ titleKey() | transloco }}</h3>
                <p class="m-0 max-w-xl text-sm text-muted-color leading-relaxed">{{ descriptionKey() | transloco }}</p>
                <div class="mt-2 flex flex-wrap items-center justify-center gap-2">
                    @if (primaryActionLabelKey(); as actionKey) {
                        <p-button [label]="actionKey | transloco" [icon]="primaryActionIcon()" [rounded]="true" size="small" (onClick)="primaryActionClicked.emit()" data-testid="setup-callout-primary-action" />
                    }
                    @if (agentPrompt(); as prompt) {
                        <app-copy-control [value]="prompt" [labelKey]="agentActionKey()" [ariaLabelKey]="agentActionKey()" [outlined]="!!primaryActionLabelKey()" [rounded]="true" size="small" data-testid="setup-callout-copy-agent-prompt" />
                    }
                    @if (docsUrl(); as url) {
                        <a
                            pButton
                            [href]="url"
                            target="_blank"
                            rel="noreferrer"
                            size="small"
                            [severity]="primaryActionLabelKey() || agentPrompt() ? 'secondary' : 'primary'"
                            [rounded]="true"
                            [outlined]="!!primaryActionLabelKey() || !!agentPrompt()"
                            [class.p-button-outlined]="!!primaryActionLabelKey() || !!agentPrompt()"
                            [class.p-button-secondary]="!!primaryActionLabelKey() || !!agentPrompt()"
                            [attr.aria-label]="docsActionKey() | transloco"
                        >
                            <span pButtonLabel>{{ docsActionKey() | transloco }}</span>
                            <i pButtonIcon class="pi pi-external-link" aria-hidden="true"></i>
                        </a>
                    }
                </div>
            </div>
        </p-card>
    `
})
export class SetupCallout {
    /** Icon class, e.g. `pi pi-cloud-upload`. */
    readonly icon = input.required<string>();
    /** Translation key for the headline. */
    readonly titleKey = input.required<string>();
    /** Translation key for the explanatory line. */
    readonly descriptionKey = input.required<string>();
    /** Optional absolute URL of the setup guide. */
    readonly docsUrl = input<string | null>(null);
    /** Translation key for the guide button label. */
    readonly docsActionKey = input('');
    /** Rendered as `data-testid` on the host so page and e2e specs keep their selectors. */
    readonly testId = input.required<string>();
    /** Optional internal primary button label key (e.g. Create goal, Create webhook). */
    readonly primaryActionLabelKey = input<string | null>(null);
    /** Optional icon for the internal primary button. */
    readonly primaryActionIcon = input('pi pi-plus');
    /** Emitted when the internal primary button is clicked. */
    readonly primaryActionClicked = output<void>();
    /** Optional coding-assistant prompt copied directly to the clipboard. */
    readonly agentPrompt = input<string | null>(null);
    /** Translation key for the copy-prompt button label. */
    readonly agentActionKey = input('common.copyAgentPrompt');

    protected readonly iconClass = computed(() => `${this.icon()} text-2xl`);
}
