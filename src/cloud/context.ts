import type { AgentTurnRequest, AITurn, ChatTurn } from './ai';
import { request } from './bridge';

export interface ContextSection { id: string; title: string; content?: string; tokens: number; countMethod?: 'estimated' | 'provider'; note?: string }
export interface ContextSummary { id: string; sourceHash: string; coveredIds: string[]; content: string; model: string; createdAt: number }
export interface ContextPlan {
  id: string; model: string; sessionId?: string; window: number; windowKnown: boolean;
  outputReserve: number; safetyMargin: number; inputBudget: number; inputTokens: number; fullInputTokens: number;
  countMethod: 'estimated' | 'provider' | 'provider-text'; historyCount: number; includedIds: string[]; excludedIds: string[];
  summary?: ContextSummary; needsSummary: boolean; note?: string; sections: ContextSection[]; policyVersion: string;
}
export interface ContextUsageData {
  window: number; windowKnown: boolean; inputTokens: number; outputReserve: number; countMethod: string;
  historyCount: number; includedCount: number; summaryCount: number; excludedCount: number;
}
export function contextUsage(plan: ContextPlan): ContextUsageData {
  return { window: plan.window, windowKnown: plan.windowKnown, inputTokens: plan.inputTokens, outputReserve: plan.outputReserve,
    countMethod: plan.countMethod, historyCount: plan.historyCount, includedCount: plan.includedIds.length,
    summaryCount: plan.summary?.coveredIds.length || 0, excludedCount: plan.excludedIds.length };
}
export interface ContextRequest {
  path: string; version: string; documentVersion?: string; anchor: AgentTurnRequest['context']['anchor'];
  question: string; model: string; reasoning_effort?: string; history: AITurn[]; scope: string;
  skillIds: string[]; sessionId?: string; attachmentIds: string[];
  commentCitation?: AgentTurnRequest['context']['commentCitation']; pendingEdit?: AgentTurnRequest['pendingEdit'];
  editContext?: AgentTurnRequest['editContext']; editorDirty?: boolean; contextMode?: string;
  mcpIds?: string[]; turnId?: string; pendingTurns?: ChatTurn[]; truncateHistory?: boolean;
}
export function contextRequest(input: AgentTurnRequest): ContextRequest {
  const { context } = input;
  const mode = input.contextMode ?? (context.sessionId ? 'session' : '');
  return { path: context.path, version: context.version, documentVersion: context.documentVersion, anchor: context.anchor,
    question: input.question, model: input.model, reasoning_effort: input.reasoningEffort || undefined,
    history: mode === 'session' ? [] : input.history, scope: context.scope || 'selection', skillIds: input.skillIds,
    sessionId: context.sessionId, mcpIds: input.mcpIds || [], attachmentIds: input.attachmentIds, commentCitation: context.commentCitation,
    pendingEdit: input.pendingEdit, editContext: input.editContext, editorDirty: input.editorDirty,
    contextMode: mode || undefined, turnId: input.turnId, pendingTurns: input.pendingTurns, truncateHistory: input.truncateHistory || undefined };
}
export async function previewContext(input: ContextRequest, details: boolean, signal: AbortSignal): Promise<ContextPlan> {
  const response = await fetch('/api/ai/context/preview', { method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-DoraRead-Request': '1' }, body: JSON.stringify({ ...input, contextDetails: details }) });
  const value = await response.json();
  if (!response.ok) throw new Error(value.error || '上下文暂时无法读取');
  return value;
}
export interface TraceObservation {
  id: string; trace_id: string; parent_observation_id: string; type: string; name: string; model: string;
  input: string; output: string; status: string; status_message: string; latency_ms: number;
  input_tokens: number; output_tokens: number; start_time: string; attributes: Record<string, unknown>;
}
export interface TraceLog {
  trace: { id: string; name: string; status: string; session_id: string; started_at: string };
  entries: TraceObservation[];
}
export interface TurnContexts { configured: boolean; traces: TraceLog[]; total?: number }
export function turnContexts(path: string, sessionId: string | undefined, turnId: string) {
  return request<TurnContexts>('/api/ai/context/turn?' + new URLSearchParams({ path, turnId, ...(sessionId ? { sessionId } : {}) }));
}
export function contextWindowPercent(tokens: number, window: number | undefined): number | null {
  if (!window || !Number.isFinite(window) || window <= 0 || !Number.isFinite(tokens) || tokens < 0) return null;
  return tokens / window * 100;
}
export function compactTokens(value: number): string {
  if (value >= 1000000) return `${(value / 1000000).toFixed(1).replace(/\.0$/, '')}M`;
  if (value >= 1000) return `${(value / 1000).toFixed(1).replace(/\.0$/, '')}k`;
  return Math.round(value).toLocaleString('zh-CN');
}
