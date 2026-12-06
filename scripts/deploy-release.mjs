import fs from 'node:fs/promises';
import { createReadStream } from 'node:fs';
import https from 'node:https';
import {Readable} from 'node:stream';
import path from 'node:path';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';

export function deploymentOrigin(host){
  if(!host||/[\s\/@?#]/.test(host))throw Error('The private deployment host is missing or invalid');
  const url=new URL('https://'+host);if(url.username||url.password||url.pathname!=='/'||url.search||url.hash)throw Error('Invalid private deployment host');return url.origin;
}
export function postReleaseStream(url,headers,body,requester=https.request){
  return new Promise((resolve,reject)=>{
    const request=requester(url,{method:'POST',headers,signal:AbortSignal.timeout(28*60*1000)},response=>{
      const chunks=[];let bytes=0;
      response.on('data',chunk=>{bytes+=chunk.length;if(bytes>65536){request.destroy(new Error('Deployment receipt is too large'));return;}chunks.push(chunk);});
      response.on('error',reject);response.on('end',()=>resolve(new Response(Buffer.concat(chunks),{status:response.statusCode||502})));
    });
    request.on('error',error=>{body?.destroy();reject(error);});
    body.on('error',error=>request.destroy(error));body.pipe(request);
  });
}
export function postArtifact(url,headers,archive,requester=https.request){return postReleaseStream(url,headers,createReadStream(archive),requester);}
export async function artifactStorageURL(env,fetcher=fetch){
  if(!env.GITHUB_TOKEN||!/^[1-9][0-9]*$/.test(env.GITHUB_RUN_ID||''))throw Error('Workflow artifact read permission is required');
  const api='https://api.github.com/repos/'+env.GITHUB_REPOSITORY,headers={Authorization:'Bearer '+env.GITHUB_TOKEN,Accept:'application/vnd.github+json','X-GitHub-Api-Version':'2022-11-28'};
  let listing;try{const r=await fetcher(api+'/actions/runs/'+env.GITHUB_RUN_ID+'/artifacts?per_page=100',{headers,redirect:'error',signal:AbortSignal.timeout(20000)});if(!r.ok)throw Error();listing=await r.json();}catch{throw Error('GitHub workflow artifacts could not be listed');}
  const artifact=listing.artifacts?.find(value=>value.name==='doraread-'+env.GITHUB_SHA&&!value.expired);
  if(!artifact||!Number.isSafeInteger(artifact.id)||artifact.id<1||(artifact.workflow_run?.id&&String(artifact.workflow_run.id)!==env.GITHUB_RUN_ID))throw Error('The artifact for this workflow commit was not found');
  let download;try{download=await fetcher(api+'/actions/artifacts/'+artifact.id+'/zip',{headers,redirect:'manual',signal:AbortSignal.timeout(20000)});}catch{throw Error('GitHub artifact download reference could not be issued');}
  const location=download.headers.get('location');if(download.status!==302||!location)throw Error('GitHub did not issue a temporary artifact download URL');
  const url=new URL(location);if(url.protocol!=='https:'||url.username||url.password||!['.blob.core.windows.net','.githubusercontent.com','.actions.githubusercontent.com'].some(suffix=>url.hostname.endsWith(suffix)))throw Error('GitHub returned an unexpected artifact storage host');
  return location;
}
export async function deploy(env=process.env){
  const origin=deploymentOrigin(env.DORAREAD_DEPLOY_HOST||env.FOLIO_DEPLOY_HOST);
  const directory=path.resolve(env.DORAREAD_RELEASE_OUTPUT||env.FOLIO_RELEASE_OUTPUT||'deploy/release'),meta=JSON.parse(await fs.readFile(path.join(directory,'artifact.json'),'utf8'));
  if(meta.artifact!=='doraread-release.tar.gz'||meta.release?.commit!==env.GITHUB_SHA||meta.release?.repository!==env.GITHUB_REPOSITORY)throw Error('Artifact identity differs from this workflow');
  const archive=path.join(directory,meta.artifact),bytes=await fs.readFile(archive);if(bytes.length!==meta.bytes||createHash('sha256').update(bytes).digest('hex')!==meta.sha256)throw Error('Artifact checksum verification failed');
  if(!env.ACTIONS_ID_TOKEN_REQUEST_URL||!env.ACTIONS_ID_TOKEN_REQUEST_TOKEN)throw Error('GitHub OIDC permission is required');
  const identityURL=new URL(env.ACTIONS_ID_TOKEN_REQUEST_URL);if(identityURL.protocol!=='https:')throw Error('Invalid GitHub OIDC endpoint');identityURL.searchParams.set('audience','doraread-cvm');
  let identityResponse;try{identityResponse=await fetch(identityURL,{headers:{Authorization:'Bearer '+env.ACTIONS_ID_TOKEN_REQUEST_TOKEN},redirect:'error',signal:AbortSignal.timeout(20000)});}catch{throw Error('GitHub OIDC request failed');}
  if(!identityResponse.ok)throw Error('GitHub did not issue a deployment identity');const identity=await identityResponse.json();if(typeof identity.value!=='string'||identity.value.length>16384)throw Error('GitHub returned an invalid deployment identity');
  let response;
  const requestHeaders={Authorization:'Bearer '+identity.value,'X-DoraRead-Artifact-SHA256':meta.sha256};
  if(env.GITHUB_TOKEN){
    const url=await artifactStorageURL(env),payload=Buffer.from(JSON.stringify({artifact_url:url}));
    try{response=await postReleaseStream(origin+'/_doraread/release',{...requestHeaders,'Content-Type':'application/json','Content-Length':String(payload.length)},Readable.from([payload]));}catch{throw Error('CVM artifact pull request failed; inspect the receiver log or rerun this workflow');}
  }else{
    try{response=await postArtifact(origin+'/_doraread/release',{...requestHeaders,'Content-Type':'application/gzip','Content-Length':String(meta.bytes)},archive);}catch{throw Error('CVM deployment connection failed; inspect the receiver log or rerun this workflow');}
  }
  let receipt;try{receipt=await response.json();}catch{throw Error('CVM returned an invalid deployment receipt');}
  if(!response.ok)throw Error('CVM deployment failed: '+(typeof receipt.error==='string'&&/^[a-z_]+$/.test(receipt.error)?receipt.error:'receiver_error'));
  if(!['deployed','already_deployed','superseded'].includes(receipt.status))throw Error('Unknown deployment status');
  if(receipt.status!=='superseded'&&(receipt.commit!==env.GITHUB_SHA||receipt.version!==meta.release.version))throw Error('Deployed version differs from the workflow artifact');
  let health;try{const r=await fetch(origin+'/api/health',{redirect:'error',signal:AbortSignal.timeout(15000)});health=await r.json();if(!r.ok||health.ok!==true||health.commit!==receipt.commit||health.version!==receipt.version)throw Error('mismatch');}catch{throw Error('Public health check did not confirm the deployment receipt');}
  console.log(JSON.stringify({status:receipt.status,version:receipt.version,commit:receipt.commit}));
  if(env.GITHUB_STEP_SUMMARY)await fs.appendFile(env.GITHUB_STEP_SUMMARY,`Deployment: **${receipt.status}**\n\nVersion: \`${receipt.version}\`\n\nCommit: \`${receipt.commit}\`\n`);
  return receipt;
}
if(process.argv[1]&&path.resolve(process.argv[1])===fileURLToPath(import.meta.url)){try{await deploy();}catch(error){console.error(error.message);process.exitCode=1;}}
