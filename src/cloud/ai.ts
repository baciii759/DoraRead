import type { Anchor } from '../types';

export interface CommentCitation { threadId: string; messageId?: string; author: string; text: string }
export interface ChatAttachment { id: string; name: string; mime: string; size: number; url: string }
export interface AIReference { anchor: Anchor; scope: 'selection' | 'document'; nonce: number; version: string; commentCitation?: CommentCitation }
export interface AIContext { path: string; version: string; anchor: Anchor; title: string; scope?: 'selection' | 'document'; initialQuestion?: string; initialModel?: string; initialReasoningEffort?: string; initialSkillIds?: string[]; sessionId?: string; isDefaultSession?: boolean; initialHistory?: AITurn[]; initialAttachments?: ChatAttachment[]; commentCitation?: CommentCitation }
export interface AITurn { question: string; answer: string; attachmentIds?: string[] }
export interface AIResult { question: string; answer: string; model: string; complete: boolean }
export interface ModelDetails { label?: string; context_label?: string; context_window?: number; reasoning_effort?: string[]; multimodal?: boolean }
export interface ModelCatalog { available: boolean; default_model: string; models: string[]; model_details?: Record<string,ModelDetails> }
export const modelLabel=(catalog:ModelCatalog|null,id:string)=>{const info=catalog?.model_details?.[id];return (info?.label||id)+(info?.context_label?' · '+info.context_label:'');};
export const reasoningLevels=(catalog:ModelCatalog|null,id:string)=>{const values=catalog?.model_details?.[id]?.reasoning_effort;return Array.isArray(values)?values.filter(value=>typeof value==='string'&&['none','minimal','low','medium','high','xhigh','max'].includes(value)):[];};
export interface AISkill { id: string; name: string; instructions: string; enabled: boolean; version: string; modifiedAt: number }
export interface OutlineSection { id: string; title: string; level: number; parentId: string }
export type SupplementMode = 'auto' | 'new' | 'existing';
export interface SupplementPreview { path: string; version: string; content: string; fragment: string; action: 'new' | 'existing'; targetTitle: string; summary: string; renumbered: boolean }
export interface ChatTurn {
  id: string; context: AIContext; question: string; answer: string; reasoning?: string; model: string; skillIds: string[];
  status: 'generating' | 'done' | 'stopped' | 'error'; createdAt: number; synced?: boolean;
  sessionId?: string; attachments?: ChatAttachment[];
}
export interface ChatSession { id: string; documentPath: string; documentName: string; title: string; preview: string; createdAt: number; updatedAt: number; version: number; turnCount: number; archived: boolean; isDefault: boolean }
export interface SessionPage { sessions: ChatSession[]; defaultSession: ChatSession; hasMore: boolean }
export interface ChatPage { turns: ChatTurn[]; hasMore: boolean; sequence: number; session: ChatSession }

export async function streamAnswer(context: AIContext, question: string, model: string, history: AITurn[], signal: AbortSignal, onDelta: (text: string) => void, skillIds: string[] = [], attachmentIds: string[] = [],reasoningEffort='',onReasoning:(text:string)=>void=()=>{}) {
  const response = await fetch('/api/ai/ask', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-Folio-Request': '1' },
    body: JSON.stringify({ path: context.path, version: context.version, anchor: context.anchor, question, model, history, scope: context.scope || 'selection', skillIds, sessionId: context.sessionId, attachmentIds, commentCitation: context.commentCitation,...(reasoningEffort?{reasoningEffort}:{}) }),
  });
  if (!response.ok) {
    if (response.status === 401) window.dispatchEvent(new Event('folio-login-required'));
    const error = await response.json().catch(() => ({})); throw new Error(error.error || '暂时无法完成提问');
  }
  if (!response.body || !response.headers.get('content-type')?.includes('text/event-stream')) throw new Error('回答格式无法读取');
  const reader = response.body.getReader(), decoder = new TextDecoder();
  let buffer = '', completed = false;
  const consume = (frame: string) => {
    const lines = frame.split('\n'), event = lines.find(line => line.startsWith('event:'))?.slice(6).trim();
    const data = lines.filter(line => line.startsWith('data:')).map(line => line.slice(5).trimStart()).join('\n');
    if (!data) return;
    const value = JSON.parse(data);
    if (event === 'delta' && typeof value.text === 'string') onDelta(value.text);
    else if (event === 'reasoning' && typeof value.text === 'string') onReasoning(value.text);
    else if (event === 'done') completed = true;
    else if (event === 'error') throw new Error(value.message || '回答尚未完成，已保留收到的内容');
  };
  try {
    while (true) {
      const result = await reader.read();
      buffer = (buffer + decoder.decode(result.value, { stream: !result.done })).replace(/\r\n/g, '\n');
      let index;
      while ((index = buffer.indexOf('\n\n')) !== -1) { consume(buffer.slice(0, index)); buffer = buffer.slice(index + 2); }
      if (completed) return;
      if (result.done) break;
    }
    if (!completed) throw new Error('回答连接已中断，已保留收到的内容');
  } finally { await reader.cancel().catch(() => {}); reader.releaseLock(); }
}
