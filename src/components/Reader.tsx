import { doraread, isCloud, modifierKey } from '../platform';
import { forwardRef, useCallback, useEffect, useImperativeHandle, useLayoutEffect, useMemo, useRef, useState } from 'react';
import { BookmarkPlus, Copy, Highlighter, MessageSquare, MessageSquarePlus, Sparkles } from 'lucide-react';
import DOMPurify from 'dompurify';
import { captureSelection, findMatches, locateAnchor, makeAnchor, plainText, rangeForOffsets } from '../lib/anchors';
import { renderMarkdown, wordCount } from '../lib/markdown';
import type { Anchor, Heading, Preferences, ReaderDocument, ReaderHandle, SelectionInfo, Thread, PDFViewState } from '../types';
import type { DocumentEditPreview } from '../cloud/ai';

export interface ReaderProps {
  document: ReaderDocument; prefs: Preferences; activeThread: string | null; draft: Anchor | null;
  preview?: DocumentEditPreview;
  query: string; caseSensitive: boolean; matchIndex: number; dark: boolean;
  onHeadings: (headings: Heading[]) => void; onActiveHeading: (id: string) => void;
  onSelection: (value: SelectionInfo | null) => void; selection: SelectionInfo | null;
  onComment: (anchor: Anchor) => void; onBookmark: (anchor: Anchor) => void;
  onHighlight: (anchor: Anchor) => void; onDeleteHighlight: (id: string) => void;
  onThread: (thread: Thread) => void; onMissing: (ids: string[]) => void;
  onSearchCount: (count: number) => void; onScroll: (ratio: number) => void;
  onParsed?: () => void;
  onPDFState?: (state: PDFViewState, ratio: number) => void;
  onLink: (href: string) => void; onToast: (message: string) => void;
  compact?: boolean;
  onAsk?: (anchor: Anchor) => void;
}

