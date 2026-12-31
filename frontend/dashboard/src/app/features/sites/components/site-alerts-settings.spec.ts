import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideRouter } from '@angular/router';
import { TranslocoTestingModule } from '@jsverse/transloco';
import { SiteService } from '@features/sites/services/site.service';
import { SiteAlertsSettings } from './site-alerts-settings';

describe('SiteAlertsSettings', () => {
    const site = signal({ id: 'A' });
    const url = '/api/sites/A/traffic-alerts';
    const rule = { enabled: true, spike_enabled: true, drop_enabled: true, outage_enabled: true, notify_email: true, notify_webhook: true };
    const data = { allowed: true, rule };
    let http: HttpTestingController;
    let fixture: ComponentFixture<SiteAlertsSettings>;

    function toggle(field: string): HTMLInputElement {
        return fixture.nativeElement.querySelector('#alert-' + field + '-switch');
    }

    beforeEach(async () => {
        site.set({ id: 'A' });
        await TestBed.configureTestingModule({
            imports: [
                SiteAlertsSettings,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: { loading: 'Loading', actions: { retry: 'Retry' } },
                            applicationError: { client: { title: 'Request failed.' } },
                            sites: { settings: { tabs: { alerts: 'Alerts' } } },
                            cloud: { dpa: { upgrade: 'Upgrade' } },
                            dashboard: {
                                onboarding: { intents: { failed: 'Could not save.' } },
                                alerts: { enabled: 'Enable alerts', spike_enabled: 'Spikes', drop_enabled: 'Drops', outage_enabled: 'Outages', notify_email: 'Email', notify_webhook: 'Webhook' }
                            }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
                    preloadLangs: true
                })
            ],
            providers: [provideHttpClient(), provideHttpClientTesting(), provideRouter([]), { provide: SiteService, useValue: { activeSite: site } }]
        }).compileComponents();
        http = TestBed.inject(HttpTestingController);
        fixture = TestBed.createComponent(SiteAlertsSettings);
        fixture.detectChanges();
        http.expectOne({ method: 'GET', url }).flush(data);
        await fixture.whenStable();
    });

    afterEach(() => http.verify());

    it('changes only the selected detector and renders a newer email opt-out', async () => {
        toggle('drop_enabled').click();
        const write = http.expectOne({ method: 'PATCH', url });
        expect(write.request.body).toEqual({ drop_enabled: false });
        write.flush({ allowed: true, rule: { ...rule, notify_email: false, drop_enabled: false } });
        await fixture.whenStable();
        expect(toggle('notify_email').checked).toBe(false);
        expect(toggle('drop_enabled').checked).toBe(false);
    });

    it('shows the saved email switch after disabling it fails', async () => {
        toggle('notify_email').click();
        fixture.detectChanges();
        const write = http.expectOne({ method: 'PATCH', url });
        expect(write.request.body).toEqual({ notify_email: false });
        write.flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();
        const reload = http.expectOne({ method: 'GET', url });
        expect(toggle('notify_email').disabled).toBe(true);
        toggle('notify_email').click();
        http.expectNone({ method: 'PATCH', url });
        reload.flush(data);
        await fixture.whenStable();
        expect(toggle('notify_email').disabled).toBe(false);
        expect(toggle('notify_email').checked).toBe(true);
        expect(fixture.nativeElement.querySelector('p-message')).not.toBeNull();
    });

    it('clears the save warning when a read confirms the switch after a lost response', async () => {
        toggle('notify_email').click();
        http.expectOne({ method: 'PATCH', url }).flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();
        http.expectOne({ method: 'GET', url }).flush({ ...data, rule: { ...rule, notify_email: false, drop_enabled: false } });
        await fixture.whenStable();
        expect(toggle('notify_email').checked).toBe(false);
        expect(toggle('drop_enabled').checked).toBe(false);
        expect(fixture.nativeElement.querySelector('p-message')).toBeNull();
    });

    it('retries a failed site read without reporting or repeating a save', async () => {
        site.set({ id: 'B' });
        fixture.detectChanges();
        const next = '/api/sites/B/traffic-alerts';
        http.expectOne({ method: 'GET', url: next }).flush(null, { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        const page: HTMLElement = fixture.nativeElement;
        expect(page.textContent?.includes('Could not save.')).toBe(false);
        expect(page.querySelector('p-message')?.textContent?.trim()).toBe('Request failed.');
        const retry = page.querySelector('button')!;
        expect(retry.textContent?.trim()).toBe('Retry');
        retry.click();
        fixture.detectChanges();
        expect(page.querySelector('button')).toBeNull();
        http.expectOne({ method: 'GET', url: next }).flush({ ...data, rule: { ...rule, notify_email: false } });
        await fixture.whenStable();
        expect(toggle('notify_email').checked).toBe(false);
        expect(page.querySelector('p-message')).toBeNull();
    });

    it('retries only the read when both the save and its confirmation failed', async () => {
        toggle('notify_email').click();
        http.expectOne({ method: 'PATCH', url }).flush(null, { status: 503, statusText: 'Unavailable' });
        fixture.detectChanges();
        http.expectOne({ method: 'GET', url }).flush(null, { status: 503, statusText: 'Unavailable' });
        await fixture.whenStable();
        const page: HTMLElement = fixture.nativeElement;
        page.querySelector('button')!.click();
        fixture.detectChanges();
        http.expectNone({ method: 'PATCH', url });
        http.expectOne({ method: 'GET', url }).flush(data);
        await fixture.whenStable();
        expect(toggle('notify_email').checked).toBe(true);
        expect(page.querySelector('p-message')?.textContent?.trim()).toBe('Could not save.');
    });

    it('finishes an opt-out without changing the next site or unlocking its pending save', async () => {
        toggle('notify_email').click();
        const pending = http.expectOne({ method: 'PATCH', url });
        const next = '/api/sites/B/traffic-alerts';
        site.set({ id: 'B' });
        fixture.detectChanges();
        http.expectOne({ method: 'GET', url: next }).flush(data);
        await fixture.whenStable();
        expect(pending.cancelled).toBe(false);
        expect(toggle('notify_email').disabled).toBe(false);
        toggle('drop_enabled').click();
        const second = http.expectOne({ method: 'PATCH', url: next });
        const saved = { ...data, rule: { ...rule, notify_email: false } };
        pending.flush(saved);
        await fixture.whenStable();
        expect(toggle('notify_email').checked).toBe(true);
        expect(toggle('notify_email').disabled).toBe(true);
        second.flush({ ...data, rule: { ...rule, drop_enabled: false } });
        await fixture.whenStable();
        expect(toggle('drop_enabled').checked).toBe(false);
        expect(toggle('notify_email').disabled).toBe(false);
        site.set({ id: 'A' });
        fixture.detectChanges();
        http.expectOne({ method: 'GET', url }).flush(saved);
        await fixture.whenStable();
        expect(toggle('notify_email').checked).toBe(false);
        expect(fixture.nativeElement.querySelector('p-message')).toBeNull();
    });

    it('stops offering switches after a denied update and entitlement refresh', async () => {
        toggle('notify_webhook').click();
        http.expectOne({ method: 'PATCH', url }).flush(null, { status: 403, statusText: 'Forbidden' });
        fixture.detectChanges();
        http.expectOne({ method: 'GET', url }).flush({ ...data, allowed: false });
        await fixture.whenStable();
        expect(fixture.nativeElement.querySelector('p-toggleswitch')).toBeNull();
    });
});
