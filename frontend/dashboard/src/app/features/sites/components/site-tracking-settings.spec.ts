import { Clipboard } from '@angular/cdk/clipboard';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { provideRouter } from '@angular/router';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { Subject, of, throwError } from 'rxjs';
import { vi } from 'vitest';
import { userEvent } from 'vitest/browser';

import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { AccessService } from '@services/access.service';
import { ShareService } from '@services/share.service';
import { EmbedService } from '@services/embed.service';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { SiteService, SiteTrackingStatus } from '@features/sites/services/site.service';
import de from '../../../../../public/i18n/de.json';
import en from '../../../../../public/i18n/en.json';
import { InstallMethod, SiteTrackingSettings, workerInitCommand } from './site-tracking-settings';

interface Toggle {
    control: () => { setValue: (value: boolean) => void };
}

type Internals = SiteTrackingSettings & {
    snippetCode: () => string;
    trackerHostURL: () => string;
    npmInitSnippet: () => string;
    serverIngestSnippet: () => string;
    changedOptionCount: () => number;
    selectInstallMethod: (method: InstallMethod) => void;
    trackingDomainControl: { setValue: (value: string | null) => void };
    trackingForm: {
        collectDnt: () => Toggle;
        disableBeacon: () => Toggle;
        enableWebVitals: () => Toggle;
        enablePaidSignals: () => Toggle;
        telClicks: () => Toggle;
        mailtoClicks: () => Toggle;
        enableVisibleTime: () => Toggle;
        trackOutbound: () => Toggle;
        trackDownloads: () => Toggle;
        trackForms: () => Toggle;
        enableDeclarativeEvents: () => Toggle;
    };
};

const customDomainOptions = {
    site_id: 'site-1',
    team_id: 'team-1',
    default_url: 'https://hitkeep.test/hk.js',
    domains: [
        {
            id: 'domain-1',
            team_id: 'team-1',
            hostname: 'analytics.example.com',
            verification_status: 'verified',
            target_status: 'verified',
            tls_mode: 'external',
            tls_status: 'verified',
            enabled: true,
            active: true,
            dns_txt_name: '_hitkeep-tracking.analytics.example.com',
            dns_txt_value: 'hitkeep-domain-verification=token',
            dns_target: 'hitkeep.test',
            created_at: '2026-01-01T00:00:00Z',
            updated_at: '2026-01-01T00:00:00Z'
        }
    ]
};

const site = {
    id: 'site-1',
    user_id: 'user-1',
    domain: 'example.com',
    created_at: '2026-01-01T00:00:00Z'
};

const waitingStatus: SiteTrackingStatus = {
    site_id: site.id,
    tenant_id: 'team-1',
    status: 'waiting',
    configured_domain: site.domain
};

const liveStatus: SiteTrackingStatus = {
    ...waitingStatus,
    status: 'live',
    last_hit_at: '2026-11-22T00:00:00.000Z'
};

