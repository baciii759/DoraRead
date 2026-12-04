import { useRef } from 'react';
import { FileArchive, FileText, Headphones, Image, Loader2, Paperclip, X } from 'lucide-react';
import { chatFileAccept, downloadChatFile } from '../cloud/chat-media';
import type { ChatAttachment } from '../cloud/ai';
import { IconButton } from './UI';

export default function ChatMedia({files,onAdd,onRemove,disabled,uploading,onError}:{files:ChatAttachment[];onAdd?:(files:File[])=>void;onRemove?:(id:string)=>void;disabled?:boolean;uploading?:boolean;onError:(message:string)=>void}){
 const picker=useRef<HTMLInputElement>(null);
 return <div className="chat-media">
  {files.length>0&&<div className="chat-file-list">{files.map(file=><div className="chat-file" key={file.id}><button type="button" title={`下载 ${file.name}`} onClick={()=>{void downloadChatFile(file).catch(error=>onError((error as Error).message));}}>{file.mime.startsWith('image/')?<img src={file.url} alt={file.name}/>:file.mime.startsWith('audio/')?<Headphones size={18}/>:file.mime==='application/pdf'?<FileText size={18}/>:file.mime==='application/zip'?<FileArchive size={18}/>:<Image size={18}/>}<span>{file.name}<small>{file.size>=1024*1024?`${(file.size/1024/1024).toFixed(1)} MiB`:`${Math.max(1,Math.round(file.size/1024))} KiB`}{file.entries?` · ${file.entries} 个文件`:''}</small></span></button>{onRemove&&<IconButton label={`移除附件 ${file.name}`} disabled={disabled||uploading} onClick={()=>onRemove(file.id)}><X size={12}/></IconButton>}</div>)}</div>}
  {onAdd&&<><button type="button" className="chat-attach-button" disabled={disabled||uploading||files.length>=8} onClick={()=>picker.current?.click()}>{uploading?<Loader2 size={14} className="spin"/>:<Paperclip size={14}/>} {uploading?'上传附件中…':'添加附件'}</button><input ref={picker} type="file" hidden accept={chatFileAccept} multiple onChange={event=>{onAdd([...event.target.files||[]]);event.target.value='';}}/></>}
 </div>;
}
