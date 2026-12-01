import { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowLeft, Braces, Check, Copy, FilePlus2, Loader2, MessageSquarePlus, RefreshCw, Send, Settings2, Sparkles, Square } from 'lucide-react';
import { Modal, StyledSelect } from './UI';
import SkillsPanel from './Skills';
import AISupplement from './AISupplement';
import CacheUsage from './CacheUsage';
import ChatMedia from './ChatMedia';
import ReasoningPanel from './ReasoningPanel';
import ModelPicker from './ModelPicker';
import MCPManager, { MCPPicker } from './MCP';
import { mcpServers, type MCPServer, type MCPActivity } from '../cloud/mcp';
import ContextUsage from './ContextUsage';
import TurnContext from './TurnContext';
import { contextRequest, contextUsage, type ContextUsageData } from '../cloud/context';
import { pendingChatTurns } from '../cloud/chat-storage';
import { maxChatFileBytes, uploadChatFile } from '../cloud/chat-media';
import { folio } from '../platform';
import { request } from '../cloud/bridge';
import { streamAnswer, type AIContext, type AIResult, type AISkill, type AITurn, type ChatUsage, type ModelCatalog, type SupplementPreview, type ChatTurn, type ChatAttachment } from '../cloud/ai';
import { renderMarkdown } from '../lib/markdown';

