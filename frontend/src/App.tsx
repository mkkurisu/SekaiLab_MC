import React, { Suspense, lazy, useEffect, useRef, useState } from 'react';
import { motion, AnimatePresence } from 'framer-motion';
import {
  Blocks,
  Check,
  ChevronUp,
  Globe,
  Globe2,
  Languages,
  LayoutDashboard,
  Loader2,
  Plus,
  Settings,
  Sparkles,
  Terminal,
} from 'lucide-react';
import { apiFetch, getAndroidBridge, getRemoteConnection } from './lib/api';
import { runRegisteredBackHandlers } from './lib/backNav';
import { Lang, translations } from './lib/i18n';
import { AppConfig, BoreState, BYOVPSState, DepsEnsureStatus, E4mcState, IrohState, LiveOverview, P2PState, PinggyState, PortwarpState, ServerInstance, SystemOverview, TunnelState } from './types';
import { DashboardPage } from './pages/DashboardPage';
import { DependencySetupOverlay } from './components/DependencySetupOverlay';
import { NicknamePromptModal } from './components/NicknamePromptModal';

declare global {
  interface Window {
    __sekaiHandleBack?: () => 'handled' | 'exit_running' | 'exit_idle';
  }
}

const CreateServerModal = lazy(() => import('./components/CreateServerModal').then((m) => ({ default: m.CreateServerModal })));
const ConsolePage = lazy(() => import('./pages/ConsolePage').then((m) => ({ default: m.ConsolePage })));
const AddonsPage = lazy(() => import('./pages/AddonsPage').then((m) => ({ default: m.AddonsPage })));
const PacksShadersPage = lazy(() => import('./pages/PacksShadersPage').then((m) => ({ default: m.PacksShadersPage })));
const WorldsPage = lazy(() => import('./pages/WorldsPage').then((m) => ({ default: m.WorldsPage })));
const NetworkPage = lazy(() => import('./pages/NetworkPage').then((m) => ({ default: m.NetworkPage })));
const SettingsPage = lazy(() => import('./pages/SettingsPage').then((m) => ({ default: m.SettingsPage })));

