import { useState } from 'react';
import type { Runtime } from '../../api';

const labels = { completed: '完成', failed: '失败', canceled: '取消', unfinished: '未结束' };
type Hour = Runtime['execution_hours'][number];
type Outcome = keyof typeof labels;
const outcomes = Object.keys(labels) as Outcome[];
const stamp = (h: Hour) => new Date(h.start).toISOString().slice(5, 13).replace('T', ' ') + ':00';

export function ExecutionTrend({
  hours,
  inspect,
}: {
  hours: Hour[];
  inspect: (outcome: string) => void;
}) {
  const [metric, setMetric] = useState<Outcome>('failed');
  const [selected, setSelected] = useState('');
  if (!hours?.length) return null;
  const current = hours.find((h) => h.start === selected) ?? hours[hours.length - 1];
  const peak = Math.max(1, ...hours.map((h) => h[metric]));
  return (
    <section className="execution-trend" aria-label="跨实例执行趋势">
      <div className="trend-title">
        <strong>跨实例执行趋势</strong>
        <span>按入账时间 · UTC · 当前小时尚未结束</span>
      </div>
      <div className="trend-switch">
        {outcomes.map((k) => (
          <button type="button" key={k} aria-pressed={metric === k} onClick={() => setMetric(k)}>
            {labels[k]} <b>{hours.reduce((sum, h) => sum + h[k], 0)}</b>
          </button>
        ))}
      </div>
      <div className="trend-bars" data-outcome={metric}>
        {hours.map((h) => (
          <button
            type="button"
            aria-label={stamp(h) + ' ' + labels[metric] + ' ' + h[metric] + ' 次'}
            aria-pressed={current.start === h.start}
            key={h.start}
            onClick={() => setSelected(h.start)}
            title={stamp(h) + ' · ' + labels[metric] + ' ' + h[metric]}
          >
            <span
              style={{ height: h[metric] ? 'max(3px, ' + (100 * h[metric]) / peak + '%)' : '0' }}
            />
          </button>
        ))}
      </div>
      <div className="trend-axis">
        <span>{stamp(hours[0])}</span>
        <span>{stamp(hours[hours.length - 1])}</span>
      </div>
      <div className="trend-detail" aria-live="polite">
        <b>{stamp(current)} UTC</b>
        {outcomes.map((k) => (
          <span key={k}>
            {labels[k]} {current[k]}
          </span>
        ))}
      </div>
      <div className="trend-title">
        <span>仅统计有执行记录的请求。账本按结果筛选，覆盖全部时段。</span>
        <button type="button" onClick={() => inspect(metric)}>
          查看{labels[metric]}记录 →
        </button>
      </div>
    </section>
  );
}
