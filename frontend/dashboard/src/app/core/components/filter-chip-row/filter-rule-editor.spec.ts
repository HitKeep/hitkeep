import { provideHttpClient } from '@angular/common/http';
import { provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { userEvent, page } from 'vitest/browser';
import en from '../../../../../public/i18n/en.json';
import de from '../../../../../public/i18n/de.json';
import { FilterRuleEditor } from './filter-rule-editor';

async function setup() {
    await TestBed.configureTestingModule({
        providers: [provideHttpClient(), provideHttpClientTesting()],
        imports: [FilterRuleEditor, TranslocoTestingModule.forRoot({ langs: { en, de }, preloadLangs: true, translocoConfig: { availableLangs: ['en', 'de'], defaultLang: 'en', reRenderOnLangChange: true } })]
    }).compileComponents();
    const fixture = TestBed.createComponent(FilterRuleEditor);
    fixture.componentRef.setInput('siteId', 'site-1');
    fixture.componentRef.setInput('window', { from: 'from', to: 'to' });
    const editor = fixture.componentInstance;
    const applied = vi.fn();
    editor.applied.subscribe(applied);
    fixture.detectChanges();
    return { fixture, editor, applied };
}

it('edits a rule on a narrow screen, applies on Enter and discards edits on Escape', async () => {
    await page.viewport(375, 720);
    const { fixture, editor, applied } = await setup();
    const add = fixture.nativeElement.querySelector('button') as HTMLButtonElement;
    await userEvent.click(add);
    const operator = page.getByRole('combobox', { name: 'Operator', exact: true });
    await operator.click();
    await page.getByRole('option', { name: 'contains', exact: true }).click();
    const value = page.getByLabelText('Value', { exact: true });
    await value.fill(' /city/ ');
    expect(applied).not.toHaveBeenCalled();
    expect(document.querySelector('[role=dialog]')!.getBoundingClientRect().width).toBeLessThanOrEqual(375);
    await userEvent.keyboard('{Enter}');
    await expect.poll(() => applied.mock.calls.length).toBe(1);
    expect(applied).toHaveBeenCalledWith({ original: undefined, rule: { type: 'path', operator: 'contains', value: '/city/' } });
    await expect.poll(() => document.activeElement).toBe(add);
    editor.open({ type: 'country', operator: 'neq', value: 'DE' });
    fixture.detectChanges();
    expect(editor['operators']().map((option) => option.value)).toEqual(['eq', 'neq']);
    TestBed.inject(TranslocoService).setActiveLang('de');
    await expect.poll(() => editor['operators']()[0].label).toBe(de.common.filters.operators.eq);
    await page.getByLabelText(de.common.columns.value, { exact: true }).fill('AT');
    await userEvent.keyboard('{Escape}');
    await expect.poll(() => editor['visible']()).toBe(false);
    expect(applied).toHaveBeenCalledTimes(1);
});

it('filters translated enum labels and saves the canonical selected value', async () => {
    const { fixture, editor, applied } = await setup();
    TestBed.inject(TranslocoService).setActiveLang('de');
    editor.open({ type: 'device', value: 'Desktop' });
    fixture.detectChanges();
    const input = page.getByRole('combobox', { name: de.common.columns.value, exact: true });
    await input.fill(de.common.devices.mobile.slice(0, 3));
    await expect.element(page.getByRole('option', { name: de.common.devices.mobile, exact: true })).toBeVisible();
    await userEvent.keyboard('{ArrowDown}{Enter}');
    await expect.poll(() => applied.mock.calls.length).toBe(1);
    expect(applied.mock.lastCall?.[0].rule).toEqual({ type: 'device', operator: 'eq', value: 'Mobile' });
});

it('returns focus to the desktop filter button when Escape dismisses its popover', async () => {
    await page.viewport(1000, 720);
    const { fixture } = await setup();
    const trigger = fixture.nativeElement.querySelector('button');
    await userEvent.click(trigger);
    await expect.poll(() => document.activeElement?.id).toBe('filter-dimension');
    await userEvent.keyboard('{Escape}');
    await expect.poll(() => document.activeElement).toBe(trigger);
});
