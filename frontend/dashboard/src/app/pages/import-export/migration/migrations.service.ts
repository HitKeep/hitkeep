import { DOCUMENT } from '@angular/common';
import { HttpClient } from '@angular/common/http';
import { Service, computed, inject } from '@angular/core';
import { EMPTY, expand, map, Observable, of, throwError } from 'rxjs';
import { browserAppUrl } from '@core/interceptors/base-path.interceptor';
import { AccessService } from '@services/access.service';
import { TeamService } from '@services/team.service';

export interface MigrationSite {
    id: string;
    domain: string;
    rows: number;
    first_day?: string;
    last_day?: string;
    status: 'ready' | 'exists' | 'retention' | 'completed' | 'failed';
    new_site_id?: string;
}

export interface MigrationJob {
    id: string;
    direction: 'export' | 'import';
    status: 'uploading' | 'validating' | 'review' | 'running' | 'ready' | 'completed' | 'partial' | 'failed' | 'expired';
    sites: MigrationSite[];
    created_at: string;
    expires_at: string;
    size_bytes: number;
    received_bytes: number;
    error?: string;
}

export interface MigrationDirectory {
    jobs: MigrationJob[];
    sites: MigrationSite[];
    max_sites: number;
    retention_days: number;
}

function path(team: string, job?: string): string {
    const root = '/api/user/teams/' + encodeURIComponent(team) + '/migrations';
    return job ? root + '/' + encodeURIComponent(job) : root;
}

@Service()
export class MigrationsService {
    private readonly http = inject(HttpClient);
    private readonly document = inject(DOCUMENT);
    private readonly teams = inject(TeamService);
    private readonly access = inject(AccessService);

    readonly team = computed(() => {
        const team = this.teams.activeTeam();
        const permissions = this.access.context();
        if (this.teams.isSwitching() || team?.role !== 'owner' || permissions?.active_team_id !== team.id || permissions.active_team_role !== 'owner') return null;
        return team;
    });

    list(team: string) {
        return this.http.get<MigrationDirectory>(path(team));
    }

    get(team: string, id: string) {
        return this.http.get<MigrationJob>(path(team, id));
    }

    createArchive(team: string, siteIds: string[]) {
        return this.http.post<MigrationJob>(path(team), { direction: 'export', site_ids: siteIds });
    }

    upload(team: string, file: File, existing?: MigrationJob): Observable<MigrationJob> {
        // A resumed upload must replay the prefix so the server can verify
        // that the user selected the same file, even after a lost response.
        let offset = 0;
        const create = existing ? of(existing) : this.http.post<MigrationJob>(path(team), { direction: 'import', size_bytes: file.size });
        return create.pipe(
            expand((job): Observable<MigrationJob> => {
                if (job.status !== 'uploading') return EMPTY;

                if (offset === file.size) return this.http.post<MigrationJob>(path(team, job.id) + '/validate', {});
                const end = Math.min(offset + 8 * 1024 * 1024, offset < job.received_bytes ? job.received_bytes : file.size);
                const chunk = file.slice(offset, end, 'application/octet-stream');
                if (!chunk.size || offset < 0 || file.size !== job.size_bytes) return throwError(() => new Error('invalid_upload'));
                return this.http.put<MigrationJob>(path(team, job.id) + '/chunks', chunk, { params: { offset } }).pipe(
                    // The server owns the offset. Never advance on a lost or partial acknowledgement.
                    map((next) => {
                        if (next.id !== job.id || next.received_bytes < offset + chunk.size || next.received_bytes > file.size) throw new Error('invalid_offset');
                        offset += chunk.size;
                        return next;
                    })
                );
            }, 1)
        );
    }

    start(team: string, id: string, siteIds: string[]) {
        return this.http.post<MigrationJob>(path(team, id) + '/start', { site_ids: siteIds });
    }

    discard(team: string, id: string) {
        return this.http.delete<void>(path(team, id));
    }

    download(team: string, id: string) {
        return browserAppUrl(this.document, path(team, id) + '/download');
    }
}
