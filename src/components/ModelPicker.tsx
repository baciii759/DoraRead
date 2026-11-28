import { useCallback, useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Asterisk, Bot, Check, ChevronDown, ChevronRight, Waves } from 'lucide-react';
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

const modelProvider = (id: string, detail?: ModelDetail) => {
  const text = `${id} ${detail?.label || ''}`.toLowerCase();
  if (text.includes('deepseek')) return 'deepseek';
  if (text.includes('gpt') || /(^|[^a-z])o[1-9]/.test(text)) return 'openai';
  return 'other';
};

function ProviderIcon({ id, detail }: { id: string; detail?: ModelDetail }) {
  const provider = modelProvider(id, detail);
  const label = provider === 'deepseek' ? 'DeepSeek' : provider === 'openai' ? 'OpenAI' : '模型';
  return <span className={`model-provider-icon is-${provider}`} title={label} aria-hidden="true">{provider === 'deepseek' ? <Waves size={11}/> : provider === 'openai' ? <Asterisk size={11}/> : <Bot size={11}/>}</span>;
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
    const dismissOnScroll = (event: Event) => {
      if (menuRef.current?.contains(event.target as Node)) return;
      close();
    };
    document.addEventListener('mousedown', dismiss);
    window.addEventListener('resize', dismissOnViewportChange);
    document.addEventListener('scroll', dismissOnScroll, true);
    return () => {
      document.removeEventListener('mousedown', dismiss);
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
