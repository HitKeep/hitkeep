import { ChangeDetectionStrategy, Component, computed, input, model, signal } from '@angular/core';
import { TranslocoPipe } from '@jsverse/transloco';
import { TranslocoDecimalPipe } from '@jsverse/transloco-locale';
import { InputTextModule } from '@openng/optimus-ui/inputtext';
import { TagModule } from '@openng/optimus-ui/tag';
import { injectActiveLang } from '@core/i18n/active-lang';
import type { DataForSEOMarket, DataForSEOSelection } from '@services/dataforseo.service';

@Component({
    selector: 'app-dataforseo-markets',
    imports: [InputTextModule, TagModule, TranslocoPipe, TranslocoDecimalPipe],
    templateUrl: './dataforseo-markets.html',
    host: { class: 'mt-4 grid min-w-0 gap-2' },
    changeDetection: ChangeDetectionStrategy.OnPush
})
export class DataForSEOMarkets {
    readonly markets = input.required<DataForSEOMarket[]>();
    readonly domain = input<string>();
    readonly busy = input(false);
    readonly selection = model<DataForSEOSelection | null>(null);
    private readonly language = injectActiveLang();
    protected readonly query = signal('');

    private readonly rows = computed(() => {
        const locale = this.language();
        const names = new Intl.DisplayNames(locale, { type: 'language', fallback: 'none' });
        const english = new Intl.DisplayNames('en', { type: 'language', fallback: 'none' });
        const order = new Intl.Collator(locale);
        return this.markets()
            .map((market) => {
                const language = names.of(market.language_code);
                return {
                    market,
                    key: `${market.location_code}:${market.language_code}`,
                    region: market.location_name,
                    language,
                    code: market.language_code,
                    platforms: market.platforms,
                    place: searchable(market.location_name),
                    languages: [market.language_code, language ?? '', english.of(market.language_code) ?? ''].map(searchable)
                };
            })
            .sort((a, b) => order.compare(a.region, b.region) || order.compare(a.language ?? a.code, b.language ?? b.code) || order.compare(a.code, b.code));
    });

    protected readonly matches = computed(() => {
        const query = searchable(this.query());
        const rows = this.rows();
        if (!query) return rows;
        // A whole name such as "French Polynesia" takes priority over a pair.
        const exact = rows.filter(({ place, languages }) => place === query || languages.includes(query));
        if (exact.length) return exact;

        // A recognized place consumes its entire phrase, even when the requested
        // language is missing. "Germany" cannot also satisfy "German".
        const places = rows.filter(({ place }) => query.startsWith(place + ' ') || query.endsWith(' ' + place));
        if (places.length) {
            const languageQuery = (place: string) => (query.startsWith(place + ' ') ? query.slice(place.length + 1) : query.slice(0, -place.length - 1));
            const pairs = places.filter(({ place, languages }) => languages.includes(languageQuery(place)));
            return pairs.length ? pairs : places.filter(({ place, languages }) => matchesLanguage(languages, languageQuery(place)));
        }

        const words = query.split(' ');
        return rows.filter(({ place, languages }) => {
            if (place.includes(query) || languages.some((name) => name.includes(query))) return true;
            const inPlace = (word: string) => place.includes(word);
            const inLanguage = (word: string) => matchesLanguage(languages, word);
            return words.some(inPlace) && words.some(inLanguage) && words.every((word) => inPlace(word) || inLanguage(word));
        });
    });
}

function matchesLanguage(languages: string[], query: string): boolean {
    // A code like "es" must not match a substring of "inglés".
    return /^[a-z]{2}(-[a-z]{2})?$/.test(query) ? languages.includes(query) : languages.some((name) => name.includes(query));
}

function searchable(text: string): string {
    return text.trim().normalize('NFD').replace(/\p{M}/gu, '').replace(/\s+/g, ' ').toLowerCase();
}
