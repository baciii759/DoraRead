import { useEffect, useMemo, useRef, useState } from 'react';
import { Check, Copy, FilePlus2, Loader2, MessageSquarePlus, RefreshCw, Send, Sparkles, Square } from 'lucide-react';
import { Modal } from './UI';
import { folio } from '../platform';
import { request } from '../cloud/bridge';
import { streamAnswer, type AIContext, type AIResult, type AITurn, type ModelCatalog } from '../cloud/ai';
import { renderMarkdown } from '../lib/markdown';

type Status = 'idle' | 'generating' | 'done' | 'stopped' | 'error';
interface Draft { question: string; answer: string; asked: string; model: string; answerModel: string; history: AITurn[]; status: Status }
interface Props {
  context: AIContext; readonly: boolean; onClose: () => void;
  onComment: (result: AIResult) => Promise<void>; onAppend: (result: AIResult) => Promise<void>;
}
export default function AskAI({ context, readonly, onClose, onComment, onAppend }: Props) {
  const draftKey = `${context.path}:${context.anchor.start}:${context.anchor.quote.slice(0, 160)}`;
  const [draft, setDraft] = useState<Draft>(() => {
    const empty: Draft = { question: '', answer: '', asked: '', model: '', answerModel: '', history: [], status: 'idle' };
    try { const value = JSON.parse(localStorage.getItem('folio-ai-drafts') || '{}')[draftKey]; return value ? { ...empty, ...value, status: value.status === 'generating' ? 'stopped' : value.status } : empty; } catch { return empty; }
  });
  const [catalog, setCatalog] = useState<ModelCatalog | null>(null);
  const [error, setError] = useState('');
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [copied, setCopied] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const answerRef = useRef(draft.answer);
  const aliveRef = useRef(true);
  const generating = draft.status === 'generating';
  const answerHTML = useMemo(() => renderMarkdown(draft.answer, '').html, [draft.answer]);
  function loadModels() {
    setLoading(true); setError('');
    void request<ModelCatalog>('/api/ai/models').then(value => {
      if (!aliveRef.current) return;
      setCatalog(value);
      if (!value.available) { setError('AI 服务尚未配置，请稍后再试'); return; }
      setDraft(previous => ({ ...previous, model: value.models.includes(previous.model) ? previous.model : value.default_model }));
    }).catch(error => { if (aliveRef.current) setError((error as Error).message); }).finally(() => { if (aliveRef.current) setLoading(false); });
  }
  useEffect(() => { aliveRef.current = true; loadModels(); return () => { aliveRef.current = false; controller.current?.abort(); }; }, []);
  useEffect(() => {
    try {
      const drafts = JSON.parse(localStorage.getItem('folio-ai-drafts') || '{}');
      delete drafts[draftKey]; drafts[draftKey] = draft;
      const entries = Object.entries(drafts).slice(-5);
      localStorage.setItem('folio-ai-drafts', JSON.stringify(Object.fromEntries(entries)));
    } catch { /* The visible answer remains available to copy or save. */ }
  }, [draft, draftKey]);
  async function ask() {
    const question = draft.question.trim();
    if (!question || generating || saving || !catalog?.available) return;
    if (new TextEncoder().encode(context.anchor.quote).length > 24000) { setError('选中文字较长，请缩小选区后提问'); return; }
    const history = [...draft.history, ...(draft.answer && draft.asked ? [{ question: draft.asked, answer: draft.answer }] : [])].slice(-4);
    while (history.length && new TextEncoder().encode(JSON.stringify(history)).length > 55000) history.shift();
    const active = new AbortController(); controller.current = active; answerRef.current = '';
    setError(''); setCopied(false); setDraft(previous => ({ ...previous, answer: '', asked: question, answerModel: draft.model, history, status: 'generating' }));
    try {
      await streamAnswer(context, question, draft.model, history, active.signal, text => {
        if (controller.current !== active) return;
        answerRef.current += text;
        if (aliveRef.current) setDraft(previous => ({ ...previous, answer: answerRef.current }));
      });
      if (aliveRef.current && controller.current === active) setDraft(previous => ({ ...previous, status: 'done' }));
    } catch (error) {
      if (aliveRef.current && controller.current === active) {
        setDraft(previous => ({ ...previous, status: active.signal.aborted ? 'stopped' : 'error' }));
        if (!active.signal.aborted) setError((error as Error).message);
      }
    } finally { if (controller.current === active) controller.current = null; }
  }
  const result = (): AIResult => ({ question: draft.asked, answer: draft.answer, model: draft.answerModel || draft.model, complete: draft.status === 'done' });
  return <Modal title="对这段文字提问" className="ai-modal" onClose={onClose}>
    <div className="ai-context"><span><Sparkles size={14}/>选中的文字</span><blockquote>{context.anchor.quote}</blockquote></div>
    <form className="ai-question-form" onSubmit={event => { event.preventDefault(); void ask(); }}>
      <label htmlFor="ai-question">你的问题</label>
      <textarea id="ai-question" aria-label="向 AI 提问" value={draft.question} disabled={generating || saving} maxLength={4000} placeholder="解释一下这段话，或补充一个具体的例子…" onChange={event => setDraft(previous => ({ ...previous, question: event.target.value }))} onKeyDown={event => { if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') { event.preventDefault(); void ask(); } }}/>
      <div className="ai-suggestions">{['通俗解释这段话', '举一个具体的例子', '补充相关细节与注意事项'].map(question => <button type="button" key={question} disabled={generating || saving} onClick={() => setDraft(previous => ({ ...previous, question }))}>{question}</button>)}</div>
      <div className="ai-compose-actions"><label className="ai-model"><span>回答模型</span><select aria-label="回答模型" disabled={generating || loading || !catalog?.available} value={draft.model} onChange={event => setDraft(previous => ({ ...previous, model: event.target.value }))}>{!catalog?.models.length && <option value="">{loading ? '读取模型中…' : '暂不可用'}</option>}{catalog?.models.map(model => <option key={model} value={model}>{model}</option>)}</select></label>{generating ? <button key="stop" type="button" className="subtle-button" onClick={event => { event.preventDefault(); controller.current?.abort(); setDraft(previous => ({ ...previous, status: 'stopped' })); }}><Square size={13}/>停止生成</button> : <button key="ask" type="submit" className="primary-button" disabled={!draft.question.trim() || !catalog?.available || loading || saving}><Send size={14}/>{draft.answer ? '继续提问' : '发送问题'}</button>}</div>
    </form>
    {error && <div className="ai-error" role="alert"><span>{error}</span>{!generating && <button onClick={() => { if (!catalog?.available) loadModels(); else void ask(); }}><RefreshCw size={13}/>重试</button>}</div>}
    {draft.history.length > 0 && <details className="ai-history"><summary>之前的问答（{draft.history.length}）</summary>{draft.history.map((turn, index) => <div key={index}><strong>{turn.question}</strong><p>{turn.answer}</p></div>)}</details>}
    {(draft.answer || generating) && <section className="ai-answer"><div className="ai-answer-heading"><span><Sparkles size={15}/>AI 回答</span><span role="status">{generating ? <><Loader2 size={13} className="spin"/>正在生成…</> : draft.status === 'done' ? '回答完成' : '回答未完成'}</span></div><article className="markdown-body" onClick={event => { const link = (event.target as Element).closest('a'); if (link) { event.preventDefault(); void folio.external(link.href).catch(() => {}); } }} dangerouslySetInnerHTML={{ __html: answerHTML }}/></section>}
    {draft.answer && <div className="ai-result-actions"><button className="subtle-button" disabled={generating || saving} onClick={() => { void folio.copy(draft.answer).then(() => setCopied(true)).catch(error => setError((error as Error).message)); }}>{copied ? <Check size={14}/> : <Copy size={14}/>} {copied ? '已复制' : '复制回答'}</button><button className="subtle-button" disabled={generating || saving || readonly} onClick={() => { void onAppend(result()).catch(error => setError((error as Error).message)); }}><FilePlus2 size={14}/>加入源文草稿</button><button className="primary-button" disabled={generating || saving} onClick={() => { setSaving(true); void onComment(result()).catch(error => setError((error as Error).message)).finally(() => setSaving(false)); }}>{saving ? <Loader2 size={14} className="spin"/> : <MessageSquarePlus size={14}/>}保存为旁注</button></div>}
    <p className="ai-note">发送后，问题和选区上下文将交给 OpenAI。回答可保存为旁注，或加入源文草稿后检查、保存。</p>
  </Modal>;
}
