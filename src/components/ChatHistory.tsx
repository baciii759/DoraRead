import { useEffect, useRef, useState } from 'react';
import { createPortal } from 'react-dom';
import { Archive, Check, FileText, History, Loader2, Pencil, RefreshCw, RotateCcw, Search, X } from 'lucide-react';
import { request } from '../cloud/bridge';
import { sessionChanged } from '../cloud/chat-storage';
import type { ChatSession, SessionPage } from '../cloud/ai';
import { IconButton, Modal } from './UI';

export default function ChatHistory({path,activeId,onClose,onSelect}:{path:string;activeId:string;onClose:()=>void;onSelect:(session:ChatSession)=>Promise<void>}){
 const [scope,setScope]=useState<'current'|'all'>('current');
 const [archived,setArchived]=useState(false),[search,setSearch]=useState('');
 const [items,setItems]=useState<ChatSession[]>([]),[more,setMore]=useState(false),[loading,setLoading]=useState(true);
 const [error,setError]=useState(''),[editing,setEditing]=useState<ChatSession|null>(null),[title,setTitle]=useState(''),[busy,setBusy]=useState('');
 const alive=useRef(true),controller=useRef<AbortController|null>(null),generation=useRef(0);
 const query=()=>new URLSearchParams({...(scope==='current'?{path}:{}),...(archived?{archived:'1'}:{}),...(search.trim()?{search:search.trim()}: {})});
 async function load(append=false){
  const current=++generation.current;controller.current?.abort();const active=new AbortController();controller.current=active;setLoading(true);setError('');
  const params=query();if(append&&items.length)params.set('before',items.at(-1)!.id);
  try{const page=await request<SessionPage>('/api/ai/sessions?'+params,'GET',undefined,active.signal);if(!alive.current||current!==generation.current)return;setItems(old=>append?[...new Map([...old,...page.sessions].map(item=>[item.id,item])).values()]:page.sessions);setMore(page.hasMore);}
  catch(error){if(!active.signal.aborted&&alive.current)setError((error as Error).message);}
  finally{if(alive.current&&current===generation.current)setLoading(false);}
 }
 useEffect(()=>{alive.current=true;return()=>{alive.current=false;controller.current?.abort();};},[]);
 useEffect(()=>{setItems([]);setMore(false);setLoading(true);const timer=setTimeout(()=>{void load();},search?200:0);return()=>{clearTimeout(timer);controller.current?.abort();};},[search,scope,archived,path]);
 async function update(item:ChatSession,change:{title?:string;archived?:boolean}){
  setBusy(item.id);setError('');
  try{const saved=await request<ChatSession>('/api/ai/sessions/'+item.id,'PATCH',{version:item.version,...change});sessionChanged(saved);if(alive.current){setEditing(null);await load();}}
  catch(error){if(alive.current)setError((error as Error).message);}finally{if(alive.current)setBusy('');}
 }
 async function select(item:ChatSession){setBusy(item.id);setError('');try{await onSelect(item);onClose();}catch(error){if(alive.current)setError((error as Error).message);}finally{if(alive.current)setBusy('');}}
 const date=(value:number)=>{const d=new Date(value);return Number.isFinite(d.getTime())?new Intl.DateTimeFormat('zh-CN',{month:'2-digit',day:'2-digit',hour:'2-digit',minute:'2-digit',hour12:false}).format(d):'';};
 return createPortal(<Modal title="会话历史" onClose={onClose} className="chat-history-modal">
  <p className="modal-subtitle">继续之前的话题，或从不同文档中找到问答。归档保留记录，可随时恢复。</p>
  <div className="history-search"><Search size={15}/><input aria-label="搜索会话历史" placeholder="搜索会话标题、内容或文档…" value={search} onChange={event=>setSearch(event.target.value)}/><IconButton label="刷新会话历史" disabled={loading||!!busy} onClick={()=>void load()}><RefreshCw size={14}/></IconButton></div>
  <div className="history-filters"><div className="segmented"><button className={scope==='current'?'active':''} aria-pressed={scope==='current'} onClick={()=>setScope('current')}>当前文档</button><button className={scope==='all'?'active':''} aria-pressed={scope==='all'} onClick={()=>setScope('all')}>全部文档</button></div><label><input type="checkbox" checked={archived} onChange={event=>setArchived(event.target.checked)}/>已归档</label></div>
  {error&&<p className="chat-error" role="alert">{error}</p>}
  <div className="history-list" aria-busy={loading}>{items.map(item=><div className={`history-item ${item.id===activeId?'current':''}`} key={item.id}>
   {editing?.id===item.id?<form className="history-rename" onSubmit={event=>{event.preventDefault();void update(editing,{title:title.trim()});}}><input autoFocus aria-label="会话名称" maxLength={80} value={title} onChange={event=>setTitle(event.target.value)}/><IconButton label="保存会话名称" type="submit" disabled={!!busy||!title.trim()}><Check size={15}/></IconButton><IconButton label="取消重命名" type="button" disabled={!!busy} onClick={()=>setEditing(null)}><X size={15}/></IconButton></form>:<button className="history-open" disabled={!!busy} onClick={()=>void select(item)}><span className="history-title"><History size={14}/><strong>{item.title}</strong>{item.id===activeId&&<small>当前</small>}</span><span className="history-preview">{item.preview||'尚未提问'}</span><span className="history-meta"><FileText size={11}/><span>{item.documentName}</span><span>{item.turnCount} 轮</span><time>{date(item.updatedAt)}</time></span></button>}
   <div className="history-actions"><IconButton label={`重命名 ${item.title}`} disabled={!!busy} onClick={()=>{setEditing(item);setTitle(item.title);setError('');}}><Pencil size={14}/></IconButton><IconButton label={`${item.archived?'恢复':'归档'} ${item.title}`} disabled={!!busy} onClick={()=>void update(item,{archived:!item.archived})}>{busy===item.id?<Loader2 size={14} className="spin"/>:item.archived?<RotateCcw size={14}/>:<Archive size={14}/>}</IconButton></div>
  </div>)}{!items.length&&!loading&&<div className="history-empty"><History size={25}/><p>{search?'没有找到匹配的会话':archived?'还没有已归档的会话':'还没有会话记录'}</p></div>}</div>
  {loading&&<p className="history-loading" role="status"><Loader2 size={14} className="spin"/>正在读取会话…</p>}{more&&!loading&&<button className="subtle-button history-more" onClick={()=>void load(true)}>加载更多会话</button>}
 </Modal>,document.body);
}
