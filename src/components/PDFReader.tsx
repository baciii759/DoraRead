import { forwardRef, useCallback, useEffect, useImperativeHandle, useLayoutEffect, useRef, useState } from 'react';
import { BookmarkPlus, ChevronLeft, ChevronRight, Copy, Download, FilePenLine, Highlighter, Loader2, MessageSquare, MessageSquarePlus, Minus, Plus, RotateCw, Sparkles } from 'lucide-react';
import type { PDFDocumentProxy, RenderTask } from 'pdfjs-dist';
import type { TextContent } from 'pdfjs-dist/types/src/display/api';
import 'pdfjs-dist/web/pdf_viewer.css';
import { base64Bytes, loadPDF, pageText, pdfRuntime, textItems } from '../lib/pdf';
import { findMatches, locateAnchor, makeAnchor, plainText } from '../lib/anchors';
import type { Anchor, PDFMetadata, PDFPage, PDFViewState, ReaderHandle, SelectionInfo } from '../types';
import type { ReaderProps } from './Reader';
import { doraread, isCloud } from '../platform';
import { StyledSelect } from './UI';

interface Decoration { page: number; x: number; y: number; width: number; height: number; kind: string; id: string }
interface Marker { page: number; y: number; id: string; resolved: boolean }
function rangeInPage(root: HTMLElement, start: number, end: number) {
  const spans = [...root.querySelectorAll<HTMLElement>('[data-pdf-start]')];
  let from: { node: Text; offset: number } | undefined, to: { node: Text; offset: number } | undefined;
  for (const span of spans) {
    const node = span.firstChild; if (!(node instanceof Text)) continue;
    const at = Number(span.dataset.pdfStart), stop = at + node.length;
    if (!from && start < stop && end > at) from = { node, offset: Math.max(0, start - at) };
    if (from && end > at) to = { node, offset: Math.min(node.length, end - at) };
    if (from && end <= stop) break;
  }
  if (!from || !to) return null;
  const range = document.createRange(); range.setStart(from.node, from.offset); range.setEnd(to.node, Math.max(0, to.offset)); return range;
}

