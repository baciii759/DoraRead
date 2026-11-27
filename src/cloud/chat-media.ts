import type { ChatAttachment } from './ai';
import { ApiError } from './bridge';

export const chatFileAccept='.png,.jpg,.jpeg,.webp,.pdf,.mp3,.wav,.m4a,.ogg,.flac,.webm';
export const maxChatFileBytes=18*1024*1024;
export async function uploadChatFile(file:File,path:string,sessionId:string,signal?:AbortSignal):Promise<ChatAttachment>{
 const form=new FormData();form.set('path',path);form.set('sessionId',sessionId);form.set('file',file);
 const response=await fetch('/api/ai/attachments',{method:'POST',credentials:'same-origin',headers:{'X-Folio-Request':'1'},body:form,signal});const value=await response.json().catch(()=>({}));
 if(!response.ok){if(response.status===401)window.dispatchEvent(new Event('folio-login-required'));throw new ApiError(response.status,value.error||'附件上传失败，请重试');}return value;
}
export async function downloadChatFile(file:ChatAttachment){
 const response=await fetch(file.url,{credentials:'same-origin'});if(!response.ok)throw new Error('附件暂时无法下载，请检查连接');const url=URL.createObjectURL(await response.blob());const link=document.createElement('a');link.href=url;link.download=file.name;link.click();setTimeout(()=>URL.revokeObjectURL(url),10000);
}
