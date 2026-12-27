import { ChangeDetectionStrategy, Component, computed, DOCUMENT, inject, input } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { CopyControl } from '@components/copy-control/copy-control';
import { browserAbsoluteAppUrl } from '@core/interceptors/base-path.interceptor';

export function agentSetupUrl(document: Document, site?: string, integration?: string): string {
    const url = new URL(browserAbsoluteAppUrl(document, '/agent-setup/prompt.md'));
    if (site) url.searchParams.set('site', site);
    if (integration) url.searchParams.set('integration', integration);
    return url.href;
}

@Component({
    selector: 'app-agent-setup-pill',
    imports: [CopyControl, TranslocoPipe],
    templateUrl: './agent-setup-pill.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AgentSetupPill {
    readonly site = input<string>();
    private readonly document = inject(DOCUMENT);
    protected readonly setupUrl = computed(() => agentSetupUrl(this.document, this.site()));
}
