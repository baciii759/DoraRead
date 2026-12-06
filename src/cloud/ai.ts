import type { MCPActivity } from './mcp';
import type { Anchor } from '../types';
import { contextRequest, type ContextPlan, type ContextUsageData } from './context';

export interface CommentCitation { threadId: string; messageId?: string; author: string; text: string }
export interface ChatAttachment { id: string; name: string; mime: string; size: number; url: string; entries?: number }
export interface ChatUsage {
  inputTokens: number; cachedTokens?: number;
  outputTokens?: number; totalTokens?: number; reasoningTokens?: number;
}
export type AIScope = 'selection' | 'document' | 'none';
export interface AIReference { anchor: Anchor; scope: AIScope; nonce: number; version: string; commentCitation?: CommentCitation }
export interface AIContext { path: string; version: string; documentVersion?: string; anchor: Anchor; title: string; scope?: AIScope; initialQuestion?: string; initialModel?: string; initialReasoningEffort?: string; initialSkillIds?: string[]; initialMCPIds?: string[]; sessionId?: string; isDefaultSession?: boolean; initialHistory?: AITurn[]; initialAttachments?: ChatAttachment[]; commentCitation?: CommentCitation }
export interface AITurn { question: string; answer: string; attachmentIds?: string[] }
export interface AIResult { turnId?: string; question: string; answer: string; model: string; complete: boolean }
export interface ModelDetail {
  id: string; label: string; multimodal: boolean;
  context_window: number; context_label: string;
  reasoning_effort?: string[];
}
export interface ModelCatalog {
  available: boolean; default_model: string; models: string[];
  model_details?: Record<string, ModelDetail>;
}
export interface AISkill { id: string; name: string; instructions: string; enabled: boolean; version: string; modifiedAt: number }
export interface OutlineSection { id: string; title: string; level: number; parentId: string }
export type SupplementMode = 'auto' | 'new' | 'existing';
export interface SupplementTurn { question: string; answer: string }
export function supplementConversation(turns: SupplementTurn[]): SupplementTurn[] {
  const clean = turns
    .filter(turn => turn.question.trim() && turn.answer.trim())
    .map(turn => ({ question: turn.question.trim(), answer: turn.answer.trim() }))
    .filter((turn, index, all) => all.findIndex(item => item.question === turn.question && item.answer === turn.answer) === index);
  const selected: SupplementTurn[] = [];
  let bytes = 0;
  for (let index = clean.length - 1; index >= 0; index -= 1) {
    const turn = clean[index];
    const size = new TextEncoder().encode(turn.question + turn.answer).length;
    if (selected.length && (selected.length >= 100 || bytes + size > 240000)) break;
    selected.unshift(turn);
    bytes += size;
  }
  return selected;
}
export interface SupplementPreview { path: string; version: string; content: string; fragment: string; action: 'new' | 'existing' | 'mixed'; targetTitle: string; summary: string; renumbered: boolean }
export interface SupplementRequest {
  path: string; version: string; anchor: Anchor; question: string; answer: string; history: SupplementTurn[];
  sessionId?: string; turnId?: string; conversationScope: 'turn' | 'conversation'; model: string; skillIds: string[]; mode: SupplementMode; targetId: string;
}
export type SupplementStreamEvent =
  | { type: 'stage'; text: string }
  | { type: 'reasoning'; text: string }
  | { type: 'progress'; generated: number };

