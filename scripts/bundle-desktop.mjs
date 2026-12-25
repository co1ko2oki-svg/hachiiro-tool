import fs from 'node:fs';
import path from 'node:path';
import zlib from 'node:zlib';
import { execSync } from 'node:child_process';
import { fileURLToPath } from 'node:url';

const __filename = fileURLToPath(import.meta.url);
const __dirname = path.dirname(__filename);
const rootDir = path.resolve(__dirname, '..');
const distDir = path.join(rootDir, 'frontend', 'dist');
const outPak = path.join(rootDir, 'backend', 'cmd', 'hachiiro', 'ui.pak');

console.log('[Bundle] Building frontend...');
execSync('npm --prefix frontend run build', { cwd: rootDir, stdio: 'inherit' });

const assets = {};
const walk = (dir) => {
  for (const entry of fs.readdirSync(dir, { withFileTypes: true })) {
    const full = path.join(dir, entry.name);
    if (entry.isDirectory()) {
      walk(full);
    } else {
      const rel = '/' + path.relative(distDir, full).replace(/\\/g, '/');
      assets[rel] = fs.readFileSync(full).toString('base64');
    }
  }
};
walk(distDir);

const jsonBytes = Buffer.from(JSON.stringify(assets), 'utf8');
const gz = zlib.gzipSync(jsonBytes, { level: 9 });

let state = 0x7a91e3c5 >>> 0;
const out = Buffer.allocUnsafe(gz.length);
for (let i = 0; i < gz.length; i++) {
  state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
  const keyByte = ((state >>> 16) ^ (i * 31)) & 0xff;
  out[i] = gz[i] ^ keyByte;
}

fs.mkdirSync(path.dirname(outPak), { recursive: true });
fs.writeFileSync(outPak, out);
console.log(
  `[Bundle] Packed ${Object.keys(assets).length} UI assets (${(out.length / 1024).toFixed(1)} KB) -> backend/cmd/hachiiro/ui.pak`
);
