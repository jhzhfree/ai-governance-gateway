import { useState } from 'react';
import './release.css';

const actions = {
  approve: '审批',
  drain: '摘流',
  activate: '激活',
  accept: '验收',
  restore: '放流',
  observe: '复核',
};
type Action = keyof typeof actions;
type Plan = {
  change: string;
  environment: string;
  requester: string;
  nodes: string[];
  sha256: string;
  soak_seconds: number;
};
type Receipt = {
  stage: string;
  node: string | null;
  action: Action;
  at: number;
  evidence: string;
  approver?: string;
  expires?: number;
};
type Snapshot = {
  plan: Plan;
  version: string;
  status: 'pending' | 'accepted' | 'observing';
  events: Receipt[];
  action: Action;
  node: string;
  ready_at: number;
  fingerprint: string;
};
const id = (s: unknown) => typeof s === 'string' && /^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,95}$/.test(s);
const date = (n: number) => new Date(n * 1000).toLocaleString('zh-CN');
function check(ok: unknown, message: string) {
  if (!ok) throw Error(message);
}
function validate(p: Plan) {
  check(Object.keys(p).length === 6, '计划字段不匹配。');
  check(p.nodes.length <= 1000, '工作区最多显示 1000 个节点。');
  check(
    [p.change, p.environment, p.requester].every(id) &&
      Array.isArray(p.nodes) &&
      p.nodes.every(id) &&
      p.nodes.length >= 2 &&
      new Set(p.nodes).size === p.nodes.length,
    '请填写有效编号和至少两个不同的节点。',
  );
  check(
    typeof p.sha256 === 'string' &&
      /^[a-f0-9]{64}$/.test(p.sha256) &&
      Number.isSafeInteger(p.soak_seconds) &&
      p.soak_seconds > 0,
    '请检查 SHA-256 和观察秒数。',
  );
}
async function read(file: File) {
  check(file.size <= 2 * 1024 * 1024, '记录不能超过 2 MB。');
  const s = JSON.parse(await file.text()) as Snapshot;
  const p = s.plan;
  validate(p);
  const bytes = new TextEncoder().encode(JSON.stringify(p, Object.keys(p).sort()));
  const hash = await crypto.subtle.digest('SHA-256', bytes);
  check(
    Array.from(new Uint8Array(hash), (x) => x.toString(16).padStart(2, '0')).join('') ===
      s.fingerprint,
    '计划指纹不一致。',
  );
  const expected: [string, string | null, Action][] = [['canary', null, 'approve']];
  function deploy(stage: string, node: string) {
    for (const a of ['drain', 'activate', 'accept', 'restore'] as const)
      expected.push([stage, node, a]);
  }
  deploy('canary', p.nodes[0]);
  expected.push(['promote', null, 'approve'], ['promote', p.nodes[0], 'observe']);
  for (const n of p.nodes.slice(1)) deploy('promote', n);
  for (const n of p.nodes) expected.push(['promote', n, 'observe']);
  const err = '记录状态与验收证据不一致。';
  check(
    id(s.version) &&
      Array.isArray(s.events) &&
      s.events.length > 0 &&
      s.events.length <= expected.length,
    err,
  );
  s.events.forEach((e, i) => {
    const [stage, node, action] = expected[i];
    check(
      e.stage === stage &&
        e.node === node &&
        e.action === action &&
        id(e.evidence) &&
        Number.isFinite(e.at),
      err,
    );
    if (action === 'approve')
      check(
        id(e.approver) &&
          e.approver !== p.requester &&
          Number.isSafeInteger(e.expires) &&
          Number(e.expires) > e.at,
        err,
      );
  });
  const count = s.events.length;
  if (count > 5 || s.status === 'observing')
    check(
      Number.isFinite(s.ready_at) &&
        s.ready_at >= s.events[4].at + p.soak_seconds &&
        (count === 5 || s.events[5].at >= s.ready_at),
      err,
    );
  if (s.status === 'pending') {
    check(
      [expected[count - 1], expected[count]].some(
        (x) => x && x[1] !== null && x[1] === s.node && x[2] === s.action,
      ),
      err,
    );
  } else {
    check(
      (s.status === 'accepted' && count === expected.length) ||
        (s.status === 'observing' && count === 5 && Number.isFinite(s.ready_at)),
      err,
    );
  }
  return s;
}

const controller = (import.meta as ImportMeta & { env: { VITE_RELEASE_ORIGIN?: string } }).env
  .VITE_RELEASE_ORIGIN;
