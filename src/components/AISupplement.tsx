import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, Loader2, Sparkles, Square } from 'lucide-react';
import { request } from '../cloud/bridge';
import { streamSupplement, supplementConversation, type AIContext, type AIResult, type ChatPage, type ModelCatalog, type OutlineSection, type SupplementMode, type SupplementPreview, type SupplementStreamEvent, type SupplementTurn } from '../cloud/ai';
import { renderMarkdown } from '../lib/markdown';
import { doraread } from '../platform';
import { StyledSelect } from './UI';

export default function AISupplement({ context, result, skillIds, model, history = [], dirty, onApply, onBusy }: {
  context: AIContext; result: AIResult; skillIds: string[]; model: string; history?: SupplementTurn[]; dirty: boolean;
  onApply: (preview: SupplementPreview) => Promise<void>; onBusy: (busy: boolean) => void;
}) {
  const [sections, setSections] = useState<OutlineSection[]>([]);
  const [catalog, setCatalog] = useState<ModelCatalog | null>(null);
  const [selectedModel, setSelectedModel] = useState(model);
  const [conversation, setConversation] = useState<SupplementTurn[]>([]);
  const [conversationScope, setConversationScope] = useState<'turn' | 'conversation'>('conversation');
  const [loading, setLoading] = useState(true);
  const [mode, setMode] = useState<SupplementMode>('auto');
  const [targetId, setTargetId] = useState('root');
  const [generating, setGenerating] = useState(false);
  const [historyLoading, setHistoryLoading] = useState(Boolean(context.sessionId));
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState('');
  const [preview, setPreview] = useState<SupplementPreview | null>(null);
  const [steps, setSteps] = useState<string[]>([]);
  const [reasoning, setReasoning] = useState('');
  const [generated, setGenerated] = useState(0);
  const active = useRef<AbortController | null>(null);
  const processRef = useRef<HTMLDivElement>(null);
  const reasoningQueue = useRef('');
  const reasoningFrame = useRef<number | null>(null);
  const alive = useRef(true);
  const historyRef = useRef(history); historyRef.current = history;
  const previewHTML = useMemo(() => renderMarkdown(preview?.fragment || '', '').html, [preview]);
  const waitingForHistory = historyLoading && conversationScope === 'conversation';
  useEffect(() => {
    alive.current = true;
    const controller = new AbortController();
    void request<{ sections: OutlineSection[] }>(`/api/ai/outline?${new URLSearchParams({ path: context.path, version: context.version })}`, 'GET', undefined, controller.signal)
      .then(value => { if (alive.current) setSections(value.sections); })
      .catch(error => { if (!controller.signal.aborted && alive.current) setError((error as Error).message); })
      .finally(() => { if (alive.current) setLoading(false); });
    return () => {
      alive.current = false;
      controller.abort();
      active.current?.abort();
      if (reasoningFrame.current !== null) window.cancelAnimationFrame(reasoningFrame.current);
    };
  }, [context.path, context.version]);
  useEffect(() => { resetProcess(); }, [model, skillIds.join(',')]);
  useEffect(() => { setSelectedModel(model); }, [model]);
  useEffect(() => {
    const scroller = processRef.current;
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
  }, [steps, reasoning, generated]);
  useEffect(() => {
    const focus = { question: result.question, answer: result.answer };
    setConversation(supplementConversation([...historyRef.current, focus]));
    if (!context.sessionId) { setHistoryLoading(false); return; }
    setHistoryLoading(true);
    const controller = new AbortController();
    void request<ChatPage>(`/api/ai/conversations?${new URLSearchParams({ path: context.path, sessionId: context.sessionId })}`, 'GET', undefined, controller.signal)
      .then(page => {
        if (!alive.current || controller.signal.aborted) return;
        const all = [...page.turns].sort((a, b) => a.createdAt - b.createdAt).map(turn => ({ question: turn.question, answer: turn.answer }));
        all.push(focus);
        setConversation(supplementConversation(all.filter((turn, index) => all.findIndex(item => item.question === turn.question && item.answer === turn.answer) === index)));
      })
      .catch(() => {})
      .finally(() => { if (alive.current && !controller.signal.aborted) setHistoryLoading(false); });
    return () => controller.abort();
  }, [context.path, context.sessionId, result.question, result.answer]);
  useEffect(() => {
    const controller = new AbortController();
    void request<ModelCatalog>('/api/ai/models', 'GET', undefined, controller.signal)
      .then(value => {
        if (!alive.current) return;
        setCatalog(value);
        setSelectedModel(current => value.models.includes(current) ? current : value.models.includes(model) ? model : value.default_model);
      })
      .catch(() => {});
    return () => controller.abort();
  }, [model]);
  function resetProcess() {
    setPreview(null);
    setSteps([]);
    setReasoning('');
    setGenerated(0);
    reasoningQueue.current = '';
    if (reasoningFrame.current !== null) {
      window.cancelAnimationFrame(reasoningFrame.current);
      reasoningFrame.current = null;
    }
  }
  function pushStep(text: string) {
    setSteps(current => current[current.length - 1] === text ? current : [...current, text].slice(-12));
  }
  function handleProgress(event: SupplementStreamEvent) {
    if (event.type === 'stage') pushStep(event.text);
    else if (event.type === 'reasoning') {
      reasoningQueue.current += event.text;
      if (reasoningFrame.current === null) reasoningFrame.current = window.requestAnimationFrame(() => {
        reasoningFrame.current = null;
        const chunk = reasoningQueue.current;
        reasoningQueue.current = '';
        if (alive.current && chunk) setReasoning(current => (current + chunk).slice(-24000));
      });
    }
    else setGenerated(event.generated);
  }
  async function generate() {
    if (dirty || generating || saving || loading || waitingForHistory || !result.complete) return;
    const controller = new AbortController(); active.current = controller;
    setGenerating(true); onBusy(true); resetProcess(); setError('');
    const singleTurn = conversationScope === 'turn';
    pushStep(singleTurn ? '准备读取文档全文与当前轮问答' : '准备读取文档全文与会话记录');
    try {
      const value = await streamSupplement({ path: context.path, version: context.version, anchor: context.anchor, question: result.question, answer: result.answer, history: singleTurn ? [] : conversation, sessionId: context.sessionId, turnId: result.turnId, conversationScope, model: selectedModel, skillIds, mode, targetId: mode === 'auto' ? '' : targetId }, controller.signal, handleProgress);
      if (alive.current && !controller.signal.aborted) setPreview(value);
    } catch (error) {
      if (alive.current && !controller.signal.aborted) setError((error as Error).message);
      if (alive.current && controller.signal.aborted) pushStep('已停止整理');
    }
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
  const process = <div className="ai-supplement-process">
    <div className="ai-supplement-process-head">{generating ? <Loader2 size={13} className="spin"/> : <Sparkles size={13}/>}<span>{generating ? '整理过程' : '整理记录'}</span>{generated > 0 && <small>已生成 {generated.toLocaleString()} 字符</small>}</div>
    <div className="ai-supplement-process-scroll" ref={processRef} role="log" aria-live="polite">
      {steps.map((text, index) => <p className="ai-supplement-process-step" key={`${index}-${text}`}><span>{index + 1}</span>{text}</p>)}
      {reasoning && <div className="ai-supplement-reasoning"><strong>模型思考</strong><pre>{reasoning}</pre></div>}
      {generating && !reasoning && generated === 0 && <p className="ai-supplement-process-wait">等待模型响应…</p>}
    </div>
  </div>;
  return <section className="ai-supplement" aria-label="补充到文档">
    <div className="ai-answer-heading"><span><Sparkles size={15}/>结合全文整理补充</span></div>
    <p className="ai-note">读取当前文档全文，检查重复内容和所属章节。{conversationScope === 'turn' ? '只归纳当前这一轮问答。' : `结合本次会话的全部${conversation.length > 1 ? `${conversation.length} 轮` : ''}问答整理。`}默认沿用当前对话使用的模型。</p>
    {dirty && <p className="ai-error" role="alert">源文有未保存的修改，请先保存，再重新打开提问窗口整理补充。</p>}
    <div className="ai-supplement-controls"><div className="ai-supplement-options">
      <label><span>整理范围</span><StyledSelect aria-label="整理范围" value={conversationScope} disabled={generating || saving} onChange={event => { setConversationScope(event.target.value as 'turn' | 'conversation'); resetProcess(); }}><option value="conversation">整个会话{conversation.length > 1 ? `（${conversation.length} 轮）` : ''}</option><option value="turn">仅当前这一轮</option></StyledSelect></label>
      <label><span>补充方式</span><StyledSelect aria-label="补充方式" value={mode} disabled={loading || generating || saving} onChange={event => { const next = event.target.value as SupplementMode; setMode(next); setTargetId(next === 'new' ? 'root' : sections[0]?.id || ''); resetProcess(); }}><option value="auto">智能归类</option><option value="new">新增问题</option><option value="existing">补充已有问题</option></StyledSelect></label>
      <label><span>回答模型</span><StyledSelect aria-label="补充使用的模型" value={selectedModel} disabled={generating || saving || !catalog?.available} onChange={event => { setSelectedModel(event.target.value); resetProcess(); }}>{!catalog?.models.length && <option value={selectedModel}>{selectedModel || '暂不可用'}</option>}{catalog?.models.map(id => <option key={id} value={id}>{catalog.model_details?.[id]?.label || id}</option>)}</StyledSelect></label>
      {mode !== 'auto' && <label><span>{mode === 'new' ? '所属章节' : '补充到'}</span><StyledSelect aria-label="补充目标" value={targetId} disabled={loading || generating || saving} onChange={event => { setTargetId(event.target.value); resetProcess(); }}>{mode === 'new' && <option value="root">文档末尾</option>}{!targets.length && mode === 'existing' && <option value="">文档中没有标题</option>}{targets.map(section => <option key={section.id} value={section.id}>{'　'.repeat(Math.min(section.level - 1, 3))}{section.title}</option>)}</StyledSelect></label>}
    </div>
    <div className="ai-supplement-actions">
      {generating ? <button className="subtle-button" onClick={() => active.current?.abort()}><Square size={13}/>停止整理</button> : <button className="subtle-button" disabled={dirty || loading || waitingForHistory || saving || !result.complete || !selectedModel || mode === 'existing' && !targets.length} onClick={() => void generate()}><Sparkles size={14}/>{preview ? '重新生成预览' : loading ? '读取文档结构…' : waitingForHistory ? '读取会话记录…' : '生成补充预览'}</button>}
    </div></div>
    {(generating || steps.length > 0 || reasoning || generated > 0) && (generating ? process : <details className="ai-supplement-process-details"><summary>查看整理过程</summary>{process}</details>)}
    {error && <div className="ai-error" role="alert"><span>{error}</span></div>}
    {preview && <div className="ai-supplement-preview">
      <div className="supplement-target"><span>{preview.action === 'mixed' ? '整理补充' : preview.action === 'new' ? '新增问题' : '补充已有问题'}</span><strong>{preview.targetTitle}</strong></div>
      {preview.summary && <p className="ai-note">{preview.summary}</p>}
      {preview.renumbered && <p className="ai-note">后续问题编号将自动顺延。</p>}
      <article className="markdown-body" onClick={event => { const link = (event.target as Element).closest('a'); if (link) { event.preventDefault(); void doraread.external(link.href).catch(() => {}); } }} dangerouslySetInnerHTML={{ __html: previewHTML }}/>
      <details><summary>查看整合后的全文</summary><pre>{preview.content}</pre></details>
      <div className="supplement-save"><button className="primary-button" disabled={saving || dirty} onClick={() => void apply()}>{saving ? <Loader2 size={14} className="spin"/> : <Check size={14}/>}保存补充</button></div>
    </div>}
  </section>;
}
