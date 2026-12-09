import type { PackageJobStatus } from '../types';

export interface RemoteConnectionSettings {
  enabled: boolean;
  baseUrl: string;
  token: string;
}

const REMOTE_KEY = 'sekailab_remote_conn';

export function getRemoteConnection(): RemoteConnectionSettings {
  try {
    const raw = localStorage.getItem(REMOTE_KEY);
    if (raw) {
      const parsed = JSON.parse(raw);
      return {
        enabled: Boolean(parsed.enabled),
        baseUrl: String(parsed.baseUrl || '').replace(/\/+$/, ''),
        token: String(parsed.token || ''),
      };
    }
  } catch {
    // ignore storage errors
  }
  return { enabled: false, baseUrl: '', token: '' };
}

export function setRemoteConnection(cfg: RemoteConnectionSettings): void {
  const cleanUrl = cfg.baseUrl.replace(/\/+$/, '');
  const cleanToken = cfg.token.trim();
  localStorage.setItem(
    REMOTE_KEY,
    JSON.stringify({
      enabled: cfg.enabled,
      baseUrl: cleanUrl,
      token: cleanToken,
    }),
  );
  const bridge = getAndroidBridge();
  if (bridge?.setMonitorTarget) {
    try {
      bridge.setMonitorTarget(cfg.enabled ? cleanUrl : 'http://127.0.0.1:25580', cfg.enabled ? cleanToken : '');
    } catch {
      // ignore older bridge errors
    }
  }
}

export function getApiBaseUrl(): string {
  const remote = getRemoteConnection();
  if (remote.enabled && remote.baseUrl) {
    return remote.baseUrl;
  }
  const proto = window.location.protocol;
  const host = window.location.hostname;
  if ((proto === 'http:' || proto === 'https:') && host !== 'wails.localhost' && host !== 'wails') {
    return window.location.origin;
  }
  return 'http://127.0.0.1:25580';
}

export function resolveApiMediaUrl(path: string): string {
  const full = path.startsWith('http://') || path.startsWith('https://') ? path : `${getApiBaseUrl()}${path}`;
  const remote = getRemoteConnection();
  if (remote.enabled && remote.token && !full.includes('token=')) {
    const sep = full.includes('?') ? '&' : '?';
    return `${full}${sep}token=${encodeURIComponent(remote.token)}`;
  }
  return full;
}

export function buildWsUrl(path: string): string {
  const base = getApiBaseUrl();
  const wsBase = base.replace(/^https:\/\//i, 'wss://').replace(/^http:\/\//i, 'ws://');
  const remote = getRemoteConnection();
  if (remote.enabled && remote.token) {
    const sep = path.includes('?') ? '&' : '?';
    return `${wsBase}${path}${sep}token=${encodeURIComponent(remote.token)}`;
  }
  return `${wsBase}${path}`;
}

export async function apiFetch<T>(path: string, init?: RequestInit): Promise<T> {
  const base = getApiBaseUrl();
  const remote = getRemoteConnection();
  const headers = new Headers(init?.headers || {});
  if (!(init?.body instanceof FormData) && !headers.has('Content-Type') && init?.body) {
    headers.set('Content-Type', 'application/json');
  }
  if (remote.enabled && remote.token) {
    headers.set('X-Sekai-Token', remote.token);
  }
  const res = await fetch(`${base}${path}`, { ...init, headers });
  if (!res.ok) {
    let errMsg = `HTTP ${res.status}`;
    try {
      const data = await res.json();
      if (data?.error) errMsg = data.error;
    } catch {
      // ignore
    }
    throw new Error(errMsg);
  }
  const text = await res.text();
  if (!text) return undefined as T;
  return JSON.parse(text) as T;
}

export function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  const i = Math.min(Math.floor(Math.log(bytes) / Math.log(1024)), units.length - 1);
  return `${(bytes / Math.pow(1024, i)).toFixed(i === 0 ? 0 : 1)} ${units[i]}`;
}

