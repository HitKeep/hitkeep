import { agentSetupPrompt } from '@components/agent-setup-pill/agent-setup-pill';
import { DOCUMENT } from '@angular/common';
import { ChangeDetectionStrategy, Component, computed, effect, inject, input, signal, untracked } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';

import { FormControl, FormsModule, ReactiveFormsModule } from '@angular/forms';
import { RouterLink } from '@angular/router';
import { compatForm } from '@angular/forms/signals/compat';
import { Site, SiteTrackingDomainOptions } from '@models/analytics.types';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { TranslocoDatePipe } from '@jsverse/transloco-locale';
import { ButtonModule } from '@openng/optimus-ui/button';
import { FieldsetModule } from '@openng/optimus-ui/fieldset';
import { MessageModule } from '@openng/optimus-ui/message';
import { SelectModule } from '@openng/optimus-ui/select';
import { SelectButtonModule } from '@openng/optimus-ui/selectbutton';
import { TagModule } from '@openng/optimus-ui/tag';
import { ToggleSwitchModule } from '@openng/optimus-ui/toggleswitch';
import { SiteService, SiteTrackingStatus } from '@features/sites/services/site.service';
import { SiteAnnotationsService } from '@features/annotations/site-annotations.service';
import { CodeBlock } from '@components/code-block/code-block';
import { CopyControl } from '@components/copy-control/copy-control';
import { DocsLink, DocsLinkVariant } from '@components/docs-link/docs-link';
import { RelativeDateTime } from '@components/relative-date-time/relative-date-time';
import { SettingsCard } from '@features/settings/components/settings-card';
import { DOCS_LINKS, localizedDocsUrl, NPM_PACKAGE_NAME, NPM_PACKAGE_URL, WORDPRESS_PLUGIN_URL } from '@core/config/docs-links';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { injectActiveLang } from '@core/i18n/active-lang';
import { DISCLOSURE_FIELDSET_DESIGN_TOKENS } from '@core/theme/hitkeep-preset';
import { browserAbsoluteAppUrl } from '@core/interceptors/base-path.interceptor';
import { Subject, catchError, exhaustMap, finalize, interval, map, merge, of, takeUntil, takeWhile, timeout, timer } from 'rxjs';

interface TrackingDomainSelectOption {
    label: string;
    value: string | null;
}

const INSTALL_METHODS = ['script', 'npm', 'cloudflare-worker', 'wordpress', 'server'] as const;
const STATUS_POLL_INTERVAL = 3000;
const STATUS_POLL_WINDOW = 120000;
const STATUS_REQUEST_TIMEOUT = 15000;

// OAuth needs an unescaped HTTPS issuer. Only copy shell-safe origins and path characters.
export function workerInitCommand(instanceURL: string): string | null {
    const match = /^https:\/\/[\w.:[\]-]+((?:\/[\w.~$&+,=:@-]+)*\/?)$/.exec(instanceURL);
    if (!match || !URL.canParse(instanceURL)) return null;
    const url = new URL(instanceURL);
    if (url.port === '0' || url.pathname !== (match[1] || '/')) return null;
    return `node node_modules/@hitkeep/cloudflare-worker/dist/cli.js init --url '${instanceURL}'`;
}

function newerPageview(current?: string, previous?: string): boolean {
    if (!current || !previous) return !!current;
    const elapsed = Date.parse(current) - Date.parse(previous);
    if (elapsed !== 0) return elapsed > 0;

    // Two recorded pageviews can fall within the same JavaScript millisecond.
    const fraction = (time: string) => Number(time.match(/\.\d+/)?.[0] ?? 0);
    return fraction(current) > fraction(previous);
}

/** The supported ways to get data into HitKeep. */
export type InstallMethod = (typeof INSTALL_METHODS)[number];

interface InstallLink {
    href: string;
    labelKey: string;
    testId: string;
    variant: DocsLinkVariant;
}

