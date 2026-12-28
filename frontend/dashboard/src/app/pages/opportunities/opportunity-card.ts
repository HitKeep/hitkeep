import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';
import { RouterLink } from '@angular/router';
import { ButtonModule } from '@openng/optimus-ui/button';
import { TagModule } from '@openng/optimus-ui/tag';
import { OpportunityView } from './opportunity-view';

@Component({
    selector: 'app-opportunity-card',
    imports: [ButtonModule, TagModule, RouterLink],
    templateUrl: './opportunity-card.html',
    styleUrl: './opportunity-card.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class OpportunityCard {
    opportunity = input.required<OpportunityView>();
    canManage = input(false);
    pending = input(false);
    saveLabel = input.required<string>();
    inspectLabel = input.required<string>();

    saveClicked = output<OpportunityView>();
    inspectClicked = output<OpportunityView>();
}