export function formatUptime(seconds: number): string {
  if (!seconds || seconds <= 0) return '0s';
  const h = Math.floor(seconds / 3600);
  const m = Math.floor((seconds % 3600) / 60);
  const s = seconds % 60;
  if (h > 0) return `${h}h ${m}m ${s}s`;
  if (m > 0) return `${m}m ${s}s`;
  return `${s}s`;
}

export interface AndroidBridge {
  getPlatform(): string;
  setAppLanguage?: (lang: string) => void;
  isJreInstalled(): boolean;
  isJreInstalling?: () => boolean;
  getJreStatusJson?: () => string;
  ensureLatestJre?: (force: boolean) => void;
  installArm64Jre(): void;
  importArm64JreFile?: () => void;
  copyToClipboard?: (text: string) => boolean;
  readFromClipboard?: () => string;
  saveTextFile?: (filename: string, content: string) => boolean;
  saveImageFile?: (filename: string, base64Data: string) => boolean;
  copyImageToClipboard?: (filename: string, base64Data: string) => boolean;
  shareImageFile?: (filename: string, base64Data: string) => boolean;
  openExternalUrl?: (url: string) => boolean;
  setMonitorTarget?: (baseUrl: string, token: string) => void;
  stopLocalService(): void;
  requestBatteryUnrestricted(): void;
}

export function getAndroidBridge(): AndroidBridge | null {
  const w = window as unknown as { SekaiAndroid?: AndroidBridge };
  return w.SekaiAndroid || null;
}

export const GITHUB_REPO_URL = 'https://github.com/mkkurisu/SekaiLab_MC';
export const GITHUB_LICENSE_URL = 'https://github.com/mkkurisu/SekaiLab_MC/blob/main/LICENSE';
export const HOW_TO_USE_URL = 'https://mkkurisu.github.io/SekaiLab_MC/';

export function formatRoomCodeInput(raw: string): string {
  const alnum = raw.replace(/[^a-zA-Z0-9]/g, '').toUpperCase().slice(0, 8);
  if (alnum.length <= 4) return alnum;
  return `${alnum.slice(0, 4)}-${alnum.slice(4)}`;
}

export function generateLabMemberNickname(): string {
  const num = Math.floor(Math.random() * 999) + 1;
  return `Lab Member #${String(num).padStart(3, '0')}`;
}

export function openExternalUrl(url: string): void {
  const clean = url.trim();
  if (!clean) return;
  const bridge = getAndroidBridge();
  if (bridge?.openExternalUrl) {
    try {
      if (bridge.openExternalUrl(clean)) {
        return;
      }
    } catch {
      // fall through
    }
  }
  const w = window as unknown as {
    runtime?: { BrowserOpenURL?: (u: string) => void };
    go?: { main?: { App?: { OpenExternalURL?: (u: string) => Promise<void> } } };
  };
  if (w.runtime?.BrowserOpenURL) {
    try {
      w.runtime.BrowserOpenURL(clean);
      return;
    } catch {
      // fall through
    }
  }
  if (w.go?.main?.App?.OpenExternalURL) {
    try {
      void w.go.main.App.OpenExternalURL(clean);
      return;
    } catch {
      // fall through
    }
  }
  window.open(clean, '_blank', 'noopener,noreferrer');
}

export async function copyTextSafe(text: string): Promise<boolean> {
  const bridge = getAndroidBridge();
  if (bridge?.copyToClipboard) {
    try {
      if (bridge.copyToClipboard(text)) {
        return true;
      }
    } catch {
      // fall through to browser clipboard
    }
  }
  try {
    if (navigator.clipboard && navigator.clipboard.writeText) {
      await navigator.clipboard.writeText(text);
      return true;
    }
  } catch {
    // fall through to execCommand fallback
  }
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.top = '-9999px';
    ta.style.left = '-9999px';
    document.body.appendChild(ta);
    ta.focus();
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return ok;
  } catch {
    return false;
  }
}

