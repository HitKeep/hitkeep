import { Component, signal } from '@angular/core';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { TranslocoTestingModule } from '@jsverse/transloco';

import { SetupCallout } from '@components/setup-callout/setup-callout';

@Component({
    imports: [SetupCallout],
    template: `
        <app-setup-callout
            icon="pi pi-cloud-upload"
            titleKey="page.setup.title"
            descriptionKey="page.setup.description"
            docsUrl="https://hitkeep.test/guide/"
            docsActionKey="page.setup.docsAction"
            testId="page-setup-callout"
            [primaryActionLabelKey]="primaryActionLabelKey()"
            [agentPrompt]="agentPrompt()"
            (primaryActionClicked)="clicks = clicks + 1"
        />
    `
})
class SetupCalloutHost {
    readonly primaryActionLabelKey = signal<string | null>(null);
    readonly agentPrompt = signal<string | null>(null);
    clicks = 0;
}

describe('SetupCallout', () => {
    let fixture: ComponentFixture<SetupCalloutHost>;

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                SetupCalloutHost,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: {
                                copyAgentPrompt: 'Copy coding assistant prompt'
                            },
                            page: {
                                setup: {
                                    title: 'Finish the setup',
                                    description: 'Send data to fill this page.',
                                    docsAction: 'Read the guide',
                                    createAction: 'Create item'
                                }
                            }
                        }
                    },
                    translocoConfig: { availableLangs: ['en'], defaultLang: 'en' },
                    preloadLangs: true
                })
            ]
        }).compileComponents();

        fixture = TestBed.createComponent(SetupCalloutHost);
        fixture.detectChanges();
    });

    it('renders the translated headline, description and docs link under the supplied test id', () => {
        const callout = fixture.nativeElement.querySelector('[data-testid="page-setup-callout"]');

        expect(callout).not.toBeNull();
        expect(callout.textContent).toContain('Finish the setup');
        expect(callout.textContent).toContain('Send data to fill this page.');
        expect(callout.querySelector('[data-testid="setup-callout-copy-agent-prompt"]')).toBeNull();
        expect(callout.querySelector('[data-testid="setup-callout-primary-action"]')).toBeNull();

        const link = callout.querySelector('a[href="https://hitkeep.test/guide/"]');
        expect(link).not.toBeNull();
        expect(link.getAttribute('target')).toBe('_blank');
        expect(link.getAttribute('rel')).toBe('noreferrer');
        expect(link.getAttribute('aria-label')).toBe('Read the guide');
        expect(link.textContent).toContain('Read the guide');
    });

    it('renders the caller supplied icon', () => {
        const icon = fixture.nativeElement.querySelector('[data-testid="page-setup-callout"] i');

        expect(icon.className).toContain('pi-cloud-upload');
        expect(icon.getAttribute('aria-hidden')).toBe('true');
    });

    it('renders a copyable coding assistant prompt alongside the docs link when provided', async () => {
        fixture.componentInstance.agentPrompt.set('Configure HitKeep for example.com');
        fixture.detectChanges();
        await fixture.whenStable();

        const callout = fixture.nativeElement.querySelector('[data-testid="page-setup-callout"]');
        const copyControl = callout.querySelector('[data-testid="setup-callout-copy-agent-prompt"]');
        const link = callout.querySelector('a[href="https://hitkeep.test/guide/"]');

        expect(copyControl).not.toBeNull();
        expect(copyControl.textContent).toContain('Copy coding assistant prompt');
        expect(link.classList.contains('p-button-outlined')).toBe(true);
    });

    it('emits primaryActionClicked when an internal primary action is provided', () => {
        fixture.componentInstance.primaryActionLabelKey.set('page.setup.createAction');
        fixture.detectChanges();

        const button: HTMLButtonElement | null = fixture.nativeElement.querySelector('[data-testid="setup-callout-primary-action"] button');
        expect(button).not.toBeNull();
        expect(button?.textContent).toContain('Create item');
        button?.click();
        expect(fixture.componentInstance.clicks).toBe(1);
    });
});
