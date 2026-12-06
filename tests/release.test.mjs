import {test} from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {releaseIdentity,copyReleaseTree,fileManifest} from '../scripts/build-release.mjs';
import {deploymentOrigin,postArtifact,artifactStorageURL} from '../scripts/deploy-release.mjs';
import http from 'node:http';

test('release identity preserves the exact repository, commit and workflow run',()=>{
 const env={GITHUB_REPOSITORY:'owner/project',GITHUB_SHA:'a'.repeat(40),GITHUB_RUN_ID:'500',GITHUB_RUN_NUMBER:'5',GITHUB_RUN_ATTEMPT:'2'};
 const value=releaseIdentity(env,'2.3.1');assert.equal(value.commit,env.GITHUB_SHA);assert.equal(value.version,'2.3.1+5.2.aaaaaaa');assert.equal(value.run_attempt,2);
 assert.throws(()=>releaseIdentity({...env,GITHUB_SHA:'../main'},'2.3.1'));assert.throws(()=>releaseIdentity({...env,GITHUB_RUN_NUMBER:'-1'},'2.3.1'));
});
test('release copying excludes local dotfiles, rejects links and hashes the actual files',async()=>{
 const root=await fs.mkdtemp(path.join(os.tmpdir(),'doraread-release-test-'));
 try{const source=path.join(root,'source'),destination=path.join(root,'destination');await fs.mkdir(source);await fs.writeFile(path.join(source,'file.txt'),'public asset');await fs.writeFile(path.join(source,'.env'),'private fixture');await copyReleaseTree(source,destination);assert.deepEqual(await fs.readdir(destination),['file.txt']);const manifest=await fileManifest(destination);assert.equal(manifest['file.txt'].bytes,12);assert.match(manifest['file.txt'].sha256,/^[a-f0-9]{64}$/);await fs.symlink('/etc/passwd',path.join(source,'link'));await assert.rejects(copyReleaseTree(source,path.join(root,'linked')));}finally{await fs.rm(root,{recursive:true,force:true});}
});
test('private deployment host accepts a host and rejects URL credentials or paths',()=>{
 assert.equal(deploymentOrigin('deploy.example.com'),'https://deploy.example.com');
 for(const host of ['','user:password@deploy.example.com','deploy.example.com/path','deploy.example.com?token=fixture','deploy.example.com\nother'])assert.throws(()=>deploymentOrigin(host));
});
test('artifact transport streams the complete file and reads a bounded receipt',async()=>{
 const directory=await fs.mkdtemp(path.join(os.tmpdir(),'doraread-upload-test-')),file=path.join(directory,'artifact');await fs.writeFile(file,Buffer.alloc(256*1024,7));
 let received=0;const server=http.createServer(async(request,response)=>{for await(const chunk of request)received+=chunk.length;response.setHeader('Content-Type','application/json');response.end(JSON.stringify({status:'deployed'}));});await new Promise(resolve=>server.listen(0,'127.0.0.1',resolve));
 try{const response=await postArtifact('http://127.0.0.1:'+server.address().port,{'Content-Length':String(256*1024)},file,http.request);assert.equal(received,256*1024);assert.deepEqual(await response.json(),{status:'deployed'});}finally{await new Promise(resolve=>server.close(resolve));await fs.rm(directory,{recursive:true,force:true});}
});
test('artifact pull references are issued only for the current workflow package',async()=>{
 const env={GITHUB_TOKEN:'ephemeral-read-fixture',GITHUB_RUN_ID:'500',GITHUB_SHA:'a'.repeat(40),GITHUB_REPOSITORY:'owner/project'},calls=[];
 const fetcher=async(url,options)=>{calls.push({url,options});if(url.includes('/runs/500/artifacts'))return new Response(JSON.stringify({artifacts:[{id:123,name:'doraread-'+env.GITHUB_SHA,expired:false,workflow_run:{id:500}}]}));return new Response(null,{status:302,headers:{location:'https://storage.blob.core.windows.net/package?sig=temporary-fixture'}});};
 const reference=await artifactStorageURL(env,fetcher);assert.match(reference,/^https:\/\/storage\.blob\.core\.windows\.net\//);assert.equal(calls.length,2);assert.ok(calls.every(call=>call.url.startsWith('https://api.github.com/repos/owner/project/')));assert.ok(!reference.includes(env.GITHUB_TOKEN));
 await assert.rejects(artifactStorageURL({...env,GITHUB_RUN_ID:'../other'},fetcher));
});
