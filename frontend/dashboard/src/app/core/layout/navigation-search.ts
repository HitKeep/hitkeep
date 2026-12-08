import { afterRenderEffect, ChangeDetectionStrategy, Component, computed, effect, ElementRef, inject, input, signal, untracked, viewChild } from '@angular/core';
import { Location } from '@angular/common';
import { Router } from '@angular/router';
import { TranslocoPipe, TranslocoService } from '@jsverse/transloco';
import { AutoComplete, AutoCompleteModule } from '@openng/optimus-ui/autocomplete';
import { DialogModule } from '@openng/optimus-ui/dialog';
import { MenuItem } from '@openng/optimus-ui/api';
import { SidebarMenuService } from './sidebar-menu.service';

import { MainLayoutContextService } from './main-layout-context.service';
import { ReportRangePreferencesService } from '@services/report-range-preferences.service';
import { translateRangeLabel } from '@components/range-toolbar/range-labels';
import { PreferencesService } from '@services/preferences.service';
import { AskAIControlService } from '@features/ask-ai/ask-ai-control.service';
import { injectActiveLang } from '@core/i18n/active-lang';
import type { TeamSites } from '@models/analytics.types';

interface Result extends MenuItem {
    run?: () => void;
    terms?: string[];
}
interface Group {
    team?: boolean;
    label: string;
    items: Result[];
}

@Component({
    selector: 'app-navigation-search',
    imports: [TranslocoPipe, AutoCompleteModule, DialogModule],
    templateUrl: './navigation-search.html',
    changeDetection: ChangeDetectionStrategy.OnPush,
    host: { '(document:keydown)': 'handleKeyboard($event)' }
})
export class NavigationSearch {
    readonly disabled = input(false);
    private readonly menu = inject(SidebarMenuService);
    private readonly router = inject(Router);
    protected readonly location = inject(Location);
    private readonly trigger = viewChild<ElementRef<HTMLButtonElement>>('trigger');
    protected readonly visible = signal(false);
    private readonly context = inject(MainLayoutContextService);
    private readonly ranges = inject(ReportRangePreferencesService);
    private readonly prefs = inject(PreferencesService);
    private readonly askAI = inject(AskAIControlService);
    private readonly transloco = inject(TranslocoService);
    private readonly language = injectActiveLang();
    private opener: HTMLElement | null = null;
    private handoff = false;
    protected readonly modifier = /mac/i.test((navigator as Navigator & { userAgentData?: { platform: string } }).userAgentData?.platform || navigator.platform) ? '⌘' : 'Ctrl';
    protected readonly query = signal('', { equal: () => false });
    private readonly autocomplete = viewChild(AutoComplete);
    private readonly directory = signal<TeamSites[]>([]);
    protected readonly directoryFailed = signal(false);

    constructor() {
        afterRenderEffect(() => {
            const search = this.autocomplete();
            if (!search || !this.results().length) return;
            // A directory response can add the first match after the autocomplete finished its search.
            untracked(() => {
                const focused = search.visibleOptions()[search.focusedOptionIndex()];
                if (search.overlayVisible && (!focused || search.isOptionGroup(focused))) search.changeFocusedOptionIndex(null, search.findFirstOptionIndex());
            });
        });
        effect((onCleanup) => {
            const teams = this.context.teamService;
            this.directory.set([]);
            this.directoryFailed.set(false);
            if (!this.visible() || this.disabled() || this.context.shareService.isShareMode() || teams.teams().length < 2) return;
            const request = this.context.siteService.fetchSitesByTeam().subscribe({
                next: (groups) => this.directory.set(groups),
                error: () => this.directoryFailed.set(true)
            });
            onCleanup(() => request.unsubscribe());
        });
    }

