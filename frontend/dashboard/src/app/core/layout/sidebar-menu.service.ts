import { computed, inject, Service } from '@angular/core';
import { toSignal } from '@angular/core/rxjs-interop';
import { NavigationEnd, Router } from '@angular/router';
import { injectActiveLang } from '@core/i18n/active-lang';
import { TranslocoService } from '@jsverse/transloco';
import { MenuItem } from '@openng/optimus-ui/api';
import { filter, map, startWith } from 'rxjs';
import { INSTANCE_CAPABILITIES, SITE_CAPABILITIES, TEAM_CAPABILITIES } from '@core/access/capabilities';
import { AccessService } from '@services/access.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { ShareService } from '@services/share.service';

interface SidebarItem {
    labelKey: string;
    icon: string;
    iconSrc?: string;
    routerLink?: string;
    shareRouterLink?: string;
    url?: string;
    target?: string;
    exact?: boolean;
    visible?: () => boolean;
    items?: SidebarItem[];
}

interface SidebarSection {
    id: string;
    labelKey?: string;
    collapsible?: boolean;
    visible?: () => boolean;
    items: SidebarItem[];
}

export type SidebarMenuSectionItem = MenuItem & { sectionId?: string; collapsible?: boolean };

@Service({ autoProvided: false })
export class SidebarMenuService {
    private static readonly docsURL = 'https://hitkeep.com/guides/introduction/';
    private static readonly supportFallbackURL = 'https://hitkeep.com/support/help/';

    private readonly transloco = inject(TranslocoService);
    private readonly access = inject(AccessService);
    private readonly bootstrap = inject(DashboardBootstrapService);
    private readonly share = inject(ShareService);
    private readonly router = inject(Router);
    private readonly activeLanguage = injectActiveLang();
    private readonly activeUrl = toSignal(
        this.router.events.pipe(
            filter((event): event is NavigationEnd => event instanceof NavigationEnd),
            map((event) => event.urlAfterRedirects),
            startWith(this.router.url)
        ),
        { initialValue: this.router.url }
    );

