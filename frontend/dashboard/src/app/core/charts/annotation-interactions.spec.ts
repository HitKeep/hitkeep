import type { ECharts } from 'echarts/core';
import { vi } from 'vitest';
import { bindAnnotationInteractions } from '@core/charts/annotation-interactions';

describe('bindAnnotationInteractions', () => {
    it('only opens existing annotations and releases the click listener on teardown', () => {
        const chart = { on: vi.fn(), off: vi.fn(), isDisposed: () => false };
        const open = vi.fn();
        const dispose = bindAnnotationInteractions(chart as unknown as ECharts, open);
        expect(chart.on).toHaveBeenCalledExactlyOnceWith('click', expect.any(Function));
        const click = chart.on.mock.calls[0][1];
        click({ componentType: 'series', dataIndex: 0 });
        click({ componentType: 'markLine' });
        expect(open).not.toHaveBeenCalled();
        click({ componentType: 'markLine', dataIndex: 0 });
        click({ componentType: 'markArea', dataIndex: 3 });
        expect(open.mock.calls).toEqual([
            ['line', 0],
            ['area', 3]
        ]);
        dispose();
        expect(chart.off).toHaveBeenCalledExactlyOnceWith('click', click);
    });
});
