import { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Bot, Check, ChevronDown, ChevronRight } from 'lucide-react';
import type { ModelDetail } from '../cloud/ai';

interface Props {
  models: string[];
  details?: Record<string, ModelDetail>;
  value: string;
  effort: string;
  onChange: (model: string, effort: string) => void;
  disabled?: boolean;
  loading?: boolean;
  className?: string;
}

const effortText = (value: string) => {
  if (!value) return '默认';
  if (value === 'max') return 'Max';
  return value.charAt(0).toUpperCase() + value.slice(1);
};

const modelMeta = (detail?: ModelDetail) => [detail?.multimodal ? '多模态' : '', detail?.context_label || ''].filter(Boolean).join(' · ');

const openAIPath = 'M11.248 18.25q-.825 0-1.568-.314a4.3 4.3 0 0 1-1.32-.874 4 4 0 0 1-1.304.214 4 4 0 0 1-2.046-.544 4.27 4.27 0 0 1-1.518-1.485 4 4 0 0 1-.56-2.095q0-.48.131-1.04A4.4 4.4 0 0 1 2.04 10.71a4.07 4.07 0 0 1 .017-3.4 4.2 4.2 0 0 1 1.056-1.418 3.8 3.8 0 0 1 1.6-.842 3.9 3.9 0 0 1 .76-1.683q.593-.759 1.451-1.188a4.04 4.04 0 0 1 1.832-.429q.825 0 1.567.313.742.314 1.32.875a4 4 0 0 1 1.304-.215q1.106 0 2.046.545a4.14 4.14 0 0 1 1.501 1.485q.578.941.578 2.095 0 .48-.132 1.04.66.61 1.023 1.419.363.792.363 1.666 0 .892-.38 1.717a4.3 4.3 0 0 1-1.072 1.435 3.8 3.8 0 0 1-1.584.825 3.8 3.8 0 0 1-.775 1.683 4.06 4.06 0 0 1-1.436 1.188 4.04 4.04 0 0 1-1.832.429m-4.076-2.062q.825 0 1.435-.347l3.103-1.782a.36.36 0 0 0 .164-.313v-1.42L7.881 14.62a.67.67 0 0 1-.726 0l-3.118-1.798a.5.5 0 0 1-.017.115v.198q0 .841.396 1.551.413.693 1.139 1.089a3.2 3.2 0 0 0 1.617.412m.165-2.69a.4.4 0 0 0 .181.05q.083 0 .165-.05l1.238-.71-3.977-2.31a.7.7 0 0 1-.363-.643v-3.58q-.825.362-1.32 1.122a2.9 2.9 0 0 0-.495 1.65q0 .809.413 1.55.412.743 1.072 1.123zm3.91 3.663q.875 0 1.585-.396a2.96 2.96 0 0 0 1.534-2.64v-3.564a.32.32 0 0 0-.165-.297l-1.254-.726v4.604a.7.7 0 0 1-.363.643l-3.119 1.799a3 3 0 0 0 1.783.577m.627-6.039V8.878L10.01 7.822 8.129 8.878v2.244l1.881 1.056zM7.057 5.859a.7.7 0 0 1 .363-.644l3.119-1.798a3 3 0 0 0-1.782-.578q-.874 0-1.584.396A2.96 2.96 0 0 0 6.05 4.324a3.07 3.07 0 0 0-.396 1.551v3.547q0 .199.165.314l1.237.726zm8.383 7.887q.825-.364 1.303-1.123.495-.758.495-1.65a3.15 3.15 0 0 0-.412-1.55q-.413-.743-1.073-1.123l-3.086-1.782q-.099-.065-.181-.049a.3.3 0 0 0-.165.05l-1.238.692 3.993 2.327a.6.6 0 0 1 .264.264.64.64 0 0 1 .1.363zm-3.317-8.382a.63.63 0 0 1 .726 0l3.135 1.831v-.297q0-.792-.396-1.501a2.86 2.86 0 0 0-1.105-1.155q-.71-.43-1.65-.43-.825 0-1.436.347L8.294 5.941a.36.36 0 0 0-.165.314v1.418z';
const deepSeekPath = 'M23.748 4.651c-.254-.124-.364.113-.512.233-.051.04-.094.09-.137.137-.372.397-.806.657-1.373.626-.829-.046-1.537.214-2.163.848-.133-.782-.575-1.248-1.247-1.548-.352-.155-.708-.311-.955-.65-.172-.24-.219-.509-.305-.774-.055-.16-.11-.323-.293-.35-.2-.031-.278.136-.356.276-.313.572-.434 1.202-.422 1.84.027 1.436.633 2.58 1.838 3.393.137.094.172.187.129.323-.082.28-.18.553-.266.833-.055.179-.137.218-.328.14a5.5 5.5 0 0 1-1.737-1.179c-.857-.828-1.631-1.743-2.597-2.46a12 12 0 0 0-.689-.47c-.985-.957.13-1.743.387-1.836.27-.098.094-.433-.778-.428-.872.003-1.67.295-2.687.685a3 3 0 0 1-.465.136 9.6 9.6 0 0 0-2.883-.101c-1.885.21-3.39 1.1-4.497 2.622C.082 8.776-.231 10.854.152 13.02c.403 2.284 1.568 4.175 3.36 5.653 1.857 1.533 3.997 2.284 6.438 2.14 1.482-.085 3.132-.284 4.994-1.86.47.234.962.328 1.78.398.629.058 1.235-.031 1.705-.129.735-.155.684-.836.418-.961-2.155-1.004-1.682-.595-2.112-.926 1.095-1.295 2.768-3.598 3.284-6.733.05-.346.115-.834.108-1.114-.004-.171.035-.238.23-.257a4.2 4.2 0 0 0 1.545-.475c1.397-.763 1.96-2.016 2.093-3.517.02-.23-.004-.467-.247-.588M11.58 18.168c-2.088-1.642-3.101-2.183-3.52-2.16-.39.024-.32.472-.234.763.09.288.207.487.371.74.114.167.192.416-.113.603-.673.416-1.842-.14-1.897-.168-1.361-.801-2.5-1.86-3.301-3.306-.775-1.393-1.225-2.888-1.299-4.482-.02-.385.094-.522.477-.592a4.7 4.7 0 0 1 1.53-.038c2.131.311 3.946 1.264 5.467 2.774.868.86 1.525 1.887 2.202 2.89.72 1.066 1.494 2.082 2.48 2.915.348.291.626.513.892.677-.802.09-2.14.109-3.055-.615zm1.001-6.44a.306.306 0 0 1 .415-.287.3.3 0 0 1 .113.074.3.3 0 0 1 .086.214c0 .17-.136.307-.308.307a.303.303 0 0 1-.306-.307m3.11 1.596c-.2.081-.4.151-.591.16a1.25 1.25 0 0 1-.798-.254c-.274-.23-.47-.358-.551-.758a1.7 1.7 0 0 1 .015-.588c.07-.327-.007-.537-.238-.727-.188-.156-.426-.199-.689-.199a.6.6 0 0 1-.254-.078.253.253 0 0 1-.114-.358 1 1 0 0 1 .192-.21c.356-.202.767-.136 1.146.016.352.144.618.408 1.001.782.392.451.462.576.685.915.176.264.336.536.446.848.066.194-.02.353-.25.45';
const anthropicPath = 'M17.3041 3.541h-3.6718l6.696 16.918H24Zm-10.6082 0L0 20.459h3.7442l1.3693-3.5527h7.0052l1.3693 3.5528h3.7442L10.5363 3.5409Zm-.3712 10.2232 2.2914-5.9456 2.2914 5.9456Z';

