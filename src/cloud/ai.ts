import type { Anchor } from '../types';

export interface AIContext { path: string; version: string; anchor: Anchor; title: string }
export interface AITurn { question: string; answer: string }
export interface AIResult { question: string; answer: string; model: string; complete: boolean }
export interface ModelCatalog { available: boolean; default_model: string; models: string[] }

export async function streamAnswer(context: AIContext, question: string, model: string, history: AITurn[], signal: AbortSignal, onDelta: (text: string) => void) {
  const response = await fetch('/api/ai/ask', {
    method: 'POST', credentials: 'same-origin', signal,
    headers: { 'Content-Type': 'application/json', 'X-Folio-Request': '1' },
    body: JSON.stringify({ path: context.path, version: context.version, anchor: context.anchor, question, model, history }),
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
