#!/usr/bin/env node
// Builds the signed Android app into release/android/GodCLI-Android.apk, checks its signature, and writes
// release/android/GodCLI-Android.json: what the app on the phones reads to find a newer one (android: AppUpdate.kt).
// Usage: node scripts/build-android.mjs
// The key and its passwords stay out of the repository: ~/.codecli-signing/android.properties
// (or where GODCLI_ANDROID_SIGNING says) holds storeFile, storePassword, keyAlias, keyPassword.
// Nothing of that file is ever printed.
// scripts/android-certificate.json holds {"sha256"}: the certificate's fingerprint, which is public.
// A phone takes an update only with the same key: without it everyone would have to install the app again.
import { execFileSync } from 'node:child_process';
import { createHash } from 'node:crypto';
import fs from 'node:fs';
import os from 'node:os';
import path from 'node:path';
import { fileURLToPath } from 'node:url';

const rootDir = path.resolve(path.dirname(fileURLToPath(import.meta.url)), '..');
const androidDir = path.join(rootDir, 'android');
const isWindows = process.platform === 'win32';
/** The APK that goes out with each release, next to the file that describes it. Their names are in AppUpdate.kt. */
const apk = path.join(rootDir, 'release', 'android', 'GodCLI-Android.apk');
const info = path.join(rootDir, 'release', 'android', 'GodCLI-Android.json');
const certificate = path.join(rootDir, 'scripts', 'android-certificate.json');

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

/** What the app is made of: the same for the same files in android/, whatever the dates and whether they are committed. */
function readSource() {
  const files = execFileSync('git', ['ls-files', '-co', '--exclude-standard', '--', 'android'], { cwd: rootDir, encoding: 'utf8' }).split('\n').filter(Boolean).sort();
  const hash = createHash('sha256');
  for (const file of files) {
    const full = path.join(rootDir, file);
    if (!fs.existsSync(full)) continue;
    hash.update(`${file}\0`).update(fs.readFileSync(full)).update('\0');
  }
  return hash.digest('hex');
}

/** What a release says of its APK: AppUpdate reads versionCode and sha256; source tells whether the app changed. */
function describeApk() {
  const gradle = fs.readFileSync(path.join(androidDir, 'app', 'build.gradle.kts'), 'utf8');
  const versionCode = Number(/^\s*versionCode = (\d+)$/m.exec(gradle)?.[1]);
  if (!versionCode) throw new Error('No versionCode in android/app/build.gradle.kts.');
  const versionName = /^\s*versionName = "([^"]+)"$/m.exec(gradle)?.[1];
  return { versionCode, versionName, sha256: createHash('sha256').update(fs.readFileSync(apk)).digest('hex'), source: readSource() };
}

const signing = process.env.GODCLI_ANDROID_SIGNING || path.join(os.homedir(), '.codecli-signing', 'android.properties');
if (!fs.existsSync(signing)) throw new Error(`Missing ${signing}: it says where the Android signing key is.`);
if (!fs.existsSync(certificate)) throw new Error(`Missing ${certificate}: it holds the fingerprint of the signing certificate.`);
// A failed build must not leave an earlier app looking like this one.
fs.rmSync(apk, { force: true });
fs.rmSync(info, { force: true });
execFileSync(isWindows ? '.\\gradlew.bat' : './gradlew', ['testDebugUnitTest', 'assembleRelease', `-PsigningFile=${signing.replaceAll('\\', '/')}`], { cwd: androidDir, stdio: 'inherit', shell: isWindows });
fs.mkdirSync(path.dirname(apk), { recursive: true });
fs.copyFileSync(path.join(androidDir, 'app', 'build', 'outputs', 'apk', 'release', 'app-release.apk'), apk);
const fingerprint = readFingerprint(apk);
if (fingerprint !== JSON.parse(fs.readFileSync(certificate, 'utf8')).sha256) {
  fs.rmSync(apk, { force: true });
  throw new Error(`The APK is signed with another key (${fingerprint}): the phones would refuse it as an update.`);
}
fs.writeFileSync(info, `${JSON.stringify(describeApk())}\n`);
console.log(`Ready: ${apk} (${fs.statSync(apk).size} bytes)`);
console.log(`Ready: ${info} (${fs.statSync(info).size} bytes)`);
console.log(`Certificate SHA-256: ${fingerprint}`);
