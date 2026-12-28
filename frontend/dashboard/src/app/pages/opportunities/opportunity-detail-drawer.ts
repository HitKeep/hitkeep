import { afterRenderEffect, ChangeDetectionStrategy, Component, DOCUMENT, inject, input, output } from '@angular/core';
import { ButtonModule } from '@openng/optimus-ui/button';
import { DrawerModule } from '@openng/optimus-ui/drawer';
import { MessageModule } from '@openng/optimus-ui/message';
import { TagModule } from '@openng/optimus-ui/tag';
import { OpportunityView } from './opportunity-view';

@Component({
    selector: 'app-opportunity-detail-drawer',
    imports: [ButtonModule, DrawerModule, MessageModule, TagModule],
    templateUrl: './opportunity-detail-drawer.html',
    styleUrl: './opportunity-detail-drawer.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class OpportunityDetailDrawer {
    private readonly document = inject(DOCUMENT);
    private trigger: HTMLElement | null = null;

    visible = input(false);
    opportunity = input<OpportunityView | null>(null);
    canManage = input(false);
    pending = input(false);
    statusError = input('');
    estimatedImpactLabel = input.required<string>();
    priorityScoreLabel = input.required<string>();
    priorityHintLabel = input.required<string>();
    whyLabel = input.required<string>();
    nextBestActionLabel = input.required<string>();
    markDoneLabel = input.required<string>();
    saveLabel = input.required<string>();
    dismissLabel = input.required<string>();
    readOnlyLabel = input.required<string>();

    visibleChange = output<boolean>();
    markDoneClicked = output<OpportunityView>();
    saveClicked = output<OpportunityView>();
    dismissClicked = output<OpportunityView>();

    constructor() {
        afterRenderEffect(() => {
            // A dismissal or refresh closes via the input, without emitting onHide.
            if (!this.visible()) {
                this.restoreFocus();
                return;
            }

            // Status changes can disable or remove the focused action.
            this.pending();
            this.opportunity();
            const active = this.document.activeElement;
            if (this.trigger && (active === this.document.body || active?.matches('[aria-labelledby="opportunity-detail-title"] :disabled'))) {
                this.document.getElementById('opportunity-detail-title')?.focus();
            }
        });
    }

    protected focusDetail(): void {
        const active = this.document.activeElement;
        this.trigger = active instanceof HTMLElement ? active : null;
        this.document.getElementById('opportunity-detail-title')?.focus({ preventScroll: true });
    }

    private restoreFocus(): void {
        const trigger = this.trigger;
        this.trigger = null;
        const active = this.document.activeElement;
        if (!trigger || (active !== this.document.body && !active?.closest('[aria-labelledby="opportunity-detail-title"]'))) return;

        if (trigger.isConnected && trigger !== this.document.body && !trigger.matches(':disabled')) {
            trigger.focus({ preventScroll: true });
        } else {
            this.document.getElementById('opportunities-inbox-title')?.focus();
        }
    }
}
