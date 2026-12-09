import React, { useEffect, useRef, useState } from 'react';
import { motion, AnimatePresence } from 'framer-motion';
import { Check, Cpu, Gamepad2, Globe2, Loader2, Layers, MapPin, PackageOpen, Sparkles, Sprout, Upload, X } from 'lucide-react';
import { apiFetch, formatBytes, getRemoteConnection, pollPackageJob, uploadFormDataWithProgress } from '../lib/api';
import { registerBackHandler } from '../lib/backNav';
import { Lang, translations } from '../lib/i18n';
import { SEED_PRESETS } from '../lib/seeds';
import { EngineDescriptor, EngineType, JVMPreset, PackageJobStatus, ServerInstance } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  lang: Lang;
  isAndroid: boolean;
  javaDetected?: boolean;
  existingServers?: ServerInstance[];
  onEnsureJava?: (onReady: () => void) => void;
  onCreated: (inst: ServerInstance) => void;
}

type ModeChoice = 'crossplay' | 'java' | 'bedrock';

export const CreateServerModal: React.FC<Props> = ({ open, onClose, lang, isAndroid, javaDetected, existingServers = [], onEnsureJava, onCreated }) => {
  const t = translations[lang].wizard;
  const [step, setStep] = useState<1 | 2 | 3>(1);
  const [mode, setMode] = useState<ModeChoice>('crossplay');
  const [engines, setEngines] = useState<EngineDescriptor[]>([]);
  const [selectedEngine, setSelectedEngine] = useState<EngineType>('paper');
  const [versions, setVersions] = useState<string[]>([]);
  const [selectedVersion, setSelectedVersion] = useState<string>('');
  const [loadingVersions, setLoadingVersions] = useState(false);

  const [name, setName] = useState('SekaiLab SMP');
  const [worldSeed, setWorldSeed] = useState('');
  const [autoPinSpawn, setAutoPinSpawn] = useState(true);
  const [memoryMB, setMemoryMB] = useState(2048);
  const [jvmPreset, setJvmPreset] = useState<JVMPreset>('aikar');
  const [javaPort, setJavaPort] = useState(25565);
  const [bedrockPort, setBedrockPort] = useState(19132);
  const [viaVersion, setViaVersion] = useState(true);
  const [offlineMode, setOfflineMode] = useState(true);
  const [allowCustomSkins, setAllowCustomSkins] = useState(true);
  const [eulaAccepted, setEulaAccepted] = useState(true);
  const [submitting, setSubmitting] = useState(false);
  const [importingPkg, setImportingPkg] = useState(false);
  const [importName, setImportName] = useState('');
  const [importPct, setImportPct] = useState(0);
  const [importStage, setImportStage] = useState('');
  const [importJob, setImportJob] = useState<PackageJobStatus | null>(null);
  const [importWarnings, setImportWarnings] = useState<string[]>([]);
  const [error, setError] = useState('');

  const scrollBodyRef = useRef<HTMLDivElement | null>(null);
  const versionsCacheRef = useRef<Record<string, string[]>>({});

  useEffect(() => {
    if (!open) return;
    return registerBackHandler(() => {
      onClose();
      return true;
    });
  }, [open, onClose]);

  useEffect(() => {
    if (!open) return;
    setStep(1);
    setWorldSeed('');
    setAutoPinSpawn(true);
    setImportingPkg(false);
    setImportName('');
    setImportPct(0);
    setImportStage('');
    setImportJob(null);
    setImportWarnings([]);
    setError('');

    const usedJava = new Set<number>();
    const usedBedrock = new Set<number>();
    for (const s of existingServers) {
      if (s.javaPort > 0) usedJava.add(s.javaPort);
      if (s.bedrockPort > 0) usedBedrock.add(s.bedrockPort);
      if (s.crossPlay?.bedrockPort && s.crossPlay.bedrockPort > 0) usedBedrock.add(s.crossPlay.bedrockPort);
    }
    let nextJava = 25565;
    while (usedJava.has(nextJava) && nextJava < 65535) nextJava += 1;
    let nextBedrock = 19132;
    while (usedBedrock.has(nextBedrock) && nextBedrock < 65535) nextBedrock += 1;
    setJavaPort(nextJava);
    setBedrockPort(nextBedrock);

    if (engines.length > 0) return;
    apiFetch<EngineDescriptor[]>('/api/catalog/engines')
      .then(setEngines)
      .catch((e) => setError(e.message));
  }, [open]);

  useEffect(() => {
    scrollBodyRef.current?.scrollTo({ top: 0, behavior: 'auto' });
  }, [step]);

  const filteredEngines = engines.filter((e) => {
    if (isAndroid && !e.supportedOnAndroid) return false;
    if (mode === 'crossplay') return e.supportsCrossPlay;
    if (mode === 'java') return e.edition === 'java';
    return e.edition === 'bedrock';
  });

  useEffect(() => {
    if (filteredEngines.length > 0 && !filteredEngines.some((e) => e.id === selectedEngine)) {
      setSelectedEngine(filteredEngines[0].id);
    }
  }, [mode, engines]);

  useEffect(() => {
    if (!open || step !== 2 || !selectedEngine) return;
    setError('');
    const cached = versionsCacheRef.current[selectedEngine];
    if (cached && cached.length > 0) {
      setVersions(cached);
      setSelectedVersion(cached[0]);
      setLoadingVersions(false);
      return;
    }
    let cancelled = false;
    setLoadingVersions(true);
    setVersions([]);
    apiFetch<string[]>(`/api/catalog/versions/${selectedEngine}`)
      .then((list) => {
        if (cancelled) return;
        const safe = list || [];
        versionsCacheRef.current[selectedEngine] = safe;
        setVersions(safe);
        if (safe.length > 0) setSelectedVersion(safe[0]);
      })
      .catch((e) => {
        if (!cancelled) setError(e.message);
      })
      .finally(() => {
        if (!cancelled) setLoadingVersions(false);
      });
    return () => {
      cancelled = true;
    };
  }, [open, step, selectedEngine]);

  const doCreateAndInstall = async () => {
    setSubmitting(true);
    setError('');
    try {
      const created = await apiFetch<ServerInstance>('/api/servers', {
        method: 'POST',
        body: JSON.stringify({
          name: name.trim(),
          worldSeed: worldSeed.trim(),
          spawnBiome: autoPinSpawn && matchedPreset?.spawnBiome ? matchedPreset.spawnBiome : undefined,
          spawnCoords: autoPinSpawn && matchedPreset?.spawnCoords ? matchedPreset.spawnCoords : undefined,
          engine: selectedEngine,
          mcVersion: selectedVersion || 'latest',
          crossPlay: {
            enabled: mode === 'crossplay',
            bedrockPort,
            floodgate: true,
            viaVersion: mode === 'crossplay' && viaVersion,
          },
          javaPort,
          bedrockPort,
          memoryMB,
          jvmPreset,
          offlineMode,
          allowCustomSkins,
          eulaAccepted,
          autoRestart: false,
        }),
      });
      await apiFetch(`/api/servers/${created.id}/install`, { method: 'POST' });
      onCreated(created);
      onClose();
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : t.errGeneric);
    } finally {
      setSubmitting(false);
    }
  };

  const handleImportSLSF = async (file: File) => {
    setImportingPkg(true);
    setError('');
    setImportWarnings([]);
    setImportPct(2);
    setImportStage(t.importServerUploading);
    try {
      const fd = new FormData();
      if (importName.trim()) {
        fd.append('name', importName.trim());
      }
      fd.append('file', file);

      const started = await uploadFormDataWithProgress<PackageJobStatus>('/api/packages/import', fd, (upPct) => {
        setImportPct(Math.max(3, Math.round(upPct * 0.45)));
      });
      setImportJob(started);
      setImportStage(t.importServerExtracting);

      const finished = await pollPackageJob(started.id, (job) => {
        setImportJob(job);
        const p = Math.max(45, Math.min(92, 45 + Math.round((job.percent || 0) * 0.47)));
        setImportPct(p);
      });
      if (finished.warnings && finished.warnings.length > 0) {
        setImportWarnings(finished.warnings);
      }

      if (finished.serverId) {
        setImportStage(t.importServerInstallingEngine);
        setImportPct(95);
        try {
          await apiFetch(`/api/servers/${finished.serverId}/install`, { method: 'POST' });
        } catch {
          // Offline or deferred runtime install: imported instance still appears in panel.
        }
        const list = await apiFetch<ServerInstance[]>('/api/servers');
        const created = list.find((s) => s.id === finished.serverId);
        setImportPct(100);
        setImportStage(t.importServerDone);
        if (created) {
          onCreated(created);
          if (!finished.warnings || finished.warnings.length === 0) {
            onClose();
          }
        }
      }
    } catch (e: unknown) {
      setError(e instanceof Error ? e.message : t.importServerErr);
    } finally {
      setImportingPkg(false);
    }
  };

  const handleSubmit = async () => {
    if (!name.trim()) {
      setError(t.errNameRequired);
      return;
    }
    if (selectedEngine !== 'bds' && selectedEngine !== 'powernukkitx' && !eulaAccepted) {
      setError(t.errEulaRequired);
      return;
    }
    if (selectedEngine !== 'bds' && !javaDetected && !getRemoteConnection().enabled && onEnsureJava) {
      onEnsureJava(() => {
        void doCreateAndInstall();
      });
      return;
    }
    await doCreateAndInstall();
  };

  const selectedEngineDesc = filteredEngines.find((e) => e.id === selectedEngine);
  const trimmedSeed = worldSeed.trim();
  const matchedPreset = SEED_PRESETS.find((p) => p.seed !== '' && p.seed === trimmedSeed);

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-3 sm:p-4 backdrop-blur-md"
        >
          <motion.div
            initial={{ y: 20, opacity: 0, scale: 0.97 }}
            animate={{ y: 0, opacity: 1, scale: 1 }}
            exit={{ y: 20, opacity: 0, scale: 0.97 }}
            className="glass-panel flex max-h-[92vh] w-full max-w-2xl flex-col overflow-hidden rounded-3xl"
          >
            <div className="flex items-center justify-between border-b border-white/10 px-5 py-3.5 sm:px-6 sm:py-4">
              <div>
                <h2 className="text-base font-bold text-white sm:text-lg">{t.title}</h2>
                <div className="mt-1 flex items-center gap-2 text-xs text-slate-400">
                  <span className={step === 1 ? 'font-semibold text-emerald-400' : ''}>{t.step1}</span>
                  <span>•</span>
                  <span className={step === 2 ? 'font-semibold text-emerald-400' : ''}>{t.step2}</span>
                  <span>•</span>
                  <span className={step === 3 ? 'font-semibold text-emerald-400' : ''}>{t.step3}</span>
                </div>
              </div>
              <button onClick={onClose} className="rounded-xl p-2 text-slate-400 hover:bg-white/10 hover:text-white">
                <X className="h-5 w-5" />
              </button>
            </div>

            <div ref={scrollBodyRef} className="flex-1 overflow-y-auto p-4 sm:p-6">
              {error && (
                <div className="mb-4 rounded-xl border border-rose-500/30 bg-rose-500/10 px-4 py-2.5 text-sm text-rose-300">
                  {error}
                </div>
              )}

              {step === 1 && (
                <div className="grid gap-3">
                  {/* Top Priority: Portable .slsf Server Import */}
                  <div className="rounded-2xl border border-violet-500/35 bg-gradient-to-br from-violet-500/15 via-slate-900/60 to-cyan-500/10 p-4">
                    <div className="flex flex-wrap items-start justify-between gap-3">
                      <div className="flex items-start gap-3">
                        <div className="rounded-xl bg-violet-500/20 p-2.5 text-violet-300">
                          <PackageOpen className="h-5 w-5" />
                        </div>
                        <div>
                          <div className="flex flex-wrap items-center gap-2">
                            <span className="font-semibold text-white">{t.importServerTitle}</span>
                            <span className="rounded-full bg-violet-500/20 px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wider text-violet-200">
                              {t.importServerBadge}
                            </span>
                          </div>
                          <p className="mt-1 text-xs leading-relaxed text-slate-300">{t.importServerDesc}</p>
                        </div>
                      </div>
                    </div>

                    <div className="mt-3 flex flex-wrap items-center gap-2">
                      <input
                        type="text"
                        disabled={importingPkg}
                        value={importName}
                        onChange={(e) => setImportName(e.target.value)}
                        placeholder={t.importServerNamePlaceholder}
                        className="min-w-[200px] flex-1 rounded-xl border border-white/15 bg-slate-950/75 px-3 py-2 text-xs text-white outline-none focus:border-violet-400 disabled:opacity-60"
                      />
                      <label
                        className={`flex cursor-pointer items-center gap-2 rounded-xl bg-gradient-to-r from-violet-500 to-cyan-500 px-4 py-2 text-xs font-bold text-slate-950 shadow-lg shadow-violet-500/20 hover:brightness-110 ${
                          importingPkg ? 'pointer-events-none opacity-60' : ''
                        }`}
                      >
                        {importingPkg ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Upload className="h-3.5 w-3.5" />}
                        <span>{t.importServerBtn}</span>
                        <input
                          type="file"
                          className="hidden"
                          accept=".slsf,.zip"
                          disabled={importingPkg}
                          onChange={(e) => {
                            const f = e.target.files?.[0];
                            e.target.value = '';
                            if (f) void handleImportSLSF(f);
                          }}
                        />
                      </label>
                    </div>

                    {(importingPkg || importPct > 0) && (
                      <div className="mt-3 space-y-1.5 rounded-xl border border-white/10 bg-slate-950/70 p-3">
                        <div className="flex items-center justify-between text-[11px]">
                          <span className="font-semibold text-cyan-200">{importStage}</span>
                          <span className="font-mono font-bold text-white">{importPct}%</span>
                        </div>
                        <div className="h-2 overflow-hidden rounded-full bg-slate-800">
                          <div
                            className="h-full rounded-full bg-gradient-to-r from-violet-500 to-cyan-400 transition-all duration-200"
                            style={{ width: `${importPct}%` }}
                          />
                        </div>
                        {importJob && importJob.totalBytes > 0 && (
                          <div className="flex items-center justify-between font-mono text-[10px] text-slate-400">
                            <span className="truncate">{importJob.currentFile || importJob.filename || ''}</span>
                            <span className="shrink-0">
                              {formatBytes(importJob.processedBytes)} / {formatBytes(importJob.totalBytes)}
                            </span>
                          </div>
                        )}
                      </div>
                    )}

                    {importWarnings.length > 0 && (
                      <div className="mt-2.5 space-y-1 rounded-xl border border-amber-500/35 bg-amber-500/15 px-3 py-2 text-xs text-amber-200">
                        {importWarnings.map((w, idx) => (
                          <div key={idx}>{w}</div>
                        ))}
                      </div>
                    )}
                  </div>

                  {[
                    {
                      id: 'crossplay' as ModeChoice,
                      icon: Globe2,
                      badge: t.recommended,
                      title: t.modeCrossplay,
                      desc: t.modeCrossplayDesc,
                      accent: 'from-emerald-500/20 to-cyan-500/10 border-emerald-500/40',
                    },
                    {
                      id: 'java' as ModeChoice,
                      icon: Layers,
                      title: t.modeJava,
                      desc: t.modeJavaDesc,
                      accent: 'from-indigo-500/20 to-violet-500/10 border-indigo-500/40',
                    },
                    {
                      id: 'bedrock' as ModeChoice,
                      icon: Gamepad2,
                      title: t.modeBedrock,
                      desc: t.modeBedrockDesc,
                      accent: 'from-cyan-500/20 to-sky-500/10 border-cyan-500/40',
                    },
                  ].map((item) => {
                    const Icon = item.icon;
                    const active = mode === item.id;
                    return (
                      <button
                        key={item.id}
                        onClick={() => setMode(item.id)}
                        className={`flex items-start gap-4 rounded-2xl border p-4 text-left transition-all ${
                          active
                            ? `bg-gradient-to-br ${item.accent} shadow-lg`
                            : 'border-white/10 bg-slate-900/40 hover:border-white/20 hover:bg-slate-800/50'
                        }`}
                      >
                        <div className={`rounded-xl p-3 ${active ? 'bg-emerald-500/20 text-emerald-300' : 'bg-white/5 text-slate-400'}`}>
                          <Icon className="h-6 w-6" />
                        </div>
                        <div className="flex-1">
                          <div className="flex items-center gap-2">
                            <span className="font-semibold text-white">{item.title}</span>
                            {item.badge && (
                              <span className="rounded-full bg-emerald-500/20 px-2 py-0.5 text-[10px] font-semibold uppercase tracking-wider text-emerald-300">
                                {item.badge}
                              </span>
                            )}
                          </div>
                          <p className="mt-1 text-xs leading-relaxed text-slate-400">{item.desc}</p>
                        </div>
                        {active && <Check className="mt-1 h-5 w-5 text-emerald-400" />}
                      </button>
                    );
                  })}
                </div>
              )}

              {step === 2 && (
                <div className="space-y-4">
                  {/* Pinned AT TOP so Android/mobile users never miss or skip Version selection */}
                  <div className="rounded-2xl border border-emerald-500/40 bg-emerald-500/10 p-3.5 sm:p-4">
                    <div className="mb-2 flex flex-wrap items-center justify-between gap-2">
                      <label className="text-xs font-bold uppercase tracking-wide text-emerald-300">
                        {t.engineVersionLabel}
                        {selectedEngineDesc ? ` (${selectedEngineDesc.name})` : ''}
                      </label>
                      <span className="rounded-full bg-emerald-500/20 px-2 py-0.5 text-[10px] font-semibold text-emerald-200">
                        {t.versionBadgeHint}
                      </span>
                    </div>
                    {loadingVersions ? (
                      <div className="flex items-center gap-2 rounded-xl border border-white/10 bg-slate-950/70 px-4 py-2.5 text-sm text-slate-300">
                        <Loader2 className="h-4 w-4 animate-spin text-emerald-400" />
                        {t.loadingVersions}
                      </div>
                    ) : (
                      <select
                        value={selectedVersion}
                        onChange={(e) => setSelectedVersion(e.target.value)}
                        className="w-full rounded-xl border border-emerald-500/35 bg-slate-950/90 px-4 py-2.5 text-sm font-semibold text-white outline-none focus:border-emerald-400"
                      >
                        {versions.map((v) => (
                          <option key={v} value={v}>
                            {v}
                          </option>
                        ))}
                      </select>
                    )}
                  </div>

                  <div>
                    <div className="mb-2 text-xs font-medium text-slate-400">{t.engineLabel}</div>
                    <div className="grid gap-2.5 sm:grid-cols-2">
                      {filteredEngines.map((eng) => {
                        const active = eng.id === selectedEngine;
                        return (
                          <button
                            key={eng.id}
                            onClick={() => setSelectedEngine(eng.id)}
                            className={`rounded-2xl border p-3 text-left transition-all sm:p-3.5 ${
                              active
                                ? 'border-emerald-500/50 bg-emerald-500/10'
                                : 'border-white/10 bg-slate-900/40 hover:border-white/20'
                            }`}
                          >
                            <div className="flex items-center justify-between">
                              <span className="font-semibold text-white">{eng.name}</span>
                              {active && <Check className="h-4 w-4 text-emerald-400" />}
                            </div>
                            <p className="mt-1 text-xs text-slate-400">
                              {lang === 'tr' ? eng.descriptionTr : eng.descriptionEn}
                            </p>
                          </button>
                        );
                      })}
                    </div>
                  </div>
                </div>
              )}

              {step === 3 && (
                <div className="space-y-4">
                  <div>
                    <label className="mb-1.5 block text-xs font-medium text-slate-300">{t.serverName}</label>
                    <input
                      value={name}
                      onChange={(e) => setName(e.target.value)}
                      className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-4 py-2.5 text-sm text-white outline-none focus:border-emerald-500"
                      placeholder="SekaiLab SMP"
                    />
                  </div>

                  {/* Bedrock-style Seed Picker + Custom Seed */}
                  <div className="space-y-2.5 rounded-2xl border border-white/10 bg-slate-950/50 p-3.5 sm:p-4">
                    <div className="flex items-center justify-between gap-2">
                      <label className="flex items-center gap-1.5 text-xs font-semibold text-white">
                        <Sprout className="h-4 w-4 text-emerald-400" />
                        {t.seedTitle}
                      </label>
                      {trimmedSeed !== '' && (
                        <button
                          type="button"
                          onClick={() => setWorldSeed('')}
                          className="text-[11px] font-medium text-slate-400 hover:text-white"
                        >
                          {t.seedClear}
                        </button>
                      )}
                    </div>
                    <input
                      value={worldSeed}
                      onChange={(e) => setWorldSeed(e.target.value)}
                      placeholder={t.seedPlaceholder}
                      className="w-full rounded-xl border border-white/10 bg-slate-950/90 px-3.5 py-2 font-mono text-xs text-white outline-none focus:border-emerald-500"
                    />
                    <p className="text-[11px] text-slate-400">{t.seedParityHint}</p>
                    <div className="grid grid-cols-2 gap-2 sm:grid-cols-3">
                      {SEED_PRESETS.map((preset) => {
                        const active = trimmedSeed === preset.seed;
                        return (
                          <button
                            key={preset.id}
                            type="button"
                            onClick={() => setWorldSeed(preset.seed)}
                            className={`flex flex-col items-start rounded-xl border p-2.5 text-left transition ${
                              active
                                ? 'border-emerald-400 bg-emerald-500/15 ring-1 ring-emerald-400/50'
                                : `${preset.accent} hover:border-white/30`
                            }`}
                          >
                            <div className="flex w-full items-center justify-between gap-1">
                              <span className="text-base leading-none">{preset.emoji}</span>
                              <div className="flex items-center gap-1">
                                {preset.spawnBiome && (
                                  <span className="inline-flex items-center gap-0.5 rounded-full bg-cyan-500/15 px-1.5 py-0.5 text-[9px] font-semibold text-cyan-300">
                                    <MapPin className="h-2.5 w-2.5" />
                                    {t.seedAutoPinBadge}
                                  </span>
                                )}
                                {active && <Check className="h-3.5 w-3.5 shrink-0 text-emerald-300" />}
                              </div>
                            </div>
                            <div className="mt-1.5 line-clamp-1 text-xs font-semibold text-white">
                              {lang === 'tr' ? preset.nameTr : preset.nameEn}
                            </div>
                            <div className="mt-0.5 line-clamp-2 text-[10px] leading-tight text-slate-300/80">
                              {lang === 'tr' ? preset.descTr : preset.descEn}
                            </div>
                            {preset.seed !== '' && (
                              <div className="mt-1 truncate font-mono text-[9px] text-slate-400/80">
                                {preset.seed}
                              </div>
                            )}
                          </button>
                        );
                      })}
                    </div>
                    {matchedPreset?.spawnBiome && (
                      <div className="rounded-xl border border-cyan-500/25 bg-cyan-500/10 p-2.5">
                        <label className="flex items-start gap-2.5 text-xs text-slate-100">
                          <input
                            type="checkbox"
                            checked={autoPinSpawn}
                            onChange={(e) => setAutoPinSpawn(e.target.checked)}
                            className="mt-0.5 h-4 w-4 accent-cyan-400"
                          />
                          <div>
                            <div className="font-semibold text-cyan-200">{t.seedAutoPinToggle}</div>
                            <p className="mt-0.5 text-[11px] text-slate-300/85">{t.seedAutoPinHint}</p>
                          </div>
                        </label>
                      </div>
                    )}
                  </div>

                  {selectedEngine !== 'bds' && (
                    <div>
                      <div className="mb-1.5 flex items-center justify-between text-xs">
                        <span className="font-medium text-slate-300">{t.memory}</span>
                        <span className="font-mono text-emerald-400">{memoryMB} MB ({(memoryMB / 1024).toFixed(1)} GB)</span>
                      </div>
                      <input
                        type="range"
                        min={512}
                        max={16384}
                        step={512}
                        value={memoryMB}
                        onChange={(e) => setMemoryMB(Number(e.target.value))}
                        className="w-full accent-emerald-500"
                      />
                    </div>
                  )}

                  <div className="grid gap-3 sm:grid-cols-3">
                    {selectedEngine !== 'bds' && (
                      <div>
                        <label className="mb-1 block text-xs text-slate-400">{t.jvmPreset}</label>
                        <select
                          value={jvmPreset}
                          onChange={(e) => setJvmPreset(e.target.value as JVMPreset)}
                          className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-sm text-white outline-none"
                        >
                          <option value="aikar">{t.jvmAikar}</option>
                          <option value="zgc">{t.jvmZgc}</option>
                          <option value="standard">{t.jvmStandard}</option>
                        </select>
                      </div>
                    )}
                    {mode !== 'bedrock' && (
                      <div>
                        <label className="mb-1 block text-xs text-slate-400">{t.javaPort}</label>
                        <input
                          type="number"
                          value={javaPort}
                          onChange={(e) => setJavaPort(Number(e.target.value))}
                          className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-sm text-white outline-none"
                        />
                      </div>
                    )}
                    {(mode === 'crossplay' || mode === 'bedrock') && (
                      <div>
                        <label className="mb-1 block text-xs text-slate-400">{t.bedrockPort}</label>
                        <input
                          type="number"
                          value={bedrockPort}
                          onChange={(e) => setBedrockPort(Number(e.target.value))}
                          className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-sm text-white outline-none"
                        />
                      </div>
                    )}
                  </div>

                  {mode === 'crossplay' && (selectedEngine === 'paper' || selectedEngine === 'purpur') && (
                    <label className="flex items-center gap-3 rounded-xl border border-white/10 bg-slate-900/50 p-3 text-sm text-slate-200">
                      <input
                        type="checkbox"
                        checked={viaVersion}
                        onChange={(e) => setViaVersion(e.target.checked)}
                        className="h-4 w-4 accent-emerald-500"
                      />
                      <span>{t.viaVersion}</span>
                    </label>
                  )}

                  <div className="space-y-2 rounded-xl border border-amber-500/25 bg-amber-500/5 p-3">
                    <label className="flex items-start gap-3 text-sm text-slate-200">
                      <input
                        type="checkbox"
                        checked={offlineMode}
                        onChange={(e) => setOfflineMode(e.target.checked)}
                        className="mt-0.5 h-4 w-4 accent-amber-400"
                      />
                      <div>
                        <div className="font-medium text-white">{t.offlineTitle}</div>
                        <p className="mt-0.5 text-xs text-slate-400">
                          {t.offlineDesc}
                        </p>
                      </div>
                    </label>
                    {offlineMode && (
                      <p className="pl-7 text-[11px] text-amber-300/90">
                        {t.offlineTip}
                      </p>
                    )}
                  </div>

                  <div className="space-y-2 rounded-xl border border-cyan-500/25 bg-cyan-500/5 p-3">
                    <label className="flex items-start gap-3 text-sm text-slate-200">
                      <input
                        type="checkbox"
                        checked={allowCustomSkins}
                        onChange={(e) => setAllowCustomSkins(e.target.checked)}
                        className="mt-0.5 h-4 w-4 accent-cyan-400"
                      />
                      <div>
                        <div className="font-medium text-white">{t.allowCustomSkinsTitle}</div>
                        <p className="mt-0.5 text-xs text-slate-400">
                          {t.allowCustomSkinsDesc}
                        </p>
                      </div>
                    </label>
                    {allowCustomSkins && (
                      <p className="pl-7 text-[11px] text-cyan-300/90">
                        {t.allowCustomSkinsTip}
                      </p>
                    )}
                  </div>

                  {selectedEngine !== 'bds' && selectedEngine !== 'powernukkitx' && (
                    <label className="flex items-center gap-3 rounded-xl border border-emerald-500/20 bg-emerald-500/5 p-3 text-sm text-slate-200">
                      <input
                        type="checkbox"
                        checked={eulaAccepted}
                        onChange={(e) => setEulaAccepted(e.target.checked)}
                        className="h-4 w-4 accent-emerald-500"
                      />
                      <span>
                        {t.eulaAccept}{' '}
                        <span className="text-xs text-emerald-400">(aka.ms/MinecraftEULA)</span>
                      </span>
                    </label>
                  )}
                </div>
              )}
            </div>

            <div className="flex items-center justify-between border-t border-white/10 bg-slate-950/40 px-5 py-3.5 sm:px-6 sm:py-4">
              <button
                onClick={() => (step > 1 ? setStep((step - 1) as 1 | 2) : onClose())}
                className="rounded-xl px-4 py-2 text-sm font-medium text-slate-300 hover:bg-white/5"
              >
                {step === 1 ? translations[lang].actions.cancel : t.back}
              </button>
              {step < 3 ? (
                <button
                  disabled={step === 2 && loadingVersions}
                  onClick={() => setStep((step + 1) as 2 | 3)}
                  className="flex items-center gap-2 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-5 py-2.5 text-sm font-semibold text-slate-950 shadow-lg shadow-emerald-500/20 hover:brightness-110 disabled:opacity-50"
                >
                  {t.next}
                </button>
              ) : (
                <button
                  disabled={submitting}
                  onClick={handleSubmit}
                  className="flex items-center gap-2 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-5 py-2.5 text-sm font-semibold text-slate-950 shadow-lg shadow-emerald-500/20 hover:brightness-110 disabled:opacity-50"
                >
                  {submitting ? <Loader2 className="h-4 w-4 animate-spin" /> : <Sparkles className="h-4 w-4" />}
                  {t.createAndInstall}
                </button>
              )}
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
};
