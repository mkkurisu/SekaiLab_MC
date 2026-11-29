import React from 'react';
import { motion, AnimatePresence } from 'framer-motion';
import { CheckCircle2, FolderOpen, Loader2, RefreshCw, ShieldAlert } from 'lucide-react';
import { getAndroidBridge } from '../lib/api';
import { Lang, translations } from '../lib/i18n';

interface Props {
  open: boolean;
  inProgress: boolean;
  percent: number;
  message: string;
  error: string;
  lang: Lang;
  onRetry: () => void;
  onMinimize: () => void;
  onCloseOnError: () => void;
}

export const DependencySetupOverlay: React.FC<Props> = ({
  open,
  inProgress,
  percent,
  message,
  error,
  lang,
  onRetry,
  onMinimize,
  onCloseOnError,
}) => {
  const t = translations[lang];
  const td = t.depsSetup;
  const bridge = getAndroidBridge();
  const hasPct = typeof percent === 'number' && percent >= 0;
  const clampedPct = hasPct ? Math.min(100, Math.max(4, percent)) : 30;
  const isDone = !inProgress && !error && percent >= 100;

  const steps = [
    { label: td.stepCheck, active: inProgress && (!hasPct || percent < 10), done: isDone || (hasPct && percent >= 10) },
    { label: td.stepDownload, active: inProgress && hasPct && percent >= 10 && percent < 90, done: isDone || (hasPct && percent >= 90) },
    { label: td.stepVerify, active: inProgress && hasPct && percent >= 90, done: isDone },
  ];

  return (
    <AnimatePresence>
      {open && (
        <motion.div
          initial={{ opacity: 0 }}
          animate={{ opacity: 1 }}
          exit={{ opacity: 0 }}
          className="fixed inset-0 z-[60] flex items-center justify-center bg-[#060a14]/90 p-4 backdrop-blur-xl"
        >
          <motion.div
            initial={{ y: 18, opacity: 0, scale: 0.96 }}
            animate={{ y: 0, opacity: 1, scale: 1 }}
            exit={{ y: 18, opacity: 0, scale: 0.96 }}
            className="glass-panel w-full max-w-md rounded-3xl border border-emerald-500/30 p-6 text-center shadow-2xl shadow-emerald-500/10"
          >
            <div className="mx-auto mb-4 flex h-20 w-20 items-center justify-center rounded-3xl bg-gradient-to-br from-emerald-500/20 to-cyan-500/20 p-1 ring-1 ring-emerald-400/30 shadow-lg shadow-emerald-500/20 relative">
              <img src="/logo.png" alt={t.appName} className="h-full w-full rounded-2xl object-cover" />
              <div className="absolute -bottom-1.5 -right-1.5 flex h-7 w-7 items-center justify-center rounded-full border border-white/15 bg-slate-950 shadow">
                {error ? (
                  <ShieldAlert className="h-4 w-4 text-rose-400" />
                ) : isDone ? (
                  <CheckCircle2 className="h-4 w-4 text-emerald-400" />
                ) : (
                  <Loader2 className="h-4 w-4 animate-spin text-emerald-400" />
                )}
              </div>
            </div>

            <h2 className="text-xl font-extrabold tracking-tight text-white">{td.title}</h2>
            <p className="mt-1.5 text-xs leading-relaxed text-slate-400">{td.subtitle}</p>

            {/* Progress Bar */}
            <div className="mt-5">
              <div className="mb-1.5 flex items-center justify-between text-[11px] font-semibold">
                <span className="truncate text-emerald-300">
                  {error ? t.actions.cancel : isDone ? td.readyMsg : message || td.startingMsg}
                </span>
                {hasPct && !error && (
                  <span className="ml-2 shrink-0 font-mono text-cyan-300">{Math.min(100, Math.max(0, percent))}%</span>
                )}
              </div>
              <div className="h-2.5 w-full overflow-hidden rounded-full bg-slate-900/90 ring-1 ring-white/10">
                <div
                  className={`h-full rounded-full transition-all duration-300 ${
                    error
                      ? 'bg-rose-500'
                      : hasPct
                        ? 'bg-gradient-to-r from-emerald-500 via-teal-400 to-cyan-400'
                        : 'w-1/2 animate-pulse bg-gradient-to-r from-emerald-500 to-cyan-400'
                  }`}
                  style={hasPct && !error ? { width: `${clampedPct}%` } : undefined}
                />
              </div>
            </div>

            {/* Stage Indicators */}
            <div className="mt-4 space-y-1.5 text-left">
              {steps.map((s) => (
                <div
                  key={s.label}
                  className={`flex items-center gap-2 rounded-xl border px-3 py-2 text-xs transition ${
                    s.done
                      ? 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200'
                      : s.active
                        ? 'border-cyan-500/35 bg-cyan-500/10 text-white'
                        : 'border-white/5 bg-slate-950/40 text-slate-500'
                  }`}
                >
                  {s.done ? (
                    <CheckCircle2 className="h-3.5 w-3.5 shrink-0 text-emerald-400" />
                  ) : s.active ? (
                    <Loader2 className="h-3.5 w-3.5 shrink-0 animate-spin text-cyan-400" />
                  ) : (
                    <span className="h-2 w-2 shrink-0 rounded-full bg-slate-700" />
                  )}
                  <span className="font-medium">{s.label}</span>
                </div>
              ))}
            </div>

            {error && (
              <div className="mt-4 rounded-2xl border border-rose-500/35 bg-rose-500/10 p-3 text-left text-xs text-rose-200">
                {error}
              </div>
            )}

            <div className="mt-5 flex flex-wrap items-center justify-center gap-2">
              {error ? (
                <>
                  <button
                    type="button"
                    onClick={onRetry}
                    className="flex flex-1 items-center justify-center gap-1.5 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-4 py-2.5 text-xs font-bold text-slate-950 hover:brightness-110"
                  >
                    <RefreshCw className="h-3.5 w-3.5" />
                    {td.retryBtn}
                  </button>
                  {bridge?.importArm64JreFile && (
                    <button
                      type="button"
                      onClick={() => bridge.importArm64JreFile?.()}
                      className="flex items-center justify-center gap-1.5 rounded-xl border border-violet-500/35 bg-violet-500/15 px-3.5 py-2.5 text-xs font-semibold text-violet-200 hover:bg-violet-500/25"
                    >
                      <FolderOpen className="h-3.5 w-3.5" />
                      {td.importManualBtn}
                    </button>
                  )}
                  <button
                    type="button"
                    onClick={onCloseOnError}
                    className="w-full rounded-xl border border-white/10 bg-white/5 px-4 py-2 text-xs font-medium text-slate-300 hover:bg-white/10"
                  >
                    {td.skipBtn}
                  </button>
                </>
              ) : (
                inProgress && (
                  <button
                    type="button"
                    onClick={onMinimize}
                    className="rounded-xl border border-white/10 bg-white/5 px-4 py-2 text-xs font-medium text-slate-300 hover:bg-white/10"
                  >
                    {td.continueBgBtn}
                  </button>
                )
              )}
            </div>
          </motion.div>
        </motion.div>
      )}
    </AnimatePresence>
  );
};