const modelProvider = (id: string, detail?: ModelDetail) => {
  const text = `${id} ${detail?.label || ''}`.toLowerCase();
  if (text.includes('deepseek')) return 'deepseek';
  if (text.includes('claude') || text.includes('anthropic')) return 'anthropic';
  if (text.includes('gpt') || /(^|[^a-z])o[1-9]/.test(text)) return 'openai';
  return 'other';
};

function ProviderIcon({ id, detail }: { id: string; detail?: ModelDetail }) {
  const provider = modelProvider(id, detail);
  const label = provider === 'deepseek' ? 'DeepSeek' : provider === 'anthropic' ? 'Claude' : provider === 'openai' ? 'OpenAI' : '模型';
  return <span className={`model-provider-icon is-${provider}`} title={label} aria-hidden="true">
    {provider === 'deepseek' ? <svg viewBox="0 0 24 24" width="13" height="13"><path fill="currentColor" d={deepSeekPath}/></svg> : provider === 'anthropic' ? <svg viewBox="0 0 24 24" width="12" height="12"><path fill="currentColor" d={anthropicPath}/></svg> : provider === 'openai' ? <svg viewBox="1.68 1.75 16.65 16.5" width="12" height="12"><path fill="currentColor" d={openAIPath}/></svg> : <Bot size={11}/>}
  </span>;
}

