import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { Clipboard } from '@angular/cdk/clipboard';
import { APP_BASE_HREF } from '@angular/common';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { vi } from 'vitest';

import { AssistantConnection } from '@models/analytics.types';
import { TEAM_CAPABILITIES } from '@core/access/capabilities';
import { AccessService } from '@services/access.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { authGuard } from '@guards/auth-guard';
import { privateFrameGuard } from '@guards/private-frame-guard';
import { routes } from '../../../app.routes';
import { AssistantsPage } from './assistants';

const canonicalEndpoint = 'https://analytics.example/prefix/assistant/mcp';

describe('AssistantsPage', () => {
    let fixture: ComponentFixture<AssistantsPage>;
    const connection = signal<AssistantConnection>({ enabled: true, endpoint: canonicalEndpoint });
    const allowed = signal(false);
    const canActiveTeam = vi.fn(() => allowed());
    const copy = vi.fn<(value: string) => boolean>();

    beforeEach(async () => {
        connection.set({ enabled: true, endpoint: canonicalEndpoint });
        allowed.set(false);
        canActiveTeam.mockClear();
        copy.mockReset().mockReturnValue(true);
        TestBed.configureTestingModule({
            imports: [
                AssistantsPage,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            dashboard: { onboarding: { agentSetup: { prompt: 'Verify a fresh pageview. {{url}}' } } },
                            nav: { integration: 'Integration' },
                            assistants: { title: 'Assistants', copied: 'Endpoint copied.', starter: 'How did traffic change?' }
                        },
                        de: { nav: { integration: 'Integrationen' }, assistants: { title: 'Assistenten', copied: 'Endpunkt kopiert.' } }
                    },
                    translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true },
                    preloadLangs: true
                })
            ],
            providers: [
                provideRouter([]),
                { provide: Clipboard, useValue: { copy } },
                { provide: APP_BASE_HREF, useValue: '/prefix/' },
                { provide: DashboardBootstrapService, useValue: { assistants: connection } },
                { provide: AccessService, useValue: { canActiveTeam } }
            ]
        });
        fixture = TestBed.createComponent(AssistantsPage);
        await fixture.whenStable();
    });

    it('shows viewer guidance and prefixed personal revocation without client-administration permission', () => {
        const element: HTMLElement = fixture.nativeElement;
        expect(element.querySelector('input')?.value).toBe(canonicalEndpoint);
        expect(element.querySelector('#assistant-setup-title')).not.toBeNull();
        expect(element.querySelector('details')?.open).toBe(false);
        expect(element.querySelector('input')?.readOnly).toBe(true);
        expect(element.querySelector('[data-testid="assistants-claude-cli"]')?.textContent).toContain(`claude mcp add --transport http hitkeep ${canonicalEndpoint}`);
        expect(element.querySelector('[data-testid="assistants-codex-cli"]')?.textContent).toContain(`codex mcp add hitkeep --url ${canonicalEndpoint}`);
        expect(element.querySelector('[data-testid="assistants-copy-setup-prompt"]')).not.toBeNull();
        expect(element.querySelector('[data-testid="assistants-copy-skills-command"]')).not.toBeNull();
        expect(element.querySelector('a[href="/prefix/settings/connected-applications"]')).not.toBeNull();
        expect(element.querySelector('a[href="/prefix/integration/oauth-clients"]')).toBeNull();
        expect(element.querySelector('a[href="https://hitkeep.com/guides/integrations/hitkeep-agent-skills/"]')).not.toBeNull();
        expect(element.querySelector('a[href="https://github.com/HitKeep/skills"]')).not.toBeNull();
        expect(element.querySelector('[data-testid="assistants-copy-skills-command"] pre')?.textContent).toBe('npx skills add HitKeep/skills');
        expect(element.querySelector('a[href="/prefix/dashboard"]')).toBeNull();
        expect(canActiveTeam).toHaveBeenCalledWith(TEAM_CAPABILITIES.manageApiClients);
    });

    it('shows connected status once the user has an active assistant grant', async () => {
        connection.set({ enabled: true, endpoint: canonicalEndpoint, connected: true });
        await fixture.whenStable();
        expect(fixture.nativeElement.textContent).toContain('assistants.connected');
        expect(fixture.nativeElement.querySelector('a[href="/prefix/dashboard"]')).not.toBeNull();
        expect(fixture.nativeElement.textContent).not.toContain('assistants.configurationNote');
    });

    it('updates registration administration when the active team capability changes', async () => {
        allowed.set(true);
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('a[href="/prefix/integration/oauth-clients"]')).not.toBeNull();
        allowed.set(false);
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('a[href="/prefix/integration/oauth-clients"]')).toBeNull();
    });

    it.each([{ enabled: false, endpoint: canonicalEndpoint }, { enabled: true }, { enabled: false }])('omits an unusable endpoint and copy action for %j', async (value) => {
        connection.set(value);
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('input')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="assistants-copy-endpoint"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="assistants-copy-setup-prompt"]')).toBeNull();
        expect(fixture.nativeElement.textContent).toContain('assistants.unavailable');
        expect(fixture.nativeElement.querySelector('#assistant-setup-title')).toBeNull();
        expect(fixture.nativeElement.querySelector('a[href="/prefix/settings/connected-applications"]')).not.toBeNull();
        expect(fixture.nativeElement.textContent).toContain('assistants.legacy');
        expect(fixture.nativeElement.querySelector('a[href="/prefix/integration/api-clients"]')).not.toBeNull();
        expect(copy).not.toHaveBeenCalled();
    });

    function clickCopy(id: string) {
        const control = fixture.nativeElement.querySelector(`[data-testid="assistants-copy-${id}"]`) as HTMLElement;
        control.querySelector('button')!.click();
        fixture.detectChanges();
        return control.querySelector('[aria-live="polite"]')!;
    }

    it('copies the canonical endpoint with localized accessible feedback', async () => {
        const feedback = clickCopy('endpoint');
        expect(copy).toHaveBeenCalledExactlyOnceWith(canonicalEndpoint);
        expect(feedback.textContent).toContain('Endpoint copied.');
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(feedback.textContent).toContain('Endpunkt kopiert.');
    });

    it('keeps the endpoint selectable and reports clipboard failure', () => {
        copy.mockReturnValue(false);
        expect(clickCopy('endpoint').textContent).toContain('assistants.copyFailed');
        expect(fixture.nativeElement.querySelector('input').value).toBe(canonicalEndpoint);
    });

    it('copies the setup instructions, skills command and starter question', () => {
        const pill = clickCopy('setup-prompt');
        expect(fixture.nativeElement.querySelectorAll('app-agent-setup-pill svg')).toHaveLength(3);
        expect(pill.textContent).toContain('common.copyControl.copied');
        clickCopy('skills-command');
        clickCopy('starter-prompt');
        expect(copy.mock.calls).toEqual([['Verify a fresh pageview. ' + window.location.origin + '/agent-setup/prompt.md'], ['npx skills add HitKeep/skills'], ['How did traffic change?']]);
    });
});

describe('Assistants route', () => {
    it('inherits authentication and private-frame guards without requiring client-administration capability', () => {
        const layout = routes.find((route) => route.path === '' && route.children);
        const route = layout?.children?.find((child) => child.path === 'integration/assistants');
        expect(route?.loadComponent).toBeDefined();
        expect(route?.data?.['titleKey']).toBe('assistants.title');
        expect(layout?.canActivate).toContain(authGuard);
        expect(layout?.canActivate).toContain(privateFrameGuard);
        expect(layout?.canActivateChild).toContain(privateFrameGuard);
        expect(route?.canActivate).toBeUndefined();
        expect(route?.data?.['activeTeamCapability']).toBeUndefined();
    });
});
