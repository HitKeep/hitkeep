import { Pipe, PipeTransform } from '@angular/core';
import { formatCompactDuration } from './duration-format';

@Pipe({ name: 'compactDuration' })
export class CompactDurationPipe implements PipeTransform {
    transform(seconds: number | null | undefined, language: string): string {
        return seconds == null ? '—' : formatCompactDuration(seconds, language);
    }
}
