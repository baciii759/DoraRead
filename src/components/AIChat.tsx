import { createPortal } from 'react-dom';
import { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import { Braces, Check, ChevronDown, ChevronRight, Copy, Expand, History, Loader2, MessageSquarePlus, Paperclip, Plus, Quote, RefreshCw, Send, Settings2, Sparkles, Square, X } from 'lucide-react';
import type { Anchor, ReaderDocument } from '../types';
import { request } from '../cloud/bridge';
import { streamAgentTurn, type AIContext, type AIScope, type AISkill, type AITurn, type ChatPage, type ChatTurn, type ModelCatalog, type ChatSession, type SessionPage, type ChatAttachment, type CommentCitation, type AIReference, type PendingDocumentEdit } from '../cloud/ai';
import { renderMarkdown } from '../lib/markdown';
import { chatFileAccept } from '../cloud/chat-media';
import { folio } from '../platform';
import { IconButton, Modal, StyledSelect } from './UI';
import { MCPPicker } from './MCP';
import { mcpServers, type MCPServer, type MCPActivity } from '../cloud/mcp';
import ContextUsage from './ContextUsage';
import TurnContext from './TurnContext';
import { contextRequest, contextUsage } from '../cloud/context';
import ChatHistory from './ChatHistory';
import ChatMedia from './ChatMedia';
import CacheUsage from './CacheUsage';
import ReasoningPanel from './ReasoningPanel';
import FloatingMenu from './FloatingMenu';
import AgentEditTurn, { type AgentEditState } from './AgentEditTurn';
import ModelPicker from './ModelPicker';
import { uploadChatFile, maxChatFileBytes } from '../cloud/chat-media';
import { acknowledgeChatTurn, pendingChatTurns, saveChatTurn } from '../cloud/chat-storage';
import { loadAppliedEdits, type AppliedDocumentEdit } from '../cloud/edit-storage';

interface Props {
  document: ReaderDocument; active: boolean; dirty: boolean; skillsRevision: number; mcpRevision: number; onManageMCP: () => void;
  reference?: AIReference;
  sessionRequest?: { id: string; nonce: number };
  onSelectSession: (session: ChatSession) => Promise<void>;
  onLocateComment: (citation: CommentCitation) => void;
  onManageSkills: () => void; onExpand: (context: AIContext) => void;
  onSupplement: (turn: ChatTurn) => void; onComment: (turn: ChatTurn) => Promise<void>;
  pendingEdit?: PendingDocumentEdit;
  onEditProposal: (value: PendingDocumentEdit) => void; onApplyEdit: () => Promise<void>; onDiscardEdit: () => void;
  onLocate: (anchor: Anchor) => void;
  onCurrentAnchor: () => Anchor | null;
}
interface LocalDraft { mcpIds?: string[]; truncateHistory?: boolean; question: string; anchor?: Anchor; anchorVersion?: string; scope: AIScope; model: string; reasoningEffort: string; skillIds?: string[]; pending: ChatTurn[]; attachments?: ChatAttachment[]; commentCitation?: CommentCitation; edits?: Record<string, AgentEditState> }

interface QueuedAsk {
  mcpIds: string[];
  truncateHistory: boolean;
  question: string;
  attachments: ChatAttachment[];
  context: AIContext;
  model: string;
  reasoningEffort: string;
  skillIds: string[];
  edit?: { instruction: string; summary: string; previousContent: string; feedback: string[] };
}
const cacheKey = (path: string, sessionId: string) => 'folio-chat:' + path + ':' + sessionId;
const editStatuses = new Set<AgentEditState['status']>(['generating', 'done', 'error', 'stopped', 'applied', 'discarded']);
const asScope = (value: unknown): AIScope => value === 'selection' || value === 'none' ? value : 'document';
function cachedEditStates(states: Record<string, AgentEditState>) {
  return Object.fromEntries(Object.entries(states).map(([turnId, state]) => [turnId, state.preview ? { ...state, preview: { ...state.preview, content: '' } } : state]));
}
function restoredEditStates(value: unknown): Record<string, AgentEditState> {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return {};
  return Object.fromEntries(Object.entries(value).filter((entry): entry is [string, AgentEditState] => {
    const state = entry[1] as Partial<AgentEditState> | null;
    return !!state && typeof state === 'object' && editStatuses.has(state.status as AgentEditState['status'])
      && Array.isArray(state.steps) && typeof state.generated === 'number' && typeof state.error === 'string';
  }));
}
function restore(path: string, session: ChatSession): LocalDraft {
  let settings: Partial<LocalDraft> = {};
  try { settings = JSON.parse(localStorage.getItem('folio-chat-settings:' + path) || '{}'); } catch { /* Use server defaults for a new topic. */ }
  const empty: LocalDraft = { question: '', scope: 'document', model: settings.model || '', reasoningEffort: settings.reasoningEffort || '', skillIds: settings.skillIds, mcpIds: settings.mcpIds, pending: [], edits: {} };
  try {
    const own = localStorage.getItem(cacheKey(path, session.id));
    const legacy = session.isDefault && !localStorage.getItem('folio-chat-migrated:' + path) ? localStorage.getItem('folio-chat:' + path) : null;
    const cached = JSON.parse(own || legacy || 'null');
    if (!cached || typeof cached.question !== 'string' || !Array.isArray(cached.pending)) return { ...empty, pending: pendingChatTurns(path,session.id) };
    const pending = cached.pending.filter((turn: ChatTurn) => turn?.context?.path === path && (!turn.sessionId || turn.sessionId === session.id) && typeof turn.id === 'string' && typeof turn.question === 'string' && typeof turn.answer === 'string').map((turn: ChatTurn) => ({ ...turn, sessionId: session.id, synced: false, status: turn.status === 'generating' ? 'stopped' : turn.status }));
    return { ...empty, ...cached, scope: asScope(cached.scope), edits: restoredEditStates(cached.edits), pending: [...new Map([...pending,...pendingChatTurns(path,session.id)].map(turn=>[turn.id,turn])).values()] };
  } catch { return { ...empty, pending: pendingChatTurns(path,session.id) }; }
}
interface ConversationProps extends Props {
 session: ChatSession; onNew: () => void; creating: boolean; onHistory: () => void;
 onSessionUpdate: (session: ChatSession) => void; onRetain: (id: string, keep: boolean) => void;
}

export function conversationHistory(turns: ChatTurn[]): AITurn[] { return turns.filter(turn => turn.question && turn.status !== 'generating').map(turn => ({ question: (turn.context.scope === 'selection' ? '引用文字：' + turn.context.anchor.quote + '\n\n' : '') + (turn.context.commentCitation ? '引用旁注（节选）：' + turn.context.commentCitation.text.slice(0, 4000) + '\n\n' : '') + turn.question, answer: turn.answer + (turn.status === 'done' ? '' : '\n（上一轮回答尚未完成）') })); }
const ordered = (turns: ChatTurn[]) => [...turns].sort((a, b) => a.createdAt - b.createdAt || a.id.localeCompare(b.id));
function restoreAppliedEdits(states: Record<string, AgentEditState>, applied: Record<string, AppliedDocumentEdit>) {
  let next = states;
  for (const [turnId, record] of Object.entries(applied)) {
    const previous = next[turnId];
    if (previous?.status === 'applied') continue;
    if (next === states) next = { ...states };
    next[turnId] = { steps: previous?.steps || [], generated: previous?.generated || 0, error: '', status: 'applied', preview: record.preview };
  }
  return next;
}
function Answer({ text }: { text: string }) {
  const html = useMemo(() => renderMarkdown(text, '').html, [text]);
  return <article className="markdown-body chat-answer" onClick={event => { const link = (event.target as Element).closest('a'); if (link) { event.preventDefault(); void folio.external(link.href).catch(() => {}); } }} dangerouslySetInnerHTML={{ __html: html }}/>;
}

function ChatConversation(props: ConversationProps) {
  const doc = props.document;
  const currentProps = useRef(props); currentProps.current = props;
  const [initial] = useState(() => restore(doc.path, props.session));
  const [turns, setTurns] = useState<ChatTurn[]>(initial.pending);
  const [question, setQuestion] = useState(initial.question);
  const [truncateHistory, setTruncateHistory] = useState(initial.truncateHistory || false);
  const [inspectingTurn, setInspectingTurn] = useState<ChatTurn | null>(null);
  const [anchor, setAnchor] = useState<Anchor | undefined>(initial.anchor);
  const [anchorVersion, setAnchorVersion] = useState(initial.anchorVersion || doc.version);
  const [scope, setScope] = useState<AIScope>(initial.scope);
  const [model, setModel] = useState(initial.model);
  const [reasoningEffort, setReasoningEffort] = useState(initial.reasoningEffort);
  const [mcpIds, setMCPIds] = useState<string[] | undefined>(initial.mcpIds);
  const [mcpList, setMCPList] = useState<MCPServer[]>([]);
  const [mcpActivities, setMCPActivities] = useState<Record<string, MCPActivity[]>>({});
  const [skillIds, setSkillIds] = useState<string[] | undefined>(initial.skillIds);
  const [attachments,setAttachments] = useState<ChatAttachment[]>(initial.attachments || []);
  const [citation,setCitation] = useState<CommentCitation | undefined>(initial.commentCitation);
  const [uploading,setUploading] = useState(false);
  const uploadController=useRef<AbortController|null>(null);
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
  const [routingTurn, setRoutingTurn] = useState('');
  const [editStates, setEditStates] = useState<Record<string, AgentEditState>>(initial.edits || {});
  const editStatesRef = useRef(editStates); editStatesRef.current = editStates;
  const appliedEditsRef = useRef(loadAppliedEdits());
  const [storageError, setStorageError] = useState(false);
  const scrollRef = useRef<HTMLDivElement>(null);
  const inputRef = useRef<HTMLTextAreaElement>(null);
  const attachRef = useRef<HTMLInputElement>(null);
  const skillTriggerRef = useRef<HTMLButtonElement>(null);
  const [skillMenuOpen, setSkillMenuOpen] = useState(false);
  const turnsRef = useRef(turns); turnsRef.current = turns;
  const alive = useRef(true), stickToBottom = useRef(true), fetching = useRef(false);
  const controller = useRef<AbortController | null>(null);
  const queued = useRef<QueuedAsk[]>([]);
  const [queuedCount, setQueuedCount] = useState(0);
  const posting = useRef(new Set<string>());
  const sequence = useRef<number | null>(null);
  const generating = turns.some(turn => turn.status === 'generating');
  const busy = generating || !!routingTurn || !!savingComment;
  const pending = turns.filter(turn => !turn.synced);
  const selectedDetail = catalog?.model_details?.[model];
  const reasoningOptions = selectedDetail?.reasoning_effort ?? [];
  const reasoningKey = reasoningOptions.join(',');
  const modelLabel = (id: string) => catalog?.model_details?.[id]?.label || id;
  const context = (): AIContext => ({ path: doc.path, version: scope === 'selection' ? anchorVersion : doc.version, documentVersion: doc.version, title: doc.name, scope, sessionId: props.session.id, isDefaultSession: props.session.isDefault, commentCitation: scope === 'none' ? undefined : citation, anchor: scope === 'none' ? { quote: '', start: 0, prefix: '', suffix: '' } : (citation && anchor) || (scope === 'selection' && anchor) || props.onCurrentAnchor() || { quote: doc.name, start: 0, prefix: '', suffix: '' } });

  useEffect(() => {
    if (catalog?.models.includes(model) && reasoningEffort && !reasoningOptions.includes(reasoningEffort)) setReasoningEffort('');
  }, [catalog, model, reasoningKey, reasoningEffort]);
  useEffect(() => {
    const pending = props.pendingEdit;
    if (!pending) {
      appliedEditsRef.current = loadAppliedEdits();
      setEditStates(current => restoreAppliedEdits(current, appliedEditsRef.current));
      return;
    }
    if (pending.path !== doc.path) return;
    setEditStates(current => {
      const previous = current[pending.turnId];
      if (previous?.preview?.version === pending.preview.version && previous.preview.content === pending.preview.content) return current;
      return { ...current, [pending.turnId]: { steps: [], generated: 0, error: '', status: 'done', preview: pending.preview } };
    });
  }, [doc.path, props.pendingEdit]);
  useEffect(() => {
    setEditStates(current => restoreAppliedEdits(current, appliedEditsRef.current));
  }, [turns]);

  const syncTurn = useCallback(async (turn: ChatTurn) => {
    if (turn.status === 'generating' || turn.synced || posting.current.has(turn.id)) return;
    posting.current.add(turn.id);
    try {
      const saved = await saveChatTurn(turn);
      if (alive.current) { setTurns(current => current.map(item => item.id === turn.id ? { ...saved, synced: true } : item)); setSyncError(''); }
    } catch (error) { if (alive.current) setSyncError((error as Error).message); }
    finally { posting.current.delete(turn.id); }
  }, []);

  const loadHistory = useCallback(async (before?: string) => {
    if (fetching.current) return;
    fetching.current = true;
    const incremental = !before && sequence.current !== null;
    const query = new URLSearchParams({ path: doc.path, sessionId: props.session.id, ...(before ? { before } : incremental ? { after: String(sequence.current) } : {}) });
    try {
      const page = await request<ChatPage>('/api/ai/conversations?' + query);
      if (!alive.current) return;
      if (page.turns.length) setTurns(current => {
        const merged = new Map(current.map(turn => [turn.id, turn]));
        for (const turn of page.turns) { merged.set(turn.id, { ...turn, synced: true }); }
        return ordered([...merged.values()]);
      });
      if (page.session) props.onSessionUpdate(page.session);
      for (const turn of page.turns) if (turnsRef.current.some(local=>local.id===turn.id&&!local.synced)) acknowledgeChatTurn(turn);
      if (before || !incremental) setHasMore(page.hasMore);
      if (!before) sequence.current = page.sequence;
      setLoaded(true); setSyncError('');
    for (const turn of turnsRef.current) if (!turn.synced && turn.status !== 'generating' && !page.turns.some(saved=>saved.id===turn.id)) void syncTurn(turn);
    } catch (error) { if (alive.current) setSyncError((error as Error).message); }
    finally { fetching.current = false; }
  }, [doc.path, props.session.id, syncTurn]);

  useEffect(() => { alive.current = true; return () => { alive.current = false; controller.current?.abort(); uploadController.current?.abort(); }; }, []);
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
  const [mcpRefresh, setMCPRefresh] = useState(0);
  useEffect(() => {
    if (!props.active) return;
    let active = true;
    void mcpServers().then(value => { if (!active) return; setMCPList(value.servers); setMCPIds(current => current === undefined ? value.servers.filter(item => item.enabled && item.default).slice(0, 8).map(item => item.id) : current.filter(id => value.servers.some(item => item.id === id && item.enabled))); }).catch(error => {if(active)setError(error.message);});
    return () => {active = false;};
  }, [props.active, props.mcpRevision, mcpRefresh]);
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
    setAnchor(props.reference.anchor); setAnchorVersion(props.reference.version); setScope(props.reference.scope); setCitation(props.reference.commentCitation); setError('');
  }, [props.reference?.nonce]);
  useEffect(()=>{if(props.active&&props.reference&&loaded&&!loading)requestAnimationFrame(()=>inputRef.current?.focus({preventScroll:true}));},[props.reference?.nonce,loaded,loading]);
  useEffect(() => {
    try { localStorage.setItem(cacheKey(doc.path,props.session.id), JSON.stringify({ question, truncateHistory, anchor, anchorVersion, scope, model, reasoningEffort, skillIds, mcpIds, pending, attachments, commentCitation: citation, edits: cachedEditStates(editStates) })); if(props.session.isDefault) localStorage.setItem('folio-chat-migrated:'+doc.path,'1'); localStorage.setItem('folio-chat-settings:'+doc.path,JSON.stringify({model,reasoningEffort,skillIds,mcpIds})); setStorageError(false); }
    catch { setStorageError(true); }
  }, [question, truncateHistory, anchor, anchorVersion, scope, model, reasoningEffort, skillIds, mcpIds, turns, editStates, doc.path, attachments, citation, props.session.id]);
  useEffect(()=>{props.onRetain(props.session.id,generating||!!routingTurn||uploading||pending.length>0);},[generating,routingTurn,uploading,pending.length,props.session.id,props.onRetain]);
  useEffect(()=>{const receive=(event:Event)=>{const turn=(event as CustomEvent<ChatTurn>).detail;if(turn.context.path!==doc.path||turn.sessionId!==props.session.id)return;setTurns(current=>ordered([...new Map([...current,turn].map(item=>[item.id,item])).values()]));if(turn.synced)void request<ChatSession>('/api/ai/sessions/'+props.session.id).then(props.onSessionUpdate).catch(()=>{});};window.addEventListener('folio-chat-turn-saved',receive);window.addEventListener('folio-chat-turn-pending',receive);return()=>{window.removeEventListener('folio-chat-turn-saved',receive);window.removeEventListener('folio-chat-turn-pending',receive);};},[doc.path,props.session.id]);
  useEffect(() => {
    if (stickToBottom.current && props.active) { const scroller = scrollRef.current; if (scroller) scroller.scrollTop = scroller.scrollHeight; }
  }, [turns, props.active]);

  async function addFiles(files: File[]) {
    if(uploading || !files.length) return;
    if(attachments.length+files.length>8){setError('每次最多发送 8 个附件');return;}
    if(attachments.reduce((size,file)=>size+file.size,0)+files.reduce((size,file)=>size+file.size,0)>maxChatFileBytes){setError('本次附件合计不能超过 18 MiB');return;}
    const active=new AbortController();uploadController.current=active;setUploading(true);props.onRetain(props.session.id,true);setError('');
    try{for(const file of files){const saved=await uploadChatFile(file,doc.path,props.session.id,active.signal);if(alive.current)setAttachments(old=>[...old,saved]);}}
    catch(error){if(alive.current&&!active.signal.aborted)setError((error as Error).message);}
    finally{if(alive.current)setUploading(false);if(uploadController.current===active)uploadController.current=null;}
  }
  useEffect(()=>{const dropped=(event:Event)=>{const value=(event as CustomEvent<{path:string;files:File[]}>).detail;if(props.active&&value.path===doc.path)void addFiles(value.files);};window.addEventListener('folio-chat-files',dropped);return()=>window.removeEventListener('folio-chat-files',dropped);},[props.active,doc.path,busy,uploading,attachments]);
  async function ask() {
    if (uploading || loading || !catalog?.available || !loaded) return;
    if (!question.trim() && !attachments.length) return;
    if (scope === 'selection' && !anchor) { setError('请先选择正文中的一段文字'); return; }
    if (scope === 'selection' && anchorVersion !== doc.version) { setError('原文已更新，请重新选择文字，或切换为文档全文'); return; }
    if (scope === 'document' && props.dirty) { setError('请先保存源文修改，再结合全文提问或修改文档'); return; }
    const selected = context();
    if (scope !== 'none' && new TextEncoder().encode(selected.anchor.quote).length > 24000) { setError('选中文字较长，请缩小选区后提问'); return; }
    const instruction = question.trim() || '请分析附件：'+attachments.map(file=>file.name).join('、');
    const activeEdit = props.pendingEdit && props.pendingEdit.path === doc.path ? props.pendingEdit : undefined;
    const payload: QueuedAsk = {
      truncateHistory, mcpIds: mcpIds || [],
      question: instruction,
      attachments,
      context: selected,
      model,
      reasoningEffort,
      skillIds: skillIds || [],
      edit: activeEdit ? { instruction: activeEdit.instruction, summary: activeEdit.preview.summary, previousContent: activeEdit.preview.content, feedback: activeEdit.feedback } : undefined,
    };
    setQuestion(''); setTruncateHistory(false); setAttachments([]); setError('');
    if (controller.current || generating || routingTurn) {
      queued.current = [...queued.current, payload];
      setQueuedCount(queued.current.length);
      return;
    }
    await sendAsk(payload);
  }
  async function sendAsk(payload: QueuedAsk) {
    if (!alive.current || controller.current) return;
    const { question: instruction, attachments: files, context: selected, model: turnModel, reasoningEffort: turnEffort, skillIds: turnSkills } = payload;
    const latest = currentProps.current;
    const activeEdit = latest.pendingEdit?.path === doc.path ? latest.pendingEdit : undefined;
    const edit = activeEdit ? { instruction: activeEdit.instruction, summary: activeEdit.preview.summary, previousContent: activeEdit.preview.content, feedback: activeEdit.feedback } : payload.edit;
    if (selected.scope === 'selection' && selected.version !== doc.version) { setError('原文已更新，排队的问题已取消，请重新选择文字后再发送'); drainQueue(); return; }
    if (selected.scope !== 'none' && latest.dirty) { setError('请先保存源文修改，再结合全文提问或修改文档'); drainQueue(); return; }
    const history = conversationHistory(turnsRef.current);
    const baseInstruction = edit ? edit.instruction : instruction;
    const feedback = edit ? [...edit.feedback, instruction] : [];
    const active = new AbortController(); controller.current = active;
    let editing = false;
    let turn: ChatTurn = { id: crypto.randomUUID(), context: selected, question: instruction, attachments: files, sessionId: props.session.id, answer: '', reasoning: '', model: turnModel, skillIds: turnSkills, mcpIds: payload.mcpIds, status: 'generating', createdAt: Date.now(), synced: false };
    const turnId = turn.id;
    setRoutingTurn(turnId); setError(''); setActionError('');
    stickToBottom.current = true;
    setTurns(current => [...current, turn]);
    try {
      const result = await streamAgentTurn({
        context: selected,
        question: instruction,
        model: turnModel,
        reasoningEffort: turnEffort,
        history,
        editorDirty: latest.dirty,
        turnId, mcpIds: payload.mcpIds, truncateHistory: payload.truncateHistory,
        pendingTurns: [...new Map([...turnsRef.current.filter(turn => !turn.synced && turn.status !== 'generating'), ...pendingChatTurns(doc.path, props.session.id)].map(turn => [turn.id, turn])).values()],
        skillIds: turn.skillIds,
        attachmentIds: files.map(file => file.id),
        ...(edit ? {
          pendingEdit: { instruction: edit.instruction, summary: edit.summary },
          editContext: {
            previousContent: edit.previousContent,
            previousSummary: edit.summary,
            feedback: edit.feedback,
          },
        } : {}),
      }, active.signal, event => {
        if (event.type === 'tool') {if(alive.current)setMCPActivities(current => ({...current,[turnId]:[...(current[turnId]||[]).filter(item=>item.id!==event.activity.id),event.activity]}));return;}
        if (event.type === 'trace') { turn = { ...turn, traceId: event.traceId }; return; }
        if (event.type === 'context') { turn = { ...turn, contextUsage: contextUsage(event.plan) }; return; }
        if (event.type === 'route') {
          setRoutingTurn('');
          if (event.action === 'edit') {
            editing = true;
            setEditStates(current => ({ ...current, [turnId]: { steps: ['Agent 调用 route_question：修改文档'], generated: 0, error: '', status: 'generating' } }));
          }
          return;
        }
        if (event.type === 'delta') {
          const currentTurn = { ...turn, answer: turn.answer + event.text };
          turn = currentTurn;
          if (alive.current) setTurns(current => current.map(item => item.id === currentTurn.id ? currentTurn : item));
          return;
        }
        if (event.type === 'reasoning') {
          const currentTurn = { ...turn, reasoning: ((turn.reasoning || '') + event.text) };
          turn = currentTurn;
          if (alive.current) setTurns(current => current.map(item => item.id === currentTurn.id ? currentTurn : item));
          return;
        }
        if (!alive.current) return;
        setEditStates(current => {
          const state = current[turnId];
          if (!state) return current;
          const next = { ...state };
          if (event.type === 'stage') next.steps = (next.steps[next.steps.length - 1] === event.text ? next.steps : [...next.steps, event.text]).slice(-12);
          else if (event.type === 'progress') next.generated = event.generated;
          return { ...current, [turnId]: next };
        });
      });
      if (result.action === 'edit') {
        const preview = result.preview;
        if (!preview) throw new Error('Agent 未返回可确认的修改稿');
        if (!alive.current) return;
        if (active.signal.aborted) {
          setEditStates(current => ({ ...current, [turnId]: { ...current[turnId], status: 'stopped' } }));
          return;
        }
        setEditStates(current => ({ ...current, [turnId]: { ...current[turnId], status: 'done', preview } }));
        props.onEditProposal({ turnId, path: preview.path, version: preview.version, instruction: baseInstruction, model: turnModel, feedback, preview });
        turn = { ...turn, status: 'done', answer: preview.summary, usage: result.usage };
        return;
      }
      turn = { ...turn, status: 'done', usage: result.usage };
    } catch (caught) {
      const aborted = active.signal.aborted;
      turn = { ...turn, status: aborted ? 'stopped' : 'error' };
      const editTurn = editing || !!editStatesRef.current[turnId];
      if (alive.current && !aborted && !editTurn) { setError((caught as Error).message); if (!turn.answer) { setQuestion(current => current || instruction); setAttachments(current => current.length ? current : files); } }
      if (editTurn) {
        if (alive.current) setEditStates(current => {
          const previous = current[turnId] || { steps: [], generated: 0, error: '', status: 'generating' as const };
          return { ...current, [turnId]: { ...previous, status: aborted ? 'stopped' as const : 'error' as const, error: aborted ? '' : (caught as Error).message } };
        });
      }
    } finally {
      if (alive.current) { setRoutingTurn(''); setMCPActivities(current=>({...current,[turnId]:(current[turnId]||[]).map(item=>['connecting','running'].includes(item.status)?{...item,status:'error',text:active.signal.aborted?'调用已停止':'调用未完成'}:item)})); }
      if (controller.current === active) controller.current = null;
      const completed = turn;
      if (alive.current) { setTurns(current => current.map(item => item.id === completed.id ? completed : item)); void syncTurn(completed); } else { void saveChatTurn(completed).catch(()=>{}); }
      drainQueue();
    }
  }
  function drainQueue() {
    if (!alive.current || controller.current || !queued.current.length) return;
    const [next, ...rest] = queued.current;
    queued.current = rest;
    setQueuedCount(rest.length);
    setTimeout(() => { if (alive.current && !controller.current) void sendAsk(next); }, 20);
  }

  const lastMeasured = [...turns].reverse().find(turn => turn.model === model && turn.status === 'done' && (turn.usage?.inputTokens || 0) > 0);
  const previewInput = contextRequest({ context: context(), question: question.trim() || (attachments.length ? '请分析附件：' + attachments.map(file => file.name).join('、') : ''), model, reasoningEffort, history: [], skillIds: skillIds || [], mcpIds: mcpIds || [], attachmentIds: attachments.map(file => file.id), pendingTurns: pending.filter(turn => turn.status !== 'generating'), truncateHistory });
  return <section className="ai-chat" aria-label={`与 ${doc.name} 对话`}>
    <div className="chat-document"><span title={doc.name}>{doc.name}</span></div>
    <div className="chat-session-heading"><span title={props.session.title}>{props.session.title}{props.session.archived && <small>已归档</small>}</span><IconButton label="新建会话" disabled={props.creating} onClick={props.onNew}><Plus size={15}/></IconButton><IconButton label="会话历史" onClick={props.onHistory}><History size={15}/></IconButton><IconButton label="展开提问窗口" onClick={() => props.onExpand({ ...context(), initialQuestion: question, initialModel: model, initialReasoningEffort: reasoningEffort, initialSkillIds: skillIds, initialMCPIds: mcpIds, initialAttachments: attachments, initialHistory: [] })} disabled={busy || loading || !loaded}><Expand size={14}/></IconButton></div>
    <div className="chat-messages" ref={scrollRef} onScroll={event => { const el = event.currentTarget; stickToBottom.current = el.scrollHeight - el.scrollTop - el.clientHeight < 80; }}>
      {hasMore && <button className="chat-load-more" onClick={() => { stickToBottom.current = false; const first = turns.find(turn => turn.synced); if (first) void loadHistory(first.id); }}>加载更早的对话</button>}
      {!turns.length && <div className="chat-empty"><Sparkles size={26}/><h3>边读边问</h3><p>选中正文后点击「提问」，引用这段文字继续聊；也可以直接结合全文提问。</p></div>}
      {turns.map(turn => { const edit = editStates[turn.id]; return <section className="chat-turn" data-chat-turn={turn.id} key={turn.id}>
        <div className="chat-question">{turn.context.commentCitation ? <button className="chat-turn-quote" onClick={()=>props.onLocateComment(turn.context.commentCitation!)} title="定位引用旁注"><Quote size={12}/><span>旁注 · {turn.context.commentCitation.author}：{turn.context.commentCitation.text}</span></button> : turn.context.scope === 'selection' && <button className="chat-turn-quote" onClick={() => props.onLocate(turn.context.anchor)} title="定位到引用文字"><Quote size={12}/><span>{turn.context.anchor.quote}</span></button>}<p>{turn.question}</p>{!!turn.attachments?.length&&<ChatMedia files={turn.attachments} onError={setActionError}/>}</div>
        <div className="chat-response"><div className="chat-response-label"><span><Sparkles size={13}/>DoraRead AI</span><div className="chat-response-meta"><CacheUsage usage={turn.usage}/><small title={modelLabel(turn.model)}>{modelLabel(turn.model)}</small></div></div>{!!mcpActivities[turn.id]?.length && <div className="chat-mcp-activity" aria-label="MCP 工具调用">{mcpActivities[turn.id].map(item => <div className={item.status === 'error' ? 'is-error' : ''} key={item.id}>{['running','connecting'].includes(item.status) ? <Loader2 size={11} className="spin"/> : <Check size={11}/>}<span>{item.server}{item.tool ? ' / '+item.tool : ''} · {item.text}</span></div>)}</div>}<ReasoningPanel text={turn.reasoning} streaming={turn.status === 'generating'}/>
          {edit ? <AgentEditTurn state={edit} active={props.pendingEdit?.turnId === turn.id} onApply={async () => { await props.onApplyEdit(); setEditStates(current => ({ ...current, [turn.id]: { ...current[turn.id], status: 'applied' } })); }} onDiscard={() => { props.onDiscardEdit(); setEditStates(current => ({ ...current, [turn.id]: { ...current[turn.id], status: 'discarded' } })); }}/> : <>
            <Answer text={turn.answer}/><span className="chat-turn-status" role="status">{turn.status === 'generating' ? <><Loader2 size={12} className="spin"/>{routingTurn === turn.id ? '正在准备上下文…' : '正在回答当前问题…'}</> : turn.status === 'done' ? '回答完成' : '回答未完成'}</span>
            {turn.answer && turn.status !== 'generating' && <div className="chat-turn-actions"><button onClick={() => { void folio.copy(turn.answer).then(() => setCopied(turn.id)).catch(error => setActionError((error as Error).message)); }}>{copied === turn.id ? <Check size={13}/> : <Copy size={13}/>}复制</button><button disabled={!!savingComment} onClick={() => { setSavingComment(turn.id); void props.onComment(turn).catch(error => setActionError((error as Error).message)).finally(() => { if (alive.current) setSavingComment(''); }); }}>{savingComment === turn.id ? <Loader2 size={13} className="spin"/> : <MessageSquarePlus size={13}/>}存为旁注</button><button disabled={turn.status !== 'done' || doc.readonly || generating || props.dirty} onClick={() => props.onSupplement(turn)}><Sparkles size={13}/>补充到文档</button></div>}
          </>}
        </div>
        <button type="button" className="chat-context-open" aria-label="查看此轮上下文" disabled={turn.status === 'generating'} onClick={() => setInspectingTurn(turn)}><Braces size={13}/>上下文与调用日志</button>
      </section>; })}
      {actionError && <p className="chat-error" role="alert">{actionError}</p>}
    </div>
    <form className="chat-composer" onDragOver={event=>{if(event.dataTransfer.types.includes('Files')){event.preventDefault();event.stopPropagation();}}} onDrop={event=>{if(event.dataTransfer.files.length){event.preventDefault();event.stopPropagation();void addFiles([...event.dataTransfer.files]);}}} onSubmit={event => { event.preventDefault(); void ask(); }}>
      {(scope === 'selection' || citation) && anchor && <div className="chat-reference"><Quote size={13}/><span>{citation ? <>旁注 · {citation.author}<br/>{citation.text}</> : anchor.quote}</span><IconButton label={citation ? "移除旁注引用" : "移除选区引用"} onClick={() => { setAnchor(undefined); setCitation(undefined); setScope('document'); }}><X size={13}/></IconButton></div>}
      {error && <p className="chat-error" role="alert">{error}</p>}
      {syncError && <div className="chat-error" role="alert"><span>{syncError}。对话草稿已保留在本机。</span><button type="button" onClick={() => void loadHistory()}><RefreshCw size={12}/>重新同步</button></div>}
      {storageError && <p className="chat-error" role="alert">本机草稿空间不足，请复制尚未同步的回答。</p>}
      <div className="chat-input-shell">
        {!!attachments.length && <ChatMedia files={attachments} onRemove={id=>setAttachments(old=>old.filter(file=>file.id!==id))} disabled={uploading} uploading={uploading} onError={setError}/>}
        <textarea ref={inputRef} aria-label="AI 对话内容" rows={3} value={question} disabled={loading || !loaded} maxLength={4000} onPaste={event=>{if(event.clipboardData.files.length){event.preventDefault();void addFiles([...event.clipboardData.files]);}}} placeholder={scope === 'selection' ? '针对引用的文字提问，或直接说“删除这段、替换为…”' : scope === 'none' ? '不参考当前文档，像普通 AI 对话一样提问…' : '提问，或直接说“新增二级标题…、删除…、替换…、重排…”'} onChange={event => setQuestion(event.target.value)} onKeyDown={event => { if (event.nativeEvent.isComposing || event.nativeEvent.keyCode === 229) return; if (event.key === 'Enter' && !event.shiftKey) { event.preventDefault(); void ask(); } }}/>
        <div className="chat-send-row chat-input-status" aria-live="polite">{routingTurn ? <small>正在准备上下文并判断请求…</small> : generating ? <small>{turns.some(turn => turn.status === 'generating' && editStates[turn.id]) ? '正在修改文档' : '正在回答当前问题'}</small> : uploading ? <small>正在上传附件</small> : !loaded ? <small>读取云端对话中</small> : pending.length ? <small>对话同步中</small> : props.pendingEdit?.path === doc.path ? <small>有待确认的文档修改，输入即可继续调整或提问</small> : null}{queuedCount > 0 && <small className="chat-queued">已排队 {queuedCount} 条，当前回答结束后自动发送<button type="button" onClick={() => { queued.current = []; setQueuedCount(0); }}>清空</button></small>}</div>
        <div className="chat-input-toolbar">
          <button type="button" className="chat-attach-button chat-attach-icon" aria-label="添加附件" title="添加附件" disabled={uploading || loading || !loaded || attachments.length>=8} onClick={() => attachRef.current?.click()}>{uploading ? <Loader2 size={14} className="spin"/> : <Paperclip size={14}/>}<span className="visually-hidden">添加附件</span></button>
          <input ref={attachRef} type="file" hidden accept={chatFileAccept} multiple onChange={event => { const files = [...event.target.files || []]; event.target.value = ''; void addFiles(files); }}/>
          <div className="chat-model-inline"><ContextUsage input={previewInput} window={selectedDetail?.context_window} usage={lastMeasured?.usage} lastContext={lastMeasured?.contextUsage} generating={generating || !!routingTurn} disabled={loading || !loaded || !catalog?.available} truncate={truncateHistory} onTruncate={setTruncateHistory}/><ModelPicker models={catalog?.models || []} details={catalog?.model_details} value={model} effort={reasoningEffort} loading={loading} disabled={loading || !catalog?.available} onChange={(nextModel, nextEffort) => { setModel(nextModel); setReasoningEffort(nextEffort); }}/></div>
          <div className="chat-input-toolbar-end"><MCPPicker onOpen={() => setMCPRefresh(value => value + 1)} servers={mcpList} selected={mcpIds || []} onChange={setMCPIds} onManage={props.onManageMCP} disabled={loading || !loaded}/>
            <button ref={skillTriggerRef} type="button" className={`chat-skill-toggle${skillMenuOpen ? ' is-open' : ''}`} aria-label="选择 Skill" aria-haspopup="menu" aria-expanded={skillMenuOpen} onClick={() => setSkillMenuOpen(value => !value)}><Sparkles size={12}/>Skill <span>{skillIds?.length || 0}</span><ChevronDown size={11}/></button>
            <label className="chat-scope-inline"><StyledSelect aria-label="对话参考范围" value={scope} disabled={loading || !loaded} onChange={event => { const next = event.target.value as AIScope; setScope(next); if (next === 'none') setCitation(undefined); }}><option value="document">文档全文</option><option value="none">不参考文档</option>{anchor && <option value="selection">选区上下文</option>}</StyledSelect></label>
            <div className="chat-input-buttons">{(routingTurn || generating) && <button type="button" className="subtle-button" aria-label={routingTurn ? '停止判断' : '停止生成'} title={routingTurn ? '停止判断' : '停止生成'} onClick={() => controller.current?.abort()}><Square size={14}/></button>}<button type="submit" className="primary-button compact" aria-label="发送" title={routingTurn || generating ? '加入队列，当前回答结束后发送' : '发送'} disabled={(!question.trim()&&!attachments.length) || uploading || loading || !loaded || !catalog?.available}><Send size={14}/></button></div>
          </div>
        </div>
      </div>
      <FloatingMenu open={skillMenuOpen} anchorRef={skillTriggerRef} onClose={() => setSkillMenuOpen(false)} label="选择 Skill" className="skill-menu">
        <div className="skill-menu-header"><span>使用 Skill</span><small aria-live="polite">已选 {skillIds?.length || 0} / 8</small></div>
        <div className="skill-menu-list">{skills.map(skill => {
          const selected = skillIds?.includes(skill.id) || false;
          return <button key={skill.id} type="button" role="menuitemcheckbox" aria-checked={selected} tabIndex={-1} title={skill.name} className={`skill-menu-item${selected ? ' is-selected' : ''}`} disabled={(skillIds?.length || 0) >= 8 && !selected} onFocus={event => event.currentTarget.scrollIntoView({ block: 'nearest' })} onClick={event => {
            event.stopPropagation();
            setSkillIds(current => current?.includes(skill.id) ? current.filter(id => id !== skill.id) : (current?.length || 0) < 8 ? [...current || [], skill.id] : current);
          }}><span className="skill-menu-icon" aria-hidden="true"><Sparkles size={14}/></span><span className="skill-menu-name">{skill.name}</span><span className="skill-menu-check" aria-hidden="true">{selected && <Check size={15}/>}</span></button>;
        })}{!skills.length && <div className="skill-menu-empty">尚未配置 Skill</div>}</div>
        <div className="skill-menu-footer"><button type="button" role="menuitem" tabIndex={-1} className="skill-menu-manage" onClick={props.onManageSkills} disabled={busy}><Settings2 size={14}/><span>管理 Skill</span><ChevronRight size={14}/></button></div>
      </FloatingMenu>
    </form>
    {inspectingTurn && createPortal(<Modal title="本轮调用上下文" className="turn-context-modal" onClose={() => setInspectingTurn(null)}><TurnContext path={doc.path} sessionId={props.session.id} turnId={inspectingTurn.id} traceId={inspectingTurn.traceId}/></Modal>, document.body)}
  </section>;
}

