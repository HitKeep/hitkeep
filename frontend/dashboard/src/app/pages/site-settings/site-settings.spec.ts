import { Component, signal } from '@angular/core';
import { TestBed } from '@angular/core/testing';
import { provideRouter, Router } from '@angular/router';
import { RouterTestingHarness } from '@angular/router/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { of, Subject } from 'rxjs';
import { vi } from 'vitest';

import { SITE_CAPABILITIES } from '@core/access/capabilities';
import { SiteRetentionSettings } from '@features/sites/components/site-retention-settings';
import { SiteService } from '@features/sites/services/site.service';
import { AccessService } from '@services/access.service';
import { UserProfileService } from '@services/user-profile.service';
import { SiteGeneralSettingsPage } from './site-general-settings-page';
import { SiteRetentionSettingsPage } from './site-retention-settings-page';
import { SiteSettingsPage } from './site-settings';
import { siteSettingsSectionGuard } from './site-settings.guard';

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
    const site = signal<typeof firstSite | null>(firstSite);
    const profile = signal<{ id: string } | null>(null);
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
        profile.set({ id: firstSite.user_id });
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
                                    notices: { siteUnavailable: 'Site unavailable', sectionUnavailable: 'Section unavailable' },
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
                            { path: 'access', component: SettingsTestChild },
                            { path: 'retention', component: SiteRetentionSettingsPage, canActivate: [siteSettingsSectionGuard], data: { siteSettingsSection: 'retention' } }
                        ]
                    }
                ]),
                { provide: SiteService, useValue: { activeSite: site, renameSiteDomain, updateSiteRetention } },
                { provide: UserProfileService, useValue: { profile } },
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
        fixture.detectChanges();
        expect(input.readOnly).toBe(true);

        site.set(secondSite);
        fixture.detectChanges();
        pending.error({ status: 409 });
        fixture.detectChanges();
        expect(input.value).toBe(secondSite.domain);
        expect(input.readOnly).toBe(false);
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

    it('requires the owning user as well as manage-data for the retention tab and direct URL', async () => {
        profile.set({ id: 'other-user' });
        const url = '/sites/site-1/settings/retention';
        const harness = await RouterTestingHarness.create(url);
        expect(TestBed.inject(Router).url).toBe('/sites/site-1/settings/general');
        expect(harness.routeNativeElement?.textContent).not.toContain('Retention');
        expect(harness.routeNativeElement?.textContent).toContain('Access');

        profile.set({ id: firstSite.user_id });
        await harness.navigateByUrl(url);
        expect(harness.routeNativeElement?.querySelector('#retentionDays')).toBeTruthy();
        expect(harness.routeNativeElement?.textContent).toContain('Retention');
    });

    it('drops the draft when access changes and rejects submission even before the next render', () => {
        const allowed = signal(true);
        access.canSite.mockImplementation((_id, capability) => capability === SITE_CAPABILITIES.manageData && allowed());
        const fixture = TestBed.createComponent(SiteRetentionSettings);
        fixture.componentRef.setInput('site', firstSite);
        fixture.detectChanges();
        const editor = fixture.componentInstance;
        const control = editor['retentionForm'].retentionDays().control();
        control.setValue(90);
        expect(editor['canSave']()).toBe(true);
        allowed.set(false);
        editor['savePolicy']();
        expect(updateSiteRetention).not.toHaveBeenCalled();
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('#retentionDays')).toBeNull();

        allowed.set(true);
        fixture.detectChanges();
        expect(control.value).toBe(firstSite.data_retention_days);
        expect(editor['canSave']()).toBe(false);
        profile.set(null);
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('#retentionDays')).toBeNull();
        profile.set({ id: firstSite.user_id });
        fixture.componentRef.setInput('site', null);
        fixture.detectChanges();
        expect(fixture.nativeElement.textContent).toContain('Site unavailable');
        expect(editor['canSave']()).toBe(false);
    });

    it.each([0, 5000])('keeps a stored %i-day policy unchanged on focus, Tab and blur', (days) => {
        site.set({ ...firstSite, data_retention_days: days });
        const fixture = TestBed.createComponent(SiteRetentionSettingsPage);
        fixture.detectChanges();
        const input = fixture.nativeElement.querySelector('#retentionDays') as HTMLInputElement;
        const save = fixture.nativeElement.querySelector('button.site-settings-action-btn') as HTMLButtonElement;
        const initial = input.value;
        expect(initial.replace(/\D/g, '')).toBe(String(days));
        input.focus();
        input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Tab' }));
        input.dispatchEvent(new Event('blur'));
        fixture.detectChanges();
        expect(input.value).toBe(initial);
        expect(save.disabled).toBe(true);
        save.click();
        expect(updateSiteRetention).not.toHaveBeenCalled();
    });

    it('leaves blank and pasted out-of-range drafts unsaved after blur and allows a correction', () => {
        const fixture = TestBed.createComponent(SiteRetentionSettingsPage);
        fixture.detectChanges();
        const input = fixture.nativeElement.querySelector('#retentionDays') as HTMLInputElement;
        const save = fixture.nativeElement.querySelector('button.site-settings-action-btn') as HTMLButtonElement;
        const paste = (value: string) => {
            input.select();
            const event = new Event('paste', { bubbles: true, cancelable: true });
            Object.defineProperty(event, 'clipboardData', { value: { getData: () => value } });
            input.dispatchEvent(event);
            input.dispatchEvent(new Event('blur'));
            fixture.detectChanges();
        };
        paste('90');
        expect(save.disabled).toBe(false);
        input.select();
        input.dispatchEvent(new KeyboardEvent('keydown', { key: 'Backspace' }));
        input.dispatchEvent(new Event('blur'));
        fixture.detectChanges();
        expect(input.value).toBe('');
        expect(save.disabled).toBe(true);
        for (const value of ['0', '3651']) {
            paste(value);
            expect(input.value.replace(/\D/g, '')).toBe(value);
            expect(save.disabled).toBe(true);
            save.click();
        }
        expect(updateSiteRetention).not.toHaveBeenCalled();
        paste('3650');
        expect(save.disabled).toBe(false);
        save.click();
        expect(updateSiteRetention).toHaveBeenCalledExactlyOnceWith(firstSite.id, 3650);
    });

    it('rejects malformed or out-of-range retention drafts without sending a request', () => {
        const fixture = TestBed.createComponent(SiteRetentionSettings);
        fixture.componentRef.setInput('site', firstSite);
        fixture.detectChanges();
        const editor = fixture.componentInstance;
        for (const days of [-1, 0, 1.5, 3651]) {
            editor['retentionForm'].retentionDays().control().setValue(days);
            expect(editor['canSave']()).toBe(false);
            editor['savePolicy']();
        }
        expect(updateSiteRetention).not.toHaveBeenCalled();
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
