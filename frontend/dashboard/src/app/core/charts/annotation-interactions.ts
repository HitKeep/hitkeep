import type { ECharts } from 'echarts/core';

export type AnnotationMarkerKind = 'line' | 'area';

export function bindAnnotationInteractions(chart: ECharts, onOpen: (kind: AnnotationMarkerKind, index: number) => void): () => void {
    const onClick = ({ componentType, dataIndex }: { componentType?: string; dataIndex?: number }) => {
        if (typeof dataIndex !== 'number') return;
        if (componentType === 'markLine') onOpen('line', dataIndex);
        if (componentType === 'markArea') onOpen('area', dataIndex);
    };
    chart.on('click', onClick);
    return () => {
        if (!chart.isDisposed()) chart.off('click', onClick);
    };
}