export default function ModelPicker({ models, details, value, effort, onChange, disabled, loading, className = '' }: Props) {
  const [open, setOpen] = useState(false);
  const [submenu, setSubmenu] = useState<string | null>(null);
  const [submenuTop, setSubmenuTop] = useState(0);
  const [flip, setFlip] = useState(false);
  const [box, setBox] = useState<{ left: number; bottom: number; width: number } | null>(null);
  const triggerRef = useRef<HTMLButtonElement>(null);
  const menuRef = useRef<HTMLDivElement>(null);
  const closeTimer = useRef<number | null>(null);
  const focusSubmenu = useRef(false);
  const current = details?.[value];
  const currentEfforts = current?.reasoning_effort || [];
  const placeholder = loading ? '读取模型中…' : '暂不可用';

  const close = useCallback(() => {
    setOpen(false);
    setSubmenu(null);
  }, []);

  const cancelClose = () => {
    if (closeTimer.current !== null) {
      window.clearTimeout(closeTimer.current);
      closeTimer.current = null;
    }
  };

  const scheduleClose = () => {
    cancelClose();
    closeTimer.current = window.setTimeout(() => {
      closeTimer.current = null;
      setSubmenu(null);
    }, 160);
  };

  const openEfforts = (id: string, row: HTMLElement | null, focus = false) => {
    const menu = menuRef.current?.getBoundingClientRect();
    if (!row || !menu || !box) return;
    cancelClose();
    focusSubmenu.current = focus;
    const rect = row.getBoundingClientRect();
    setSubmenu(id);
    setSubmenuTop(Math.max(4, rect.top - menu.top));
    setFlip(box.left + box.width + 150 > window.innerWidth);
  };

  const openMenu = () => {
    const rect = triggerRef.current?.getBoundingClientRect();
    if (!rect) return;
    const width = Math.max(rect.width, 280);
    setBox({
      left: Math.min(Math.max(8, rect.left), Math.max(8, window.innerWidth - width - 8)),
      bottom: window.innerHeight - rect.top + 6,
      width,
    });
    setOpen(true);
    setSubmenu(null);
  };

  useEffect(() => {
    if (!open) return;
    const frame = requestAnimationFrame(() => {
      const selected = menuRef.current?.querySelector<HTMLElement>('.model-picker-row.is-selected .model-picker-model');
      (selected || menuRef.current?.querySelector<HTMLElement>('.model-picker-model'))?.focus();
    });
    return () => cancelAnimationFrame(frame);
  }, [open]);

  useEffect(() => {
    if (!open) return;
    const dismiss = (event: MouseEvent) => {
      const target = event.target as Node;
      if (triggerRef.current?.contains(target) || menuRef.current?.contains(target)) return;
      close();
    };
    const dismissOnViewportChange = () => close();
    const escape = (event: KeyboardEvent) => {
      if (event.key !== 'Escape') return;
      event.preventDefault(); event.stopPropagation(); close();
      triggerRef.current?.focus({ preventScroll: true });
    };
    const dismissOnScroll = (event: Event) => {
      if (menuRef.current?.contains(event.target as Node)) return;
      close();
    };
    document.addEventListener('mousedown', dismiss);
    document.addEventListener('keydown', escape, true);
    window.addEventListener('resize', dismissOnViewportChange);
    document.addEventListener('scroll', dismissOnScroll, true);
    return () => {
      document.removeEventListener('mousedown', dismiss);
      document.removeEventListener('keydown', escape, true);
      window.removeEventListener('resize', dismissOnViewportChange);
      document.removeEventListener('scroll', dismissOnScroll, true);
    };
  }, [open, close]);

  useEffect(() => {
    if (disabled) close();
  }, [disabled, close]);

  useEffect(() => () => cancelClose(), []);

  useEffect(() => {
    if (!submenu || !focusSubmenu.current) return;
    focusSubmenu.current = false;
    const frame = requestAnimationFrame(() => menuRef.current?.querySelector<HTMLElement>('.model-picker-efforts button')?.focus());
    return () => cancelAnimationFrame(frame);
  }, [submenu]);

  const chooseModel = (id: string, efforts: string[]) => {
    onChange(id, efforts.includes(effort) ? effort : '');
    close();
    triggerRef.current?.focus();
  };

  const chooseEffort = (id: string, next: string) => {
    onChange(id, next);
    close();
    triggerRef.current?.focus();
  };

  return (
    <div className={`model-picker ${className}`}>
      <button
        ref={triggerRef}
        type="button"
        className="model-picker-trigger"
        aria-label="回答模型"
        aria-haspopup="listbox"
        aria-expanded={open}
        disabled={disabled}
        onClick={() => open ? close() : openMenu()}
        onKeyDown={event => {
          if (event.key === 'ArrowDown' || event.key === 'Enter' || event.key === ' ') {
            event.preventDefault();
            if (!open) openMenu();
          }
        }}
      >
        <span className="model-picker-trigger-main">
          {value && <ProviderIcon id={value} detail={current}/>}
          <span className="model-picker-label">{value ? current?.label || value : placeholder}</span>
          {value && currentEfforts.length > 0 && <span className="model-picker-effort-pill">{effortText(effort)}</span>}
        </span>
        <ChevronDown size={15} aria-hidden="true"/>
      </button>
      {open && box && createPortal(
        <div
          ref={menuRef}
          className="model-picker-menu"
          style={{ left: box.left, bottom: box.bottom, width: box.width }}
          role="listbox"
          aria-label="回答模型"
          onMouseEnter={cancelClose}
          onMouseLeave={scheduleClose}
          onKeyDown={event => {
            if (event.key === 'Escape') {
              event.stopPropagation();
              close();
              triggerRef.current?.focus();
            }
          }}
        >
          <div className="model-picker-list" onScroll={() => setSubmenu(null)}>
            {models.map(id => {
              const detail = details?.[id];
              const efforts = detail?.reasoning_effort || [];
              const selected = id === value;
              const meta = modelMeta(detail);
              return (
                <div key={id} className={`model-picker-row ${selected ? 'is-selected' : ''}`} onMouseEnter={event => { if (efforts.length) openEfforts(id, event.currentTarget); else setSubmenu(null); }}>
                  <button type="button" className="model-picker-model" role="option" aria-selected={selected} onClick={() => chooseModel(id, efforts)}>
                    <span className="model-picker-model-main">
                      <ProviderIcon id={id} detail={detail}/>
                      <span className="model-picker-model-name">{detail?.label || id}</span>
                      {selected && efforts.length > 0 && <span className="model-picker-effort-pill">{effortText(effort)}</span>}
                      {selected && <Check size={14} aria-hidden="true"/>}
                    </span>
                    {meta && <small className="model-picker-meta">{meta}</small>}
                  </button>
                  {efforts.length > 0 && (
                    <button
                      type="button"
                      className={`model-picker-effort-toggle ${submenu === id ? 'is-open' : ''}`}
                      aria-label={`选择 ${detail?.label || id} 的推理强度`}
                      aria-expanded={submenu === id}
                      onClick={event => {
                        event.stopPropagation();
                        openEfforts(id, event.currentTarget.parentElement as HTMLElement | null, true);
                      }}
                    >
                      <ChevronRight size={14} aria-hidden="true"/>
                    </button>
                  )}
                </div>
              );
            })}
            {!models.length && <div className="model-picker-empty">{loading ? '读取模型中…' : '暂无可选模型'}</div>}
          </div>
          {submenu && (() => {
            const detail = details?.[submenu];
            const efforts = detail?.reasoning_effort || [];
            const selected = submenu === value;
            return (
              <div className={`model-picker-efforts ${flip ? 'is-flipped' : ''}`} style={{ top: submenuTop }} role="menu" aria-label="推理强度" onMouseEnter={cancelClose} onMouseLeave={scheduleClose}>
                <span className="model-picker-efforts-title">推理强度</span>
                <button type="button" role="menuitemradio" aria-checked={selected && !effort} onClick={() => chooseEffort(submenu, '')}>
                  <span>默认</span>{selected && !effort && <Check size={14} aria-hidden="true"/>}
                </button>
                {efforts.map(item => (
                  <button key={item} type="button" role="menuitemradio" aria-checked={selected && effort === item} onClick={() => chooseEffort(submenu, item)}>
                    <span>{effortText(item)}</span>{selected && effort === item && <Check size={14} aria-hidden="true"/>}
                  </button>
                ))}
              </div>
            );
          })()}
        </div>,
        document.body,
      )}
    </div>
  );
}
