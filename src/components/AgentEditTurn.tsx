import { useState } from 'react';
import { AlertCircle, Check, ChevronDown, Loader2, Sparkles, Undo2 } from 'lucide-react';
import type { DocumentEditPreview } from '../cloud/ai';

export interface AgentEditState {
  steps: string[];
  generated: number;
  error: string;
  status: 'generating' | 'done' | 'error' | 'stopped' | 'applied' | 'discarded';
  preview?: DocumentEditPreview;
}

interface Props {
  state: AgentEditState;
  active: boolean;
  onApply: () => Promise<void>;
  onDiscard: () => void;
}

function completedStep(text: string) {
  return text
    .replace(/正在生成修改补丁/g, '已生成修改补丁')
    .replace(/正在接收修改补丁/g, '已接收修改补丁')
    .replace(/正在应用并计算差异/g, '已应用并计算差异')
    .replace(/正在连接模型/g, '已连接模型')
    .replace(/正在读取/g, '已读取');
}

export default function AgentEditTurn({ state, active, onApply, onDiscard }: Props) {
  const [busy, setBusy] = useState(false);
  const [failure, setFailure] = useState('');
  const preview = state.preview;
  const statusText = state.status === 'generating' ? '正在修改文档'
    : state.status === 'applied' ? '修改已写入'
      : state.status === 'discarded' ? '已撤销修改提案'
        : state.status === 'error' ? '修改未完成'
          : state.status === 'stopped' ? '已停止生成'
            : preview ? '等待确认' : '已生成';

  async function apply() {
    if (busy || !preview) return;
    setBusy(true);
    setFailure('');
    try {
      await onApply();
    } catch (caught) {
      setFailure(String(caught instanceof Error ? caught.message : caught));
    } finally {
      setBusy(false);
    }
  }

  return <div className="agent-edit" aria-label="AI 文档修改提案">
    <div className="agent-edit-head">
      {state.status === 'generating' ? <Loader2 size={13} className="spin"/> : <Sparkles size={13}/>}
      <span>修改文档</span>
      <small>{statusText}{preview && state.status === 'done' ? ` · ${preview.edits} 处 · +${preview.stats.added} −${preview.stats.removed}` : ''}</small>
    </div>
    {state.steps.length > 0 && state.status === 'generating' && <div className="agent-edit-steps" role="log" aria-live="polite">
      {state.steps.map((text, index) => {
        const current = index === state.steps.length - 1;
        return <p className={current ? 'agent-edit-step-current' : 'agent-edit-step-complete'} aria-current={current ? 'step' : undefined} key={`${index}-${text}`}>
          <span>{current ? <Loader2 size={11} className="spin"/> : <Check size={11}/>}</span>{current ? text : completedStep(text)}
        </p>;
      })}
      {state.generated > 0 && <p className="agent-edit-count">已生成 {state.generated.toLocaleString()} 字符补丁</p>}
    </div>}
    {state.status === 'done' && state.steps.length > 0 && <details className="agent-edit-steps-details">
      <summary><ChevronDown size={12}/>查看修改过程</summary>
      {state.steps.map((text, index) => <p className="agent-edit-step-complete" key={`${index}-${text}`}><span><Check size={11}/></span>{completedStep(text)}</p>)}
    </details>}
    {(state.status === 'error' || state.status === 'stopped') && state.steps.length > 0 && <details className="agent-edit-steps-details">
      <summary><ChevronDown size={12}/>查看修改过程</summary>
      {state.steps.map((text, index) => {
        const last = index === state.steps.length - 1;
        return <p className={last ? 'agent-edit-step-failed' : 'agent-edit-step-complete'} key={`${index}-${text}`}>
          <span>{last ? <AlertCircle size={11}/> : <Check size={11}/>}</span>{last ? text : completedStep(text)}
        </p>;
      })}
    </details>}
    {state.error && <p className="chat-error" role="alert">{state.error}</p>}
    {failure && <p className="chat-error" role="alert">{failure}</p>}
    {preview && state.status !== 'discarded' && <div className="agent-edit-proposal">
      <p className="agent-edit-summary">{preview.summary}</p>
      <div className="ai-edit-diff" role="region" aria-label="文档修改差异">
        {preview.hunks.map((hunk, hunkIndex) => <div className="ai-edit-hunk" key={hunkIndex}>
          {hunk.lines.map((line, lineIndex) => <div className={`ai-diff-line ${line.kind}`} key={`${hunkIndex}-${lineIndex}`}>
            <span className="diff-line-no">{line.oldLine || ''}</span>
            <span className="diff-line-no">{line.newLine || ''}</span>
            <span className="diff-marker">{line.kind === 'added' ? '+' : line.kind === 'removed' ? '−' : ' '}</span>
            <span className="diff-text">{line.text || '\u00a0'}</span>
          </div>)}
        </div>)}
      </div>
      {active && state.status !== 'applied' && <div className="agent-edit-actions">
        <span>正文中已用绿色标出改动，确认后才会写入。</span>
        <button type="button" className="subtle-button" disabled={busy} onClick={onDiscard}><Undo2 size={13}/>撤销</button>
        <button type="button" className="primary-button compact" disabled={busy} onClick={() => void apply()}>{busy ? <Loader2 size={13} className="spin"/> : <Check size={13}/>}确认写入</button>
      </div>}
      {!active && state.status === 'done' && <p className="agent-edit-applied muted"><Undo2 size={13}/>这份提案已在正文栏结束。</p>}
      {state.status === 'applied' && <p className="agent-edit-applied"><Check size={13}/>已写入文档并同步到云端。</p>}
    </div>}
    {state.status === 'discarded' && <p className="agent-edit-applied muted"><Undo2 size={13}/>已恢复原文。可以继续输入新的修改要求。</p>}
  </div>;
}
