import type { Runtime } from '../../api';
import { latency } from './latency';

function focusSection(id: string) {
  const target = document.getElementById(id);
  target?.focus({ preventScroll: true });
  target?.scrollIntoView({ block: 'center' });
}

export function OperationsOverview({
  data,
  showIssues,
}: {
  data: Runtime;
  showIssues: () => void;
}) {
  const metrics = data.instance?.tracked ? data.instance.counters : null;
  const timing = metrics && latency(metrics.requests, metrics.buckets);
  const interrupted = data.models.filter(
    (m) => m.state === 'open' || m.state === 'half_open',
  ).length;
  const warning = data.models.filter((m) => m.state === 'closed' && m.failures > 0).length;
  const errors = metrics?.requests
    ? ((metrics.server_errors / metrics.requests) * 100).toFixed(1) + '%'
    : '—';
  return (
    <section className="ops-overview" aria-label="项目运营驾驶舱">
      <div className="ops-title">
        <strong>项目运营驾驶舱</strong>
        <span>快照 {new Date(data.observed_at).toLocaleString()}</span>
      </div>
      <div className="ops-cards">
        <div>
          <span>异常路由 · 全部授权</span>
          <strong>
            {warning + interrupted} <small>/ {data.models.length}</small>
          </strong>
          <button
            type="button"
            onClick={() => {
              showIssues();
              focusSection('runtime-routes');
            }}
          >
            定位异常路由 →
          </button>
        </div>
        <div>
          <span>开放占额 · 全周期</span>
          <strong>
            {data.open_holds} <small>笔</small>
          </strong>
          <button type="button" onClick={() => focusSection('runtime-recovery')}>
            执行与预算核查 →
          </button>
        </div>
        <div>
          <span>HTTP 5xx · 当前实例</span>
          <strong>{errors}</strong>
          <button type="button" onClick={() => focusSection('runtime-http')}>
            查看请求统计 →
          </button>
        </div>
        <div>
          <span>P95 耗时 · 当前实例</span>
          <strong>{timing?.p95 ?? '—'}</strong>
          <span>{metrics ? metrics.requests + ' 次请求' : '暂无实例数据'}</span>
        </div>
      </div>
      {timing && metrics && (
        <div className="ops-latency">
          <b>请求耗时分布</b> · 实例启动以来，各区间左开右闭
          <ol>
            {timing.segments.map((s) => (
              <li key={s.label}>
                <span>{s.label}</span>
                <span aria-hidden="true">
                  <i style={{ width: (100 * s.count) / metrics.requests + '%' }} />
                </span>
                <b>{s.count}</b>
              </li>
            ))}
          </ol>
        </div>
      )}
      <div className="ops-guidance">
        {interrupted > 0
          ? '存在暂停或探测中的路由，请核对供应商状态，避免重放在途请求。'
          : warning > 0
            ? '发现连续故障，请检查上游配额和网络。'
            : '暂无已记录的路由异常。'}
        {data.unfinished_executions > 0 && ' 存在未结束的执行，请按请求编号核对账本。'}
      </div>
    </section>
  );
}
