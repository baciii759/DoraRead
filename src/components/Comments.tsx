import { useEffect, useMemo, useRef, useState, type PointerEvent as ReactPointerEvent, type ReactNode } from 'react';
import { ArrowDown, ArrowUp, Check, CheckCheck, ChevronDown, MessageCircle, MessageSquarePlus, MoreHorizontal, Pencil, Quote, RotateCcw, Send, Sparkles, Trash2, X } from 'lucide-react';
import type { Anchor, Message, Thread } from '../types';
import { IconButton } from './UI';
import FloatingMenu from './FloatingMenu';
import { doraread, isCloud, modifierKey } from '../platform';
import { renderMarkdown } from '../lib/markdown';
import { usePanelFocus } from '../lib/mobile';

interface Props {
  threads: Thread[]; active: string | null; draft: Anchor | null; author: string; missing: string[];
  onClose: () => void; onCancel: () => void; onCreate: (text: string) => void;
  onSelect: (thread: Thread) => void; onReply: (id: string, text: string) => void;
  onResolve: (id: string) => void; onDelete: (id: string, messageId?: string) => void;
  onEdit: (id: string, messageId: string, text: string) => void;
  onRequestSelection: () => void;
  onQuote?: (thread: Thread, message?: Message) => void;
  mobile?: boolean; hidden?: boolean; onLocate?: (thread: Thread) => void;
  mode?: 'comments' | 'ai'; onMode?: (mode: 'comments' | 'ai') => void; ai?: ReactNode;
}
function date(value: number) { return new Intl.DateTimeFormat('zh-CN', { month: '2-digit', day: '2-digit', hour: '2-digit', minute: '2-digit', hour12: false }).format(value); }
function Avatar({ author }: { author: string }) { return <span className="avatar" aria-hidden="true">{[...author.trim()][0] || '我'}</span>; }
export function CommentMarkdown({ text }: { text: string }) {
  const html = useMemo(() => renderMarkdown(text, '').html, [text]);
  return <article className="markdown-body comment-markdown" onClick={event => {
    const target = event.target as HTMLElement;
    const copy = target.closest('[data-copy-code]');
    if (copy) {
      const code = copy.closest('.code-block')?.querySelector('code')?.textContent;
      if (code) {
        event.preventDefault();
        const label = copy.textContent;
        void doraread.copy(code).then(() => { copy.textContent = '已复制'; setTimeout(() => { copy.textContent = label; }, 1500); }).catch(() => {});
      }
      return;
    }
    const link = target.closest('a');
    if (link) {
      event.preventDefault();
      if (!link.getAttribute('href')?.startsWith('#')) void doraread.external(link.href).catch(() => {});
    }
  }} dangerouslySetInnerHTML={{ __html: html }}/>;
}
const panelWidthKey = (mode: 'comments' | 'ai', compact: boolean) => `${mode === 'ai' ? 'doraread-ai-panel-width' : 'doraread-comments-panel-width'}${compact ? '-compact' : ''}`;
function readPanelWidth(mode: 'comments' | 'ai', compact = false) {
  const fallback = compact ? window.innerWidth : mode === 'ai' ? 390 : 320;
  try {
    const value = Number(localStorage.getItem(panelWidthKey(mode, compact)));
    return Number.isFinite(value) && value > 0 ? value : fallback;
  } catch { return fallback; }
}
function panelBounds(compact = false) {
  if (compact) return { min: Math.min(300, window.innerWidth), max: window.innerWidth };
  return { min: 300, max: Math.max(360, Math.min(900, window.innerWidth - 420)) };
}

