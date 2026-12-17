import { ComponentFixture, TestBed } from '@angular/core/testing';
import { signal } from '@angular/core';
import { provideRouter, Router } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { MenuItem } from '@openng/optimus-ui/api';
import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { AskAIControlService } from '@features/ask-ai/ask-ai-control.service';
import { SiteService } from '@features/sites/services/site.service';
import { ShareService } from '@services/share.service';
import { MainLayoutContextService } from './main-layout-context.service';
import { vi } from 'vitest';
import { userEvent } from 'vitest/browser';
import { NavigationSearch } from './navigation-search';
import { SidebarMenuService } from './sidebar-menu.service';

describe('NavigationSearch', () => {
    let fixture: ComponentFixture<NavigationSearch>;
    const items = signal<MenuItem[]>([]);
    beforeEach(async () => {
        items.set([
            { label: 'UTM', routerLink: '/utm' },
            { label: 'API Clients', routerLink: '/integration/api-clients' }
        ]);
        await TestBed.configureTestingModule({
            imports: [
                NavigationSearch,
                TranslocoTestingModule.forRoot({
                    langs: { en: { nav: { search: 'Search navigation', searchPlaceholder: 'Find a page', noSearchResults: 'No pages found' }, askAi: { title: 'Ask AI' } } },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
                    preloadLangs: true
                })
            ],
            providers: [provideRouter([]), provideHttpClient(), provideHttpClientTesting(), MainLayoutContextService, { provide: SidebarMenuService, useValue: { searchableItems: items } }]
        }).compileComponents();
        fixture = TestBed.createComponent(NavigationSearch);
        await fixture.whenStable();
    });

    afterEach(async () => {
        fixture.componentInstance.close();
        await fixture.whenStable();
        await expect.poll(() => document.querySelector('.p-dialog-mask')).toBeNull();
        vi.restoreAllMocks();
    });

    it.each([
        ['macOS', 'Linux', '⌘'],
        ['Windows', 'MacIntel', 'Ctrl'],
        ['', 'MacIntel', '⌘'],
        ['', 'Linux x86_64', 'Ctrl']
    ])('renders the %s / %s shortcut as two keycaps', async (platform, fallback, modifier) => {
        vi.stubGlobal('navigator', { userAgentData: { platform }, platform: fallback });
        try {
            const search = TestBed.createComponent(NavigationSearch);
            search.detectChanges();
            const keys = search.nativeElement.querySelectorAll('kbd') as NodeListOf<HTMLElement>;
            expect(Array.from(keys, (key) => key.textContent.trim())).toEqual([modifier, 'K']);
        } finally {
            vi.unstubAllGlobals();
        }
    });

    it('leaves shortcuts to editors and ignores handled, repeated and composition events', async () => {
        const input = document.createElement('input');
        document.body.append(input);
        input.focus();
        const handled = new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, cancelable: true });
        handled.preventDefault();
        document.dispatchEvent(handled);
        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, isComposing: true }));
        await fixture.whenStable();
        expect(document.querySelector('#navigation-search-input')).toBeNull();
        const editing = new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, cancelable: true });
        input.dispatchEvent(editing);
        document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, cancelable: true }));
        expect(editing.defaultPrevented).toBe(false);
        await fixture.whenStable();
        expect(document.querySelector('#navigation-search-input')).toBeNull();
        input.blur();
        for (let i = 0; i < 2; i++) document.dispatchEvent(new KeyboardEvent('keydown', { key: 'k', ctrlKey: true, cancelable: true }));
        await fixture.whenStable();
        const search = document.querySelector<HTMLInputElement>('#navigation-search-input')!;
        search.focus();
        const inPalette = new KeyboardEvent('keydown', { key: 'k', metaKey: true, bubbles: true, cancelable: true });
        search.dispatchEvent(inPalette);
        expect(inPalette.defaultPrevented).toBe(true);
        expect(document.querySelectorAll('#navigation-search-input')).toHaveLength(1);
        input.remove();
    });

    it('filters current translated links and opens a keyboard-selected result', async () => {
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
        await userEvent.click(fixture.nativeElement.querySelector('button'));
        await fixture.whenStable();
        await userEvent.fill(document.querySelector('#navigation-search-input')!, 'utm');
        await expect.poll(() => document.querySelector('[role="option"] a')?.textContent).toContain('UTM');
        await userEvent.keyboard('{Enter}');
        await fixture.whenStable();
        expect(navigate).toHaveBeenCalledWith('/utm');
        expect(document.querySelector('#navigation-search-input')).toBeNull();
    });

    it('restores the initial commands when the search is cleared', async () => {
        fixture.componentInstance.open();
        await fixture.whenStable();
        const search = document.querySelector<HTMLInputElement>('#navigation-search-input')!;
        await userEvent.fill(search, 'missing');
        await expect.poll(() => document.body.textContent).toContain('No pages found');
        await userEvent.fill(search, '');
        await expect.poll(() => search.getAttribute('aria-expanded')).toBe('true');
        await expect.poll(() => document.getElementById(search.getAttribute('aria-activedescendant') ?? '')?.textContent).toContain('UTM');
    });

    it('focuses a late result so Enter executes it after an initially empty search', async () => {
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
        fixture.componentInstance.open();
        await fixture.whenStable();
        const input = document.querySelector('#navigation-search-input')!;
        await userEvent.fill(input, 'late');
        await expect.poll(() => document.body.textContent).toContain('No pages found');
        items.set([{ label: 'Late result', routerLink: '/late' }]);
        await expect.poll(() => document.getElementById(input.getAttribute('aria-activedescendant') ?? '')?.textContent).toContain('Late result');
        await userEvent.keyboard('{Enter}');
        expect(navigate).toHaveBeenCalledExactlyOnceWith('/late');
    });

    it('ranks exact, prefix and substring page matches in order', async () => {
        items.set(['My UTM', 'UTM Builder', 'UTM'].map((label, i) => ({ label, routerLink: '/page/' + i })));
        fixture.componentInstance.open();
        await fixture.whenStable();
        await userEvent.fill(document.querySelector('#navigation-search-input')!, 'utm');
        await expect.poll(() => [...document.querySelectorAll('[role="option"] a')].map((a) => a.textContent?.trim())).toEqual(['UTM', 'UTM Builder', 'My UTM']);
    });

    it('hands focus to Ask AI after closing and hides private actions on a share', async () => {
        const context = fixture.debugElement.injector.get(MainLayoutContextService);
        vi.spyOn(context, 'showAskAI').mockReturnValue(true);
        TestBed.inject(SiteService).activeSite.set({ id: 'site', domain: 'example.test', user_id: 'user', created_at: '' });
        const open = vi.spyOn(TestBed.inject(AskAIControlService), 'requestOpen');
        fixture.componentInstance.open();
        await fixture.whenStable();
        await userEvent.fill(document.querySelector('#navigation-search-input')!, 'Ask AI');
        await expect.poll(() => document.querySelector('[role="option"][aria-label="Ask AI"]')).toBeTruthy();
        await userEvent.keyboard('{Enter}');
        await expect.poll(() => open.mock.calls.length).toBe(1);
        expect(document.querySelector('#navigation-search-input')).toBeNull();
        await expect.poll(() => document.querySelector('.p-dialog-mask')).toBeNull();
        open.mockRestore();
        TestBed.inject(ShareService).setToken('token');
        vi.restoreAllMocks();
        fixture.componentInstance.open();
        await fixture.whenStable();
        await userEvent.fill(document.querySelector('#navigation-search-input')!, 'Ask AI');
        await expect.poll(() => document.body.textContent).toContain('No pages found');
    });

    it('uses updated scope and translated labels without a duplicate navigation model', async () => {
        const navigate = vi.spyOn(TestBed.inject(Router), 'navigateByUrl').mockResolvedValue(true);
        fixture.componentInstance.open();
        items.set([{ label: 'Kampagnen', routerLink: '/share/token/utm' }]);
        await fixture.whenStable();
        await userEvent.fill(document.querySelector('#navigation-search-input')!, 'kamp');
        await expect.poll(() => document.querySelector('[role="option"] a')?.getAttribute('href')).toBe('/share/token/utm');
        await userEvent.keyboard('{Enter}');
        await fixture.whenStable();
        expect(navigate).toHaveBeenCalledWith('/share/token/utm');
    });

    it('shows an empty state and restores trigger focus on close', async () => {
        const trigger = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
        await userEvent.click(trigger);
        await fixture.whenStable();
        await userEvent.fill(document.querySelector('#navigation-search-input')!, 'missing-page');
        await expect.poll(() => document.body.textContent).toContain('No pages found');
        fixture.componentInstance.close();
        await fixture.whenStable();
        await expect.poll(() => document.activeElement).toBe(trigger);
    });
});
