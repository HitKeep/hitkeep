import { provideHttpClient } from '@angular/common/http';
import { HttpTestingController, provideHttpClientTesting } from '@angular/common/http/testing';
import { TestBed } from '@angular/core/testing';
import { ReportDefinition, ReportDefinitionInput } from '@models/analytics.types';
import { ReportDefinitionsService } from './report-definitions.service';

describe('ReportDefinitionsService', () => {
    let service: ReportDefinitionsService;
    let httpMock: HttpTestingController;

    const definition: ReportDefinitionInput = {
        name: 'Morning summary',
        scope: 'personal',
        preset: 'site_summary',
        site_mode: 'selected',
        site_ids: ['site-1'],
        recipient_user_ids: ['user-1'],
        external_recipient_emails: [],
        schedule: { frequency: 'daily', timezone: 'Europe/Berlin', local_time: '08:15' },
        status: 'active'
    };

    const report: ReportDefinition = {
        id: 'report-1',
        owner_user_id: 'user-1',
        name: definition.name,
        scope: definition.scope,
        preset: definition.preset,
        site_mode: definition.site_mode,
        sites: [{ id: 'site-1', domain: 'example.test' }],
        recipients: [{ id: 'recipient-1', kind: 'member', user_id: 'user-1', email: 'owner@example.test', status: 'confirmed' }],
        schedule: definition.schedule,
        status: definition.status,
        consent_version: 1,
        next_run_at: '2026-07-19T06:15:00Z',
        created_at: '2026-07-18T04:00:00Z',
        updated_at: '2026-07-18T04:00:00Z'
    };

    beforeEach(() => {
        TestBed.configureTestingModule({ providers: [ReportDefinitionsService, provideHttpClient(), provideHttpClientTesting()] });
        service = TestBed.inject(ReportDefinitionsService);
        httpMock = TestBed.inject(HttpTestingController);
    });

    afterEach(() => httpMock.verify());

    it('loads named reports and tracks loading state', () => {
        service.load().subscribe();
        expect(service.isLoading()).toBe(true);
        const req = httpMock.expectOne('/api/reports');
        expect(req.request.method).toBe('GET');
        req.flush([report]);
        expect(service.reports()).toEqual([report]);
        expect(service.isLoading()).toBe(false);
    });

    it('never restores an active row when a refresh predates a successful pause', () => {
        const paused = { ...report, status: 'paused' as const, updated_at: '2026-07-18T05:00:00Z' };
        service.reports.set([report]);
        service.update(report.id, { status: 'paused' }).subscribe();
        const pause = httpMock.expectOne({ method: 'PATCH', url: '/api/reports/report-1' });
        const seen: ReportDefinition[][] = [];
        service.load().subscribe((reports) => seen.push(reports));
        const old = httpMock.expectOne({ method: 'GET', url: '/api/reports' });
        pause.flush(paused);
        old.flush([report]);
        expect(service.reports()).toEqual([paused]);
        expect(seen).toEqual([]);
        expect(service.isLoading()).toBe(true);
        httpMock.expectOne({ method: 'GET', url: '/api/reports' }).flush([paused]);
        expect(service.isLoading()).toBe(false);
        expect(seen).toEqual([[paused]]);
    });

    it('merges a new report with the complete server list when creation beats the initial load', () => {
        service.load().subscribe();
        const old = httpMock.expectOne({ method: 'GET', url: '/api/reports' });
        const created = { ...report, id: 'report-2', name: 'Second' };
        service.create({ ...definition, name: created.name }).subscribe();
        httpMock.expectOne({ method: 'POST', url: '/api/reports' }).flush(created);
        old.flush([report]);
        expect(service.reports()).toEqual([created]);
        httpMock.expectOne({ method: 'GET', url: '/api/reports' }).flush([created, report]);
        expect(service.reports()).toEqual([created, report]);
    });

    it('keeps the confirmed subscription if the replacement read fails without replaying any write', () => {
        const recipient = { ...report.recipients[0]!, status: 'opted_out' as const, opted_out_at: '2026-07-18T04:00:00Z' };
        const declined = { ...report, recipients: [recipient] };
        service.reports.set([declined]);
        let failed = false;
        service.load().subscribe({ error: () => (failed = true) });
        const old = httpMock.expectOne({ method: 'GET', url: '/api/reports' });
        service.resubscribe(report.id, 'user-1').subscribe();
        httpMock.expectOne({ method: 'POST', url: '/api/reports/report-1/resubscribe' }).flush(null);
        old.flush([declined]);
        httpMock.expectOne({ method: 'GET', url: '/api/reports' }).flush({}, { status: 503, statusText: 'Unavailable' });
        expect(failed).toBe(true);
        expect(service.isLoading()).toBe(false);
        expect(service.reports()[0]?.recipients[0]?.status).toBe('confirmed');
    });

    it('creates and updates a scheduled report', () => {
        service.create(definition).subscribe();
        const create = httpMock.expectOne('/api/reports');
        expect(create.request.method).toBe('POST');
        expect(create.request.body.schedule.local_time).toBe('08:15');
        create.flush(report);

        service.update(report.id, { schedule: { ...report.schedule, local_time: '09:30' } }).subscribe();
        const update = httpMock.expectOne('/api/reports/report-1');
        expect(update.request.method).toBe('PATCH');
        expect(update.request.body.schedule.local_time).toBe('09:30');
        update.flush({ ...report, schedule: { ...report.schedule, local_time: '09:30' } });
        expect(service.reports()[0]?.schedule.local_time).toBe('09:30');
    });

    it('sends the exact edited revision and leaves the cached report intact on conflict', () => {
        const edit = { name: 'Renamed', expected_updated_at: '2026-07-18T04:00:00.123456Z' };
        service.reports.set([report]);
        service.update(report.id, edit).subscribe({ error: (error) => expect(error.status).toBe(409) });
        const request = httpMock.expectOne('/api/reports/report-1');
        expect(request.request.method).toBe('PATCH');
        expect(request.request.body).toEqual(edit);
        request.flush({ code: 'report_changed' }, { status: 409, statusText: 'Conflict' });
        expect(service.reports()).toEqual([report]);
    });

    it('uses preview, test-send, history, retry, and resubscribe endpoints', () => {
        service.preview(definition).subscribe();
        const preview = httpMock.expectOne('/api/reports/preview');
        expect(preview.request.body).toEqual({ definition, report_id: undefined, audience: 'member' });
        preview.flush({});

        service.testSend(report.id).subscribe();
        httpMock.expectOne('/api/reports/report-1/test-send').flush({ status: 'accepted' });

        service.runs(report.id).subscribe();
        httpMock.expectOne('/api/reports/report-1/runs').flush([]);

        service.retry('run-1').subscribe();
        httpMock.expectOne('/api/report-runs/run-1/retry').flush(null);

        const declined = { status: 'opted_out' as const, opted_out_at: '2026-07-18T04:00:00Z' };
        const other = { ...report.recipients[0]!, id: 'recipient-2', user_id: 'user-2', email: 'other@example.test', ...declined };
        service.reports.set([{ ...report, scope: 'team', recipients: [{ ...report.recipients[0]!, ...declined }, other] }]);
        service.resubscribe(report.id, 'user-1').subscribe();
        httpMock.expectOne('/api/reports/report-1/resubscribe').flush(null);
        expect(service.reports()[0]?.recipients[0]?.opted_out_at).toBeUndefined();
        expect(service.reports()[0]?.recipients[0]?.status).toBe('confirmed');
        expect(service.reports()[0]?.recipients[1]).toEqual(other);
    });

    it('drops a superseded expiry after resend without opting the recipient back in', () => {
        const recipient = { id: 'external', kind: 'external' as const, email: 'guest@example.test', status: 'pending_confirmation' as const, confirmation_expires_at: '2020-01-01T00:00:00Z' };
        const revision = '2026-07-18T04:00:00.123456Z';
        const original = { ...report, scope: 'team' as const, updated_at: revision, recipients: [recipient] };
        const url = '/api/reports/report-1/recipients/external/confirmation';
        service.reports.set([original]);
        service.resendConfirmation(report.id, recipient.id, revision).subscribe();
        const resend = httpMock.expectOne(url);
        expect(resend.request.body).toEqual({ expected_updated_at: revision });
        resend.flush(null);
        expect(service.reports()[0]?.recipients[0]?.invitation_state).toBe('sent');
        expect(service.reports()[0]?.recipients[0]?.confirmation_expires_at).toBeUndefined();

        const declined = { ...recipient, status: 'opted_out' as const, opted_out_at: '2026-07-18T04:01:00Z' };
        service.reports.set([{ ...original, recipients: [declined] }]);
        service.resendConfirmation(report.id, recipient.id, revision).subscribe();
        httpMock.expectOne(url).flush(null);
        expect(service.reports()[0]?.recipients[0]).toMatchObject({ status: 'opted_out', opted_out_at: declined.opted_out_at });

        service.resendConfirmation(report.id, recipient.id, revision).subscribe();
        const latest = { ...original, updated_at: '2026-07-18T04:00:00.123457Z', recipients: [{ ...recipient, invitation_state: 'failed' as const }] };
        service.reports.set([latest]);
        httpMock.expectOne(url).flush(null);
        expect(service.reports()).toEqual([latest]);
    });
});
