import fs from 'node:fs/promises';
import { createReadStream } from 'node:fs';
import https from 'node:https';
import path from 'node:path';
import { createHash } from 'node:crypto';
import { fileURLToPath } from 'node:url';

export function deploymentOrigin(host){
  if(!host||/[\s\/@?#]/.test(host))throw Error('The private deployment host is missing or invalid');
  const url=new URL('https://'+host);if(url.username||url.password||url.pathname!=='/'||url.search||url.hash)throw Error('Invalid private deployment host');return url.origin;
}
export function postArtifact(url,headers,archive,requester=https.request){
  return new Promise((resolve,reject)=>{
    let body;const request=requester(url,{method:'POST',headers,signal:AbortSignal.timeout(28*60*1000)},response=>{
      const chunks=[];let bytes=0;
      response.on('data',chunk=>{bytes+=chunk.length;if(bytes>65536){request.destroy(new Error('Deployment receipt is too large'));return;}chunks.push(chunk);});
      response.on('error',reject);response.on('end',()=>resolve(new Response(Buffer.concat(chunks),{status:response.statusCode||502})));
    });
    request.on('error',error=>{body?.destroy();reject(error);});
    body=createReadStream(archive);body.on('error',error=>request.destroy(error));body.pipe(request);
  });
}
export async function deploy(env=process.env){
  const origin=deploymentOrigin(env.FOLIO_DEPLOY_HOST);
  const directory=path.resolve(env.FOLIO_RELEASE_OUTPUT||'deploy/release'),meta=JSON.parse(await fs.readFile(path.join(directory,'artifact.json'),'utf8'));
  if(meta.artifact!=='folio-release.tar.gz'||meta.release?.commit!==env.GITHUB_SHA||meta.release?.repository!==env.GITHUB_REPOSITORY)throw Error('Artifact identity differs from this workflow');
  const archive=path.join(directory,meta.artifact),bytes=await fs.readFile(archive);if(bytes.length!==meta.bytes||createHash('sha256').update(bytes).digest('hex')!==meta.sha256)throw Error('Artifact checksum verification failed');
  if(!env.ACTIONS_ID_TOKEN_REQUEST_URL||!env.ACTIONS_ID_TOKEN_REQUEST_TOKEN)throw Error('GitHub OIDC permission is required');
  const identityURL=new URL(env.ACTIONS_ID_TOKEN_REQUEST_URL);if(identityURL.protocol!=='https:')throw Error('Invalid GitHub OIDC endpoint');identityURL.searchParams.set('audience','folio-cvm');
  let identityResponse;try{identityResponse=await fetch(identityURL,{headers:{Authorization:'Bearer '+env.ACTIONS_ID_TOKEN_REQUEST_TOKEN},redirect:'error',signal:AbortSignal.timeout(20000)});}catch{throw Error('GitHub OIDC request failed');}
  if(!identityResponse.ok)throw Error('GitHub did not issue a deployment identity');const identity=await identityResponse.json();if(typeof identity.value!=='string'||identity.value.length>16384)throw Error('GitHub returned an invalid deployment identity');
  let response;
  try{response=await postArtifact(origin+'/_folio/release',{Authorization:'Bearer '+identity.value,'Content-Type':'application/gzip','Content-Length':String(meta.bytes),'X-Folio-Artifact-SHA256':meta.sha256},archive);}catch{throw Error('CVM deployment connection failed; inspect the receiver log or rerun this workflow');}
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
