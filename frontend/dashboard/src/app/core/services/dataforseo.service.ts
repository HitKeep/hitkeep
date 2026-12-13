import { HttpClient } from '@angular/common/http';
import { inject, Service } from '@angular/core';
import { map } from 'rxjs';
import type { Site } from '@models/analytics.types';

export interface DataForSEOStatus {
    team_id: string;
    available: boolean;
    connected: boolean;
    revision: string;
    last_checked_at: string | null;
}

export interface DataForSEOMarket {
    location_code: number;
    location_name: string;
    language_code: string;
    platforms: ('google' | 'chat_gpt')[];
}

export interface DataForSEOSelection {
    market: DataForSEOMarket;
    platform: DataForSEOMarket['platforms'][number];
}

export interface DataForSEOCitations {
    no_data: boolean;
    mentions: number | null;
    ai_search_volume: number | null;
    cost_usd: number;
}

interface MarketResponse {
    team_id: string;
    revision: string;
    markets: DataForSEOMarket[];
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

    loadMarkets({ team_id, revision }: DataForSEOStatus) {
        return this.http.post<MarketResponse>(`${base(team_id)}/markets`, { revision }, options).pipe(
            map((result) => {
                if (result?.team_id !== team_id || result.revision !== revision || !Array.isArray(result.markets) || !result.markets.length) {
                    throw new Error('Invalid DataForSEO market response');
                }
                const seen = new Set<string>();
                return result.markets.map(({ location_code, location_name, language_code, platforms }) => {
                    const key = `${location_code}:${language_code}`;
                    if (
                        seen.has(key) ||
                        !Number.isInteger(location_code) ||
                        location_code < 1 ||
                        location_code > 2147483647 ||
                        typeof location_name !== 'string' ||
                        !location_name.trim() ||
                        [...location_name].length > 80 ||
                        typeof language_code !== 'string' ||
                        !/^[a-z]{2}(-[A-Z]{2})?$/.test(language_code) ||
                        !Array.isArray(platforms) ||
                        !platforms.length ||
                        platforms.some((platform) => platform !== 'google' && platform !== 'chat_gpt') ||
                        new Set(platforms).size !== platforms.length
                    ) {
                        throw new Error('Invalid DataForSEO market');
                    }
                    seen.add(key);
                    return { location_code, location_name, language_code, platforms };
                });
            })
        );
    }

    checkCitations({ team_id, revision }: DataForSEOStatus, { id: site_id, domain }: Pick<Site, 'id' | 'domain'>, { market, platform }: DataForSEOSelection) {
        const { location_code, language_code } = market;
        const target = { revision, site_id, domain, location_code, language_code, platform };
        const body = { ...target, confirm_paid: true, request_id: crypto.randomUUID() };
        return this.http.post<DataForSEOCitations & typeof target & { team_id: string }>(`${base(team_id)}/citations`, body, options).pipe(
            map((result) => {
                if (
                    result?.team_id !== team_id ||
                    result.revision !== revision ||
                    result.site_id !== site_id ||
                    result.domain !== domain ||
                    result.location_code !== location_code ||
                    result.language_code !== language_code ||
                    result.platform !== platform ||
                    typeof result.no_data !== 'boolean' ||
                    (result.no_data
                        ? result.mentions !== null || result.ai_search_volume !== null
                        : result.mentions === null || !Number.isSafeInteger(result.mentions) || result.mentions < 0 || result.ai_search_volume === null || !Number.isSafeInteger(result.ai_search_volume) || result.ai_search_volume < 0) ||
                    !Number.isFinite(result.cost_usd) ||
                    result.cost_usd < 0
                ) {
                    throw new Error('Invalid DataForSEO citations response');
                }
                return { no_data: result.no_data, mentions: result.mentions, ai_search_volume: result.ai_search_volume, cost_usd: result.cost_usd };
            })
        );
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