export async function streamSupplement(input: SupplementRequest, signal: AbortSignal, onEvent: (event: SupplementStreamEvent) => void): Promise<SupplementPreview> {
  const response = await fetch('/api/ai/supplement', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-DoraRead-Request': '1' },
    body: JSON.stringify({ ...input, stream: true }),
  });
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event('doraread-login-required'));
    const value = await response.json().catch(() => ({}));
    throw new Error(value.error || ([502, 503, 504].includes(response.status) ? '服务正在重启或暂时不可用，请稍后重试' : '服务暂时无法连接'));
  }
  if (!response.body || !response.headers.get('content-type')?.includes('text/event-stream')) throw new Error('整理过程无法读取');
  const reader = response.body.getReader(), decoder = new TextDecoder();
  let buffer = '', preview: SupplementPreview | null = null;
  const consume = (frame: string) => {
    const lines = frame.split('\n'), event = lines.find(line => line.startsWith('event:'))?.slice(6).trim();
    const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n');
    if (!data) return;
    const value = JSON.parse(data);
    if (event === 'stage' && typeof value.text === 'string') onEvent({ type: 'stage', text: value.text });
    else if (event === 'reasoning' && typeof value.text === 'string') onEvent({ type: 'reasoning', text: value.text });
    else if (event === 'progress' && typeof value.generated === 'number') onEvent({ type: 'progress', generated: value.generated });
    else if (event === 'done') preview = value as SupplementPreview;
    else if (event === 'error') throw new Error(value.message || '整理尚未完成，请重新生成');
  };
  try {
    while (true) {
      const result = await reader.read();
      buffer = (buffer + decoder.decode(result.value, { stream: !result.done })).replace(/\r\n/g, '\n');
      let index;
      while ((index = buffer.indexOf('\n\n')) !== -1) {
        consume(buffer.slice(0, index));
        buffer = buffer.slice(index + 2);
        if (preview) return preview;
      }
      if (result.done) break;
    }
    throw new Error('整理连接已中断，请重新生成');
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

export interface DocumentEditLine {
  kind: 'equal' | 'added' | 'removed';
  text: string;
  oldLine?: number;
  newLine?: number;
}
export interface DocumentEditHunk { lines: DocumentEditLine[] }
export interface DocumentEditPreview {
  path: string; version: string; content: string; summary: string;
  edits: number;
  hunks: DocumentEditHunk[]; stats: { added: number; removed: number };
}
export interface DocumentEditRequest {
  path: string; version: string; instruction: string; model: string; skillIds: string[]; anchor: Anchor;
  history: SupplementTurn[]; previousContent: string; previousSummary: string; feedback: string[];
}
export interface PendingDocumentEdit {
  turnId: string; path: string; version: string; instruction: string; model: string; feedback: string[];
  preview: DocumentEditPreview;
}
export type DocumentEditStreamEvent =
  | { type: 'stage'; text: string }
  | { type: 'reasoning'; text: string }
  | { type: 'progress'; generated: number };

export async function streamDocumentEdit(input: DocumentEditRequest, signal: AbortSignal, onEvent: (event: DocumentEditStreamEvent) => void): Promise<DocumentEditPreview> {
  const response = await fetch('/api/ai/edit', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-DoraRead-Request': '1' },
    body: JSON.stringify({ ...input, stream: true }),
  });
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event('doraread-login-required'));
    const value = await response.json().catch(() => ({}));
    throw new Error(value.error || ([502, 503, 504].includes(response.status) ? '服务正在重启或暂时不可用，请稍后重试' : '文档修改暂时无法连接'));
  }
  if (!response.body || !response.headers.get('content-type')?.includes('text/event-stream')) throw new Error('修改过程无法读取');
  const reader = response.body.getReader(), decoder = new TextDecoder();
  let buffer = '', preview: DocumentEditPreview | null = null;
  const consume = (frame: string) => {
    const lines = frame.split('\n'), event = lines.find(line => line.startsWith('event:'))?.slice(6).trim();
    const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n');
    if (!data) return;
    const value = JSON.parse(data);
    if (event === 'stage' && typeof value.text === 'string') onEvent({ type: 'stage', text: value.text });
    else if (event === 'reasoning' && typeof value.text === 'string') onEvent({ type: 'reasoning', text: value.text });
    else if (event === 'progress' && typeof value.generated === 'number') onEvent({ type: 'progress', generated: value.generated });
    else if (event === 'done') preview = value as DocumentEditPreview;
    else if (event === 'error') throw new Error(value.message || '文档修改尚未完成，请重新生成');
  };
  try {
    while (true) {
      const result = await reader.read();
      buffer = (buffer + decoder.decode(result.value, { stream: !result.done })).replace(/\r\n/g, '\n');
      let index;
      while ((index = buffer.indexOf('\n\n')) !== -1) {
        consume(buffer.slice(0, index));
        buffer = buffer.slice(index + 2);
        if (preview) return preview;
      }
      if (result.done) break;
    }
    throw new Error('修改连接已中断，请重新生成');
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
}

export type AgentRouteAction = 'answer' | 'edit';
export interface AgentEditContext {
  previousContent: string; previousSummary: string; feedback: string[];
}
export type AgentTurnStreamEvent =
  | { type: 'tool'; activity: MCPActivity }
  | { type: 'route'; action: AgentRouteAction }
  | { type: 'trace'; traceId: string }
  | { type: 'context'; plan: ContextPlan }
  | { type: 'stage'; text: string }
  | { type: 'reasoning'; text: string }
  | { type: 'progress'; generated: number }
  | { type: 'delta'; text: string };
export interface AgentTurnRequest {
  context: AIContext; question: string; model: string; reasoningEffort: string; history: AITurn[];
  skillIds: string[]; attachmentIds: string[]; pendingEdit?: { instruction: string; summary: string };
  editContext?: AgentEditContext; editorDirty?: boolean;
  mcpIds?: string[]; turnId?: string; contextMode?: string; pendingTurns?: ChatTurn[]; truncateHistory?: boolean;
}
export interface AgentTurnResult {
  action: AgentRouteAction; preview?: DocumentEditPreview; usage?: ChatUsage;
}

