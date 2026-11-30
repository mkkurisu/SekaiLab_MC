import React, { useEffect, useState } from 'react';
import { Archive, Check, Download, Globe2, Loader2, RotateCcw, Trash2, Upload } from 'lucide-react';
import { apiFetch, formatBytes, getApiBaseUrl } from '../lib/api';
import { Lang, translations } from '../lib/i18n';
import { BackupInfo, ServerInstance, WorldInfo } from '../types';
import { WorldlineGraph } from '../components/WorldlineGraph';

interface Props {
  server: ServerInstance | null;
  lang: Lang;
  onRefresh: () => void;
}

export const WorldsPage: React.FC<Props> = ({ server, lang, onRefresh }) => {
  const t = translations[lang].worlds;
  const [worlds, setWorlds] = useState<WorldInfo[]>([]);
  const [backups, setBackups] = useState<BackupInfo[]>([]);
  const [busy, setBusy] = useState(false);
  const [status, setStatus] = useState<{ type: 'success' | 'error'; text: string } | null>(null);

  useEffect(() => {
    setStatus(null);
    if (server) loadAll();
  }, [server?.id]);

  const loadAll = async () => {
    if (!server) return;
    try {
      const [w, b] = await Promise.all([
        apiFetch<WorldInfo[]>(`/api/servers/${server.id}/worlds`),
        apiFetch<BackupInfo[]>(`/api/servers/${server.id}/backups`),
      ]);
      setWorlds(w || []);
      setBackups(b || []);
    } catch {
      // ignore transient poll error
    }
  };

  const handleImport = async (file: File) => {
    if (!server) return;
    setBusy(true);
    setStatus(null);
    try {
      const fd = new FormData();
      fd.append('file', file);
      fd.append('name', file.name.replace(/\.(zip|mcworld)$/i, ''));
      const res = await apiFetch<{ name: string }>(`/api/servers/${server.id}/worlds/import`, {
        method: 'POST',
        body: fd,
      });
      setStatus({ type: 'success', text: `${t.importedMsg} ${res.name}` });
      await loadAll();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.importErr });
    } finally {
      setBusy(false);
    }
  };

  const switchWorld = async (name: string) => {
    if (!server) return;
    setStatus(null);
    try {
      await apiFetch(`/api/servers/${server.id}/worlds/switch`, {
        method: 'POST',
        body: JSON.stringify({ name }),
      });
      setStatus({ type: 'success', text: `${t.switchedPrefix} "${name}" ${t.switchedSuffix}` });
      await loadAll();
      onRefresh();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.switchErr });
    }
  };

  const createBackup = async (worldName?: string) => {
    if (!server) return;
    setBusy(true);
    setStatus(null);
    try {
      const b = await apiFetch<BackupInfo>(`/api/servers/${server.id}/backups`, {
        method: 'POST',
        body: JSON.stringify({ worldName: worldName || server.activeWorld }),
      });
      setStatus({ type: 'success', text: `${t.backupCreatedMsg} ${b.filename}` });
      await loadAll();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.backupErr });
    } finally {
      setBusy(false);
    }
  };

  const restoreBackup = async (filename: string) => {
    if (!server) return;
    setBusy(true);
    setStatus(null);
    try {
      await apiFetch(`/api/servers/${server.id}/backups/${encodeURIComponent(filename)}/restore`, { method: 'POST' });
      setStatus({ type: 'success', text: `${t.restoredMsg} ${filename}` });
      await loadAll();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.restoreErr });
    } finally {
      setBusy(false);
    }
  };

  const deleteWorld = async (name: string) => {
    if (!server) return;
    setStatus(null);
    try {
      await apiFetch(`/api/servers/${server.id}/worlds/${encodeURIComponent(name)}`, { method: 'DELETE' });
      await loadAll();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.deleteErr });
    }
  };

  const deleteBackup = async (filename: string) => {
    if (!server) return;
    setStatus(null);
    try {
      await apiFetch(`/api/servers/${server.id}/backups/${encodeURIComponent(filename)}`, { method: 'DELETE' });
      await loadAll();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.deleteBackupErr });
    }
  };

  if (!server) {
    return <div className="glass-card rounded-2xl p-8 text-center text-sm text-slate-400">{t.selectServerFirst}</div>;
  }

  return (
    <div className="space-y-5">
      <div className="glass-panel flex flex-wrap items-center justify-between gap-3 rounded-3xl p-5">
        <div>
          <h2 className="flex items-center gap-2 text-lg font-bold text-white">
            <Globe2 className="h-5 w-5 text-emerald-400" />
            {t.title}
          </h2>
          <p className="mt-1 text-xs text-slate-400">{t.subtitle}</p>
        </div>

        <div className="flex flex-wrap gap-2">
          <button
            disabled={busy}
            onClick={() => createBackup()}
            className="flex items-center gap-2 rounded-xl border border-emerald-500/30 bg-emerald-500/15 px-4 py-2 text-xs font-semibold text-emerald-300 hover:bg-emerald-500/25"
          >
            {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Archive className="h-4 w-4" />}
            {t.quickBackup}
          </button>
          <label className="flex cursor-pointer items-center gap-2 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-4 py-2 text-xs font-semibold text-slate-950 hover:brightness-110">
            <Upload className="h-4 w-4" />
            <span>{t.uploadWorld}</span>
            <input
              type="file"
              className="hidden"
              accept=".zip,.mcworld"
              onChange={(e) => {
                const f = e.target.files?.[0];
                e.target.value = '';
                if (f) handleImport(f);
              }}
            />
          </label>
        </div>
      </div>

      {status && (
        <div
          className={`rounded-2xl border px-4 py-2.5 text-sm ${
            status.type === 'error'
              ? 'border-rose-500/30 bg-rose-500/10 text-rose-200'
              : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200'
          }`}
        >
          {status.text}
        </div>
      )}

      <WorldlineGraph server={server} lang={lang} onServerRefresh={onRefresh} />

      <div className="grid gap-4 md:grid-cols-2">
        <div className="glass-card rounded-2xl p-5">
          <h3 className="mb-3 text-sm font-semibold text-white">{t.loadedWorlds}</h3>
          {worlds.length === 0 ? (
            <p className="py-6 text-center text-xs text-slate-500">{t.noWorlds}</p>
          ) : (
            <div className="space-y-2.5">
              {worlds.map((w) => (
                <div key={w.name} className="flex items-center justify-between gap-3 rounded-xl border border-white/10 bg-slate-950/60 p-3.5">
                  <div>
                    <div className="flex items-center gap-2">
                      <span className="font-semibold text-white">{w.name}</span>
                      {w.active && (
                        <span className="rounded-full bg-emerald-500/20 px-2 py-0.5 text-[10px] font-semibold text-emerald-300">{t.activeBadge}</span>
                      )}
                    </div>
                    <div className="mt-0.5 text-xs text-slate-400">{formatBytes(w.sizeBytes)} • {w.edition}</div>
                  </div>
                  <div className="flex items-center gap-1.5">
                    {!w.active && (
                      <button
                        onClick={() => switchWorld(w.name)}
                        className="flex items-center gap-1 rounded-lg bg-emerald-500/20 px-2.5 py-1.5 text-xs font-medium text-emerald-300 hover:bg-emerald-500/30"
                      >
                        <Check className="h-3.5 w-3.5" /> {t.selectBtn}
                      </button>
                    )}
                    <a
                      href={`${getApiBaseUrl()}/api/servers/${server.id}/worlds/${encodeURIComponent(w.name)}/export`}
                      className="rounded-lg bg-white/5 p-1.5 text-slate-300 hover:bg-white/10"
                      title={t.downloadZipTitle}
                    >
                      <Download className="h-3.5 w-3.5" />
                    </a>
                    {!w.active && (
                      <button
                        onClick={() => deleteWorld(w.name)}
                        className="rounded-lg bg-rose-500/15 p-1.5 text-rose-300 hover:bg-rose-500/25"
                      >
                        <Trash2 className="h-3.5 w-3.5" />
                      </button>
                    )}
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>

        <div className="glass-card rounded-2xl p-5">
          <h3 className="mb-3 text-sm font-semibold text-white">{t.backupsTitle} ({backups.length})</h3>
          {backups.length === 0 ? (
            <p className="py-6 text-center text-xs text-slate-500">{t.noBackups}</p>
          ) : (
            <div className="space-y-2.5">
              {backups.map((b) => (
                <div key={b.filename} className="flex items-center justify-between gap-3 rounded-xl border border-white/10 bg-slate-950/60 p-3.5">
                  <div className="min-w-0">
                    <div className="truncate text-sm font-medium text-white">{b.filename}</div>
                    <div className="text-xs text-slate-400">
                      {formatBytes(b.sizeBytes)} • {new Date(b.createdAt).toLocaleString()}
                    </div>
                  </div>
                  <div className="flex items-center gap-1.5">
                    <button
                      onClick={() => restoreBackup(b.filename)}
                      className="flex items-center gap-1 rounded-lg bg-cyan-500/20 px-2.5 py-1.5 text-xs font-medium text-cyan-300 hover:bg-cyan-500/30"
                    >
                      <RotateCcw className="h-3.5 w-3.5" /> {t.restoreBtn}
                    </button>
                    <button
                      onClick={() => deleteBackup(b.filename)}
                      className="rounded-lg bg-rose-500/15 p-1.5 text-rose-300 hover:bg-rose-500/25"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}
        </div>
      </div>
    </div>
  );
};
