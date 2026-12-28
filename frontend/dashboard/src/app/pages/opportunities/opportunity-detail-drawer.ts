import { ChangeDetectionStrategy, Component, DOCUMENT, inject, input, output } from '@angular/core';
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

    protected focusDetail(): void {
        const active = this.document.activeElement;
        this.trigger = active instanceof HTMLElement ? active : null;
        this.document.getElementById('opportunity-detail-title')?.focus({ preventScroll: true });
    }

    protected restoreFocus(): void {
        this.trigger?.focus({ preventScroll: true });
        this.trigger = null;
    }
}
