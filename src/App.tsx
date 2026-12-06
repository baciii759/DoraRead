import { doraread, isCloud, isDesktop, isWindows, modifierKey } from './platform';
import { request } from './cloud/bridge';
import { useCallback, useEffect, useRef, useState } from 'react';
import { ArrowDown, ArrowUp, ArrowUpRight, Bookmark, BookOpen, Check, CheckCircle2, ChevronDown, Code2, Columns2, Download, Ellipsis, FileCode2, FilePlus2, FileText, Focus, FolderOpen, Keyboard, List, Loader2, Maximize2, MessageSquare, Minus, Moon, PanelLeft, Plus, Printer, RotateCcw, Save, Search, Settings2, Sparkles, Square, Sun, Upload, X } from 'lucide-react';
import type { Anchor, Bootstrap, DocumentState, Heading, OpenResult, Preferences, ReaderDocument, ReaderHandle, Recent, SelectionInfo, Thread, Message } from './types';
import Sidebar from './components/Sidebar';
import Reader from './components/Reader';
import PDFReader from './components/PDFReader';
import type { PDFPasswordRequest } from './lib/pdf';
import Comments from './components/Comments';
import Settings from './components/Settings';
import FloatingMenu from './components/FloatingMenu';
import { IconButton, Logo, Modal } from './components/UI';
import { exportStyle } from './lib/export-style';
import { useCompactLayout } from './lib/mobile';
import AskAI from './components/AskAI';
import AIChat from './components/AIChat';
import AISupplement from './components/AISupplement';
import SkillsPanel from './components/Skills';
import MCPManager from './components/MCP';
import { saveChatTurn } from './cloud/chat-storage';
import { loadPendingEdits, saveAppliedEdit, savePendingEdits } from './cloud/edit-storage';
import Library from './components/Library';
import CreateDocument from './components/CreateDocument';
import type { AIContext, AIResult, ChatTurn, SupplementPreview, ChatSession, AIReference, CommentCitation, DocumentEditPreview, PendingDocumentEdit } from './cloud/ai';

const defaultPrefs: Preferences = { theme: 'light', fontSize: 17, lineHeight: 1.9, contentWidth: 740, fontFamily: 'sans', sidebar: true, comments: true, author: '我', restoreSession: true, showLineNumbers: true };
const rightModeKey = 'doraread-right-panel-mode';
type PendingAction = { kind: 'close-tab' | 'reload'; path: string } | { kind: 'quit' };
const uid = () => crypto.randomUUID();
const errorText = (error: unknown) => String(error instanceof Error ? error.message : error).replace(/^Error invoking remote method '[^']+': (?:Error: )?/, '');