type Status = 'idle' | 'generating' | 'done' | 'stopped' | 'error';
interface Draft { mcpIds?: string[]; lastTurnId?: string; traceId?: string; contextUsage?: ContextUsageData; truncateHistory?: boolean; question: string; answer: string; reasoning: string; asked: string; model: string; reasoningEffort: string; answerModel: string; usage?: ChatUsage; history: AITurn[]; status: Status; scope: 'selection' | 'document'; skillIds?: string[]; attachments?: ChatAttachment[]; answeredAttachments?: ChatAttachment[] }
interface Props {
  context: AIContext; readonly: boolean; dirty: boolean; onClose: () => void;
  onComment: (result: AIResult) => Promise<void>; onAppend: (result: AIResult) => Promise<void>;
  onApply: (preview: SupplementPreview) => Promise<void>; onTurn?: (turn: ChatTurn) => Promise<unknown>;
}
export default function AskAI({ context, readonly, dirty, onClose, onComment, onAppend, onApply, onTurn }: Props) {
  const baseDraftKey = `${context.path}:${context.scope || 'selection'}:${context.anchor.start}:${context.anchor.quote.slice(0, 160)}`;
  const draftKey = context.sessionId ? baseDraftKey + ':' + context.sessionId + (context.commentCitation ? ':'+context.commentCitation.threadId+':'+(context.commentCitation.messageId||'thread') : '') : baseDraftKey;
  const [draft, setDraft] = useState<Draft>(() => {
    const empty: Draft = { question: context.initialQuestion || '', answer: '', reasoning: '', asked: '', model: context.initialModel || '', reasoningEffort: context.initialReasoningEffort || '', skillIds: context.initialSkillIds, mcpIds: context.initialMCPIds, answerModel: '', history: context.initialHistory || [], attachments: context.initialAttachments || [], status: 'idle', scope: context.scope === 'document' ? 'document' : 'selection' };
    try {
      const drafts = JSON.parse(localStorage.getItem('folio-ai-drafts') || '{}');
      const value = drafts[draftKey] || ((!context.sessionId || context.isDefaultSession) ? drafts[baseDraftKey] || (context.scope !== 'document' ? drafts[`${context.path}:${context.anchor.start}:${context.anchor.quote.slice(0, 160)}`] : undefined) : undefined);
      return value ? { ...empty, ...value, question: context.initialQuestion || value.question, model: context.initialModel || value.model, reasoningEffort: context.initialReasoningEffort || value.reasoningEffort || '', skillIds: context.initialSkillIds || value.skillIds, mcpIds: context.initialMCPIds || value.mcpIds, attachments: context.initialAttachments?.length ? context.initialAttachments : value.attachments || [], history: context.initialHistory?.length ? context.initialHistory : value.history || [], status: value.status === 'generating' ? 'stopped' : value.status } : empty;
    } catch { return empty; }
  });
  const [catalog, setCatalog] = useState<ModelCatalog | null>(null);
  const [skills, setSkills] = useState<AISkill[]>([]);
  const [skillError, setSkillError] = useState('');
  const [skillsLoading, setSkillsLoading] = useState(true);
  const [mcpList, setMCPList] = useState<MCPServer[]>([]);
  const [managingMCP, setManagingMCP] = useState(false);
  const [mcpActivities, setMCPActivities] = useState<MCPActivity[]>([]);
  const [managing, setManaging] = useState(false);
  const [inspecting, setInspecting] = useState(false);
  const [supplementing, setSupplementing] = useState(false);
  const [organizing, setOrganizing] = useState(false);
  const [error, setError] = useState('');
  const [uploading,setUploading]=useState(false);
  const uploadController=useRef<AbortController|null>(null);
  const [loading, setLoading] = useState(true);
  const [saving, setSaving] = useState(false);
  const [copied, setCopied] = useState(false);
  const controller = useRef<AbortController | null>(null);
  const answerRef = useRef(draft.answer);
  const reasoningRef = useRef(draft.reasoning || '');
  const aliveRef = useRef(true);
  const generating = draft.status === 'generating';
  const blocked = generating || saving || organizing || uploading;
  const answerHTML = useMemo(() => renderMarkdown(draft.answer, '').html, [draft.answer]);
  const selectedDetail = catalog?.model_details?.[draft.model];
  const reasoningOptions = selectedDetail?.reasoning_effort ?? [];
  const reasoningKey = reasoningOptions.join(',');
  const modelOptionLabel = (id: string) => {
    const detail = catalog?.model_details?.[id];
    const name = detail?.label || id;
    const badges = [detail?.multimodal ? '多模态' : '', detail?.context_label || ''].filter(Boolean);
    return badges.length ? `${name} · ${badges.join(' · ')}` : name;
  };
  function loadModels() {
    setLoading(true); setError('');
    void request<ModelCatalog>('/api/ai/models').then(value => {
      if (!aliveRef.current) return;
      setCatalog(value);
      if (!value.available) { setError('AI 服务尚未配置，请稍后再试'); return; }
      setDraft(previous => ({ ...previous, model: value.models.includes(previous.model) ? previous.model : value.default_model }));
    }).catch(error => { if (aliveRef.current) setError((error as Error).message); }).finally(() => { if (aliveRef.current) setLoading(false); });
  }
  function loadSkills() {
    setSkillsLoading(true); setSkillError('');
    void request<{ skills: AISkill[] }>('/api/ai/skills').then(value => {
      if (!aliveRef.current) return;
      setSkills(value.skills);
      setDraft(previous => ({ ...previous, skillIds: previous.skillIds === undefined ? value.skills.filter(skill => skill.enabled).slice(0, 8).map(skill => skill.id) : previous.skillIds.filter(id => value.skills.some(skill => skill.id === id)) }));
    }).catch(error => { if (aliveRef.current) setSkillError((error as Error).message); }).finally(() => { if (aliveRef.current) setSkillsLoading(false); });
  }
  function loadMCP() { void mcpServers().then(value => { if (!aliveRef.current) return; setMCPList(value.servers); setDraft(previous => ({...previous,mcpIds:previous.mcpIds===undefined ? value.servers.filter(item=>item.enabled&&item.default).slice(0,8).map(item=>item.id) : previous.mcpIds.filter(id=>value.servers.some(item=>item.id===id&&item.enabled))})); }).catch(error=>{if(aliveRef.current)setError(error.message);}); }
  useEffect(() => { aliveRef.current = true; loadModels(); loadSkills(); loadMCP(); return () => { aliveRef.current = false; controller.current?.abort(); uploadController.current?.abort(); }; }, []);
  useEffect(() => {
    try {
      const drafts = JSON.parse(localStorage.getItem('folio-ai-drafts') || '{}');
      delete drafts[draftKey]; drafts[draftKey] = draft;
      localStorage.setItem('folio-ai-drafts', JSON.stringify(Object.fromEntries(Object.entries(drafts).slice(-5))));
    } catch { /* The visible answer remains available to copy or save. */ }
  }, [draft, draftKey]);
  useEffect(() => {
    if (catalog?.models.includes(draft.model) && draft.reasoningEffort && !reasoningOptions.includes(draft.reasoningEffort)) setDraft(previous => ({ ...previous, reasoningEffort: '' }));
  }, [catalog, draft.model, reasoningKey, draft.reasoningEffort]);
  async function addFiles(files: File[]) {
    if(blocked || !context.sessionId || !files.length) return;
    if((draft.attachments?.length||0)+files.length>8){setError('每次最多发送 8 个附件');return;}
    if((draft.attachments||[]).reduce((n,f)=>n+f.size,0)+files.reduce((n,f)=>n+f.size,0)>maxChatFileBytes){setError('本次附件合计不能超过 18 MiB');return;}
    const active=new AbortController();uploadController.current=active;setUploading(true);setError('');
    try{for(const file of files){const saved=await uploadChatFile(file,context.path,context.sessionId,active.signal);if(aliveRef.current)setDraft(old=>({...old,attachments:[...old.attachments||[],saved]}));}}
    catch(error){if(aliveRef.current&&!active.signal.aborted)setError((error as Error).message);}
    finally{if(aliveRef.current)setUploading(false);if(uploadController.current===active)uploadController.current=null;}
  }
  async function ask() {
    const files=draft.attachments||[];
    const question = draft.question.trim() || (files.length ? '请分析附件：'+files.map(file=>file.name).join('、') : '');
    if (!question || blocked || skillsLoading || !catalog?.available) return;
    if (draft.scope === 'document' && dirty) { setError('源文有未保存的修改，请先保存，再重新打开全文提问'); return; }
    if (new TextEncoder().encode(context.anchor.quote).length > 24000) { setError('选中文字较长，请缩小选区后提问'); return; }
    const history = [...draft.history];
    if(draft.answer&&draft.asked&&!history.some(turn=>turn.question===draft.asked&&turn.answer===draft.answer)) history.push({question:draft.asked,answer:draft.answer});

    const active = new AbortController(); controller.current = active; answerRef.current = ''; reasoningRef.current = '';
    const cleanContext:AIContext={path:context.path,version:context.version,title:context.title,anchor:context.anchor,scope:draft.scope,commentCitation:context.commentCitation};
    const turn:ChatTurn={id:crypto.randomUUID(),sessionId:context.sessionId,context:cleanContext,question,answer:'',reasoning:'',model:draft.model,skillIds:draft.skillIds||[],mcpIds:draft.mcpIds,attachments:files,createdAt:Date.now(),status:'generating'};
    setError(''); setCopied(false); setSupplementing(false); setMCPActivities([]);
    setDraft(previous => ({ ...previous, answer: '', reasoning: '', asked: question, answerModel: draft.model, history, attachments:[],answeredAttachments:files,status: 'generating', usage: undefined, traceId: undefined, contextUsage: undefined, lastTurnId: turn.id, truncateHistory: false }));
    try {
      const usage = await streamAnswer({ ...context, scope: draft.scope }, question, draft.model, draft.reasoningEffort, history, active.signal, text => {
        if (controller.current !== active) return;
        answerRef.current += text;turn.answer=answerRef.current;
        if (aliveRef.current) setDraft(previous => ({ ...previous, answer: answerRef.current }));
      }, text => {
        if (controller.current !== active) return;
        reasoningRef.current = (reasoningRef.current + text);
        turn.reasoning = reasoningRef.current;
        if (aliveRef.current) setDraft(previous => ({ ...previous, reasoning: reasoningRef.current }));
      }, draft.skillIds || [],files.map(file=>file.id), { mcpIds: draft.mcpIds, onTool: activity => setMCPActivities(current => [...current.filter(item=>item.id!==activity.id),activity]), turnId: turn.id, pendingTurns: context.sessionId ? pendingChatTurns(context.path, context.sessionId) : [], truncateHistory: draft.truncateHistory,
        onTrace: traceId => { turn.traceId = traceId; if (aliveRef.current && controller.current === active) setDraft(previous => ({ ...previous, traceId })); },
        onContext: plan => { turn.contextUsage = contextUsage(plan); if (aliveRef.current && controller.current === active) setDraft(previous => ({ ...previous, contextUsage: turn.contextUsage })); }
      });
      turn.status='done';
      turn.usage=usage;
      if (aliveRef.current && controller.current === active) setDraft(previous => ({ ...previous, status: 'done', usage }));
    } catch (error) {
      turn.status=active.signal.aborted?'stopped':'error';
      if (aliveRef.current && controller.current === active) {
        setDraft(previous => ({ ...previous, status: turn.status as Status }));
        if (!active.signal.aborted) setError((error as Error).message);
      }
    } finally {
      if (aliveRef.current) setMCPActivities(current=>current.map(item=>['connecting','running'].includes(item.status)?{...item,status:'error',text:active.signal.aborted?'调用已停止':'调用未完成'}:item));
      if (controller.current === active) controller.current = null;
      if(onTurn&&context.sessionId) void onTurn(turn).catch(error=>{if(aliveRef.current)setError('问答尚未同步，已保留本机草稿：'+(error as Error).message);});
    }
  }

  const result = (): AIResult => ({ turnId: draft.lastTurnId, question: draft.asked, answer: draft.answer, model: draft.answerModel || draft.model, complete: draft.status === 'done' });
  const previewHistory = [...draft.history];
  if (draft.answer && draft.asked && !previewHistory.some(turn => turn.question === draft.asked && turn.answer === draft.answer)) previewHistory.push({ question: draft.asked, answer: draft.answer });
  const previewInput = contextRequest({ context: { ...context, scope: draft.scope }, question: draft.question.trim() || (draft.attachments?.length ? '请分析附件：' + draft.attachments.map(file => file.name).join('、') : ''), model: draft.model, reasoningEffort: draft.reasoningEffort, history: previewHistory, skillIds: draft.skillIds || [], mcpIds: draft.mcpIds || [], attachmentIds: draft.attachments?.map(file => file.id) || [], pendingTurns: context.sessionId ? pendingChatTurns(context.path, context.sessionId) : [], truncateHistory: draft.truncateHistory });
  return <Modal title={inspecting ? '本轮调用上下文' : managing ? '配置 AI Skill' : context.scope === 'document' ? '对全文提问' : '对这段文字提问'} className={inspecting ? 'ai-modal turn-context-modal' : 'ai-modal'} onClose={saving ? () => {} : onClose}>
    {inspecting && draft.lastTurnId ? <><button type="button" className="turn-context-back" onClick={() => setInspecting(false)}><ArrowLeft size={14}/>返回提问</button><TurnContext path={context.path} sessionId={context.sessionId} turnId={draft.lastTurnId} traceId={draft.traceId}/></> : managingMCP ? <><button className="subtle-button skills-back" onClick={() => {setManagingMCP(false);loadMCP();}}><ArrowLeft size={14}/>返回提问</button><MCPManager onChange={loadMCP}/></> : managing ? <><button className="subtle-button skills-back" onClick={() => { setManaging(false); loadSkills(); }}><ArrowLeft size={14}/>返回提问</button><SkillsPanel onChange={loadSkills}/></> : <>
      <div className="ai-context"><span><Sparkles size={14}/>{context.scope === 'document' ? '当前文档' : '选中的文字'}</span><blockquote>{context.commentCitation ? `旁注 · ${context.commentCitation.author}\n${context.commentCitation.text}` : context.scope === 'document' ? context.title : context.anchor.quote}</blockquote></div>
      <form className="ai-question-form" onSubmit={event => { event.preventDefault(); void ask(); }}>
        <label htmlFor="ai-question">你的问题</label>
        <textarea id="ai-question" aria-label="向 AI 提问" value={draft.question} maxLength={4000} onPaste={event=>{if(event.clipboardData.files.length){event.preventDefault();void addFiles([...event.clipboardData.files]);}}} placeholder={draft.scope === 'document' ? '结合全文，提出问题或找出值得补充的知识点…' : '解释一下这段话，或补充一个具体的例子…'} onChange={event => setDraft(previous => ({ ...previous, question: event.target.value }))} onKeyDown={event => { if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return; if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); void ask(); } }}/>
        <ChatMedia files={draft.attachments||[]} onAdd={context.sessionId ? files=>void addFiles(files) : undefined} onRemove={id=>setDraft(old=>({...old,attachments:old.attachments?.filter(file=>file.id!==id)}))} disabled={blocked} uploading={uploading} onError={setError}/>
      <div className="ai-suggestions">{(draft.scope === 'document' ? ['梳理全文的关键观点', '还有哪些值得补充的问题', '检查相关解释是否完整'] : ['通俗解释这段话', '举一个具体的例子', '补充相关细节与注意事项']).map(question => <button type="button" key={question} disabled={blocked} onClick={() => setDraft(previous => ({ ...previous, question }))}>{question}</button>)}</div>
        <div className="ai-skill-picker"><div><span>使用 Skill <small>{draft.skillIds?.length || 0} / 8</small></span><button type="button" disabled={blocked} onClick={() => setManaging(true)}><Settings2 size={13}/>管理 Skill</button></div><div className="ai-skill-chips">{skills.map(skill => <label key={skill.id} title={skill.name}><input type="checkbox" checked={draft.skillIds?.includes(skill.id) || false} disabled={blocked || skillsLoading || (draft.skillIds?.length || 0) >= 8 && !draft.skillIds?.includes(skill.id)} onChange={event => { const checked = event.target.checked; setDraft(previous => ({ ...previous, skillIds: checked ? [...previous.skillIds || [], skill.id] : previous.skillIds?.filter(id => id !== skill.id) })); }}/><span>{skill.name}</span></label>)}{!skills.length && <span className="ai-note">{skillsLoading ? '读取 Skill 中…' : '可在管理中添加回答规则'}</span>}</div>{skillError && <p className="ai-error" role="alert">{skillError}<button type="button" onClick={loadSkills}>重新读取</button></p>}</div>
        <div className="ai-compose-actions"><MCPPicker onOpen={loadMCP} servers={mcpList} selected={draft.mcpIds || []} onChange={ids=>setDraft(previous=>({...previous,mcpIds:ids}))} onManage={()=>setManagingMCP(true)} disabled={blocked}/><div className="ai-compose-fields"><div className="ai-model"><span>回答模型</span><div className="ai-model-context-row"><ContextUsage input={previewInput} window={selectedDetail?.context_window} usage={draft.answerModel === draft.model ? draft.usage : undefined} lastContext={draft.contextUsage} generating={generating} disabled={loading || !catalog?.available} truncate={!!draft.truncateHistory} onTruncate={value => setDraft(previous => ({ ...previous, truncateHistory: value }))}/><ModelPicker models={catalog?.models || []} details={catalog?.model_details} value={draft.model} effort={draft.reasoningEffort} loading={loading} disabled={blocked || loading || !catalog?.available} onChange={(nextModel, nextEffort) => setDraft(previous => ({ ...previous, model: nextModel, reasoningEffort: nextEffort }))}/></div></div><label className="ai-scope"><span>参考范围</span><StyledSelect aria-label="参考范围" value={draft.scope} disabled={blocked || context.scope === 'document'} onChange={event => setDraft(previous => ({ ...previous, scope: event.target.value as Draft['scope'] }))}>{context.scope !== 'document' && <option value="selection">选区上下文</option>}<option value="document">文档全文</option></StyledSelect></label></div>{generating ? <button key="stop" type="button" className="subtle-button" onClick={event => { event.preventDefault(); controller.current?.abort(); setDraft(previous => ({ ...previous, status: 'stopped' })); }}><Square size={13}/>停止生成</button> : <button key="ask" type="submit" className="primary-button" disabled={(!draft.question.trim() && !draft.attachments?.length) || !catalog?.available || loading || skillsLoading || blocked}><Send size={14}/>{draft.answer ? '继续提问' : '发送问题'}</button>}</div>
      </form>
      {error && <div className="ai-error" role="alert"><span>{error}</span>{!blocked && <button onClick={() => { if (!catalog?.available) loadModels(); else void ask(); }}><RefreshCw size={13}/>重试</button>}</div>}
      {!!draft.answeredAttachments?.length && <ChatMedia files={draft.answeredAttachments} onError={setError}/>}
      {draft.history.length > 0 && <details className="ai-history"><summary>之前的问答（{draft.history.length}）</summary>{draft.history.map((turn, index) => <div key={index}><strong>{turn.question}</strong><p>{turn.answer}</p></div>)}</details>}
      {(draft.answer || draft.reasoning || generating) && <section className="ai-answer"><div className="ai-answer-heading"><span><Sparkles size={15}/>AI 回答</span><span className="ai-answer-meta"><CacheUsage usage={draft.usage}/>{draft.lastTurnId && <button type="button" className="chat-context-open" aria-label="查看此轮上下文" disabled={generating} onClick={() => setInspecting(true)}><Braces size={13}/>上下文</button>}<span role="status">{generating ? <><Loader2 size={13} className="spin"/>正在生成…</> : draft.status === 'done' ? '回答完成' : '回答未完成'}</span></span></div>{!!mcpActivities.length && <div className="chat-mcp-activity" aria-label="MCP 工具调用">{mcpActivities.map(item=><div className={item.status==='error'?'is-error':''} key={item.id}>{['running','connecting'].includes(item.status)?<Loader2 size={11} className="spin"/>:<Check size={11}/>}<span>{item.server}{item.tool?' / '+item.tool:''} · {item.text}</span></div>)}</div>}<ReasoningPanel text={draft.reasoning} streaming={generating}/><article className="markdown-body" onClick={event => { const link = (event.target as Element).closest('a'); if (link) { event.preventDefault(); void folio.external(link.href).catch(() => {}); } }} dangerouslySetInnerHTML={{ __html: answerHTML }}/></section>}
      {draft.answer && <div className="ai-result-actions"><button className="subtle-button" disabled={blocked} onClick={() => { void folio.copy(draft.answer).then(() => setCopied(true)).catch(error => setError((error as Error).message)); }}>{copied ? <Check size={14}/> : <Copy size={14}/>} {copied ? '已复制' : '复制回答'}</button><button className="subtle-button" disabled={blocked || readonly} onClick={() => { void onAppend(result()).catch(error => setError((error as Error).message)); }}><FilePlus2 size={14}/>加入源文草稿</button><button className="subtle-button" disabled={blocked || readonly || draft.status !== 'done'} aria-expanded={supplementing} onClick={() => setSupplementing(value => !value)}><Sparkles size={14}/>补充到文档</button><button className="primary-button" disabled={blocked} onClick={() => { setSaving(true); void onComment(result()).catch(error => setError((error as Error).message)).finally(() => { if (aliveRef.current) setSaving(false); }); }}>{saving ? <Loader2 size={14} className="spin"/> : <MessageSquarePlus size={14}/>}保存为旁注</button></div>}
      {supplementing && draft.status === 'done' && <AISupplement context={context} result={result()} skillIds={draft.skillIds || []} model={draft.answerModel || draft.model} history={[...draft.history.map(turn => ({ question: turn.question, answer: turn.answer })), { question: draft.asked, answer: draft.answer }]} dirty={dirty} onApply={onApply} onBusy={setOrganizing}/>}
    </>}
  </Modal>;
}
