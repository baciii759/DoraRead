import { useEffect, useId, useLayoutEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { ChevronDown, ChevronRight, Loader2, X } from 'lucide-react';
import type { ChatUsage } from '../cloud/ai';
import { compactTokens, contextWindowPercent, previewContext, type ContextPlan, type ContextRequest, type ContextUsageData } from '../cloud/context';

interface Props {
  input: ContextRequest; window?: number; usage?: ChatUsage; lastContext?: ContextUsageData;
  generating?: boolean; disabled?: boolean; truncate: boolean; onTruncate: (value: boolean) => void;
}
export default function ContextUsage({ input, window: modelWindow, usage, lastContext, generating, disabled, truncate, onTruncate }: Props) {
  const id = useId();
  const trigger = useRef<HTMLButtonElement>(null), panel = useRef<HTMLDivElement>(null);
  const [open, setOpen] = useState(false), [pinned, setPinned] = useState(false);
  const [view, setView] = useState<'preview' | 'usage'>('preview');
  const [preview, setPreview] = useState<{ key: string; plan: ContextPlan; details: boolean } | null>(null);
  const [loading, setLoading] = useState(false), [error, setError] = useState('');
  const [retry, setRetry] = useState(0), [sections, setSections] = useState<Set<string>>(new Set());
  const [position, setPosition] = useState({ left: 0, top: 0, maxHeight: 0, upward: false, ready: false });
  const timer = useRef<number | null>(null), hoverTimer = useRef<number | null>(null), pinnedRef = useRef(false), suppressFocus = useRef(false);
  const payload = JSON.stringify(input);
  const plan = preview?.key === payload ? preview.plan : null;
  const hasDetails = preview?.key === payload && preview.details;
  const measured = !!usage && usage.inputTokens > 0;
  const showUsage = view === 'usage' && measured;
  const capacity = modelWindow && modelWindow > 0 ? modelWindow : plan?.windowKnown ? plan.window : showUsage && lastContext?.windowKnown ? lastContext.window : undefined;
  const approximate = !showUsage && plan?.countMethod !== 'provider';
  const tokens = showUsage ? usage!.inputTokens + (usage!.outputTokens || 0) : plan?.inputTokens;
  const methodLabel = plan?.countMethod === 'provider' ? '模型计数' : plan?.countMethod === 'provider-text' ? '文字模型计数 · 媒体预估' : '保守估算';
  const ratio = tokens === undefined ? null : contextWindowPercent(tokens, capacity);
  const percentage = ratio === null ? null : Math.round(ratio);
  const remaining = ratio === null ? null : Math.max(0, Math.round(100 - ratio));
  const clearTimer = () => {
    if (timer.current !== null) { clearTimeout(timer.current); timer.current = null; }
    if (hoverTimer.current !== null) { clearTimeout(hoverTimer.current); hoverTimer.current = null; }
  };
  const close = (restore = false) => {
    clearTimer(); pinnedRef.current = false; setOpen(false); setPinned(false); setSections(new Set());
    if (restore && document.activeElement !== trigger.current) { suppressFocus.current = true; trigger.current?.focus({ preventScroll: true }); }
  };
  const scheduleClose = () => { clearTimer(); if (!pinnedRef.current) timer.current = window.setTimeout(() => { if (!pinnedRef.current) close(); }, 150); };
  const show = (pin = false) => { if (disabled) return; clearTimer(); setOpen(true); if (pin) { pinnedRef.current = true; setPinned(true); } };
  const scheduleOpen = () => { clearTimer(); if (!disabled && !open) hoverTimer.current = window.setTimeout(() => show(), 120); };

  useEffect(() => {
    if (!open) return;
    const controller = new AbortController();
    setLoading(true); setError('');
    const work = setTimeout(() => {
      void previewContext(JSON.parse(payload), pinned, controller.signal).then(value => {
        if (!controller.signal.aborted) setPreview(previous => !pinned && previous?.key === payload && previous.details && previous.plan.id === value.id ? previous : { key: payload, plan: value, details: pinned });
      })
        .catch(error => { if (!controller.signal.aborted) setError((error as Error).message); })
        .finally(() => { if (!controller.signal.aborted) setLoading(false); });
    }, 200);
    return () => { clearTimeout(work); controller.abort(); };
  }, [open, pinned, payload, retry]);

  useLayoutEffect(() => {
    if (!open) { setPosition(previous => ({ ...previous, ready: false })); return; }
    const popup = panel.current, anchor = trigger.current; if (!popup || !anchor) return;
    const update = () => {
      const rect = anchor.getBoundingClientRect(), viewport = window.visualViewport;
      if (!rect.width || !rect.height) { close(); return; }
      const leftEdge = viewport?.offsetLeft || 0, topEdge = viewport?.offsetTop || 0;
      const width = viewport?.width || innerWidth, height = viewport?.height || innerHeight;
      const below = topEdge + height - rect.bottom - 14, above = rect.top - topEdge - 14;
      const natural = popup.scrollHeight + popup.offsetHeight - popup.clientHeight;
      const upward = natural > below && above > below;
      const maxHeight = Math.max(60, upward ? above : below);
      setPosition({ left: Math.max(leftEdge + 8, Math.min(rect.left, leftEdge + width - popup.offsetWidth - 8)),
        top: upward ? rect.top - 6 : rect.bottom + 6, maxHeight, upward, ready: true });
    };
    const outside = (event: PointerEvent | FocusEvent) => { if (event.target instanceof Node && !popup.contains(event.target) && !anchor.contains(event.target)) close(); };
    const escape = (event: KeyboardEvent) => { if (event.key === 'Escape') { event.preventDefault(); event.stopPropagation(); close(true); } };
    const scroll = (event: Event) => { if (event.target instanceof Node && !popup.contains(event.target)) close(); };
    update(); const observer = new ResizeObserver(update); observer.observe(popup); observer.observe(anchor);
    window.addEventListener('resize', update); window.visualViewport?.addEventListener('resize', update);
    document.addEventListener('pointerdown', outside, true); document.addEventListener('focusin', outside);
    document.addEventListener('keydown', escape, true); document.addEventListener('scroll', scroll, true);
    return () => { observer.disconnect(); window.removeEventListener('resize', update); window.visualViewport?.removeEventListener('resize', update);
      document.removeEventListener('pointerdown', outside, true); document.removeEventListener('focusin', outside);
      document.removeEventListener('keydown', escape, true); document.removeEventListener('scroll', scroll, true); };
  }, [open, pinned]);
  useEffect(() => { if (open && pinned) panel.current?.querySelector<HTMLButtonElement>('button')?.focus({ preventScroll: true }); }, [open, pinned]);
  useEffect(() => () => clearTimer(), []);
  useEffect(() => { if (disabled) close(); }, [disabled]);

  return <>
    <button ref={trigger} type="button" className={`context-usage-trigger${open ? ' is-open' : ''}${ratio !== null && ratio >= 80 ? ' is-high' : ''}`}
      aria-label="查看会话上下文" aria-haspopup="dialog" aria-expanded={open} aria-controls={open ? id : undefined} disabled={disabled}
      onMouseEnter={scheduleOpen} onMouseLeave={scheduleClose} onFocus={event => { if (suppressFocus.current) suppressFocus.current = false; else if (event.currentTarget.matches(':focus-visible')) show(); }}
      onClick={() => { if (pinned) close(); else show(true); }}>
      <svg width="19" height="19" viewBox="0 0 24 24" aria-hidden="true"><circle className="context-ring-track" cx="12" cy="12" r="8"/><circle className="context-ring-value" cx="12" cy="12" r="8" pathLength="100" strokeDasharray={`${ratio === null ? 0 : Math.min(100, ratio)} 100`}/></svg>
    </button>
    {open && createPortal(<div ref={panel} id={id} role="dialog" aria-label="当前会话上下文" className={`context-popover${pinned ? ' is-expanded' : ''}`}
      style={{ left: position.left, top: position.top, maxHeight: position.maxHeight || undefined, transform: position.upward ? 'translateY(-100%)' : undefined, visibility: position.ready ? 'visible' : 'hidden' }} onMouseEnter={clearTimer} onMouseLeave={scheduleClose}>
      <div className="context-heading"><div><strong>上下文窗口</strong><small>{showUsage ? '最近完成请求 · 供应商实测' : `当前待发送 · ${methodLabel}`}</small></div><button type="button" aria-label="关闭上下文" className="icon-button" onClick={() => close(true)}><X size={15}/></button></div>
      <div className="context-stat-tabs" role="tablist" aria-label="上下文统计口径" onKeyDown={event => {
        if (!measured || !['ArrowLeft', 'ArrowRight'].includes(event.key)) return;
        event.preventDefault(); const next = showUsage ? 'preview' : 'usage'; setView(next);
        event.currentTarget.querySelector<HTMLButtonElement>(`[data-stat-view="${next}"]`)?.focus();
      }}>
        <button type="button" role="tab" data-stat-view="preview" aria-selected={!showUsage} tabIndex={showUsage ? -1 : 0} onClick={() => setView('preview')}>当前预估</button>
        <button type="button" role="tab" data-stat-view="usage" aria-selected={showUsage} disabled={!measured} tabIndex={showUsage ? 0 : -1} onClick={() => setView('usage')}>最近实测</button>
      </div>
      <div className="context-window-metrics" aria-live="polite"><strong>{percentage === null ? '用量待统计' : `${approximate ? '约 ' : ''}${percentage}% ${showUsage ? '已用' : '预计输入'}`}</strong><span>{remaining === null ? '模型窗口大小未知' : `剩余${approximate ? '约' : ''} ${remaining}%`}</span></div>
      <p className="context-token-count">{tokens === undefined ? (showUsage ? '尚无模型用量' : '正在统计待发送内容…') : `${showUsage ? '已用' : approximate ? '约' : '预计输入'} ${compactTokens(tokens)} Token`}{capacity ? `，总窗口 ${compactTokens(capacity)}` : ''}</p>
      {showUsage && usage && <p className="context-note">输入 {compactTokens(usage.inputTokens)} · 输出 {usage.outputTokens === undefined ? '未返回' : compactTokens(usage.outputTokens)}。缓存命中的输入仍计入窗口。</p>}
      {generating && <p className="context-note">正在生成，实测值会在请求完成后更新。</p>}
      {showUsage && <p className="context-notice">这是已完成请求的输入与输出之和。当前草稿、文档单独计数和下一次请求的预估请切换「当前预估」查看。</p>}
      {showUsage ? null : !pinned ? <button type="button" className="context-open-details" onClick={() => show(true)}>查看待发送内容<ChevronRight size={14}/></button> : <>
        <div className="context-preview-heading"><strong>当前待发送</strong>{loading && <Loader2 size={13} className="spin"/>}</div>
        {error && <p className="context-error" role="alert">{error}<button type="button" onClick={() => setRetry(value => value + 1)}>重新读取</button></p>}
        {plan && <>
          <dl className="context-budget-grid"><div><dt>预计输入</dt><dd>{plan.countMethod !== 'provider' ? '约 ' : ''}{compactTokens(plan.inputTokens)}</dd></div><div><dt>回复预留</dt><dd>{compactTokens(plan.outputReserve)}</dd></div><div><dt>安全余量</dt><dd>{compactTokens(plan.safetyMargin)}</dd></div></dl>
          <p className="context-note">历史共 {plan.historyCount} 轮，{plan.needsSummary ? '发送前将压缩较早内容' : `携带 ${plan.includedIds.length} 轮原文`}{plan.summary ? `，摘要覆盖 ${plan.summary.coveredIds.length} 轮` : ''}{plan.excludedIds.length ? `，排除 ${plan.excludedIds.length} 轮` : ''}。</p>
          {plan.note && <p className="context-notice">{plan.note}</p>}
          <div className="context-sections">{plan.sections.map(section => <section key={section.id}>
            <button type="button" aria-expanded={sections.has(section.id)} onClick={() => setSections(current => { const next = new Set(current); if (next.has(section.id)) next.delete(section.id); else next.add(section.id); return next; })}><span>{section.title}</span><small>{section.countMethod === 'provider' ? '模型计数 ' : '约 '}{compactTokens(section.tokens)} Token</small><ChevronDown size={13}/></button>
            {sections.has(section.id) && <div>{section.note && <p className="context-note">{section.note}</p>}<pre tabIndex={0}>{!hasDetails && loading ? '正在读取内容…' : section.content || '本部分暂无内容'}</pre></div>}
          </section>)}</div>
          <p className="context-note">当前分项与总输入均针对下一次请求。字符估算、模型单独文本计数和媒体预算口径不同，分项不能简单相加；最终以本次请求的模型实测为准。</p>
        </>}
        <label className="context-truncate"><input type="checkbox" checked={truncate} onChange={event => onTruncate(event.target.checked)}/><span>本次仅裁剪最旧历史，跳过摘要<small>原始记录保留；排除的轮次会在上方显示。</small></span></label>
      </>}
    </div>, document.body)}
  </>;
}
