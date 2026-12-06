import { ApiError, request } from './bridge';
import type { ChatTurn, ChatSession } from './ai';

const key='doraread-chat-outbox';
const pending=new Map<string,ChatTurn>();
const posting=new Map<string,Promise<ChatTurn>>();
const paused=new Set<string>();
try { const values=JSON.parse(localStorage.getItem(key)||'[]');if(Array.isArray(values)) for(const turn of values) if(turn?.id&&turn?.context?.path&&typeof turn.answer==='string') pending.set(turn.id,turn); } catch { /* Existing in-component drafts remain a separate recovery source. */ }
const persist=()=>localStorage.setItem(key,JSON.stringify([...pending.values()]));
export const pendingChatTurns=(path:string,sessionId:string)=>[...pending.values()].filter(turn=>turn.context.path===path&&turn.sessionId===sessionId);
export function sessionChanged(session:ChatSession){window.dispatchEvent(new CustomEvent('doraread-chat-session-changed',{detail:session}));}
export function acknowledgeChatTurn(turn:ChatTurn){paused.delete(turn.id);pending.delete(turn.id);try{persist();}catch{/* Cloud copy is authoritative after acknowledgement. */}window.dispatchEvent(new CustomEvent('doraread-chat-turn-saved',{detail:{...turn,synced:true}}));}
export function saveChatTurn(turn:ChatTurn):Promise<ChatTurn>{
 const active=posting.get(turn.id);if(active)return active;
 paused.delete(turn.id);pending.set(turn.id,{...turn,synced:false});try{persist();}catch{/* The sidebar also retains its draft and reports storage failures. */}
 window.dispatchEvent(new CustomEvent('doraread-chat-turn-pending',{detail:turn}));
 const work=(async()=>{
  try{const saved=await request<ChatTurn>('/api/ai/conversations','POST',{path:turn.context.path,turn});acknowledgeChatTurn(saved);return saved;}
  catch(error){
   if(error instanceof ApiError&&error.status===409){
    const stored=await request<ChatTurn>('/api/ai/conversations/'+encodeURIComponent(turn.id));
    if(stored.context.path===turn.context.path&&stored.sessionId===turn.sessionId&&stored.question===turn.question&&stored.answer.startsWith(turn.answer)){acknowledgeChatTurn(stored);return stored;}
   }if(error instanceof ApiError&&error.status>=400&&error.status<500&&error.status!==401&&error.status!==408)paused.add(turn.id);throw error;
  }finally{posting.delete(turn.id);}
 })();posting.set(turn.id,work);return work;
}

function flush(){if(document.visibilityState==='hidden')return;for(const turn of pending.values())if(!paused.has(turn.id)&&!posting.has(turn.id))void saveChatTurn(turn).catch(()=>{});}
window.addEventListener('online',flush);window.addEventListener('focus',flush);const retryTimer=setInterval(flush,10000);
if(import.meta.hot)import.meta.hot.dispose(()=>{window.removeEventListener('online',flush);window.removeEventListener('focus',flush);clearInterval(retryTimer);});