/** Each method's guides, primary first. Rendered as one row below the method body. */
const installLinks = (language: string): Record<InstallMethod, readonly InstallLink[]> => ({
    script: [{ href: DOCS_LINKS.trackerArchitecture, labelKey: 'sites.tracking.install.script.docsAction', testId: 'tracking-script-docs-link', variant: 'outlined' }],
    npm: [
        { href: DOCS_LINKS.npmPackage, labelKey: 'sites.tracking.install.npm.docsAction', testId: 'tracking-npm-docs-link', variant: 'outlined' },
        { href: NPM_PACKAGE_URL, labelKey: 'sites.tracking.install.npm.registryAction', testId: 'tracking-npm-registry-link', variant: 'text' }
    ],
    'cloudflare-worker': [{ href: localizedDocsUrl('cloudflareWorker', language), labelKey: 'sites.tracking.install.cloudflareWorker.guide', testId: 'tracking-cloudflare-worker-docs-link', variant: 'outlined' }],
    wordpress: [
        { href: WORDPRESS_PLUGIN_URL, labelKey: 'sites.tracking.install.wordpress.directoryAction', testId: 'tracking-wordpress-directory-link', variant: 'outlined' },
        { href: DOCS_LINKS.wordpress, labelKey: 'sites.tracking.install.wordpress.docsAction', testId: 'tracking-wordpress-docs-link', variant: 'text' }
    ],
    server: [
        { href: DOCS_LINKS.serverSideTracking, labelKey: 'sites.tracking.install.server.docsAction', testId: 'tracking-server-docs-link', variant: 'outlined' },
        { href: DOCS_LINKS.apiClients, labelKey: 'sites.tracking.install.server.tokenAction', testId: 'tracking-server-token-link', variant: 'text' }
    ]
});