    private readonly activePath = computed(() => this.activeUrl().split(/[?#]/, 1)[0] || '/');

    readonly searchableItems = computed<MenuItem[]>(() => {
        const leaves = (items: MenuItem[]): MenuItem[] => items.flatMap((item) => (item.items?.length ? leaves(item.items) : item.routerLink || item.url ? [item] : []));
        return leaves(this.desktopItems());
    });

    readonly desktopItems = computed(() => this.buildItems());

    readonly activeSectionId = computed(() => {
        this.activeLanguage();
        this.activePath();
        for (const section of this.sections()) {
            if (section.collapsible && this.sectionVisible(section) && this.sectionHasActiveItem(section)) {
                return section.id;
            }
        }
        return null;
    });

    mobileItems(close: () => void): MenuItem[] {
        return this.buildItems(close);
    }

    private buildItems(close?: () => void): SidebarMenuSectionItem[] {
        this.activeLanguage();
        const activeUrl = this.activePath();
        return this.sections()
            .filter((section) => this.sectionVisible(section))
            .map((section) => this.sectionItem(section, close, activeUrl))
            .filter((section) => section.items?.length);
    }

    private sectionVisible(section: SidebarSection): boolean {
        return section.visible?.() ?? true;
    }

    private sectionHasActiveItem(section: SidebarSection): boolean {
        return section.items.some((item) => this.itemOrDescendantActive(item));
    }

    private itemOrDescendantActive(item: SidebarItem): boolean {
        const routerLink = this.routerLinkFor(item);
        if (routerLink && this.urlMatches(this.activeUrl(), routerLink, item.exact)) {
            return true;
        }
        return item.items?.some((child) => this.itemOrDescendantActive(child)) ?? false;
    }

    private sectionItem(section: SidebarSection, close: (() => void) | undefined, activeUrl: string): SidebarMenuSectionItem {
        const items = section.items.map((item) => this.menuItem(item, close, activeUrl)).filter((item): item is MenuItem => !!item);
        return {
            sectionId: section.id,
            collapsible: section.collapsible ?? false,
            label: section.labelKey ? this.transloco.translate(section.labelKey) : '',
            expanded: true,
            items
        };
    }

    private menuItem(item: SidebarItem, close: (() => void) | undefined, activeUrl: string): MenuItem | null {
        if (item.visible && !item.visible()) {
            return null;
        }
        const routerLink = this.routerLinkFor(item);
        const items = item.items?.map((child) => this.menuItem(child, close, activeUrl)).filter((child): child is MenuItem => !!child);
        const hasChildren = !!items?.length;
        return {
            label: this.transloco.translate(item.labelKey),
            icon: item.icon,
            state: item.iconSrc ? { iconSrc: item.iconSrc } : undefined,
            routerLink,
            url: item.url,
            target: item.target,
            items: hasChildren ? items : undefined,
            expanded: hasChildren ? this.isActiveBranch(item, activeUrl, routerLink) : undefined,
            routerLinkActiveOptions: item.exact ? { exact: true } : { exact: false },
            command: close && !hasChildren ? () => close() : undefined
        };
    }

    private routerLinkFor(item: SidebarItem): string | undefined {
        if (this.share.isShareMode() && item.shareRouterLink) {
            return `/share/${this.share.token()}${item.shareRouterLink}`;
        }
        return item.routerLink;
    }

    private isActiveBranch(item: SidebarItem, activeUrl: string, routerLink?: string): boolean {
        return (!!routerLink && this.urlMatches(activeUrl, routerLink, item.exact)) || this.hasActiveDescendant(item, activeUrl);
    }

    private hasActiveDescendant(item: SidebarItem, activeUrl: string): boolean {
        return (
            item.items?.some((child) => {
                const childLink = this.routerLinkFor(child);
                if (childLink && this.urlMatches(activeUrl, childLink, child.exact)) {
                    return true;
                }
                return this.hasActiveDescendant(child, activeUrl);
            }) ?? false
        );
    }

    private urlMatches(activeUrl: string, routerLink: string, exact = false): boolean {
        const normalizedActiveUrl = activeUrl.split(/[?#]/, 1)[0] || '/';
        const normalizedRouterLink = routerLink.split(/[?#]/, 1)[0] || '/';
        if (exact) {
            return normalizedActiveUrl === normalizedRouterLink;
        }
        return normalizedActiveUrl === normalizedRouterLink || normalizedActiveUrl.startsWith(`${normalizedRouterLink}/`);
    }

    private sections(): SidebarSection[] {
        const shareMode = this.share.isShareMode();
        const notShare = () => !shareMode;
        const canViewSystem = () => this.access.hasInstance(INSTANCE_CAPABILITIES.viewSystem);
        const canManageUsers = () => this.access.hasInstance(INSTANCE_CAPABILITIES.manageUsers);
        const canManageTeamSettings = () => this.access.canActiveTeam(TEAM_CAPABILITIES.manageSettings);
        const canManageWebhooks = () => this.access.hasInstance(INSTANCE_CAPABILITIES.manageWebhooks) || this.access.canActiveSite(SITE_CAPABILITIES.manageWebhooks);
        const supportURL = this.supportUrl();

        return [
            {
                id: 'overview',
                visible: notShare,
                items: [{ labelKey: 'nav.overview', icon: 'pi pi-globe', routerLink: '/overview', exact: true }]
            },
            {
                id: 'analytics',
                labelKey: 'nav.analytics',
                items: [
                    { labelKey: 'nav.dashboard', icon: 'pi pi-chart-bar', routerLink: '/dashboard', shareRouterLink: '/dashboard' },
                    { labelKey: 'nav.googleSearchConsole', icon: 'pi pi-search', routerLink: '/search-console', visible: () => !shareMode && this.access.canActiveSite(SITE_CAPABILITIES.view) },
                    { labelKey: 'nav.opportunities', icon: 'pi pi-compass', routerLink: '/opportunities', shareRouterLink: '/opportunities' },
                    { labelKey: 'nav.goals', icon: 'pi pi-flag', routerLink: '/goals', shareRouterLink: '/goals' },
                    { labelKey: 'nav.funnels', icon: 'pi pi-filter', routerLink: '/funnels', shareRouterLink: '/funnels' },
                    { labelKey: 'nav.events', icon: 'pi pi-bolt', routerLink: '/events', shareRouterLink: '/events' },
                    { labelKey: 'nav.brokenLinks', icon: 'pi pi-link', routerLink: '/broken-links', visible: notShare },
                    { labelKey: 'nav.webVitals', icon: 'pi pi-gauge', routerLink: '/web-vitals', shareRouterLink: '/web-vitals' },
                    { labelKey: 'nav.aiAgents', icon: 'pi pi-sparkles', routerLink: '/ai-agents', shareRouterLink: '/ai-agents' },
                    { labelKey: 'nav.aiChatbots', icon: 'pi pi-comments', routerLink: '/ai-chatbots', shareRouterLink: '/ai-chatbots' },
                    { labelKey: 'nav.ecommerce', icon: 'pi pi-shopping-bag', routerLink: '/ecommerce', shareRouterLink: '/ecommerce' },
                    { labelKey: 'nav.utm', icon: 'pi pi-tags', routerLink: '/utm', shareRouterLink: '/utm', exact: true }
                ]
            },
            {
                id: 'integration',
                labelKey: 'nav.integration',
                collapsible: true,
                visible: notShare,
                items: [
                    { labelKey: 'assistants.title', icon: 'pi pi-sparkles', routerLink: '/integration/assistants' },
                    {
                        labelKey: 'integration.dataforseo.title',
                        icon: 'pi pi-database',
                        iconSrc: 'icons/brands/dataforseo.png',
                        routerLink: '/integration/dataforseo',
                        visible: () => this.access.canAdministerActiveTeam(TEAM_CAPABILITIES.manageIntegrations)
                    },
                    { labelKey: 'nav.importExport', icon: 'pi pi-sync', routerLink: '/import-export' },
                    {
                        labelKey: 'nav.apiClients',
                        icon: 'pi pi-key',
                        routerLink: '/integration/api-clients'
                    },
                    { labelKey: 'oauthClients.title', icon: 'pi pi-shield', routerLink: '/integration/oauth-clients', visible: () => this.access.canActiveTeam(TEAM_CAPABILITIES.manageApiClients) },
                    { labelKey: 'nav.webhooks', icon: 'pi pi-send', routerLink: '/integration/webhooks', visible: canManageWebhooks }
                ]
            },
            {
                id: 'account',
                labelKey: 'nav.account',
                collapsible: true,
                visible: notShare,
                items: [{ labelKey: 'nav.emailReports', icon: 'pi pi-envelope', routerLink: '/settings/reports' }]
            },
            {
                id: 'resources',
                labelKey: 'nav.resources',
                collapsible: true,
                visible: notShare,
                items: [
                    { labelKey: 'nav.docs', icon: 'pi pi-bookmark', url: SidebarMenuService.docsURL, target: '_blank' },
                    { labelKey: 'nav.support', icon: 'pi pi-headphones', url: supportURL, target: '_blank', visible: () => supportURL !== '' }
                ]
            },
            {
                id: 'administration',
                labelKey: 'nav.administration',
                collapsible: true,
                visible: notShare,
                items: [
                    { labelKey: 'nav.systemStatus', icon: 'pi pi-server', routerLink: '/admin/status', visible: canViewSystem },
                    { labelKey: 'nav.systemSettings', icon: 'pi pi-shield', routerLink: '/admin/system', visible: canManageUsers },
                    { labelKey: 'admin.tabs.globalFilters', icon: 'pi pi-filter', routerLink: '/admin/exclusions', visible: () => this.access.hasInstance(INSTANCE_CAPABILITIES.manageSiteExclusions) },
                    { labelKey: 'nav.team', icon: 'pi pi-users', routerLink: '/admin/team', visible: canManageTeamSettings }
                ]
            }
        ];
    }

    private supportUrl(): string {
        if (!this.bootstrap.cloudHosted()) {
            return '';
        }
        return this.bootstrap.cloudSupportUrl() || SidebarMenuService.supportFallbackURL;
    }
}
