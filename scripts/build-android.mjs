#!/usr/bin/env node
// Builds the signed Android app into release/android/GodCLI-Android.apk and checks its signature.
// Usage: node scripts/build-android.mjs
// The key and its passwords stay out of the repository: ~/.codecli-signing/android.properties
// (or where GODCLI_ANDROID_SIGNING says) holds storeFile, storePassword, keyAlias, keyPassword.
// Nothing of that file is ever printed.
import { execFileSync } from 'node:child_process';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const androidDir = path.join(rootDir, 'android');
const isWindows = process.platform === 'win32';
const apk = path.join(rootDir, 'release', 'android', 'GodCLI-Android.apk');

function findSdk() {
  const local = path.join(androidDir, 'local.properties');
  const fromLocal = fs.existsSync(local) ? /^sdk\.dir=(.+)$/m.exec(fs.readFileSync(local, 'utf8'))?.[1].trim().replace(/\\(.)/g, '$1') : undefined;
  const sdk = process.env.ANDROID_HOME || fromLocal;
  if (!sdk) throw new Error('Android SDK not found: set ANDROID_HOME or android/local.properties.');
  return sdk;
}

function findApkSigner() {
  const tools = path.join(findSdk(), 'build-tools');
  const newest = fs.readdirSync(tools).sort((a, b) => a.localeCompare(b, undefined, { numeric: true })).at(-1);
  return path.join(tools, newest, 'lib', 'apksigner.jar');
}

/** The SHA-256 of the certificate an APK is signed with; throws when the signature is not valid. */
function readFingerprint(file) {
  const java = process.env.JAVA_HOME ? path.join(process.env.JAVA_HOME, 'bin', 'java') : 'java';
  const output = execFileSync(java, ['-jar', findApkSigner(), 'verify', '--print-certs', file], { encoding: 'utf8', stdio: ['ignore', 'pipe', 'pipe'] });
  const fingerprint = /certificate SHA-256 digest: ([0-9a-f]{64})/.exec(output)?.[1];
  if (!fingerprint) throw new Error('apksigner did not report a certificate.');
  return fingerprint;
}

const signing = process.env.GODCLI_ANDROID_SIGNING || path.join(os.homedir(), '.codecli-signing', 'android.properties');
if (!fs.existsSync(signing)) throw new Error(`Missing ${signing}: it says where the Android signing key is.`);
// A failed build must not leave an earlier app looking like this one.
fs.rmSync(apk, { force: true });
execFileSync(isWindows ? '.\\gradlew.bat' : './gradlew', ['assembleRelease', `-PsigningFile=${signing.replaceAll('\\', '/')}`], { cwd: androidDir, stdio: 'inherit', shell: isWindows });
fs.mkdirSync(path.dirname(apk), { recursive: true });
fs.copyFileSync(path.join(androidDir, 'app', 'build', 'outputs', 'apk', 'release', 'app-release.apk'), apk);
console.log(`Ready: ${apk} (${fs.statSync(apk).size} bytes)`);
console.log(`Certificate SHA-256: ${readFingerprint(apk)}`);