function Page({ pdf, metadata, scale, rotation, root, force, decorations, markers, onReady, onThread }: {
  pdf: PDFDocumentProxy; metadata: PDFPage; scale: number; rotation: number; root: React.RefObject<HTMLDivElement | null>; force: boolean;
  decorations: Decoration[]; markers: Marker[]; onReady: () => void; onThread: (id: string) => void;
}) {
  const wrapper = useRef<HTMLDivElement>(null), canvas = useRef<HTMLCanvasElement>(null), layer = useRef<HTMLDivElement>(null);
  const [near, setNear] = useState(false), [ready, setReady] = useState(false), [error, setError] = useState('');
  const width = (rotation % 180 ? metadata.height : metadata.width) * scale, height = (rotation % 180 ? metadata.width : metadata.height) * scale;
  useEffect(() => {
    const element = wrapper.current; if (!element) return;
    const observer = new IntersectionObserver(entries => setNear(entries.some(entry => entry.isIntersecting)), { root: root.current, rootMargin: '900px 100px' });
    observer.observe(element); return () => observer.disconnect();
  }, [root]);
  useEffect(() => {
    if (!near && !force) { setReady(false); return; }
    let canceled = false, render: RenderTask | undefined, textLayer: InstanceType<Awaited<ReturnType<typeof pdfRuntime>>['TextLayer']> | undefined;
    setReady(false); setError('');
    void (async () => {
      const page = await pdf.getPage(metadata.number); if (canceled || !canvas.current || !layer.current) return;
      const viewport = page.getViewport({ scale, rotation: (page.rotate + rotation) % 360 });
      const outputScale = Math.min(window.devicePixelRatio || 1, 2, Math.sqrt(8000000 / (viewport.width * viewport.height)));
      canvas.current.width = Math.max(1, Math.floor(viewport.width * outputScale)); canvas.current.height = Math.max(1, Math.floor(viewport.height * outputScale));
      const context = canvas.current.getContext('2d', { alpha: false }); if (!context) throw new Error('浏览器无法绘制 PDF');
      render = page.render({ canvas: canvas.current, canvasContext: context, viewport, transform: [outputScale, 0, 0, outputScale, 0, 0], background: '#fff' });
      // Text extraction may still be pending when a zoom/unmount cancels rendering.
      // Attach a handler immediately; Promise.all below still propagates real errors.
      void render.promise.catch(() => {});
      const content = await page.getTextContent(); if (canceled) return;
      const library = await pdfRuntime(); layer.current.replaceChildren();
      textLayer = new library.TextLayer({ textContentSource: content, container: layer.current, viewport });
      await Promise.all([render.promise, textLayer.render()]); if (canceled) return;
      const items = textItems(content); let offset = metadata.start;
      textLayer.textDivs.forEach((span, index) => { span.dataset.pdfStart = String(offset); offset += (items[index]?.str.length || 0) + (items[index]?.hasEOL ? 1 : 0); });
      setReady(true); onReady();
    })().catch(error => { if (!canceled && !/cancel|destroy/i.test(error.message)) setError('此页暂时无法显示：' + error.message); });
    return () => { canceled = true; render?.cancel(); textLayer?.cancel(); layer.current?.replaceChildren(); };
  }, [pdf, metadata.number, metadata.start, scale, rotation, near, force, onReady]);
  return <div ref={wrapper} className="pdf-page-slot" id={`pdf-page-${metadata.number}`} data-page-number={metadata.number} style={{ width, minHeight: height }}>
    <div className="pdf-page" style={{ width, height, '--total-scale-factor': scale, '--scale-factor': scale, '--scale-round-x': '1px', '--scale-round-y': '1px' } as React.CSSProperties}>
      {(near || force) && <><canvas ref={canvas} aria-label={`PDF 第 ${metadata.number} 页`} style={{ width, height }}/><div className="textLayer pdf-text-layer" ref={layer} data-page-number={metadata.number}/></>}
      {!ready && <div className="pdf-page-loading" data-no-anchor="true">{error ? <span role="alert">{error}</span> : <><Loader2 size={18} className="spin"/><span>第 {metadata.label} 页</span></>}</div>}
      <div className="pdf-decoration-layer" aria-hidden="true">{decorations.map((item, i) => <span key={`${item.id}:${i}`} className={`pdf-text-decoration ${item.kind}`} style={{ left: item.x, top: item.y, width: item.width, height: item.height }}/>)}</div>
      {markers.map(marker => <button type="button" key={marker.id} className={`pdf-comment-marker ${marker.resolved ? 'is-resolved' : ''}`} style={{ top: Math.max(3, marker.y) }} aria-label="查看这段文字的评论" onClick={() => onThread(marker.id)}><MessageSquare size={13}/></button>)}
    </div><span className="pdf-page-caption" data-no-anchor="true">{metadata.label}</span>
  </div>;
}

