import { ChangeDetectionStrategy, Component, computed, input, linkedSignal, model } from '@angular/core';
import { FormsModule } from '@angular/forms';
import { TranslocoPipe } from '@jsverse/transloco';
import { SelectModule } from '@openng/optimus-ui/select';
import { TagModule } from '@openng/optimus-ui/tag';
import { injectActiveLang } from '@core/i18n/active-lang';
import type { DataForSEOMarket, DataForSEOSelection } from '@services/dataforseo.service';

export interface DataForSEOMarketOption {
    key: string;
    market: DataForSEOMarket;
    label: string;
    region: string;
    language: string | undefined;
    code: string;
    platforms: DataForSEOMarket['platforms'];
    searchText: string;
}

@Component({
    selector: 'app-dataforseo-markets',
    imports: [FormsModule, SelectModule, TagModule, TranslocoPipe],
    templateUrl: './dataforseo-markets.html',
    host: { class: 'grid min-w-0 gap-4' },
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class DataForSEOMarkets {
    readonly markets = input.required<DataForSEOMarket[]>();
    readonly domain = input<string>();
    readonly busy = input(false);
    readonly selection = model<DataForSEOSelection | null>(null);
    private readonly language = injectActiveLang();

    protected readonly options = computed<DataForSEOMarketOption[]>(() => {
        const locale = this.language();
        const names = new Intl.DisplayNames(locale, { type: 'language', fallback: 'none' });
        const english = new Intl.DisplayNames('en', { type: 'language', fallback: 'none' });
        const order = new Intl.Collator(locale);
        return this.markets()
            .map((market) => {
                const language = names.of(market.language_code);
                const englishName = english.of(market.language_code);
                const label = language ? `${market.location_name} — ${language} (${market.language_code})` : `${market.location_name} (${market.language_code})`;
                return {
                    key: marketKey(market),
                    market,
                    label,
                    region: market.location_name,
                    language,
                    code: market.language_code,
                    platforms: market.platforms,
                    searchText: [market.location_name, language ?? '', englishName ?? '', market.language_code].filter(Boolean).join(' ')
                };
            })
            .sort((a, b) => order.compare(a.region, b.region) || order.compare(a.language ?? a.code, b.language ?? b.code) || order.compare(a.code, b.code));
    });

    protected readonly selectedKey = linkedSignal({
        source: () => ({ markets: this.markets(), selection: this.selection() }),
        computation: ({ markets, selection }): string | null => {
            if (selection && markets.includes(selection.market)) return marketKey(selection.market);
            return null;
        }
    });

    protected readonly activeMarket = computed(() => {
        const key = this.selectedKey();
        return key ? (this.options().find((option) => option.key === key) ?? null) : null;
    });

    protected selectMarket(key: string | null): void {
        this.selectedKey.set(key);
        const option = key ? (this.options().find((item) => item.key === key) ?? null) : null;
        if (!option || !this.domain()) {
            this.selection.set(null);
            return;
        }
        const currentPlatform = this.selection()?.platform;
        const platform = currentPlatform && option.platforms.includes(currentPlatform) ? currentPlatform : option.platforms[0];
        this.selection.set({ market: option.market, platform });
    }

    protected selectPlatform(platform: DataForSEOMarket['platforms'][number]): void {
        const option = this.activeMarket();
        if (!option || !this.domain() || !option.platforms.includes(platform)) return;
        this.selection.set({ market: option.market, platform });
    }
}

export function marketKey(market: Pick<DataForSEOMarket, 'location_code' | 'language_code'>): string {
    return `${market.location_code}:${market.language_code}`;
}