describe('SiteTrackingSettings', () => {
    let component: SiteTrackingSettings;
    let internals: Internals;
    let fixture: ComponentFixture<SiteTrackingSettings>;
    let base: HTMLBaseElement;
    let previousBases: HTMLBaseElement[];
    const activeSite = signal(site);
    const canWrite = signal(false);
    let siteServiceMock: {
        getTrackingStatus: ReturnType<typeof vi.fn>;
        getTrackingDomainOptions: ReturnType<typeof vi.fn>;
    };

    const testId = (id: string) => fixture.nativeElement.querySelector(`[data-testid="${id}"]`) as HTMLElement | null;
    const verifier = () => testId('tracking-verifier')!;
    const refreshButton = () => testId('tracking-verifier-refresh')!.querySelector('button')!;
    const refreshStatus = () => refreshButton().click();
    const toggleDetails = () => testId('tracking-verifier-toggle')!.querySelector('button')!;
    const fact = (label: string) => Array.from(verifier().querySelectorAll('dt')).find((term) => term.textContent?.trim() === label)!.parentElement!;
    const ui = en.sites.tracking.verifier;

    /** Mount the site with one active custom tracking domain and select it. */
    const selectCustomDomain = () => {
        siteServiceMock.getTrackingDomainOptions.mockReturnValue(of(customDomainOptions));
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        internals.trackingDomainControl.setValue('domain-1');
        fixture.detectChanges();
    };

    beforeEach(async () => {
        activeSite.set(site);
        canWrite.set(false);
        previousBases = Array.from(window.document.head.querySelectorAll('base'));
        previousBases.forEach((entry) => entry.remove());
        base = window.document.createElement('base');
        base.href = '/hitkeep/';
        window.document.head.append(base);
        siteServiceMock = {
            getTrackingStatus: vi.fn(() => of(waitingStatus)),
            getTrackingDomainOptions: vi.fn(() =>
                of({
                    site_id: 'site-1',
                    team_id: 'team-1',
                    default_url: 'https://hitkeep.test/hk.js',
                    domains: []
                })
            )
        };

        await TestBed.configureTestingModule({
            imports: [
                SiteTrackingSettings,
                TranslocoTestingModule.forRoot({
                    langs: { en, de },
                    translocoConfig: {
                        availableLangs: ['en', 'de'],
                        defaultLang: 'en',
                        reRenderOnLangChange: true
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                provideRouter([]),
                provideHttpClient(),
                provideHttpClientTesting(),
                { provide: AccessService, useValue: { canSite: canWrite } },
                { provide: ShareService, useValue: { isShareMode: signal(false) } },
                { provide: EmbedService, useValue: { isEmbedMode: signal(false) } },
                { provide: DashboardBootstrapService, useValue: { assistants: signal({ enabled: false }) } },
                provideTranslocoLocale({ langToLocaleMapping: { en: 'en-US', de: 'de-DE' } }),
                { provide: SiteService, useValue: { ...siteServiceMock, activeSite } }
            ]
        }).compileComponents();

        fixture = TestBed.createComponent(SiteTrackingSettings);
        fixture.componentRef.setInput('site', null);
        component = fixture.componentInstance;
        internals = component as Internals;
        fixture.detectChanges();
    });
    afterEach(() => {
        fixture.destroy();
        vi.useRealTimers();
        vi.restoreAllMocks();
        base.remove();
        previousBases.forEach((entry) => window.document.head.append(entry));
    });
    it('invites users to connect an assistant only while enabled and disconnected', () => {
        const assistants = TestBed.inject(DashboardBootstrapService).assistants;
        const banner = () => testId('tracking-assistant-banner');
        expect(banner()).toBeNull();

        assistants.set({ enabled: true, connected: false });
        fixture.detectChanges();
        expect(banner()).toBeNull();

        assistants.set({ enabled: true, endpoint: 'https://analytics.example/mcp', connected: false });
        fixture.detectChanges();
        expect(banner()?.textContent).toContain(en.sites.tracking.assistantBanner.title);
        expect(banner()?.textContent).toContain(en.sites.tracking.assistantBanner.description);
        const link = banner()?.querySelector('a');
        expect(link?.pathname).toMatch(/\/integration\/assistants$/);
        expect(link?.textContent).toContain(en.sites.tracking.assistantBanner.action);

        assistants.set({ enabled: true, connected: true });
        fixture.detectChanges();
        expect(banner()).toBeNull();
        assistants.set({ enabled: false, connected: false });
        fixture.detectChanges();
        expect(banner()).toBeNull();
    });

    it('should update snippet when toggles change', () => {
        const getSnippet = () => internals.snippetCode();

        expect(getSnippet()).toContain('/hitkeep/hk.js');

        expect(getSnippet()).not.toContain('data-collect-dnt');
        expect(getSnippet()).not.toContain('data-disable-beacon');
        expect(getSnippet()).not.toContain('data-enable-web-vitals');
        expect(getSnippet()).not.toContain('data-disable-outbound-tracking');
        expect(getSnippet()).not.toContain('data-disable-download-tracking');
        expect(getSnippet()).not.toContain('data-disable-form-tracking');

        internals.trackingForm.collectDnt().control().setValue(true);
        internals.trackingForm.enableWebVitals().control().setValue(true);
        fixture.detectChanges();
        expect(getSnippet()).toContain('data-collect-dnt="true"');
        expect(getSnippet()).toContain('data-enable-web-vitals="true"');

        internals.trackingForm.disableBeacon().control().setValue(true);
        internals.trackingForm.trackOutbound().control().setValue(false);
        internals.trackingForm.trackDownloads().control().setValue(false);
        internals.trackingForm.trackForms().control().setValue(false);
        fixture.detectChanges();
        expect(getSnippet()).toContain('hk.js');
        expect(getSnippet()).toContain('data-disable-beacon="true"');
        expect(getSnippet()).toContain('data-disable-outbound-tracking="true"');
        expect(getSnippet()).toContain('data-disable-download-tracking="true"');
        expect(getSnippet()).toContain('data-disable-form-tracking="true"');
    });

    it('should use a selected custom tracking domain in the snippet', () => {
        selectCustomDomain();
        expect(internals.snippetCode()).toContain('src="https://analytics.example.com/hk.js"');
    });

    it('shows the URL used by the snippet when there are no custom hosts', async () => {
        fixture.componentRef.setInput('site', site);
        await fixture.whenStable();

        const url = window.location.origin + '/hitkeep/hk.js';
        expect(testId('tracking-domain-error')).toBeNull();
        expect(fixture.nativeElement.querySelector('.site-settings-domain-select .site-settings-field-hint').textContent).toBe(url);
        expect(internals.snippetCode()).toContain(`src="${url}"`);
    });

    it('warns about the fallback host and retries without resetting the integration, options or verifier', async () => {
        siteServiceMock.getTrackingDomainOptions.mockReturnValueOnce(throwError(() => new Error('Unavailable'))).mockReturnValueOnce(of(customDomainOptions));
        siteServiceMock.getTrackingStatus.mockReturnValue(of(liveStatus));
        fixture.componentRef.setInput('site', site);
        await fixture.whenStable();

        const warning = () => testId('tracking-domain-error');
        expect(warning()?.textContent).toContain(window.location.origin + '/hitkeep');
        expect(warning()?.textContent).toContain(en.common.actions.retry);
        expect(testId('tracking-snippet')?.textContent).toContain('/hitkeep/hk.js');
        internals.selectInstallMethod('wordpress');
        await fixture.whenStable();
        expect(warning()?.textContent).toContain(testId('tracking-wordpress-url')!.textContent);
        internals.selectInstallMethod('cloudflare-worker');
        await fixture.whenStable();
        expect(warning()).toBeNull();
        internals.selectInstallMethod('server');
        await fixture.whenStable();
        expect(warning()).toBeNull();

        internals.selectInstallMethod('npm');
        internals.trackingForm.enablePaidSignals().control().setValue(true);
        toggleDetails().click();
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        const retry = warning()!.querySelector('button')!;
        expect(retry.textContent).toContain(de.common.actions.retry);
        retry.focus();
        await userEvent.keyboard('{Enter}');
        await fixture.whenStable();

        expect(warning()).toBeNull();
        expect(document.activeElement).toBe(fixture.nativeElement.querySelector('.tracking-install'));
        expect(siteServiceMock.getTrackingDomainOptions.mock.calls).toEqual([[site.id], [site.id]]);
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(1);
        expect(testId('tracking-verifier-details')!.hidden).toBe(false);
        expect(testId('tracking-npm-init')?.textContent).toContain('enablePaidSignals: true');
        expect(internals.trackerHostURL()).toMatch(/\/hitkeep$/);
        internals.trackingDomainControl.setValue('domain-1');
        await fixture.whenStable();
        expect(testId('tracking-npm-init')?.textContent).toContain('https://analytics.example.com');
    });

    it('times out a stalled host lookup and cancels a pending retry on site change', async () => {
        vi.useFakeTimers();
        const stalled = new Subject<typeof customDomainOptions>();
        const retry = new Subject<typeof customDomainOptions>();
        const other = { ...site, id: 'site-2', domain: 'other.example.test' };
        siteServiceMock.getTrackingDomainOptions
            .mockReturnValueOnce(stalled)
            .mockReturnValueOnce(retry)
            .mockReturnValueOnce(of({ ...customDomainOptions, site_id: other.id, domains: [] }));
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        expect(testId('tracking-domain-error')).toBeNull();

        await vi.advanceTimersByTimeAsync(15000);
        fixture.detectChanges();
        expect(stalled.observed).toBe(false);
        const button = testId('tracking-domain-error')!.querySelector('button')!;
        button.click();
        fixture.detectChanges();
        expect(retry.observed).toBe(true);
        expect(button.disabled).toBe(true);
        fixture.componentRef.setInput('site', other);
        fixture.detectChanges();
        expect(retry.observed).toBe(false);
        expect(testId('tracking-domain-error')).toBeNull();
        expect(siteServiceMock.getTrackingDomainOptions.mock.calls).toEqual([[site.id], [site.id], [other.id]]);
    });

    it('suppresses the referrer on the script request and keeps paid signals opt-in', async () => {
        const defaultSnippet = internals.snippetCode();
        expect(defaultSnippet).not.toContain('data-enable-paid-signals');
        expect(defaultSnippet).toContain('referrerpolicy="no-referrer"');
        expect(internals.changedOptionCount()).toBe(0);

        internals.trackingForm.enablePaidSignals().control().setValue(true);
        await fixture.whenStable();

        const renderedSnippet = testId('tracking-snippet')?.querySelector('pre')?.textContent;
        expect(renderedSnippet).toContain('data-enable-paid-signals="true"');
        expect(renderedSnippet).toContain('referrerpolicy="no-referrer"');
        expect(internals.changedOptionCount()).toBe(1);

        internals.trackingForm.enablePaidSignals().control().setValue(false);
        await fixture.whenStable();
        expect(internals.snippetCode()).toBe(defaultSnippet);
    });

    it('copies the site setup link while keeping the selected tracker options visible', async () => {
        const copy = vi.spyOn(TestBed.inject(Clipboard), 'copy').mockReturnValue(true);
        const getButton = () => testId('tracking-copy-assistant-prompt')?.querySelector('button');
        const getShownSnippet = () => testId('tracking-snippet')?.querySelector('pre')?.textContent;

        expect(getButton()).toBeUndefined();
        siteServiceMock.getTrackingDomainOptions.mockReturnValue(of(customDomainOptions));
        fixture.componentRef.setInput('site', site);
        await fixture.whenStable();

        expect(getButton()?.getAttribute('aria-label')).toBe(en.sites.tracking.install.assistant.copyAction);
        expect(copy).not.toHaveBeenCalled();
        const defaultSnippet = getShownSnippet();
        expect(defaultSnippet).toContain('/hitkeep/hk.js');
        expect(defaultSnippet).not.toContain('data-enable-declarative-events');
        expect(defaultSnippet).toContain('referrerpolicy="no-referrer"');
        expect(defaultSnippet).not.toContain('data-disable-visible-time');
        getButton()?.click();
        const setupUrl = window.location.origin + '/hitkeep/agent-setup/prompt.md?site=example.com&integration=';
        expect(copy).toHaveBeenCalledExactlyOnceWith(en.dashboard.onboarding.agentSetup.prompt.replace('{{url}}', setupUrl + 'script'));

        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(getButton()?.getAttribute('aria-label')).toBe(de.sites.tracking.install.assistant.copyAction);

        internals.trackingDomainControl.setValue('domain-1');
        internals.trackingForm.trackForms().control().setValue(false);
        internals.trackingForm.telClicks().control().setValue(true);
        internals.trackingForm.mailtoClicks().control().setValue(true);
        internals.trackingForm.enableDeclarativeEvents().control().setValue(true);
        internals.trackingForm.enablePaidSignals().control().setValue(true);
        internals.trackingForm.enableVisibleTime().control().setValue(false);
        await fixture.whenStable();

        const customSnippet = getShownSnippet();
        expect(customSnippet).toContain('src="https://analytics.example.com/hk.js"');
        expect(customSnippet).toContain('data-enable-tel-clicks="true"');
        expect(customSnippet).toContain('data-enable-mailto-clicks="true"');
        expect(customSnippet).toContain('data-disable-form-tracking="true"');
        expect(customSnippet).toContain('data-enable-declarative-events="true"');
        expect(customSnippet).toContain('data-enable-paid-signals="true"');
        expect(customSnippet).toContain('data-disable-visible-time="true"');
        expect(customSnippet).toContain('referrerpolicy="no-referrer"');
        expect(internals.changedOptionCount()).toBe(7);
        getButton()?.click();
        expect(copy).toHaveBeenCalledTimes(2);
        expect(copy).toHaveBeenLastCalledWith(de.dashboard.onboarding.agentSetup.prompt.replace('{{url}}', setupUrl + 'script'));
    });

    it('keeps the server install sample on the prefixed instance after selecting a custom browser host', async () => {
        expect(internals.trackerHostURL()).toMatch(/\/hitkeep$/);
        expect(internals.trackerHostURL()).not.toContain('hk.js');

        selectCustomDomain();

        expect(internals.trackerHostURL()).toBe('https://analytics.example.com');
        expect(internals.npmInitSnippet()).toContain("init({ host: 'https://analytics.example.com' })");
        const serverButton = Array.from(testId('tracking-install-method')!.querySelectorAll<HTMLElement>('[role="button"]')).find((button) => button.textContent?.trim() === en.sites.tracking.install.methods.server);
        serverButton!.click();
        await fixture.whenStable();
        expect(testId('tracking-server-snippet')?.querySelector('pre')?.textContent).toContain(`curl -X POST "${window.location.origin}/hitkeep/api/ingest/server/pageview"`);
    });

    it('puts the site domain in the server-side ingest sample', () => {
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();

        expect(internals.serverIngestSnippet()).toContain('"url": "https://example.com/pricing"');
        expect(internals.serverIngestSnippet()).toContain('Authorization: Bearer $HITKEEP_API_TOKEN');
        expect(internals.serverIngestSnippet()).toContain('$(date -u +%Y-%m-%dT%H:%M:%SZ)');
    });

    it('copies the WordPress instance URL separately from the selected browser tracker host', async () => {
        const clipboard = vi.spyOn(TestBed.inject(Clipboard), 'copy').mockReturnValue(true);
        selectCustomDomain();
        internals.selectInstallMethod('wordpress');
        await fixture.whenStable();

        const instance = window.location.origin + '/hitkeep';
        const url = testId('tracking-wordpress-url')!;
        expect(url.textContent).toBe(instance);
        url.parentElement!.querySelector('button')!.click();
        expect(clipboard).toHaveBeenCalledExactlyOnceWith(instance);

        internals.selectInstallMethod('npm');
        await fixture.whenStable();
        expect(testId('tracking-npm-init')?.textContent).toContain('https://analytics.example.com');
    });

    it('renders the selected install method and shows advanced options for the browser tracker', () => {
        const method = testId('tracking-install-method')!;
        const group = method.matches('[role="group"]') ? method : method.querySelector('[role="group"]');
        expect(group?.getAttribute('aria-labelledby')).toBe('tracking-install-method-label');
        expect(fixture.nativeElement.querySelector('#tracking-install-method-label')?.textContent).toBe(en.sites.tracking.install.methodLabel);
        expect(testId('tracking-snippet')).toBeTruthy();
        expect(testId('tracking-advanced-options')).toBeTruthy();

        internals.selectInstallMethod('npm');
        fixture.detectChanges();
        expect(testId('tracking-snippet')).toBeNull();
        expect(testId('tracking-copy-assistant-prompt')).toBeNull();
        expect(testId('tracking-advanced-options')).toBeTruthy();
        expect(testId('tracking-npm-install')).toBeTruthy();
        expect(testId('tracking-npm-registry-link')?.getAttribute('href')).toBe('https://www.npmjs.com/package/@hitkeep/tracker');

        internals.selectInstallMethod('wordpress');
        fixture.detectChanges();
        expect(testId('tracking-npm-install')).toBeNull();
        expect(testId('tracking-advanced-options')).toBeNull();
        expect(testId('tracking-wordpress-url')?.textContent).toContain('/hitkeep');
        expect(testId('tracking-wordpress-directory-link')?.getAttribute('href')).toBe('https://wordpress.org/plugins/hitkeep/');

        internals.selectInstallMethod('server');
        fixture.detectChanges();
        expect(testId('tracking-wordpress-url')).toBeNull();
        expect(testId('tracking-server-snippet')).toBeTruthy();
        expect(testId('tracking-server-docs-link')?.getAttribute('href')).toBe('https://hitkeep.com/guides/tracking/server-side-tracking/');

        internals.selectInstallMethod('script');
        fixture.detectChanges();
        expect(testId('tracking-snippet')).toBeTruthy();
    });

    it.each(['https://self.example', 'https://[::1]:8181/site', 'https://self.example:8443/team/hitkeep', 'https://self.example/team$ops&sales'])('quotes the HTTPS Worker issuer %s', (issuer) => {
        expect(workerInitCommand(issuer)).toBe(`node node_modules/@hitkeep/cloudflare-worker/dist/cli.js init --url '${issuer}'`);
    });

    it.each(['http://localhost:8181/hitkeep', 'https://self.example/a%20b', 'https://self.example/a//b', 'https://self.example/a/../b', 'https://self.example:99999', "https://self.example/team's"])('keeps manual setup for %s', (issuer) => {
        expect(workerInitCommand(issuer)).toBeNull();
    });

    it('preserves Worker bindings and renders both hybrid setups for the selected site using the instance URL', async () => {
        selectCustomDomain();
        internals.selectInstallMethod('cloudflare-worker');
        await fixture.whenStable();
        expect(testId('tracking-worker-command')?.querySelector('pre')?.textContent).toBe('npm install @hitkeep/cloudflare-worker@0.1.0-beta.8');
        const https = window.location.protocol === 'https:';
        const message = https ? 'sites.tracking.install.cloudflareWorker.description' : 'sites.tracking.install.cloudflareWorker.manual';
        const init = https ? `node node_modules/@hitkeep/cloudflare-worker/dist/cli.js init --url '${window.location.origin}/hitkeep'` : null;
        expect(testId('tracking-worker-init')?.querySelector('pre')?.textContent ?? null).toBe(init);
        expect(fixture.nativeElement.textContent).toContain(TestBed.inject(TranslocoService).translate(message));
        expect(testId('tracking-cloudflare-worker-docs-link')?.getAttribute('href')).toBe('https://hitkeep.com/guides/integrations/cloudflare-worker/');
        const wrapper = testId('tracking-worker-wrapper')?.textContent;
        expect(wrapper).toContain('type AppEnv = typeof app extends ExportedHandler<infer Bindings> ? Bindings : unknown;');
        expect(wrapper).toContain('HITKEEP_TOKEN: string');
        expect(wrapper).toContain('export default withHitKeep<AppEnv & Env>(app,');
        expect(wrapper).toContain('siteId: "' + site.id + '"');
        expect(wrapper).toContain('endpoint: "' + window.location.origin + '/hitkeep"');
        const middleware = testId('tracking-worker-middleware')?.textContent;
        expect(middleware).toContain('siteId: "' + site.id + '"');
        expect(middleware).toContain("mode: 'hybrid'");
        expect(middleware).toContain('token: env.HITKEEP_TOKEN');
        expect(middleware).toContain('endpoint: "' + window.location.origin + '/hitkeep"');
        expect(middleware).toContain('HITKEEP_TOKEN: string');
        expect(middleware).toContain('hitkeep(context.request, context.env, context, () => context.next())');
        expect(middleware).not.toContain('as ExecutionContext');
        expect(middleware).not.toContain('analytics.example.com');
        expect(testId('tracking-worker-script')?.textContent).toContain('<script defer src="/hk/hk.js?v=20261211"></script>');
        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        expect(testId('tracking-cloudflare-worker-docs-link')?.getAttribute('href')).toBe('https://hitkeep.com/de/guides/integrations/cloudflare-worker/');
        expect(fixture.nativeElement.textContent).toContain(TestBed.inject(TranslocoService).translate(message));
    });

    it.each(['script', 'npm', 'cloudflare-worker', 'wordpress', 'server'] as const)('copies the %s setup prompt from the footer alongside its guide', async (method) => {
        const clipboard = vi.spyOn(TestBed.inject(Clipboard), 'copy').mockReturnValue(true);
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        internals.selectInstallMethod(method);
        await fixture.whenStable();
        const action = method === 'script' ? 'tracking-copy-assistant-prompt' : `tracking-${method}-copy-assistant-prompt`;
        const footer = testId(`tracking-${method}-docs-link`)?.closest('.tracking-install__actions');
        const button = testId(action)?.querySelector('button');
        expect(footer?.contains(button!)).toBe(true);
        expect(button?.classList).toContain('p-button-outlined');
        button!.click();
        const setupUrl = window.location.origin + '/hitkeep/agent-setup/prompt.md?site=example.com&integration=';
        expect(clipboard).toHaveBeenCalledExactlyOnceWith(en.dashboard.onboarding.agentSetup.prompt.replace('{{url}}', setupUrl + method));
    });

    it('exposes each advanced toggle on npm and emits only the corresponding non-default options', async () => {
        internals.selectInstallMethod('npm');
        await fixture.whenStable();
        const options = [
            ['collect-dnt', 'respectDoNotTrack: false'],
            ['disable-beacon', 'useBeacon: false'],
            ['web-vitals', 'webVitals: true'],
            ['paid-signals', 'enablePaidSignals: true'],
            ['tel-clicks', 'telClicks: true'],
            ['mailto-clicks', 'mailtoClicks: true'],
            ['visible-time', 'visibleTime: false'],
            ['outbound-tracking', 'outboundLinks: false'],
            ['download-tracking', 'fileDownloads: false'],
            ['form-tracking', 'formSubmissions: false'],
            ['declarative-events', 'declarativeEvents: true']
        ];
        const fieldset = testId('tracking-advanced-options')!;
        fieldset.querySelector<HTMLElement>('[aria-expanded="false"]')!.click();
        await fixture.whenStable();
        const getSnippet = () => testId('tracking-npm-init')?.querySelector('pre')?.textContent;
        for (const [index, [id, option]] of options.entries()) {
            expect(getSnippet()).not.toContain(option);
            fieldset.querySelector<HTMLInputElement>(`#${id}-switch`)!.click();
            await fixture.whenStable();
            expect(getSnippet()).toContain(option);
            expect(internals.changedOptionCount()).toBe(index + 1);
        }
        for (const [, option] of options) expect(getSnippet()).toContain(option);
    });

    it('keeps measurement options independent in the script and npm snippets', async () => {
        internals.selectInstallMethod('npm');
        await fixture.whenStable();
        const getNpmSnippet = () => testId('tracking-npm-init')?.querySelector('pre')?.textContent;
        expect(getNpmSnippet()).not.toMatch(/enablePaidSignals|visibleTime/);

        internals.trackingForm.enableVisibleTime().control().setValue(false);
        await fixture.whenStable();
        expect(getNpmSnippet()).toContain('visibleTime: false');
        expect(getNpmSnippet()).not.toContain('enablePaidSignals');
        expect(internals.snippetCode()).toContain('data-disable-visible-time="true"');
        expect(internals.snippetCode()).not.toContain('data-enable-paid-signals');
        expect(internals.changedOptionCount()).toBe(1);

        internals.trackingForm.enablePaidSignals().control().setValue(true);
        await fixture.whenStable();
        expect(getNpmSnippet()).toContain('enablePaidSignals: true,\n  visibleTime: false');
        expect(internals.changedOptionCount()).toBe(2);

        internals.trackingForm.enableVisibleTime().control().setValue(true);
        await fixture.whenStable();
        expect(getNpmSnippet()).toContain('enablePaidSignals: true');
        expect(getNpmSnippet()).not.toContain('visibleTime');
        expect(internals.snippetCode()).toContain('data-enable-paid-signals="true"');
        expect(internals.snippetCode()).not.toContain('data-disable-visible-time');
    });

    it('counts only non-default snippet options', () => {
        expect(internals.changedOptionCount()).toBe(0);
        expect(testId('tracking-options-badge')).toBeNull();

        internals.trackingForm.collectDnt().control().setValue(true);
        internals.trackingForm.trackOutbound().control().setValue(false);
        fixture.detectChanges();
        expect(internals.changedOptionCount()).toBe(2);
        expect(testId('tracking-options-badge')).toBeTruthy();

        internals.trackingForm.collectDnt().control().setValue(false);
        internals.trackingForm.trackOutbound().control().setValue(true);
        fixture.detectChanges();
        expect(internals.changedOptionCount()).toBe(0);
    });

    it('counts a selected custom tracking domain as a changed option', () => {
        expect(internals.changedOptionCount()).toBe(0);

        selectCustomDomain();

        expect(internals.changedOptionCount()).toBe(1);
    });

    it('opens checks and refreshes with the keyboard while waiting for the first pageview', async () => {
        fixture.componentRef.setInput('site', site);
        await fixture.whenStable();
        const toggle = toggleDetails();
        const details = testId('tracking-verifier-details')!;
        expect(details.hidden).toBe(true);
        expect(toggle.getAttribute('aria-controls')).toBe(details.id);
        toggle.focus();
        await userEvent.keyboard('{Enter}');
        await fixture.whenStable();
        expect(details.hidden).toBe(false);
        expect(toggle.getAttribute('aria-expanded')).toBe('true');
        expect(details.textContent).toContain(ui.build.script);
        expect(details.textContent).toContain('/hitkeep/ingest/visible-time');
        expect(details.textContent).toContain(ui.recheckHint);

        await userEvent.keyboard('{Tab}');
        expect(document.activeElement).toBe(refreshButton());
        await userEvent.keyboard('{Enter}');
        await fixture.whenStable();
        expect(testId('tracking-verifier-comparison')?.getAttribute('role')).toBe('status');
        expect(testId('tracking-verifier-comparison')?.textContent).toContain(ui.unchanged);
        toggle.focus();
        await userEvent.keyboard(' ');
        await fixture.whenStable();
        expect(details.hidden).toBe(true);
        expect(toggle.getAttribute('aria-expanded')).toBe('false');
    });

    it('keeps the visible-time check separate from receipt and follows the chosen installation method', async () => {
        siteServiceMock.getTrackingStatus.mockReturnValue(of(liveStatus));
        fixture.componentRef.setInput('site', site);
        await fixture.whenStable();
        const toggle = testId('tracking-verifier-toggle')!.querySelector('button')!;
        expect(toggle.getAttribute('aria-expanded')).toBe('false');
        toggle.click();
        await fixture.whenStable();
        expect(toggle.getAttribute('aria-expanded')).toBe('true');
        expect(toggle.getAttribute('aria-controls')).toBe(testId('tracking-verifier-details')!.id);
        const checks = () => testId('tracking-measurement-checks')!.textContent;
        expect(checks()).toContain('ingest/visible-time');
        expect(checks()).not.toContain(en.sites.tracking.verifier.proxyCheck);
        internals.trackingForm.enableVisibleTime().control().setValue(false);
        await fixture.whenStable();
        expect(checks()).toContain(en.sites.tracking.verifier.snippetDisabled);
        expect(checks()).not.toContain('ingest/visible-time');
        internals.selectInstallMethod('cloudflare-worker');
        await fixture.whenStable();
        expect(checks()).toContain(en.sites.tracking.verifier.proxyCheck);
        expect(checks()).toContain(en.sites.tracking.verifier.build['cloudflare-worker']);
        expect(checks()).toContain('/hk/ingest/visible-time');
        internals.selectInstallMethod('server');
        await fixture.whenStable();
        expect(checks()).toContain(en.sites.tracking.verifier.serverCheck);
        expect(checks()).not.toContain('ingest/visible-time');
        expect(checks()).not.toContain(en.sites.tracking.verifier.proxyCheck);
    });

    it('lets only current editors mark a rollout before any hit and drops the draft on site change', async () => {
        fixture.componentRef.setInput('site', site);
        await fixture.whenStable();
        testId('tracking-verifier-toggle')!.querySelector('button')!.click();
        await fixture.whenStable();
        const action = () => testId('tracking-mark-change');
        expect(action()).toBeNull();
        expect(verifier().textContent).not.toContain(ui.noteHint);
        canWrite.set(true);
        await fixture.whenStable();
        expect(verifier().textContent).toContain(ui.noteHint);
        action()!.click();
        const notes = TestBed.inject(SiteAnnotationsService);
        expect(notes.draft()).toMatchObject({ granularity: 'hour', endsAt: null, body: '' });
        activeSite.set({ ...site, id: 'site-2' });
        await fixture.whenStable();
        expect(notes.draft()).toBeNull();
        expect(action()).toBeNull();
        TestBed.inject(HttpTestingController).expectNone((req) => req.url.includes('/annotations'));
    });

    it('uses the selected browser host, instance prefix or hybrid example even before a hit', async () => {
        selectCustomDomain();
        toggleDetails().click();
        const waiting = () => testId('tracking-verifier-waiting')?.textContent;
        const checks = () => testId('tracking-measurement-checks')!.textContent;
        for (const method of ['script', 'npm', 'wordpress', 'cloudflare-worker'] as const) {
            internals.selectInstallMethod(method);
            await fixture.whenStable();
            expect(waiting()).toContain(ui.waitingBrowser.replace('{{ domain }}', site.domain));
            expect(checks()).toContain(ui.build[method]);
            const path = method === 'cloudflare-worker' ? '/hk/ingest' : 'https://analytics.example.com/ingest';
            expect(checks()).toContain(ui.pageCheck.replace('{{ path }}', path));
            expect(checks()).toContain(ui.visibleCheck.replace('{{ path }}', path + '/visible-time'));
        }
        internals.selectInstallMethod('server');
        await fixture.whenStable();
        expect(waiting()).toContain(ui.waitingServer.replace('{{ domain }}', site.domain));
        expect(waiting()).toContain(ui.waitingHint);
        expect(checks()).toContain(ui.serverCheck);
        expect(checks()).not.toContain('ingest/visible-time');
        expect(checks()).not.toContain(ui.proxyCheck);
    });

    it('keeps event-only evidence separate, with independent event times and reported metadata', async () => {
        const event = '2026-11-22T03:01:05Z';
        const automatic = '2026-11-22T01:05:00Z';
        siteServiceMock.getTrackingStatus.mockReturnValue(
            of({
                ...waitingStatus,
                last_event_at: event,
                last_event_name: 'signup',
                last_automatic_event_at: automatic,
                last_automatic_event_name: 'file_download',
                tracker_source: 'bundle',
                updated_at: '2026-11-22T05:00:00Z'
            })
        );
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        toggleDetails().click();
        await fixture.whenStable();
        expect(verifier().textContent).toContain(ui.eventOnly);
        expect(fact(ui.fields.lastHit).textContent).toContain(ui.unknown);
        expect(fact(ui.fields.lastEvent).textContent).toContain('signup');
        expect(fact(ui.fields.lastEvent).querySelector('time')?.dateTime).toBe(event);
        expect(fact(ui.fields.automaticEvent).textContent).toContain('file_download');
        expect(fact(ui.fields.automaticEvent).querySelector('time')?.dateTime).toBe(automatic);
        expect(fact(ui.fields.source).textContent).toContain('bundle');
        expect(fact(ui.fields.version).textContent).toContain(ui.unknown);
        expect(fact(ui.fields.detectedHostname).textContent).toContain(ui.unknown);
        expect(verifier().textContent).toContain(ui.build.script);

        TestBed.inject(TranslocoService).setActiveLang('de');
        await fixture.whenStable();
        const translated = de.sites.tracking.verifier;
        expect(verifier().textContent).toContain(translated.eventOnly);
        expect(fact(translated.fields.version).textContent).toContain(translated.unknown);
        expect(verifier().textContent).toContain(translated.build.script);
    });

    it('uses server status at the seven-day boundary and compares pageviews, not events or summary writes', () => {
        vi.useFakeTimers();
        const checked = '2026-11-29T00:00:00.000Z';
        vi.setSystemTime(new Date(checked));
        siteServiceMock.getTrackingStatus.mockReturnValue(of({ ...liveStatus, tracker_version: '2.0', updated_at: '2026-11-28T01:00:00Z' }));
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        toggleDetails().click();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.status.live);
        expect(verifier().querySelector('time[datetime="' + checked + '"]')).toBeTruthy();
        expect(fact(ui.fields.lastHit).querySelector('time')?.dateTime).toBe(liveStatus.last_hit_at);
        expect(fact(ui.fields.source).textContent).toContain(ui.unknown);
        expect(fact(ui.fields.version).textContent).toContain('2.0');
        expect(fact(ui.fields.detectedHostname).textContent).toContain(ui.unknown);
        expect(verifier().textContent).not.toContain(ui.newer);

        vi.advanceTimersByTime(3001);
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(1);
        siteServiceMock.getTrackingStatus.mockReturnValue(of({ ...liveStatus, status: 'dormant', last_event_at: checked, updated_at: checked }));
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.status.dormant);
        expect(verifier().textContent).toContain(ui.unchanged);
        expect(verifier().textContent).not.toContain(ui.newer);

        siteServiceMock.getTrackingStatus.mockReturnValue(throwError(() => new Error('offline')));
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.unavailable);
        expect(verifier().querySelector('time')).toBeNull();
        expect(verifier().textContent).not.toContain(ui.unchanged);
        expect(verifier().textContent).toContain(ui.build.script);

        siteServiceMock.getTrackingStatus.mockReturnValue(of(liveStatus));
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.unchanged);
        siteServiceMock.getTrackingStatus.mockReturnValue(of({ ...liveStatus, last_hit_at: checked }));
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.newer);
        expect(verifier().textContent).not.toContain(ui.unchanged);
    });

    it('distinguishes a later pageview within the same millisecond from a replay at an older time', () => {
        const later = { ...liveStatus, last_hit_at: '2026-11-22T00:00:00.000021Z' };
        siteServiceMock.getTrackingStatus.mockReturnValueOnce(of(liveStatus)).mockReturnValueOnce(of(later)).mockReturnValueOnce(of(liveStatus));
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.newer);
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.unchanged);
    });

    it('preserves a mismatch even for an old hit and distinguishes the page host from the script host', () => {
        const host = 'alternate.example.test';
        siteServiceMock.getTrackingStatus.mockReturnValue(of({ ...liveStatus, status: 'domain_mismatch', last_hit_at: '2020-01-01T00:00:00Z', last_hostname: host }));
        selectCustomDomain();
        toggleDetails().click();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.status.domain_mismatch);
        expect(verifier().textContent).not.toContain(ui.status.dormant);
        expect(fact(ui.fields.configuredDomain).textContent).toContain(site.domain);
        expect(fact(ui.fields.detectedHostname).textContent).toContain(host);
        expect(verifier().textContent).toContain(ui.mismatchHint.replace('{{ host }}', host).replace('{{ domain }}', site.domain));
        expect(verifier().textContent).toContain('https://analytics.example.com/ingest');
    });

    it('marks automatic checks as paused and makes one manual check without restarting polling', () => {
        vi.useFakeTimers();
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        vi.advanceTimersByTime(120000);
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.paused);
        expect(verifier().textContent).not.toContain(ui.waitingHint);
        const reads = siteServiceMock.getTrackingStatus.mock.calls.length;
        siteServiceMock.getTrackingStatus.mockReturnValue(of(liveStatus));
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.newer);
        expect(verifier().textContent).not.toContain(ui.paused);
        vi.advanceTimersByTime(9000);
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(reads + 1);
    });

    it('keeps a slow poll in flight and blocks overlapping manual checks', () => {
        vi.useFakeTimers();
        const pending = new Subject<SiteTrackingStatus>();
        siteServiceMock.getTrackingStatus.mockReturnValueOnce(of(waitingStatus)).mockReturnValueOnce(pending);
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        expect(testId('tracking-verifier-waiting')).toBeTruthy();

        vi.advanceTimersByTime(9000);
        fixture.detectChanges();
        expect(refreshButton().disabled).toBe(true);
        refreshStatus();
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(2);

        pending.next(liveStatus);
        pending.complete();
        fixture.detectChanges();
        expect(testId('tracking-verifier-waiting')).toBeNull();
        expect(verifier().querySelector('p-tag')?.textContent).toContain(en.sites.tracking.verifier.status.live);
        expect(verifier().querySelector('time')?.dateTime).toBe(liveStatus.last_hit_at);

        vi.advanceTimersByTime(9000);
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(2);
    });

    it('bounds a manual recheck and keeps the chosen troubleshooting steps on timeout', () => {
        vi.useFakeTimers();
        const pending = new Subject<SiteTrackingStatus>();
        siteServiceMock.getTrackingStatus.mockReturnValueOnce(of(waitingStatus)).mockReturnValueOnce(pending);
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        internals.selectInstallMethod('cloudflare-worker');
        toggleDetails().click();
        vi.advanceTimersByTime(500);
        refreshStatus();
        vi.advanceTimersByTime(15000);
        fixture.detectChanges();
        expect(pending.observed).toBe(false);
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(2);
        expect(refreshButton().disabled).toBe(false);
        expect(verifier().textContent).toContain(ui.unavailable);
        expect(verifier().textContent).toContain(ui.proxyCheck);
        expect(verifier().textContent).toContain('/hk/ingest/visible-time');
        expect(verifier().querySelector('dl')).toBeNull();
    });

    it('reports a failed read and allows a manual retry after polling ends', () => {
        vi.useFakeTimers();
        siteServiceMock.getTrackingStatus.mockReturnValue(throwError(() => new Error('Unavailable')));
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();

        expect(verifier().textContent).toContain(en.sites.tracking.verifier.unavailable);
        expect(verifier().textContent).not.toContain(en.sites.tracking.verifier.empty);
        expect(testId('tracking-verifier-waiting')).toBeNull();

        vi.advanceTimersByTime(120000);
        const reads = siteServiceMock.getTrackingStatus.mock.calls.length;
        vi.advanceTimersByTime(9000);
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(reads);

        siteServiceMock.getTrackingStatus.mockReturnValue(of(liveStatus));
        refreshStatus();
        fixture.detectChanges();
        expect(siteServiceMock.getTrackingStatus).toHaveBeenCalledTimes(reads + 1);
        expect(verifier().textContent).not.toContain(en.sites.tracking.verifier.unavailable);
        expect(verifier().querySelector('time')?.dateTime).toBe(liveStatus.last_hit_at);
    });

    it('resets the method, snippet options, custom host and comparison when the selected site changes', () => {
        const other = { ...site, id: 'site-2', domain: 'other.example.test' };
        siteServiceMock.getTrackingStatus.mockReturnValue(of(liveStatus));
        selectCustomDomain();
        internals.trackingForm.enableVisibleTime().control().setValue(false);
        internals.trackingForm.enablePaidSignals().control().setValue(true);
        internals.selectInstallMethod('cloudflare-worker');
        toggleDetails().click();
        refreshStatus();
        fixture.detectChanges();
        expect(internals.changedOptionCount()).toBe(3);
        expect(verifier().textContent).toContain(ui.unchanged);
        expect(verifier().textContent).toContain(ui.proxyCheck);

        // Even a response to the new request can contain another site's payload.
        fixture.componentRef.setInput('site', other);
        fixture.detectChanges();
        expect(testId('tracking-snippet')).toBeTruthy();
        expect(internals.changedOptionCount()).toBe(0);
        expect(internals.snippetCode()).toContain('/hitkeep/hk.js');
        expect(internals.snippetCode()).not.toMatch(/enable-paid-signals|disable-visible-time|analytics.example.com/);
        expect(testId('tracking-verifier-details')!.hidden).toBe(true);
        expect(verifier().textContent).toContain(ui.unavailable);
        expect(verifier().querySelector('time')).toBeNull();
        expect(verifier().textContent).not.toContain(ui.unchanged);
        expect(testId('tracking-domain-error')?.textContent).toContain(window.location.origin + '/hitkeep');
        internals.trackingDomainControl.setValue('domain-1');
        expect(internals.trackerHostURL()).toMatch(/\/hitkeep$/);

        siteServiceMock.getTrackingStatus.mockReturnValue(of({ ...liveStatus, site_id: other.id, configured_domain: other.domain }));
        refreshStatus();
        fixture.detectChanges();
        expect(verifier().textContent).toContain(ui.status.live);
        expect(verifier().textContent).not.toContain(ui.unchanged);
        expect(verifier().textContent).not.toContain(ui.newer);
    });

    it('isolates checking and responses by site and cancels pending work on destruction', () => {
        vi.useFakeTimers();
        const otherSite = { ...site, id: 'site-2', domain: 'other.example.com' };
        const oldRequest = new Subject<SiteTrackingStatus>();
        const newRequest = new Subject<SiteTrackingStatus>();
        const oldDomains = new Subject<typeof customDomainOptions>();
        const newDomains = new Subject<typeof customDomainOptions>();
        siteServiceMock.getTrackingDomainOptions.mockReturnValueOnce(oldDomains).mockReturnValueOnce(newDomains);
        siteServiceMock.getTrackingStatus.mockReturnValueOnce(oldRequest).mockReturnValueOnce(newRequest);
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();

        fixture.componentRef.setInput('site', otherSite);
        oldRequest.next(liveStatus);
        fixture.detectChanges();
        expect(oldRequest.observed).toBe(false);
        expect(oldDomains.observed).toBe(false);
        expect(verifier().querySelector('time')).toBeNull();
        expect(siteServiceMock.getTrackingStatus.mock.calls).toEqual([[site.id], [otherSite.id]]);

        newRequest.next({ ...waitingStatus, site_id: otherSite.id, configured_domain: otherSite.domain });
        fixture.detectChanges();
        expect(testId('tracking-verifier-waiting')?.textContent).toContain(otherSite.domain);
        fixture.destroy();
        expect(newRequest.observed).toBe(false);
        expect(newDomains.observed).toBe(false);
        // Allow the final change detection frame scheduled by the resource to settle.
        vi.advanceTimersToNextFrame();
        expect(vi.getTimerCount()).toBe(0);
    });
});