    private readonly groups = computed<Group[]>(() => {
        if (!this.visible() || this.disabled()) return [];
        this.language();
        const t = (key: string) => this.transloco.translate(key);
        const ctx = this.context;
        const share = ctx.shareService.isShareMode();
        const pages: Result[] = this.menu.searchableItems().filter((item) => !share || item.routerLink?.startsWith('/share/' + ctx.shareService.token() + '/'));
        if (!share) {
            pages.push({ label: t('userMenu.userSettings'), icon: 'pi pi-user', routerLink: '/settings' });
            if (ctx.canOpenSiteSettings()) pages.push({ label: t('sites.settings.title'), icon: 'pi pi-cog', run: () => ctx.openSiteSettings() });
        }
        const groups: Group[] = [];
        if (!share) {
            const team = ctx.teamService.activeTeam();
            if (team) {
                const teams = [{ id: team.id, name: team.name, sites: ctx.siteService.sites() }, ...this.directory().filter((group) => group.id !== team.id && ctx.teamService.teams().some((t) => t.id === group.id))];
                for (const { id, name, sites } of teams.filter((group) => group.sites.length)) {
                    groups.push({ team: true, label: name, items: sites.map((site) => ({ label: site.domain, terms: [name], icon: 'pi pi-globe', run: () => ctx.openSiteInTeam(id, site) })) });
                }
            }
        }
        groups.push({ label: t('nav.palettePages'), items: pages });
        const toolbar = this.ranges.toolbar();
        if (toolbar)
            groups.push({
                label: t('nav.paletteDates'),
                items: toolbar
                    .timeRanges()
                    .filter((option) => option.value !== 'custom')
                    .map((option) => ({
                        label: option.label ?? translateRangeLabel(this.transloco, option.value),
                        terms: [option.value],
                        icon: 'pi pi-calendar',
                        run: () => toolbar.selectRange({ value: option })
                    }))
            });
        const actions: Result[] = [{ label: t(this.prefs.isDarkMode() ? 'common.switchToLightModeAria' : 'common.switchToDarkModeAria'), icon: 'pi pi-palette', run: () => this.prefs.toggleTheme() }];
        if (ctx.showAskAI() && ctx.siteService.activeSite())
            actions.push({
                label: t('askAi.title'),
                icon: 'pi pi-sparkles',
                run: () => {
                    this.handoff = true;
                }
            });
        groups.push({ label: t('nav.paletteActions'), items: actions });
        return groups;
    });

    protected readonly results = computed(() => {
        const query = this.query().trim().toLocaleLowerCase();
        const rank = (raw: string) => {
            const term = raw.toLocaleLowerCase();
            return term === query ? 0 : term.startsWith(query) ? 1 : term.includes(query) ? 2 : 3;
        };
        return this.groups()
            .filter((group, index) => query || !group.team || index < 2)
            .flatMap((group) => {
                const matches = group.items
                    .map((item) => ({ item, rank: Math.min(...[item.label ?? '', ...(item.terms ?? [])].map(rank)) }))
                    .filter((row) => row.rank < 3)
                    .sort((a, b) => a.rank - b.rank);
                if (!matches.length) return [];
                return [{ label: group.label, rank: matches[0].rank, items: (query ? matches : matches.slice(0, 3)).map((row) => row.item) }];
            })
            .sort((a, b) => a.rank - b.rank);
    });

    open(): void {
        if (this.disabled() || this.visible() || document.querySelector('[role="dialog"][aria-modal="true"]')) return;
        this.opener = document.activeElement instanceof HTMLElement && document.activeElement !== document.body ? document.activeElement : (this.trigger()?.nativeElement ?? null);
        this.visible.set(true);
    }

    close(): void {
        this.visible.set(false);
        this.query.set('');
    }

    protected restoreEmptySearch(search: AutoComplete): void {
        // AutoComplete closes its list after the last character is deleted.
        const input = search.inputEL?.nativeElement;
        if (this.visible() && input === document.activeElement && input?.value === '') search.show();
    }

    protected restoreFocus(): void {
        if (this.handoff && this.context.showAskAI() && this.context.siteService.activeSite() && !this.disabled()) this.askAI.requestOpen();
        else (this.opener?.isConnected ? this.opener : this.trigger()?.nativeElement)?.focus();
        this.handoff = false;
    }

    private available(item: Result): boolean {
        return !this.disabled() && this.groups().some((group) => group.items.includes(item));
    }

    protected linkClick(event: MouseEvent, item: Result): void {
        event.stopPropagation();
        if (!this.available(item)) {
            event.preventDefault();
            return;
        }
        if (item.routerLink && !(event.metaKey || event.ctrlKey || event.shiftKey || event.altKey) && (!item.target || item.target === '_self')) {
            event.preventDefault();
            this.activate(item);
        } else this.close();
    }

    activate(item: Result, event?: Event): void {
        if (event instanceof KeyboardEvent && event.key === 'Tab') return;
        if (!this.available(item)) return;
        this.close();
        if (item.run) item.run();
        else if (item.routerLink) void this.router.navigateByUrl(item.routerLink);
        else if (item.url) window.open(item.url, item.target ?? '_self', 'noopener,noreferrer');
    }

    protected handleKeyboard(event: KeyboardEvent): void {
        if (event.defaultPrevented || event.isComposing || event.repeat || event.altKey || event.shiftKey || !(event.ctrlKey || event.metaKey) || event.key.toLowerCase() !== 'k' || this.disabled()) return;
        if (this.visible()) {
            event.preventDefault();
            return;
        }
        if ([...event.composedPath(), document.activeElement].some((target) => target instanceof HTMLElement && (target.isContentEditable || target.closest('input, textarea, select, [role="textbox"], [role="combobox"]')))) return;
        if (document.querySelector('[role="dialog"][aria-modal="true"]')) return;
        event.preventDefault();
        this.open();
    }
}
