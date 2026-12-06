import { execFileSync } from 'node:child_process';
import path from 'node:path';
const bundle = path.resolve(process.argv[2] || 'release/mac-arm64/DoraRead.app');
execFileSync('/usr/bin/codesign', ['--force', '--deep', '--sign', '-', bundle], { stdio: 'inherit' });
execFileSync('/usr/bin/codesign', ['--verify', '--deep', '--strict', bundle], { stdio: 'inherit' });
console.log('Verified local ad-hoc signature:', bundle);
