import { useState } from 'react';
import type { CostReport } from '../../api';
import { breakdown } from './costSummary';

export function CostBreakdown({ rows }: Pick<CostReport, 'rows'>) {
  const [dimension, setDimension] = useState<'provider' | 'model'>('provider');
  const [expanded, setExpanded] = useState(false);
  if (!rows.length) return null;
  const buckets = breakdown(rows, dimension);
  return (
    <section aria-label="成本构成" className="cost-breakdown">
      <div className="panel-heading">
        <h3>成本构成</h3>
        <label>
          分析维度{' '}
          <select
            value={dimension}
            onChange={(e) => {
              setDimension(e.target.value === 'provider' ? 'provider' : 'model');
              setExpanded(false);
            }}
          >
            <option value="provider">按供应商</option>
            <option value="model">按模型</option>
          </select>
        </label>
      </div>
      <p>按已结算金额降序排列，占比以同币种全部已结算金额为基数。金额沿用账本单位。</p>
      {buckets.map(({ currency, total, items }) => (
        <div key={currency}>
          <h4>
            {currency} · 共 {items.length} 组
          </h4>
          <div
            className="table-scroll"
            role="region"
            aria-label={currency + ' 成本排名'}
            tabIndex={0}
          >
            <table>
              <thead>
                <tr>
                  <th>{dimension === 'provider' ? '供应商' : '模型'}</th>
                  <th>已结算</th>
                  <th>结算占比</th>
                  <th>估算终结</th>
                  <th>开放占额</th>
                </tr>
              </thead>
              <tbody>
                {items.slice(0, expanded ? items.length : 5).map((item) => (
                  <tr key={JSON.stringify(item.name)}>
                    <th scope="row">{item.name ?? '未知归属'}</th>
                    <td>{item.settled.toString()}</td>
                    <td>
                      {item.basisPoints === null ? (
                        '—'
                      ) : (
                        <span className="cost-share">
                          <span aria-hidden="true">
                            <i style={{ width: item.basisPoints / 100 + '%' }} />
                          </span>
                          {(item.basisPoints / 100).toFixed(2)}%
                        </span>
                      )}
                    </td>
                    <td>{item.estimated.toString()}</td>
                    <td>{item.held.toString()}</td>
                  </tr>
                ))}
              </tbody>
              <tfoot>
                <tr>
                  <th scope="row">全部合计</th>
                  <td>{total.settled.toString()}</td>
                  <td>—</td>
                  <td>{total.estimated.toString()}</td>
                  <td>{total.held.toString()}</td>
                </tr>
              </tfoot>
            </table>
          </div>
        </div>
      ))}
      {buckets.some((b) => b.items.length > 5) && (
        <button type="button" aria-expanded={expanded} onClick={() => setExpanded(!expanded)}>
          {expanded ? '仅看前五名' : '展开全部排名'}
        </button>
      )}
    </section>
  );
}
