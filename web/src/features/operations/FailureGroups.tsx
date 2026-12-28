import type { Runtime } from '../../api';

export function diagnosis(code: string, status: number | null) {
  if (code === 'upstream_rejected') {
    if (status === 429) return '核对上游配额和并发限制。';
    if (status === 401 || status === 403) return '核对上游凭证、账户和模型授权。';
    if (status && status >= 500) return '检查上游服务状态和路由熔断记录。';
    return '核对模型参数及上游响应状态。';
  }
  if (code.startsWith('guardrails_') || code.startsWith('keyword_'))
    return '检查护栏策略和检测服务。';
  if (code === 'settlement_failed' || code === 'upstream_usage_invalid')
    return '核对原始用量、预算占额和账单。';
  if (code === 'upstream_stream_incomplete' || code === 'upstream_response_incomplete')
    return '检查响应是否中断及用量是否完整。';
  if (code === 'upstream_timeout' || code === 'upstream_unavailable')
    return '检查上游连通性和超时配置。';
  return '按请求编号核对执行记录和账本。';
}

export function FailureGroups({
  data,
  inspect,
}: {
  data: Runtime;
  inspect: (outcome: string, request?: string) => void;
}) {
  const groups = data.failures;
  if (!groups?.length) return null;
  const total = data.execution_hours.reduce((n, h) => n + h.failed, 0);
  return (
    <section className="execution-trend" aria-label="失败原因分析">
      <div className="trend-title">
        <strong>失败原因分析</strong>
        <span>同一入账窗口 · 共 {total} 次失败 · 最多展示 8 组</span>
      </div>
      <p>按供应商、错误码和上游 HTTP 状态汇总。以下为排查建议，未核账前请勿重发。</p>
      {groups.map((g) => (
        <div className="failure-group" key={g.request_id}>
          <div>
            <b>
              {g.provider} · {g.count} 次
            </b>{' '}
            · {g.status === null ? '无上游状态' : 'HTTP ' + g.status}
            <br />
            <code>{g.code}</code>
          </div>
          <div>
            {diagnosis(g.code, g.status)}
            <br />
            最近入账 {new Date(g.latest).toLocaleString()}
          </div>
          <button type="button" onClick={() => inspect('failed', g.request_id)}>
            核查最近请求 →
          </button>
        </div>
      ))}
    </section>
  );
}
