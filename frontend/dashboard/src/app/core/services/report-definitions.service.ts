import { inject, signal, Service } from '@angular/core';
import { HttpClient } from '@angular/common/http';
import { finalize, Observable, of, switchMap, tap } from 'rxjs';
import { ReportDefinition, ReportDefinitionInput, ReportPreview, ReportRecipientKind, ReportRecipientConfirmation, ReportRun } from '@models/analytics.types';

@Service()
export class ReportDefinitionsService {
    private readonly http = inject(HttpClient);

    readonly reports = signal<ReportDefinition[]>([]);
    readonly isLoading = signal(false);

    load() {
        this.isLoading.set(true);
        return this.readReports().pipe(
            tap((reports) => this.reports.set(reports)),
            finalize(() => this.isLoading.set(false))
        );
    }

    private readReports(): Observable<ReportDefinition[]> {
        // A completed edit can invalidate an older list response. Read again to include
        // reports we have not loaded yet, even if only a subscription changed.
        const snapshot = this.reports();
        return this.http.get<ReportDefinition[]>('/api/reports').pipe(switchMap((reports) => (this.reports() === snapshot ? of(reports) : this.readReports())));
    }

    create(definition: ReportDefinitionInput) {
        return this.http.post<ReportDefinition>('/api/reports', definition).pipe(tap((report) => this.reports.update((reports) => [report, ...reports])));
    }

    update(reportID: string, definition: Partial<Omit<ReportDefinitionInput, 'scope' | 'tenant_id'>> & { expected_updated_at?: string }) {
        return this.http.patch<ReportDefinition>(`/api/reports/${encodeURIComponent(reportID)}`, definition).pipe(tap((report) => this.reports.update((reports) => reports.map((item) => (item.id === report.id ? report : item)))));
    }

    delete(reportID: string) {
        return this.http.delete<void>(`/api/reports/${encodeURIComponent(reportID)}`).pipe(tap(() => this.reports.update((reports) => reports.filter((report) => report.id !== reportID))));
    }

    preview(definition: ReportDefinitionInput, reportID?: string, audience: ReportRecipientKind = 'member') {
        return this.http.post<ReportPreview>('/api/reports/preview', { definition, report_id: reportID, audience });
    }

    testSend(reportID: string) {
        return this.http.post<{ status: string; message_id: string; sent_at: string }>(`/api/reports/${encodeURIComponent(reportID)}/test-send`, {});
    }

    runs(reportID: string) {
        return this.http.get<ReportRun[]>(`/api/reports/${encodeURIComponent(reportID)}/runs`);
    }

    retry(runID: string) {
        return this.http.post<void>(`/api/report-runs/${encodeURIComponent(runID)}/retry`, {});
    }

    resubscribe(reportID: string, userID: string) {
        return this.http.post<void>(`/api/reports/${encodeURIComponent(reportID)}/resubscribe`, {}).pipe(
            tap(() => {
                this.reports.update((reports) =>
                    reports.map((report) =>
                        report.id === reportID
                            ? { ...report, recipients: report.recipients.map((recipient) => (recipient.kind === 'member' && recipient.user_id === userID ? { ...recipient, status: 'confirmed' as const, opted_out_at: undefined } : recipient)) }
                            : report
                    )
                );
            })
        );
    }

    resendConfirmation(reportID: string, recipientID: string, expectedUpdatedAt: string) {
        return this.http
            .post<void>(`/api/reports/${encodeURIComponent(reportID)}/recipients/${encodeURIComponent(recipientID)}/confirmation`, { expected_updated_at: expectedUpdatedAt })
            .pipe(
                tap(() =>
                    this.reports.update((reports) =>
                        reports.map((report) => {
                            if (report.id !== reportID || report.updated_at !== expectedUpdatedAt) return report;
                            // The accepted response has no expiry. Discard the old one until the list reloads.
                            const recipients = report.recipients.map((recipient) => (recipient.id === recipientID ? { ...recipient, invitation_state: 'sent' as const, confirmation_expires_at: undefined } : recipient));
                            return { ...report, recipients };
                        })
                    )
                )
            );
    }

    confirmation(token: string) {
        return this.http.get<ReportRecipientConfirmation>(`/api/report-recipient-confirmations/${encodeURIComponent(token)}`);
    }

    decideConfirmation(token: string, action: 'confirm' | 'decline') {
        return this.http.post<void>(`/api/report-recipient-confirmations/${encodeURIComponent(token)}`, { action });
    }
}
