import { CompactDurationPipe } from './compact-duration.pipe';
import { formatCompactDuration, formatDurationInterval, localeForLanguage } from './duration-format';

describe('duration-format', () => {
    it('maps Dutch to the Netherlands locale', () => {
        expect(localeForLanguage('nl')).toBe('nl-NL');
    });

    it('maps Portuguese to the Brazilian Portuguese locale', () => {
        expect(localeForLanguage('pt')).toBe('pt-BR');
    });

    it('formats Dutch duration labels through Intl', () => {
        expect(formatDurationInterval(120, 'nl', 'short')).toContain('min');
    });
});

describe('formatCompactDuration', () => {
    it.each([
        [-1, '0s'],
        [0, '0s'],
        [0.9, '0s'],
        [41.6, '42s'],
        [59.9, '1m'],
        [120, '2m'],
        [135, '2m 15s'],
        [3600, '1h'],
        [4089, '1h 8m']
    ])('formats %s seconds as %s', (seconds, expected) => {
        expect(formatCompactDuration(seconds, 'en')).toBe(expected);
    });

    it('uses the locale’s narrow unit labels', () => {
        const hours = new Intl.NumberFormat('de-DE', { style: 'unit', unit: 'hour', unitDisplay: 'narrow' }).format(1);
        const minutes = new Intl.NumberFormat('de-DE', { style: 'unit', unit: 'minute', unitDisplay: 'narrow' }).format(8);
        expect(formatCompactDuration(4080, 'de')).toBe(`${hours} ${minutes}`);
    });
});

describe('CompactDurationPipe', () => {
    it('renders em dash for nullish values and delegates numbers to formatCompactDuration', () => {
        const pipe = new CompactDurationPipe();
        expect(pipe.transform(null, 'en')).toBe('—');
        expect(pipe.transform(undefined, 'en')).toBe('—');
        expect(pipe.transform(135, 'en')).toBe('2m 15s');
    });
});