export function ReleasePanel() {
  const [snapshot, setSnapshot] = useState<Snapshot>();
  const [error, setError] = useState('');
  const [busy, setBusy] = useState(false);
  const [filter, setFilter] = useState('');
  const s = snapshot;
  const restored = s?.events.filter((e) => e.action === 'restore').length ?? 0;
  return (
    <section className="panel fleet">
      <div className="eyebrow">发布管理 · 离线工作区</div>
      <h2>灰度发布与验收</h2>
      <p>计划与记录仅在本机处理。快照无法证明审批来源或实时服务状态，请与控制机核对。</p>
      {controller && /^https:\/\/[a-zA-Z0-9.-]+(:[0-9]+)?$/.test(controller) && (
        <a className="fleet-online" target="_blank" rel="noopener noreferrer" href={controller}>
          打开在线发布台 ↗ · 需要个人证书
        </a>
      )}
      <details>
        <summary>新建发布计划</summary>
        <form
          onSubmit={(e) => {
            e.preventDefault();
            const data = new FormData(e.currentTarget);
            const field = (name: string) => String(data.get(name)).trim();
            const plan = {
              change: field('change'),
              environment: field('environment'),
              requester: field('requester'),
              nodes: field('nodes').split(/[，,\s]+/),
              sha256: field('sha256'),
              soak_seconds: Number(field('soak_seconds')),
            };
            try {
              validate(plan);
              setError('');
              const a = document.createElement('a');
              a.download = plan.change + '.json';
              a.href = URL.createObjectURL(
                new Blob([JSON.stringify(plan, null, 2)], { type: 'application/json' }),
              );
              a.click();
              setTimeout(() => URL.revokeObjectURL(a.href), 1000);
            } catch (err) {
              setError(String(err));
            }
          }}
        >
          {Object.entries({
            change: '变更号',
            environment: '环境',
            requester: '申请人',
            soak_seconds: '观察秒数',
            nodes: '节点（逗号分隔，第一台灰度）',
            sha256: '制品 SHA-256',
          }).map(([k, label]) => (
            <label key={k}>
              {label}
              <input required name={k} defaultValue={k === 'soak_seconds' ? '600' : ''} />
            </label>
          ))}
          <button type="submit">下载计划 JSON</button>
        </form>
      </details>
      <label className="fleet-file">
        导入控制机记录
        <input
          type="file"
          accept=".json"
          disabled={busy}
          onChange={async (e) => {
            const file = e.target.files?.[0];
            if (!file) return;
            e.target.value = '';
            setBusy(true);
            setError('');
            setSnapshot(undefined);
            setFilter('');
            try {
              setSnapshot(await read(file));
            } catch (err) {
              setError(
                err instanceof Error && err.constructor === Error
                  ? err.message
                  : '无法解析记录，请使用 HTTPS 或 localhost 打开并检查文件格式。',
              );
            } finally {
              setBusy(false);
            }
          }}
        />
      </label>
      {error && <p role="alert">{error}</p>}
      {s && (
        <>
          <header>
            <strong>
              {s.plan.change} · {s.plan.environment} · {s.version}
            </strong>
            <p>
              申请人 {s.plan.requester} · 观察 {s.plan.soak_seconds} 秒
            </p>
            <small>SHA-256 {s.plan.sha256}</small>
          </header>
          <h3>
            {s.status === 'pending'
              ? '待核实'
              : s.status === 'accepted'
                ? '记录显示已验收'
                : '灰度观察中'}{' '}
            · 已放流 {restored} / {s.plan.nodes.length}
          </h3>
          <progress aria-label="放流进度" value={restored} max={s.plan.nodes.length} />
          {s.status === 'observing' && <p>最早扩大时间 {date(s.ready_at)}，需另行审批。</p>}
          {s.status === 'pending' && (
            <aside>
              {s.node} · {actions[s.action]} 结果待核实。暂停扩大发布，核对远端回执与流量。
            </aside>
          )}
          <div className="fleet-grid">
            {s.plan.nodes.map((n, i) => {
              const receipts = s.events.filter((e) => e.node === n);
              return (
                <article key={n}>
                  <small>{i === 0 ? '灰度' : '批次 ' + (i + 1)}</small>
                  <h3>{n}</h3>
                  {receipts.map((e) => actions[e.action]).join(' → ') || '暂无回执'}
                </article>
              );
            })}
          </div>
          <h3>审批与验收证据</h3>
          <select aria-label="筛选节点" value={filter} onChange={(e) => setFilter(e.target.value)}>
            <option value="">全部节点</option>
            {s.plan.nodes.map((n) => (
              <option key={n}>{n}</option>
            ))}
          </select>
          {s.events
            .filter((e) => !filter || !e.node || e.node === filter)
            .map((e, i) => (
              <div className="fleet-row" key={i}>
                <b>
                  {e.stage === 'canary' ? '灰度' : '扩大发布'} · {actions[e.action]}
                </b>
                <span>{e.node ?? e.approver}</span>
                <code>{e.evidence}</code>
                <small>
                  {date(e.at)}
                  {e.expires && ' · 有效至 ' + date(e.expires)}
                </small>
              </div>
            ))}
          <details>
            <summary>回退核对清单</summary>
            <ol>
              <li>确认审批和影响范围，摘流并核实实际版本。</li>
              <li>
                检查节点 .release-pending.json。存在未完成记录时，按手册第 125 章执行
                recover。已放流节点另行审批回退。
              </li>
              <li>复核登录、委托授权、越权拒绝和业务结果，再恢复流量并归档证据。</li>
            </ol>
          </details>
        </>
      )}
    </section>
  );
}