function usageCount(value: unknown): number | undefined {
  return typeof value === 'number' && Number.isFinite(value) && value >= 0 ? Math.trunc(value) : undefined;
}

export function parseChatUsage(value: unknown): ChatUsage | undefined {
  if (!value || typeof value !== 'object' || Array.isArray(value)) return undefined;
  const raw = value as Record<string, unknown>;
  const details = raw.input_tokens_details && typeof raw.input_tokens_details === 'object' && !Array.isArray(raw.input_tokens_details)
    ? raw.input_tokens_details as Record<string, unknown>
    : undefined;
  const inputTokens = usageCount(raw.input_tokens) ?? usageCount(raw.inputTokens) ?? usageCount(raw.prompt_tokens);
  const cachedTokens = usageCount(raw.cached_tokens) ?? usageCount(raw.cachedTokens) ?? usageCount(details?.cached_tokens);
  if (inputTokens === undefined) return undefined;
  const outputTokens = usageCount(raw.output_tokens) ?? usageCount(raw.outputTokens) ?? usageCount(raw.completion_tokens);
  const totalTokens = usageCount(raw.total_tokens) ?? usageCount(raw.totalTokens);
  const outputDetails = raw.output_tokens_details && typeof raw.output_tokens_details === 'object' && !Array.isArray(raw.output_tokens_details)
    ? raw.output_tokens_details as Record<string, unknown>
    : undefined;
  const reasoningTokens = usageCount(raw.reasoning_tokens) ?? usageCount(raw.reasoningTokens) ?? usageCount(outputDetails?.reasoning_tokens);
  return {
    inputTokens, ...(cachedTokens === undefined ? {} : { cachedTokens }),
    ...(outputTokens === undefined ? {} : { outputTokens }),
    ...(totalTokens === undefined ? {} : { totalTokens }),
    ...(reasoningTokens === undefined ? {} : { reasoningTokens }),
  };
}

export async function streamAgentTurn(input: AgentTurnRequest, signal: AbortSignal, onEvent: (event: AgentTurnStreamEvent) => void): Promise<AgentTurnResult> {
  const { context } = input;
  const response = await fetch('/api/ai/agent', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-DoraRead-Request': '1' },
    body: JSON.stringify(contextRequest(input)),
  });
  const traceId = response.headers.get('X-DoraRead-Trace-ID');
  if (traceId) onEvent({ type: 'trace', traceId });
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event('doraread-login-required'));
    const value = await response.json().catch(() => ({}));
    throw new Error(value.error || ([502, 503, 504].includes(response.status) ? 'Agent 服务正在重启或暂时不可用，请稍后重试' : 'Agent 暂时无法完成这次操作'));
  }
  if (!response.body || !response.headers.get('content-type')?.includes('text/event-stream')) throw new Error('Agent 输出格式无法读取');
  const reader = response.body.getReader(), decoder = new TextDecoder();
  let buffer = '', action: AgentRouteAction | null = null, preview: DocumentEditPreview | undefined, usage: ChatUsage | undefined, completed = false;
  const consume = (frame: string) => {
    const lines = frame.split('\n'), event = lines.find(line => line.startsWith('event:'))?.slice(6).trim();
    const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n');
    if (!data) return;
    const value = JSON.parse(data);
    if (event === 'tool' && typeof value.id === 'string') { onEvent({type:'tool',activity:value as MCPActivity}); }
    else if (event === 'context') { onEvent({ type: 'context', plan: value as ContextPlan }); }
    else if (event === 'route') {
      if (value.action !== 'answer' && value.action !== 'edit') throw new Error('Agent 返回了无效操作，请重新发送');
      const nextAction: AgentRouteAction = value.action;
      action = nextAction;
      onEvent({ type: 'route', action: nextAction });
    } else if (event === 'stage' && typeof value.text === 'string') onEvent({ type: 'stage', text: value.text });
    else if (event === 'reasoning' && typeof value.text === 'string') onEvent({ type: 'reasoning', text: value.text });
    else if (event === 'progress' && typeof value.generated === 'number') onEvent({ type: 'progress', generated: value.generated });
    else if (event === 'delta' && typeof value.text === 'string') onEvent({ type: 'delta', text: value.text });
    else if (event === 'usage') usage = parseChatUsage(value) ?? usage;
    else if (event === 'done') {
      completed = true;
      usage = parseChatUsage(value?.usage) ?? usage;
      if (action === 'edit') preview = value as DocumentEditPreview;
    } else if (event === 'error') throw new Error(value.message || 'Agent 尚未完成，请重新发送');
  };
  try {
    while (true) {
      const result = await reader.read();
      buffer = (buffer + decoder.decode(result.value, { stream: !result.done })).replace(/\r\n/g, '\n');
      let index;
      while ((index = buffer.indexOf('\n\n')) !== -1) {
        consume(buffer.slice(0, index));
        buffer = buffer.slice(index + 2);
      }
      if (completed) break;
      if (result.done) break;
    }
  } finally {
    await reader.cancel().catch(() => {});
    reader.releaseLock();
  }
  if (!completed) throw new Error('Agent 连接已中断，已保留收到的内容');
  const finalAction: AgentRouteAction | null = action;
  if (!finalAction) throw new Error('Agent 未返回路由结果，请重新发送');
  if (finalAction === 'edit' && !preview) throw new Error('Agent 未返回可确认的修改稿');
  return { action: finalAction, preview, usage };
}

