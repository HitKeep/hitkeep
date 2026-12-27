import { NgTemplateOutlet } from '@angular/common';
import { ChangeDetectionStrategy, Component, input, output } from '@angular/core';

export type WorkflowProgressStepState = 'complete' | 'current' | 'pending';

export interface WorkflowProgressStep {
    id: string;
    label: string;
    state: WorkflowProgressStepState;
    disabled?: boolean;
}

@Component({
    selector: 'app-workflow-progress',
    imports: [NgTemplateOutlet],
    templateUrl: './workflow-progress.html',
    styleUrl: './workflow-progress.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class WorkflowProgress {
    readonly interactive = input(false);
    readonly stepSelected = output<string>();
    readonly completedLabel = input('');
    readonly steps = input.required<readonly WorkflowProgressStep[]>();
    readonly ariaLabel = input<string | null>(null);
}