const Reader = forwardRef<ReaderHandle, ReaderProps>(function Reader(props, ref) {
  const rootRef = useRef<HTMLElement>(null);
  const scrollRef = useRef<HTMLDivElement>(null);
  const paperRef = useRef<HTMLDivElement>(null);
  const matchesRef = useRef<{ start: number; end: number }[]>([]);
  const [revision, setRevision] = useState(0);
  const [markers, setMarkers] = useState<{ id: string; top: number; resolved: boolean }[]>([]);
  const [highlightMenu, setHighlightMenu] = useState<{ id: string; x: number; y: number } | null>(null);
  const scrollTimer = useRef<ReturnType<typeof setTimeout> | null>(null);
  const restoringRef = useRef(false);
  const propsRef = useRef(props); propsRef.current = props;
  const rendered = useMemo(() => renderMarkdown(props.preview?.content ?? props.document.content, props.document.assetBase), [props.document.content, props.preview?.content, props.document.assetBase]);
  const words = useMemo(() => wordCount(props.preview?.content ?? props.document.content), [props.document.content, props.preview?.content]);

  const scrollRange = useCallback((range: Range, smooth = true) => {
    restoringRef.current = false;
    const container = scrollRef.current;
    if (!container) return;
    const top = range.getBoundingClientRect().top - container.getBoundingClientRect().top + container.scrollTop - 130;
    container.scrollTo({ top: Math.max(0, top), behavior: smooth ? 'smooth' : 'instant' });
  }, []);
  const capture = useCallback(() => {
    if (!rootRef.current) return null;
    const result = captureSelection(rootRef.current);
    if (!result) return null;
    return { anchor: result.anchor, x: result.rect.left + result.rect.width / 2, y: result.rect.top };
  }, []);
  useImperativeHandle(ref, () => ({
    capture,
    jump(anchor) {
      if (!rootRef.current) return false;
      const found = locateAnchor(plainText(rootRef.current), anchor);
      const range = found && rangeForOffsets(rootRef.current, found.start, found.end);
      if (!range) return false;
      scrollRange(range); return true;
    },
    currentAnchor() {
      const root = rootRef.current, container = scrollRef.current;
      if (!root || !container) return null;
      const top = container.getBoundingClientRect().top + 80;
      const blocks = [...root.querySelectorAll('h1,h2,h3,h4,p,li,blockquote,pre')];
      const block = blocks.find(x => x.getBoundingClientRect().bottom > top) ?? root.firstElementChild;
      if (!block) return null;
      const quote = plainText(block).trim().slice(0, 180);
      const text = plainText(root);
      const before = document.createRange(); before.selectNodeContents(root); before.setEndBefore(block);
      const from = plainText(before.cloneContents()).length;
      const index = text.indexOf(quote, from);
      return quote && index !== -1 ? makeAnchor(text, index, index + quote.length) : null;
    },
    scrollToHeading(id) {
      restoringRef.current = false;
      const heading = rootRef.current?.querySelector(`#${CSS.escape(id)}`);
      if (heading && scrollRef.current) scrollRef.current.scrollTo({ top: heading.getBoundingClientRect().top - scrollRef.current.getBoundingClientRect().top + scrollRef.current.scrollTop - 50, behavior: 'smooth' });
    },
    async exportHTML() {
      const root = rootRef.current;
      if (!root) return '';
      const copy = root.cloneNode(true) as HTMLElement;
      copy.querySelectorAll('.code-toolbar, .line-numbers').forEach(e => e.remove());
      copy.querySelectorAll('[data-no-anchor]').forEach(e => e.removeAttribute('data-no-anchor'));
      // Embed local images so exported files work after moving to another folder.
      for (const img of copy.querySelectorAll<HTMLImageElement>('img')) {
        img.removeAttribute('loading');
        if (img.src.startsWith('doraread-asset:') || isCloud && new URL(img.src).pathname.startsWith('/api/assets/')) {
          try {
            const response = await fetch(img.src);
            if (!response.ok) throw new Error('image');
            const blob = await response.blob();
            img.src = await new Promise<string>((resolve, reject) => { const reader = new FileReader(); reader.onload = () => resolve(reader.result as string); reader.onerror = reject; reader.readAsDataURL(blob); });
          } catch { throw new Error('本地图片无法读取，请检查图片路径后重新导出'); }
        }
      }
      // KaTeX uses a portable MathML representation in exported documents.
      copy.querySelectorAll('.katex').forEach(math => {
        const mml = math.querySelector('math');
        if (mml) { mml.removeAttribute('xmlns'); math.replaceWith(mml.cloneNode(true)); }
      });
      return copy.innerHTML;
    },
  }), [capture, scrollRange]);

  useEffect(() => { propsRef.current.onHeadings(rendered.headings); }, [rendered]);
  useLayoutEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    let cancelled = false;
    root.querySelectorAll('.code-block pre').forEach(pre => {
      const count = (pre.querySelector('code')?.textContent || '').replace(/\n$/, '').split('\n').length;
      const numbers = document.createElement('span');
      numbers.className = 'line-numbers'; numbers.setAttribute('data-no-anchor', 'true'); numbers.setAttribute('aria-hidden', 'true');
      numbers.textContent = Array.from({ length: count }, (_, i) => i + 1).join('\n');
      pre.prepend(numbers);
    });
    const diagrams = [...root.querySelectorAll<HTMLElement>('.mermaid-source')];
    if (diagrams.length) (async () => {
      try {
        const { default: mermaid } = await import('mermaid');
        mermaid.initialize({ startOnLoad: false, securityLevel: 'strict', theme: propsRef.current.dark ? 'dark' : 'neutral', suppressErrorRendering: true, fontFamily: 'system-ui', flowchart: { htmlLabels: false } });
        for (const diagram of diagrams) {
          if (cancelled) return;
          const source = diagram.textContent || '';
          try {
            const { svg } = await mermaid.render('diagram-' + crypto.randomUUID(), source);
            if (cancelled) return;
            diagram.innerHTML = DOMPurify.sanitize(svg, { USE_PROFILES: { svg: true, svgFilters: true } });
            diagram.setAttribute('data-no-anchor', 'true');
          } catch { if (!cancelled) { diagram.textContent = '流程图语法有误\n' + source; diagram.classList.add('diagram-error'); } }
        }
        if (!cancelled) setRevision(r => r + 1);
      } catch { /* The source remains readable if the optional diagram module fails. */ }
    })();
    const initialRatio = propsRef.current.document.state.scroll;
    restoringRef.current = true;
    let restoring = true;
    let lastRestoredTop: number | null = null;
    const restore = () => {
      const scroller = scrollRef.current;
      if (!restoring || !restoringRef.current || !scroller) return;
      // A user, keyboard action or link may move the page while fonts/diagrams load.
      if (lastRestoredTop !== null && Math.abs(scroller.scrollTop - lastRestoredTop) > 2) { restoring = false; return; }
      scroller.scrollTop = initialRatio * Math.max(0, scroller.scrollHeight - scroller.clientHeight);
      lastRestoredTop = scroller.scrollTop;
    };
    restore();
    document.fonts.ready.then(() => { if (!cancelled) restore(); });
    const restoreTimer = setTimeout(() => { restore(); restoring = false; }, 450);
    const onInteract = () => { restoring = false; };
    const scroller = scrollRef.current;
    scroller?.addEventListener('wheel', onInteract, { passive: true });
    scroller?.addEventListener('pointerdown', onInteract);
    const resize = new ResizeObserver(() => { setRevision(r => r + 1); restore(); });
    resize.observe(root);
    propsRef.current.onSelection(null);
    return () => { cancelled = true; clearTimeout(restoreTimer); resize.disconnect(); scroller?.removeEventListener('wheel', onInteract); scroller?.removeEventListener('pointerdown', onInteract); };
  }, [rendered]);

  const previewContent = props.preview?.content;
  const previewVersion = props.preview?.version;
  const markedPreview = useRef('');
  useLayoutEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const key = previewContent ? [previewVersion, propsRef.current.preview?.summary, previewContent.length, previewContent.slice(-60)].join('|') : '';
    if (markedPreview.current === key) return;
    markedPreview.current = key;
    root.querySelectorAll<HTMLElement>('.ai-edit-changed').forEach(element => element.classList.remove('ai-edit-changed'));
    if (!previewContent) return;
    // Compare rendered blocks against the saved version so only new or rewritten
    // blocks are highlighted, without depending on Markdown offsets.
    const baseline = globalThis.document.createElement('div');
    baseline.innerHTML = renderMarkdown(propsRef.current.document.content, propsRef.current.document.assetBase).html;
    const selector = 'h1,h2,h3,h4,h5,h6,p,li,pre,blockquote,td,th';
    const known = new Set([...baseline.querySelectorAll(selector)].map(element => (element.textContent || '').replace(/\s+/g, ' ').trim()).filter(Boolean));
    let first: HTMLElement | null = null;
    root.querySelectorAll<HTMLElement>(selector).forEach(element => {
      const text = (element.textContent || '').replace(/\s+/g, ' ').trim();
      if (!text || known.has(text) || element.closest('.ai-edit-changed')) return;
      element.classList.add('ai-edit-changed');
      first ||= element;
    });
    if (first) requestAnimationFrame(() => first?.scrollIntoView({ block: 'center', behavior: 'smooth' }));
  }, [rendered, previewContent, previewVersion]);

  useLayoutEffect(() => {
    const root = rootRef.current, paper = paperRef.current;
    if (!root || !paper) return;
    if (propsRef.current.preview) {
      if ('highlights' in CSS) ['doraread-comments', 'doraread-active', 'doraread-resolved', 'doraread-bookmarks', 'doraread-highlights'].forEach(name => CSS.highlights.delete(name));
      propsRef.current.onMissing([]);
      propsRef.current.onSelection(null);
      setMarkers(previous => previous.length ? [] : previous);
      return;
    }
    const text = plainText(root), normal: Range[] = [], active: Range[] = [], resolved: Range[] = [], bookmarks: Range[] = [], highlights: Range[] = [];
    const nextMarkers: { id: string; top: number; resolved: boolean }[] = [], missing: string[] = [];
    for (const thread of props.document.state.comments) {
      const location = locateAnchor(text, thread.anchor);
      const range = location && rangeForOffsets(root, location.start, location.end);
      if (!range) { missing.push(thread.id); continue; }
      if (thread.id === props.activeThread) active.push(range); else if (thread.resolved) resolved.push(range); else normal.push(range);
      nextMarkers.push({ id: thread.id, top: range.getBoundingClientRect().top - paper.getBoundingClientRect().top, resolved: thread.resolved });
    }
    for (const bookmark of props.document.state.bookmarks) {
      const location = locateAnchor(text, bookmark.anchor), range = location && rangeForOffsets(root, location.start, location.end);
      if (range) bookmarks.push(range);
    }
    for (const highlight of props.document.state.highlights || []) {
      const location = locateAnchor(text, highlight.anchor), range = location && rangeForOffsets(root, location.start, location.end);
      if (range) highlights.push(range);
    }
    const pending = props.draft && locateAnchor(text, props.draft), pendingRange = pending && rangeForOffsets(root, pending.start, pending.end);
    if ('highlights' in CSS) {
      CSS.highlights.set('doraread-comments', new Highlight(...normal));
      CSS.highlights.set('doraread-active', new Highlight(...active, ...(pendingRange ? [pendingRange] : [])));
      CSS.highlights.set('doraread-resolved', new Highlight(...resolved));
      CSS.highlights.set('doraread-bookmarks', new Highlight(...bookmarks));
      CSS.highlights.set('doraread-highlights', new Highlight(...highlights));
    }
    setMarkers(previous => JSON.stringify(previous) === JSON.stringify(nextMarkers) ? previous : nextMarkers);
    propsRef.current.onMissing(missing);
  }, [props.document.state.comments, props.document.state.bookmarks, props.document.state.highlights, props.activeThread, props.draft, revision, rendered, props.preview?.version, props.prefs.fontSize, props.prefs.contentWidth, props.prefs.lineHeight, props.prefs.fontFamily]);

  useEffect(() => {
    const root = rootRef.current;
    if (!root) return;
    const matches = findMatches(plainText(root), props.query, props.caseSensitive);
    matchesRef.current = matches;
    propsRef.current.onSearchCount(matches.length);
    const ranges = matches.map(x => rangeForOffsets(root, x.start, x.end)).filter((x): x is Range => !!x);
    if ('highlights' in CSS) CSS.highlights.set('doraread-search', new Highlight(...ranges));
  }, [props.query, props.caseSensitive, rendered, revision]);
  useEffect(() => {
    const root = rootRef.current, match = matchesRef.current[props.matchIndex];
    const range = root && match && rangeForOffsets(root, match.start, match.end);
    if ('highlights' in CSS) CSS.highlights.set('doraread-search-active', new Highlight(...(range ? [range] : [])));
    if (range) scrollRange(range, false);
  }, [props.matchIndex, props.query, props.caseSensitive, revision, scrollRange]);
  useEffect(() => {
    function selectionChange() {
      if (propsRef.current.preview) { propsRef.current.onSelection(null); return; }
      const next = capture();
      if (next) setHighlightMenu(null);
      propsRef.current.onSelection(next);
    }
    document.addEventListener('selectionchange', selectionChange);
    return () => document.removeEventListener('selectionchange', selectionChange);
  }, [capture]);
  useEffect(() => () => { if (scrollTimer.current) clearTimeout(scrollTimer.current); }, []);

  function onClick(event: React.MouseEvent) {
    if (propsRef.current.preview) return;
    const target = event.target as HTMLElement;
    const copy = target.closest('[data-copy-code]');
    if (copy) { const code = copy.closest('.code-block')?.querySelector('code')?.textContent; if (code) void doraread.copy(code).then(() => props.onToast('代码已复制')); return; }
    const link = target.closest('a');
    if (link) {
      event.preventDefault();
      const href = link.getAttribute('href') || '';
      if (href.startsWith('#')) {
        const el = rootRef.current?.querySelector(`#${CSS.escape(decodeURIComponent(href.slice(1)))}`);
        el?.scrollIntoView({ behavior: 'smooth', block: 'center' });
      } else props.onLink(href);
      return;
    }
    if (window.getSelection()?.toString()) return;
    const root = rootRef.current;
    if (!root) return;
    let caret = document.caretRangeFromPoint?.(event.clientX, event.clientY);
    if (!caret && 'caretPositionFromPoint' in document) {
      const position = document.caretPositionFromPoint(event.clientX, event.clientY);
      if (position) { caret = document.createRange(); caret.setStart(position.offsetNode, position.offset); caret.collapse(true); }
    }
    if (!caret || !root.contains(caret.startContainer)) return;
    const before = document.createRange(); before.selectNodeContents(root); before.setEnd(caret.startContainer, caret.startOffset);
    const offset = plainText(before.cloneContents()).length;
    const text = plainText(root);
    const thread = props.document.state.comments.find(t => { const loc = locateAnchor(text, t.anchor); return loc && offset >= loc.start && offset <= loc.end; });
    if (thread) { setHighlightMenu(null); props.onThread(thread); return; }
    const highlight = (props.document.state.highlights || []).find(h => { const loc = locateAnchor(text, h.anchor); return loc && offset >= loc.start && offset <= loc.end; });
    setHighlightMenu(highlight ? { id: highlight.id, x: event.clientX, y: event.clientY } : null);
  }
  return <div className="reader-scroller" ref={scrollRef} onScroll={() => {
    setHighlightMenu(null);
    propsRef.current.onSelection(propsRef.current.compact ? capture() : null);
    const container = scrollRef.current;
    if (!container) return;
    const heading = [...(rootRef.current?.querySelectorAll<HTMLElement>('h1,h2,h3,h4,h5,h6') || [])].filter(h => h.getBoundingClientRect().top < container.getBoundingClientRect().top + 150).at(-1);
    propsRef.current.onActiveHeading(heading?.id || rendered.headings[0]?.id || '');
    if (scrollTimer.current) clearTimeout(scrollTimer.current);
    scrollTimer.current = setTimeout(() => { propsRef.current.onScroll(container.scrollTop / Math.max(1, container.scrollHeight - container.clientHeight)); }, 240);
  }}>
    <div className={`reading-paper${props.preview ? ' edit-previewing' : ''}`} ref={paperRef} style={{ maxWidth: props.prefs.contentWidth + 100 }}>
      <div className="document-eyebrow"><span className="document-label">MARKDOWN · 阅读空间</span><span>{new Intl.NumberFormat('zh-CN').format(words)} 字<span className="meta-dot">·</span>约 {Math.max(1, Math.ceil(words / 420))} 分钟</span></div>
      <article ref={rootRef} className={`markdown-body font-${props.prefs.fontFamily} ${props.prefs.showLineNumbers ? 'with-line-numbers' : ''}`} style={{ fontSize: props.prefs.fontSize, lineHeight: props.prefs.lineHeight }} onClick={onClick} dangerouslySetInnerHTML={{ __html: rendered.html }}/>
      <div className="document-end"><span/><span>读到这里，也是一种抵达。</span><span/></div>
      {markers.map((marker, index) => <button key={marker.id} className={`annotation-marker ${marker.id === props.activeThread ? 'active' : ''} ${marker.resolved ? 'resolved' : ''}`} style={{ top: marker.top, transform: `translateX(${markers.slice(0, index).filter(x => Math.abs(x.top - marker.top) < 25).length * 21}px)` }} aria-label="查看这段文字的评论" onClick={() => { const thread = props.document.state.comments.find(t => t.id === marker.id); if (thread) props.onThread(thread); }}><MessageSquare size={13}/></button>)}
    </div>
    {props.selection && <div className="selection-toolbar" style={{ left: Math.min(window.innerWidth - 170, Math.max(120, props.selection.x)), top: Math.max(70, props.selection.y - 48) }} onPointerDown={e => e.preventDefault()} onMouseDown={e => e.preventDefault()}><button onClick={() => props.onComment(props.selection!.anchor)} title={`添加旁注 ${modifierKey}⇧M`}><MessageSquarePlus size={15}/><span>评论</span></button><button onClick={() => props.onHighlight(props.selection!.anchor)} title="高亮选中内容" aria-label="高亮选中内容"><Highlighter size={15}/><span>高亮</span></button><span className="selection-divider"/>{isCloud && props.onAsk && <button onClick={() => props.onAsk?.(props.selection!.anchor)} title="对选中文字提问" aria-label="AI 提问"><Sparkles size={15}/><span>提问</span></button>}<button onClick={() => props.onBookmark(props.selection!.anchor)} title="添加书签"><BookmarkPlus size={15}/></button><button onClick={() => void doraread.copy(props.selection!.anchor.quote).then(() => props.onToast('选中文字已复制'))} title="复制选中文字"><Copy size={14}/></button></div>}
    {highlightMenu && <div className="selection-toolbar highlight-toolbar" role="toolbar" aria-label="高亮操作" style={{ left: Math.min(window.innerWidth - 150, Math.max(110, highlightMenu.x)), top: Math.max(70, highlightMenu.y - 44) }} onPointerDown={e => e.preventDefault()} onMouseDown={e => e.preventDefault()}><span>已高亮</span><button onClick={() => { props.onDeleteHighlight(highlightMenu.id); setHighlightMenu(null); }} title="取消这处高亮"><Highlighter size={14}/><span>取消高亮</span></button></div>}
  </div>;
});
export default Reader;