const PDFReader = forwardRef<ReaderHandle, ReaderProps>(function PDFReader(props, ref) {
  const scroller = useRef<HTMLDivElement>(null), pagesRoot = useRef<HTMLDivElement>(null), propsRef = useRef(props); propsRef.current = props;
  const [pdf, setPDF] = useState<PDFDocumentProxy | null>(null), [local, setLocal] = useState<{ meta: PDFMetadata; text: string } | null>(null), [error, setError] = useState('');
  const [reload, setReload] = useState(0), [width, setWidth] = useState(700), [revision, setRevision] = useState(0);
  const initial = props.document.state.pdf;
  const [zoom, setZoom] = useState<PDFViewState['zoom']>(initial?.zoom || 'fit-width'), [rotation, setRotation] = useState(initial?.rotation || 0), [page, setPage] = useState(initial?.page || 1), [pageInput, setPageInput] = useState(String(initial?.page || 1));
  const [highlightMenu, setHighlightMenu] = useState<{id: string; x: number; y: number} | null>(null);
  const [decorations, setDecorations] = useState<Decoration[]>([]), [markers, setMarkers] = useState<Marker[]>([]);
  const view = useRef<PDFViewState>({ page: initial?.page || 1, zoom: initial?.zoom || 'fit-width', rotation: initial?.rotation || 0 });
  const model = props.document.pdf || local?.meta, text = props.document.pdf ? props.document.content : local?.text || '';
  const modelRef = useRef({ model, text }); modelRef.current = { model, text };
  const pendingJump = useRef<Anchor | null>(null), timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const restoring = useRef(true), navigation = useRef(0);
  const ready = useCallback(() => setRevision(value => value + 1), []);
  useEffect(() => {
    let active = true, task: Awaited<ReturnType<typeof loadPDF>> | undefined; setPDF(null); setLocal(null); setError('');
    void (async () => {
      const source = props.document.sourceData ? base64Bytes(props.document.sourceData) : props.document.sourceURL;
      if (!source) throw new Error('PDF 原件无法读取');
      task = await loadPDF(source, props.document.name); const document = await task.promise; if (!active) return;
      if (!props.document.pdf) {
        let body = ''; const metadata: PDFMetadata = { hash: props.document.version, sourceFile: '', bytes: 0, pages: [], outline: [], hasText: false };
        for (let i = 1; i <= document.numPages; i++) {
          const item = await document.getPage(i), content = pageText(await item.getTextContent()), size = item.getViewport({ scale: 1 });
          body += `[第 ${i} 页]\n`; const start = body.length; body += content;
          metadata.pages.push({ number: i, label: String(i), start, end: body.length, width: size.width, height: size.height }); body += '\n\n'; metadata.hasText ||= !!content.trim();
        }
        if (active) setLocal({ meta: metadata, text: body });
      }
      if (active) setPDF(document);
    })().catch(error => { if (active) setError(/destroy|cancel/i.test(error.message) ? 'PDF 已关闭或取消解锁，可重新打开。' : 'PDF 无法打开：' + error.message); });
    return () => { active = false; clearTimeout(timer.current); void task?.destroy(); };
  }, [props.document.path, props.document.sourceURL, props.document.sourceData, reload]);
  useLayoutEffect(() => { if (!scroller.current) return; const observer = new ResizeObserver(([entry]) => setWidth(entry.contentRect.width)); observer.observe(scroller.current); return () => observer.disconnect(); }, []);
  const rawWidth = model ? Math.max(...model.pages.map(item => rotation % 180 ? item.height : item.width)) : 595;
  const rawHeight = model ? Math.max(...model.pages.map(item => rotation % 180 ? item.width : item.height)) : 842;
  const scale = typeof zoom === 'number' ? zoom : zoom === 'fit-page' ? Math.min((width - 40) / rawWidth, ((scroller.current?.clientHeight || 800) - 50) / rawHeight) : (width - (props.compact ? 24 : 60)) / rawWidth;
  const safeScale = Math.max(.1, Math.min(4, scale));
  const saveView = useCallback(() => { clearTimeout(timer.current); timer.current = setTimeout(() => { const root = scroller.current;
      const ratio = root && root.scrollHeight > root.clientHeight ? root.scrollTop / (root.scrollHeight - root.clientHeight) : 0;
      if (propsRef.current.onPDFState) propsRef.current.onPDFState({ ...view.current }, ratio); else propsRef.current.onScroll(ratio); }, 220); }, []);
  const go = useCallback((number: number) => {
    const count = modelRef.current.model?.pages.length || 1, next = Math.max(1, Math.min(count, number));
    const current = ++navigation.current; restoring.current = true;
    view.current.page = next; setPage(next); setPageInput(String(next));
    requestAnimationFrame(() => {
      if (current !== navigation.current) return;
      const element = pagesRoot.current?.querySelector<HTMLElement>(`[data-page-number="${next}"].pdf-page-slot`);
      if (element && scroller.current) scroller.current.scrollTo({ top: element.offsetTop - pagesRoot.current!.offsetTop + 12, behavior: 'instant' });
      requestAnimationFrame(() => { if (current === navigation.current) { restoring.current = false; if (element) saveView(); } });
    });
  }, []);
  useLayoutEffect(() => { if (pdf && model) go(view.current.page || Math.round(props.document.state.scroll * Math.max(0, model.pages.length - 1)) + 1); }, [pdf, model?.hash, zoom, rotation, width, go]);
  useEffect(() => {
    if (!model) return;
    propsRef.current.onHeadings(model.outline.length ? model.outline.map((item, index) => ({ id: `pdf-page-${item.page}-outline-${index}`, text: item.title, level: item.level })) : model.pages.map(item => ({ id: `pdf-page-${item.number}`, text: `第 ${item.label} 页`, level: 2 })));
  }, [model?.hash]);
  useEffect(() => { if (model) { const active = model.outline.map((item, index) => ({ ...item, id: `pdf-page-${item.page}-outline-${index}` })).filter(item => item.page <= page).at(-1); propsRef.current.onActiveHeading(active?.id || `pdf-page-${page}`); } }, [page, model?.hash]);
  const capture = useCallback((): SelectionInfo | null => {
    const selection = window.getSelection(); if (!selection?.rangeCount || selection.isCollapsed || !pagesRoot.current || !modelRef.current.model) return null;
    const range = selection.getRangeAt(0); if (!pagesRoot.current.contains(range.startContainer) || !pagesRoot.current.contains(range.endContainer)) return null;
    const position = (node: Node, at: number) => {
      const element = node instanceof Element ? node : node.parentElement, span = element?.closest<HTMLElement>('[data-pdf-start]');
      if (span) { const before = document.createRange(); before.selectNodeContents(span); before.setEnd(node, at); return Number(span.dataset.pdfStart) + plainText(before.cloneContents()).length; }
      const layer = element?.closest<HTMLElement>('.pdf-text-layer'); if (!layer) return null;
      const before = document.createRange(); before.selectNodeContents(layer); before.setEnd(node, at); const offset = plainText(before.cloneContents()).length; let sum = 0;
      for (const item of layer.querySelectorAll<HTMLElement>('[data-pdf-start]')) { const count = item.textContent?.length || 0; if (offset <= sum + count) return Number(item.dataset.pdfStart) + offset - sum; sum += count; } return null;
    };
    let start = position(range.startContainer, range.startOffset), end = position(range.endContainer, range.endOffset); if (start === null || end === null || end <= start) return null;
    const raw = modelRef.current.text.slice(start, end), quote = raw.trim(); if (!quote || quote.length > 20000) return null;
    start += raw.indexOf(quote); end = start + quote.length; const anchor = makeAnchor(modelRef.current.text, start, end);
    anchor.page = modelRef.current.model.pages.find(item => start! >= item.start && start! <= item.end)?.number;
    const rect = range.getBoundingClientRect(); return { anchor, x: rect.left + rect.width / 2, y: rect.top };
  }, []);
  useEffect(() => { const change = () => requestAnimationFrame(() => propsRef.current.onSelection(capture())); document.addEventListener('selectionchange', change); return () => document.removeEventListener('selectionchange', change); }, [capture]);
  const ranges = useCallback((anchor: Anchor) => {
    const found = locateAnchor(modelRef.current.text, anchor); if (!found || !pagesRoot.current) return [];
    return [...pagesRoot.current.querySelectorAll<HTMLElement>('.pdf-page')].flatMap(root => { const range = rangeInPage(root, found.start, found.end); return range ? [{ root, range }] : []; });
  }, []);
  const pageAnchor = (): Anchor | null => { const item = modelRef.current.model?.pages[view.current.page - 1]; if(!item)return null;const value=modelRef.current.text,quote=value.slice(item.start,Math.min(item.end,item.start+180));return quote ? {...makeAnchor(value,item.start,item.start+quote.length),page:item.number} : {quote:`第 ${item.label} 页`,start:item.start,prefix:'',suffix:'',page:item.number}; };
  useImperativeHandle(ref, () => ({
    capture, zoom(delta) { const next = delta === 0 ? 'fit-width' : Math.max(.25, Math.min(4, safeScale + delta * .15)); restoring.current = true; view.current.zoom = next; setZoom(next); saveView(); },
    jump(anchor) { const found = locateAnchor(modelRef.current.text, anchor), target = anchor.page || modelRef.current.model?.pages.find(item => found && found.start <= item.end)?.number; if (!target) return false; pendingJump.current = anchor; go(target); return true; },
    currentAnchor() { const item = modelRef.current.model?.pages[view.current.page - 1]; if (!item) return null; const quote = modelRef.current.text.slice(item.start, Math.min(item.end, item.start + 180)); return quote ? { ...makeAnchor(modelRef.current.text, item.start, item.start + quote.length), page: item.number } : { quote: `第 ${item.label} 页`, start: item.start, prefix: '', suffix: '', page: item.number }; },
    scrollToHeading(id) { const number = Number(id.match(/^pdf-page-(\d+)/)?.[1]); if (number) go(number); },
    exportText() { return modelRef.current.text; },
    async exportHTML() {
      if (!pdf) return ''; if (pdf.numPages > 200) throw new Error('此 PDF 较大，请下载原件后打印或导出。');
      let html = '', bytes = 0;
      for (let i = 1; i <= pdf.numPages; i++) { const item = await pdf.getPage(i), viewport = item.getViewport({ scale: 1.3 }), canvas = document.createElement('canvas'); canvas.width = Math.ceil(viewport.width); canvas.height = Math.ceil(viewport.height); await item.render({ canvas, viewport, background: '#fff' }).promise; const data = canvas.toDataURL('image/png'); bytes += data.length; if (bytes > 25 * 1024 * 1024) throw new Error('打印内容较大，请下载 PDF 原件后打印。'); html += `<img alt="第 ${i} 页" style="display:block;max-width:100%;page-break-after:always" src="${data}">`; canvas.width = canvas.height = 0; }
      return html;
    },
  }), [capture, go, pdf, safeScale]);
  useEffect(() => {
    if (!pagesRoot.current || !model) return;
    const boxes: Decoration[] = [], bubbles: Marker[] = [], missing: string[] = [];
    const addPoints = (start: number, end: number, kind: string, id: string) => {
      const found = [...pagesRoot.current!.querySelectorAll<HTMLElement>('.pdf-page')].flatMap(root => {
        const number = Number(root.parentElement?.dataset.pageNumber), info = model.pages[number - 1];
        if (!info || end <= info.start || start >= info.end) return [];
        const range = rangeInPage(root, start, end); return range ? [{ root, range }] : [];
      }); for (const { root, range } of found) { const bounds = root.getBoundingClientRect(), number = Number(root.parentElement?.dataset.pageNumber); for (const rect of [...range.getClientRects()].slice(0, 300)) if (rect.width && rect.height) boxes.push({ page: number, x: rect.left - bounds.left, y: rect.top - bounds.top, width: rect.width, height: rect.height, kind, id }); } return found;
    };
    const add = (anchor: Anchor, kind: string, id: string) => { const found = locateAnchor(text, anchor); return found ? addPoints(found.start, found.end, kind, id) : []; };
    for (const thread of props.document.state.comments) { const found = add(thread.anchor, thread.id === props.activeThread ? 'is-active' : thread.resolved ? 'is-resolved' : 'is-comment', thread.id); if (!locateAnchor(text, thread.anchor) && !thread.anchor.page) missing.push(thread.id); if (!found.length && thread.anchor.page) bubbles.push({page:thread.anchor.page,y:12,id:thread.id,resolved:thread.resolved}); if (found[0]) { const root = found[0].root, rect = found[0].range.getBoundingClientRect(); bubbles.push({ page: Number(root.parentElement?.dataset.pageNumber), y: rect.top - root.getBoundingClientRect().top, id: thread.id, resolved: thread.resolved }); } }
    for (const mark of props.document.state.bookmarks) add(mark.anchor, 'is-bookmark', mark.id);
    for (const mark of props.document.state.highlights || []) add(mark.anchor, 'is-highlight', mark.id);
    if (props.draft) add(props.draft, 'is-active', 'draft');
    const matches = findMatches(text, props.query, props.caseSensitive); propsRef.current.onSearchCount(matches.length);
    for (let i = 0; i < matches.length; i++) addPoints(matches[i].start, matches[i].end, i === props.matchIndex ? 'is-search-active' : 'is-search', `search-${i}`);
    setDecorations(boxes); setMarkers(bubbles); propsRef.current.onMissing(missing);
  }, [revision, props.document.state.comments, props.document.state.bookmarks, props.document.state.highlights, props.activeThread, props.draft, props.query, props.caseSensitive, props.matchIndex, model?.hash, safeScale, rotation, ranges, text]);
  useEffect(() => {
    if (!model || !props.query) return; const found = findMatches(text, props.query, props.caseSensitive)[props.matchIndex]; if (found) { const target = model.pages.find(item => found.start <= item.end); if (target) { pendingJump.current = makeAnchor(text, found.start, found.end); go(target.number); } }
  }, [props.query, props.caseSensitive, props.matchIndex, model?.hash, text, go]);
  useEffect(() => { if (!pendingJump.current || !scroller.current) return; const found = ranges(pendingJump.current)[0]; if (found) { const root = scroller.current, rect = found.range.getBoundingClientRect(); root.scrollTop += rect.top - root.getBoundingClientRect().top - 80; pendingJump.current = null; } }, [revision, ranges]);

  return <div className="pdf-reader">
    <div className="pdf-toolbar" role="toolbar" aria-label="PDF 阅读工具"><div className="pdf-page-controls"><button type="button" aria-label="上一页" disabled={page <= 1} onClick={() => go(page - 1)}><ChevronLeft size={17}/></button><input aria-label="PDF 页码" inputMode="numeric" value={pageInput} onChange={event => setPageInput(event.target.value)} onBlur={() => go(Number(pageInput) || page)} onKeyDown={event => { if (event.key === 'Enter') { event.preventDefault(); go(Number(pageInput) || page); } }}/><span>/ {model?.pages.length || '—'}</span><button type="button" aria-label="下一页" disabled={!model || page >= model.pages.length} onClick={() => go(page + 1)}><ChevronRight size={17}/></button></div><div className="pdf-scale-controls"><button type="button" aria-label="缩小 PDF" onClick={() => { const next = Math.max(.25, safeScale - .15); restoring.current = true; view.current.zoom = next; setZoom(next); saveView(); }}><Minus size={16}/></button><StyledSelect aria-label="PDF 缩放" value={String(zoom)} onChange={event => { const value = event.target.value, next = value.startsWith('fit-') ? value as 'fit-width' | 'fit-page' : Number(value); restoring.current = true; view.current.zoom = next; setZoom(next); saveView(); }}><option value="fit-width">适合宽度</option><option value="fit-page">适合页面</option>{[.5, .75, 1, 1.25, 1.5, 2, 3, 4, ...(typeof zoom === 'number' ? [zoom] : [])].filter((value, index, all) => all.indexOf(value) === index).sort((a, b) => a - b).map(value => <option key={value} value={value}>{Math.round(value * 100)}%</option>)}</StyledSelect><button type="button" aria-label="放大 PDF" onClick={() => { const next = Math.min(4, safeScale + .15); restoring.current = true; view.current.zoom = next; setZoom(next); saveView(); }}><Plus size={16}/></button></div><button type="button" aria-label="旋转 PDF" title="旋转页面" onClick={() => { const next = (rotation + 90) % 360; restoring.current = true; view.current.rotation = next; setRotation(next); saveView(); }}><RotateCw size={16}/></button><button type="button" aria-label="为当前页添加书签" title="为当前页添加书签" disabled={!model} onClick={() => {const anchor=pageAnchor();if(anchor)props.onBookmark(anchor);}}><BookmarkPlus size={16}/></button><button type="button" aria-label="添加页注" title="为当前页添加旁注" disabled={!model} onClick={() => {const anchor=pageAnchor();if(anchor)props.onComment(anchor);}}><MessageSquarePlus size={16}/></button>{props.onParsed && <button type="button" className="pdf-parsed-button" disabled={!model?.hasText} onClick={props.onParsed}><FilePenLine size={15}/><span>可编辑解析稿</span></button>}<button type="button" aria-label="下载 PDF 原件" title="下载原件" onClick={() => { const link = document.createElement('a'); link.href = props.document.sourceData ? URL.createObjectURL(new Blob([base64Bytes(props.document.sourceData).buffer], { type: 'application/pdf' })) : props.document.sourceURL || ''; link.download = props.document.name; link.click(); if (props.document.sourceData) setTimeout(() => URL.revokeObjectURL(link.href), 10000); }}><Download size={16}/></button></div>
    {model && !model.hasText && <div className="pdf-no-text">此 PDF 没有可提取的文字层。可以浏览原件；文字搜索、划词和解析稿需要先通过 OCR 获取文字。</div>}
    <div className="pdf-scroller" ref={scroller} tabIndex={0} onWheel={() => {restoring.current = false; navigation.current++;}} onPointerDown={() => {restoring.current = false; navigation.current++;}} onClick={event => { if(window.getSelection()?.toString())return;const target=(event.target as Element).closest<HTMLElement>('.pdf-page');if(!target){setHighlightMenu(null);return;}const bounds=target.getBoundingClientRect(),number=Number(target.parentElement?.dataset.pageNumber),x=event.clientX-bounds.left,y=event.clientY-bounds.top;const hit=decorations.find(item=>item.page===number&&x>=item.x&&x<=item.x+item.width&&y>=item.y&&y<=item.y+item.height&&item.kind==='is-highlight');setHighlightMenu(hit?{id:hit.id,x:event.clientX,y:event.clientY}:null);}} onScroll={event => {
      setHighlightMenu(null);if (!pdf || !model || restoring.current) return;
      const root = event.currentTarget, slots = [...(pagesRoot.current?.querySelectorAll<HTMLElement>('.pdf-page-slot') || [])], top = root.getBoundingClientRect().top + 100;
      const current = slots.find(item => item.getBoundingClientRect().bottom > top), number = Number(current?.dataset.pageNumber) || 1;
      view.current.page = number; setPage(number); setPageInput(String(number)); saveView();
    }}>
      {error ? <div className="pdf-reader-error" role="alert"><p>{error}</p><button type="button" className="subtle-button" onClick={() => setReload(value => value + 1)}>重新打开</button></div> : !pdf || !model ? <div className="pdf-reader-loading" role="status"><Loader2 className="spin" size={25}/><p>正在打开 PDF…</p></div> : <div className="pdf-pages" ref={pagesRoot}>{model.pages.map(item => <Page key={item.number} pdf={pdf} metadata={item} scale={safeScale} rotation={rotation} root={scroller} force={page === item.number} decorations={decorations.filter(value => value.page === item.number)} markers={markers.filter(value => value.page === item.number)} onReady={ready} onThread={id => { const thread = propsRef.current.document.state.comments.find(item => item.id === id); if (thread) propsRef.current.onThread(thread); }}/>)}</div>}
    </div>
    {props.selection && <div className="selection-toolbar" style={{ left: Math.min(window.innerWidth - 170, Math.max(120, props.selection.x)), top: Math.max(70, props.selection.y - 48) }} onPointerDown={event => event.preventDefault()} onMouseDown={event => event.preventDefault()}><button onClick={() => props.onComment(props.selection!.anchor)}><MessageSquarePlus size={15}/><span>评论</span></button><button onClick={() => props.onHighlight(props.selection!.anchor)} aria-label="高亮选中内容"><Highlighter size={15}/><span>高亮</span></button><span className="selection-divider"/>{isCloud && props.onAsk && <button onClick={() => props.onAsk?.(props.selection!.anchor)} aria-label="AI 提问"><Sparkles size={15}/><span>提问</span></button>}<button onClick={() => props.onBookmark(props.selection!.anchor)} title="添加书签"><BookmarkPlus size={15}/></button><button onClick={() => void doraread.copy(props.selection!.anchor.quote).then(() => props.onToast('选中文字已复制'))} title="复制选中文字"><Copy size={14}/></button></div>}
    {highlightMenu && <div className="selection-toolbar highlight-toolbar" role="toolbar" aria-label="高亮操作" style={{left:Math.min(window.innerWidth-150,Math.max(110,highlightMenu.x)),top:Math.max(70,highlightMenu.y-44)}} onPointerDown={event=>event.preventDefault()}><span>已高亮</span><button onClick={()=>{props.onDeleteHighlight(highlightMenu.id);setHighlightMenu(null);}}><Highlighter size={14}/><span>取消高亮</span></button></div>}
  </div>;
});
export default PDFReader;