const selectedSessionKey=(path:string)=>'folio-chat-selected-session:'+path;
export default function AIChat(props:Props){
 const path=props.document.path;
 const [sessions,setSessions]=useState<Record<string,ChatSession>>({});
 const [selectedId,setSelectedId]=useState(''),[retained,setRetained]=useState<Set<string>>(new Set());
 const [references,setReferences]=useState<Record<string,AIReference>>({});
 const [historyOpen,setHistoryOpen]=useState(false),[loading,setLoading]=useState(true),[creating,setCreating]=useState(false),[error,setError]=useState('');
 const alive=useRef(true),initialized=useRef(false),selectionSequence=useRef(0);
 const choice=useRef(props.sessionRequest?.id||localStorage.getItem(selectedSessionKey(path))||'');
 const consumed=useRef(props.sessionRequest?props.reference?.nonce:undefined);
 const updateSession=useCallback((session:ChatSession)=>{if(session.documentPath===path)setSessions(old=>({...old,[session.id]:session}));},[path]);
 function choose(session:ChatSession){
  if(!alive.current)return;
  selectionSequence.current++;choice.current=session.id;updateSession(session);setSelectedId(session.id);setLoading(false);setError('');
  try{localStorage.setItem(selectedSessionKey(path),session.id);}catch{/* The selected session still works for this window. */}
 }
 const retain=useCallback((id:string,keep:boolean)=>{setRetained(current=>{if(current.has(id)===keep)return current;const next=new Set(current);if(keep)next.add(id);else next.delete(id);return next;});},[]);
 async function selectById(id:string){
  const operation=++selectionSequence.current;setLoading(true);setError('');
  try{const session=await request<ChatSession>('/api/ai/sessions/'+encodeURIComponent(id));if(session.documentPath!==path)throw new Error('会话与当前文档不匹配');if(alive.current&&operation===selectionSequence.current)choose(session);}
  catch(error){if(alive.current&&operation===selectionSequence.current){setError((error as Error).message);setLoading(false);}}
 }
 async function initialize(){
  const operation=++selectionSequence.current;setLoading(true);setError('');
  try{
   const page=await request<SessionPage>('/api/ai/sessions?'+new URLSearchParams({path}));
   const known=[page.defaultSession,...page.sessions].filter(session=>!!session.id);if(alive.current)setSessions(old=>({...old,...Object.fromEntries(known.map(session=>[session.id,session]))}));
   const wanted=choice.current;let session=known.find(session=>session.id===wanted);
   if(!session&&wanted){try{const found=await request<ChatSession>('/api/ai/sessions/'+encodeURIComponent(wanted));if(found.documentPath===path)session=found;}catch{/* A removed or invalid local pointer falls back to this document. */}}
   session ||= page.sessions[0]||page.defaultSession;
   if(alive.current&&operation===selectionSequence.current)choose(session);
  }catch(error){if(alive.current&&operation===selectionSequence.current){initialized.current=false;setLoading(false);setError((error as Error).message);}}
 }
 async function createSession(){
  if(creating)return;const operation=++selectionSequence.current;setCreating(true);setError('');
  try{const session=await request<ChatSession>('/api/ai/sessions','POST',{path});if(alive.current){updateSession(session);if(operation===selectionSequence.current)choose(session);}}
  catch(error){if(alive.current)setError((error as Error).message);}finally{if(alive.current)setCreating(false);}
 }
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;};},[]);
 useEffect(()=>{if(props.active&&!initialized.current){initialized.current=true;void initialize();}},[props.active]);
 useEffect(()=>{if(props.sessionRequest?.id)void selectById(props.sessionRequest.id);},[props.sessionRequest?.nonce]);
 useEffect(()=>{if(!selectedId||!props.reference||props.reference.nonce===consumed.current)return;consumed.current=props.reference.nonce;setReferences(old=>({...old,[selectedId]:props.reference!}));},[props.reference?.nonce,selectedId]);
 useEffect(()=>{const changed=(event:Event)=>updateSession((event as CustomEvent<ChatSession>).detail);window.addEventListener('folio-chat-session-changed',changed);return()=>window.removeEventListener('folio-chat-session-changed',changed);},[updateSession]);
 const visibleIds=new Set([selectedId,...retained]);
 return <div className="chat-session-root">
  {error&&<div className="chat-session-error" role="alert">{error}<button onClick={()=>void initialize()}><RefreshCw size={13}/>重新读取</button></div>}
  {!selectedId&&<div className="chat-empty">{loading?<Loader2 size={23} className="spin"/>:<History size={23}/>}<p>{loading?'正在读取会话…':'打开历史或新建会话开始提问'}</p><button className="subtle-button" disabled={loading||creating} onClick={()=>void createSession()}>新建会话</button><button className="subtle-button" onClick={()=>setHistoryOpen(true)}>会话历史</button></div>}
  {[...visibleIds].filter(id=>!!sessions[id]).map(id=><div className="chat-conversation-instance" data-session-id={id} key={id} hidden={id!==selectedId} inert={loading}><ChatConversation {...props} session={sessions[id]} reference={references[id]} active={props.active&&id===selectedId} onNew={()=>void createSession()} creating={creating} onHistory={()=>setHistoryOpen(true)} onSessionUpdate={updateSession} onRetain={retain}/></div>)}
  {historyOpen&&<ChatHistory path={path} activeId={selectedId} onClose={()=>setHistoryOpen(false)} onSelect={async session=>{if(session.documentPath===path){updateSession(session);choose(session);}else await props.onSelectSession(session);}}/>}
 </div>;
}
