import { AgentSetupPill } from '@components/agent-setup-pill/agent-setup-pill';
import { ChangeDetectionStrategy, Component, computed, inject } from '@angular/core';
import { RouterLink } from '@angular/router';
import { TranslocoPipe } from '@jsverse/transloco';
import { ButtonModule } from '@openng/optimus-ui/button';
import { InputGroupModule } from '@openng/optimus-ui/inputgroup';
import { InputGroupAddonModule } from '@openng/optimus-ui/inputgroupaddon';
import { TagModule } from '@openng/optimus-ui/tag';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { MessageModule } from '@openng/optimus-ui/message';

import { CodeBlock } from '@components/code-block/code-block';
import { CopyControl } from '@components/copy-control/copy-control';
import { PageFrame } from '@components/page-frame/page-frame';
import { SocialProviderIcon } from '@core/components/social-provider-icon/social-provider-icon';
import { TEAM_CAPABILITIES } from '@core/access/capabilities';
import { AGENT_SKILLS_REPO_URL, DOCS_LINKS } from '@core/config/docs-links';
import { SettingsCard } from '@features/settings/components/settings-card';
import { AccessService } from '@services/access.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';

@Component({
    selector: 'app-assistants',
    imports: [AgentSetupPill, CodeBlock, CopyControl, PageFrame, SettingsCard, SocialProviderIcon, RouterLink, TranslocoPipe, ButtonModule, InputGroupModule, InputGroupAddonModule, InputTextModule, MessageModule, TagModule],
    templateUrl: './assistants.html',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class AssistantsPage {
    private readonly bootstrap = inject(DashboardBootstrapService);
    private readonly access = inject(AccessService);

    protected readonly skillsGuideUrl = DOCS_LINKS.agentSkills;
    protected readonly skillsRepoUrl = AGENT_SKILLS_REPO_URL;
    protected readonly skillsInstallCommand = 'npx skills add HitKeep/skills';
    protected readonly endpoint = computed(() => {
        const connection = this.bootstrap.assistants();
        return connection.enabled ? (connection.endpoint ?? '') : '';
    });
    protected readonly connected = computed(() => {
        const connection = this.bootstrap.assistants();
        return Boolean(connection.enabled && connection.connected);
    });
    protected readonly claudeCliCommand = computed(() => {
        const url = this.endpoint();
        return url ? `claude mcp add --transport http hitkeep ${url}` : '';
    });
    protected readonly codexCliCommand = computed(() => {
        const url = this.endpoint();
        return url ? `codex mcp add hitkeep --url ${url}` : '';
    });
    protected readonly canManageClients = computed(() => this.access.canActiveTeam(TEAM_CAPABILITIES.manageApiClients));
    protected readonly setupGuides = [
        { label: 'assistants.claude', iconSrc: 'icons/brands/claude.svg', url: 'https://support.claude.com/en/articles/11175166-get-started-with-custom-connectors-using-remote-mcp' },
        { label: 'assistants.chatgpt', iconSrc: 'icons/brands/openai.svg', url: 'https://learn.chatgpt.com/docs/extend/mcp?surface=web' },
        { label: 'assistants.codex', iconSrc: 'icons/brands/openai.svg', url: 'https://learn.chatgpt.com/docs/extend/mcp?surface=cli' }
    ];
}