function MessageItem({ message, editable, onEdit, onDelete, onQuote }: { message: Message; editable: boolean; onEdit: (text: string) => void; onDelete?: () => void; onQuote?: () => void }) {
  const [editing, setEditing] = useState(false);
  const [text, setText] = useState(message.text);
  const [menu, setMenu] = useState(false);
  const menuAnchorRef = useRef<HTMLButtonElement>(null);
  return <div className="thread-message"><Avatar author={message.author}/><div className="message-body"><div className="message-meta"><strong>{message.author}</strong><time title={new Date(message.createdAt).toLocaleString()}>{date(message.createdAt)}</time>{editable && <div className="message-menu"><button ref={menuAnchorRef} aria-label="评论操作" aria-haspopup="menu" aria-expanded={menu} onClick={() => setMenu(!menu)}><MoreHorizontal size={14}/></button><FloatingMenu open={menu} anchorRef={menuAnchorRef} onClose={() => setMenu(false)} label="评论操作" className="mini-menu">{onQuote && <button onClick={onQuote}><Sparkles size={13}/>引用到 AI</button>}<button onClick={() => { setText(message.text); setEditing(true); }}><Pencil size={13}/>编辑</button>{onDelete && <button className="danger" onClick={onDelete}><Trash2 size={13}/>删除回复</button>}</FloatingMenu></div>}</div>{editing ? <form onSubmit={e => { e.preventDefault(); if (text.trim()) { onEdit(text.trim()); setEditing(false); } }}><textarea aria-label="编辑评论（支持 Markdown）" className="comment-textarea" autoFocus value={text} maxLength={20000} onChange={e => setText(e.target.value)}/><div className="inline-actions"><span className="md-hint">支持 Markdown</span><button type="button" onClick={() => setEditing(false)}>取消</button><button type="submit" className="text-accent" disabled={!text.trim()}>保存</button></div></form> : <div className="message-text"><CommentMarkdown text={message.text}/>{message.editedAt && <small className="edited-label">已编辑</small>}</div>}</div></div>;
}

