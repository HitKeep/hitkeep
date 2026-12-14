export type ReportFileFormat = 'csv' | 'tsv';
export type ReportCell = string | number | boolean | null | undefined;

/** Quoting also protects embedded tabs, newlines and double quotes in TSV. */
export function csvCell(value: ReportCell): string {
    const text = String(value ?? '');
    // Keep measured numbers numeric. Escape untrusted text even after leading whitespace.
    const safe = typeof value === 'string' && /^[\p{Z}\p{C}]*[-+=@＝＋－＠\t\r\n]/u.test(text) ? `'${text}` : text;
    return `"${safe.replace(/"/g, '""')}"`;
}

export function downloadReport(filename: string, format: ReportFileFormat, rows: readonly (readonly ReportCell[])[]): void {
    const tab = format === 'tsv';
    const type = tab ? 'text/tab-separated-values;charset=utf-8' : 'text/csv;charset=utf-8';
    const text = rows.map((row) => row.map(csvCell).join(tab ? '\t' : ',')).join('\r\n');
    const url = URL.createObjectURL(new Blob(['\uFEFF', text], { type }));
    try {
        const link = document.createElement('a');
        link.href = url;
        link.download = `${filename}.${format}`;
        link.click();
    } finally {
        URL.revokeObjectURL(url);
    }
}
