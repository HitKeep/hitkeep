import { HttpClient, HttpParams } from '@angular/common/http';
import { inject, Service } from '@angular/core';

export interface ImportProviderDescriptor {
    key: string;
    name: string;
    accepted_extensions: string[];
    capabilities: string[];
}

export interface ImportUploadFileInput {
    filename: string;
    size_bytes: number;
    sha256?: string;
}

export interface ImportUploadFile {
    id: string;
    filename: string;
    size_bytes: number;
    bytes_received: number;
    sha256?: string;
    status: string;
}

export interface ImportUploadCreateResponse {
    import_id: string;
    provider: string;
    status: string;
    chunk_size: number;
    files: ImportUploadFile[];
}

export interface ImportChunkResponse {
    import_id: string;
    file_id: string;
    bytes_received: number;
    complete: boolean;
}

export interface ImportWarning {
    code: string;
    message: string;
    file?: string;
}

export interface ImportDatasetSummary {
    key: string;
    name: string;
    files: string[];
    rows_scanned: number;
    rows_accepted: number;
    rows_skipped: number;
    visitors?: number;
    visits?: number;
    pageviews?: number;
    events?: number;
}

export interface ImportEventCoverage {
    rows_scanned: number;
    rows_accepted: number;
    events: number;
    visitors: number;
    event_names: string[];
    property_keys: string[];
}

export interface ImportEventPropertyCoverage {
    attributed_rows: number;
    attributed_events: number;
    attributed_visitors: number;
    attributed_property_keys: string[];
    unattributed_rows: number;
    unattributed_events: number;
    unattributed_visitors: number;
    unattributed_property_keys: string[];
    unattributed_relationship?: string;
    unavailable_relationship_message?: string;
}

export interface ImportEventDimensionCoverage {
    available: string[];
    unavailable: string[];
    reason?: string;
}

export interface ImportOverlapSummary {
    policy: string;
    native_traffic_days: number;
    imported_traffic_days?: number;
    native_event_days: number;
    native_event_keys: number;
    estimated_skipped_rows: number;
    estimated_skipped_pageviews: number;
    estimated_skipped_events: number;
}

export interface ImportManifest {
    provider: string;
    source_hash: string;
    time_zone?: string;
    date_start?: string;
    date_end?: string;
    files: string[];
    ignored_files: string[];
    missing_files: string[];
    datasets: ImportDatasetSummary[];
    event_coverage: ImportEventCoverage;
    event_property_coverage: ImportEventPropertyCoverage;
    event_dimension_coverage: ImportEventDimensionCoverage;
    overlap: ImportOverlapSummary;
    warnings: ImportWarning[];
    rows_scanned: number;
    rows_accepted: number;
    rows_skipped: number;
}

export interface ImportJob {
    id: string;
    site_id: string;
    provider: string;
    status: string;
    source_hash?: string;
    bytes_total: number;
    bytes_received: number;
    rows_scanned: number;
    rows_imported: number;
    error?: string;
    manifest?: ImportManifest;
    files?: ImportUploadFile[];
    created_at: string;
    updated_at: string;
    validated_at?: string;
    started_at?: string;
    finished_at?: string;
}

export interface Ga4Views {
    time_zone: string;
    total_views: string;
    partial?: boolean;
    days: { date: string; views: string }[];
}

export interface ImportListResponse {
    imports: ImportJob[];
}

export interface Ga4OAuthStatus {
    configured: boolean;
    connected: boolean;
    expires_at?: string;
}

export interface Ga4PropertySummary {
    property_id: string;
    display_name: string;
    account_name: string;
}

export interface Ga4WebStream {
    stream_id: string;
    display_name: string;
    default_uri: string;
    host: string;
}

export interface Ga4PropertyDetails {
    property_id: string;
    display_name: string;
    time_zone: string;
    streams: Ga4WebStream[];
}

export interface Ga4OAuthImportRequest {
    property_id: string;
    host: string;
    from: string;
    to: string;
}

@Service()
export class ImportsService {
    private readonly http = inject(HttpClient);

    listImporters(siteId: string) {
        return this.http.get<ImportProviderDescriptor[]>(`/api/sites/${siteId}/importers`);
    }

    createUpload(siteId: string, provider: string, files: ImportUploadFileInput[]) {
        return this.http.post<ImportUploadCreateResponse>(`/api/sites/${siteId}/imports/${provider}/uploads`, { files });
    }

    uploadChunk(siteId: string, importId: string, fileId: string, offset: number, chunk: Blob) {
        const params = new HttpParams().set('offset', offset);
        return this.http.put<ImportChunkResponse>(`/api/sites/${siteId}/imports/uploads/${importId}/files/${fileId}/chunks`, chunk, { params });
    }

    validate(siteId: string, importId: string) {
        return this.http.post<ImportJob>(`/api/sites/${siteId}/imports/uploads/${importId}/validate`, {});
    }

    start(siteId: string, importId: string) {
        return this.http.post<ImportJob>(`/api/sites/${siteId}/imports/${importId}/start`, {});
    }

    get(siteId: string, importId: string) {
        return this.http.get<ImportJob>(`/api/sites/${siteId}/imports/${importId}`);
    }

    ga4Views(siteId: string, importId: string) {
        return this.http.get<Ga4Views>(`/api/sites/${siteId}/imports/${importId}/ga4-views`);
    }

    list(siteId: string) {
        return this.http.get<ImportListResponse>(`/api/sites/${siteId}/imports`);
    }

    delete(siteId: string, importId: string) {
        return this.http.delete<{ status: string }>(`/api/sites/${siteId}/imports/${importId}`);
    }

    ga4OAuthStatus(siteId: string) {
        return this.http.get<Ga4OAuthStatus>(`/api/sites/${siteId}/imports/ga4/oauth/status`, { cache: 'no-store', transferCache: false });
    }

    ga4OAuthConnect(siteId: string) {
        return this.http.post<{ auth_url: string }>(`/api/sites/${siteId}/imports/ga4/oauth/connect`, {}, { cache: 'no-store', transferCache: false });
    }

    ga4OAuthDisconnect(siteId: string) {
        return this.http.delete<{ connected: boolean }>(`/api/sites/${siteId}/imports/ga4/oauth`, { cache: 'no-store', transferCache: false });
    }

    ga4OAuthProperties(siteId: string) {
        return this.http.get<{ properties: Ga4PropertySummary[] }>(`/api/sites/${siteId}/imports/ga4/oauth/properties`, { cache: 'no-store', transferCache: false });
    }

    ga4OAuthPropertyDetails(siteId: string, propertyId: string) {
        return this.http.get<Ga4PropertyDetails>(`/api/sites/${siteId}/imports/ga4/oauth/properties/${encodeURIComponent(propertyId)}/streams`, { cache: 'no-store', transferCache: false });
    }

    ga4OAuthImport(siteId: string, payload: Ga4OAuthImportRequest) {
        return this.http.post<ImportJob>(`/api/sites/${siteId}/imports/ga4/oauth/import`, payload, { cache: 'no-store', transferCache: false });
    }
}