export interface ChatTurn { mcpIds?: string[];
  id: string; context: AIContext; question: string; answer: string; model: string; skillIds: string[];
  status: 'generating' | 'done' | 'stopped' | 'error'; createdAt: number; synced?: boolean;
  sessionId?: string; attachments?: ChatAttachment[]; reasoning?: string; usage?: ChatUsage; traceId?: string; contextUsage?: ContextUsageData;
}
export interface ChatSession { id: string; documentPath: string; documentName: string; title: string; preview: string; createdAt: number; updatedAt: number; version: number; turnCount: number; archived: boolean; isDefault: boolean }
export interface SessionPage { sessions: ChatSession[]; defaultSession: ChatSession; hasMore: boolean }
export interface ChatPage { turns: ChatTurn[]; hasMore: boolean; sequence: number; session: ChatSession }

export async function streamAnswer(context: AIContext, question: string, model: string, reasoningEffort: string, history: AITurn[], signal: AbortSignal, onDelta: (text: string) => void, onReasoning: ((text: string) => void) | undefined, skillIds: string[] = [], attachmentIds: string[] = [], options: { mcpIds?: string[]; onTool?: (activity: MCPActivity) => void; turnId?: string; pendingTurns?: ChatTurn[]; truncateHistory?: boolean; onTrace?: (traceId: string) => void; onContext?: (plan: ContextPlan) => void } = {}): Promise<ChatUsage | undefined> {
  const response = await fetch('/api/ai/ask', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-DoraRead-Request': '1' },
    body: JSON.stringify(contextRequest({ context, question, model, reasoningEffort, history, skillIds, attachmentIds, mcpIds: options.mcpIds, turnId: options.turnId, pendingTurns: options.pendingTurns, truncateHistory: options.truncateHistory })),
  });
  const traceId = response.headers.get('X-DoraRead-Trace-ID'); if (traceId) options.onTrace?.(traceId);
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event('doraread-login-required'));
    const error = await response.json().catch(() => ({})); throw new Error(error.error || '暂时无法完成提问');
  }
  if (!response.body || !response.headers.get('content-type')?.includes('text/event-stream')) throw new Error('回答格式无法读取');
  const reader = response.body.getReader(), decoder = new TextDecoder();
  let buffer = '', completed = false, usage: ChatUsage | undefined;
  const consume = (frame: string) => {
    const lines = frame.split('\n'), event = lines.find(line => line.startsWith('event:'))?.slice(6).trim();
    const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n');
    if (!data) return;
    const value = JSON.parse(data);
    if (event === 'tool') options.onTool?.(value as MCPActivity);
    else if (event === 'context') options.onContext?.(value as ContextPlan);
    else if (event === 'delta' && typeof value.text === 'string') onDelta(value.text);
    else if (event === 'reasoning' && typeof value.text === 'string') onReasoning?.(value.text);
    else if (event === 'done') {
      completed = true;
      usage = parseChatUsage(value?.usage);
    }
    else if (event === 'error') throw new Error(value.message || '回答尚未完成，已保留收到的内容');
  };
  try {
    while (true) {
      const result = await reader.read();
      buffer = (buffer + decoder.decode(result.value, { stream: !result.done })).replace(/\r\n/g, '\n');
      let index;
      while ((index = buffer.indexOf('\n\n')) !== -1) { consume(buffer.slice(0, index)); buffer = buffer.slice(index + 2); }
      if (completed) return usage;
      if (result.done) break;
    }
    if (!completed) throw new Error('回答连接已中断，已保留收到的内容');
  } finally { await reader.cancel().catch(() => {}); reader.releaseLock(); }
}
