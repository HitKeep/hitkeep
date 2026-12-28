import { Signal } from '@angular/core';
import { By } from '@angular/platform-browser';
import { ComponentFixture, TestBed } from '@angular/core/testing';
import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { provideRouter } from '@angular/router';
import { TranslocoService, TranslocoTestingModule } from '@jsverse/transloco';
import { provideTranslocoLocale } from '@jsverse/transloco-locale';
import { Optimus } from '@openng/optimus-ui/config';
import { DatePicker } from '@openng/optimus-ui/datepicker';
import { Popover } from '@openng/optimus-ui/popover';
import { Select } from '@openng/optimus-ui/select';
import { firstValueFrom } from 'rxjs';
import { userEvent } from 'vitest/browser';

import { formatCompactComparisonPeriod } from '@core/analytics/comparison-period';
import { DEFAULT_RANGE_OPTIONS, RangeOption, RangeToolbar } from './range-toolbar';
import { OptimusLocaleSyncService } from '@core/i18n/optimus-locale-sync.service';
import { DashboardBootstrapService } from '@services/dashboard-bootstrap.service';
import { ShareService } from '@services/share.service';
import { TeamService } from '@services/team.service';

describe('RangeToolbar', () => {
    let fixture: ComponentFixture<RangeToolbar>;
    let component: RangeToolbar;
    let transloco: TranslocoService;
    let OptimusUI: Optimus;
    const darkModeTestProperties = [
        '--p-content-background',
        '--p-content-hover-background',
        '--p-content-border-color',
        '--p-surface-0',
        '--p-surface-100',
        '--p-surface-400',
        '--p-surface-700',
        '--p-surface-800',
        '--p-surface-950',
        '--p-text-color',
        '--p-text-muted-color'
    ];

    beforeEach(async () => {
        await TestBed.configureTestingModule({
            imports: [
                RangeToolbar,
                TranslocoTestingModule.forRoot({
                    langs: {
                        en: {
                            common: {
                                timeRanges: {
                                    today: 'Today',
                                    todayShort: 'Today',
                                    yesterday: 'Yesterday',
                                    yesterdayShort: 'Yesterday',
                                    lastMinute: 'Last minute',
                                    lastMinutes: 'Last {{count}} minutes',
                                    lastHour: 'Last hour',
                                    lastHours: 'Last {{count}} hours',
                                    lastDay: 'Last day',
                                    lastDays: 'Last {{count}} days',
                                    thisWeek: 'This week',
                                    thisWeekShort: 'This week',
                                    lastWeek: 'Last week',
                                    lastWeekShort: 'Last week',
                                    thisMonth: 'This month',
                                    thisMonthShort: 'This month',
                                    lastMonth: 'Last month',
                                    lastMonthShort: 'Last month',
                                    thisYear: 'This year',
                                    thisYearShort: 'YTD',
                                    lastYear: 'Last 12 months',
                                    lastYearShort: '1y',
                                    customRange: 'Custom range',
                                    customShort: 'Custom',
                                    allRanges: 'All ranges',
                                    searchRanges: 'Search ranges'
                                },
                                actions: {
                                    refresh: 'Refresh'
                                },
                                selectDateRange: 'Select date range',
                                timeRangeSelectorAria: 'Select range',
                                refreshDataTooltip: 'Refresh'
                            },
                            cloud: {
                                promotion: {
                                    history: 'Keep {{days}} days with {{plan}}',
                                    freeHistory: 'Free keeps {{days}} days',
                                    saving: '{{percent}} off one invoice',
                                    withCode: 'with {{code}}',
                                    annualRenewal: 'Renews at {{price}}',
                                    deadline: 'Start before {{date}}',
                                    review: 'Review {{plan}}'
                                },
                                retentionHint: {
                                    message: 'The Free plan keeps {{count}} days of data — older hits are not included in this view.',
                                    upgradeAction: 'Upgrade for more history'
                                }
                            }
                        },
                        de: {
                            common: {
                                timeRanges: {
                                    today: 'Heute',
                                    todayShort: 'Heute',
                                    yesterday: 'Gestern',
                                    yesterdayShort: 'Gestern',
                                    lastMinute: 'Letzte Minute',
                                    lastMinutes: 'Letzte {{count}} Minuten',
                                    lastHour: 'Letzte Stunde',
                                    lastHours: 'Letzte {{count}} Stunden',
                                    lastDay: 'Letzter Tag',
                                    lastDays: 'Letzte {{count}} Tage',
                                    thisWeek: 'Diese Woche',
                                    thisWeekShort: 'Diese Woche',
                                    lastWeek: 'Letzte Woche',
                                    lastWeekShort: 'Letzte Woche',
                                    thisMonth: 'Dieser Monat',
                                    thisMonthShort: 'Dieser Monat',
                                    lastMonth: 'Letzter Monat',
                                    lastMonthShort: 'Letzter Monat',
                                    thisYear: 'Dieses Jahr',
                                    thisYearShort: 'Dieses Jahr',
                                    lastYear: 'Letzte 12 Monate',
                                    lastYearShort: '1J',
                                    customRange: 'Benutzerdefiniert',
                                    customShort: 'Eigener Zeitraum',
                                    allRanges: 'Zeiträume',
                                    searchRanges: 'Zeiträume suchen'
                                },
                                actions: {
                                    refresh: 'Aktualisieren'
                                },
                                timeRangeSelectorAria: 'Zeitraum auswählen',
                                refreshDataTooltip: 'Aktualisieren'
                            }
                        },
                        pt: {
                            common: {
                                timeRanges: {
                                    today: 'Hoje',
                                    todayShort: 'Hoje',
                                    yesterday: 'Ontem',
                                    yesterdayShort: 'Ontem',
                                    lastMinute: 'Último minuto',
                                    lastMinutes: 'Últimos {{count}} minutos',
                                    lastHour: 'Última hora',
                                    lastHours: 'Últimas {{count}} horas',
                                    lastDay: 'Último dia',
                                    lastDays: 'Últimos {{count}} dias',
                                    thisWeek: 'Esta semana',
                                    thisWeekShort: 'Esta sem.',
                                    lastWeek: 'Semana passada',
                                    lastWeekShort: 'Sem. passada',
                                    thisMonth: 'Este mês',
                                    thisMonthShort: 'Este mês',
                                    lastMonth: 'Mês passado',
                                    lastMonthShort: 'Mês passado',
                                    thisYear: 'Este ano',
                                    thisYearShort: 'Este ano',
                                    lastYear: 'Últimos 12 meses',
                                    lastYearShort: '1a',
                                    customRange: 'Intervalo personalizado',
                                    customShort: 'Personalizado',
                                    allRanges: 'Todos os períodos',
                                    searchRanges: 'Pesquisar períodos'
                                },
                                actions: {
                                    refresh: 'Atualizar'
                                },
                                timeRangeSelectorAria: 'Selecionar intervalo',
                                refreshDataTooltip: 'Atualizar'
                            }
                        }
                    },
                    translocoConfig: {
                        availableLangs: ['en', 'de', 'pt'],
                        defaultLang: 'en'
                    },
                    preloadLangs: true
                })
            ],
            providers: [
                OptimusLocaleSyncService,
                provideHttpClient(),
                provideHttpClientTesting(),
                provideRouter([]),
                provideTranslocoLocale({
                    defaultLocale: 'en-US',
                    langToLocaleMapping: {
                        en: 'en-US',
                        de: 'de-DE',
                        pt: 'pt-BR'
                    }
                })
            ]
        }).compileComponents();

        transloco = TestBed.inject(TranslocoService);
        OptimusUI = TestBed.inject(Optimus);
        TestBed.inject(OptimusLocaleSyncService);
        fixture = TestBed.createComponent(RangeToolbar);
        component = fixture.componentInstance;
        fixture.componentRef.setInput('timeRanges', DEFAULT_RANGE_OPTIONS);
        fixture.componentRef.setInput('selectedRange', DEFAULT_RANGE_OPTIONS.find((range) => range.value === '24h') as RangeOption);
        fixture.detectChanges();
    });

    afterEach(() => {
        document.documentElement.classList.remove('p-dark');
        for (const property of darkModeTestProperties) {
            document.documentElement.style.removeProperty(property);
        }
    });

    function seedFreeCloudTeam(retentionDays = 60, promotionConfigured = false) {
        const teamService = TestBed.inject(TeamService);
        teamService.teams.set([
            {
                id: '00000000-0000-0000-0000-000000000001',
                name: 'Alpha Team',
                logo_url: '',
                role: 'owner',
                created_at: '2026-01-01T00:00:00Z',
                plan: { code: 'free', name: 'Free' },
                entitlements: {
                    max_sites_per_team: 3,
                    max_team_members: 3,
                    max_retention_days: retentionDays,
                    allow_sso: false,
                    allow_custom_branding: false,
                    allow_external_report_recipients: false
                }
            }
        ]);
        teamService.activeTeamId.set('00000000-0000-0000-0000-000000000001');
        TestBed.inject(DashboardBootstrapService).status.set({
            needs_setup: false,
            version: 'v2.0.0',
            cloud: { hosted: true, signup_enabled: false, promotion_configured: promotionConfigured }
        });
    }

    it('links the eligible team to annual review and replaces the retention hint', async () => {
        seedFreeCloudTeam(60, true);
        const team = TestBed.inject(TeamService).activeTeam()!;
        const http = TestBed.inject(HttpTestingController);
        fixture.componentRef.setInput('selectedRange', { value: 'custom', label: 'Custom' });
        fixture.componentRef.setInput('customRangeDates', [new Date(Date.now() - 90 * 86400000), new Date()]);
        fixture.detectChanges();
        TestBed.tick();
        http.expectOne('/api/cloud/billing/state').flush({
            team_id: team.id,
            plan_code: 'free',
            subscription_status: 'free',
            promotion: { code: 'HKBF26', percent_off: 30, ends_at: new Date(Date.now() + 60000).toISOString(), prices: { pro: { annual: { with_code_minor: 10500, regular_minor: 15000, currency: 'USD' } } } }
        });
        await Promise.resolve();
        TestBed.tick();
        http.expectOne('/api/cloud/plans').flush([{ code: 'pro', entitlements: { max_retention_days: 365 } }]);
        await fixture.whenStable();
        fixture.detectChanges();
        const offer = fixture.nativeElement.querySelector('.billing-promotion') as HTMLElement;
        expect(offer.textContent).toContain('365');
        expect(offer.textContent).toContain('Free keeps 60 days');
        expect(offer.querySelector('strong')?.textContent).toBe('$105.00');
        const link = new URL(offer.querySelector('a')!.href);
        expect(Object.fromEntries(link.searchParams)).toEqual({ purchase: 'review', plan: 'pro', billing: 'annual', team: team.id });
        expect(fixture.nativeElement.querySelector('[data-testid="range-retention-hint"]')).toBeNull();
        TestBed.inject(ShareService).setToken('shared-test');
        TestBed.tick();
        fixture.detectChanges();
        expect(fixture.nativeElement.querySelector('.billing-promotion')).toBeNull();
    });

    it('shows the retention hint when a free cloud team selects a range beyond retention', () => {
        seedFreeCloudTeam();
        fixture.componentRef.setInput('selectedRange', DEFAULT_RANGE_OPTIONS.find((range) => range.value === '90d') as RangeOption);
        fixture.detectChanges();

        TestBed.tick();
        TestBed.inject(HttpTestingController).expectNone('/api/cloud/billing/state');
        const hint = fixture.nativeElement.querySelector('[data-testid="range-retention-hint"]') as HTMLElement | null;
        expect(hint).toBeTruthy();
        expect(hint?.textContent).toContain('60 days');
        expect(hint?.querySelector('a')?.getAttribute('href')).toBe('/admin/team/overview');
    });

    it('hides the retention hint for ranges within the retention window', () => {
        seedFreeCloudTeam();
        fixture.componentRef.setInput('selectedRange', DEFAULT_RANGE_OPTIONS.find((range) => range.value === '7d') as RangeOption);
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('[data-testid="range-retention-hint"]')).toBeNull();
    });

    it('hides the retention hint in share mode', () => {
        seedFreeCloudTeam();
        TestBed.inject(ShareService).setToken('share-token');
        fixture.componentRef.setInput('selectedRange', DEFAULT_RANGE_OPTIONS.find((range) => range.value === '90d') as RangeOption);
        fixture.detectChanges();

        expect(fixture.nativeElement.querySelector('[data-testid="range-retention-hint"]')).toBeNull();
    });

    const translatedLabels = (toolbar: RangeToolbar) => {
        const { translatedTimeRanges } = toolbar as unknown as {
            translatedTimeRanges: Signal<RangeOption[]>;
        };
        return translatedTimeRanges().map((option) => option.label);
    };

    const translatedShortLabels = (toolbar: RangeToolbar) => {
        const { translatedTimeRanges } = toolbar as unknown as {
            translatedTimeRanges: Signal<(RangeOption & { shortLabel: string })[]>;
        };
        return translatedTimeRanges().map((option) => option.shortLabel);
    };

    const datePickerHourFormat = (toolbar: RangeToolbar) => {
        const { datePickerHourFormat } = toolbar as unknown as {
            datePickerHourFormat: Signal<'12' | '24'>;
        };
        return datePickerHourFormat();
    };

    it('translates default ranges from the active language', () => {
        expect(translatedLabels(component)).toEqual([
            'Today',
            'Yesterday',
            'This week',
            'Last week',
            'This month',
            'Last month',
            'This year',
            'Last 30 minutes',
            'Last hour',
            'Last 6 hours',
            'Last 24 hours',
            'Last 3 days',
            'Last 7 days',
            'Last 14 days',
            'Last 28 days',
            'Last 30 days',
            'Last 60 days',
            'Last 90 days',
            'Last 180 days',
            'Last 12 months',
            'Custom range'
        ]);
    });

    it('updates translated labels when the active language changes', async () => {
        transloco.setActiveLang('de');
        fixture.detectChanges();
        await fixture.whenStable();

        expect(translatedLabels(component)).toEqual([
            'Heute',
            'Gestern',
            'Diese Woche',
            'Letzte Woche',
            'Dieser Monat',
            'Letzter Monat',
            'Dieses Jahr',
            'Letzte 30 Minuten',
            'Letzte Stunde',
            'Letzte 6 Stunden',
            'Letzte 24 Stunden',
            'Letzte 3 Tage',
            'Letzte 7 Tage',
            'Letzte 14 Tage',
            'Letzte 28 Tage',
            'Letzte 30 Tage',
            'Letzte 60 Tage',
            'Letzte 90 Tage',
            'Letzte 180 Tage',
            'Letzte 12 Monate',
            'Benutzerdefiniert'
        ]);
    });

    it('uses localized compact labels when available', async () => {
        transloco.setActiveLang('pt');
        fixture.detectChanges();
        await fixture.whenStable();

        expect(translatedShortLabels(component)).toEqual(['Hoje', 'Ontem', 'Esta sem.', 'Sem. passada', 'Este mês', 'Mês passado', 'Este ano', '30m', '1h', '6h', '24h', '3d', '7d', '14d', '28d', '30d', '60d', '90d', '180d', '1a', 'Personalizado']);
    });

    it('emits range changes when a visible preset is selected', () => {
        const selectedRangeEvents: RangeOption[] = [];
        const rangeEvents: { value: RangeOption }[] = [];
        component.selectedRangeChange.subscribe((event) => selectedRangeEvents.push(event));
        component.rangeChange.subscribe((event) => rangeEvents.push(event));

        const yesterdayButton = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('p-togglebutton')).find((button) => button.textContent?.trim() === 'Yesterday');
        yesterdayButton?.click();
        fixture.detectChanges();

        expect(selectedRangeEvents[0]?.value).toBe('yesterday');
        expect(rangeEvents[0]?.value.value).toBe('yesterday');
    });

    it.each(['28d', '30d', '14d'])('selects %s from the searchable list', (value) => {
        const change = vi.fn();
        component.rangeChange.subscribe(change);
        fixture.debugElement.query(By.directive(Select)).triggerEventHandler('onChange', { value });
        expect(change).toHaveBeenCalledExactlyOnceWith({ value: expect.objectContaining({ value }) });
    });

    it('includes every supported option in search alongside the five quick buttons', () => {
        const select = fixture.debugElement.query(By.directive(Select)).componentInstance as Select;
        const buttons = Array.from<HTMLElement>(fixture.nativeElement.querySelectorAll('p-togglebutton'));

        expect(buttons.map((button) => button.textContent?.trim())).toEqual(['Today', 'Yesterday', '24h', '7d', '28d']);
        expect(select.filter).toBe(true);
        expect(select.filterBy).toBe('label,shortLabel,value');
        expect(select.filterPlaceholder).toBe('Search ranges');
        expect(select.ariaFilterLabel).toBe('Search ranges');
        expect(select.resetFilterOnHide).toBe(true);
        expect(select.options?.map((option: RangeOption) => option.value)).toEqual(DEFAULT_RANGE_OPTIONS.map((option) => option.value));
    });

    it('limits the buttons and list to the options supplied by the page', () => {
        fixture.componentRef.setInput('timeRanges', [{ value: '7d' }]);
        fixture.detectChanges();

        const select = fixture.debugElement.query(By.directive(Select)).componentInstance as Select;
        expect(select.options?.map((option: RangeOption) => option.value)).toEqual(['7d']);
        expect(fixture.nativeElement.querySelectorAll('p-togglebutton')).toHaveLength(1);
        expect(fixture.nativeElement.querySelector('.range-toolbar__custom-button')).toBeNull();
    });

    it('opens the date picker without applying an incomplete custom selection', () => {
        const change = vi.fn();
        component.rangeChange.subscribe(change);
        const popover = fixture.debugElement.query(By.directive(Popover)).componentInstance as Popover;
        const show = vi.spyOn(popover, 'show').mockReturnValue(undefined);
        fixture.debugElement.query(By.directive(Select)).triggerEventHandler('onChange', { value: 'custom', originalEvent: new Event('click') });

        expect(show).toHaveBeenCalledOnce();
        expect(component.selectedRange().value).toBe('24h');
        expect(change).not.toHaveBeenCalled();
    });

    it('reopens the date picker from the dropdown when a custom range is already applied', async () => {
        const dates = [new Date(2026, 6, 1), new Date(2026, 6, 3)];
        fixture.componentRef.setInput('selectedRange', { value: 'custom' });
        fixture.componentRef.setInput('customRangeDates', dates);
        await fixture.whenStable();
        const change = vi.fn();
        component.rangeChange.subscribe(change);
        const combo = fixture.nativeElement.querySelector('[role="combobox"]') as HTMLElement;
        const popover = fixture.debugElement.query(By.directive(Popover)).componentInstance as Popover;

        for (let attempt = 0; attempt < 2; attempt++) {
            combo.click();
            await fixture.whenStable();
            document.querySelector<HTMLElement>('[role="option"][aria-label="Custom range"]')!.click();
            await fixture.whenStable();

            expect(popover.overlayVisible).toBe(true);
            expect(component.customRangeDates()).toEqual(dates);
            expect(component['customRangeSelection']()).toEqual(dates);
            expect(change).not.toHaveBeenCalled();
            if (attempt === 0) {
                component['rangeForm']
                    .customStart()
                    .control()
                    .setValue(new Date(2026, 6, 2));
            }
            popover.hide();
            await fixture.whenStable();
        }
    });

    it.each(['Escape', 'an outside click', 'the calendar toggle'])('restores the applied dates when reopening after %s', async (dismissal) => {
        const dates = [new Date('2026-07-01T13:12:23.456Z'), new Date('2026-07-03T23:59:59.999Z')];
        fixture.componentRef.setInput('selectedRange', { value: 'custom' });
        fixture.componentRef.setInput('customRangeDates', dates);
        await fixture.whenStable();
        const changed = vi.fn();
        component.rangeChange.subscribe(changed);
        component.customRangeDatesChange.subscribe(changed);
        component.selectedRangeChange.subscribe(changed);
        const trigger = fixture.nativeElement.querySelector('button.range-toolbar__custom-button') as HTMLButtonElement;
        const popover = fixture.debugElement.query(By.directive(Popover)).componentInstance as Popover;
        const shown = firstValueFrom(popover.onShow);
        trigger.click();
        await fixture.whenStable();
        await shown;

        const { customStart, customEnd } = component['rangeForm'];
        const draft = [new Date(2026, 6, 10), new Date(2026, 6, 11)];
        customStart().control().setValue(draft[0]);
        customEnd().control().setValue(draft[1]);
        fixture.detectChanges();
        expect(component['customRangeSelection']()).toEqual(draft);

        const hidden = firstValueFrom(popover.onHide);
        if (dismissal === 'Escape') document.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape' }));
        else if (dismissal === 'an outside click') document.body.click();
        else trigger.click();
        expect(popover.overlayVisible).toBe(false);
        await fixture.whenStable();
        await hidden;
        trigger.click();
        await fixture.whenStable();

        expect(popover.overlayVisible).toBe(true);
        expect(changed).not.toHaveBeenCalled();
        expect([customStart().control().value, customEnd().control().value]).toEqual(dates);
        expect(component['customRangeSelection']()).toEqual(dates);
    });

    it.each(['calendar', 'dropdown'])('focuses the custom range heading and returns to the %s on Escape', async (entry) => {
        const trigger = fixture.nativeElement.querySelector(entry === 'calendar' ? 'button.range-toolbar__custom-button' : '[role="combobox"]') as HTMLElement;
        const change = vi.fn();
        component.rangeChange.subscribe(change);
        const popover = fixture.debugElement.query(By.directive(Popover)).componentInstance as Popover;
        const shown = firstValueFrom(popover.onShow);
        trigger.focus();
        trigger.click();
        if (entry === 'dropdown') {
            await fixture.whenStable();
            document.querySelector<HTMLElement>('[role="option"][aria-label="Custom range"]')!.click();
        }
        await fixture.whenStable();

        await shown;
        const dialog = document.getElementById('range-custom-start')!.closest('[role="dialog"]')!;
        expect(dialog.getAttribute('aria-label')).toBe('Select date range');
        expect(document.activeElement).toBe(dialog.querySelector('h3'));
        document.activeElement!.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
        expect(document.activeElement).toBe(trigger);
        expect(change).not.toHaveBeenCalled();
    });

    it.each(['inside', 'outside'])('preserves keyboard position when scrolling dismisses the range editor with focus %s', async (focus) => {
        const host = fixture.nativeElement as HTMLElement;
        host.style.overflow = 'auto';
        const trigger = host.querySelector<HTMLButtonElement>('button.range-toolbar__custom-button')!;
        const outside = host.querySelector<HTMLElement>('[role="combobox"]')!;
        const popover = fixture.debugElement.query(By.directive(Popover)).componentInstance as Popover;
        const shown = firstValueFrom(popover.onShow);
        trigger.focus();
        trigger.click();
        fixture.detectChanges();
        await shown;
        if (focus === 'outside') outside.focus();

        const hidden = firstValueFrom(popover.onHide);
        host.dispatchEvent(new Event('scroll'));
        fixture.detectChanges();
        await hidden;
        await fixture.whenStable();
        expect(document.activeElement).toBe(focus === 'inside' ? trigger : outside);
    });

    it.each(['start', 'end'])('reserves the larger side of the %s field for its calendar', async (field) => {
        const popover = fixture.debugElement.query(By.directive(Popover)).componentInstance as Popover;
        const shown = firstValueFrom(popover.onShow);
        fixture.nativeElement.querySelector('button.range-toolbar__custom-button').click();
        fixture.detectChanges();
        await shown;

        const input = document.getElementById('range-custom-' + field)!;
        const top = field === 'start' ? 16 : window.innerHeight - 96;
        vi.spyOn(input, 'getBoundingClientRect').mockReturnValue(new DOMRect(0, top, 180, 40));
        input.focus();
        fixture.detectChanges();

        const fields = input.closest<HTMLElement>('.range-toolbar__date-fields')!;
        const expected = field === 'start' ? window.innerHeight - 56 : top;
        expect(fields.style.getPropertyValue('--range-calendar-height')).toBe(expected + 'px');
    });

    it('leaves the custom editor open when Escape dismisses its calendar', async () => {
        const popover = fixture.debugElement.query(By.directive(Popover)).componentInstance as Popover;
        const shown = firstValueFrom(popover.onShow);
        const trigger = fixture.nativeElement.querySelector('button.range-toolbar__custom-button') as HTMLButtonElement;
        trigger.click();
        fixture.detectChanges();
        await shown;
        const start = document.getElementById('range-custom-start')!;
        const datePicker = fixture.debugElement.query(By.directive(DatePicker)).componentInstance as DatePicker;
        const calendarShown = firstValueFrom(datePicker.onShow);
        start.focus();
        fixture.detectChanges();
        const calendar = await calendarShown;

        const cell = calendar.querySelector<HTMLElement>('.p-datepicker-calendar td span[tabindex="0"]')!;
        cell.focus();
        const escape = new KeyboardEvent('keydown', { key: 'Escape', bubbles: true, cancelable: true });
        // Optimus reads the legacy key number when focus is on a day.
        Object.defineProperty(escape, 'which', { value: 27 });
        cell.dispatchEvent(escape);
        expect(popover.overlayVisible).toBe(true);
        expect(document.activeElement).toBe(start);
    });

    it('labels the refresh button for assistive technology', () => {
        const refreshButton = fixture.nativeElement.querySelector('.range-toolbar__refresh-button') as HTMLButtonElement;

        expect(refreshButton.type).toBe('button');
        expect(refreshButton.getAttribute('aria-label')).toBe('Refresh');
    });

    it.each(['28d', '90d'])('shows the active %s preset in the dropdown', async (value) => {
        fixture.componentRef.setInput('selectedRange', { value });
        fixture.detectChanges();
        await fixture.whenStable();

        const select = fixture.debugElement.query(By.directive(Select)).componentInstance as Select;
        const overflowSelect = fixture.nativeElement.querySelector('.range-toolbar__more-select-control') as HTMLElement;
        expect(select.value).toBe(value);
        expect(overflowSelect.classList.contains('range-toolbar__more-select-control--active')).toBe(value === '90d');
    });

    it('keeps the segmented toolbar on dark content surfaces in dark mode', () => {
        document.documentElement.classList.add('p-dark');
        document.documentElement.style.setProperty('--p-content-background', 'rgb(24, 24, 27)');
        document.documentElement.style.setProperty('--p-content-hover-background', 'rgb(39, 39, 42)');
        document.documentElement.style.setProperty('--p-content-border-color', 'rgb(63, 63, 70)');
        document.documentElement.style.setProperty('--p-surface-0', 'rgb(250, 250, 250)');
        document.documentElement.style.setProperty('--p-surface-100', 'rgb(244, 244, 245)');
        document.documentElement.style.setProperty('--p-surface-400', 'rgb(161, 161, 170)');
        document.documentElement.style.setProperty('--p-surface-700', 'rgb(63, 63, 70)');
        document.documentElement.style.setProperty('--p-surface-800', 'rgb(39, 39, 42)');
        document.documentElement.style.setProperty('--p-surface-950', 'rgb(9, 9, 11)');
        document.documentElement.style.setProperty('--p-text-color', 'rgb(250, 250, 250)');
        document.documentElement.style.setProperty('--p-text-muted-color', 'rgb(161, 161, 170)');
        fixture.detectChanges();

        const group = fixture.nativeElement.querySelector('.range-toolbar__range-group') as HTMLElement;
        const segment = fixture.nativeElement.querySelector('p-togglebutton') as HTMLElement;
        const overflowSelect = fixture.nativeElement.querySelector('.range-toolbar__more-select-control') as HTMLElement;
        const groupStyle = getComputedStyle(group);

        expect(groupStyle.backgroundColor).toBe('rgb(39, 39, 42)');
        expect(groupStyle.borderTopColor).toBe('rgb(63, 63, 70)');
        expect(groupStyle.getPropertyValue('--p-togglebutton-content-checked-background').trim()).toBe('rgb(24, 24, 27)');
        expect(groupStyle.getPropertyValue('--p-button-secondary-background').trim()).toBe('rgb(24, 24, 27)');
        expect(getComputedStyle(segment).backgroundColor).not.toBe('rgb(255, 255, 255)');
        expect(getComputedStyle(overflowSelect).backgroundColor).not.toBe('rgb(255, 255, 255)');
    });

    it('uses the active locale for the custom date picker format', async () => {
        expect(OptimusUI.translation.dateFormat).toBe('mm/dd/yy');
        expect(datePickerHourFormat(component)).toBe('12');

        transloco.setActiveLang('de');
        fixture.detectChanges();
        await fixture.whenStable();

        expect(OptimusUI.translation.dateFormat).toBe('dd.mm.yy');
        expect(datePickerHourFormat(component)).toBe('24');
    });

    it('syncs OptimusUI calendar translations with the active locale', async () => {
        expect(OptimusUI.translation.dayNames?.[0]).toBe('Sunday');
        expect(OptimusUI.translation.monthNames?.[0]).toBe('January');
        expect(OptimusUI.translation.firstDayOfWeek).toBe(0);
        expect(OptimusUI.translation.aria?.firstPageLabel).toBe('First Page');

        transloco.setActiveLang('de');
        fixture.detectChanges();
        await fixture.whenStable();

        expect(OptimusUI.translation.dayNames?.[0]).toBe('Sonntag');
        expect(OptimusUI.translation.monthNames?.[0]).toBe('Januar');
        expect(OptimusUI.translation.firstDayOfWeek).toBe(1);
        expect(OptimusUI.translation.aria?.firstPageLabel).toBe('Erste Seite');
    });

    it('previews yesterday from midnight to the current local time for Today', () => {
        vi.useFakeTimers({ toFake: ['Date'] });
        try {
            vi.setSystemTime(new Date(2026, 11, 8, 14, 37, 33, 524));
            fixture.componentRef.setInput('selectedRange', { value: 'today' });
            const popover = { toggle: vi.fn() } as unknown as Popover;
            component['editComparison'](new Event('click'), popover);
            const expected = { from: new Date(2026, 11, 7).toISOString(), to: new Date(2026, 11, 7, 14, 37, 33, 524).toISOString() };
            expect(component['comparisonModeOptions']()[0].preview).toBe(formatCompactComparisonPeriod(expected, 'en-US'));
            vi.setSystemTime(new Date(2026, 11, 9, 16));
            component['editComparison'](new Event('click'), popover);
            expect(component['currentPeriodPreview']()).toContain('4:00');
            expect(component['comparisonModeOptions']()[0].preview).toContain('Dec 8');
        } finally {
            vi.useRealTimers();
        }
    });

    it('focuses the chosen comparison and returns to its trigger on Escape', async () => {
        fixture.componentRef.setInput('showComparison', true);
        fixture.componentRef.setInput('comparison', { mode: 'same_weekday', customCompareDates: null });
        fixture.detectChanges();
        const trigger = fixture.nativeElement.querySelector('button.range-toolbar__compare-button');
        trigger.click();
        fixture.detectChanges();
        await expect.poll(() => document.activeElement?.id).toBe('compare-mode-same_weekday');
        document.activeElement?.dispatchEvent(new KeyboardEvent('keydown', { key: 'Escape', bubbles: true }));
        expect(document.activeElement).toBe(trigger);
    });

    it('keeps comparison actions outside the scrolling calendar and restores focus on Apply', async () => {
        const dates = [new Date(2026, 5, 13), new Date(2026, 5, 15)];
        const change = vi.fn();
        component.comparisonChange.subscribe(change);
        fixture.componentRef.setInput('showComparison', true);
        fixture.componentRef.setInput('comparison', { mode: 'custom', customCompareDates: dates });
        fixture.detectChanges();
        const trigger = fixture.nativeElement.querySelector('button.range-toolbar__compare-button');
        trigger.click();
        fixture.detectChanges();
        await expect.poll(() => document.activeElement?.id).toBe('compare-mode-custom');

        const calendar = document.querySelector('.range-toolbar__compare-calendar')!;
        const scroll = calendar.closest('.overflow-y-auto');
        const buttons = calendar.closest('.range-toolbar__popover')!.querySelectorAll('button');
        const apply = buttons[buttons.length - 1];
        await expect.poll(() => calendar.querySelector<HTMLElement>('.p-datepicker-day-selected')?.tabIndex).toBe(0);
        expect(calendar.querySelectorAll('.p-datepicker-day[tabindex="0"]')).toHaveLength(1);
        const last = calendar.querySelector<HTMLElement>('td:last-child .p-datepicker-day[tabindex="0"]')!;
        const first = last.closest('tr')!.nextElementSibling!.querySelector<HTMLElement>('td:first-child .p-datepicker-day')!;
        last.focus();
        expect(document.activeElement).toBe(last);
        await userEvent.keyboard('{ArrowRight}');
        expect(document.activeElement).toBe(first);
        await userEvent.keyboard('{ArrowLeft}');
        expect(document.activeElement).toBe(last);
        expect(scroll).not.toBeNull();
        expect(scroll!.contains(apply)).toBe(false);
        apply.click();
        expect(change).toHaveBeenCalledExactlyOnceWith({ mode: 'custom', customCompareDates: dates });
        expect(document.activeElement).toBe(trigger);
    });

    it.each([
        { lang: 'en', start: new Date(2026, 0, 31), key: '{PageDown}', february: '2026-1-28', march: '2026-2-7' },
        { lang: 'de', start: new Date(2028, 2, 31), key: '{PageUp}', february: '2028-1-29', march: '2028-2-7' }
    ])('keeps the focused day across shorter months and week boundaries in $lang', async ({ lang, start, key, february, march }) => {
        transloco.setActiveLang(lang);
        fixture.componentRef.setInput('showComparison', true);
        fixture.componentRef.setInput('comparison', { mode: 'custom', customCompareDates: [start, start] });
        fixture.detectChanges();
        fixture.nativeElement.querySelector('button.range-toolbar__compare-button').click();
        fixture.detectChanges();
        await expect.poll(() => document.activeElement?.id).toBe('compare-mode-custom');

        const calendar = document.querySelector('.range-toolbar__compare-calendar')!;
        const activeDay = () => calendar.querySelector<HTMLElement>('.p-datepicker-day[tabindex="0"]');
        await expect.poll(() => activeDay()?.tabIndex).toBe(0);
        activeDay()!.focus();
        const checkDay = async (press: string, date: string) => {
            await userEvent.keyboard(press);
            await expect.poll(() => document.activeElement?.getAttribute('data-date')).toBe(date);
            expect(activeDay()).toBe(document.activeElement);
            expect(calendar.querySelectorAll('.p-datepicker-day[tabindex="0"]')).toHaveLength(1);
        };
        await checkDay(key, february);
        await checkDay('{ArrowDown}', march);
        await checkDay('{ArrowUp}', february);
    });

    it.each(['cancel', 'zoom'])('applies the exact dates shown after restoring a custom range (%s)', (action) => {
        const dates = [new Date('2026-06-02T10:12:33.456Z'), new Date('2026-06-04T15:59:59.999Z')];
        const draft = [new Date(2026, 5, 6), new Date(2026, 5, 7)];
        const change = vi.fn();
        component.rangeChange.subscribe(change);
        fixture.componentRef.setInput('showComparison', true);
        fixture.componentRef.setInput('selectedRange', { value: 'custom' });
        fixture.componentRef.setInput('customRangeDates', action === 'cancel' ? dates : [new Date(2026, 5, 1), new Date(2026, 5, 8)]);
        fixture.detectChanges();

        const popover = fixture.debugElement.query((el) => 'customPopover' in el.references).componentInstance as Popover;
        const { customStart, customEnd } = component['rangeForm'];
        customStart().control().setValue(draft[0]);
        customEnd().control().setValue(draft[1]);
        expect(component['customRangeSelection']()).toEqual(draft);

        if (action === 'cancel') component['cancelCustomRange'](popover);
        else fixture.componentRef.setInput('customRangeDates', dates);
        fixture.detectChanges();
        expect(change).not.toHaveBeenCalled();
        expect([customStart().control().value, customEnd().control().value]).toEqual(dates);
        component['applyCustomRange'](popover);
        expect(change).toHaveBeenCalledExactlyOnceWith({ value: expect.objectContaining({ value: 'custom' }), customRange: dates });
    });

    it('allows a single calendar date only in date-only mode and omits clock times', () => {
        const date = new Date(2026, 10, 1);
        component['rangeForm'].customStart().control().setValue(date);
        fixture.detectChanges();
        expect(component['customRangeSelection']()).toBeNull();
        fixture.componentRef.setInput('dateOnly', true);
        expect(component['customRangeSelection']()).toEqual([date, date]);
        fixture.componentRef.setInput('selectedRange', { value: 'custom' });
        fixture.componentRef.setInput('customRangeDates', [date, date]);
        expect(component['customRangeSummary']()).toBe('Nov 1, 2026');
    });

    it('identifies the year in both a zoomed range and a historical comparison', () => {
        fixture.componentRef.setInput('selectedRange', { value: 'custom' });
        fixture.componentRef.setInput('customRangeDates', [new Date(2020, 2, 15, 14), new Date(2020, 2, 15, 15)]);
        expect(component['customRangeSummary']()).toMatch(/2020.*2:00.*3:00/);
        fixture.componentRef.setInput('comparison', { mode: 'custom', customCompareDates: [new Date(2020, 2, 15)] });
        expect(component['comparisonLabel']()).toContain('2020');
    });

    it('computes resolved previews for the comparison options', () => {
        fixture.componentRef.setInput('showComparison', true);
        fixture.detectChanges();

        const options = (component as unknown as { comparisonModeOptions: Signal<{ mode: string; preview: string | null }[]> }).comparisonModeOptions();
        expect(options.map((option) => option.mode)).toEqual(['previous', 'same_weekday', 'custom']);
        expect(options[0].preview).toBeTruthy();
        expect(options[1].preview).toBeTruthy();
        expect(options[2].preview).toBeNull();
    });
});