@Component({
    selector: 'app-site-tracking-settings',
    imports: [
        RouterLink,
        FormsModule,
        ReactiveFormsModule,
        ButtonModule,
        FieldsetModule,
        MessageModule,
        SelectModule,
        SelectButtonModule,
        TagModule,
        ToggleSwitchModule,
        CodeBlock,
        CopyControl,
        DocsLink,
        RelativeDateTime,
        SettingsCard,
        TranslocoDatePipe,
        TranslocoPipe
    ],
    templateUrl: './site-tracking-settings.html',
    styleUrl: './site-tracking-settings.css',
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class SiteTrackingSettings {
    private readonly annotations = inject(SiteAnnotationsService);
    private siteService = inject(SiteService);
    private document = inject(DOCUMENT);
    private transloco = inject(TranslocoService);
    protected readonly assistants = inject(DashboardBootstrapService).assistants;
    site = input.required<Site | null>();
    private readonly siteId = computed(() => this.site()?.id);
    private readonly manualStatusRefresh = new Subject<'manual'>();
    protected readonly polling = signal(false);
    protected readonly timestampFormat = { dateStyle: 'medium', timeStyle: 'long' } as const;
    protected readonly checkedAt = signal<string | null>(null);
    protected readonly comparison = signal<'newer' | 'unchanged' | null>(null);
    protected readonly statusResult = signal<SiteTrackingStatus | 'unavailable' | null>(null);
    protected readonly trackingStatus = computed(() => {
        const result = this.statusResult();
        return result === 'unavailable' ? null : result;
    });
    protected readonly observations = computed(() => {
        const status = this.trackingStatus();
        return [
            { key: 'firstHit', at: status?.first_hit_at },
            { key: 'lastHit', at: status?.last_hit_at },
            { key: 'lastEvent', at: status?.last_event_at, name: status?.last_event_name },
            { key: 'automaticEvent', at: status?.last_automatic_event_at, name: status?.last_automatic_event_name }
        ];
    });
    protected isLoadingStatus = signal(false);
    protected trackingDomainOptions = signal<SiteTrackingDomainOptions | null>(null);
    protected isLoadingTrackingDomains = signal(false);
    /** The instance's own tracker URL. Derived from `<base href>`, which never changes. */
    private readonly defaultTrackerURL = browserAbsoluteAppUrl(this.document, '/hk.js');
    protected readonly trackingDomainControl = new FormControl<string | null>(null);
    private readonly selectedTrackingDomainID = toSignal(this.trackingDomainControl.valueChanges, { initialValue: this.trackingDomainControl.value });
    private readonly activeLanguage = injectActiveLang();
    private readonly trackingFormModel = signal({
        collectDnt: new FormControl(false, { nonNullable: true }),
        disableBeacon: new FormControl(false, { nonNullable: true }),
        enableWebVitals: new FormControl(false, { nonNullable: true }),
        enablePaidSignals: new FormControl(false, { nonNullable: true }),
        telClicks: new FormControl(false, { nonNullable: true }),
        mailtoClicks: new FormControl(false, { nonNullable: true }),
        enableVisibleTime: new FormControl(true, { nonNullable: true }),
        trackOutbound: new FormControl(true, { nonNullable: true }),
        trackDownloads: new FormControl(true, { nonNullable: true }),
        trackForms: new FormControl(true, { nonNullable: true }),
        enableDeclarativeEvents: new FormControl(false, { nonNullable: true })
    });
    protected readonly trackingForm = compatForm(this.trackingFormModel);

    protected readonly installLinks = computed(() => installLinks(this.activeLanguage()));
    protected readonly fieldsetDesignTokens = DISCLOSURE_FIELDSET_DESIGN_TOKENS;

    protected readonly installMethod = signal<InstallMethod>('script');
    protected readonly verifierExpanded = signal(false);
    protected readonly canMarkChange = computed(() => this.annotations.canWrite() && this.annotations.siteId() === this.site()?.id);

    protected statusLabelKey = computed(() => `sites.tracking.verifier.status.${this.trackingStatus()?.status ?? 'waiting'}`);
    protected activeTrackingDomains = computed(() => (this.trackingDomainOptions()?.domains ?? []).filter((domain) => domain.active));
    protected selectedSnippetTrackingDomain = computed(() => {
        const selectedID = this.selectedTrackingDomainID();
        return selectedID ? (this.activeTrackingDomains().find((domain) => domain.id === selectedID) ?? null) : null;
    });
    protected trackingDomainSelectOptions = computed<TrackingDomainSelectOption[]>(() => {
        this.activeLanguage();
        return [{ label: this.transloco.translate('sites.tracking.domains.defaultOption'), value: null }, ...this.activeTrackingDomains().map((domain) => ({ label: domain.hostname, value: domain.id }))];
    });
    protected selectedTrackingDomainHint = computed(() => {
        this.activeLanguage();
        const selectedDomain = this.selectedSnippetTrackingDomain();
        if (selectedDomain) {
            return this.transloco.translate('sites.tracking.domains.selectedHint', { hostname: selectedDomain.hostname });
        }
        return this.trackingDomainOptions()?.default_url || this.defaultTrackerURL;
    });
    protected statusSeverity = computed<'info' | 'warn' | 'secondary' | 'danger'>(() => {
        switch (this.trackingStatus()?.status) {
            case 'live':
                return 'info';
            case 'dormant':
                return 'warn';
            case 'domain_mismatch':
                return 'danger';
            default:
                return 'secondary';
        }
    });

    protected readonly installMethodOptions = computed(() => {
        this.activeLanguage();
        const icons: Record<string, string | null> = {
            script: null,
            npm: 'icons/brands/npm.svg',
            'cloudflare-worker': 'icons/brands/cloudflare.svg',
            wordpress: 'icons/brands/wordpress.svg'
        };
        return INSTALL_METHODS.map((value) => ({ value, label: this.transloco.translate(`sites.tracking.install.methods.${value}`), iconSrc: icons[value] ?? null }));
    });

    protected readonly installTitle = computed(() => {
        this.activeLanguage();
        const domain = this.site()?.domain;
        return domain ? this.transloco.translate('sites.tracking.install.title', { domain }) : this.transloco.translate('sites.tracking.install.titleFallback');
    });

    /** URL of the tracker script itself, honoring a selected custom tracking domain. */
    private readonly snippetScriptURL = computed(() => {
        const selectedDomain = this.selectedSnippetTrackingDomain();
        return selectedDomain ? `https://${selectedDomain.hostname}/hk.js` : this.defaultTrackerURL;
    });

    /**
     * Base URL of the HitKeep instance serving the tracker. Derived by stripping the
     * script filename rather than recomputing, so subdirectory installs keep their prefix.
     */
    protected readonly trackerHostURL = computed(() => this.snippetScriptURL().replace(/\/hk\.js$/, ''));

    protected readonly pageviewURL = computed(() => (this.installMethod() === 'cloudflare-worker' ? '/hk/ingest' : this.trackerHostURL() + '/ingest'));

    protected readonly snippetCode = computed(() => {
        const scriptURL = this.snippetScriptURL();

        let attrs = '';
        if (this.trackingForm.collectDnt().value()) attrs += ' data-collect-dnt="true"';
        if (this.trackingForm.disableBeacon().value()) attrs += ' data-disable-beacon="true"';
        if (this.trackingForm.enableWebVitals().value()) attrs += ' data-enable-web-vitals="true"';
        if (this.trackingForm.enablePaidSignals().value()) attrs += ' data-enable-paid-signals="true"';
        if (this.trackingForm.telClicks().value()) attrs += ' data-enable-tel-clicks="true"';
        if (this.trackingForm.mailtoClicks().value()) attrs += ' data-enable-mailto-clicks="true"';
        if (!this.trackingForm.trackOutbound().value()) attrs += ' data-disable-outbound-tracking="true"';
        if (!this.trackingForm.trackDownloads().value()) attrs += ' data-disable-download-tracking="true"';
        if (!this.trackingForm.trackForms().value()) attrs += ' data-disable-form-tracking="true"';
        if (this.trackingForm.enableDeclarativeEvents().value()) attrs += ' data-enable-declarative-events="true"';
        if (!this.trackingForm.enableVisibleTime().value()) attrs += ' data-disable-visible-time="true"';

        return `<script async src="${scriptURL}"${attrs} referrerpolicy="no-referrer"></script>`;
    });

    private readonly instanceURL = this.defaultTrackerURL.slice(0, -'/hk.js'.length);
    protected readonly workerCommand = 'npm install @hitkeep/cloudflare-worker@0.1.0-beta.6';
    protected readonly workerInit = workerInitCommand(this.instanceURL);
    protected readonly workerScript = '<script defer src="/hk/hk.js?v=20261211"></script>';
    protected readonly workerSnippets = computed(() => {
        const site = this.site();
        if (!site) return null;
        const options = `(env) => ({
  endpoint: ${JSON.stringify(this.instanceURL)},
  siteId: ${JSON.stringify(site.id)},
  token: env.HITKEEP_TOKEN,
  mode: 'hybrid',
})`;
        return {
            worker: `import { withHitKeep } from '@hitkeep/cloudflare-worker';
import app from './app';

export default withHitKeep(app, ${options});`,
            pages: `import { createHitKeepMiddleware } from '@hitkeep/cloudflare-worker';

interface Env { HITKEEP_TOKEN: string }

const hitkeep = createHitKeepMiddleware<Env>(${options});

export const onRequest: PagesFunction<Env> = (context) =>
  hitkeep(context.request, context.env, context, () => context.next());`
        };
    });

    protected readonly npmInstallCommand = `npm install ${NPM_PACKAGE_NAME}`;

    private readonly npmOptions = computed(() => {
        const options: string[] = [];
        if (this.trackingForm.collectDnt().value()) options.push('respectDoNotTrack: false');
        if (this.trackingForm.disableBeacon().value()) options.push('useBeacon: false');
        if (this.trackingForm.enableWebVitals().value()) options.push('webVitals: true');
        if (this.trackingForm.enablePaidSignals().value()) options.push('enablePaidSignals: true');
        if (this.trackingForm.telClicks().value()) options.push('telClicks: true');
        if (this.trackingForm.mailtoClicks().value()) options.push('mailtoClicks: true');
        if (!this.trackingForm.enableVisibleTime().value()) options.push('visibleTime: false');
        if (!this.trackingForm.trackOutbound().value()) options.push('outboundLinks: false');
        if (!this.trackingForm.trackDownloads().value()) options.push('fileDownloads: false');
        if (!this.trackingForm.trackForms().value()) options.push('formSubmissions: false');
        if (this.trackingForm.enableDeclarativeEvents().value()) options.push('declarativeEvents: true');
        return options;
    });

    protected readonly npmInitSnippet = computed(() => {
        const host = `host: '${this.trackerHostURL()}'`;
        const options = this.npmOptions();
        const config = options.length ? `{\n  ${[host, ...options].join(',\n  ')}\n}` : `{ ${host} }`;
        return `import { init } from '${NPM_PACKAGE_NAME}';\n\ninit(${config});`;
    });

    protected readonly serverIngestSnippet = computed(() => {
        const domain = this.site()?.domain || 'example.com';
        return [
            `curl -X POST "${browserAbsoluteAppUrl(this.document, '/api/ingest/server/pageview')}" \\`,
            '  -H "Authorization: Bearer $HITKEEP_API_TOKEN" \\',
            '  -H "Content-Type: application/json" \\',
            "  -d '{",
            `    "url": "https://${domain}/pricing",`,
            `    "timestamp": "'"$(date -u +%Y-%m-%dT%H:%M:%SZ)"'",`,
            '    "visitor_ip": "203.0.113.42",',
            '    "user_agent": "Mozilla/5.0"',
            "  }'"
        ].join('\n');
    });

    /** How many snippet options differ from their defaults, shown on the collapsed fieldset. */
    protected readonly changedOptionCount = computed(() => this.npmOptions().length + (this.selectedSnippetTrackingDomain() ? 1 : 0));

    protected readonly assistantPrompt = computed(() => {
        const site = this.site();
        return site ? agentSetupPrompt(this.document, site.domain, this.installMethod() === 'cloudflare-worker' ? 'cloudflare-worker' : undefined) : '';
    });

    constructor() {
        effect((onCleanup) => {
            const siteId = this.siteId();
            untracked(() => {
                this.installMethod.set('script');
                this.verifierExpanded.set(false);
                for (const control of Object.values(this.trackingFormModel())) control.reset();
                this.trackingDomainControl.reset();
                this.trackingDomainOptions.set(null);
                this.statusResult.set(null);
                this.checkedAt.set(null);
                this.comparison.set(null);
            });
            if (!siteId) return;

            this.isLoadingTrackingDomains.set(true);
            const domains = this.siteService
                .getTrackingDomainOptions(siteId)
                .pipe(finalize(() => this.isLoadingTrackingDomains.set(false)))
                .subscribe({
                    next: (options) => {
                        if (this.siteId() === siteId && options.site_id === siteId) this.trackingDomainOptions.set(options);
                    },
                    error: () => this.trackingDomainOptions.set(null)
                });
            const statusChecks = this.watchStatus(siteId);
            onCleanup(() => {
                domains.unsubscribe();
                statusChecks.unsubscribe();
            });
        });
    }

    private watchStatus(siteId: string) {
        // Compare only successful observations from this site. A read failure
        // hides stale evidence but does not turn the next hit into a new one.
        let previous: SiteTrackingStatus | undefined;
        this.polling.set(true);
        const poll = interval(STATUS_POLL_INTERVAL).pipe(
            takeUntil(timer(STATUS_POLL_WINDOW)),
            takeWhile(() => !previous || previous.status === 'waiting'),
            finalize(() => this.polling.set(false))
        );
        return merge(of(null), this.manualStatusRefresh, poll)
            .pipe(
                exhaustMap((trigger) => {
                    this.isLoadingStatus.set(true);
                    return this.siteService.getTrackingStatus(siteId).pipe(
                        timeout({ first: STATUS_REQUEST_TIMEOUT }),
                        catchError(() => of(null)),
                        map((status) => ({ status, manual: trigger === 'manual' })),
                        finalize(() => this.isLoadingStatus.set(false))
                    );
                })
            )
            .subscribe(({ status, manual }) => {
                if (this.siteId() !== siteId) return;
                if (!status || status.site_id !== siteId) {
                    this.comparison.set(null);
                    this.statusResult.set('unavailable');
                    this.checkedAt.set(null);
                    return;
                }
                this.statusResult.set(status);
                this.checkedAt.set(new Date().toISOString());
                if (manual && previous) {
                    this.comparison.set(newerPageview(status.last_hit_at, previous.last_hit_at) ? 'newer' : 'unchanged');
                } else if (previous?.last_hit_at !== status.last_hit_at) {
                    this.comparison.set(null);
                }
                previous = status;
            });
    }

    protected selectInstallMethod(method: InstallMethod | null) {
        if (method) {
            this.installMethod.set(method);
        }
    }

    protected toggleVerifierDetails() {
        this.verifierExpanded.update((expanded) => !expanded);
    }

    protected markMeasurementChange(trigger: HTMLButtonElement) {
        if (this.canMarkChange()) {
            this.annotations.open({ startsAt: new Date(), endsAt: null, body: '', granularity: 'hour' }, trigger);
        }
    }

    protected refreshStatus() {
        this.manualStatusRefresh.next('manual');
    }
}
