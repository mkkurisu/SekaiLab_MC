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
  openExternalUrl?: (url: string) => boolean;
  setMonitorTarget?: (baseUrl: string, token: string) => void;
  stopLocalService(): void;
  requestBatteryUnrestricted(): void;
}

export function getAndroidBridge(): AndroidBridge | null {
  const w = window as unknown as { SekaiAndroid?: AndroidBridge };
  return w.SekaiAndroid || null;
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
      // fall through to window.open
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
