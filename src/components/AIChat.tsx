import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Check, Copy, Expand, Loader2, MessageSquarePlus, Quote, RefreshCw, Send, Settings2, Sparkles, Square, X } from 'lucide-react';
import type { Anchor, ReaderDocument } from '../types';
import { request } from '../cloud/bridge';
import { streamAnswer, type AIContext, type AISkill, type AITurn, type ChatPage, type ChatTurn, type ModelCatalog } from '../cloud/ai';
import { renderMarkdown } from '../lib/markdown';
import { folio } from '../platform';
import { IconButton, StyledSelect } from './UI';

interface Props {
  document: ReaderDocument; active: boolean; dirty: boolean; skillsRevision: number;
  reference?: { anchor: Anchor; scope: 'selection' | 'document'; nonce: number; version: string };
  onManageSkills: () => void; onExpand: (context: AIContext) => void;
  onSupplement: (turn: ChatTurn) => void; onComment: (turn: ChatTurn) => Promise<void>;
  onLocate: (anchor: Anchor) => void;
  onCurrentAnchor: () => Anchor | null;
}
interface LocalDraft { question: string; anchor?: Anchor; anchorVersion?: string; scope: 'selection' | 'document'; model: string; skillIds?: string[]; pending: ChatTurn[] }
const cacheKey = (path: string) => 'folio-chat:' + path;
function restore(path: string): LocalDraft {
  const empty: LocalDraft = { question: '', scope: 'document', model: '', pending: [] };
  try {
    const cached = JSON.parse(localStorage.getItem(cacheKey(path)) || 'null');
    if (!cached || typeof cached.question !== 'string' || !Array.isArray(cached.pending)) return empty;
    return { ...empty, ...cached, pending: cached.pending.filter((turn: ChatTurn) => turn?.context?.path === path && typeof turn.id === 'string' && typeof turn.question === 'string' && typeof turn.answer === 'string').map((turn: ChatTurn) => ({ ...turn, synced: false, status: turn.status === 'generating' ? 'stopped' : turn.status })) };
  } catch { return empty; }
}
const ordered = (turns: ChatTurn[]) => [...turns].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id));
function Answer({ text }: { text: string }) {
  const html = useMemo(() => renderMarkdown(text, '').html, [text]);
  return <article className="markdown-body chat-answer" onClick={event => { const link = (event.target as Element).closest('a'); if (link) { event.preventDefault(); void folio.external(link.href).catch(() => {}); } }} dangerouslySetInnerHTML={{ __html: html }}/>;
}