export default function Comments(props: Props) {
  const [filter, setFilter] = useState<'open' | 'resolved' | 'all'>('open');
  const [newText, setNewText] = useState('');
  const [preview, setPreview] = useState(false);
  const [reply, setReply] = useState('');
  const [confirmDelete, setConfirmDelete] = useState<string | null>(null);
  const panelRef = useRef<HTMLDivElement>(null);
  const asideRef = useRef<HTMLElement>(null);
  usePanelFocus(asideRef, !!props.mobile && !props.hidden, props.onClose);
  const mode = props.mode || 'comments';
  const [width, setWidth] = useState(() => readPanelWidth(mode, !!props.mobile));
  const widthRef = useRef(width); widthRef.current = width;
  const drag = useRef<{ startX: number; startWidth: number; key: string } | null>(null);
  useEffect(() => {
    if (drag.current) return;
    const { min, max } = panelBounds(!!props.mobile);
    setWidth(Math.min(Math.max(readPanelWidth(mode, !!props.mobile), min), max));
  }, [mode, props.mobile]);
  useEffect(() => {
    const resize = () => {
      const { min, max } = panelBounds(!!props.mobile);
      setWidth(current => Math.min(Math.max(current, min), max));
    };
    window.addEventListener('resize', resize);
    return () => window.removeEventListener('resize', resize);
  }, [props.mobile]);
  useEffect(() => {
    const move = (event: PointerEvent) => {
      if (!drag.current) return;
      const { min, max } = panelBounds(!!props.mobile);
      const next = Math.min(Math.max(drag.current.startWidth + drag.current.startX - event.clientX, min), max);
      widthRef.current = next; setWidth(next);
    };
    const end = () => {
      if (!drag.current) return;
      try { localStorage.setItem(drag.current.key, String(Math.round(widthRef.current))); } catch { /* Keep the current width for this window. */ }
      drag.current = null;
      document.body.classList.remove('panel-resizing');
    };
    window.addEventListener('pointermove', move);
    window.addEventListener('pointerup', end);
    window.addEventListener('pointercancel', end);
    return () => {
      window.removeEventListener('pointermove', move);
      window.removeEventListener('pointerup', end);
      window.removeEventListener('pointercancel', end);
      document.body.classList.remove('panel-resizing');
    };
  }, []);
  function startResize(event: ReactPointerEvent<HTMLDivElement>) {
    if (!asideRef.current) return;
    event.preventDefault();
    drag.current = { startX: event.clientX, startWidth: asideRef.current.getBoundingClientRect().width, key: panelWidthKey(mode, !!props.mobile) };
    event.currentTarget.setPointerCapture?.(event.pointerId);
    document.body.classList.add('panel-resizing');
  }
  function resizeBy(delta: number) {
    const { min, max } = panelBounds(!!props.mobile);
    const next = Math.min(Math.max(widthRef.current + delta, min), max);
    widthRef.current = next; setWidth(next);
    try { localStorage.setItem(panelWidthKey(mode, !!props.mobile), String(Math.round(next))); } catch { /* Keep the current width for this window. */ }
  }
  const draftRef = useRef<HTMLTextAreaElement>(null);
  const openCount = props.threads.filter(t => !t.resolved).length;
  const threads = props.threads.filter(t => filter === 'all' || (filter === 'resolved' ? t.resolved : !t.resolved));
  useEffect(() => { setNewText(''); setPreview(false); if (props.draft) { setFilter('open'); requestAnimationFrame(() => draftRef.current?.focus()); } }, [props.draft]);
  useEffect(() => { setReply(''); setConfirmDelete(null); const active = props.threads.find(t => t.id === props.active); if (active) { setFilter(active.resolved ? 'resolved' : 'open'); setTimeout(() => panelRef.current?.querySelector(`[data-thread-id="${props.active}"]`)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' }), 30); } }, [props.active]);
  function navigate(direction: number) { const index = threads.findIndex(t => t.id === props.active); const next = threads[(index + direction + threads.length) % threads.length]; if (next) props.onSelect(next); }
  return <aside ref={asideRef} id="comments-panel" className={`comments-panel ${props.mode === 'ai' ? 'right-panel-ai' : ''}`} style={{ width: `${width}px` }} hidden={props.hidden} tabIndex={props.mobile ? -1 : undefined} role={props.mobile ? 'dialog' : undefined} aria-modal={props.mobile && !props.hidden ? true : undefined} aria-label={props.mode === 'ai' ? 'AI 对话面板' : '评论面板'}>
    <div className="panel-resizer" role="separator" aria-orientation="vertical" aria-label="调整面板宽度" aria-valuemin={panelBounds(!!props.mobile).min} aria-valuemax={panelBounds(!!props.mobile).max} aria-valuenow={Math.round(width)} tabIndex={0} title="拖动调整宽度" onPointerDown={startResize} onKeyDown={event => { if (event.key === 'ArrowLeft') { event.preventDefault(); resizeBy(20); } else if (event.key === 'ArrowRight') { event.preventDefault(); resizeBy(-20); } }}/>
    <div className="comments-heading">{props.onMode ? <div className="right-panel-tabs" role="tablist" aria-label="阅读辅助"><button role="tab" aria-selected={props.mode !== 'ai'} onClick={() => props.onMode?.('comments')}><MessageCircle size={16}/>旁注<span>{props.threads.length}</span></button><button role="tab" aria-selected={props.mode === 'ai'} onClick={() => props.onMode?.('ai')}><Sparkles size={15}/>AI 对话</button></div> : <h2><MessageCircle size={17}/>旁注<span>{props.threads.length}</span></h2>}<IconButton label={props.mode === 'ai' ? '关闭 AI 对话面板' : '关闭评论面板'} onClick={props.onClose}><X size={16}/></IconButton></div>
    <div className="comment-content" hidden={props.mode === 'ai'}>
    <p className="comments-subtitle">在文字旁，留下你的思考。</p>
    <div className="comment-filter"><div className="comment-filter-tabs"><button className={filter === 'open' ? 'active' : ''} onClick={() => setFilter('open')}>进行中<span>{openCount}</span></button><button className={filter === 'resolved' ? 'active' : ''} onClick={() => setFilter('resolved')}>已解决<span>{props.threads.length - openCount}</span></button><button className={filter === 'all' ? 'active' : ''} onClick={() => setFilter('all')}>全部</button></div><div className="comment-navigation"><IconButton label="上一条评论" disabled={!threads.length} onClick={() => navigate(-1)}><ArrowUp size={13}/></IconButton><IconButton label="下一条评论" disabled={!threads.length} onClick={() => navigate(1)}><ArrowDown size={13}/></IconButton></div></div>
    <div className="comments-scroll" ref={panelRef}>
      {props.draft && <form className="comment-card draft-card" onSubmit={e => { e.preventDefault(); if (newText.trim()) props.onCreate(newText.trim()); }}><div className="draft-label"><span><MessageSquarePlus size={14}/>新的旁注</span><IconButton label="取消评论" onClick={props.onCancel} type="button"><X size={14}/></IconButton></div><blockquote><Quote size={12}/><span>{props.draft.quote}</span></blockquote><div className="draft-author"><Avatar author={props.author}/><span>{props.author}</span></div>{preview ? (newText.trim() ? <div className="comment-preview new-comment-input"><CommentMarkdown text={newText}/></div> : <div className="comment-preview new-comment-input empty">还没有内容可预览。</div>) : <textarea ref={draftRef} className="comment-textarea new-comment-input" aria-label="评论内容（支持 Markdown）" placeholder="补充想法，或提出一个问题…支持 Markdown" maxLength={20000} value={newText} onChange={e => setNewText(e.target.value)} onKeyDown={e => { if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && newText.trim()) props.onCreate(newText.trim()); }}/>}<div className="draft-actions"><span>支持 Markdown · {modifierKey} Enter 发送</span><div className="draft-actions-right"><button type="button" className="preview-toggle" aria-pressed={preview} onClick={() => setPreview(!preview)}>{preview ? '继续编辑' : '预览'}</button><button type="submit" className="primary-button compact" disabled={!newText.trim()}><Send size={13}/>发布</button></div></div></form>}
      {threads.map(thread => <section key={thread.id} data-thread-id={thread.id} className={`comment-card ${thread.id === props.active ? 'active' : ''} ${thread.resolved ? 'resolved' : ''}`}>
        <button className="comment-quote" onClick={() => (props.onLocate || props.onSelect)(thread)} title="定位到原文"><Quote size={12}/><span>{thread.anchor.quote}</span>{props.mobile && <small>原文</small>}<ChevronDown size={12}/></button>
        {props.missing.includes(thread.id) && <p className="anchor-missing">原文已变动，暂时无法定位引文</p>}
        {thread.messages.map((message, i) => <MessageItem key={message.id} message={message} editable={true} onQuote={props.onQuote ? () => props.onQuote?.(thread,message) : undefined} onEdit={text => props.onEdit(thread.id, message.id, text)} onDelete={i > 0 ? () => props.onDelete(thread.id, message.id) : undefined}/>)}
        <div className="thread-actions"><button className={thread.resolved ? 'resolved-action' : ''} onClick={() => props.onResolve(thread.id)}>{thread.resolved ? <RotateCcw size={13}/> : <Check size={13}/>} {thread.resolved ? '重新打开' : '标记解决'}</button><button className="thread-reply-trigger" onClick={() => props.onSelect(thread)}><MessageCircle size={12}/>回复</button>{props.onQuote && <button aria-label="引用旁注到 AI" onClick={() => props.onQuote?.(thread)}><Sparkles size={12}/>引用 AI</button>}<IconButton label="删除整条评论" onClick={() => setConfirmDelete(confirmDelete === thread.id ? null : thread.id)}><Trash2 size={12}/></IconButton></div>
        {confirmDelete === thread.id && <div className="delete-confirm"><span>删除这条评论及全部回复？</span><div><button onClick={() => setConfirmDelete(null)}>取消</button><button className="danger" onClick={() => { props.onDelete(thread.id); setConfirmDelete(null); }}>删除</button></div></div>}
        {props.active === thread.id && !thread.resolved && <form className="reply-form" onSubmit={e => { e.preventDefault(); if (reply.trim()) { props.onReply(thread.id, reply.trim()); setReply(''); } }}><textarea aria-label="回复评论（支持 Markdown）" placeholder="接着说说你的想法…支持 Markdown" value={reply} rows={2} maxLength={20000} onChange={e => setReply(e.target.value)} onKeyDown={e => { if ((e.metaKey || e.ctrlKey) && e.key === 'Enter' && reply.trim()) { props.onReply(thread.id, reply.trim()); setReply(''); } }}/><div><span>支持 Markdown · {modifierKey} Enter</span><button type="submit" aria-label="发送回复" disabled={!reply.trim()}><Send size={14}/></button></div></form>}
        {thread.resolved && <div className="resolved-stamp"><CheckCheck size={13}/>这段讨论已解决</div>}
      </section>)}
      {!threads.length && !props.draft && <div className="comments-empty"><div className="empty-comment-art"><span className="art-line one"/><span className="art-line two"/><MessageSquarePlus size={25}/><span className="art-dot"/></div><h3>{filter === 'resolved' ? '还没有已解决的讨论' : '每个想法，都有落脚处'}</h3><p>{filter === 'resolved' ? '讨论结束后，点击「标记解决」。' : <>选中正文中的一段文字，<br/>为它写下第一条旁注。</>}</p>{filter !== 'resolved' && <button className="subtle-button" onClick={props.onRequestSelection}><PlusIcon/>添加旁注</button>}<span className="shortcut-hint">{modifierKey} ⇧ M</span></div>}
    </div>
    <div className="comments-footer"><span className="status-dot"/>{isCloud ? '批注自动同步到云端' : '批注自动保存到本地'}</div>
    </div>
    {props.ai && <div className="ai-chat-content" hidden={props.mode !== 'ai'}>{props.ai}</div>}
  </aside>;
}
function PlusIcon() { return <span className="plain-plus">+</span>; }
