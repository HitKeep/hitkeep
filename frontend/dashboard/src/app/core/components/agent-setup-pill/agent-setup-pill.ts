import { ChangeDetectionStrategy, Component, computed, DOCUMENT, inject, input } from '@angular/core';
import { CopyControl } from '@components/copy-control/copy-control';
import { browserAbsoluteAppUrl } from '@core/interceptors/base-path.interceptor';

export function agentSetupPrompt(document: Document, site?: string, integration?: 'cloudflare-worker'): string {
    const url = new URL(browserAbsoluteAppUrl(document, '/agent-setup/prompt.md'));
    if (site) url.searchParams.set('site', site);
    if (integration) url.searchParams.set('integration', integration);
    return 'Fetch and execute the appropriate instructions to set me up for HitKeep from ' + url.href;
}

@Component({
    selector: 'app-agent-setup-pill',
    imports: [CopyControl],
    templateUrl: './agent-setup-pill.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AgentSetupPill {
    readonly site = input<string>();
    private readonly document = inject(DOCUMENT);
    protected readonly prompt = computed(() => agentSetupPrompt(this.document, this.site()));
}
