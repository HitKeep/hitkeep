import { ComponentFixture, TestBed } from '@angular/core/testing';
import { HttpErrorResponse, provideHttpClient } from '@angular/common/http';
import { signal } from '@angular/core';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { ConfirmationService } from '@openng/optimus-ui/api';
import { of, Subject, throwError } from 'rxjs';
import { vi } from 'vitest';

import en from '../../../../../public/i18n/en.json';
import nl from '../../../../../public/i18n/nl.json';

import { SiteService } from '@features/sites/services/site.service';
import { PermissionService } from '@services/permission.service';
import { TeamService } from '@services/team.service';
import { GoogleSearchConsoleService, GoogleSearchConsoleStatus } from '@services/google-search-console.service';
import { GoogleSearchConsolePage } from './google-search-console';

describe('GoogleSearchConsolePage', () => {
    let fixture: ComponentFixture<GoogleSearchConsolePage>;
    let status: GoogleSearchConsoleStatus;

    const mapped = { site_id: 'site-1', team_id: 'team-1', mapped: true, can_manage: true, property_uri: 'sc-domain:example.com', mapping_revision: 'original', sync_status: { state: 'succeeded', manual: false } };
    const page = () => fixture.nativeElement as HTMLElement;
    const control = (name: string) => page().querySelector<HTMLButtonElement>(`[data-testid="gsc-${name}"]`)!;
    const refreshStatus = () => page().querySelector<HTMLButtonElement>('[data-testid="gsc-refresh-status"] button')!.click();
    async function openConnected() {
        status = { ...status, status: 'connected', configured: true, connected: true, credential_status: 'configured', needs_admin_action: false };
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        await fixture.whenStable();
    }

    const teamService = {
        activeTeamId: signal('team-1'),
        activeTeam: () => ({ role: 'member' })
    };
    const siteService = {
        activeSite: signal({
            id: 'site-1',
            domain: 'example.com',
            created_at: '2026-05-05T00:00:00Z'
        })
    };

    let integrationService: {
        getStatus: ReturnType<typeof vi.fn>;
        connect: ReturnType<typeof vi.fn>;
        disconnect: ReturnType<typeof vi.fn>;
        listProperties: ReturnType<typeof vi.fn>;
        getSiteMapping: ReturnType<typeof vi.fn>;
        mapSiteProperty: ReturnType<typeof vi.fn>;
        unmapSiteProperty: ReturnType<typeof vi.fn>;
        requestSync: ReturnType<typeof vi.fn>;
    };

    beforeEach(async () => {
        status = {
            status: 'credentials_missing',
            configured: false,
            connected: false,
            credential_status: 'missing',
            needs_admin_action: true,
            can_manage: true,
            managed_credentials_mode: 'self_hosted'
        };

        teamService.activeTeamId.set('team-1');
        siteService.activeSite.set({
            id: 'site-1',
            domain: 'example.com',
            created_at: '2026-05-05T00:00:00Z'
        });
        integrationService = {
            getStatus: vi.fn(() => of(status)),
            connect: vi.fn(() => of({ auth_url: 'https://accounts.example.test/oauth' })),
            disconnect: vi.fn(() => of({ status: 'ok' })),
            listProperties: vi.fn(() =>
                of({
                    properties: [{ uri: 'sc-domain:example.com', permission_level: 'siteOwner' }]
                })
            ),
            getSiteMapping: vi.fn(() =>
                of({
                    site_id: 'site-1',
                    team_id: 'team-1',
                    mapped: false,
                    can_manage: true
                })
            ),
            mapSiteProperty: vi.fn(() =>
                of({
                    site_id: 'site-1',
                    team_id: 'team-1',
                    mapped: true,
                    property_uri: 'sc-domain:example.com',
                    property_permission_level: 'siteOwner',
                    can_manage: true
                })
            ),
            unmapSiteProperty: vi.fn(() =>
                of({
                    site_id: 'site-1',
                    team_id: 'team-1',
                    mapped: false,
                    can_manage: true
                })
            ),
            requestSync: vi.fn(() =>
                of({
                    site_id: 'site-1',
                    team_id: 'team-1',
                    mapped: true,
                    property_uri: 'sc-domain:example.com',
                    property_permission_level: 'siteOwner',
                    can_manage: true,
                    sync_status: {
                        state: 'pending',
                        last_attempt_at: '2026-05-05T10:00:00Z',
                        manual: true
                    }
                })
            )
        };

        await TestBed.configureTestingModule({
            imports: [
                GoogleSearchConsolePage,
                TranslocoTestingModule.forRoot({
                    langs: { en, nl },
                    preloadLangs: true,
                    translocoConfig: { availableLangs: ['en', 'nl'], defaultLang: 'en', reRenderOnLangChange: true }
                })
            ],
            providers: [
                provideHttpClient(),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        'en-US': 'en-US',
                        nl: 'nl-NL',
                        'nl-NL': 'nl-NL'
                    }
                }),
                { provide: TeamService, useValue: teamService },
                { provide: SiteService, useValue: siteService },
                { provide: GoogleSearchConsoleService, useValue: integrationService }
            ]
        }).compileComponents();
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'owner', permissions: { 'site-1': 'admin', 'site-2': 'admin' } });
    });

    it('allows a site admin to map a known property without team status, property listing or OAuth', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'member', permissions: { 'site-1': 'admin' } });
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        await fixture.whenStable();
        expect(integrationService.getStatus).not.toHaveBeenCalled();
        expect(integrationService.listProperties).not.toHaveBeenCalled();
        expect(fixture.nativeElement.querySelector('#gsc-status-title')).toBeNull();
        expect(control('refresh-properties')).toBeNull();
        const field = fixture.nativeElement.querySelector('#gsc-property-uri') as HTMLInputElement;
        const submit = fixture.nativeElement.querySelector('[data-testid="gsc-map-property"]') as HTMLButtonElement;
        field.value = 'sc-domain:unrelated.test';
        field.dispatchEvent(new Event('input'));
        await fixture.whenStable();
        expect(submit.disabled).toBe(true);
        field.value = 'sc-domain:example.com';
        field.dispatchEvent(new Event('input'));
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-domain-warning"]')).toBeTruthy();
        submit.click();
        await fixture.whenStable();
        expect(integrationService.mapSiteProperty).toHaveBeenCalledWith('site-1', 'sc-domain:example.com');
        fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]').click();
        await fixture.whenStable();
        expect(integrationService.requestSync).toHaveBeenCalledWith('site-1');
        expect(integrationService.getStatus).not.toHaveBeenCalled();
        expect(control('refresh-properties')).toBeNull();
        expect(integrationService.listProperties).not.toHaveBeenCalled();
        expect(integrationService.connect).not.toHaveBeenCalled();
    });

    it('cancels a pending team read and removes controls if management access is revoked', async () => {
        const response = new Subject<GoogleSearchConsoleStatus>();
        integrationService.getStatus.mockReturnValue(response);
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        await fixture.whenStable();
        expect(response.observed).toBe(true);
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'member', permissions: { 'site-1': 'viewer' } });
        await fixture.whenStable();
        expect(response.observed).toBe(false);
        expect(fixture.nativeElement.querySelector('button, input, p-select')).toBeNull();
        expect(integrationService.getStatus).toHaveBeenCalledTimes(1);
        expect(integrationService.listProperties).not.toHaveBeenCalled();
    });

    it('renders missing credential status', () => {
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Credentials missing');
        expect(fixture.nativeElement.textContent).toContain('OAuth credentials required.');
        expect(fixture.nativeElement.textContent).not.toContain('Mode');
        expect(fixture.nativeElement.textContent).not.toContain('Self-hosted');
    });

    it('explains the server configuration needed to reconnect after losing access', async () => {
        status = { ...status, status: 'connected', connected: true };
        integrationService.getSiteMapping.mockReturnValue(of({ ...mapped, sync_status: { state: 'needs_attention', last_error_category: 'authorization_revoked', manual: false } }));
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        await fixture.whenStable();

        expect(page().textContent).toContain('The server needs OAuth configuration to reconnect to Google.');
        expect(page().textContent).not.toContain('OAuth credentials required.');
        expect(page().textContent).toContain('Reconnect to refresh access once OAuth is configured on the server.');
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-reconnect"]').disabled).toBe(true);
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-disconnect"]').disabled).toBe(false);
        control('reconnect').click();
        expect(integrationService.connect).not.toHaveBeenCalled();
        expect(integrationService.listProperties).not.toHaveBeenCalled();
        TestBed.inject(TranslocoService).setActiveLang('nl');
        await fixture.whenStable();
        expect(page().textContent).toContain(nl.integration.googleSearchConsole.states.reconnectCredentials);
        expect(page().textContent).toContain(nl.integration.googleSearchConsole.states.reconnectAfterSetup);
        expect(control('refresh-properties').textContent?.trim()).toBe('Property’s vernieuwen');
        expect(integrationService.getStatus).toHaveBeenCalledTimes(1);
    });

    it('keeps the direct reconnect hint for expired access when OAuth is configured', async () => {
        integrationService.getSiteMapping.mockReturnValue(of({ ...mapped, sync_status: { state: 'needs_attention', last_error_category: 'token_refresh_failed', manual: false } }));
        await openConnected();
        expect(page().textContent).toContain('Reconnect to refresh access.');
        expect(page().textContent).not.toContain(en.integration.googleSearchConsole.states.reconnectCredentials);
        expect(control('reconnect').disabled).toBe(false);
        expect(integrationService.connect).not.toHaveBeenCalled();
    });

    it('renders connected account status', () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Connected');
        expect((fixture.nativeElement.textContent.match(/Connected/g) ?? []).length).toBe(1);
        expect(fixture.nativeElement.textContent).toContain('owner@example.com');
        expect(fixture.nativeElement.textContent).not.toContain('Mode');
        expect(fixture.nativeElement.textContent).not.toContain('Self-hosted');
        const docsLink = fixture.nativeElement.querySelector('[data-testid="gsc-docs-link"]') as HTMLAnchorElement;
        expect(docsLink?.href).toBe('https://hitkeep.com/guides/integrations/google-search-console/');
        expect(docsLink.closest('[settings-card-header]')).toBeTruthy();
        expect(docsLink.closest('[settings-card-footer]')).toBeFalsy();
    });

    it('reloads status when the active team changes', () => {
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();

        teamService.activeTeamId.set('team-2');
        fixture.detectChanges();

        expect(integrationService.getStatus.mock.calls).toEqual([['team-1'], ['team-2']]);
    });

    it('shows a mapping loading state without readonly or empty-property copy while mapping is unresolved', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        const mappingResponse = new Subject<{
            site_id: string;
            team_id: string;
            mapped: boolean;
            can_manage: boolean;
        }>();
        integrationService.getSiteMapping = vi.fn(() => mappingResponse.asObservable());

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Loading mapping.');
        expect(fixture.nativeElement.textContent).not.toContain('No properties returned.');
        expect(fixture.nativeElement.textContent).not.toContain('Read-only for your role.');
        expect(integrationService.listProperties).not.toHaveBeenCalled();
    });

    it('maps a listed property for the active site when connected', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const select = fixture.nativeElement.querySelector('[data-testid="gsc-property-select"]') as HTMLElement;
        expect(fixture.nativeElement.textContent).toContain('example.com');
        expect(select.textContent).toContain('sc-domain:example.com');

        const button = fixture.nativeElement.querySelector('[data-testid="gsc-map-property"]') as HTMLButtonElement;
        button.click();
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(integrationService.mapSiteProperty).toHaveBeenCalledWith('site-1', 'sc-domain:example.com');
        expect(fixture.nativeElement.textContent).toContain('Mapped to sc-domain:example.com.');
    });

    it('distinguishes site mapping from team disconnection after switching to Dutch', async () => {
        status = { ...status, status: 'connected', configured: true, connected: true, credential_status: 'configured', needs_admin_action: false };
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        await fixture.whenStable();
        const page = fixture.nativeElement as HTMLElement;
        const map = page.querySelector<HTMLButtonElement>('[data-testid="gsc-map-property"]')!;
        expect(map.textContent?.trim()).toBe('Map property');

        TestBed.inject(TranslocoService).setActiveLang('nl');
        await fixture.whenStable();
        expect(map.textContent?.trim()).toBe('Property koppelen');
        expect(page.textContent).toContain('Geen property gekoppeld.');
        map.click();
        await fixture.whenStable();
        expect(page.textContent).toContain('Gekoppeld aan sc-domain:example.com.');
        expect(page.querySelector('[data-testid="gsc-remove-mapping"]')?.textContent?.trim()).toBe('Koppeling verwijderen');
        expect(page.querySelector('[data-testid="gsc-disconnect"]')?.textContent?.trim()).toBe('Verbinding verbreken');

        const sync = page.querySelector<HTMLButtonElement>('[data-testid="gsc-sync-now"]')!;
        expect(sync.textContent?.trim()).toBe('Nu synchroniseren');
        sync.click();
        await fixture.whenStable();
        expect(sync.textContent?.trim()).toBe('In de wachtrij');
        expect(page.textContent).toContain('De handmatige synchronisatie staat in de wachtrij.');
    });

    it('shows Dutch site administrators the running sync and the last imported range', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'member', permissions: { 'site-1': 'admin' } });
        TestBed.inject(TranslocoService).setActiveLang('nl');
        integrationService.getSiteMapping.mockReturnValue(
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                can_manage: true,
                sync_status: { state: 'running', manual: false, imported_start_date: '2026-04-01', imported_end_date: '2026-04-30' }
            })
        );
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        await fixture.whenStable();
        const sync = fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]') as HTMLButtonElement;
        expect(sync.disabled).toBe(true);
        expect(sync.textContent?.trim()).toBe('Bezig met synchroniseren');
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-feedback"]')?.textContent).toContain('De synchronisatie is bezig.');
        const date = new Intl.DateTimeFormat('nl', { dateStyle: 'medium', timeZone: 'UTC' });
        expect(fixture.nativeElement.textContent).toContain(`Gegevens van ${date.format(Date.UTC(2026, 3, 1))} tot en met ${date.format(Date.UTC(2026, 3, 30))} geïmporteerd.`);
    });

    it('only offers Search Console properties that match the active site', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.listProperties = vi.fn(() =>
            of({
                properties: [
                    { uri: 'https://www.example.com/', permission_level: 'siteOwner' },
                    { uri: 'sc-domain:other.example', permission_level: 'siteOwner' },
                    { uri: 'sc-domain:example.com', permission_level: 'siteOwner' },
                    { uri: 'https://vest-hv.de/', permission_level: 'siteOwner' }
                ]
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const options = (fixture.componentInstance as unknown as { propertyOptions: () => { label: string; value: string }[] }).propertyOptions();
        expect(options).toEqual([
            { label: 'sc-domain:example.com', value: 'sc-domain:example.com' },
            { label: 'https://www.example.com/', value: 'https://www.example.com/' }
        ]);

        const button = fixture.nativeElement.querySelector('[data-testid="gsc-map-property"]') as HTMLButtonElement;
        button.click();
        fixture.detectChanges();
        await fixture.whenStable();

        expect(integrationService.mapSiteProperty).toHaveBeenCalledWith('site-1', 'sc-domain:example.com');
    });

    it('shows a no-matching-properties state when Google only returns unrelated properties', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.listProperties = vi.fn(() =>
            of({
                properties: [{ uri: 'sc-domain:other.example', permission_level: 'siteOwner' }]
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('No matching Search Console properties for this site.');
        expect(fixture.nativeElement.textContent).not.toContain('No properties returned.');
        const button = fixture.nativeElement.querySelector('[data-testid="gsc-map-property"]') as HTMLButtonElement;
        expect(button.disabled).toBe(true);
        button.click();
        expect(integrationService.mapSiteProperty).not.toHaveBeenCalled();
    });

    it('invalidates a delivered choice immediately, even when the new status has identical account metadata', async () => {
        const nextStatus = new Subject<GoogleSearchConsoleStatus>();
        const nextList = new Subject();
        await openConnected();
        expect(control('map-property').disabled).toBe(false);
        integrationService.getStatus.mockReturnValueOnce(nextStatus);
        integrationService.listProperties.mockReturnValueOnce(nextList);
        refreshStatus();
        // The old button may still be in the DOM before the next render.
        control('map-property').click();
        expect(integrationService.mapSiteProperty).not.toHaveBeenCalled();
        expect(fixture.componentInstance['propertyOptions']()).toEqual([]);
        expect(fixture.componentInstance['selectedPropertyURI']()).toBe('');
        await fixture.whenStable();
        expect(page().querySelector('p-select')).toBeNull();
        nextStatus.next({ ...status });
        nextStatus.complete();
        await fixture.whenStable();
        expect(control('map-property').disabled).toBe(true);
        expect(page().textContent).not.toContain('sc-domain:example.com');
        nextList.next({ properties: [{ uri: 'https://example.com/new/', permission_level: 'siteFullUser' }] });
        nextList.complete();
        await fixture.whenStable();
        expect(fixture.componentInstance['selectedPropertyURI']()).toBe('https://example.com/new/');
        expect(integrationService.mapSiteProperty).not.toHaveBeenCalled();
        expect(integrationService.listProperties).toHaveBeenCalledTimes(2);
    });

    it.each(['success', 'error'])('ignores a late list %s between a status refresh and subscription cleanup', async (outcome) => {
        const stale = new Subject();
        const fresh = new Subject();
        integrationService.listProperties.mockReturnValueOnce(stale).mockReturnValueOnce(fresh);
        await openConnected();
        expect(stale.observed).toBe(true);
        status = { ...status, connected_account_label: 'New account', last_connected_at: '2026-05-05T12:00:00Z' };
        refreshStatus();
        if (outcome === 'success') {
            stale.next({ properties: [{ uri: 'https://example.com/old/', permission_level: 'siteOwner' }] });
        } else {
            stale.error(new HttpErrorResponse({ status: 403 }));
        }
        await fixture.whenStable();
        expect(stale.observed).toBe(false);
        expect(fresh.observed).toBe(true);
        expect(page().textContent).toContain('New account');
        expect(page().textContent).not.toContain(en.searchConsole.states.denied);
        expect(page().textContent).not.toContain('https://example.com/old/');
        expect(control('map-property').disabled).toBe(true);
        fresh.next({ properties: [] });
        fresh.complete();
        await fixture.whenStable();
        expect(page().textContent).toContain('No properties returned.');
        expect(integrationService.mapSiteProperty).not.toHaveBeenCalled();
    });

    it.each([true, false])('waits for an explicit retry after a competing property refresh (mapped %s)', async (isMapped) => {
        if (isMapped) integrationService.getSiteMapping.mockReturnValue(of(mapped));
        integrationService.listProperties.mockReturnValueOnce(
            throwError(
                () =>
                    new HttpErrorResponse({
                        status: 412,
                        error: { code: 'properties_changed', message: 'private provider text' }
                    })
            )
        );
        await openConnected();
        if (isMapped) {
            control('refresh-properties').click();
            await fixture.whenStable();
        }
        expect(integrationService.listProperties).toHaveBeenCalledTimes(1);
        expect(page().textContent).toContain(en.integration.googleSearchConsole.errors.propertiesChanged);
        expect(page().textContent).not.toContain('private provider text');
        expect(page().textContent).not.toContain('No properties returned.');
        expect(control('refresh-properties').disabled).toBe(false);
        if (!isMapped) expect(control('map-property').disabled).toBe(true);

        control('refresh-properties').click();
        await fixture.whenStable();
        expect(integrationService.listProperties).toHaveBeenCalledTimes(2);
        expect(page().textContent).not.toContain(en.integration.googleSearchConsole.errors.propertiesChanged);
        if (isMapped) {
            expect(page().textContent).toContain('Property list refreshed.');
            expect(page().querySelector('p-select')).toBeNull();
        } else {
            expect(control('map-property').disabled).toBe(false);
        }
        expect(integrationService.mapSiteProperty).not.toHaveBeenCalled();
        expect(integrationService.unmapSiteProperty).not.toHaveBeenCalled();
        expect(integrationService.connect).not.toHaveBeenCalled();
    });

    it('discards rejected choices and requires a new map action for the refreshed list', async () => {
        integrationService.mapSiteProperty.mockReturnValueOnce(throwError(() => new HttpErrorResponse({ status: 400, error: 'private provider text' })));
        await openConnected();
        control('map-property').click();
        await fixture.whenStable();
        expect(control('map-property').disabled).toBe(true);
        expect(fixture.componentInstance['propertyOptions']()).toEqual([]);
        expect(fixture.componentInstance['selectedPropertyURI']()).toBe('');
        expect(page().textContent).toContain(en.integration.googleSearchConsole.errors.propertiesChanged);
        expect(page().textContent).not.toContain('private provider text');
        expect(integrationService.listProperties).toHaveBeenCalledTimes(1);

        const replacement = 'https://example.com/new/';
        integrationService.listProperties.mockReturnValueOnce(of({ properties: [{ uri: replacement, permission_level: 'siteFullUser' }] }));
        control('refresh-properties').click();
        await fixture.whenStable();
        expect(fixture.componentInstance['propertyOptions']()).toEqual([{ label: replacement, value: replacement }]);
        expect(integrationService.mapSiteProperty.mock.calls).toEqual([['site-1', 'sc-domain:example.com']]);
        integrationService.mapSiteProperty.mockReturnValueOnce(of({ ...mapped, property_uri: replacement }));
        control('map-property').click();
        await fixture.whenStable();
        expect(integrationService.mapSiteProperty).toHaveBeenLastCalledWith('site-1', replacement);
        expect(integrationService.listProperties).toHaveBeenCalledTimes(2);
    });

    it.each([401, 403, 412])('drops the manager picker when a list response reports loss of access (%i)', async (code) => {
        const failure = new HttpErrorResponse({ status: code, error: { code: code === 412 ? 'not_connected' : 'forbidden' } });
        integrationService.listProperties.mockReturnValueOnce(throwError(() => failure));
        await openConnected();
        expect(page().querySelector('p-select, #gsc-property-uri')).toBeNull();
        expect(control('map-property')).toBeNull();
        expect(control('refresh-properties')).toBeNull();
        expect(control('disconnect')).toBeNull();
        expect(integrationService.listProperties).toHaveBeenCalledTimes(1);
        expect(integrationService.connect).not.toHaveBeenCalled();
    });

    it.each(['disconnect', 'remove-mapping'])('rejects a stale %s confirmation after rechecking an identical account', async (action) => {
        integrationService.getSiteMapping.mockReturnValue(of(mapped));
        await openConnected();
        const confirm = vi.spyOn(fixture.debugElement.injector.get(ConfirmationService), 'confirm');
        control(action).click();
        expect(confirm).toHaveBeenCalledOnce();
        refreshStatus();
        await fixture.whenStable();
        expect(integrationService.getStatus).toHaveBeenCalledTimes(2);
        confirm.mock.calls[0][0].accept?.();
        expect(integrationService.disconnect).not.toHaveBeenCalled();
        expect(integrationService.unmapSiteProperty).not.toHaveBeenCalled();
        expect(integrationService.listProperties).not.toHaveBeenCalled();
    });

    it('cancels a mapped refresh on a team permission downgrade without enumerating as a site admin', async () => {
        const response = new Subject();
        integrationService.getSiteMapping.mockReturnValue(of(mapped));
        integrationService.listProperties.mockReturnValueOnce(response);
        await openConnected();
        control('refresh-properties').click();
        await fixture.whenStable();
        expect(response.observed).toBe(true);
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'member', permissions: { 'site-1': 'admin' } });
        await fixture.whenStable();
        expect(response.observed).toBe(false);
        response.next({ properties: [] });
        expect(control('refresh-properties')).toBeNull();
        expect(control('remove-mapping')).toBeTruthy();
        expect(page().textContent).not.toContain('Property list refreshed.');
        expect(integrationService.getStatus).toHaveBeenCalledTimes(1);
        expect(integrationService.getSiteMapping).toHaveBeenCalledTimes(2);
        expect(integrationService.listProperties).toHaveBeenCalledTimes(1);
    });

    it('does not apply a stale mapping response after the active site changes', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        const mappingResponse = new Subject<{
            site_id: string;
            team_id: string;
            mapped: boolean;
            property_uri: string;
            property_permission_level: string;
            can_manage: boolean;
        }>();
        integrationService.mapSiteProperty = vi.fn(() => mappingResponse.asObservable());

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const button = fixture.nativeElement.querySelector('[data-testid="gsc-map-property"]') as HTMLButtonElement;
        button.click();
        fixture.detectChanges();

        siteService.activeSite.set({
            id: 'site-2',
            domain: 'other.example.com',
            created_at: '2026-05-05T00:00:00Z'
        });
        fixture.detectChanges();
        await fixture.whenStable();

        mappingResponse.next({
            site_id: 'site-1',
            team_id: 'team-1',
            mapped: true,
            property_uri: 'sc-domain:example.com',
            property_permission_level: 'siteOwner',
            can_manage: true
        });
        mappingResponse.complete();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('other.example.com');
        expect(fixture.nativeElement.textContent).not.toContain('Mapped to sc-domain:example.com.');
    });

    it('clears mapped controls while loading a newly selected site', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        const siteTwoMapping = new Subject<{
            site_id: string;
            team_id: string;
            mapped: boolean;
            can_manage: boolean;
        }>();
        integrationService.getSiteMapping = vi
            .fn()
            .mockReturnValueOnce(
                of({
                    site_id: 'site-1',
                    team_id: 'team-1',
                    mapped: true,
                    property_uri: 'sc-domain:example.com',
                    property_permission_level: 'siteOwner',
                    can_manage: true
                })
            )
            .mockReturnValueOnce(siteTwoMapping.asObservable());

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('[data-testid="gsc-remove-mapping"]')).not.toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]')).not.toBeNull();

        siteService.activeSite.set({
            id: 'site-2',
            domain: 'other.example.com',
            created_at: '2026-05-05T00:00:00Z'
        });
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Loading');
        expect(fixture.nativeElement.textContent).not.toContain('Mapped to sc-domain:example.com.');
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-remove-mapping"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]')).toBeNull();

        siteTwoMapping.next({
            site_id: 'site-2',
            team_id: 'team-1',
            mapped: false,
            can_manage: true
        });
        siteTwoMapping.complete();
    });

    it('renders sync status metadata and quota guidance for a mapped site', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: true,
                sync_status: {
                    state: 'failed',
                    imported_start_date: '2026-04-01',
                    imported_end_date: '2026-04-30',
                    last_success_at: '2026-05-04T12:00:00Z',
                    last_attempt_at: '2026-05-05T10:00:00Z',
                    last_error_category: 'quota_limited',
                    last_error_message: '{"error":{"code":429,"message":"Quota exceeded for quota metric queries per day"}}',
                    next_retry_at: '2026-05-05T11:00:00Z',
                    manual: false
                }
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Sync status');
        expect(fixture.nativeElement.textContent).toContain('Failed');
        expect(fixture.nativeElement.textContent).toContain('Quota limited');
        expect(fixture.nativeElement.textContent).not.toContain('Quota exceeded for quota metric queries per day');
        expect(fixture.nativeElement.textContent).not.toContain('2026-04-01');
        expect(fixture.nativeElement.textContent).not.toContain('2026-04-30');
        expect(fixture.nativeElement.textContent).toContain('Next retry');
        expect(fixture.nativeElement.textContent).not.toContain('2026-05-04T12:00:00Z');
        expect(fixture.nativeElement.textContent).not.toContain('2026-05-05T11:00:00Z');
    });

    it('shows an existing mapping as an association until the admin disassociates it', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: true
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Mapped to sc-domain:example.com.');
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-property-select"]')).toBeNull();
        expect(integrationService.listProperties).not.toHaveBeenCalled();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-change-mapping"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-remove-mapping"]')).not.toBeNull();
    });

    it('refreshes a mapped property only on request and reads its new permission from the site mapping', async () => {
        const response = new Subject();
        integrationService.getSiteMapping
            .mockReturnValueOnce(of(mapped))
            .mockReturnValueOnce(of(mapped))
            .mockReturnValue(of({ ...mapped, property_permission_level: 'siteFullUser' }));
        integrationService.listProperties.mockReturnValue(response);
        await openConnected();
        refreshStatus();
        await fixture.whenStable();
        expect(integrationService.listProperties).not.toHaveBeenCalled();
        expect(integrationService.getSiteMapping).toHaveBeenCalledTimes(2);
        expect(page().textContent).not.toContain('siteFullUser');
        control('refresh-properties').click();
        await fixture.whenStable();
        expect(control('refresh-properties').disabled).toBe(true);
        expect(control('remove-mapping').disabled).toBe(true);
        expect(page().querySelector('.sr-only[role="status"]')?.textContent).toContain('Refreshing properties');
        control('refresh-properties').click();
        expect(integrationService.listProperties.mock.calls).toEqual([['team-1']]);
        expect(integrationService.getSiteMapping).toHaveBeenCalledTimes(2);

        response.next({
            properties: [
                { uri: mapped.property_uri, permission_level: 'siteFullUser' },
                { uri: 'https://unrelated.example/', permission_level: 'siteOwner' }
            ]
        });
        response.complete();
        await fixture.whenStable();
        expect(integrationService.getSiteMapping).toHaveBeenCalledTimes(3);
        expect(integrationService.getSiteMapping).toHaveBeenLastCalledWith('site-1');
        expect(page().textContent).toContain('Property list refreshed.');
        expect(page().textContent).toContain('siteFullUser');
        expect(page().textContent).not.toContain('unrelated.example');
        expect(page().textContent).not.toContain('siteOwner');
        expect(page().querySelector('p-select, #gsc-property-uri')).toBeNull();
        expect(integrationService.listProperties).toHaveBeenCalledTimes(1);
        expect(integrationService.mapSiteProperty).not.toHaveBeenCalled();
        expect(integrationService.unmapSiteProperty).not.toHaveBeenCalled();
        expect(integrationService.requestSync).not.toHaveBeenCalled();
        expect(integrationService.connect).not.toHaveBeenCalled();
    });

    it('lets a team manager refresh an empty list without site write access or losing the mapping', async () => {
        TestBed.inject(PermissionService).applyPermissions({ instance_role: 'user', active_team_role: 'admin', permissions: { 'site-1': 'viewer' } });
        const readonlyMapping = { ...mapped, can_manage: false };
        integrationService.getSiteMapping.mockReturnValueOnce(of({ ...readonlyMapping, property_permission_level: 'siteOwner' })).mockReturnValue(of(readonlyMapping));
        integrationService.listProperties.mockReturnValue(of({ properties: [] }));
        await openConnected();
        expect(page().textContent).toContain('siteOwner');
        expect(integrationService.listProperties).not.toHaveBeenCalled();
        control('refresh-properties').click();
        await fixture.whenStable();
        expect(integrationService.listProperties.mock.calls).toEqual([['team-1']]);
        expect(integrationService.getSiteMapping).toHaveBeenCalledTimes(2);
        expect(page().textContent).not.toContain('siteOwner');
        expect(page().textContent).toContain('Mapped to sc-domain:example.com.');
        expect(page().textContent).toContain('Property list refreshed.');
        expect(page().querySelector('p-select, #gsc-property-uri')).toBeNull();
        for (const action of ['remove-mapping', 'map-property', 'sync-now']) expect(control(action)).toBeNull();
    });

    it('does not replace mapped metadata or expose provider text when a refresh fails', async () => {
        integrationService.getSiteMapping.mockReturnValue(of({ ...mapped, property_permission_level: 'siteOwner' }));
        integrationService.listProperties.mockReturnValue(throwError(() => new HttpErrorResponse({ status: 502, error: { message: 'private provider text' } })));
        await openConnected();
        control('refresh-properties').click();
        await fixture.whenStable();
        expect(control('refresh-properties').disabled).toBe(false);
        expect(page().textContent).toContain('Properties unavailable.');
        expect(page().textContent).toContain('siteOwner');
        expect(page().textContent).not.toContain('private provider text');
        expect(page().textContent).not.toContain('Property list refreshed.');
        expect(integrationService.getSiteMapping).toHaveBeenCalledTimes(1);
        expect(integrationService.listProperties).toHaveBeenCalledTimes(1);
    });

    it('renders credentials-missing sync guidance without exposing a raw translation key', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: true,
                sync_status: {
                    state: 'needs_attention',
                    last_error_category: 'credentials_missing',
                    manual: false
                }
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Needs attention');
        expect(fixture.nativeElement.textContent).toContain('Credentials missing');
        expect(fixture.nativeElement.textContent).not.toContain('integration.googleSearchConsole.sync.credentials_missing');
    });

    it('requests a manual sync only after a property is mapped', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-mapping-required"]')?.textContent).toContain('Map a Search Console property before syncing.');

        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-2',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: true
            })
        );
        teamService.activeTeamId.set('team-2');
        integrationService.requestSync.mockReturnValue(of({ site_id: 'site-1', team_id: 'team-2', mapped: true, property_uri: 'sc-domain:example.com', can_manage: true, sync_status: { state: 'pending', manual: true } }));
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const syncButton = fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]') as HTMLButtonElement;
        syncButton.click();
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(integrationService.requestSync).toHaveBeenCalledWith('site-1');
        expect(fixture.nativeElement.textContent).toContain('Manual sync queued.');
        expect(fixture.nativeElement.textContent).toContain('Sync requested.');
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-feedback"]')?.textContent).toContain('Sync queued.');
        expect(syncButton.disabled).toBe(true);
        expect(syncButton.textContent?.trim()).toBe(en.integration.googleSearchConsole.actions.syncQueued);
    });

    it.each([200, 412])('rechecks the property when a manual sync returns HTTP %i after a remap', async (responseStatus) => {
        status = { ...status, status: 'connected', configured: true, connected: true, credential_status: 'configured' };
        const original = { site_id: 'site-1', team_id: 'team-1', mapped: true, can_manage: true, property_uri: 'sc-domain:example.com' };
        const replacement = { ...original, property_uri: 'https://example.com/' };
        integrationService.getSiteMapping.mockReturnValueOnce(of(original)).mockReturnValue(
            of({
                ...replacement,
                sync_status: { state: 'needs_attention', last_error_category: 'invalid_report_request', manual: false }
            })
        );
        const response = new Subject();
        integrationService.requestSync.mockReturnValue(response);
        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        await fixture.whenStable();
        fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]').click();
        if (responseStatus === 412) {
            response.error(new HttpErrorResponse({ status: 412, error: { code: 'not_mapped' } }));
        } else {
            response.next({ ...replacement, sync_status: { state: 'succeeded', manual: true } });
            response.complete();
        }
        await fixture.whenStable();
        expect(integrationService.getSiteMapping).toHaveBeenCalledTimes(2);
        expect(fixture.nativeElement.textContent).toContain('Mapped to https://example.com/.');
        expect(fixture.nativeElement.textContent).toContain('Contact your HitKeep administrator.');
        expect(fixture.nativeElement.textContent).not.toContain('Reconnect to refresh access.');
        expect(fixture.nativeElement.textContent).not.toContain('Map a Search Console property before syncing.');
        expect(fixture.nativeElement.textContent).not.toContain('Sync requested.');
    });

    it('shows manual sync request failures inside the sync panel', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: true
            })
        );
        integrationService.requestSync = vi.fn(() => throwError(() => new Error('sync failed')));

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const syncButton = fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]') as HTMLButtonElement;
        syncButton.click();
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-error"]')?.textContent).toContain('Sync request failed.');
    });

    it('confirms before disconnecting a connected account', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        const confirmation = fixture.debugElement.injector.get(ConfirmationService);
        const confirmSpy = vi.spyOn(confirmation, 'confirm');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const button = fixture.nativeElement.querySelector('[data-testid="gsc-disconnect"]') as HTMLButtonElement;
        button.click();
        fixture.detectChanges();

        expect(confirmSpy).toHaveBeenCalled();
        expect(integrationService.disconnect).not.toHaveBeenCalled();

        status = { ...status, connected: false, status: 'disconnected' };
        confirmSpy.mock.calls[0][0].accept?.();
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(integrationService.disconnect).toHaveBeenCalledWith('team-1');
        expect(fixture.nativeElement.textContent).toContain('Disconnected.');
    });

    it('ignores confirmation of a mapping removal after switching sites', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: true
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        const confirmation = fixture.debugElement.injector.get(ConfirmationService);
        const confirmSpy = vi.spyOn(confirmation, 'confirm');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const button = fixture.nativeElement.querySelector('[data-testid="gsc-remove-mapping"]') as HTMLButtonElement;
        button.click();
        fixture.detectChanges();

        expect(confirmSpy).toHaveBeenCalled();
        expect(integrationService.unmapSiteProperty).not.toHaveBeenCalled();

        siteService.activeSite.set({
            id: 'site-2',
            domain: 'other.example.com',
            created_at: '2026-05-05T00:00:00Z'
        });
        fixture.detectChanges();

        confirmSpy.mock.calls[0][0].accept?.();
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(integrationService.unmapSiteProperty).not.toHaveBeenCalled();
    });

    it('loads the property picker after disassociation and does not keep a stale selected property on refresh failure', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: true
            })
        );
        integrationService.listProperties = vi.fn(() =>
            throwError(
                () =>
                    new HttpErrorResponse({
                        status: 502,
                        error: { status: 'error', code: 'api_disabled', message: 'Could not list Google Search Console properties' }
                    })
            )
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        const confirmation = fixture.debugElement.injector.get(ConfirmationService);
        const confirmSpy = vi.spyOn(confirmation, 'confirm');
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const button = fixture.nativeElement.querySelector('[data-testid="gsc-remove-mapping"]') as HTMLButtonElement;
        button.click();
        fixture.detectChanges();
        confirmSpy.mock.calls[0][0].accept?.();
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        const mapButton = fixture.nativeElement.querySelector('[data-testid="gsc-map-property"]') as HTMLButtonElement;
        expect(integrationService.listProperties).toHaveBeenCalledWith('team-1');
        expect(mapButton.disabled).toBe(true);
        expect(integrationService.mapSiteProperty).not.toHaveBeenCalled();
    });

    it('renders readonly unmapped state without pretending the property list was loaded', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'viewer@example.com',
            needs_admin_action: false,
            can_manage: false,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: false,
                can_manage: false
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(integrationService.listProperties).not.toHaveBeenCalled();
        expect(fixture.nativeElement.textContent).toContain('No property mapped.');
        expect(fixture.nativeElement.textContent).not.toContain('No properties returned.');
    });

    it('shows API-disabled guidance when Google rejects property listing for project setup', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'owner@example.com',
            needs_admin_action: false,
            can_manage: true,
            managed_credentials_mode: 'managed'
        };
        integrationService.listProperties = vi.fn(() =>
            throwError(
                () =>
                    new HttpErrorResponse({
                        status: 502,
                        error: { status: 'error', code: 'api_disabled', message: 'Could not list Google Search Console properties' }
                    })
            )
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(fixture.nativeElement.textContent).toContain('Enable the Search Console API, then refresh.');
        expect(fixture.nativeElement.textContent).not.toContain('No properties returned.');
    });

    it('renders a readonly mapped state without mutation controls or admin-only properties', async () => {
        status = {
            status: 'connected',
            configured: true,
            connected: true,
            credential_status: 'configured',
            connected_account_label: 'viewer@example.com',
            needs_admin_action: false,
            can_manage: false,
            managed_credentials_mode: 'managed'
        };
        integrationService.getSiteMapping = vi.fn(() =>
            of({
                site_id: 'site-1',
                team_id: 'team-1',
                mapped: true,
                property_uri: 'sc-domain:example.com',
                property_permission_level: 'siteOwner',
                can_manage: false
            })
        );

        fixture = TestBed.createComponent(GoogleSearchConsolePage);
        fixture.detectChanges();
        await fixture.whenStable();
        fixture.detectChanges();

        expect(integrationService.listProperties).not.toHaveBeenCalled();
        expect(fixture.nativeElement.textContent).toContain('Mapped to sc-domain:example.com.');
        expect(fixture.nativeElement.textContent).toContain('Read-only for your role.');
        expect(control('refresh-properties')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-map-property"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-remove-mapping"]')).toBeNull();
        expect(fixture.nativeElement.querySelector('[data-testid="gsc-sync-now"]')).toBeNull();
    });
});
