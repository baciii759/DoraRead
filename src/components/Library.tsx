import { useEffect, useMemo, useState } from 'react';
import { ArrowDownWideNarrow, BookOpen, FilePlus2, FileText, Loader2, MessageSquare, Plus, Search, X } from 'lucide-react';
import type { LibraryDocument } from '../types';
import { doraread } from '../platform';
import { StyledSelect } from './UI';

export default function Library({ onOpen, onCreate, onRead }: { onOpen: () => void; onCreate: () => void; onRead: (path: string) => void }) {
  const [documents, setDocuments] = useState<LibraryDocument[]>([]), [loading, setLoading] = useState(true), [error, setError] = useState('');
  const [query, setQuery] = useState(''), [kind, setKind] = useState('all'), [sort, setSort] = useState('opened'), [revision, setRevision] = useState(0);
  useEffect(() => {
    let active = true; setLoading(true); setError('');
    void doraread.listDocuments().then(value => { if (active) setDocuments(value); }).catch(error => { if (active) setError((error as Error).message); }).finally(() => { if (active) setLoading(false); });
    return () => { active = false; };
  }, [revision]);
  useEffect(() => doraread.onRemoteChange?.(() => setRevision(value => value + 1)), []);
  const visible = useMemo(() => {
    const text = query.trim().toLocaleLowerCase();
    return documents.filter(item => (kind === 'all' || (item.kind === 'pdf' ? 'pdf' : 'markdown') === kind) && (!text || (item.name + ' ' + item.title).toLocaleLowerCase().includes(text))).sort((a, b) => sort === 'name' ? a.title.localeCompare(b.title, 'zh-CN') : sort === 'modified' ? b.modifiedAt - a.modifiedAt || a.title.localeCompare(b.title) : (b.openedAt || 0) - (a.openedAt || 0) || b.modifiedAt - a.modifiedAt);
  }, [documents, query, kind, sort]);
  return <section className="library-view" aria-label="全部文档">
    <div className="library-view-heading"><div><span className="document-label">YOUR READING SPACE</span><h1><BookOpen size={26}/>我的书库</h1><p>全部 {documents.length} 份文档，每一次阅读都在这里。</p></div><div className="library-view-actions"><button type="button" className="subtle-button" onClick={onCreate}><FilePlus2 size={15}/>新建文档</button><button type="button" className="primary-button compact" onClick={onOpen}><Plus size={16}/>打开文件</button></div></div>
    <div className="library-view-filters"><label className="library-view-search"><Search size={16}/><input aria-label="搜索全部文档" placeholder="搜索文档名称或标题…" value={query} onChange={event => setQuery(event.target.value)}/>{query && <button type="button" aria-label="清空文档搜索" onClick={() => setQuery('')}><X size={14}/></button>}</label><StyledSelect aria-label="文档类型" value={kind} onChange={event => setKind(event.target.value)}><option value="all">所有类型</option><option value="markdown">Markdown</option><option value="pdf">PDF</option></StyledSelect><label className="library-view-sort"><ArrowDownWideNarrow size={14}/><StyledSelect aria-label="文档排序" value={sort} onChange={event => setSort(event.target.value)}><option value="opened">最近阅读</option><option value="modified">最近修改</option><option value="name">名称</option></StyledSelect></label></div>
    {loading && !documents.length ? <div className="library-view-empty" role="status"><Loader2 size={24} className="spin"/><p>正在打开书库…</p></div> : error ? <div className="library-view-empty" role="alert"><p>{error}</p><button className="subtle-button" onClick={() => setRevision(value => value + 1)}>重新读取</button></div> : <>
      <div className="library-view-caption"><span>{query || kind !== 'all' ? `找到 ${visible.length} 份文档` : '全部文档'}</span><span>阅读进度</span></div>
      <div className="library-document-list">{visible.map(item => <button type="button" className="library-document" key={item.path} onClick={() => onRead(item.path)} aria-label={`阅读 ${item.name}`}><span className={`library-document-icon ${item.kind === 'pdf' ? 'is-pdf' : ''}`}><FileText size={23}/></span><span className="library-document-main"><strong>{item.title || item.name}</strong><small><span className="library-document-type">{item.kind === 'pdf' ? 'PDF' : 'Markdown'}</span>{item.pageCount ? <span>{item.pageCount} 页</span> : null}<span>{item.name}</span>{item.commentsCount > 0 && <span className="library-document-comments"><MessageSquare size={11}/>{item.commentsCount}</span>}</small></span><span className="library-document-progress"><span>{Math.round(item.scroll * 100)}%</span><i><i style={{ width: `${item.scroll * 100}%` }}/></i></span></button>)}</div>
      {!visible.length && <div className="library-view-empty"><BookOpen size={34}/><h2>{query || kind !== 'all' ? '没有找到匹配的文档' : '翻开新的一页'}</h2><p>{query || kind !== 'all' ? '换个关键词或查看所有类型。' : '新建一份文档，或打开已有的 Markdown 与 PDF。'}</p>{!query && kind === 'all' && <button type="button" className="subtle-button" onClick={onCreate}><FilePlus2 size={14}/>新建文档</button>}</div>}
    </>}
  </section>;
}
