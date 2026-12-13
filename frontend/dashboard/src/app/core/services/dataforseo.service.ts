import { HttpClient } from '@angular/common/http';
import { inject, Service } from '@angular/core';
import { map } from 'rxjs';

export interface DataForSEOStatus {
    team_id: string;
    available: boolean;
    connected: boolean;
    revision: string;
    last_checked_at: string | null;
}

interface Credentials {
    login: string;
    password: string;
}

interface ConnectionTest {
    team_id: string;
    revision: string;
    checked_at: string;
}

const options = { cache: 'no-store', redirect: 'error', transferCache: false } as const;

@Service()
export class DataForSEOService {
    private readonly http = inject(HttpClient);

    getStatus(teamId: string) {
        return this.http.get<DataForSEOStatus>(`${base(teamId)}/status`, options).pipe(map((result) => statusFor(teamId, result)));
    }

    test({ team_id, revision }: DataForSEOStatus, { login, password }: Credentials) {
        return this.http.post<ConnectionTest>(`${base(team_id)}/test`, { login, password, revision }, options).pipe(
            map((result) => {
                if (result?.team_id !== team_id || result.revision !== revision || !validTime(result.checked_at)) {
                    throw new Error('Invalid DataForSEO test response');
                }
                // A test verifies the draft only. Never update the saved connection from this response.
                return result.checked_at;
            })
        );
    }

    save({ team_id, revision }: DataForSEOStatus, { login, password }: Credentials) {
        return this.http.put<DataForSEOStatus>(base(team_id), { login, password, revision }, options).pipe(map((result) => statusFor(team_id, result, true)));
    }

    disconnect({ team_id, revision }: DataForSEOStatus) {
        return this.http.delete<DataForSEOStatus>(base(team_id), { ...options, params: { revision } }).pipe(map((result) => statusFor(team_id, result, false)));
    }
}

function base(teamId: string): string {
    return `/api/user/teams/${encodeURIComponent(teamId)}/integrations/dataforseo`;
}

function validTime(value: string | null): boolean {
    return typeof value === 'string' && /^\d{4}-\d\d-\d\dT\d\d:\d\d:\d\d(?:\.\d+)?(?:Z|[+-]\d\d:\d\d)$/i.test(value) && Number.isFinite(Date.parse(value));
}

function statusFor(teamId: string, result: DataForSEOStatus, expectedConnected?: boolean): DataForSEOStatus {
    const { team_id, available, connected, revision, last_checked_at } = result;
    if (
        team_id !== teamId ||
        typeof available !== 'boolean' ||
        typeof connected !== 'boolean' ||
        typeof revision !== 'string' ||
        !/^[\da-f]{8}-(?:[\da-f]{4}-){3}[\da-f]{12}$/i.test(revision) ||
        (expectedConnected !== undefined && connected !== expectedConnected) ||
        (connected ? !validTime(last_checked_at) : last_checked_at !== null)
    ) {
        throw new Error('Invalid DataForSEO status');
    }
    return { team_id, available, connected, revision, last_checked_at };
}