export default function App() {
  const compact = useCompactLayout();
  const compactRef = useRef(compact); compactRef.current = compact;
  const [pdfPassword, setPDFPassword] = useState<PDFPasswordRequest | null>(null);
  const [pdfPasswordValue, setPDFPasswordValue] = useState('');
  const [pdfProgress, setPDFProgress] = useState<{name: string; page: number; total: number} | null>(null);
  const [libraryOpen, setLibraryOpen] = useState(false);
  const [mobilePanel, setMobilePanel] = useState<'library' | 'outline' | 'comments' | null>(null);
  const [aiContext, setAIContext] = useState<AIContext | null>(null);
  const [rightMode, setRightMode] = useState<'comments' | 'ai'>(() => localStorage.getItem(rightModeKey) === 'ai' ? 'ai' : 'comments');
  useEffect(() => { try { localStorage.setItem(rightModeKey, rightMode); } catch { /* Keep the current tab for this session. */ } }, [rightMode]);
  const [chatReferences, setChatReferences] = useState<Record<string, AIReference>>({});
  const [chatSessionRequests,setChatSessionRequests]=useState<Record<string,{id:string;nonce:number}>>({});
  const [chatSupplement, setChatSupplement] = useState<ChatTurn | null>(null);
  const [pendingEdits, setPendingEdits] = useState<Record<string, PendingDocumentEdit | undefined>>(() => loadPendingEdits());
  const [mcpRevision, setMCPRevision] = useState(0);
  const [mcpOpen, setMCPOpen] = useState(false);
  const [skillsRevision, setSkillsRevision] = useState(0);
  const aiCommentIdRef = useRef('');
  const [docs, setDocs] = useState<ReaderDocument[]>([]);
  const docsRef = useRef(docs); docsRef.current = docs;
  const [activePath, setActivePath] = useState<string | null>(null);
  const [recents, setRecents] = useState<Recent[]>([]);
  const [prefs, setPrefs] = useState<Preferences>(defaultPrefs);
  const [ready, setReady] = useState(false);
  const [systemDark, setSystemDark] = useState(matchMedia('(prefers-color-scheme: dark)').matches);
  const [headings, setHeadings] = useState<Heading[]>([]);
  const [activeHeading, setActiveHeading] = useState('');
  const [activeThread, setActiveThread] = useState<string | null>(null);
  const [draft, setDraft] = useState<Anchor | null>(null);
  const [selection, setSelection] = useState<SelectionInfo | null>(null);
  const [missing, setMissing] = useState<string[]>([]);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [focusNewDoc, setFocusNewDoc] = useState('');
  const [skillsOpen, setSkillsOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [focus, setFocus] = useState(false);
  const [source, setSource] = useState(false);
  const draftVersionsRef = useRef<Record<string, string>>({});
  const [buffers, setBuffers] = useState<Record<string, string>>(() => {
    if (!isCloud) return {};
    try { draftVersionsRef.current = JSON.parse(localStorage.getItem('doraread-source-versions') || '{}'); const value = JSON.parse(localStorage.getItem('doraread-source-drafts') || '{}'); return Object.fromEntries(Object.entries(value).filter((entry): entry is [string, string] => entry[0].startsWith('cloud:') && typeof entry[1] === 'string')); }
    catch { return {}; }
  });
  const buffersRef = useRef(buffers); buffersRef.current = buffers;
  const [externalChanged, setExternalChanged] = useState<Record<string, boolean>>({});
  const [findOpen, setFindOpen] = useState(false);
  const [query, setQuery] = useState('');
  const [caseSensitive, setCaseSensitive] = useState(false);
  const [matchIndex, setMatchIndex] = useState(0);
  const [matchCount, setMatchCount] = useState(0);
  const [moreOpen, setMoreOpen] = useState(false);
  const moreAnchorRef = useRef<HTMLButtonElement>(null);
  const [toast, setToast] = useState<{ text: string; id: number } | null>(null);
  const [busy, setBusy] = useState(false);
  const [saveState, setSaveState] = useState<'saved' | 'saving' | 'error'>('saved');
  const [dragging, setDragging] = useState(false);
  const [pending, setPending] = useState<PendingAction | null>(null);
  const readerRef = useRef<ReaderHandle>(null);
  const searchRef = useRef<HTMLInputElement>(null);
  const guideRef = useRef('');
  const commandRef = useRef<(command: string) => void>(() => {});
  const writesRef = useRef(new Set<Promise<unknown>>());
  const nextHeadingRef = useRef<string | null>(null);
  const document = docs.find(d => d.path === activePath);
  const pendingEdit = document ? pendingEdits[document.path] : undefined;
  const dark = prefs.theme === 'dark' || prefs.theme === 'system' && systemDark;
  const dirty = !!document && buffers[document.path] !== undefined && buffers[document.path] !== document.content;
  const activeRef = useRef(activePath); activeRef.current = activePath;
  const sidebarVisible = compact ? mobilePanel === 'library' || mobilePanel === 'outline' : prefs.sidebar && !focus;
  const commentsVisible = !libraryOpen && (compact ? mobilePanel === 'comments' : prefs.comments && !focus);
  useEffect(() => { setMobilePanel(null); if (compact) setFocus(false); }, [compact]);

  useEffect(() => {
    const unlock = (event: Event) => { const request = event as CustomEvent<PDFPasswordRequest>; request.preventDefault(); setPDFPasswordValue(''); setPDFPassword(request.detail); };
    const progress = (event: Event) => setPDFProgress((event as CustomEvent).detail);
    window.addEventListener('doraread-pdf-password', unlock); window.addEventListener('doraread-pdf-progress', progress);
    return () => {window.removeEventListener('doraread-pdf-password', unlock);window.removeEventListener('doraread-pdf-progress', progress);};
  }, []);
  const notify = useCallback((text: string) => setToast({ text, id: Date.now() }), []);
  const report = useCallback((error: unknown) => notify(errorText(error)), [notify]);
  useEffect(() => {
    if (!savePendingEdits(pendingEdits) && Object.keys(pendingEdits).length) notify('待确认修改无法保存在本机，刷新后可能丢失');
  }, [pendingEdits, notify]);
  const commitDocs = useCallback((next: ReaderDocument[]) => { docsRef.current = next; setDocs(next); }, []);
  const accept = useCallback((result: OpenResult, preferred?: string | null) => {
    const current = [...docsRef.current];
    for (const file of result.files) {
      if (isCloud && buffersRef.current[file.path] !== undefined && buffersRef.current[file.path] !== file.content && draftVersionsRef.current[file.path] !== file.version) setExternalChanged(previous => ({ ...previous, [file.path]: true }));
      const index = current.findIndex(d => d.path === file.path);
      if (index < 0) current.push(file);
      // Existing tabs retain their local draft and metadata until explicitly refreshed.
    }
    commitDocs(current);
    setRecents(result.recents);
    if (compactRef.current && result.files.length) setMobilePanel(null);
    if (result.files.length) {setLibraryOpen(false);setActivePath(preferred && current.some(x => x.path === preferred) ? preferred : result.files.at(-1)!.path);}
    if (result.errors.length) notify(result.errors.join('\n'));
  }, [commitDocs, notify]);
  const trackWrite = useCallback((promise: Promise<unknown>) => {
    setSaveState('saving'); writesRef.current.add(promise);
    promise.then(() => { writesRef.current.delete(promise); if (!writesRef.current.size) setSaveState('saved'); }, error => { writesRef.current.delete(promise); setSaveState('error'); report(error); });
    return promise;
  }, [report]);
  const updateDocument = useCallback((update: (state: DocumentState) => DocumentState, path = activeRef.current) => {
    const doc = docsRef.current.find(d => d.path === path);
    if (!doc) return;
    const nextState = update(doc.state);
    commitDocs(docsRef.current.map(d => d.path === path ? { ...d, state: nextState } : d));
    void trackWrite(doraread.saveDocument(doc.path, nextState)).catch(() => {});
  }, [commitDocs, trackWrite]);
  const changePrefs = useCallback((value: Partial<Preferences>) => {
    setPrefs(p => ({ ...p, ...value }));
    void trackWrite(doraread.savePrefs(value)).catch(() => {});
  }, [trackWrite]);

  useEffect(() => {
    if (!doraread.onRemoteChange) return;
    return doraread.onRemoteChange(snapshot => {
      const incoming = new Map(snapshot.documents.map(doc => [doc.path, doc]));
      commitDocs(docsRef.current.map(current => {
        const remote = incoming.get(current.path);
        if (!remote) return current;
        const buffer = buffersRef.current[current.path];
        if (remote.version !== current.version && buffer !== undefined && buffer !== current.content) {
          setExternalChanged(previous => ({ ...previous, [current.path]: true }));
          return { ...current, state: remote.state };
        }
        if (buffer !== undefined && remote.version !== current.version) { delete draftVersionsRef.current[current.path]; setBuffers(previous => ({ ...previous, [current.path]: remote.content })); }
        return remote;
      }));
      setRecents(snapshot.recents);
      setPrefs(snapshot.prefs);
    });
  }, [commitDocs]);

  useEffect(() => {
    let alive = true;
    const unsubFiles = doraread.onFiles(result => { if (alive) accept(result); });
    const unsubCommands = doraread.onCommand(command => commandRef.current(command));
    const unsubChanged = doraread.onFileChanged(({ path, missing, localContent, baseVersion }) => {
      if (!alive) return;
      if (localContent !== undefined) {
        draftVersionsRef.current[path] = baseVersion || 'unknown-draft-version';
        setBuffers(previous => ({ ...previous, [path]: localContent }));
        setExternalChanged(previous => ({ ...previous, [path]: true }));
        notify('本地文件和云端都已修改。本地内容已保留为草稿，请检查后保存或创建副本');
        return;
      }
      if (missing) { setExternalChanged(prev => ({ ...prev, [path]: true })); return; }
      void doraread.refresh(path).then(file => {
        const current = docsRef.current.find(d => d.path === path);
        if (!current || current.version === file.version) return;
        const buffer = buffersRef.current[path];
        if (isCloud && buffer === file.content) {
          delete draftVersionsRef.current[path];
          setBuffers(previous => { const next = { ...previous }; delete next[path]; return next; });
          setExternalChanged(previous => ({ ...previous, [path]: false }));
        }
        if (buffer !== undefined && buffer !== current.content && buffer !== file.content) { setExternalChanged(prev => ({ ...prev, [path]: true })); return; }
        commitDocs(docsRef.current.map(d => d.path === path ? { ...file, state: d.state } : d));
        setBuffers(prev => ({ ...prev, [path]: file.content }));
        notify('文件已更新，批注已尝试重新定位');
      }).catch(() => setExternalChanged(prev => ({ ...prev, [path]: true })));
    });
    void (async () => {
      try {
        const state: Bootstrap = await doraread.bootstrap();
        if (!alive) return;
        setPrefs(state.prefs); setRecents(state.recents); guideRef.current = state.welcomePath;
        if (state.warning) notify(state.warning);
        if (state.unsynced) setSaveState('error');
        const pendingPaths = await doraread.pendingFiles();
        const paths = pendingPaths.length ? pendingPaths : state.prefs.restoreSession && state.session.paths.length ? state.session.paths : [state.welcomePath];
        const result = await doraread.openPaths(paths);
        if (!alive) return;
        accept(result, pendingPaths.length ? undefined : state.session.active);
      } catch (error) { report(error); }
      finally { if (alive) setReady(true); }
    })();
    const mq = matchMedia('(prefers-color-scheme: dark)');
    const listener = () => setSystemDark(mq.matches); mq.addEventListener('change', listener);
    return () => { alive = false; unsubFiles(); unsubCommands(); unsubChanged(); mq.removeEventListener('change', listener); };
  }, [accept, commitDocs, notify, report]);
  useEffect(() => {
    globalThis.document.documentElement.dataset.theme = prefs.theme === 'sepia' ? 'sepia' : dark ? 'dark' : 'light';
  }, [prefs.theme, dark]);
  useEffect(() => { if (toast) { const timer = setTimeout(() => setToast(null), 4800); return () => clearTimeout(timer); } }, [toast]);
  useEffect(() => {
    if (!isCloud) return;
    const drafts = Object.fromEntries(Object.entries(buffers).filter(([path, content]) => {
      const doc = docsRef.current.find(value => value.path === path); return !doc || content !== doc.content;
    }));
    try { localStorage.setItem('doraread-source-drafts', JSON.stringify(drafts)); localStorage.setItem('doraread-source-versions', JSON.stringify(Object.fromEntries(Object.keys(drafts).map(path => [path, draftVersionsRef.current[path] || 'unknown-draft-version'])))); }
    catch { setSaveState('error'); notify('本机草稿空间不足，请保存文件或下载副本'); }
  }, [buffers, notify]);
  useEffect(() => {
    const restored = () => { setSaveState('saved'); notify('网络已恢复，待同步修改已保存到云端'); };
    const syncError = (event: Event) => { setSaveState('error'); notify((event as CustomEvent<string>).detail || '同步暂时失败，修改已保留'); };
    const protectDraft = (event: BeforeUnloadEvent) => {
      if (!isDesktop && (saveState === 'error' || docsRef.current.some(doc => buffersRef.current[doc.path] !== undefined && buffersRef.current[doc.path] !== doc.content))) { event.preventDefault(); event.returnValue = ''; }
    };
    window.addEventListener('doraread-sync-restored', restored); window.addEventListener('doraread-error', syncError); window.addEventListener('beforeunload', protectDraft);
    return () => { window.removeEventListener('doraread-sync-restored', restored); window.removeEventListener('doraread-error', syncError); window.removeEventListener('beforeunload', protectDraft); };
  }, [saveState, notify]);
  const pathsKey = docs.map(d => d.path).join('\u0000');
  useEffect(() => { if (ready) void trackWrite(doraread.saveSession({ paths: docsRef.current.map(d => d.path), active: activePath })).catch(() => {}); }, [pathsKey, activePath, ready, trackWrite]);
  useEffect(() => {
    if (!activePath) setHeadings([]);
    setActiveHeading(''); setActiveThread(null); setDraft(null); setSelection(null); setMissing([]); setMatchIndex(0); setSource(focusNewDoc === activePath);
  }, [activePath]);
  useEffect(() => { if (findOpen) requestAnimationFrame(() => { searchRef.current?.focus(); searchRef.current?.select(); }); }, [findOpen]);
  useEffect(() => {
    if (!focusNewDoc || !source || activePath !== focusNewDoc) return;
    const frame = requestAnimationFrame(() => {
      const editor = globalThis.document.querySelector<HTMLTextAreaElement>('.source-editor');
      if (editor) {
        editor.focus({ preventScroll: true });
        editor.setSelectionRange(editor.value.length, editor.value.length);
      }
      setFocusNewDoc('');
    });
    return () => cancelAnimationFrame(frame);
  }, [focusNewDoc, source, activePath]);
  useEffect(() => {
    const keydown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && !e.shiftKey && !e.altKey && e.key.toLowerCase() === 'n') { e.preventDefault(); beginCreate(); return; }
      if (e.key === 'Escape') { setMoreOpen(false); setSelection(null); setDraft(null); setFindOpen(false); setQuery(''); if (!settingsOpen && !shortcutsOpen) setFocus(false); }
    };
    globalThis.document.addEventListener('keydown', keydown);
    return () => { globalThis.document.removeEventListener('keydown', keydown); };
  }, [settingsOpen, shortcutsOpen]);

  async function open() { try { accept(await doraread.open()); } catch (e) { report(e); } }
  function beginCreate() { setMoreOpen(false); setCreateOpen(true); }
  function controlWindow(action: 'minimize' | 'maximize' | 'close') { void doraread.windowControl?.(action).catch(report); }
  function createdDocument(result: { document: ReaderDocument; recents: Recent[] }) {
    accept({ files: [result.document], errors: [], recents: result.recents });
    setCreateOpen(false); setSource(true); setFocusNewDoc(result.document.path);
    notify(`已创建「${result.document.name}」`);
  }
  async function openRecent(path: string) { setLibraryOpen(false); if (docsRef.current.some(d => d.path === path)) { setActivePath(path); if (compact) setMobilePanel(null); return; } try { accept(await doraread.reopen(path)); } catch (e) { report(e); } }
  async function guide() { if (guideRef.current) await openRecent(guideRef.current); }
  function toggleSidebar() {
    if (compact) setMobilePanel(sidebarVisible ? null : 'library');
    else if (focus) setFocus(false);
    else changePrefs({ sidebar: !prefs.sidebar });
  }
  function toggleComments() {
    if (commentsVisible && rightMode === 'ai') { setRightMode('comments'); return; }
    setRightMode('comments');
    if (compact) setMobilePanel(commentsVisible ? null : 'comments');
    else if (focus) setFocus(false);
    else changePrefs({ comments: !prefs.comments });
  }
  function showComments() { setRightMode('comments'); if (compact) setMobilePanel('comments'); else changePrefs({ comments: true }); }
  function showAI() { setRightMode('ai'); setFocus(false); if (compact) setMobilePanel('comments'); else if (!prefs.comments) changePrefs({ comments: true }); }
  function toggleAI() { if (commentsVisible && rightMode === 'ai') closeComments(); else showAI(); }
  function closeComments() { if (compact) setMobilePanel(null); else changePrefs({ comments: false }); }
  function beginComment(anchor?: Anchor) {
    const found = anchor || readerRef.current?.capture()?.anchor || selection?.anchor;
    if (!found || source) { notify('先选中正文中的一段文字，再添加评论'); return; }
    setFocus(false); showComments(); setDraft(found); setActiveThread(null); setSelection(null);
    window.getSelection()?.removeAllRanges();
  }
  function beginAsk(anchor: Anchor) {
    if (!document || !isCloud) return;
    setChatReferences(previous => ({ ...previous, [document.path]: { anchor, scope: 'selection', nonce: Date.now(), version: document.version } }));
    showAI(); setSelection(null); window.getSelection()?.removeAllRanges();
  }
  function beginDocumentAsk() {
    if (!document || !isCloud) return;
    if (dirty) { notify('请先保存源文修改，再对全文提问'); return; }
    const anchor = readerRef.current?.currentAnchor() || { quote: document.name, start: 0, prefix: '', suffix: '' };
    setChatReferences(previous => ({ ...previous, [document.path]: { anchor, scope: 'document', nonce: Date.now(), version: document.version } }));
    showAI(); setSelection(null); setMoreOpen(false); window.getSelection()?.removeAllRanges();
  }
  async function selectChatSession(session: ChatSession) {
    if (!docsRef.current.some(doc => doc.path === session.documentPath)) {
      const result=await doraread.reopen(session.documentPath);accept(result,session.documentPath);
      if (!docsRef.current.some(doc => doc.path === session.documentPath)) throw new Error('会话对应的文档暂时无法打开');
    }
    setActivePath(session.documentPath);
    setChatSessionRequests(old=>({...old,[session.documentPath]:{id:session.id,nonce:Date.now()}}));showAI();
  }
  async function quoteComment(thread: Thread, message?: Message) {
    if(!document)return;
    const citation:CommentCitation={threadId:thread.id,messageId:message?.id,author:message?.author||'旁注讨论',text:message?message.text:thread.messages.map(item=>item.author+'：'+item.text).join('\n\n')};
    if(new TextEncoder().encode(citation.text).length>64000){notify('讨论较长，请从消息菜单中引用单条消息');return;}
    try { await Promise.all([...writesRef.current]); } catch { notify('旁注尚未同步，请连接恢复后再引用'); return; }
    setChatReferences(old=>({...old,[document.path]:{anchor:thread.anchor,scope:'selection',version:document.version,nonce:Date.now(),commentCitation:citation}}));if(activeRef.current===document.path)showAI();setSelection(null);window.getSelection()?.removeAllRanges();
  }
  function locateComment(citation:CommentCitation,path:string) {
    const thread=docsRef.current.find(doc=>doc.path===path)?.state.comments.find(thread=>thread.id===citation.threadId);
    if(thread)chooseThread(thread);else notify('原旁注已删除，引用快照仍保留在会话中');
  }
  async function saveAIComment(result: AIResult, context = aiContext, commentId = aiCommentIdRef.current) {
    if (!context) return;
    const doc = docsRef.current.find(value => value.path === context.path);
    if (!doc) throw new Error('请先打开对应的文档');
    const id = commentId, now = Date.now();
    const previous = doc.state.comments.find(thread => thread.id === id);
    const thread: Thread = {
      id, anchor: context.anchor, resolved: false, createdAt: previous?.createdAt || now,
      messages: [
        { id: id + '-question', author: prefs.author.trim() || '我', text: result.question, createdAt: previous?.createdAt || now },
        { id: id + '-answer', author: 'OpenAI · ' + result.model, text: result.answer + (result.complete ? '' : '\n\n（回答尚未完成）'), createdAt: now },
      ],
    };
    const state = { ...doc.state, comments: [...doc.state.comments.filter(value => value.id !== id), thread] };
    commitDocs(docsRef.current.map(value => value.path === doc.path ? { ...value, state } : value));
    await trackWrite(doraread.saveDocument(doc.path, state));
    setAIContext(null); setActiveThread(id); showComments(); notify('问答已保存为旁注，并同步到云端');
  }
  async function appendAIAnswer(result: AIResult) {
    if (!aiContext) return;
    const doc = docsRef.current.find(value => value.path === aiContext.path);
    if (!doc || doc.readonly) throw new Error('这份文档无法修改，可以将回答保存为旁注');
    if (doc.version !== aiContext.version) throw new Error('原文已更新，请重新选择文字后补充');
    const source = buffersRef.current[doc.path] ?? doc.content;
    const quote = aiContext.anchor.quote.split('\n').map(line => '> ' + line).join('\n');
    const supplement = `\n\n## 阅读补充\n\n${quote}\n\n**提问：** ${result.question}\n\n${result.answer}${result.complete ? '' : '\n\n（回答尚未完成）'}\n`;
    editBuffer(doc.path, doc.version, source.trimEnd() + supplement);
    setAIContext(null); setMobilePanel(null); setSource(true);
    notify('回答已加入文末的源文草稿，检查并保存后同步');
  }
  async function applyAISupplement(preview: SupplementPreview) {
    const doc = docsRef.current.find(value => value.path === preview.path);
    if (!doc || doc.readonly) throw new Error('这份文档无法修改，请创建副本后再补充');
    if (doc.version !== preview.version) throw new Error('原文已更新，请关闭提问窗口后重新整理');
    if (buffersRef.current[doc.path] !== undefined && buffersRef.current[doc.path] !== doc.content) throw new Error('源文有未保存的修改，请先保存，避免覆盖草稿');
    const write = doraread.save(doc.path, preview.content, preview.version);
    await trackWrite(write);
    const saved = await write;
    commitDocs(docsRef.current.map(value => value.path === doc.path ? { ...saved, state: value.state } : value));
    delete draftVersionsRef.current[doc.path];
    const next = { ...buffersRef.current }; delete next[doc.path]; buffersRef.current = next; setBuffers(next);
    setExternalChanged(previous => ({ ...previous, [doc.path]: false }));
    setAIContext(null); setMobilePanel(null); setSource(false);
    setChatSupplement(null);
    notify('补充已保存，并同步到云端');
  }
  async function applyDocumentEdit(preview: DocumentEditPreview) {
    const doc = docsRef.current.find(value => value.path === preview.path);
    const pending = pendingEdits[preview.path];
    if (!doc || doc.readonly) throw new Error('这份文档无法修改，请创建副本后再修改');
    if (doc.version !== preview.version) throw new Error('修改期间原文已更新，请重新发起修改');
    if (buffersRef.current[doc.path] !== undefined && buffersRef.current[doc.path] !== doc.content) throw new Error('源文有未保存的修改，请先保存，避免覆盖草稿');
    const write = doraread.save(doc.path, preview.content, preview.version);
    await trackWrite(write);
    const saved = await write;
    commitDocs(docsRef.current.map(value => value.path === doc.path ? { ...saved, state: value.state } : value));
    delete draftVersionsRef.current[doc.path];
    const next = { ...buffersRef.current };
    delete next[doc.path];
    buffersRef.current = next;
    setBuffers(next);
    setExternalChanged(previous => ({ ...previous, [doc.path]: false }));
    if (pending) saveAppliedEdit(pending);
    setPendingEdits(previous => {
      if (!(doc.path in previous)) return previous;
      const next = { ...previous };
      delete next[doc.path];
      return next;
    });
    setSource(false);
    notify('文档修改已保存，并同步到云端');
  }
  function createComment(text: string) {
    if (!draft) return;
    const now = Date.now(), id = uid();
    updateDocument(state => ({ ...state, comments: [...state.comments, { id, anchor: draft, resolved: false, createdAt: now, messages: [{ id: uid(), text, author: prefs.author.trim() || '我', createdAt: now }] }] }));
    setDraft(null); setActiveThread(id); notify('旁注已添加');
  }
  function chooseThread(thread: Thread) {
    showComments(); setFocus(false); setDraft(null); setActiveThread(thread.id);
    if (!readerRef.current?.jump(thread.anchor)) notify('引文在当前文档中无法定位，评论仍然保留');
  }
  function addBookmark(anchor?: Anchor) {
    const found = anchor || readerRef.current?.capture()?.anchor || readerRef.current?.currentAnchor();
    if (!found) { notify('打开文档后即可添加书签'); return; }
    const existing = document?.state.bookmarks.find(b => b.anchor.quote === found.quote && b.anchor.start === found.start);
    if (existing) { notify('这段文字已经有书签'); return; }
    updateDocument(state => ({ ...state, bookmarks: [...state.bookmarks, { id: uid(), anchor: found, createdAt: Date.now() }] }));
    setSelection(null); window.getSelection()?.removeAllRanges(); notify('书签已保存');
  }
  function addHighlight(anchor?: Anchor) {
    const found = anchor || readerRef.current?.capture()?.anchor || selection?.anchor;
    if (!found || source) { notify('先选中正文中的一段文字，再添加高亮'); return; }
    const existing = (document?.state.highlights || []).find(h => h.anchor.quote === found.quote && h.anchor.start === found.start);
    if (existing) { notify('这段文字已经高亮'); setSelection(null); window.getSelection()?.removeAllRanges(); return; }
    updateDocument(state => ({ ...state, highlights: [...(state.highlights || []), { id: uid(), anchor: found, createdAt: Date.now() }] }));
    setSelection(null); window.getSelection()?.removeAllRanges(); notify('已高亮选中内容');
  }
  function deleteHighlight(id: string) {
    updateDocument(state => ({ ...state, highlights: (state.highlights || []).filter(h => h.id !== id) }));
    notify('已取消高亮');
  }
  async function saveFile(path = activePath): Promise<boolean> {
    const doc = docsRef.current.find(d => d.path === path);
    if (!doc) return true;
    const content = buffersRef.current[doc.path] ?? doc.content;
    if (content === doc.content) return true;
    try {
      const saved = await doraread.save(doc.path, content, isCloud ? draftVersionsRef.current[doc.path] || 'unknown-draft-version' : doc.version);
      commitDocs(docsRef.current.map(d => d.path === doc.path ? { ...saved, state: d.state } : d));
      delete draftVersionsRef.current[doc.path];
      setBuffers(previous => { const next = { ...previous }; delete next[doc.path]; return next; });
      setExternalChanged(prev => ({ ...prev, [doc.path]: false })); notify('文件已保存'); return true;
    } catch (e) { report(e); return false; }
  }
  function editBuffer(path: string, version: string, content: string) {
    if (!draftVersionsRef.current[path]) draftVersionsRef.current[path] = version;
    const next = { ...buffersRef.current, [path]: content }; buffersRef.current = next; setBuffers(next);
  }
  async function saveAs() {
    if (!document) return;
    if (document.kind==='pdf') { await openParsedPDF(); return; }
    try {
      const result = await doraread.saveAs(document.path, buffers[document.path] ?? document.content);
      if (result) { accept({ files: [result.document], errors: [], recents: result.recents }); notify('副本已保存'); }
    } catch (e) { report(e); }
  }
  async function flushMetadata() {
    await Promise.allSettled([...writesRef.current]);
    await Promise.all(docsRef.current.map(d => doraread.saveDocument(d.path, d.state)));
    await doraread.saveSession({ paths: docsRef.current.map(d => d.path), active: activeRef.current });
  }
  async function doPending(action: PendingAction, save: boolean) {
    try {
      if (save) {
        const toSave = action.kind === 'quit' ? docsRef.current.filter(d => buffersRef.current[d.path] !== undefined && buffersRef.current[d.path] !== d.content) : docsRef.current.filter(d => d.path === action.path);
        for (const doc of toSave) if (!await saveFile(doc.path)) return;
      }
      if (action.kind === 'quit') { await flushMetadata(); await doraread.closeReady(); }
      else if (action.kind === 'reload') {
        const file = await doraread.refresh(action.path);
        delete draftVersionsRef.current[action.path];
        commitDocs(docsRef.current.map(d => d.path === action.path ? { ...file, state: d.state } : d));
        setBuffers(prev => ({ ...prev, [action.path]: file.content })); setExternalChanged(prev => ({ ...prev, [action.path]: false }));
      } else {
        const oldIndex = docsRef.current.findIndex(d => d.path === action.path);
        const next = docsRef.current.filter(d => d.path !== action.path);
        commitDocs(next);
        if (activePath === action.path) setActivePath(next[Math.min(oldIndex, next.length - 1)]?.path || null);
        setBuffers(prev => { const copy = { ...prev }; delete copy[action.path]; return copy; });
      }
      setPending(null);
    } catch (e) { report(e); }
  }
  function requestAction(action: PendingAction) {
    const hasDirty = action.kind === 'quit' ? docsRef.current.some(d => buffersRef.current[d.path] !== undefined && buffersRef.current[d.path] !== d.content) : docsRef.current.some(d => d.path === action.path && buffersRef.current[d.path] !== undefined && buffersRef.current[d.path] !== d.content);
    if (hasDirty) setPending(action); else void doPending(action, false);
  }
  async function exportDocument(format: 'pdf' | 'html' | 'annotations' | 'print') {
    if (!document || busy) return;
    if (dirty && format !== 'annotations') { notify('先保存源文修改，再导出最新内容'); return; }
    setBusy(true); setMoreOpen(false);
    try {
      await flushMetadata();
      const originalPDF = document.kind === 'pdf' && format === 'pdf';
      const html = format === 'annotations' || originalPDF ? undefined : await readerRef.current?.exportHTML();
      if (format !== 'annotations' && !originalPDF && !html) { notify('请切换到阅读视图后再导出'); return; }
      const result = await doraread.exportFile({ path: document.path, format, html, css: exportStyle });
      if (result) notify(format === 'print' ? '已发送到打印机' : '导出完成：' + result);
    } catch (e) { report(e); } finally { setBusy(false); }
  }
  async function openParsedPDF() {
    if (!document) return;
    try {
      if (isCloud) {
        const result = await request<{document: ReaderDocument; recents: Recent[]}>(`/api/documents/${document.path.slice(6)}/parsed`, 'POST');
        accept({files: [result.document], recents: result.recents, errors: []});
      } else {
        const text = readerRef.current?.exportText?.();
        if (!text?.trim()) {notify('当前 PDF 尚无可提取文字');return;}
        const result = await doraread.saveAs(document.path, '# ' + document.name.replace(/\.pdf$/i, '') + '\n\n' + text.replace(/\[第 (\d+) 页\]/g, '## 第 $1 页'));
        if (result) accept({files: [result.document], recents: result.recents, errors: []});
      }
    } catch (error) {report(error);}
  }
  async function importAnnotations() {
    if (!document) return;
    setMoreOpen(false);
    try {
      await flushMetadata();
      const state = await doraread.importAnnotations(document.path);
      if (state) { commitDocs(docsRef.current.map(d => d.path === document.path ? { ...d, state } : d)); notify('批注已导入'); }
    } catch (e) { report(e); }
  }
  async function onLink(href: string) {
    if (!document) return;
    try {
      if (/^(https?:|mailto:|\/\/)/i.test(href)) await doraread.external(href.startsWith('//') ? 'https:' + href : href);
      else { nextHeadingRef.current = href.includes('#') ? decodeURIComponent(href.split('#')[1]) : null; accept(await doraread.relative(document.path, href)); }
    } catch (e) { report(e); }
  }
  const onHeadings = useCallback((value: Heading[]) => {
    setHeadings(value);
    if (nextHeadingRef.current) { const id = nextHeadingRef.current; nextHeadingRef.current = null; setTimeout(() => readerRef.current?.scrollToHeading(id), 70); }
  }, []);
  const onMissing = useCallback((ids: string[]) => setMissing(prev => prev.join() === ids.join() ? prev : ids), []);
  const onSearchCount = useCallback((count: number) => { setMatchCount(count); setMatchIndex(index => Math.min(index, Math.max(0, count - 1))); }, []);
  function nextMatch(delta: number) { setMatchIndex(index => matchCount ? (index + delta + matchCount) % matchCount : 0); }

  commandRef.current = command => {
    switch (command) {
      case 'open': void open(); break;
      case 'new-document': beginCreate(); break;
      case 'guide': void guide(); break;
      case 'settings': setSettingsOpen(value => !value); break;
      case 'shortcuts': setShortcutsOpen(value => !value); break;
      case 'find': if(libraryOpen){globalThis.document.querySelector<HTMLInputElement>('[aria-label="搜索全部文档"]')?.focus();break;}setFindOpen(true); requestAnimationFrame(() => searchRef.current?.focus()); break;
      case 'comment': beginComment(); break;
      case 'comments': toggleComments(); break;
      case 'sidebar': toggleSidebar(); break;
      case 'focus': setFocus(value => !value); break;
      case 'source': if(document?.kind==='pdf')void openParsedPDF();else setSource(value => !value); break;
      case 'save': void saveFile(); break;
      case 'save-as': void saveAs(); break;
      case 'close-tab': if (activePath) requestAction({ kind: 'close-tab', path: activePath }); break;
      case 'before-close': requestAction({ kind: 'quit' }); break;
      case 'export-pdf': void exportDocument('pdf'); break;
      case 'export-html': void exportDocument('html'); break;
      case 'export-annotations': void exportDocument('annotations'); break;
      case 'import-annotations': void importAnnotations(); break;
      case 'print': void exportDocument('print'); break;
      case 'zoom-in': if(document?.kind==='pdf'){readerRef.current?.zoom?.(1);break;}changePrefs({ fontSize: Math.min(26, prefs.fontSize + 1) }); break;
      case 'zoom-out': if(document?.kind==='pdf'){readerRef.current?.zoom?.(-1);break;}changePrefs({ fontSize: Math.max(13, prefs.fontSize - 1) }); break;
      case 'zoom-reset': if(document?.kind==='pdf'){readerRef.current?.zoom?.(0);break;}changePrefs({ fontSize: 17 }); break;
    }
  };

  const blockingModal=!!(aiContext||settingsOpen||createOpen||skillsOpen||shortcutsOpen||pending||chatSupplement||pdfPassword||mcpOpen);
  function overAIInput(event: {clientX:number;clientY:number}) {
    if(!isCloud||!commentsVisible||rightMode!=='ai')return false;
    const panel=globalThis.document.querySelector('.comments-panel.right-panel-ai:not([hidden])');if(!panel)return false;
    const rect=panel.getBoundingClientRect();return event.clientX>=rect.left&&event.clientX<=rect.right&&event.clientY>=rect.top&&event.clientY<=rect.bottom;
  }
  const chatSidebar = isCloud ? docs.length ? docs.map(chatDoc => <div key={chatDoc.path} className="chat-document-session" hidden={chatDoc.path !== activePath}>
    <AIChat
      document={chatDoc}
      active={commentsVisible && rightMode === 'ai' && chatDoc.path === activePath}
      dirty={buffers[chatDoc.path] !== undefined && buffers[chatDoc.path] !== chatDoc.content}
      skillsRevision={skillsRevision} mcpRevision={mcpRevision} onManageMCP={() => setMCPOpen(true)}
      reference={chatReferences[chatDoc.path]}
      sessionRequest={chatSessionRequests[chatDoc.path]}
      onSelectSession={selectChatSession}
      onLocateComment={citation => locateComment(citation, chatDoc.path)}
      onCurrentAnchor={() => readerRef.current?.currentAnchor() || null}
      onManageSkills={() => setSkillsOpen(true)}
      onExpand={context => { aiCommentIdRef.current = uid(); setAIContext(context); if (compact) setMobilePanel(null); }}
      onSupplement={turn => setChatSupplement({ ...turn, context: { ...turn.context, version: chatDoc.version, sessionId: turn.sessionId } })}
      pendingEdit={pendingEdits[chatDoc.path]}
      onEditProposal={value => { setSource(false); setPendingEdits(previous => ({ ...previous, [value.path]: value })); }}
      onApplyEdit={async () => { const pending = pendingEdits[chatDoc.path]; if (!pending) throw new Error('修改提案已失效，请重新生成'); await applyDocumentEdit(pending.preview); }}
      onDiscardEdit={() => setPendingEdits(previous => { const next = { ...previous }; delete next[chatDoc.path]; return next; })}
      onComment={turn => saveAIComment({ question: turn.question, answer: turn.answer, model: turn.model, complete: turn.status === 'done' }, turn.context, 'chat-' + turn.id)}
      onLocate={anchor => { if (compact) setMobilePanel(null); if (!readerRef.current?.jump(anchor)) notify('引文在当前文档中无法定位，对话仍然保留'); }}
    />
  </div>) : <div className="chat-empty"><Sparkles size={26}/><h3>打开文档，开始对话</h3><button className="subtle-button" onClick={() => void open()}>打开 Markdown 文件</button></div> : undefined;

  const CurrentReader = document?.kind === 'pdf' ? PDFReader : Reader;
  return <div className={`app-shell ${focus ? 'focus-mode' : ''}`} onDragOver={e => { e.preventDefault(); if(overAIInput(e)){setDragging(false);return;} if (e.dataTransfer.types.includes('Files')) setDragging(true); }} onDragLeave={e => { if (!e.currentTarget.contains(e.relatedTarget as Node)) setDragging(false); }} onDrop={e => { e.preventDefault(); setDragging(false); if(overAIInput(e)){window.dispatchEvent(new CustomEvent('doraread-chat-files',{detail:{path:activePath,files:[...e.dataTransfer.files]}}));return;} if (!isDesktop && doraread.openBrowserFiles) { void doraread.openBrowserFiles([...e.dataTransfer.files]).then(result => accept(result)).catch(report); return; } const paths = [...e.dataTransfer.files].map(file => doraread.pathForFile(file)).filter(Boolean); if (paths.length) void doraread.openPaths(paths).then(result => accept(result)).catch(report); }}>
    <header className="titlebar" inert={blockingModal} aria-hidden={blockingModal || undefined}><div className="brand"><Logo size={25}/><span>DoraRead</span></div><div className="titlebar-main"><div className="titlebar-start"><IconButton label={`显示或隐藏侧栏 ${modifierKey}\\`} className={sidebarVisible ? 'is-active' : ''} aria-expanded={sidebarVisible} aria-controls="file-navigation" onClick={toggleSidebar}><PanelLeft size={18}/></IconButton><span className="toolbar-separator"/><span className="file-breadcrumb"><FolderOpen size={14}/><span>我的书库</span>{libraryOpen ? <><span className="breadcrumb-slash">/</span><span className="breadcrumb-current">全部文档</span></> : document && <><span className="breadcrumb-slash">/</span><span className="breadcrumb-current">{document.name}</span></>}</span></div><div className="toolbar-actions"><IconButton label={`查找正文 ${modifierKey}F`} onClick={() => libraryOpen ? globalThis.document.querySelector<HTMLInputElement>('[aria-label="搜索全部文档"]')?.focus() : setFindOpen(value => !value)} className={findOpen ? 'is-active' : ''}><Search size={17}/></IconButton><IconButton label={`阅读设置 ${modifierKey},`} onClick={() => setSettingsOpen(true)}><span className="type-icon">Aa</span></IconButton><IconButton label="添加书签" onClick={() => addBookmark()} disabled={!document || source || libraryOpen}><Bookmark size={17}/></IconButton><IconButton label={`专注阅读 ${modifierKey}⇧F`} onClick={() => setFocus(value => !value)} className={focus ? 'is-active' : ''}><Focus size={17}/></IconButton><span className="toolbar-separator"/>{isCloud && <IconButton label="AI 对话" disabled={!document || libraryOpen} className={commentsVisible && rightMode === 'ai' ? 'is-active' : ''} onClick={toggleAI}><Sparkles size={17}/></IconButton>}<button className={`comments-toggle ${commentsVisible && rightMode === 'comments' ? 'active' : ''}`} aria-expanded={commentsVisible} aria-controls="comments-panel" onClick={toggleComments}><MessageSquare size={15}/><span>旁注</span>{!!document?.state.comments.length && <span className="toolbar-count">{document.state.comments.length}</span>}</button><div className="more-menu-wrap"><IconButton ref={moreAnchorRef} label="更多操作" aria-haspopup="menu" aria-expanded={moreOpen} onClick={() => setMoreOpen(value => !value)}>{busy ? <Loader2 size={18} className="spin"/> : <Ellipsis size={19}/>}</IconButton><FloatingMenu open={moreOpen} anchorRef={moreAnchorRef} onClose={() => setMoreOpen(false)} label="更多操作" className="more-menu"><div className="menu-label">文档</div>{isCloud && <button disabled={!document || libraryOpen} onClick={beginDocumentAsk}><Sparkles size={15}/>对全文提问</button>}<button onClick={() => { if(document?.kind==='pdf')void openParsedPDF();else setSource(value => !value); setMoreOpen(false); }} disabled={!document || libraryOpen}><Code2 size={15}/>{document?.kind==='pdf' ? '打开可编辑解析稿' : source ? '返回阅读' : '查看 / 编辑源文'}<kbd>{modifierKey} E</kbd></button><button disabled={!document || libraryOpen} onClick={() => { void saveAs(); setMoreOpen(false); }}><Save size={15}/>{document?.kind==='pdf' ? '打开可编辑解析稿' : isCloud ? '创建云端副本' : '另存为…'}</button><button disabled={!document || libraryOpen} onClick={() => { if (document?.kind==='pdf' && isCloud) void exportDocument('pdf'); else if (document) void doraread.reveal(document.path).catch(report); setMoreOpen(false); }}><FolderOpen size={15}/>{isCloud ? document?.kind==='pdf' ? '下载 PDF 原件' : '下载 Markdown' : isWindows ? '在文件资源管理器中显示' : '在 Finder 中显示'}</button><hr/><div className="menu-label">导出与分享</div><button disabled={!document || libraryOpen || busy} onClick={() => void exportDocument('pdf')}><Download size={15}/>导出 PDF<kbd>{modifierKey} ⇧ E</kbd></button><button disabled={!document || libraryOpen || busy} onClick={() => void exportDocument('html')}><FileCode2 size={15}/>导出 HTML</button><button disabled={!document || libraryOpen || busy} onClick={() => void exportDocument('print')}><Printer size={15}/>打印文档<kbd>{modifierKey} P</kbd></button><hr/><button disabled={!document || libraryOpen || busy} onClick={() => void exportDocument('annotations')}><MessageSquare size={15}/>导出批注</button><button disabled={!document || libraryOpen || busy} onClick={() => void importAnnotations()}><Upload size={15}/>导入批注</button><hr/><button onClick={() => { setShortcutsOpen(true); setMoreOpen(false); }}><Keyboard size={15}/>键盘快捷键<kbd>{modifierKey} /</kbd></button></FloatingMenu></div></div></div></header>
    {isDesktop && isWindows && <div className="window-controls" role="group" aria-label="窗口控制"><button type="button" aria-label="最小化" title="最小化" onClick={() => controlWindow('minimize')}><Minus size={15}/></button><button type="button" aria-label="最大化或还原" title="最大化或还原" onClick={() => controlWindow('maximize')}><Square size={12}/></button><button type="button" className="window-close" aria-label="关闭 DoraRead" title="关闭" onClick={() => controlWindow('close')}><X size={16}/></button></div>}
    <div className="workspace" inert={blockingModal} aria-hidden={blockingModal || undefined}>
      {compact && mobilePanel && <button className="mobile-panel-backdrop" aria-label="关闭阅读面板" tabIndex={-1} onClick={() => setMobilePanel(null)}/>}
      {(compact || sidebarVisible) && <Sidebar libraryActive={libraryOpen} onLibrary={() => { setLibraryOpen(true); setMobilePanel(null); setFindOpen(false); }} hidden={!sidebarVisible} mobileSection={compact ? mobilePanel === 'outline' ? 'outline' : 'library' : undefined} onClose={() => setMobilePanel(null)} recents={recents} document={document} headings={headings} activeHeading={activeHeading} onOpen={() => void open()} onCreate={beginCreate} onRecent={path => void openRecent(path)} onPin={path => void doraread.pinRecent(path).then(setRecents).catch(report)} onRemove={path => void doraread.removeRecent(path).then(setRecents).catch(report)} onHeading={id => { if (compact) { setMobilePanel(null); requestAnimationFrame(() => readerRef.current?.scrollToHeading(id)); } else readerRef.current?.scrollToHeading(id); }} onBookmark={anchor => { if (!readerRef.current?.jump(anchor)) notify('这枚书签的引文已无法定位'); if (compact) setMobilePanel(null); }} onDeleteBookmark={bookmark => updateDocument(state => ({ ...state, bookmarks: state.bookmarks.filter(b => b.id !== bookmark.id) }))} onSettings={() => setSettingsOpen(true)} onGuide={() => void guide()}/>}
      <main className="main-panel" inert={compact && mobilePanel !== null}>
        <div className="tabbar"><div className="tabs" role="tablist" aria-label="打开的文件">{libraryOpen && <button role="tab" aria-selected="true" className="library-view-tab">我的书库</button>}{docs.map(doc => <div key={doc.path} className={`document-tab ${!libraryOpen && doc.path === activePath ? 'active' : ''}`}><button role="tab" aria-selected={!libraryOpen && doc.path === activePath} onClick={() => {setLibraryOpen(false);setActivePath(doc.path);}} title={doc.path}><FileText size={14}/><span>{doc.name}</span>{buffers[doc.path] !== undefined && buffers[doc.path] !== doc.content && <span className="dirty-dot"/>}</button><button aria-label={`关闭 ${doc.name}`} className="tab-close" onClick={() => requestAction({ kind: 'close-tab', path: doc.path })}><X size={12}/></button></div>)}</div><IconButton label="打开文件" onClick={() => void open()}><Plus size={15}/></IconButton>{document && !libraryOpen && <div className="view-switch"><button className={!source ? 'active' : ''} onClick={() => setSource(false)} title="阅读视图"><BookOpen size={13}/></button><button className={source ? 'active' : ''} onClick={() => document.kind === 'pdf' ? void openParsedPDF() : setSource(true)} title={document.kind === 'pdf' ? '打开可编辑解析稿' : '源文视图'}><Code2 size={14}/></button></div>}</div>
        {findOpen && <div className="find-bar"><Search size={15}/><input ref={searchRef} aria-label="在正文中查找" value={query} onChange={e => { setQuery(e.target.value); setMatchIndex(0); }} placeholder="在正文中查找…" onKeyDown={e => { if (e.key === 'Enter') { e.preventDefault(); nextMatch(e.shiftKey ? -1 : 1); } }}/><button className={`case-button ${caseSensitive ? 'active' : ''}`} title="区分大小写" aria-label="区分大小写" aria-pressed={caseSensitive} onClick={() => setCaseSensitive(value => !value)}>Aa</button><span className={`match-count ${query && !matchCount ? 'no-matches' : ''}`}>{query ? matchCount ? `${matchIndex + 1} / ${matchCount}` : '无结果' : '输入关键词'}</span><IconButton label="上一个匹配项" disabled={!matchCount} onClick={() => nextMatch(-1)}><ArrowUp size={14}/></IconButton><IconButton label="下一个匹配项" disabled={!matchCount} onClick={() => nextMatch(1)}><ArrowDown size={14}/></IconButton><IconButton label="关闭查找" onClick={() => { setFindOpen(false); setQuery(''); }}><X size={15}/></IconButton></div>}
        {document && externalChanged[document.path] && <div className="external-change"><RotateCcw size={14}/><span>文件已在外部变更或被移动，当前修改已保留。</span><button onClick={() => requestAction({ kind: 'reload', path: document.path })}>重新载入</button><button onClick={() => void saveAs()}>另存为</button></div>}
        {libraryOpen ? <Library onOpen={() => void open()} onCreate={beginCreate} onRead={path => void openRecent(path)}/> : document ? <>
          {document.originPdf && <div className="pdf-origin-link"><span>PDF 可编辑解析稿 · 修改仅保存在此文档中</span><button type="button" onClick={() => void openRecent(document.originPdf!)}>查看 PDF 原件</button></div>}{source && <div className="source-heading"><span><Code2 size={14}/>Markdown 源文<span className="tiny-badge">UTF-8</span>{document.readonly && <span>使用指南只读</span>}</span><div>{dirty && <span className="unsaved-label">有未保存的修改</span>}<button className="subtle-button" onClick={() => void saveFile()} disabled={!dirty || document.readonly}><Save size={13}/>保存</button></div></div>}
          <div className={`reader-container ${source ? 'reader-hidden' : ''}`}><CurrentReader compact={compact} key={document.path} ref={readerRef} document={document} preview={pendingEdit?.preview} prefs={prefs} dark={dark} activeThread={activeThread} draft={draft} query={findOpen ? query : ''} caseSensitive={caseSensitive} matchIndex={matchIndex} onHeadings={onHeadings} onActiveHeading={setActiveHeading} onSelection={setSelection} selection={selection} onComment={beginComment} onAsk={beginAsk} onBookmark={addBookmark} onHighlight={addHighlight} onDeleteHighlight={deleteHighlight} onThread={chooseThread} onMissing={onMissing} onSearchCount={onSearchCount} onScroll={ratio => { if (Math.abs(document.state.scroll - ratio) > .0001) updateDocument(state => ({ ...state, scroll: ratio })); }} onLink={href => void onLink(href)} onToast={notify} onParsed={() => void openParsedPDF()} onPDFState={(value, ratio) => updateDocument(state => ({ ...state, pdf: value, scroll: ratio }))}/></div>
          {source && <textarea className="source-editor" aria-label="Markdown 源文" spellCheck={false} readOnly={document.readonly} value={buffers[document.path] ?? document.content} onChange={e => editBuffer(document.path, document.version, e.target.value)} onKeyDown={e => { if (e.key === 'Tab' && !document.readonly) { e.preventDefault(); const field = e.currentTarget, start = field.selectionStart, end = field.selectionEnd, value = field.value.slice(0, start) + '  ' + field.value.slice(end); editBuffer(document.path, document.version, value); requestAnimationFrame(() => field.setSelectionRange(start + 2, start + 2)); } }}/>}
          {pendingEdit && <div className="edit-review-bar edit-review-float" role="status">
            <span><Sparkles size={14}/><strong>AI 修改待确认</strong> · {pendingEdit.preview.edits} 处 · <span className="diff-stat added">+{pendingEdit.preview.stats.added}</span> <span className="diff-stat removed">−{pendingEdit.preview.stats.removed}</span><small>{pendingEdit.preview.summary}</small></span>
            <div>
              <button type="button" className="subtle-button" onClick={() => setPendingEdits(previous => { const next = { ...previous }; delete next[document.path]; return next; })}>撤销</button>
              <button type="button" className="primary-button compact" disabled={document.readonly} onClick={() => void applyDocumentEdit(pendingEdit.preview).catch(error => notify(errorText(error)))}>确认写入</button>
            </div>
          </div>}
        </> : <div className="welcome-empty"><div className="welcome-symbol"><Logo size={56}/></div><span className="document-label">A LITTLE SPACE TO THINK</span><h1>翻开一页，慢慢读。</h1><p>打开一份 Markdown，或从空白页开始记录。</p><div className="welcome-actions"><button className="primary-button" onClick={() => void open()}><FolderOpen size={16}/>打开 Markdown 文件<kbd>{modifierKey} O</kbd></button><button className="subtle-button" onClick={beginCreate}><FilePlus2 size={15}/>新建文档</button></div><button className="welcome-guide" onClick={() => void guide()}>先逛逛使用指南<ArrowUpRight size={13}/></button><span className="drop-hint">也可以把文件拖到这里</span></div>}
        {focus && <button className="exit-focus" onClick={() => setFocus(false)}><Maximize2 size={13}/>退出专注<span>Esc</span></button>}
      </main>
      {(isCloud || compact || commentsVisible) && <Comments onQuote={isCloud ? quoteComment : undefined} mode={isCloud ? rightMode : 'comments'} onMode={isCloud ? setRightMode : undefined} ai={chatSidebar} mobile={compact} hidden={!commentsVisible} onLocate={compact ? thread => { setActiveThread(thread.id); setMobilePanel(null); if (!readerRef.current?.jump(thread.anchor)) notify('引文在当前文档中无法定位，评论仍然保留'); } : undefined} threads={document?.state.comments || []} active={activeThread} draft={draft} author={prefs.author || '我'} missing={missing} onClose={closeComments} onCancel={() => setDraft(null)} onCreate={createComment} onSelect={chooseThread} onRequestSelection={() => beginComment()} onReply={(id, text) => updateDocument(state => ({ ...state, comments: state.comments.map(t => t.id === id ? { ...t, messages: [...t.messages, { id: uid(), text, author: prefs.author.trim() || '我', createdAt: Date.now() }] } : t) }))} onResolve={id => { updateDocument(state => ({ ...state, comments: state.comments.map(t => t.id === id ? { ...t, resolved: !t.resolved } : t) })); setActiveThread(null); }} onDelete={(id, messageId) => { updateDocument(state => ({ ...state, comments: messageId ? state.comments.map(t => t.id === id ? { ...t, messages: t.messages.filter(m => m.id !== messageId) } : t) : state.comments.filter(t => t.id !== id) })); if (!messageId) setActiveThread(null); }} onEdit={(id, messageId, text) => updateDocument(state => ({ ...state, comments: state.comments.map(t => t.id === id ? { ...t, messages: t.messages.map(m => m.id === messageId ? { ...m, text, editedAt: Date.now() } : m) } : t) }))}/>}
    </div>
    <footer className="statusbar" inert={blockingModal} aria-hidden={blockingModal || undefined}><div><span className={`status-dot ${saveState}`}/><span>{saveState === 'saving' ? (isCloud ? '正在同步到云端' : '正在保存') : saveState === 'error' ? '保存失败' : isCloud ? '云端已保存' : '本地已保存'}</span>{document && !libraryOpen && <><span className="status-separator"/>{document.kind === 'pdf' ? 'PDF' : 'Markdown'}<span className="status-separator"/>{document.kind === 'pdf' ? `${document.pdf?.pages.length || '—'} 页` : 'UTF-8'}</>}</div><div>{document && !libraryOpen && <><span className="reading-percentage">{Math.round(document.state.scroll * 100)}%</span><div className="progress-track"><span style={{ width: `${document.state.scroll * 100}%` }}/></div><span className="status-separator"/></>}<button onClick={() => changePrefs({ theme: dark ? 'light' : 'dark' })} title={dark ? '切换浅色主题' : '切换深色主题'}>{dark ? <Moon size={12}/> : <Sun size={12}/>}<span>{dark ? '夜读' : prefs.theme === 'sepia' ? '暖纸' : '晨光'}</span></button><button onClick={() => setShortcutsOpen(true)} title="键盘快捷键"><Keyboard size={13}/></button></div></footer>
    {compact && <nav className="mobile-navigation" aria-label="阅读导航" inert={blockingModal} aria-hidden={blockingModal || undefined}>
      <button aria-label="书库" aria-pressed={mobilePanel === 'library'} onClick={() => setMobilePanel(mobilePanel === 'library' ? null : 'library')}><FolderOpen size={21}/><span>书库</span></button>
      <button aria-label="目录" aria-pressed={mobilePanel === 'outline'} onClick={() => setMobilePanel(mobilePanel === 'outline' ? null : 'outline')}><List size={21}/><span>目录</span></button>
      <button aria-label="阅读" aria-pressed={!mobilePanel && !settingsOpen && !libraryOpen} onClick={() => {setLibraryOpen(false); setMobilePanel(null); setSource(false); }}><BookOpen size={22}/><span>阅读</span></button>
      <button aria-label="旁注" aria-pressed={commentsVisible && rightMode === 'comments'} onClick={toggleComments}><span className="mobile-nav-icon"><MessageSquare size={21}/>{!!document?.state.comments.length && <small>{document.state.comments.length}</small>}</span><span>旁注</span></button>
      {isCloud && <button aria-label="AI 对话" aria-pressed={commentsVisible && rightMode === 'ai'} onClick={toggleAI}><Sparkles size={21}/><span>AI 对话</span></button>}
      <button aria-label="设置" aria-pressed={settingsOpen} onClick={() => setSettingsOpen(true)}><Settings2 size={21}/><span>设置</span></button>
    </nav>}
    {aiContext && <AskAI key={aiContext.path + aiContext.anchor.start + aiContext.scope} context={aiContext} readonly={docs.find(doc => doc.path === aiContext.path)?.readonly ?? true} dirty={!!docs.find(doc => doc.path === aiContext.path && buffers[doc.path] !== undefined && buffers[doc.path] !== doc.content)} onClose={() => setAIContext(null)} onComment={saveAIComment} onAppend={appendAIAnswer} onApply={applyAISupplement} onTurn={saveChatTurn}/>}
    {chatSupplement && <Modal title="结合全文整理补充" className="ai-modal" onClose={() => setChatSupplement(null)}><AISupplement key={chatSupplement.id} context={chatSupplement.context} result={{ turnId: chatSupplement.id, question: chatSupplement.question, answer: chatSupplement.answer, model: chatSupplement.model, complete: chatSupplement.status === 'done' }} skillIds={chatSupplement.skillIds} model={chatSupplement.model} dirty={!!docs.find(doc => doc.path === chatSupplement.context.path && buffers[doc.path] !== undefined && buffers[doc.path] !== doc.content)} onApply={applyAISupplement} onBusy={() => {}}/></Modal>}
    {pdfPassword && <Modal title="解锁 PDF" className="pdf-password-modal" onClose={() => {pdfPassword.resolve(null);setPDFPassword(null);}}><p className="modal-subtitle">{pdfPassword.name}{pdfPassword.incorrect ? '：密码不正确，请重新输入。' : '：请输入文件密码。密码仅用于当前读取。'}</p><form onSubmit={event => {event.preventDefault();pdfPassword.resolve(pdfPasswordValue);setPDFPassword(null);setPDFPasswordValue('');}}><input type="password" autoFocus aria-label="PDF 密码" autoComplete="off" value={pdfPasswordValue} onChange={event => setPDFPasswordValue(event.target.value)}/><div className="confirm-actions"><button type="button" className="subtle-button" onClick={() => {pdfPassword.resolve(null);setPDFPassword(null);}}>取消</button><span/><button type="submit" className="primary-button compact" disabled={!pdfPasswordValue}>打开 PDF</button></div></form></Modal>}
    {pdfProgress && <div className="pdf-import-progress" role="status"><Loader2 size={15} className="spin"/><span>正在解析 {pdfProgress.name} · {pdfProgress.page}/{pdfProgress.total} 页</span></div>}
    {settingsOpen && <Settings onMCP={isCloud ? () => {setSettingsOpen(false);setMCPOpen(true);} : undefined} prefs={prefs} onChange={changePrefs} onClose={() => setSettingsOpen(false)} onSkills={isCloud ? () => { setSettingsOpen(false); setSkillsOpen(true); } : undefined}/>}
    {createOpen && <CreateDocument onClose={() => setCreateOpen(false)} onCreated={createdDocument}/>}
    {mcpOpen && <Modal title="配置 AI MCP" className="ai-modal" onClose={() => setMCPOpen(false)}><MCPManager onChange={() => setMCPRevision(value => value + 1)}/></Modal>}
    {skillsOpen && <Modal title="配置 AI Skill" className="ai-modal" onClose={() => setSkillsOpen(false)}><SkillsPanel onChange={() => setSkillsRevision(value => value + 1)}/></Modal>}
    {shortcutsOpen && <Modal title="让阅读顺手一点" onClose={() => setShortcutsOpen(false)} className="shortcuts-modal"><p className="modal-subtitle">常用操作，抬手可达。</p>{[['新建文档', '⌘ N'], ['打开文件', '⌘ O'], ['查找正文', '⌘ F'], ['选中文字后评论', '⌘ ⇧ M'], ['专注阅读', '⌘ ⇧ F'], ['显示 / 隐藏侧栏', '⌘ \\'], ['显示 / 隐藏旁注', '⌘ ⇧ C'], ['查看 / 编辑源文', '⌘ E'], ['保存修改', '⌘ S'], ['另存为', '⌘ ⇧ S'], ['放大 / 缩小文字', '⌘ + / −'], ['恢复默认字号', '⌘ 0'], ['导出 PDF', '⌘ ⇧ E'], ['打印文档', '⌘ P'], ['阅读设置', '⌘ ,'], ['关闭标签页', '⌘ W']].map(([label, shortcut]) => <div className="shortcut-row" key={label}><span>{label}</span><kbd>{shortcut.replaceAll('⌘', modifierKey)}</kbd></div>)}<p className="shortcut-footnote">选中文字可添加书签、复制。评论中使用 {modifierKey} Enter 发送。</p></Modal>}
    {pending && <Modal title="保存源文修改？" onClose={() => setPending(null)} className="confirm-modal"><p>{pending.kind === 'quit' ? '有文件的源文尚未保存，是否保存后退出？' : `「${docs.find(d => d.path === pending.path)?.name || '文档'}」有尚未保存的修改。`}</p><p className="muted">评论和书签会继续保留。</p><div className="confirm-actions"><button onClick={() => void doPending(pending, false)} className="danger">放弃源文修改</button><span/><button className="subtle-button" onClick={() => setPending(null)}>取消</button><button className="primary-button compact" onClick={() => void doPending(pending, true)}>保存修改</button></div></Modal>}
    {toast && <div className="toast" role="status"><CheckCircle2 size={17}/><span>{toast.text}</span><button aria-label="关闭提示" onClick={() => setToast(null)}><X size={13}/></button></div>}
    {dragging && <div className="drop-overlay" onDragLeave={() => setDragging(false)}><div><FolderOpen size={46}/><h2>放下文件，开始阅读</h2><p>支持 .md、.markdown、.mdown、.mkd 和 .txt</p></div></div>}
    {!ready && <div className="loading-screen"><Logo size={42}/><span>正在翻开上次的书页…</span></div>}
  </div>;
}
