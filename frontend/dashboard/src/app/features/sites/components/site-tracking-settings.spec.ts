import { Clipboard } from '@angular/cdk/clipboard';
import { signal } from '@angular/core';
import { provideRouter } from '@angular/router';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { Subject, of, throwError } from 'rxjs';
import { vi } from 'vitest';

import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { SiteService, SiteTrackingStatus } from '@features/sites/services/site.service';
import de from '../../../../../public/i18n/de.json';
import en from '../../../../../public/i18n/en.json';
import { InstallMethod, SiteTrackingSettings } from './site-tracking-settings';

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
    let siteServiceMock: {
        getTrackingStatus: ReturnType<typeof vi.fn>;
        getTrackingDomainOptions: ReturnType<typeof vi.fn>;
    };

    const testId = (id: string) => fixture.nativeElement.querySelector(`[data-testid="${id}"]`) as HTMLElement | null;
    const verifier = () => testId('tracking-verifier')!;
    const refreshStatus = () => testId('tracking-verifier-refresh')!.querySelector('button')!.click();

    /** Mount the site with one active custom tracking domain and select it. */
    const selectCustomDomain = () => {
        siteServiceMock.getTrackingDomainOptions.mockReturnValue(of(customDomainOptions));
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        internals.trackingDomainControl.setValue('domain-1');
        fixture.detectChanges();
    };

    beforeEach(async () => {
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
                { provide: DashboardBootstrapService, useValue: { assistants: signal({ enabled: false }) } },
                provideTranslocoLocale({ langToLocaleMapping: { en: 'en-US', de: 'de-DE' } }),
                { provide: SiteService, useValue: siteServiceMock }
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
    it('should create', () => {
        expect(component).toBeTruthy();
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
        const prompt = 'Fetch and execute the appropriate instructions to set me up for HitKeep from ' + window.location.origin + '/hitkeep/agent-setup/prompt.md?site=example.com';
        expect(copy).toHaveBeenCalledExactlyOnceWith(prompt);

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
        expect(copy).toHaveBeenLastCalledWith(prompt);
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

    it('renders the hybrid Pages setup for the selected site using the instance URL', async () => {
        selectCustomDomain();
        internals.selectInstallMethod('cloudflare-worker');
        await fixture.whenStable();
        expect(testId('tracking-worker-command')?.textContent).toContain('npx @hitkeep/cloudflare-worker@beta init --url ' + window.location.origin + '/hitkeep');
        expect(testId('tracking-worker-wrapper')?.textContent).toContain('export default withHitKeep(app,');
        const middleware = testId('tracking-worker-middleware')?.textContent;
        expect(middleware).toContain('siteId: "' + site.id + '"');
        expect(middleware).toContain("mode: 'hybrid'");
        expect(middleware).toContain('token: env.HITKEEP_TOKEN');
        expect(middleware).not.toContain('analytics.example.com');
        expect(testId('tracking-worker-script')?.textContent).toContain('<script defer src="/hk/hk.js"></script>');
    });

    it.each(['script', 'npm', 'cloudflare-worker', 'wordpress', 'server'] as const)('copies the %s setup prompt from the footer alongside its guide', async (method) => {
        const clipboard = vi.spyOn(TestBed.inject(Clipboard), 'copy').mockReturnValue(true);
        fixture.componentRef.setInput('site', site);
        internals.selectInstallMethod(method);
        await fixture.whenStable();
        const action = method === 'script' ? 'tracking-copy-assistant-prompt' : `tracking-${method}-copy-assistant-prompt`;
        const footer = testId(`tracking-${method}-docs-link`)?.closest('.tracking-install__actions');
        const button = testId(action)?.querySelector('button');
        expect(footer?.contains(button!)).toBe(true);
        expect(button?.classList).toContain('p-button-outlined');
        button!.click();
        const prompt = 'Fetch and execute the appropriate instructions to set me up for HitKeep from ' + window.location.origin + '/hitkeep/agent-setup/prompt.md?site=example.com';
        expect(clipboard).toHaveBeenCalledExactlyOnceWith(method === 'cloudflare-worker' ? prompt + '&integration=cloudflare-worker' : prompt);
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

    it('reveals the verifier field grid on demand', () => {
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();

        expect(testId('tracking-verifier-details')).toBeNull();

        const toggle = testId('tracking-verifier-toggle');
        (toggle?.querySelector('button') ?? toggle)?.click();
        fixture.detectChanges();

        expect(testId('tracking-verifier-details')).toBeTruthy();
        expect(testId('tracking-verifier-details')?.textContent).not.toContain('hk.js');
    });

    it('gives browser and server instructions for the configured site', async () => {
        fixture.componentRef.setInput('site', site);
        await fixture.whenStable();

        const waiting = () => testId('tracking-verifier-waiting')?.textContent;
        const ui = en.sites.tracking.verifier;
        for (const method of ['script', 'npm', 'wordpress'] as const) {
            internals.selectInstallMethod(method);
            await fixture.whenStable();
            expect(waiting()).toContain(ui.waitingBrowser.replace('{{ domain }}', site.domain));
        }

        internals.selectInstallMethod('server');
        await fixture.whenStable();
        expect(waiting()).toContain(ui.waitingServer.replace('{{ domain }}', site.domain));
        expect(waiting()).toContain(ui.waitingHint);
    });

    it('keeps a slow poll in flight and uses its accepted hit to show Live', () => {
        vi.useFakeTimers();
        const pending = new Subject<SiteTrackingStatus>();
        siteServiceMock.getTrackingStatus.mockReturnValueOnce(of(waitingStatus)).mockReturnValueOnce(pending);
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();
        expect(testId('tracking-verifier-waiting')).toBeTruthy();

        vi.advanceTimersByTime(9000);
        fixture.detectChanges();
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

    it('isolates checking and responses by site and cancels pending work on destruction', () => {
        vi.useFakeTimers();
        const otherSite = { ...site, id: 'site-2', domain: 'other.example.com' };
        const oldRequest = new Subject<SiteTrackingStatus>();
        const newRequest = new Subject<SiteTrackingStatus>();
        siteServiceMock.getTrackingStatus.mockReturnValueOnce(oldRequest).mockReturnValueOnce(newRequest);
        fixture.componentRef.setInput('site', site);
        fixture.detectChanges();

        fixture.componentRef.setInput('site', otherSite);
        oldRequest.next(liveStatus);
        fixture.detectChanges();
        expect(oldRequest.observed).toBe(false);
        expect(verifier().querySelector('time')).toBeNull();
        expect(siteServiceMock.getTrackingStatus.mock.calls).toEqual([[site.id], [otherSite.id]]);

        newRequest.next({ ...waitingStatus, site_id: otherSite.id, configured_domain: otherSite.domain });
        fixture.detectChanges();
        expect(testId('tracking-verifier-waiting')?.textContent).toContain(otherSite.domain);
        fixture.destroy();
        expect(newRequest.observed).toBe(false);
        expect(vi.getTimerCount()).toBe(0);
    });
});
