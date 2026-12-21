#!/usr/bin/env node
// Builds and publishes a GodCLI release on GitHub, which is where both the
// computer and the phone look for updates.
//   node scripts/release.mjs 0.2.0 [--notes "text"] [--draft] [--no-android]
// Files of the release:
//   godcli-windows-amd64.exe      the program (signed with the release key)
//   godcli-windows-amd64.exe.sig  base64 ed25519 signature of its SHA-256
//   GodCLI-Android.apk / .json    the phone app and its update description
// Needs: Go, Node, gh signed in, the release key (scripts/release-key.mjs)
// and, for Android, the signing key that scripts/build-android.mjs uses.
import { execFileSync } from 'node:child_process';
import { createHash, sign } from 'node:crypto';
import fs from 'node:fs';
import path from 'node:path';
import { fileURLToPath } from 'node:url';
import { loadKey, publicKeyBase64 } from './release-key.mjs';

const root = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const args = process.argv.slice(2);
const version = (args[0] || '').replace(/^v/, '');
if (!/^\d+\.\d+\.\d+$/.test(version)) {
  console.error('usage: node scripts/release.mjs <x.y.z> [--notes text] [--draft] [--no-android]');
  process.exit(2);
}
const flag = (n) => args.includes(n);
const notesAt = args.indexOf('--notes');
const notes = notesAt > 0 ? args[notesAt + 1] : `GodCLI ${version}`;
// Go from GO when it is not on the PATH.
const GO = process.env.GO || 'go';
const run = (cmd, a, opts = {}) => execFileSync(cmd, a, { cwd: root, stdio: 'inherit', ...opts });
const out = (cmd, a) => execFileSync(cmd, a, { cwd: root, encoding: 'utf8' }).trim();

// The key in the code must be the key that signs.
const key = loadKey();
const embedded = fs.readFileSync(path.join(root, 'internal/update/key.go'), 'utf8');
if (!embedded.includes(publicKeyBase64(key))) {
  console.error('internal/update/key.go does not hold the public half of the release key');
  process.exit(1);
}
if (out('git', ['status', '--porcelain'])) {
  console.error('commit first: the release is built from a clean tree');
  process.exit(1);
}
const tag = 'v' + version;
if (out('git', ['tag', '--list', tag])) {
  console.error(`${tag} exists`);
  process.exit(1);
}

const dir = path.join(root, 'release', tag);
fs.mkdirSync(dir, { recursive: true });
console.log('· interface');
run('npm', ['ci'], { cwd: path.join(root, 'web'), shell: true });
// The interface's build folder keeps the files of earlier builds (emptyOutDir: false, for the
// dev server): a release starts from an empty one, or every old build ends up in the executable.
fs.rmSync(path.join(root, 'web', 'dist', 'assets'), { recursive: true, force: true });
run('npm', ['run', 'build'], { cwd: path.join(root, 'web'), shell: true });
console.log('· tests');
run(GO, ['vet', './...']);
run(GO, ['test', './...']);
console.log('· program');
const exe = path.join(dir, 'godcli-windows-amd64.exe');
run(GO, ['build', '-trimpath', '-ldflags', `-s -w -H windowsgui -X main.version=${version}`, '-o', exe, './cmd/godcli'], {
  env: { ...process.env, GOOS: 'windows', GOARCH: 'amd64', CGO_ENABLED: '0' },
});
const data = fs.readFileSync(exe);
// The updater takes at most 256 MB (internal/update): a larger program could never be installed.
if (data.length > 200 * 1024 * 1024) throw new Error(`the program is ${Math.round(data.length / 1048576)} MB: something unexpected was embedded`);
const sum = createHash('sha256').update(data).digest();
fs.writeFileSync(exe + '.sig', sign(null, sum, key).toString('base64') + '\n');
const files = [exe, exe + '.sig'];
if (!flag('--no-android')) {
  console.log('· phone app');
  run('node', ['scripts/build-android.mjs']);
  for (const f of ['GodCLI-Android.apk', 'GodCLI-Android.json']) {
    fs.copyFileSync(path.join(root, 'release/android', f), path.join(dir, f));
    files.push(path.join(dir, f));
  }
}
const sums = files.map((f) => `${createHash('sha256').update(fs.readFileSync(f)).digest('hex')}  ${path.basename(f)}`).join('\n') + '\n';
fs.writeFileSync(path.join(dir, 'SHA256SUMS.txt'), sums);
files.push(path.join(dir, 'SHA256SUMS.txt'));

console.log('· GitHub');
run('git', ['tag', '-a', tag, '-m', `GodCLI ${version}`]);
run('git', ['push', 'origin', tag]);
run('gh', ['release', 'create', tag, ...files, '--title', `GodCLI ${version}`, '--notes', notes, ...(flag('--draft') ? ['--draft'] : [])]);
console.log(`released ${tag}`);
