import { useEffect, useRef, useState } from 'react';
import { Check, Loader2, Sparkles, Square } from 'lucide-react';
import { request } from '../cloud/bridge';
import {
  streamDocumentEdit,
  type AIContext,
  type DocumentEditPreview,
  type DocumentEditStreamEvent,
  type ModelCatalog,
  type SupplementTurn,
} from '../cloud/ai';
import { StyledSelect } from './UI';

interface Props {
  context: AIContext;
  instruction: string;
  history: SupplementTurn[];
  skillIds: string[];
  model: string;
  dirty: boolean;
  onApply: (preview: DocumentEditPreview) => Promise<void>;
  onBusy: (busy: boolean) => void;
}

interface Attempt {
  feedback: string[];
  previousContent: string;
  previousSummary: string;
}

export default function AIDocumentEdit({ context, instruction, history, skillIds, model, dirty, onApply, onBusy }: Props) {
  const [catalog, setCatalog] = useState<ModelCatalog | null>(null);
  const [selectedModel, setSelectedModel] = useState(model);
  const [generating, setGenerating] = useState(false);
  const [saving, setSaving] = useState(false);
  const [preview, setPreview] = useState<DocumentEditPreview | null>(null);
  const [appliedFeedback, setAppliedFeedback] = useState<string[]>([]);
  const [feedback, setFeedback] = useState('');
  const [steps, setSteps] = useState<string[]>([]);
  const [reasoning, setReasoning] = useState('');
  const [generated, setGenerated] = useState(0);
  const [error, setError] = useState('');
  const active = useRef<AbortController | null>(null);
  const processRef = useRef<HTMLDivElement>(null);
  const reasoningQueue = useRef('');
  const reasoningFrame = useRef<number | null>(null);
  const alive = useRef(true);
  const started = useRef(false);
  const lastAttempt = useRef<Attempt | null>(null);

  useEffect(() => {
    alive.current = true;
    return () => {
      alive.current = false;
      active.current?.abort();
      if (reasoningFrame.current !== null) window.cancelAnimationFrame(reasoningFrame.current);
      onBusy(false);
    };
  }, []);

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

  useEffect(() => {
    if (started.current) return;
    started.current = true;
    if (dirty) {
      setError('源文有未保存的修改，请先保存，再让 AI 修改文档。');
      return;
    }
    void generate([], '', '');
  }, []);

  useEffect(() => {
    const scroller = processRef.current;
    if (scroller) scroller.scrollTop = scroller.scrollHeight;
  }, [steps, reasoning, generated]);

  function resetProcess() {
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

  function handleProgress(event: DocumentEditStreamEvent) {
    if (event.type === 'stage') pushStep(event.text);
    else if (event.type === 'reasoning') {
      reasoningQueue.current += event.text;
      if (reasoningFrame.current === null) reasoningFrame.current = window.requestAnimationFrame(() => {
        reasoningFrame.current = null;
        const chunk = reasoningQueue.current;
        reasoningQueue.current = '';
        if (alive.current && chunk) setReasoning(current => (current + chunk).slice(-24000));
      });
    } else {
      setGenerated(event.generated);
    }
  }

  async function generate(nextFeedback: string[], previousContent: string, previousSummary: string) {
    if (dirty || generating || saving || !selectedModel) return;
    const attempt = { feedback: nextFeedback, previousContent, previousSummary };
    lastAttempt.current = attempt;
    const controller = new AbortController();
    active.current = controller;
    setGenerating(true);
    onBusy(true);
    setError('');
    resetProcess();
    pushStep(previousContent ? '正在读取上一版修改稿和反馈' : '正在读取文档全文');
    try {
      const value = await streamDocumentEdit({
        path: context.path,
        version: context.version,
        anchor: context.anchor,
        instruction,
        history,
        model: selectedModel,
        skillIds,
        previousContent,
        previousSummary,
        feedback: nextFeedback,
      }, controller.signal, handleProgress);
      if (alive.current && !controller.signal.aborted) {
        setPreview(value);
        setAppliedFeedback(nextFeedback);
        setFeedback('');
      }
    } catch (caught) {
      if (alive.current && !controller.signal.aborted) setError((caught as Error).message);
      if (alive.current && controller.signal.aborted) pushStep('已停止生成');
    } finally {
      if (alive.current) {
        setGenerating(false);
        onBusy(false);
      }
      if (active.current === controller) active.current = null;
    }
  }

  async function submitFeedback() {
    const next = feedback.trim();
    if (!preview || !next || generating || saving) return;
    await generate([...appliedFeedback, next], preview.content, preview.summary);
  }

  async function retry() {
    if (!lastAttempt.current) {
      await generate([], '', '');
      return;
    }
    await generate(lastAttempt.current.feedback, lastAttempt.current.previousContent, lastAttempt.current.previousSummary);
  }

  async function apply() {
    if (!preview || dirty || saving || generating) return;
    setSaving(true);
    onBusy(true);
    setError('');
    try {
      await onApply(preview);
    } catch (caught) {
      if (alive.current) setError((caught as Error).message);
    } finally {
      if (alive.current) {
        setSaving(false);
        onBusy(false);
      }
    }
  }

  const process = <div className="ai-supplement-process">
    <div className="ai-supplement-process-head">
      {generating ? <Loader2 size={13} className="spin"/> : <Sparkles size={13}/>}
      <span>{generating ? '修改过程' : '修改记录'}</span>
      {generated > 0 && <small>已生成 {generated.toLocaleString()} 字符</small>}
    </div>
    <div className="ai-supplement-process-scroll" ref={processRef} role="log" aria-live="polite">
      {steps.map((text, index) => <p className="ai-supplement-process-step" key={`${index}-${text}`}><span>{index + 1}</span>{text}</p>)}
      {reasoning && <div className="ai-supplement-reasoning"><strong>模型思考</strong><pre>{reasoning}</pre></div>}
      {generating && !reasoning && generated === 0 && <p className="ai-supplement-process-wait">等待模型响应…</p>}
    </div>
  </div>;

  return <section className="ai-edit" aria-label="AI 修改文档">
    <div className="ai-answer-heading"><span><Sparkles size={15}/>AI 直接修改文档</span></div>
    <p className="ai-note">先生成完整修改稿，不会立即写入。审阅差异后可继续反馈修改，确认后才按当前版本保存。</p>
    {dirty && <div className="ai-error" role="alert"><span>源文有未保存的修改。请关闭窗口并保存后重试，避免覆盖草稿。</span></div>}
    <div className="ai-edit-request">
      <span>修改要求</span>
      <blockquote>{instruction}</blockquote>
      {appliedFeedback.length > 0 && <details><summary>查看后续反馈（{appliedFeedback.length} 轮）</summary><ol>{appliedFeedback.map((item, index) => <li key={`${index}-${item}`}>{item}</li>)}</ol></details>}
    </div>
    <div className="ai-edit-model">
      <label><span>修改模型</span><StyledSelect aria-label="修改模型" value={selectedModel} disabled={generating || saving || !catalog?.available} onChange={event => setSelectedModel(event.target.value)}>{!catalog?.models.length && <option value={selectedModel}>{selectedModel || '暂不可用'}</option>}{catalog?.models.map(id => <option key={id} value={id}>{catalog.model_details?.[id]?.label || id}</option>)}</StyledSelect></label>
      <div className="ai-edit-generate">
        {generating
          ? <button type="button" className="subtle-button" onClick={() => active.current?.abort()}><Square size={13}/>停止生成</button>
          : <button type="button" className="subtle-button" disabled={dirty || saving || !selectedModel} onClick={() => void retry()}><Sparkles size={13}/>{preview ? '按当前反馈重试' : '重新生成'}</button>}
      </div>
    </div>
    {(generating || steps.length > 0 || reasoning || generated > 0) && (generating ? process : <details className="ai-supplement-process-details"><summary>查看修改过程</summary>{process}</details>)}
    {error && <div className="ai-error" role="alert"><span>{error}</span>{!generating && <button type="button" onClick={() => void retry()}>重试</button>}</div>}
    {preview && <div className="ai-edit-preview">
      <div className="ai-edit-summary">
        <div><strong>修改提案</strong><span className="diff-stat added">+{preview.stats.added}</span><span className="diff-stat removed">−{preview.stats.removed}</span></div>
        <p>{preview.summary}</p>
      </div>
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
      <details className="ai-edit-full"><summary>查看完整修改稿</summary><pre>{preview.content}</pre></details>
      <div className="ai-edit-feedback">
        <label htmlFor="ai-edit-feedback">不满意？继续告诉 AI 怎么改</label>
        <textarea id="ai-edit-feedback" rows={3} value={feedback} disabled={generating || saving} onChange={event => setFeedback(event.target.value)} placeholder="例如：标题改成需求分析，正文再短一点，或者把第二段移到末尾…" onKeyDown={event => { if ((event.metaKey || event.ctrlKey) && event.key === 'Enter') { event.preventDefault(); void submitFeedback(); } }}/>
        <div className="ai-edit-feedback-actions">
          <button type="button" className="subtle-button" disabled={!feedback.trim() || generating || saving} onClick={() => void submitFeedback()}>{generating ? <Loader2 size={13} className="spin"/> : <Sparkles size={13}/>}继续修改</button>
        </div>
      </div>
      <div className="ai-edit-actions">
        <span>尚未写入文档。确认后才会保存并同步到云端。</span>
        <button type="button" className="primary-button" disabled={dirty || saving || generating} onClick={() => void apply()}>{saving ? <Loader2 size={14} className="spin"/> : <Check size={14}/>}确认写入</button>
      </div>
    </div>}
  </section>;
}