export default function AIChat(props: Props) {
  const doc = props.document;
  const [initial] = useState(() => restore(doc.path));
  const [turns, setTurns] = useState<ChatTurn[]>(initial.pending);
  const [question, setQuestion] = useState(initial.question);
  const [anchor, setAnchor] = useState<Anchor | undefined>(initial.anchor);
  const [anchorVersion, setAnchorVersion] = useState(initial.anchorVersion || doc.version);
  const [scope, setScope] = useState<'selection' | 'document'>(initial.scope);
  const [model, setModel] = useState(initial.model);
  const [skillIds, setSkillIds] = useState<string[] | undefined>(initial.skillIds);
  const [catalog, setCatalog] = useState<ModelCatalog | null>(null);
  const [skills, setSkills] = useState<AISkill[]>([]);
  const [loading, setLoading] = useState(true);
  const [loaded, setLoaded] = useState(false);
  const [hasMore, setHasMore] = useState(false);
  const [error, setError] = useState('');
  const [syncError, setSyncError] = useState('');
  const [actionError, setActionError] = useState('');
  const [copied, setCopied] = useState('');
  const [savingComment, setSavingComment] = useState('');
  const [storageError, setStorageError] = useState(false);
  const scrollRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const turnsRef = useRef(turns); turnsRef.current = turns;
  const alive = useRef(true), stickToBottom = useRef(true), fetching = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const posting = useRef(new Set<string>());
  const sequence = useRef<number | null>(null);
  const generating = turns.some(turn => turn.status === 'generating');
  const busy = generating || !!savingComment;
  const pending = turns.filter(turn => !turn.synced);
  const context = (): AIContext => ({ path: doc.path, version: scope === 'selection' ? anchorVersion : doc.version, title: doc.name, scope, anchor: scope === 'selection' && anchor ? anchor : props.onCurrentAnchor() || { quote: doc.name, start: 0, prefix: '', suffix: '' } });

  const syncTurn = useCallback(async (turn: ChatTurn) => {
    if (turn.status === 'generating' || turn.synced || posting.current.has(turn.id)) return;
    posting.current.add(turn.id);
    try {
      const saved = await request<ChatTurn>('/api/ai/conversations', 'POST', { path: turn.context.path, turn });
      if (alive.current) { setTurns(current => current.map(item => item.id === turn.id ? { ...saved, synced: true } : item)); setSyncError(''); }
    } catch (error) { if (alive.current) setSyncError((error as Error).message); }
    finally { posting.current.delete(turn.id); }
  }, []);

  const loadHistory = useCallback(async (before?: string) => {
    if (fetching.current) return;
    fetching.current = true;
    const incremental = !before && sequence.current !== null;
    const query = new URLSearchParams({ path: doc.path, ...(before ? { before } : incremental ? { after: String(sequence.current) } : {}) });
    try {
      const page = await request<ChatPage>('/api/ai/conversations?' + query);
      if (!alive.current) return;
      if (page.turns.length) setTurns(current => {
        const merged = new Map(current.map(turn => [turn.id, turn]));
        for (const turn of page.turns) if (!merged.has(turn.id) || merged.get(turn.id)?.synced) merged.set(turn.id, { ...turn, synced: true });
        return ordered([...merged.values()]);
      });
      if (before || !incremental) setHasMore(page.hasMore);
      if (!before) sequence.current = page.sequence;
      setLoaded(true); setSyncError('');
      for (const turn of turnsRef.current) if (!turn.synced && turn.status !== 'generating') void syncTurn(turn);
    } catch (error) { if (alive.current) setSyncError((error as Error).message); }
    finally { fetching.current = false; }
  }, [doc.path, syncTurn]);

  useEffect(() => { alive.current = true; return () => { alive.current = false; controller.current?.abort(); }; }, []);
  useEffect(() => {
    if (!props.active) return;
    setLoading(true);
    void Promise.allSettled([request<ModelCatalog>('/api/ai/models'), request<{ skills: AISkill[] }>('/api/ai/skills')]).then(([models, savedSkills]) => {
      if (!alive.current) return;
      if (models.status === 'fulfilled') { setCatalog(models.value); setModel(current => models.value.models.includes(current) ? current : models.value.default_model || ''); }
      else setError(models.reason.message);
      if (savedSkills.status === 'fulfilled') { setSkills(savedSkills.value.skills); setSkillIds(current => current === undefined ? savedSkills.value.skills.filter(skill => skill.enabled).slice(0, 8).map(skill => skill.id) : current.filter(id => savedSkills.value.skills.some(skill => skill.id === id))); }
      else setError(savedSkills.reason.message);
      setLoading(false);
    });
  }, [props.active, props.skillsRevision]);
  useEffect(() => {
    if (!props.active) return;
    void loadHistory();
    const refresh = () => { if (globalThis.document.visibilityState !== 'hidden') void loadHistory(); };
    const timer = setInterval(refresh, 5000);
    window.addEventListener('focus', refresh);
    return () => { clearInterval(timer); window.removeEventListener('focus', refresh); };
  }, [props.active, loadHistory]);
  useEffect(() => {
    if (!props.reference) return;
    setAnchor(props.reference.anchor); setAnchorVersion(props.reference.version); setScope(props.reference.scope); setError('');
    requestAnimationFrame(() => inputRef.current?.focus({ preventScroll: true }));
  }, [props.reference?.nonce]);
  useEffect(() => {
    try { localStorage.setItem(cacheKey(doc.path), JSON.stringify({ question, anchor, anchorVersion, scope, model, skillIds, pending })); setStorageError(false); }
    catch { setStorageError(true); }
  }, [question, anchor, anchorVersion, scope, model, skillIds, turns, doc.path]);
  useEffect(() => {
    if (stickToBottom.current && props.active) { const scroller = scrollRef.current; if (scroller) scroller.scrollTop = scroller.scrollHeight; }
  }, [turns, props.active]);

  async function ask() {
    if (!question.trim() || busy || loading || !catalog?.available || !loaded || controller.current) return;
    if (scope === 'selection' && !anchor) { setError('请先选择正文中的一段文字'); return; }
    if (scope === 'selection' && anchorVersion !== doc.version) { setError('原文已更新，请重新选择文字，或切换为文档全文'); return; }
    if (scope === 'document' && props.dirty) { setError('请先保存源文修改，再对全文提问'); return; }
    const selected = context();
    if (new TextEncoder().encode(selected.anchor.quote).length > 24000) { setError('选中文字较长，请缩小选区后提问'); return; }
    const history: AITurn[] = turnsRef.current.filter(turn => turn.answer && turn.status !== 'generating').slice(-4).map(turn => ({ question: turn.context.scope === 'selection' ? `引用文字：${turn.context.anchor.quote}\n\n${turn.question}` : turn.question, answer: turn.answer + (turn.status === 'done' ? '' : '\n（上一轮回答尚未完成）') }));
    while (history.length && new TextEncoder().encode(JSON.stringify(history)).length > 55000) history.shift();
    let turn: ChatTurn = { id: crypto.randomUUID(), context: selected, question: question.trim(), answer: '', model, skillIds: skillIds || [], status: 'generating', createdAt: Date.now(), synced: false };
    const active = new AbortController(); controller.current = active;
    stickToBottom.current = true; setError(''); setActionError(''); setQuestion(''); setTurns(current => [...current, turn]);
    try {
      await streamAnswer(selected, turn.question, model, history, active.signal, delta => {
        turn = { ...turn, answer: turn.answer + delta };
        if (alive.current) setTurns(current => current.map(item => item.id === turn.id ? turn : item));
      }, turn.skillIds);
      turn = { ...turn, status: 'done' };
    } catch (error) {
      turn = { ...turn, status: active.signal.aborted ? 'stopped' : 'error' };
      if (alive.current && !active.signal.aborted) setError((error as Error).message);
    } finally {
      if (controller.current === active) controller.current = null;
      if (alive.current) { setTurns(current => current.map(item => item.id === turn.id ? turn : item)); void syncTurn(turn); }
    }
  }

  return <section className="ai-chat" aria-label={`与 ${doc.name} 对话`}>
    <div className="chat-document"><span title={doc.name}>{doc.name}</span><IconButton label="展开提问窗口" onClick={() => props.onExpand({ ...context(), initialQuestion: question, initialModel: model, initialSkillIds: skillIds })} disabled={busy}><Expand size={14}/></IconButton></div>
    <div className="chat-messages" ref={scrollRef} onScroll={event => { const el = event.currentTarget; stickToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
      {hasMore && <button className="chat-load-more" onClick={() => { stickToBottom.current = false; const first = turns.find(turn => turn.synced); if (first) void loadHistory(first.id); }}>加载更早的对话</button>}
      {!turns.length && <div className="chat-empty"><Sparkles size={26}/><h3>边读边问</h3><p>选中正文后点击「提问」，引用这段文字继续聊；也可以直接结合全文提问。</p></div>}
      {turns.map(turn => <section className="chat-turn" data-chat-turn={turn.id} key={turn.id}>
        <div className="chat-question">{turn.context.scope === 'selection' && <button className="chat-turn-quote" onClick={() => props.onLocate(turn.context.anchor)} title="定位到引用文字"><Quote size={12}/><span>{turn.context.anchor.quote}</span></button>}<p>{turn.question}</p></div>
        <div className="chat-response"><div className="chat-response-label"><span><Sparkles size={13}/>Folio AI</span><small>{turn.model}</small></div><Answer text={turn.answer}/><span className="chat-turn-status" role="status">{turn.status === 'generating' ? <><Loader2 size={12} className="spin"/>正在生成…</> : turn.status === 'done' ? '回答完成' : '回答未完成'}</span>
          {turn.answer && turn.status !== 'generating' && <div className="chat-turn-actions"><button onClick={() => { void folio.copy(turn.answer).then(() => setCopied(turn.id)).catch(error => setActionError((error as Error).message)); }}>{copied === turn.id ? <Check size={13}/> : <Copy size={13}/>}复制</button><button disabled={!!savingComment} onClick={() => { setSavingComment(turn.id); void props.onComment(turn).catch(error => setActionError((error as Error).message)).finally(() => { if (alive.current) setSavingComment(''); }); }}>{savingComment === turn.id ? <Loader2 size={13} className="spin"/> : <MessageSquarePlus size={13}/>}存为旁注</button><button disabled={turn.status !== 'done' || doc.readonly || generating} onClick={() => props.onSupplement(turn)}><Sparkles size={13}/>补充到文档</button></div>}
        </div>
      </section>)}
      {actionError && <p className="chat-error" role="alert">{actionError}</p>}
    </div>
    <form className="chat-composer" onSubmit={event => { event.preventDefault(); void ask(); }}>
      {scope === 'selection' && anchor && <div className="chat-reference"><Quote size={13}/><span>{anchor.quote}</span><IconButton label="移除选区引用" onClick={() => { setAnchor(undefined); setScope('document'); }}><X size={13}/></IconButton></div>}
      <textarea ref={inputRef} aria-label="AI 对话内容" rows={3} value={question} disabled={busy} maxLength={4000} placeholder={scope === 'selection' ? '针对引用的文字，继续提问…' : '结合文档全文，提出你的问题…'} onChange={event => setQuestion(event.target.value)} onKeyDown={event => { if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') { event.preventDefault(); void ask(); } }}/>
      <div className="chat-compose-options"><label><span>回答模型</span><StyledSelect aria-label="对话模型" disabled={busy || loading || !catalog?.available} value={model} onChange={event => setModel(event.target.value)}>{!catalog?.models.length && <option value="">{loading ? '读取模型中…' : '暂不可用'}</option>}{catalog?.models.map(model => <option key={model} value={model}>{model}</option>)}</StyledSelect></label><label><span>参考范围</span><StyledSelect aria-label="对话参考范围" value={scope} disabled={busy} onChange={event => setScope(event.target.value as typeof scope)}><option value="document">文档全文</option>{anchor && <option value="selection">选区上下文</option>}</StyledSelect></label></div>
      <details className="chat-skills"><summary>使用 Skill <span>{skillIds?.length || 0}</span></summary><div className="ai-skill-chips">{skills.map(skill => <label key={skill.id}><input type="checkbox" checked={skillIds?.includes(skill.id) || false} disabled={busy || (skillIds?.length || 0) >= 8 && !skillIds?.includes(skill.id)} onChange={event => setSkillIds(current => event.target.checked ? [...current || [], skill.id] : current?.filter(id => id !== skill.id))}/><span>{skill.name}</span></label>)}{!skills.length && <span className="ai-note">尚未配置 Skill</span>}</div><button type="button" onClick={props.onManageSkills} disabled={busy}><Settings2 size={12}/>管理 Skill</button></details>
      {error && <p className="chat-error" role="alert">{error}</p>}
      {syncError && <div className="chat-error" role="alert"><span>{syncError}。对话草稿已保留在本机。</span><button type="button" onClick={() => void loadHistory()}><RefreshCw size={12}/>重新同步</button></div>}
      {storageError && <p className="chat-error" role="alert">本机草稿空间不足，请复制尚未同步的回答。</p>}
      <div className="chat-send-row"><small>{generating ? '正在回答当前问题' : !loaded ? '读取云端对话中' : pending.length ? '对话同步中' : '对话已同步到云端'}</small>{generating ? <button type="button" className="subtle-button" onClick={() => controller.current?.abort()}><Square size={13}/>停止生成</button> : <button type="submit" className="primary-button compact" disabled={!question.trim() || busy || loading || !loaded || !catalog?.available}><Send size={14}/>发送</button>}</div>
      <p className="chat-privacy">发送问题、{scope === 'selection' ? '选区上下文' : '文档全文'}和所选 Skill 给 OpenAI</p>
    </form>
  </section>;
}
