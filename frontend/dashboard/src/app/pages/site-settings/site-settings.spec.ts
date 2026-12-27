import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { of, Subject } from 'rxjs';
import { vi } from 'vitest';

import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { SiteService } from '@features/sites/services/site.service';
import { AccessService } from '@services/access.service';
import { SiteGeneralSettingsPage } from './site-general-settings-page';
import { SiteRetentionSettingsPage } from './site-retention-settings-page';
import { SiteSettingsPage } from './site-settings';

@Component({ template: '<p>settings child</p>' })
class SettingsTestChild {}

describe('SiteSettingsPage', () => {
    const firstSite = {
        id: 'site-1',
        user_id: 'user-1',
        domain: 'example.com',
        data_retention_days: 30,
        created_at: '2026-01-01T00:00:00Z'
    };
    const secondSite = { ...firstSite, id: 'site-2', domain: 'next.example.com', data_retention_days: 365 };
    const site = signal(firstSite);
    const renameSiteDomain = vi.fn().mockReturnValue(of(undefined));
    const updateSiteRetention = vi.fn().mockReturnValue(of(undefined));
    const access = {
        canSite: vi.fn((siteID: string, capability: string) => {
            void siteID;
            void capability;
            return true;
        }),
        hasInstance: vi.fn((capability: string) => {
            void capability;
            return false;
        })
    };

    beforeEach(async () => {
        site.set(firstSite);
        renameSiteDomain.mockClear();
        updateSiteRetention.mockClear();
        access.canSite.mockReset();
        access.canSite.mockReturnValue(true);
        access.hasInstance.mockReset();
        access.hasInstance.mockReturnValue(false);

        await TestBed.configureTestingModule({
            imports: [
                SiteGeneralSettingsPage,
                SiteRetentionSettingsPage,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: { saveFailed: 'Could not save' },
                            sites: {
                                settings: {
                                    title: 'Site settings',
                                    tabs: {
                                        general: 'General',
                                        tracking: 'Tracking',
                                        filtering: 'Filtering',
                                        retention: 'Retention',
                                        access: 'Access',
                                        share: 'Share',
                                        dangerZone: 'Danger zone'
                                    }
                                }
                            }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
                    preloadLangs: true
                })
            ],
            providers: [
                provideRouter([
                    {
                        path: 'sites/:siteId/settings',
                        component: SiteSettingsPage,
                        children: [
                            { path: 'general', component: SettingsTestChild },
                            { path: 'access', component: SettingsTestChild }
                        ]
                    }
                ]),
                { provide: SiteService, useValue: { activeSite: site, renameSiteDomain, updateSiteRetention } },
                { provide: AccessService, useValue: access }
            ]
        }).compileComponents();
    });

    it('reflects a directly activated settings section in the tab bar', async () => {
        const harness = await RouterTestingHarness.create('/sites/site-1/settings/access');
        const selected = harness.routeNativeElement!.ownerDocument.querySelector('[role="tab"][aria-selected="true"]');

        expect(selected?.textContent).toContain('Access');
        expect(harness.routeNativeElement?.querySelector('section[aria-label="Site settings"]')).toBeTruthy();
        await harness.navigateByUrl('/sites/site-1/settings/general');
        expect(harness.routeNativeElement?.querySelector('[role="tab"][aria-selected="true"]')?.textContent).toContain('General');
        expect(harness.routeNativeElement?.textContent).toContain('settings child');
    });

    it('discards a pending domain rename when switching sites on General', () => {
        const fixture = TestBed.createComponent(SiteGeneralSettingsPage);
        fixture.detectChanges();
        const input = fixture.nativeElement.querySelector('#siteDomain') as HTMLInputElement;
        const save = fixture.nativeElement.querySelector('button.site-settings-action-btn') as HTMLButtonElement;
        input.value = 'draft.example.com';
        input.dispatchEvent(new Event('input'));
        fixture.detectChanges();
        expect(save.disabled).toBe(false);

        site.set(secondSite);
        fixture.detectChanges();
        expect(input.value).toBe(secondSite.domain);
        save.click();
        expect(renameSiteDomain).not.toHaveBeenCalled();
        expect(save.disabled).toBe(true);
    });

    it('discards pending retention edits and saves only changes made on the new site', () => {
        const fixture = TestBed.createComponent(SiteRetentionSettingsPage);
        fixture.detectChanges();
        const input = fixture.nativeElement.querySelector('#retentionDays') as HTMLInputElement;
        const save = fixture.nativeElement.querySelector('button.site-settings-action-btn') as HTMLButtonElement;
        input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown' }));
        fixture.detectChanges();
        expect(input.value).toBe('29');
        expect(save.disabled).toBe(false);

        site.set(secondSite);
        fixture.detectChanges();
        expect(input.value).toBe('365');
        save.click();
        expect(updateSiteRetention).not.toHaveBeenCalled();
        expect(save.disabled).toBe(true);

        input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown' }));
        fixture.detectChanges();
        save.click();
        expect(updateSiteRetention).toHaveBeenCalledExactlyOnceWith(secondSite.id, 364);
    });

    it('keeps a failed rename on the site it was submitted for', () => {
        const pending = new Subject<void>();
        renameSiteDomain.mockReturnValueOnce(pending);
        const fixture = TestBed.createComponent(SiteGeneralSettingsPage);
        fixture.detectChanges();
        const input = fixture.nativeElement.querySelector('#siteDomain') as HTMLInputElement;
        input.value = 'draft.example.com';
        input.dispatchEvent(new Event('input'));
        fixture.detectChanges();
        fixture.nativeElement.querySelector('button.site-settings-action-btn').click();
        expect(renameSiteDomain).toHaveBeenCalledExactlyOnceWith(firstSite.id, input.value);

        site.set(secondSite);
        fixture.detectChanges();
        pending.error({ status: 409 });
        fixture.detectChanges();
        expect(input.value).toBe(secondSite.domain);
        expect(fixture.nativeElement.querySelector('.text-red-500')).toBeNull();
    });

    it('keeps the current retention baseline when a previous site finishes saving', () => {
        const pending = new Subject<void>();
        updateSiteRetention.mockReturnValueOnce(pending);
        const fixture = TestBed.createComponent(SiteRetentionSettingsPage);
        fixture.detectChanges();
        const input = fixture.nativeElement.querySelector('#retentionDays') as HTMLInputElement;
        const save = fixture.nativeElement.querySelector('button.site-settings-action-btn') as HTMLButtonElement;
        input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown' }));
        fixture.detectChanges();
        save.click();
        expect(updateSiteRetention).toHaveBeenCalledExactlyOnceWith(firstSite.id, 29);

        site.set(secondSite);
        fixture.detectChanges();
        pending.next();
        pending.complete();
        fixture.detectChanges();
        expect(input.value).toBe('365');
        expect(save.disabled).toBe(true);
    });

    it('keeps a failed retention draft available for retry and clears its error on site change', () => {
        const pending = new Subject<void>();
        updateSiteRetention.mockReturnValueOnce(pending);
        const fixture = TestBed.createComponent(SiteRetentionSettingsPage);
        fixture.detectChanges();
        const input = fixture.nativeElement.querySelector('#retentionDays') as HTMLInputElement;
        const save = fixture.nativeElement.querySelector('button.site-settings-action-btn') as HTMLButtonElement;
        input.dispatchEvent(new KeyboardEvent('keydown', { key: 'ArrowDown' }));
        fixture.detectChanges();
        save.click();
        pending.error(new Error('Unavailable'));
        fixture.detectChanges();
        expect(input.value).toBe('29');
        expect(save.disabled).toBe(false);
        expect(fixture.nativeElement.querySelector('[role="alert"]')?.textContent).toContain('Could not save');

        site.set(secondSite);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('[role="alert"]')).toBeNull();
        expect(save.disabled).toBe(true);
    });

    it('hides privileged settings tabs without their site capability', async () => {
        access.canSite.mockImplementation((_siteID: string, capability: string) => capability === SITE_CAPABILITIES.view);

        const harness = await RouterTestingHarness.create('/sites/site-1/settings/general');
        const text = harness.routeNativeElement?.textContent ?? '';

        expect(text).toContain('General');
        expect(text).toContain('Tracking');
        expect(text).not.toContain('Retention');
        expect(text).not.toContain('Access');
        expect(text).not.toContain('Danger zone');
    });
});