export async function pasteTextSafe(): Promise<string> {
  const bridge = getAndroidBridge();
  if (bridge?.readFromClipboard) {
    try {
      const val = bridge.readFromClipboard();
      if (val) return val;
    } catch {
      // fall through
    }
  }
  try {
    if (navigator.clipboard && navigator.clipboard.readText) {
      return await navigator.clipboard.readText();
    }
  } catch {
    // ignore clipboard permission errors
  }
  return '';
}

function sanitizeImageFilename(raw: string): string {
  const clean = raw.replace(/[\\/:*?"<>|\r\n]+/g, '_').trim() || 'sekailab-image.png';
  if (/\.(png|jpe?g|webp)$/i.test(clean)) return clean;
  return `${clean}.png`;
}

export async function blobToBase64(blob: Blob): Promise<string> {
  const dataUrl = await new Promise<string>((resolve, reject) => {
    const reader = new FileReader();
    reader.onloadend = () => resolve(String(reader.result || ''));
    reader.onerror = () => reject(reader.error || new Error('FileReader error'));
    reader.readAsDataURL(blob);
  });
  const commaIdx = dataUrl.indexOf(',');
  return commaIdx >= 0 ? dataUrl.slice(commaIdx + 1) : dataUrl;
}

function dataUrlToBlob(dataUrl: string): Blob {
  const parts = dataUrl.split(',');
  const header = parts[0] || '';
  const body = parts[1] || '';
  const mimeMatch = header.match(/data:([^;]+);/i);
  const mime = mimeMatch ? mimeMatch[1] : 'image/png';
  const binStr = atob(body);
  const bytes = new Uint8Array(binStr.length);
  for (let i = 0; i < binStr.length; i++) {
    bytes[i] = binStr.charCodeAt(i);
  }
  return new Blob([bytes], { type: mime });
}

export async function normalizeImageInput(input: Blob | string): Promise<{ blob: Blob; base64: string }> {
  if (typeof input === 'string') {
    const commaIdx = input.indexOf(',');
    const base64 = commaIdx >= 0 ? input.slice(commaIdx + 1) : input;
    const blob = dataUrlToBlob(input.startsWith('data:') ? input : `data:image/png;base64,${input}`);
    return { blob, base64 };
  }
  const base64 = await blobToBase64(input);
  return { blob: input, base64 };
}

export function canShareImage(): boolean {
  const bridge = getAndroidBridge();
  if (bridge?.shareImageFile) return true;
  return typeof navigator !== 'undefined' && typeof navigator.share === 'function';
}

export async function saveImageSafe(filename: string, input: Blob | string): Promise<'saved' | 'cancelled'> {
  const cleanName = sanitizeImageFilename(filename);
  const { blob, base64 } = await normalizeImageInput(input);

  const bridge = getAndroidBridge();
  if (bridge?.saveImageFile) {
    try {
      if (bridge.saveImageFile(cleanName, base64)) {
        return 'saved';
      }
    } catch {
      // fall through
    }
  }

  const w = window as unknown as {
    go?: { main?: { App?: { SaveImageFile?: (fname: string, b64: string) => Promise<string> } } };
  };
  if (w.go?.main?.App?.SaveImageFile) {
    try {
      const savedPath = await w.go.main.App.SaveImageFile(cleanName, base64);
      return savedPath ? 'saved' : 'cancelled';
    } catch {
      // fall through to browser download
    }
  }

  const objectUrl = URL.createObjectURL(blob);
  const a = document.createElement('a');
  a.href = objectUrl;
  a.download = cleanName;
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
  setTimeout(() => URL.revokeObjectURL(objectUrl), 1500);
  return 'saved';
}

export async function copyImageSafe(
  filename: string,
  blob: Blob,
  dataUrl?: string,
): Promise<'copied' | 'saved' | 'cancelled'> {
  const cleanName = sanitizeImageFilename(filename);
  const bridge = getAndroidBridge();
  if (bridge?.copyImageToClipboard) {
    try {
      const base64 = dataUrl && dataUrl.includes(',') ? dataUrl.split(',')[1] : await blobToBase64(blob);
      if (bridge.copyImageToClipboard(cleanName, base64)) {
        return 'copied';
      }
    } catch {
      // fall through
    }
  }

  try {
    const ClipItemCtor = (window as unknown as { ClipboardItem?: typeof ClipboardItem }).ClipboardItem;
    if (navigator.clipboard && 'write' in navigator.clipboard && ClipItemCtor) {
      await navigator.clipboard.write([new ClipItemCtor({ 'image/png': blob })]);
      return 'copied';
    }
  } catch {
    // fall through to save
  }

  return saveImageSafe(cleanName, blob);
}

export async function shareImageSafe(filename: string, input: Blob | string): Promise<boolean> {
  const cleanName = sanitizeImageFilename(filename);
  const { blob, base64 } = await normalizeImageInput(input);

  const bridge = getAndroidBridge();
  if (bridge?.shareImageFile) {
    try {
      if (bridge.shareImageFile(cleanName, base64)) {
        return true;
      }
    } catch {
      // fall through
    }
  }

  try {
    if (typeof navigator !== 'undefined' && typeof navigator.share === 'function') {
      const file = new File([blob], cleanName, { type: blob.type || 'image/png' });
      const canShareFn = (navigator as unknown as { canShare?: (data: ShareData) => boolean }).canShare;
      if (!canShareFn || canShareFn({ files: [file] })) {
        await navigator.share({ files: [file], title: cleanName });
        return true;
      }
    }
  } catch {
    // cancelled or unsupported
  }
  return false;
}

export function uploadFormDataWithProgress<T>(
  path: string,
  formData: FormData,
  onProgress: (pct: number) => void,
): Promise<T> {
  return new Promise<T>((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', `${getApiBaseUrl()}${path}`);
    const remote = getRemoteConnection();
    if (remote.enabled && remote.token) {
      xhr.setRequestHeader('X-Sekai-Token', remote.token);
    }
    xhr.upload.onprogress = (ev) => {
      if (ev.lengthComputable && ev.total > 0) {
        onProgress(Math.max(0, Math.min(100, Math.round((ev.loaded / ev.total) * 100))));
      }
    };
    xhr.onload = () => {
      const raw = xhr.responseText || '';
      if (xhr.status >= 200 && xhr.status < 300) {
        try {
          resolve((raw ? JSON.parse(raw) : undefined) as T);
        } catch (err) {
          reject(err);
        }
        return;
      }
      let msg = `HTTP ${xhr.status}`;
      try {
        const parsed = JSON.parse(raw);
        if (parsed?.error) msg = parsed.error;
      } catch {
        // ignore parse error
      }
      reject(new Error(msg));
    };
    xhr.onerror = () => reject(new Error('Network upload error'));
    xhr.onabort = () => reject(new Error('Upload aborted'));
    xhr.send(formData);
  });
}

export async function pollPackageJob(
  jobId: string,
  onUpdate?: (job: PackageJobStatus) => void,
): Promise<PackageJobStatus> {
  while (true) {
    const job = await apiFetch<PackageJobStatus>(`/api/packages/jobs/${encodeURIComponent(jobId)}`);
    onUpdate?.(job);
    if (job.done) {
      if (job.error) {
        throw new Error(job.error);
      }
      return job;
    }
    await new Promise((r) => setTimeout(r, 350));
  }
}

export function triggerPackageDownload(jobId: string, filename?: string): void {
  const url = resolveApiMediaUrl(`/api/packages/jobs/${encodeURIComponent(jobId)}/download`);
  const bridge = getAndroidBridge();
  if (bridge?.openExternalUrl) {
    openExternalUrl(url);
    return;
  }
  const a = document.createElement('a');
  a.href = url;
  if (filename) a.download = filename;
  a.rel = 'noopener';
  document.body.appendChild(a);
  a.click();
  document.body.removeChild(a);
}