export function App() {
  const [lang, setLang] = useState<Lang>(() => {
    if (typeof navigator !== 'undefined' && navigator.language?.toLowerCase().startsWith('tr')) {
      return 'tr';
    }
    return 'en';
  });
  const [tab, setTab] = useState('dashboard');
  const mainRef = useRef<HTMLElement | null>(null);
  const [servers, setServers] = useState<ServerInstance[]>([]);
  const [selectedId, setSelectedId] = useState<string>('');
  const [system, setSystem] = useState<SystemOverview | null>(null);
  const [config, setConfig] = useState<AppConfig | null>(null);
  const [tunnel, setTunnel] = useState<TunnelState | null>(null);
  const [portwarp, setPortwarp] = useState<PortwarpState | null>(null);
  const [bore, setBore] = useState<BoreState | null>(null);
  const [e4mc, setE4mc] = useState<E4mcState | null>(null);
  const [pinggy, setPinggy] = useState<PinggyState | null>(null);
  const [p2p, setP2P] = useState<P2PState | null>(null);
  const [iroh, setIroh] = useState<IrohState | null>(null);
  const [byovps, setByovps] = useState<BYOVPSState | null>(null);
  const [createOpen, setCreateOpen] = useState(false);
  const [settingsResetKey, setSettingsResetKey] = useState(0);
  const [langMenuOpen, setLangMenuOpen] = useState(false);
  const langMenuRef = useRef<HTMLDivElement | null>(null);
  const [depsOpen, setDepsOpen] = useState(false);
  const [depsInProgress, setDepsInProgress] = useState(false);
  const [depsPercent, setDepsPercent] = useState(0);
  const [depsMessage, setDepsMessage] = useState('');
  const [depsError, setDepsError] = useState('');
  const [savingNickname, setSavingNickname] = useState(false);
  const pollingRef = useRef(false);
  const serversRef = useRef<ServerInstance[]>([]);
  const depsOpenRef = useRef(false);
  const depsInProgressRef = useRef(false);
  const langMenuOpenRef = useRef(false);
  const createOpenRef = useRef(false);
  const depsLastForceRef = useRef(false);
  const depsPendingCbRef = useRef<(() => void) | null>(null);
  const depsPollTimerRef = useRef<ReturnType<typeof setInterval> | null>(null);
  const bootDepsCheckedRef = useRef(false);
  const langRef = useRef<Lang>(lang);
  langRef.current = lang;
  serversRef.current = servers;
  depsOpenRef.current = depsOpen;
  depsInProgressRef.current = depsInProgress;
  langMenuOpenRef.current = langMenuOpen;
  createOpenRef.current = createOpen;

  const applyLiveSnapshot = (live: LiveOverview) => {
    if (live.servers) {
      setServers(live.servers);
    }
    if (live.playit) setTunnel(live.playit);
    if (live.portwarp) setPortwarp(live.portwarp);
    if (live.bore) setBore(live.bore);
    if (live.e4mc) setE4mc(live.e4mc);
    if (live.pinggy) setPinggy(live.pinggy);
    if (live.p2p) setP2P(live.p2p);
    if (live.iroh) setIroh(live.iroh);
    if (live.byovps) setByovps(live.byovps);
  };

  const refreshLive = async () => {
    try {
      const live = await apiFetch<LiveOverview>('/api/overview/live');
      applyLiveSnapshot(live);
    } catch {
      // ignore transient polling failure
    }
  };

  const refreshTunnels = async () => {
    try {
      const live = await apiFetch<LiveOverview>('/api/overview/live');
      applyLiveSnapshot(live);
    } catch {
      // ignore transient polling failure
    }
  };

  const loadAll = async (forceJavaRefresh = false) => {
    try {
      const sysPath = forceJavaRefresh ? '/api/system?refresh=true' : '/api/system';
      const [live, sys, cfg] = await Promise.all([
        apiFetch<LiveOverview>('/api/overview/live'),
        apiFetch<SystemOverview>(sysPath),
        apiFetch<AppConfig>('/api/config'),
      ]);
      const srvs = live?.servers || [];
      setServers(srvs);
      applyLiveSnapshot(live);
      setSystem(sys);
      setConfig(cfg);
      if (cfg?.language === 'en' || cfg?.language === 'tr') {
        setLang(cfg.language);
      }
      setSelectedId((prev) => {
        if (srvs.length === 0) return '';
        if (!prev || !srvs.some((s) => s.id === prev)) return srvs[0].id;
        return prev;
      });
    } catch {
      // ignore initial connect errors when switching remote mode
    }
  };

  const stopDepsPolling = () => {
    if (depsPollTimerRef.current) {
      clearInterval(depsPollTimerRef.current);
      depsPollTimerRef.current = null;
    }
  };

  const finishDependencyReady = async () => {
    stopDepsPolling();
    setDepsError('');
    setDepsPercent(100);
    setDepsInProgress(false);
    setDepsMessage(translations[langRef.current].depsSetup.readyMsg);
    await loadAll(true);
    const pending = depsPendingCbRef.current;
    depsPendingCbRef.current = null;
    setTimeout(() => {
      setDepsOpen(false);
      pending?.();
    }, 350);
  };

  const startDependencySetup = async (opts?: { force?: boolean; silentIfInstalled?: boolean; onReady?: () => void }) => {
    const force = Boolean(opts?.force);
    const silentIfInstalled = Boolean(opts?.silentIfInstalled);
    const onReady = opts?.onReady;

    if (getRemoteConnection().enabled) {
      onReady?.();
      return;
    }

    const bridge = getAndroidBridge();
    if (bridge) {
      const alreadyInstalled = bridge.isJreInstalled();
      if (alreadyInstalled && !force) {
        onReady?.();
        if (silentIfInstalled && bridge.ensureLatestJre) {
          bridge.ensureLatestJre(false);
        }
        return;
      }
      depsPendingCbRef.current = onReady || null;
      depsLastForceRef.current = force;
      setDepsError('');
      setDepsOpen(true);
      setDepsInProgress(true);
      setDepsPercent(5);
      setDepsMessage(translations[langRef.current].depsSetup.startingMsg);
      if (bridge.ensureLatestJre) {
        bridge.ensureLatestJre(force);
      } else {
        bridge.installArm64Jre();
      }
      return;
    }

    if (!force && system?.javaDetected) {
      onReady?.();
      return;
    }

    depsPendingCbRef.current = onReady || null;
    depsLastForceRef.current = force;
    setDepsError('');
    setDepsOpen(true);
    setDepsInProgress(true);
    setDepsPercent(5);
    setDepsMessage(translations[langRef.current].depsSetup.startingMsg);

    try {
      const res = await apiFetch<DepsEnsureStatus>('/api/system/deps/ensure', {
        method: 'POST',
        body: JSON.stringify({ minMajor: 21, force, checkUpdate: force }),
      });
      if (!res.inProgress) {
        if (res.error) {
          setDepsInProgress(false);
          setDepsError(res.error);
          depsPendingCbRef.current = null;
          return;
        }
        if (res.javaDetected) {
          await finishDependencyReady();
          return;
        }
      }
      if (res.message) setDepsMessage(res.message);
      if (typeof res.percent === 'number' && res.percent >= 0) setDepsPercent(res.percent);

      stopDepsPolling();
      depsPollTimerRef.current = setInterval(async () => {
        try {
          const st = await apiFetch<DepsEnsureStatus>('/api/system/deps/status');
          if (st.message) setDepsMessage(st.message);
          if (typeof st.percent === 'number' && st.percent >= 0) setDepsPercent(st.percent);
          if (!st.inProgress) {
            if (st.error) {
              stopDepsPolling();
              setDepsInProgress(false);
              setDepsError(st.error);
              depsPendingCbRef.current = null;
            } else if (st.done && st.javaDetected) {
              await finishDependencyReady();
            }
          }
        } catch {
          // keep polling briefly on transient local error
        }
      }, 700);
    } catch (e: unknown) {
      setDepsInProgress(false);
      setDepsError(e instanceof Error ? e.message : 'Java kurulumu baslatilamadi');
      depsPendingCbRef.current = null;
    }
  };

  useEffect(() => {
    document.title = translations[lang].appName;
    document.documentElement.lang = lang;
    getAndroidBridge()?.setAppLanguage?.(lang);
  }, [lang]);

  useEffect(() => {
    const rc = getRemoteConnection();
    getAndroidBridge()?.setMonitorTarget?.(rc.enabled ? rc.baseUrl : 'http://127.0.0.1:25580', rc.enabled ? rc.token : '');
  }, []);

  useEffect(() => {
    window.__sekaiHandleBack = () => {
      if (depsOpenRef.current) {
        if (depsInProgressRef.current) {
          setDepsOpen(false);
        } else {
          stopDepsPolling();
          setDepsInProgress(false);
          setDepsOpen(false);
        }
        return 'handled';
      }
      if (langMenuOpenRef.current) {
        setLangMenuOpen(false);
        return 'handled';
      }
      if (createOpenRef.current) {
        setCreateOpen(false);
        return 'handled';
      }
      if (runRegisteredBackHandlers()) {
        return 'handled';
      }
      const hasActiveLocal =
        !getRemoteConnection().enabled &&
        serversRef.current.some(
          (s) => s.status === 'online' || s.status === 'starting' || s.status === 'stopping' || s.status === 'sleeping',
        );
      return hasActiveLocal ? 'exit_running' : 'exit_idle';
    };
    return () => {
      delete window.__sekaiHandleBack;
    };
  }, []);

  useEffect(() => {
    if (!langMenuOpen) return;
    const onPointerDown = (ev: MouseEvent) => {
      if (langMenuRef.current && !langMenuRef.current.contains(ev.target as Node)) {
        setLangMenuOpen(false);
      }
    };
    const onKeyDown = (ev: KeyboardEvent) => {
      if (ev.key === 'Escape') {
        setLangMenuOpen(false);
      }
    };
    document.addEventListener('mousedown', onPointerDown);
    document.addEventListener('keydown', onKeyDown);
    return () => {
      document.removeEventListener('mousedown', onPointerDown);
      document.removeEventListener('keydown', onKeyDown);
    };
  }, [langMenuOpen]);

  useEffect(() => {
    mainRef.current?.scrollTo({ top: 0 });
  }, [tab]);

  useEffect(() => {
    void loadAll();
    const onJreUpdated = () => {
      void loadAll(true);
    };
    const onJreStatus = (ev: Event) => {
      const detail = (
        ev as CustomEvent<{
          message?: string;
          done?: boolean;
          installed?: boolean;
          percent?: number;
          silent?: boolean;
        }>
      ).detail;
      if (!detail) return;
      if (detail.silent && !depsOpenRef.current) {
        if (detail.done && detail.installed) {
          void loadAll(true);
        }
        return;
      }
      if (detail.message) {
        setDepsMessage(detail.message);
      }
      if (typeof detail.percent === 'number' && detail.percent >= 0) {
        setDepsPercent(detail.percent);
      }
      if (typeof detail.done === 'boolean') {
        setDepsInProgress(!detail.done);
      }
      if (detail.done) {
        if (detail.installed) {
          void finishDependencyReady();
        } else {
          setDepsError(detail.message || 'Java kurulumu basarisiz');
          depsPendingCbRef.current = null;
        }
      }
    };
    const pollNow = async () => {
      if (pollingRef.current || document.hidden) return;
      pollingRef.current = true;
      try {
        await refreshLive();
      } finally {
        pollingRef.current = false;
      }
    };
    const onVisibilityChange = () => {
      if (!document.hidden) {
        void pollNow();
      }
    };
    window.addEventListener('sekai-jre-updated', onJreUpdated);
    window.addEventListener('sekai-jre-status', onJreStatus);
    document.addEventListener('visibilitychange', onVisibilityChange);
    const timer = setInterval(() => {
      void pollNow();
    }, 3500);
    return () => {
      window.removeEventListener('sekai-jre-updated', onJreUpdated);
      window.removeEventListener('sekai-jre-status', onJreStatus);
      document.removeEventListener('visibilitychange', onVisibilityChange);
      clearInterval(timer);
      stopDepsPolling();
    };
  }, []);

  const t = translations[lang];
  const activeServer = servers.find((s) => s.id === selectedId) || null;
  const isAndroid = system?.platformMode === 'android';
  const isRemote = getRemoteConnection().enabled;

  useEffect(() => {
    if (!system || isRemote || bootDepsCheckedRef.current) return;
    bootDepsCheckedRef.current = true;
    const bridge = getAndroidBridge();
    if (!system.javaDetected) {
      void startDependencySetup({ force: false });
    } else if (bridge?.ensureLatestJre) {
      void startDependencySetup({ force: false, silentIfInstalled: true });
    }
  }, [system, isRemote]);

  const navItems: { id: string; label: string; shortLabel?: string; icon: typeof LayoutDashboard }[] = [
    { id: 'dashboard', label: t.nav.dashboard, icon: LayoutDashboard },
    { id: 'console', label: t.nav.console, icon: Terminal },
    { id: 'addons', label: t.nav.addons, icon: Blocks },
    { id: 'packs', label: t.nav.packs, shortLabel: t.nav.packsShort, icon: Sparkles },
    { id: 'worlds', label: t.nav.worlds, icon: Globe2 },
    { id: 'network', label: t.nav.network, icon: Globe },
    { id: 'settings', label: t.nav.settings, icon: Settings },
  ];

  const changeLang = async (next: Lang) => {
    setLang(next);
    try {
      await apiFetch('/api/config', { method: 'PUT', body: JSON.stringify({ language: next }) });
    } catch {
      // ignore
    }
  };

  const handleNicknameComplete = async (chosenNickname: string) => {
    setSavingNickname(true);
    try {
      const updated = await apiFetch<AppConfig>('/api/config', {
        method: 'PUT',
        body: JSON.stringify({
          nickname: chosenNickname,
          nicknamePrompted: true,
        }),
      });
      if (updated) {
        setConfig(updated);
      } else {
        setConfig((prev) => (prev ? { ...prev, nickname: chosenNickname, nicknamePrompted: true } : prev));
      }
    } catch {
      setConfig((prev) => (prev ? { ...prev, nickname: chosenNickname, nicknamePrompted: true } : prev));
    } finally {
      setSavingNickname(false);
    }
  };

  return (
    <div className="portal-bg-glow flex h-screen w-full overflow-hidden text-slate-100">
      {/* Desktop Sidebar */}
      <aside className="hidden w-64 shrink-0 flex-col border-r border-white/10 bg-[#080d18]/90 backdrop-blur-xl md:flex">
        <div className="flex items-center gap-3 px-5 py-5">
          <img
            src="/logo.png"
            alt={t.appName}
            className="h-10 w-10 shrink-0 rounded-2xl object-cover shadow-lg shadow-emerald-500/20 ring-1 ring-white/15"
          />
          <div>
            <div className="portal-gradient-text text-base font-extrabold tracking-tight">{t.appName}</div>
            <div className="text-[10px] text-slate-400">{isRemote ? t.common.remoteCompanion : t.tagline}</div>
          </div>
        </div>

        {/* Server Switcher */}
        <div className="px-4 pb-3">
          <div className="flex items-center gap-1.5">
            <select
              value={selectedId}
              onChange={(e) => setSelectedId(e.target.value)}
              className="flex-1 truncate rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs font-medium text-white outline-none focus:border-emerald-500"
            >
              {servers.length === 0 ? (
                <option value="">{t.common.noServers}</option>
              ) : (
                servers.map((s) => (
                  <option key={s.id} value={s.id}>
                    {s.status === 'online' ? '● ' : s.status === 'sleeping' ? '◐ ' : '○ '}
                    {s.name}
                  </option>
                ))
              )}
            </select>
            <button
              onClick={() => setCreateOpen(true)}
              className="rounded-xl bg-emerald-500/20 p-2 text-emerald-300 hover:bg-emerald-500/30"
              title={t.actions.createServer}
            >
              <Plus className="h-4 w-4" />
            </button>
          </div>
        </div>

        <nav className="flex-1 space-y-1 overflow-y-auto px-3 py-2">
          {navItems.map((item) => {
            const Icon = item.icon;
            const active = tab === item.id;
            return (
              <button
                key={item.id}
                onClick={() => {
                  setTab(item.id);
                  if (item.id === 'settings') {
                    setSettingsResetKey((k) => k + 1);
                  }
                }}
                className={`flex w-full items-center gap-3 rounded-xl px-3.5 py-2.5 text-sm font-medium transition-all ${
                  active
                    ? 'bg-gradient-to-r from-emerald-500/20 to-cyan-500/10 text-emerald-300 border border-emerald-500/30 shadow-sm'
                    : 'text-slate-400 hover:bg-white/5 hover:text-slate-200 border border-transparent'
                }`}
              >
                <Icon className="h-4 w-4 shrink-0" />
                <span>{item.label}</span>
              </button>
            );
          })}
        </nav>

        <div ref={langMenuRef} className="relative border-t border-white/10 p-4">
          {langMenuOpen && (
            <div className="absolute bottom-full left-4 right-4 z-50 mb-2 rounded-2xl border border-white/15 bg-[#0c1324]/95 p-1.5 shadow-2xl backdrop-blur-xl">
              {[
                { code: 'tr' as Lang, label: 'Türkçe', short: 'TR' },
                { code: 'en' as Lang, label: 'English', short: 'EN' },
              ].map((opt) => {
                const active = lang === opt.code;
                return (
                  <button
                    key={opt.code}
                    type="button"
                    onClick={() => {
                      void changeLang(opt.code);
                      setLangMenuOpen(false);
                    }}
                    className={`flex w-full items-center justify-between rounded-xl px-3 py-2 text-xs font-medium transition ${
                      active
                        ? 'bg-emerald-500/20 text-emerald-300'
                        : 'text-slate-300 hover:bg-white/5 hover:text-white'
                    }`}
                  >
                    <span className="flex items-center gap-2">
                      <span className="font-mono text-[10px] font-bold uppercase text-cyan-300">{opt.short}</span>
                      <span>{opt.label}</span>
                    </span>
                    {active && <Check className="h-3.5 w-3.5 text-emerald-400" />}
                  </button>
                );
              })}
            </div>
          )}
          <button
            type="button"
            onClick={() => setLangMenuOpen((open) => !open)}
            aria-expanded={langMenuOpen}
            className="flex w-full items-center justify-between rounded-xl border border-white/10 bg-white/5 px-3 py-2 text-xs text-slate-300 transition hover:bg-white/10"
          >
            <span className="flex items-center gap-2">
              <Languages className="h-3.5 w-3.5 text-cyan-400" />
              <span>{lang === 'tr' ? 'Türkçe' : 'English'}</span>
            </span>
            <span className="flex items-center gap-1.5">
              <span className="font-mono font-bold uppercase text-emerald-300">{lang}</span>
              <ChevronUp className={`h-3.5 w-3.5 text-slate-400 transition-transform ${langMenuOpen ? 'rotate-180' : ''}`} />
            </span>
          </button>
        </div>
      </aside>

      {/* Main Content */}
      <div className="flex min-w-0 flex-1 flex-col overflow-hidden">
        {/* Mobile Top Bar */}
        <header className="flex items-center justify-between border-b border-white/10 bg-[#080d18]/90 px-4 py-3 md:hidden">
          <div className="flex items-center gap-2">
            <img src="/logo.png" alt={t.appName} className="h-7 w-7 rounded-lg object-cover ring-1 ring-white/15" />
            <span className="portal-gradient-text font-bold">{t.appName}</span>
          </div>
          <div className="flex items-center gap-2">
            <select
              value={selectedId}
              onChange={(e) => setSelectedId(e.target.value)}
              className="max-w-[140px] rounded-lg border border-white/10 bg-slate-950 px-2 py-1 text-xs text-white"
            >
              {servers.map((s) => (
                <option key={s.id} value={s.id}>
                  {s.name}
                </option>
              ))}
            </select>
            <button onClick={() => setCreateOpen(true)} className="rounded-lg bg-emerald-500 p-1.5 text-slate-950">
              <Plus className="h-4 w-4" />
            </button>
          </div>
        </header>

        <main ref={mainRef} className="min-w-0 flex-1 overflow-y-auto overflow-x-hidden p-4 pb-24 md:p-6 md:pb-6">
          {depsInProgress && !depsOpen && (
            <div className="mx-auto mb-4 flex max-w-6xl items-center justify-between gap-3 rounded-2xl border border-emerald-500/35 bg-emerald-500/10 px-4 py-2.5 text-xs">
              <div className="flex min-w-0 items-center gap-2 text-emerald-200">
                <Loader2 className="h-4 w-4 shrink-0 animate-spin text-emerald-400" />
                <span className="truncate font-medium">
                  {depsMessage || t.depsSetup.bgBanner}
                  {depsPercent >= 0 ? ` (${depsPercent}%)` : ''}
                </span>
              </div>
              <button
                type="button"
                onClick={() => setDepsOpen(true)}
                className="shrink-0 rounded-lg border border-emerald-400/35 bg-emerald-500/20 px-2.5 py-1 text-[11px] font-bold text-emerald-100 hover:bg-emerald-500/30"
              >
                {t.depsSetup.showProgressBtn}
              </button>
            </div>
          )}
          <Suspense
            fallback={
              <div className="flex items-center justify-center py-20 text-xs text-slate-400">
                <Loader2 className="mr-2 h-4 w-4 animate-spin text-emerald-400" />
                {t.common.loadingPage}
              </div>
            }
          >
            <AnimatePresence mode="wait">
              <motion.div
                key={tab}
                initial={{ opacity: 0, y: 8 }}
                animate={{ opacity: 1, y: 0 }}
                exit={{ opacity: 0, y: -8 }}
                transition={{ duration: 0.16 }}
                className="mx-auto w-full min-w-0 max-w-6xl"
              >
                {tab === 'dashboard' && (
                  <DashboardPage
                    server={activeServer}
                    system={system}
                    config={config}
                    tunnel={tunnel}
                    portwarp={portwarp}
                    bore={bore}
                    e4mc={e4mc}
                    pinggy={pinggy}
                    p2p={p2p}
                    iroh={iroh}
                    byovps={byovps}
                    lang={lang}
                    onRefresh={() => {
                      void loadAll(true);
                    }}
                    onRefreshTunnel={refreshTunnels}
                    onOpenCreate={() => setCreateOpen(true)}
                    onNavigate={setTab}
                    onEnsureJava={(cb) => {
                      void startDependencySetup({ force: false, onReady: cb });
                    }}
                  />
                )}
                {tab === 'console' && <ConsolePage server={activeServer} lang={lang} />}
                {tab === 'addons' && <AddonsPage server={activeServer} config={config} lang={lang} />}
                {tab === 'packs' && <PacksShadersPage server={activeServer} lang={lang} />}
                {tab === 'worlds' && <WorldsPage server={activeServer} lang={lang} onRefresh={() => { void loadAll(); }} />}
                {tab === 'network' && (
                  <NetworkPage
                    server={activeServer}
                    system={system}
                    config={config}
                    tunnel={tunnel}
                    portwarp={portwarp}
                    bore={bore}
                    e4mc={e4mc}
                    pinggy={pinggy}
                    p2p={p2p}
                    iroh={iroh}
                    byovps={byovps}
                    lang={lang}
                    onRefreshTunnel={refreshTunnels}
                    onRefreshConfig={() => apiFetch<AppConfig>('/api/config').then(setConfig).catch(() => {})}
                  />
                )}
                {tab === 'settings' && (
                  <SettingsPage
                    server={activeServer}
                    system={system}
                    config={config}
                    lang={lang}
                    resetKey={settingsResetKey}
                    onChangeLang={changeLang}
                    onRefresh={() => {
                      void loadAll(true);
                    }}
                    onRefreshConfig={() => apiFetch<AppConfig>('/api/config').then(setConfig).catch(() => {})}
                    onDeleted={() => {
                      void loadAll();
                    }}
                    onEnsureJava={(cb, opts) => {
                      void startDependencySetup({ force: opts?.force, onReady: cb });
                    }}
                  />
                )}
              </motion.div>
            </AnimatePresence>
          </Suspense>
        </main>

        {/* Mobile Bottom Bar */}
        <nav className="fixed bottom-0 left-0 right-0 z-40 flex items-center justify-around border-t border-white/10 bg-[#080d18]/95 px-1 py-2 backdrop-blur-xl md:hidden">
          {navItems.slice(0, 6).map((item) => {
            const Icon = item.icon;
            const active = tab === item.id;
            return (
              <button
                key={item.id}
                onClick={() => setTab(item.id)}
                className={`flex flex-col items-center gap-0.5 rounded-xl px-2 py-1 text-[10px] ${active ? 'text-emerald-400' : 'text-slate-400'}`}
              >
                <Icon className="h-4 w-4" />
                <span className="truncate max-w-[54px]">{item.shortLabel || item.label.split(' ')[0]}</span>
              </button>
            );
          })}
          <button
            onClick={() => {
              setTab('settings');
              setSettingsResetKey((k) => k + 1);
            }}
            className={`flex flex-col items-center gap-0.5 rounded-xl px-2 py-1 text-[10px] ${tab === 'settings' ? 'text-emerald-400' : 'text-slate-400'}`}
          >
            <Settings className="h-4 w-4" />
            <span className="truncate max-w-[54px]">{t.nav.settings}</span>
          </button>
        </nav>
      </div>

      {createOpen && (
        <Suspense fallback={null}>
          <CreateServerModal
            open={createOpen}
            onClose={() => setCreateOpen(false)}
            lang={lang}
            isAndroid={isAndroid}
            javaDetected={Boolean(system?.javaDetected)}
            existingServers={servers}
            onEnsureJava={(cb) => {
              void startDependencySetup({ force: false, onReady: cb });
            }}
            onCreated={(created) => {
              setSelectedId(created.id);
              setTab('console');
              void loadAll();
            }}
          />
        </Suspense>
      )}

      <DependencySetupOverlay
        open={depsOpen}
        inProgress={depsInProgress}
        percent={depsPercent}
        message={depsMessage}
        error={depsError}
        lang={lang}
        onRetry={() => {
          void startDependencySetup({ force: depsLastForceRef.current, onReady: depsPendingCbRef.current || undefined });
        }}
        onMinimize={() => setDepsOpen(false)}
        onCloseOnError={() => {
          stopDepsPolling();
          setDepsInProgress(false);
          setDepsOpen(false);
        }}
      />

      <NicknamePromptModal
        open={Boolean(config && !config.nicknamePrompted && !depsOpen && !createOpen)}
        saving={savingNickname}
        lang={lang}
        onComplete={(nick) => {
          void handleNicknameComplete(nick);
        }}
      />
    </div>
  );
}

export default App;
