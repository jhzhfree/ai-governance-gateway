export const bounds = [100, 500, 1000, 5000, 30000, 120000];

export function latency(requests: number, buckets: number[]) {
  if (
    !Number.isSafeInteger(requests) ||
    requests <= 0 ||
    buckets.length !== bounds.length ||
    buckets.some(
      (n, i) => !Number.isSafeInteger(n) || n < 0 || n > requests || (i > 0 && n < buckets[i - 1]),
    )
  )
    return null;
  const rank = requests - Math.floor(requests / 20);
  const segments = [...buckets, requests].map((n, i) => ({
    count: n - (i ? buckets[i - 1] : 0),
    label:
      i === 0
        ? '≤100 ms'
        : i === bounds.length
          ? '>120 s'
          : i === 1
            ? '100–500 ms'
            : i === 2
              ? '500–1000 ms'
              : bounds[i - 1] / 1000 + '–' + bounds[i] / 1000 + ' s',
  }));
  const index = buckets.findIndex((n) => n >= rank);
  return { segments, p95: segments[index < 0 ? bounds.length : index].label };
}
