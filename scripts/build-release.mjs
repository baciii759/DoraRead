import fs from 'node:fs/promises';
import path from 'node:path';
import os from 'node:os';
import { fileURLToPath } from 'node:url';
import { createHash } from 'node:crypto';
import { execFileSync } from 'node:child_process';

const project=path.resolve(path.dirname(fileURLToPath(import.meta.url)),'..');
export function releaseIdentity(env,base){
  if(!/^[a-f0-9]{40}$/.test(env.GITHUB_SHA||'')||!/^[A-Za-z0-9_.-]+\/[A-Za-z0-9_.-]+$/.test(env.GITHUB_REPOSITORY||''))throw Error('A repository and full commit SHA are required');
  if(!/^[0-9]+\.[0-9]+\.[0-9]+(?:-[A-Za-z0-9.-]+)?$/.test(base))throw Error('Invalid package version');
  for(const name of ['GITHUB_RUN_ID','GITHUB_RUN_NUMBER','GITHUB_RUN_ATTEMPT'])if(!/^[1-9][0-9]{0,14}$/.test(env[name]||''))throw Error('A valid workflow run identity is required');
  return {schema:1,repository:env.GITHUB_REPOSITORY,commit:env.GITHUB_SHA,version:`${base}+${env.GITHUB_RUN_NUMBER}.${env.GITHUB_RUN_ATTEMPT}.${env.GITHUB_SHA.slice(0,7)}`,run_id:env.GITHUB_RUN_ID,run_number:Number(env.GITHUB_RUN_NUMBER),run_attempt:Number(env.GITHUB_RUN_ATTEMPT)};
}
export async function copyReleaseTree(source,destination){
  const entries=await fs.readdir(source,{withFileTypes:true});await fs.mkdir(destination,{recursive:true});
  for(const entry of entries.sort((a,b)=>a.name.localeCompare(b.name))){
    if(entry.name.startsWith('.'))continue;
    const input=path.join(source,entry.name),output=path.join(destination,entry.name);
    if(entry.isSymbolicLink())throw Error('Release inputs cannot contain symbolic links');
    if(entry.isDirectory())await copyReleaseTree(input,output);
    else if(entry.isFile())await fs.copyFile(input,output);
    else throw Error('Release inputs must be regular files');
  }
}
export async function fileManifest(directory,prefix=''){
  const result={};for(const entry of (await fs.readdir(directory,{withFileTypes:true})).sort((a,b)=>a.name.localeCompare(b.name))){const name=prefix?prefix+'/'+entry.name:entry.name,local=path.join(directory,entry.name);if(entry.isSymbolicLink())throw Error('Release outputs cannot contain links');if(entry.isDirectory())Object.assign(result,await fileManifest(local,name));else if(entry.isFile()){const data=await fs.readFile(local);if(!data.length)throw Error('Release outputs cannot contain empty files');result[name]={sha256:createHash('sha256').update(data).digest('hex'),bytes:data.length};}else throw Error('Unsupported release output');}return result;
}
async function build(){
  const pkg=JSON.parse(await fs.readFile(path.join(project,'package.json'),'utf8')),identity=releaseIdentity(process.env,pkg.version);
  const output=path.resolve(process.env.DORAREAD_RELEASE_OUTPUT||process.env.FOLIO_RELEASE_OUTPUT||path.join(project,'deploy/release'));await fs.mkdir(output,{recursive:true});
  const staging=await fs.mkdtemp(path.join(os.tmpdir(),'doraread-release-build-'));
  try{
    await copyReleaseTree(path.join(project,'dist'),path.join(staging,'dist'));
    await copyReleaseTree(path.join(project,'examples'),path.join(staging,'examples'));
    const index=path.join(staging,'dist/index.html'),html=await fs.readFile(index,'utf8');if(!html.includes('<head>'))throw Error('Built HTML has no head element');await fs.writeFile(index,html.replace('<head>',`<head>\n<meta name="doraread-build-commit" content="${identity.commit}">`));
    await fs.mkdir(path.join(staging,'bin'));
    const compiler=process.env.DORAREAD_GO||process.env.FOLIO_GO||'go',flags=`-s -w -X main.appVersion=${identity.version} -X main.buildCommit=${identity.commit}`;
    for(const [module,target,destination] of [['server','.','doraread-server'],['integrations/openai-cvm-service','.','bin/doraread-openai'],['integrations/openai-cvm-service','./cmd/refresh-proxy','bin/doraread-proxy-refresh']]){
      execFileSync(compiler,['build','-buildvcs=false','-trimpath','-ldflags',flags,'-o',path.join(staging,destination),target],{cwd:path.join(project,module),env:{...process.env,CGO_ENABLED:'0',GOOS:'linux',GOARCH:'amd64'},stdio:'inherit'});
    }
    const manifest={...identity,files:await fileManifest(staging)};await fs.writeFile(path.join(staging,'release.json'),JSON.stringify(manifest,null,2));
    const archive=path.join(output,'doraread-release.tar.gz');execFileSync('tar',['--format=ustar','-czf',archive,'-C',staging,'release.json','doraread-server','bin','dist','examples'],{env:{...process.env,COPYFILE_DISABLE:'1'},stdio:'inherit'});
    const data=await fs.readFile(archive);if(data.length>128*1024*1024)throw Error('Release artifact exceeds 128 MiB');
    await fs.writeFile(path.join(output,'artifact.json'),JSON.stringify({artifact:'doraread-release.tar.gz',sha256:createHash('sha256').update(data).digest('hex'),bytes:data.length,release:identity},null,2));
    console.log(JSON.stringify({version:identity.version,commit:identity.commit,files:Object.keys(manifest.files).length,bytes:data.length}));
  }finally{await fs.rm(staging,{recursive:true,force:true});}
}
if(process.argv[1]&&path.resolve(process.argv[1])===fileURLToPath(import.meta.url))await build();
