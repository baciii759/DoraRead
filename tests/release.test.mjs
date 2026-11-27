import {test} from 'node:test';
import assert from 'node:assert/strict';
import fs from 'node:fs/promises';
import os from 'node:os';
import path from 'node:path';
import {releaseIdentity,copyReleaseTree,fileManifest} from '../scripts/build-release.mjs';
import {deploymentOrigin} from '../scripts/deploy-release.mjs';

test('release identity preserves the exact repository, commit and workflow run',()=>{
 const env={GITHUB_REPOSITORY:'owner/project',GITHUB_SHA:'a'.repeat(40),GITHUB_RUN_ID:'500',GITHUB_RUN_NUMBER:'5',GITHUB_RUN_ATTEMPT:'2'};
 const value=releaseIdentity(env,'2.3.1');assert.equal(value.commit,env.GITHUB_SHA);assert.equal(value.version,'2.3.1+5.2.aaaaaaa');assert.equal(value.run_attempt,2);
 assert.throws(()=>releaseIdentity({...env,GITHUB_SHA:'../main'},'2.3.1'));assert.throws(()=>releaseIdentity({...env,GITHUB_RUN_NUMBER:'-1'},'2.3.1'));
});
test('release copying excludes local dotfiles, rejects links and hashes the actual files',async()=>{
 const root=await fs.mkdtemp(path.join(os.tmpdir(),'folio-release-test-'));
 try{const source=path.join(root,'source'),destination=path.join(root,'destination');await fs.mkdir(source);await fs.writeFile(path.join(source,'file.txt'),'public asset');await fs.writeFile(path.join(source,'.env'),'private fixture');await copyReleaseTree(source,destination);assert.deepEqual(await fs.readdir(destination),['file.txt']);const manifest=await fileManifest(destination);assert.equal(manifest['file.txt'].bytes,12);assert.match(manifest['file.txt'].sha256,/^[a-f0-9]{64}$/);await fs.symlink('/etc/passwd',path.join(source,'link'));await assert.rejects(copyReleaseTree(source,path.join(root,'linked')));}finally{await fs.rm(root,{recursive:true,force:true});}
});
test('private deployment host accepts a host and rejects URL credentials or paths',()=>{
 assert.equal(deploymentOrigin('deploy.example.com'),'https://deploy.example.com');
 for(const host of ['','user:password@deploy.example.com','deploy.example.com/path','deploy.example.com?token=fixture','deploy.example.com\nother'])assert.throws(()=>deploymentOrigin(host));
});
