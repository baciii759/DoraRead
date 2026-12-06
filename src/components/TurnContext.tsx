import { useEffect, useRef, useState } from 'react';
import { ExternalLink, Loader2, RefreshCw } from 'lucide-react';
import { turnContexts, type TraceObservation, type TurnContexts } from '../cloud/context';
import { doraread } from '../platform';

interface Props { path: string; sessionId?: string; turnId: string; traceId?: string }
const pretty = (value: unknown) => typeof value === 'string' ? value : JSON.stringify(value, null, 2);
function attribute(call: TraceObservation, key: string): unknown {
  const value = call.attributes?.[key];
  if (typeof value === 'string') { try { return JSON.parse(value); } catch { return value; } }
  return value;
}
export default function TurnContext({ path, sessionId, turnId, traceId }: Props) {
  const waiting = useRef(0);
  useEffect(() => { waiting.current = 0; }, [turnId]);
  const [value, setValue] = useState<TurnContexts | null>(null), [loading, setLoading] = useState(true), [error, setError] = useState('');
  const [retry, setRetry] = useState(0), [selected, setSelected] = useState(''), [onlyErrors, setOnlyErrors] = useState(false);
  useEffect(() => {
    let active = true; let timer: ReturnType<typeof setTimeout> | undefined; setLoading(true); setError('');
    void turnContexts(path, sessionId, turnId).then(result => {
      if (!active) return; setValue(result);
      if (traceId && !result.traces.length && waiting.current < 3) { waiting.current++; timer = setTimeout(() => setRetry(value => value + 1), 1000); }
      const calls = result.traces.flatMap(trace => trace.entries);
      const provider = calls.filter(call => (attribute(call, 'doraeval.call.request') as { captureLevel?: string } | undefined)?.captureLevel === 'provider').at(-1);
      const main = provider || calls.filter(call => call.type === 'LLM' && attribute(call, 'doraeval.call.request')).at(-1) || calls.at(-1);
      setSelected(main?.id || '');
    }).catch(error => { if (active) setError((error as Error).message); }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; clearTimeout(timer); };
  }, [path, sessionId, turnId, traceId, retry]);
  const calls = value?.traces.flatMap(trace => trace.entries.map(call => ({ call, trace: trace.trace }))) || [];
  const visibleCalls = calls.filter(item => !onlyErrors || item.call.status === 'ERROR');
  const current = visibleCalls.find(item => item.call.id === selected) || visibleCalls[0];
  return <div className="turn-context-panel">
    <div className="turn-context-intro"><p>调用时的只读快照与错误链路由 DoraEval 提供。文本原样记录，二进制附件以引用保留，鉴权信息已过滤。</p><button type="button" className="subtle-button" disabled={loading} onClick={() => setRetry(value => value + 1)}>{loading ? <Loader2 size={14} className="spin"/> : <RefreshCw size={14}/>}刷新</button></div>
    {error && <p className="context-error" role="alert">{error}</p>}
    {!loading && value && !value.configured && <p className="context-notice">DoraEval 尚未配置，无法读取调用快照。</p>}
    {!loading && value?.configured && !calls.length && <p className="context-notice">此轮尚无上下文快照。旧对话未采集的内容无法还原；新调用刚结束时可稍后刷新。</p>}
    {!!calls.length && <>
      <div className="turn-context-filter"><span>{calls.length} 个步骤 · {calls.filter(item => item.call.status === 'ERROR').length} 个异常</span><label><input type="checkbox" checked={onlyErrors} onChange={event => setOnlyErrors(event.target.checked)}/>只看异常</label></div>
      {onlyErrors && !visibleCalls.length && <p className="context-notice">本轮没有异常步骤。</p>}
      <div className="turn-context-layout"><nav aria-label="本轮调用步骤">{visibleCalls.map(({ call, trace }) => <button type="button" key={`${trace.id}:${call.id}`} className={`${call.id === current?.call.id ? 'is-selected ' : ''}${call.status === 'ERROR' ? 'is-error' : ''}`} onClick={() => setSelected(call.id)}><span>{call.name}</span><small>{call.type} · {call.status} · {call.latency_ms} ms</small></button>)}</nav>
        {current && <article className="turn-context-detail"><div className="turn-context-title"><strong>{current.call.name}</strong><button type="button" className="subtle-button" onClick={() => void doraread.external(new URL(`/agenteval/#/traces/${encodeURIComponent(current.trace.id)}`, location.origin).href)}><ExternalLink size={13}/>DoraEval</button></div>
          <p className="context-note">Trace {current.trace.id}<br/>Span {current.call.id}{current.call.parent_observation_id && <> · 父步骤 {current.call.parent_observation_id}</>}</p>
          {current.call.status_message && <p className="context-error">{current.call.status_message}</p>}
          {attribute(current.call, 'doraeval.error') !== undefined && <details open><summary>异常详情与调用栈</summary><pre tabIndex={0}>{pretty(attribute(current.call, 'doraeval.error'))}</pre></details>}
          {attribute(current.call, 'doraeval.call.request') !== undefined && <details open><summary>完整请求 / LLM Context</summary><pre tabIndex={0}>{pretty(attribute(current.call, 'doraeval.call.request'))}</pre></details>}
          {attribute(current.call, 'doraeval.call.response') !== undefined && <details><summary>响应详情</summary><pre tabIndex={0}>{pretty(attribute(current.call, 'doraeval.call.response'))}</pre></details>}
          {attribute(current.call, 'doraeval.events') !== undefined && <details><summary>供应商原始请求、错误与事件</summary><pre tabIndex={0}>{pretty(attribute(current.call, 'doraeval.events'))}</pre></details>}
          <details><summary>输入原文</summary><pre tabIndex={0}>{current.call.input || '无输入内容'}</pre></details><details><summary>输出原文</summary><pre tabIndex={0}>{current.call.output || '无输出内容'}</pre></details>
          {attribute(current.call, 'doraeval.call.request') === undefined && <p className="context-note">此步骤未采集结构化请求，不能用当前文档或 Skill 还原当时上下文。</p>}
        </article>}
      </div>
    </>}
  </div>;
}
