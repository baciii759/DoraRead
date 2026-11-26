import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, Loader2, Sparkles, Square } from 'lucide-react';
import { request } from '../cloud/bridge';
import type { AIContext, AIResult, OutlineSection, SupplementMode, SupplementPreview } from '../cloud/ai';
import { renderMarkdown } from '../lib/markdown';
import { folio } from '../platform';
import { StyledSelect } from './UI';

export default function AISupplement({ context, result, skillIds, model, dirty, onApply, onBusy }: {
  context: AIContext; result: AIResult; skillIds: string[]; model: string; dirty: boolean;
  onApply: (preview: SupplementPreview) => Promise<void>; onBusy: (busy: boolean) => void;
}) {
  const [sections, setSections] = useState<OutlineSection[]>([]);
  const [loading, setLoading] = useState(true);
  const [mode, setMode] = useState<SupplementMode>('auto');
  const [targetId, setTargetId] = useState('root');
  const [generating, setGenerating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState<SupplementPreview | null>(null);
  const active = useRef<AbortController | null>(null);
  const alive = useRef(true);
  const previewHTML = useMemo(() => renderMarkdown(preview?.fragment || '', '').html, [preview]);
  useEffect(() => {
    alive.current = true;
    const controller = new AbortController();
    void request<{ sections: OutlineSection[] }>(`/api/ai/outline?${new URLSearchParams({ path: context.path, version: context.version })}`, 'GET', undefined, controller.signal)
      .then(value => { if (alive.current) setSections(value.sections); })
      .catch(error => { if (!controller.signal.aborted && alive.current) setError((error as Error).message); })
      .finally(() => { if (alive.current) setLoading(false); });
    return () => { alive.current = false; controller.abort(); active.current?.abort(); };
  }, [context.path, context.version]);
  useEffect(() => { setPreview(null); }, [model, skillIds.join(',')]);
  async function generate() {
    if (dirty || generating || saving || loading || !result.complete) return;
    const controller = new AbortController(); active.current = controller;
    setGenerating(true); onBusy(true); setPreview(null); setError('');
    try {
      const value = await request<SupplementPreview>('/api/ai/supplement', 'POST', { path: context.path, version: context.version, anchor: context.anchor, question: result.question, answer: result.answer, model, skillIds, mode, targetId: mode === 'auto' ? '' : targetId }, controller.signal);
      if (alive.current && !controller.signal.aborted) setPreview(value);
    } catch (error) { if (alive.current && !controller.signal.aborted) setError((error as Error).message); }
    finally { if (alive.current) { setGenerating(false); onBusy(false); } if (active.current === controller) active.current = null; }
  }
  async function apply() {
    if (!preview || dirty || saving) return;
    setSaving(true); onBusy(true); setError('');
    try { await onApply(preview); }
    catch (error) { if (alive.current) setError((error as Error).message); }
    finally { if (alive.current) { setSaving(false); onBusy(false); } }
  }
  const targets = mode === 'new' ? sections.filter(section => section.level < 6) : sections;
  return <section className="ai-supplement" aria-label="补充到文档">
    <div className="ai-answer-heading"><span><Sparkles size={15}/>结合全文整理补充</span></div>
    <p className="ai-note">读取当前文档全文，检查重复内容和所属章节。生成预览后再保存。</p>
    {dirty && <p className="ai-error" role="alert">源文有未保存的修改，请先保存，再重新打开提问窗口整理补充。</p>}
    <div className="ai-supplement-controls"><div className="ai-supplement-options">
      <label><span>补充方式</span><StyledSelect aria-label="补充方式" value={mode} disabled={loading || generating || saving} onChange={event => { const next = event.target.value as SupplementMode; setMode(next); setTargetId(next === 'new' ? 'root' : sections[0]?.id || ''); setPreview(null); }}><option value="auto">智能归类</option><option value="new">新增问题</option><option value="existing">补充已有问题</option></StyledSelect></label>
      {mode !== 'auto' && <label><span>{mode === 'new' ? '所属章节' : '补充到'}</span><StyledSelect aria-label="补充目标" value={targetId} disabled={loading || generating || saving} onChange={event => { setTargetId(event.target.value); setPreview(null); }}>{mode === 'new' && <option value="root">文档末尾</option>}{!targets.length && mode === 'existing' && <option value="">文档中没有标题</option>}{targets.map(section => <option key={section.id} value={section.id}>{'　'.repeat(Math.min(section.level - 1, 3))}{section.title}</option>)}</StyledSelect></label>}
    </div>
    <div className="ai-supplement-actions">
      {generating ? <button className="subtle-button" onClick={() => active.current?.abort()}><Square size={13}/>停止整理</button> : <button className="subtle-button" disabled={dirty || loading || saving || !result.complete || mode === 'existing' && !targets.length} onClick={() => void generate()}><Sparkles size={14}/>{preview ? '重新生成预览' : loading ? '读取文档结构…' : '生成补充预览'}</button>}
    </div></div>
    {generating && <p className="ai-note" role="status"><Loader2 size={13} className="spin"/>正在结合全文整理…</p>}
    {error && <div className="ai-error" role="alert"><span>{error}</span></div>}
    {preview && <div className="ai-supplement-preview">
      <div className="supplement-target"><span>{preview.action === 'new' ? '新增问题' : '补充已有问题'}</span><strong>{preview.targetTitle}</strong></div>
      {preview.summary && <p className="ai-note">{preview.summary}</p>}
      {preview.renumbered && <p className="ai-note">后续问题编号将自动顺延。</p>}
      <article className="markdown-body" onClick={event => { const link = (event.target as Element).closest('a'); if (link) { event.preventDefault(); void folio.external(link.href).catch(() => {}); } }} dangerouslySetInnerHTML={{ __html: previewHTML }}/>
      <details><summary>查看整合后的全文</summary><pre>{preview.content}</pre></details>
      <div className="supplement-save"><button className="primary-button" disabled={saving || dirty} onClick={() => void apply()}>{saving ? <Loader2 size={14} className="spin"/> : <Check size={14}/>}保存补充</button></div>
    </div>}
  </section>;
}
