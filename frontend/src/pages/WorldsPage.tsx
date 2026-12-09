import React, { useEffect, useState } from 'react';
import { Archive, Check, Download, Globe2, Loader2, Package, RotateCcw, Trash2, Upload } from 'lucide-react';
import { apiFetch, formatBytes, getApiBaseUrl, pollPackageJob, triggerPackageDownload, uploadFormDataWithProgress } from '../lib/api';
import { Lang, translations } from '../lib/i18n';
import { BackupInfo, PackageJobStatus, ServerInstance, WorldInfo } from '../types';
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
  const [pkgJob, setPkgJob] = useState<PackageJobStatus | null>(null);
  const [pkgBusy, setPkgBusy] = useState(false);
  const [worldlineRefreshKey, setWorldlineRefreshKey] = useState(0);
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
      setWorldlineRefreshKey((k) => k + 1);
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

  const handleExportSLWP = async () => {
    if (!server) return;
    setPkgBusy(true);
    setStatus(null);
    setPkgJob(null);
    try {
      const started = await apiFetch<PackageJobStatus>(`/api/servers/${server.id}/packages/export`, {
        method: 'POST',
        body: JSON.stringify({ type: 'slwp', worldName: server.activeWorld }),
      });
      setPkgJob(started);
      const done = await pollPackageJob(started.id, (j) => setPkgJob(j));
      setPkgJob(done);
      setStatus({ type: 'success', text: `${t.slwpDoneMsg} ${done.filename || ''}` });
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.backupErr });
    } finally {
      setPkgBusy(false);
    }
  };

  const handleImportSLWP = async (file: File) => {
    if (!server) return;
    setPkgBusy(true);
    setStatus(null);
    setPkgJob(null);
    try {
      const fd = new FormData();
      fd.append('targetServerId', server.id);
      fd.append('file', file);
      const started = await uploadFormDataWithProgress<PackageJobStatus>('/api/packages/import', fd, (upPct) => {
        setPkgJob({
          id: 'uploading',
          kind: 'import',
          packageType: 'slwp',
          phase: 'scanning',
          percent: Math.round(upPct * 0.45),
          processedBytes: 0,
          totalBytes: file.size,
          processedFiles: 0,
          totalFiles: 0,
          done: false,
          updatedAt: new Date().toISOString(),
        });
      });
      setPkgJob(started);
      const done = await pollPackageJob(started.id, (j) => setPkgJob({ ...j, percent: 45 + Math.round((j.percent || 0) * 0.55) }));
      setPkgJob(done);
      setStatus({ type: 'success', text: `${t.importedMsg} ${done.serverName || file.name}` });
      await loadAll();
      onRefresh();
      setWorldlineRefreshKey((k) => k + 1);
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.importErr });
    } finally {
      setPkgBusy(false);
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
            disabled={busy || pkgBusy}
            onClick={() => createBackup()}
            className="flex items-center gap-2 rounded-xl border border-emerald-500/30 bg-emerald-500/15 px-4 py-2 text-xs font-semibold text-emerald-300 hover:bg-emerald-500/25"
          >
            {busy ? <Loader2 className="h-4 w-4 animate-spin" /> : <Archive className="h-4 w-4" />}
            {t.quickBackup}
          </button>
          <button
            disabled={busy || pkgBusy || server.status === 'online' || server.status === 'starting'}
            onClick={() => void handleExportSLWP()}
            className="flex items-center gap-2 rounded-xl border border-violet-500/30 bg-violet-500/15 px-3.5 py-2 text-xs font-semibold text-violet-200 hover:bg-violet-500/25 disabled:opacity-45"
          >
            {pkgBusy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Package className="h-3.5 w-3.5" />}
            {t.exportSlwpBtn}
          </button>
          <label
            className={`flex cursor-pointer items-center gap-2 rounded-xl border border-cyan-500/30 bg-cyan-500/15 px-3.5 py-2 text-xs font-semibold text-cyan-200 hover:bg-cyan-500/25 ${
              pkgBusy || server.status === 'online' || server.status === 'starting' ? 'pointer-events-none opacity-45' : ''
            }`}
          >
            <Upload className="h-3.5 w-3.5" />
            <span>{t.importSlwpBtn}</span>
            <input
              type="file"
              className="hidden"
              accept=".slwp,.zip"
              disabled={pkgBusy || server.status === 'online' || server.status === 'starting'}
              onChange={(e) => {
                const f = e.target.files?.[0];
                e.target.value = '';
                if (f) void handleImportSLWP(f);
              }}
            />
          </label>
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

      {pkgJob && (
        <div className="glass-card rounded-2xl border border-violet-500/30 p-3.5">
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
            <span className="font-semibold text-violet-200">
              .SLWP {pkgJob.filename || ''} ({pkgJob.phase})
            </span>
            <div className="flex items-center gap-2">
              {pkgJob.totalBytes > 0 && (
                <span className="font-mono text-[11px] text-slate-400">
                  {formatBytes(pkgJob.processedBytes)} / {formatBytes(pkgJob.totalBytes)}
                </span>
              )}
              <span className="font-mono font-bold text-white">{pkgJob.percent}%</span>
              {pkgJob.done && !pkgJob.error && pkgJob.kind === 'export' && (
                <button
                  type="button"
                  onClick={() => triggerPackageDownload(pkgJob.id, pkgJob.filename)}
                  className="flex items-center gap-1 rounded-lg bg-emerald-500 px-2.5 py-1 text-[11px] font-bold text-slate-950 hover:brightness-110"
                >
                  <Download className="h-3 w-3" />
                  {t.downloadZipTitle}
                </button>
              )}
            </div>
          </div>
          <div className="mt-2 h-1.5 overflow-hidden rounded-full bg-slate-800">
            <div className="h-full rounded-full bg-gradient-to-r from-violet-500 to-cyan-400 transition-all" style={{ width: `${pkgJob.percent}%` }} />
          </div>
        </div>
      )}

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

      <WorldlineGraph server={server} lang={lang} onServerRefresh={onRefresh} refreshTrigger={worldlineRefreshKey} />

      <div className="grid gap-4 md:grid-cols-2">
        <div className="glass-card rounded-2xl p-5">
          <h3 className="mb-3 text-sm font-semibold text-white">{t.loadedWorlds}</h3>
          {worlds.length === 0 ? (
            <p className="py-6 text-center text-xs text-slate-500">{t.noWorlds}</p>
          ) : (
            <div className="space-y-2.5">
              {worlds.map((w) => {
                const isDefaultWorld = w.active && (w.name === 'world' || w.name === 'Bedrock level');
                const primaryLabel = w.displayName || (isDefaultWorld ? server.name : w.name);
                const showFolderBadge = primaryLabel !== w.name;
                return (
                <div key={w.name} className="flex items-center justify-between gap-3 rounded-xl border border-white/10 bg-slate-950/60 p-3.5">
                  <div>
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="font-semibold text-white">{primaryLabel}</span>
                      {showFolderBadge && (
                        <span className="rounded-md border border-white/10 bg-white/5 px-1.5 py-0.5 font-mono text-[10px] text-slate-400">{w.name}</span>
                      )}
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
                );
              })}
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
