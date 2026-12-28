import type { CostReport } from '../../api';

type Row = Pick<
  CostReport['rows'][number],
  'currency' | 'provider' | 'model' | 'settled_amount' | 'estimated_amount' | 'open_reserved'
>;
type Amounts = { settled: bigint; estimated: bigint; held: bigint };
function empty() {
  return { settled: 0n, estimated: 0n, held: 0n };
}

export function breakdown(rows: Row[], dimension: 'provider' | 'model') {
  const currencies = new Map<string, { total: Amounts; groups: Map<string | null, Amounts> }>();
  for (const row of rows) {
    const bucket = currencies.get(row.currency) ?? {
      total: empty(),
      groups: new Map<string | null, Amounts>(),
    };
    currencies.set(row.currency, bucket);
    const key = row[dimension];
    const item = bucket.groups.get(key) ?? empty();
    bucket.groups.set(key, item);
    for (const target of [bucket.total, item]) {
      target.settled += BigInt(row.settled_amount);
      target.estimated += BigInt(row.estimated_amount);
      target.held += BigInt(row.open_reserved);
    }
  }
  return Array.from(currencies, ([currency, { total, groups }]) => ({
    currency,
    total,
    items: Array.from(groups, ([name, value]) => ({
      name,
      ...value,
      basisPoints:
        total.settled === 0n
          ? null
          : Number((value.settled * 10000n + total.settled / 2n) / total.settled),
    })).sort((a, b) =>
      a.settled === b.settled
        ? (a.name ?? '').localeCompare(b.name ?? '')
        : a.settled > b.settled
          ? -1
          : 1,
    ),
  }));
}
