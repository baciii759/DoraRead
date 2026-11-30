import type { ChatUsage } from '../cloud/ai';

const tokens = new Intl.NumberFormat('zh-CN');

export function cacheRate(usage?: ChatUsage): number | null {
  if (!usage || usage.inputTokens <= 0 || typeof usage.cachedTokens !== 'number') return null;
  return Math.min(100, Math.max(0, usage.cachedTokens / usage.inputTokens * 100));
}

export default function CacheUsage({ usage }: { usage?: ChatUsage }) {
  const rate = cacheRate(usage);
  if (rate === null || !usage) return null;
  const percent = rate.toFixed(1);
  return <span className="cache-usage" title={`前缀缓存 ${tokens.format(usage.cachedTokens || 0)} / 输入 ${tokens.format(usage.inputTokens)} Token`} aria-label={`前缀缓存命中率 ${percent}%`}>缓存 {percent}%</span>;
}
