import { useLayoutEffect, useRef, useState } from 'react';
import { BookOpen, Bookmark, ChevronDown, FilePlus2, FileText, FolderOpen, List, MoreHorizontal, Pin, Plus, Search, Settings2, X } from 'lucide-react';
import type { Anchor, Bookmark as SavedBookmark, Heading, ReaderDocument, Recent } from '../types';
import { IconButton } from './UI';
import FloatingMenu from './FloatingMenu';
import { isCloud } from '../platform';
import { usePanelFocus } from '../lib/mobile';
import { modifierKey } from '../platform';

interface Props {
  recents: Recent[]; document?: ReaderDocument; headings: Heading[]; activeHeading: string;
  libraryActive?: boolean; onLibrary: () => void; onOpen: () => void; onCreate: () => void; onRecent: (path: string) => void; onPin: (path: string) => void;
  onRemove: (path: string) => void; onHeading: (id: string) => void; onBookmark: (anchor: Anchor) => void;
  onDeleteBookmark: (bookmark: SavedBookmark) => void; onSettings: () => void; onGuide: () => void;
  mobileSection?: 'library' | 'outline'; hidden?: boolean; onClose?: () => void;
}
export default function Sidebar(props: Props) {
  const panelRef = useRef<HTMLElement>(null);
  usePanelFocus(panelRef, !!props.mobileSection && !props.hidden, () => props.onClose?.());
  const [query, setQuery] = useState('');
  const [section, setSection] = useState<'outline' | 'bookmarks'>('outline');
  const [recentMenu, setRecentMenu] = useState<string | null>(null);
  const menuAnchorRef = useRef<HTMLButtonElement>(null);
  const outlineRef = useRef<HTMLDivElement>(null);
  useLayoutEffect(() => {
    const outline = outlineRef.current;
    if (!outline || props.hidden || section !== 'outline') return;
    const revealActiveHeading = () => {
      const active = outline.querySelector<HTMLElement>('.outline-item.active');
      if (!active || !outline.clientHeight) return;
      const container = outline.getBoundingClientRect(), item = active.getBoundingClientRect();
      const inset = 8;
      // Move only the outline's own scroller, preserving the document's reading position.
      if (item.top < container.top + inset) outline.scrollTop += item.top - container.top - inset;
      else if (item.bottom > container.bottom - inset) outline.scrollTop += item.bottom - container.bottom + inset;
    };
    revealActiveHeading();
    const resize = new ResizeObserver(revealActiveHeading); resize.observe(outline);
    return () => resize.disconnect();
  }, [props.activeHeading, props.headings, props.hidden, props.mobileSection, section]);
  const sorted = [...props.recents].sort((a, b) => Number(b.pinned) - Number(a.pinned) || b.openedAt - a.openedAt);
  const recents = sorted.filter(x => (x.name + x.title + x.path).toLowerCase().includes(query.toLowerCase()));
  const menuFile = recents.find(file => file.path === recentMenu);
  return <aside ref={panelRef} id="file-navigation" hidden={props.hidden} tabIndex={props.mobileSection ? -1 : undefined} role={props.mobileSection ? 'dialog' : undefined} aria-modal={props.mobileSection && !props.hidden ? true : undefined} className={`sidebar ${props.mobileSection ? `mobile-${props.mobileSection}` : ''}`} aria-label={props.mobileSection === 'outline' ? '目录与书签' : '文件与目录'}>
    {props.mobileSection && <div className="mobile-panel-heading"><h2>{props.mobileSection === 'outline' ? '目录与书签' : '我的书库'}</h2><IconButton label="关闭文件面板" onClick={props.onClose}><X size={20}/></IconButton></div>}
    <button type="button" className="library-heading" aria-label="查看所有文档" aria-pressed={!!props.libraryActive} onClick={props.onLibrary}><span><BookOpen size={16}/> 我的书库</span><span className="tiny-badge">{isCloud ? '云端' : '本地'}</span></button>
    <div className="library-file-actions">
      <button className="open-file-button new-document-button" onClick={props.onCreate}><FilePlus2 size={17}/><span>新建 Markdown 文档</span><kbd>{modifierKey} N</kbd></button>
      <button className="open-file-button" onClick={props.onOpen}><Plus size={17}/><span>打开 Markdown / PDF</span><kbd>{modifierKey} O</kbd></button>
    </div>
    <label className="library-search"><Search size={14}/><input value={query} onChange={e => setQuery(e.target.value)} placeholder="查找最近文件" aria-label="查找最近文件"/>{query && <button aria-label="清空文件搜索" onClick={() => setQuery('')}><X size={12}/></button>}</label>
    <div className="section-caption"><span>最近阅读</span><span>{props.recents.length.toString().padStart(2, '0')}</span></div>
    <div className="recent-files">
      {recents.map(file => <div key={file.path} className={`recent-file ${file.path === props.document?.path ? 'selected' : ''}`}>
        <button className="recent-file-main" onClick={() => props.onRecent(file.path)} title={file.path}><FileText size={16}/><span>{file.name.replace(/\.(md|markdown|mdown|mkd)$/i, '')}</span>{file.pinned && <Pin size={11}/>}</button>
        <button className="recent-more" aria-label={`管理 ${file.name}`} aria-haspopup="menu" aria-expanded={recentMenu === file.path} onClick={event => { menuAnchorRef.current = event.currentTarget; setRecentMenu(recentMenu === file.path ? null : file.path); }}><MoreHorizontal size={15}/></button>
      </div>)}
      {!recents.length && <div className="small-empty"><FolderOpen size={22}/><p>{query ? '没有匹配的文件' : '打开文件，开始阅读'}</p></div>}
    </div>
    <FloatingMenu open={!!menuFile} anchorRef={menuAnchorRef} onClose={() => setRecentMenu(null)} label="文件操作" className="recent-context">
      <button onClick={() => { if (menuFile) props.onPin(menuFile.path); }}><Pin size={13}/>{menuFile?.pinned ? '取消置顶' : '置顶文件'}</button>
      <button onClick={() => { if (menuFile) props.onRemove(menuFile.path); }}><X size={13}/>移出最近列表</button>
    </FloatingMenu>
    <div className="sidebar-divider"/>
    <div className="sidebar-section-tabs"><button className={section === 'outline' ? 'active' : ''} onClick={() => setSection('outline')}><List size={14}/>目录</button><button className={section === 'bookmarks' ? 'active' : ''} onClick={() => setSection('bookmarks')}><Bookmark size={14}/>书签{(props.document?.state.bookmarks.length || 0) > 0 && <span>{props.document?.state.bookmarks.length}</span>}</button></div>
    <div className="outline-scroll" ref={outlineRef}>
      {section === 'outline' ? <>
        {props.headings.map(heading => <button key={heading.id} className={`outline-item level-${heading.level} ${props.activeHeading === heading.id ? 'active' : ''}`} aria-current={props.activeHeading === heading.id ? 'location' : undefined} style={{ paddingLeft: 15 + Math.max(0, heading.level - 2) * 12 }} onClick={() => props.onHeading(heading.id)} title={heading.text}><span className="outline-dot"/><span>{heading.text}</span></button>)}
        {!props.headings.length && <p className="outline-empty">文档标题会显示在这里</p>}
      </> : <>
        {props.document?.state.bookmarks.map(bookmark => <div className="saved-bookmark" key={bookmark.id}><button onClick={() => props.onBookmark(bookmark.anchor)} title={bookmark.anchor.quote}><Bookmark size={13}/><span>{bookmark.anchor.quote}</span></button><IconButton label="删除书签" onClick={() => props.onDeleteBookmark(bookmark)}><X size={12}/></IconButton></div>)}
        {!props.document?.state.bookmarks.length && <div className="small-empty"><Bookmark size={23}/><p>为值得重读的段落<br/>留一枚书签</p></div>}
      </>}
    </div>
    <div className="sidebar-footer"><button onClick={props.onGuide}><span className="help-dot">?</span> 使用指南<ChevronDown size={12}/></button><IconButton label="阅读设置" onClick={props.onSettings}><Settings2 size={16}/></IconButton></div>
    <div className="local-note"><span/>{isCloud ? '文件与批注同步到你的 CVM' : '文件与批注保存在这台电脑'}</div>
  </aside>;
}
