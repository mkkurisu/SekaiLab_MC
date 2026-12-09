import React, { useEffect, useState } from 'react';
import {
  Archive,
  ArrowLeft,
  BatteryCharging,
  BookOpen,
  Check,
  ChevronRight,
  Clock,
  Cpu,
  Dices,
  Download,
  ExternalLink,
  FolderOpen,
  Globe2,
  KeyRound,
  Languages,
  Link2,
  Loader2,
  MessageSquare,
  Moon,
  Package,
  PowerOff,
  RefreshCw,
  Save,
  Server,
  Settings,
  ShieldCheck,
  Sliders,
  Smartphone,
  Trash2,
  Upload,
  User,
  Zap,
} from 'lucide-react';
import {
  apiFetch,
  formatBytes,
  generateLabMemberNickname,
  getAndroidBridge,
  getRemoteConnection,
  GITHUB_LICENSE_URL,
  GITHUB_REPO_URL,
  HOW_TO_USE_URL,
  openExternalUrl,
  pollPackageJob,
  triggerPackageDownload,
  uploadFormDataWithProgress,
} from '../lib/api';
import { registerBackHandler } from '../lib/backNav';
import { Lang, translations } from '../lib/i18n';
import { AppConfig, ArchiveInfo, BackupInfo, JVMPreset, PackageJobStatus, PackageType, ServerInstance, SystemOverview } from '../types';
import { RemoteConnectPage } from './RemoteConnectPage';

type SettingsSection = 'menu' | 'server' | 'language' | 'remote' | 'app' | 'updates';

interface Props {
  server: ServerInstance | null;
  system: SystemOverview | null;
  config: AppConfig | null;
  lang: Lang;
  resetKey?: number;
  onChangeLang: (lang: Lang) => void;
  onRefresh: () => void;
  onRefreshConfig: () => void;
  onDeleted: () => void;
  onEnsureJava?: (onReady?: () => void, opts?: { force?: boolean }) => void;
}

interface StatusMessage {
  type: 'success' | 'error';
  text: string;
}

export const SettingsPage: React.FC<Props> = ({
  server,
  system,
  config,
  lang,
  resetKey,
  onChangeLang,
  onRefresh,
  onRefreshConfig,
  onDeleted,
  onEnsureJava,
}) => {
  const tAll = translations[lang];
  const t = tAll.settings;
  const [section, setSection] = useState<SettingsSection>('menu');

  const [name, setName] = useState('');
  const [memoryMB, setMemoryMB] = useState(2048);
  const [jvmPreset, setJvmPreset] = useState<JVMPreset>('aikar');
  const [javaPort, setJavaPort] = useState(25565);
  const [bedrockPort, setBedrockPort] = useState(19132);
  const [autoRestart, setAutoRestart] = useState(false);
  const [autoBackupEnabled, setAutoBackupEnabled] = useState(false);
  const [autoBackupInterval, setAutoBackupInterval] = useState(30);
  const [autoBackupMaxKeep, setAutoBackupMaxKeep] = useState(5);
  const [autoBackupAnnounce, setAutoBackupAnnounce] = useState(true);
  const [testingLiveBackup, setTestingLiveBackup] = useState(false);
  const [ecoEnabled, setEcoEnabled] = useState(false);
  const [ecoMode, setEcoMode] = useState<'light' | 'sleep'>('light');
  const [ecoIdleMinutes, setEcoIdleMinutes] = useState(15);
  const [ecoIdleTickRate, setEcoIdleTickRate] = useState(5);
  const [ecoSleepMotd, setEcoSleepMotd] = useState('');
  const [sleepingNow, setSleepingNow] = useState(false);
  const [chatCmdEnabled, setChatCmdEnabled] = useState(true);
  const [chatCmdRequireOp, setChatCmdRequireOp] = useState(true);
  const [chatCmdAllowedText, setChatCmdAllowedText] = useState('');
  const [offlineMode, setOfflineMode] = useState(false);
  const [allowCustomSkins, setAllowCustomSkins] = useState(true);
  const [curseforgeKey, setCurseforgeKey] = useState(config?.curseforgeApiKey || '');
  const [nickname, setNickname] = useState(config?.nickname || '');
  const [savingNickname, setSavingNickname] = useState(false);
  const [savingApp, setSavingApp] = useState(false);
  const [props, setProps] = useState<Record<string, string>>({});
  const [saving, setSaving] = useState(false);
  const [optimizing, setOptimizing] = useState(false);
  const [installingJava, setInstallingJava] = useState(false);
  const [confirmDelete, setConfirmDelete] = useState(false);
  const [deleting, setDeleting] = useState(false);
  const [updatesChecked, setUpdatesChecked] = useState(false);
  const [archiveInfo, setArchiveInfo] = useState<ArchiveInfo | null>(null);
  const [pkgBusy, setPkgBusy] = useState(false);
  const [pkgJob, setPkgJob] = useState<PackageJobStatus | null>(null);
  const [msg, setMsg] = useState<StatusMessage | null>(null);

  useEffect(() => {
    setCurseforgeKey(config?.curseforgeApiKey || '');
  }, [config?.curseforgeApiKey]);

  useEffect(() => {
    setNickname(config?.nickname || '');
  }, [config?.nickname]);

  useEffect(() => {
    if (section === 'app' || section === 'server') {
      apiFetch<ArchiveInfo>('/api/archive/info').then(setArchiveInfo).catch(() => {});
    }
  }, [section]);

  useEffect(() => {
    setSection('menu');
    setConfirmDelete(false);
    setPkgJob(null);
    setMsg(null);
  }, [resetKey]);

  useEffect(() => {
    if (section === 'menu') return;
    return registerBackHandler(() => {
      setSection('menu');
      setMsg(null);
      return true;
    });
  }, [section]);

  useEffect(() => {
    setConfirmDelete(false);
    setUpdatesChecked(false);
  }, [server?.id, section]);

  const PROPERTY_FIELDS = [
    { key: 'motd', label: t.propLabels.motd, type: 'text' },
    { key: 'gamemode', label: t.propLabels.gamemode, type: 'select', options: ['survival', 'creative', 'adventure', 'spectator'] },
    { key: 'difficulty', label: t.propLabels.difficulty, type: 'select', options: ['peaceful', 'easy', 'normal', 'hard'] },
    { key: 'max-players', label: t.propLabels.maxPlayers, type: 'number' },
    { key: 'pvp', label: t.propLabels.pvp, type: 'bool' },
    { key: 'online-mode', label: t.propLabels.onlineMode, type: 'bool' },
    { key: 'white-list', label: t.propLabels.whiteList, type: 'bool' },
    { key: 'allow-flight', label: t.propLabels.allowFlight, type: 'bool' },
    { key: 'view-distance', label: t.propLabels.viewDistance, type: 'number' },
    { key: 'simulation-distance', label: t.propLabels.simulationDistance, type: 'number' },
    { key: 'level-seed', label: t.propLabels.levelSeed, type: 'text' },
    { key: 'enable-command-block', label: t.propLabels.enableCommandBlock, type: 'bool' },
  ];

  useEffect(() => {
    const onJreStatus = (ev: Event) => {
      const detail = (ev as CustomEvent<{ message?: string; done?: boolean; installed?: boolean; silent?: boolean }>).detail;
      if (!detail || detail.silent) return;
      if (detail.message) {
        setMsg({
          type: detail.done && detail.installed === false ? 'error' : 'success',
          text: detail.message,
        });
      }
      if (typeof detail.done === 'boolean') {
        setInstallingJava(!detail.done);
      }
      if (detail.done && detail.installed) {
        onRefresh();
        onRefreshConfig();
      }
    };
    window.addEventListener('sekai-jre-status', onJreStatus);
    return () => window.removeEventListener('sekai-jre-status', onJreStatus);
  }, [onRefresh, onRefreshConfig]);

  useEffect(() => {
    if (!server) return;
    setName(server.name);
    setMemoryMB(server.memoryMB);
    setJvmPreset(server.jvmPreset);
    setJavaPort(server.javaPort);
    setBedrockPort(server.crossPlay?.enabled ? server.crossPlay.bedrockPort : server.bedrockPort);
    setAutoRestart(server.autoRestart);
    setAutoBackupEnabled(Boolean(server.autoBackup?.enabled));
    setAutoBackupInterval(
      server.autoBackup?.intervalMinutes && server.autoBackup.intervalMinutes >= 5
        ? server.autoBackup.intervalMinutes
        : 30,
    );
    setAutoBackupMaxKeep(
      typeof server.autoBackup?.maxKeep === 'number' ? server.autoBackup.maxKeep : 5,
    );
    setAutoBackupAnnounce(
      server.autoBackup ? Boolean(server.autoBackup.announceInGame) : true,
    );
    setEcoEnabled(Boolean(server.eco?.enabled));
    setEcoMode(server.eco?.mode === 'sleep' ? 'sleep' : 'light');
    setEcoIdleMinutes(server.eco?.idleMinutes && server.eco.idleMinutes > 0 ? server.eco.idleMinutes : 15);
    setEcoIdleTickRate(server.eco?.idleTickRate && server.eco.idleTickRate >= 2 ? server.eco.idleTickRate : 5);
    setEcoSleepMotd(server.eco?.sleepMotd || '');
    setChatCmdEnabled(server.chatCommands ? Boolean(server.chatCommands.enabled) : true);
    setChatCmdRequireOp(server.chatCommands ? Boolean(server.chatCommands.requireOp) : true);
    setChatCmdAllowedText((server.chatCommands?.allowedPlayers || []).join(', '));
    setOfflineMode(Boolean(server.offlineMode));
    setAllowCustomSkins(server.allowCustomSkins !== false);
    apiFetch<Record<string, string>>(`/api/servers/${server.id}/properties`)
      .then(setProps)
      .catch(() => {});
  }, [server?.id]);

  const handleSave = async () => {
    if (!server) return;
    setSaving(true);
    setMsg(null);
    try {
      const isBedrockOnly = server.engine === 'bds' || server.engine === 'powernukkitx';
      const nextProps: Record<string, string> = {
        ...props,
        'server-port': String(isBedrockOnly ? bedrockPort : javaPort),
      };
      if (server.engine === 'powernukkitx') {
        nextProps['xbox-auth'] = offlineMode ? 'off' : 'on';
      } else {
        nextProps['online-mode'] = offlineMode ? 'false' : 'true';
        if (server.engine === 'bds') {
          nextProps['disable-custom-skins'] = allowCustomSkins ? 'false' : 'true';
        } else {
          nextProps['enforce-secure-profile'] = offlineMode ? 'false' : 'true';
        }
      }
      const res = await apiFetch<{ properties: Record<string, string>; liveApplied: string[] }>(
        `/api/servers/${server.id}/properties?withMeta=true`,
        {
          method: 'PUT',
          body: JSON.stringify(nextProps),
        },
      );
      await apiFetch(`/api/servers/${server.id}`, {
        method: 'PUT',
        body: JSON.stringify({
          name,
          memoryMB,
          jvmPreset,
          javaPort,
          bedrockPort,
          autoRestart,
          autoBackup: {
            enabled: autoBackupEnabled,
            intervalMinutes: autoBackupInterval,
            maxKeep: autoBackupMaxKeep,
            announceInGame: autoBackupAnnounce,
          },
          eco: {
            enabled: ecoEnabled,
            mode: ecoMode,
            idleMinutes: ecoIdleMinutes,
            idleTickRate: ecoIdleTickRate,
            sleepMotd: ecoSleepMotd.trim(),
          },
          chatCommands: {
            enabled: chatCmdEnabled,
            requireOp: chatCmdRequireOp,
            allowedPlayers: chatCmdAllowedText
              .split(',')
              .map((s) => s.trim())
              .filter(Boolean),
          },
          offlineMode,
          allowCustomSkins,
          crossPlay: { ...server.crossPlay, bedrockPort },
        }),
      });
      setProps(res?.properties || nextProps);
      const liveList = res?.liveApplied || [];
      if (liveList.length > 0) {
        const keyMap: Record<string, string> = {
          gamemode: t.propLabels.gamemode,
          difficulty: t.propLabels.difficulty,
          'white-list': t.propLabels.whiteList,
          pvp: t.propLabels.pvp,
        };
        const names = liveList.map((k) => keyMap[k] || k).join(', ');
        setMsg({ type: 'success', text: `${t.savedLivePrefix} ${names}. ${t.savedRestartRest}` });
      } else {
        setMsg({ type: 'success', text: t.savedDefault });
      }
      onRefresh();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.saveErr });
    } finally {
      setSaving(false);
    }
  };

  const handleSaveAppConfig = async () => {
    setSavingApp(true);
    setMsg(null);
    try {
      await apiFetch('/api/config', {
        method: 'PUT',
        body: JSON.stringify({ curseforgeApiKey: curseforgeKey.trim() }),
      });
      setMsg({ type: 'success', text: t.appSavedMsg });
      onRefreshConfig();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.saveErr });
    } finally {
      setSavingApp(false);
    }
  };

  const handleSaveNickname = async () => {
    setSavingNickname(true);
    setMsg(null);
    const nextNick = nickname.trim().slice(0, 32) || generateLabMemberNickname();
    try {
      await apiFetch('/api/config', {
        method: 'PUT',
        body: JSON.stringify({ nickname: nextNick, nicknamePrompted: true }),
      });
      setNickname(nextNick);
      setMsg({ type: 'success', text: t.nicknameSavedMsg });
      onRefreshConfig();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.saveErr });
    } finally {
      setSavingNickname(false);
    }
  };

  const handleOptimizeLag = async () => {
    if (!server) return;
    setOptimizing(true);
    setMsg(null);
    try {
      const updated = await apiFetch<Record<string, string>>(`/api/servers/${server.id}/optimize-lag`, {
        method: 'POST',
      });
      setProps(updated);
      setMsg({ type: 'success', text: t.lagSuccess });
      onRefresh();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.lagFail });
    } finally {
      setOptimizing(false);
    }
  };

  const handleTestLiveBackup = async () => {
    if (!server) return;
    setTestingLiveBackup(true);
    setMsg(null);
    try {
      const bkp = await apiFetch<BackupInfo>(`/api/servers/${server.id}/backups/live`, {
        method: 'POST',
      });
      setMsg({ type: 'success', text: `${t.autoBackupTestSuccess} ${bkp.filename}` });
      onRefresh();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.saveErr });
    } finally {
      setTestingLiveBackup(false);
    }
  };

  const handleSleepNow = async () => {
    if (!server) return;
    setSleepingNow(true);
    setMsg(null);
    try {
      await apiFetch(`/api/servers/${server.id}/sleep`, { method: 'POST' });
      setMsg({ type: 'success', text: tAll.dashboard.sleepingBannerTitle });
      onRefresh();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.saveErr });
    } finally {
      setSleepingNow(false);
    }
  };

  const handleInstallJava = async () => {
    if (onEnsureJava && !getRemoteConnection().enabled) {
      onEnsureJava(() => {
        setMsg({ type: 'success', text: t.javaInstallSuccess });
        onRefresh();
        onRefreshConfig();
      }, { force: true });
      return;
    }
    const bridge = getAndroidBridge();
    if (bridge) {
      setInstallingJava(true);
      setMsg({ type: 'success', text: t.androidJavaStarted });
      bridge.installArm64Jre();
      return;
    }
    setInstallingJava(true);
    setMsg(null);
    try {
      await apiFetch('/api/system/install-java', { method: 'POST' });
      setMsg({ type: 'success', text: t.javaInstallSuccess });
      onRefresh();
      onRefreshConfig();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.javaInstallFail });
    } finally {
      setInstallingJava(false);
    }
  };

  const executeDelete = async () => {
    if (!server) return;
    setDeleting(true);
    setMsg(null);
    try {
      await apiFetch(`/api/servers/${server.id}`, { method: 'DELETE' });
      setConfirmDelete(false);
      setSection('menu');
      onDeleted();
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : t.deleteErr });
    } finally {
      setDeleting(false);
    }
  };

  const androidBridge = getAndroidBridge();
  const isRemote = getRemoteConnection().enabled;

  const renderMsgBanner = () =>
    msg ? (
      <div
        className={`rounded-2xl border px-4 py-2.5 text-sm ${
          msg.type === 'error'
            ? 'border-rose-500/35 bg-rose-500/10 text-rose-200'
            : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200'
        }`}
      >
        {msg.text}
      </div>
    ) : null;

  const renderBackHeader = (title: string, subtitle?: string) => (
    <div className="flex flex-wrap items-center justify-between gap-3">
      <div className="flex items-center gap-3">
        <button
          type="button"
          onClick={() => {
            setSection('menu');
            setMsg(null);
          }}
          className="flex items-center gap-1.5 rounded-xl border border-white/15 bg-white/5 px-3.5 py-2 text-xs font-semibold text-slate-200 hover:bg-white/10"
        >
          <ArrowLeft className="h-4 w-4" />
          {t.backToSettings}
        </button>
        <div>
          <h2 className="text-lg font-bold text-white">{title}</h2>
          {subtitle && <p className="text-xs text-slate-400">{subtitle}</p>}
        </div>
      </div>
    </div>
  );

  if (section === 'menu') {
    const categories: {
      id: SettingsSection;
      title: string;
      desc: string;
      badge: string;
      badgeTone: string;
      icon: typeof Server;
      iconBox: string;
      mobileOnly?: boolean;
    }[] = [
      {
        id: 'server' as SettingsSection,
        title: t.catServerTitle,
        desc: t.catServerDesc,
        badge: server ? server.name : tAll.common.noServers,
        badgeTone: server ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-200' : 'border-white/15 bg-white/5 text-slate-400',
        icon: Server,
        iconBox: 'bg-emerald-500/20 text-emerald-300',
      },
      {
        id: 'language' as SettingsSection,
        title: t.catLangTitle,
        desc: t.catLangDesc,
        badge: lang === 'tr' ? t.langTrLabel : t.langEnLabel,
        badgeTone: 'border-cyan-500/35 bg-cyan-500/15 text-cyan-200',
        icon: Languages,
        iconBox: 'bg-cyan-500/20 text-cyan-300',
        mobileOnly: true,
      },
      {
        id: 'remote' as SettingsSection,
        title: t.catRemoteTitle,
        desc: t.catRemoteDesc,
        badge: isRemote ? tAll.remote.remoteMode : tAll.remote.localMode,
        badgeTone: isRemote ? 'border-violet-500/35 bg-violet-500/15 text-violet-200' : 'border-white/15 bg-white/5 text-slate-300',
        icon: Link2,
        iconBox: 'bg-violet-500/20 text-violet-300',
      },
      {
        id: 'app' as SettingsSection,
        title: t.catAppTitle,
        desc: t.catAppDesc,
        badge: system?.javaDetected ? `Java ${t.javaReadyPrefix}` : `Java ${t.javaNotFound}`,
        badgeTone: system?.javaDetected ? 'border-emerald-500/35 bg-emerald-500/15 text-emerald-200' : 'border-amber-500/35 bg-amber-500/15 text-amber-200',
        icon: Sliders,
        iconBox: 'bg-amber-500/20 text-amber-300',
      },
      {
        id: 'updates' as SettingsSection,
        title: t.catUpdatesTitle,
        desc: t.catUpdatesDesc,
        badge: t.updatesSoonBadge,
        badgeTone: 'border-cyan-500/35 bg-cyan-500/15 text-cyan-200',
        icon: RefreshCw,
        iconBox: 'bg-cyan-500/20 text-cyan-300',
      },
    ];

    return (
      <div className="mx-auto max-w-4xl space-y-5">
        <div className="glass-panel rounded-3xl p-6">
          <div className="flex items-center gap-3">
            <div className="rounded-2xl bg-gradient-to-br from-emerald-500/20 to-cyan-500/20 p-3 text-emerald-300">
              <Settings className="h-6 w-6" />
            </div>
            <div>
              <h1 className="text-xl font-bold text-white">{t.settingsHubTitle}</h1>
              <p className="text-xs text-slate-400">{t.settingsHubSubtitle}</p>
            </div>
          </div>
        </div>

        <div className="space-y-3">
          {categories.map((cat) => {
            const Icon = cat.icon;
            return (
              <button
                key={cat.id}
                type="button"
                onClick={() => {
                  setSection(cat.id);
                  setMsg(null);
                }}
                className={`glass-card flex w-full items-center justify-between gap-4 rounded-2xl p-4 text-left transition hover:border-emerald-500/35 hover:bg-white/[0.04] ${
                  cat.mobileOnly ? 'md:hidden' : ''
                }`}
              >
                <div className="flex min-w-0 items-center gap-3.5">
                  <div className={`shrink-0 rounded-2xl p-3 ${cat.iconBox}`}>
                    <Icon className="h-5 w-5" />
                  </div>
                  <div className="min-w-0">
                    <div className="flex flex-wrap items-center gap-2">
                      <span className="text-sm font-bold text-white">{cat.title}</span>
                      <span className={`rounded-full border px-2.5 py-0.5 text-[10px] font-semibold ${cat.badgeTone}`}>
                        {cat.badge}
                      </span>
                    </div>
                    <p className="mt-1 text-xs text-slate-400">{cat.desc}</p>
                  </div>
                </div>
                <ChevronRight className="h-5 w-5 shrink-0 text-slate-400" />
              </button>
            );
          })}
        </div>
      </div>
    );
  }

  if (section === 'language') {
    return (
      <div className="mx-auto max-w-3xl space-y-5">
        {renderBackHeader(t.catLangTitle, t.catLangDesc)}
        <div className="grid gap-4 sm:grid-cols-2">
          {[
            { code: 'tr' as Lang, label: t.langTrLabel, desc: 'Tam Türkçe arayüz, durum mesajları ve yardım metinleri.' },
            { code: 'en' as Lang, label: t.langEnLabel, desc: 'Full English interface, status alerts, and guides.' },
          ].map((opt) => {
            const active = lang === opt.code;
            return (
              <button
                key={opt.code}
                type="button"
                onClick={() => onChangeLang(opt.code)}
                className={`glass-panel flex flex-col justify-between rounded-3xl border p-5 text-left transition ${
                  active ? 'border-emerald-500/50 bg-emerald-500/10' : 'border-white/10 hover:border-white/25'
                }`}
              >
                <div className="flex items-center justify-between">
                  <div className="flex items-center gap-2.5">
                    <Globe2 className={`h-5 w-5 ${active ? 'text-emerald-300' : 'text-slate-400'}`} />
                    <span className="text-base font-bold text-white">{opt.label}</span>
                  </div>
                  {active && (
                    <span className="flex items-center gap-1 rounded-full bg-emerald-500 px-2.5 py-0.5 text-[10px] font-bold text-slate-950">
                      <Check className="h-3 w-3" />
                      {t.langCurrentBadge}
                    </span>
                  )}
                </div>
                <p className="mt-2 text-xs text-slate-400">{opt.desc}</p>
              </button>
            );
          })}
        </div>
      </div>
    );
  }

  if (section === 'remote') {
    return (
      <div className="space-y-5">
        {renderBackHeader(t.catRemoteTitle, t.catRemoteDesc)}
        <RemoteConnectPage lang={lang} onReconnect={onRefresh} />
      </div>
    );
  }

  if (section === 'app') {
    return (
      <div className="mx-auto max-w-4xl space-y-5">
        {renderBackHeader(t.catAppTitle, t.catAppDesc)}
        {renderMsgBanner()}

        {/* Java Runtime Card */}
        <div className="glass-panel rounded-3xl p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div className="flex items-center gap-2.5">
              <Cpu className="h-5 w-5 text-emerald-400" />
              <div>
                <h3 className="text-base font-bold text-white">{t.runtimeTitle}</h3>
                <p className="text-xs text-slate-400">
                  {t.javaStatusLabel}{' '}
                  <strong className={system?.javaDetected ? 'text-emerald-300' : 'text-amber-300'}>
                    {system?.javaDetected ? `${t.javaReadyPrefix} (${system.javaVersion})` : t.javaNotFound}
                  </strong>
                </p>
              </div>
            </div>

            <div className="flex flex-wrap items-center gap-2">
              <button
                disabled={installingJava}
                onClick={handleInstallJava}
                className="flex items-center gap-1.5 rounded-xl border border-cyan-500/30 bg-cyan-500/15 px-3.5 py-2 text-xs font-semibold text-cyan-300 hover:bg-cyan-500/25"
              >
                {installingJava ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
                {t.installJavaBtn}
              </button>
              {androidBridge?.importArm64JreFile && (
                <button
                  onClick={() => androidBridge.importArm64JreFile?.()}
                  className="flex items-center gap-1.5 rounded-xl border border-violet-500/30 bg-violet-500/15 px-3.5 py-2 text-xs font-semibold text-violet-300 hover:bg-violet-500/25"
                >
                  {t.importAndroidJreBtn}
                </button>
              )}
            </div>
          </div>
        </div>

        {/* Lab Member Nickname Card */}
        <div className="glass-card rounded-2xl p-6">
          <h3 className="flex items-center gap-2 text-base font-bold text-white">
            <User className="h-4 w-4 text-cyan-400" />
            {t.nicknameTitle}
          </h3>
          <p className="mt-1 text-xs text-slate-400">{t.nicknameDesc}</p>
          <div className="mt-3 flex flex-wrap gap-2">
            <input
              type="text"
              maxLength={32}
              value={nickname}
              onChange={(e) => setNickname(e.target.value)}
              placeholder={t.nicknamePlaceholder}
              className="min-w-[200px] flex-1 rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2 text-xs text-white outline-none focus:border-cyan-500"
            />
            <button
              type="button"
              onClick={() => setNickname(generateLabMemberNickname())}
              className="flex items-center gap-1.5 rounded-xl border border-white/15 bg-white/5 px-3 py-2 text-xs font-semibold text-slate-200 hover:bg-white/10"
            >
              <Dices className="h-3.5 w-3.5" />
              {t.nicknameRandomBtn}
            </button>
            <button
              type="button"
              disabled={savingNickname}
              onClick={handleSaveNickname}
              className="flex items-center gap-1.5 rounded-xl bg-cyan-500 px-4 py-2 text-xs font-bold text-slate-950 hover:brightness-110 disabled:opacity-50"
            >
              {savingNickname ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
              {t.nicknameSaveBtn}
            </button>
          </div>
        </div>

        {/* CurseForge API Key Card */}
        <div className="glass-card rounded-2xl p-6">
          <h3 className="flex items-center gap-2 text-base font-bold text-white">
            <KeyRound className="h-4 w-4 text-amber-400" />
            {t.curseforgeTitle}
          </h3>
          <p className="mt-1 text-xs text-slate-400">{t.curseforgeDesc}</p>
          <div className="mt-3 flex flex-wrap gap-2">
            <input
              type="password"
              value={curseforgeKey}
              onChange={(e) => setCurseforgeKey(e.target.value)}
              placeholder={t.curseforgePlaceholder}
              className="min-w-[240px] flex-1 rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2 font-mono text-xs text-white outline-none focus:border-cyan-500"
            />
            <button
              type="button"
              disabled={savingApp}
              onClick={handleSaveAppConfig}
              className="flex items-center gap-1.5 rounded-xl bg-emerald-500 px-4 py-2 text-xs font-bold text-slate-950 hover:brightness-110 disabled:opacity-50"
            >
              {savingApp ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
              {t.saveAppBtn}
            </button>
          </div>
        </div>

        {/* System & App Info Card */}
        <div className="glass-card rounded-2xl p-6">
          <h3 className="mb-4 flex items-center gap-2 text-base font-bold text-white">
            <Sliders className="h-4 w-4 text-cyan-400" />
            {t.appSysInfoTitle}
          </h3>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <div className="rounded-xl border border-white/10 bg-slate-950/60 p-3">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.appOsLabel}</div>
              <div className="mt-1 font-mono text-xs font-semibold text-white">
                {system ? `${system.os}/${system.arch} (${system.platformMode})` : '...'}
              </div>
            </div>
            <div className="rounded-xl border border-white/10 bg-slate-950/60 p-3">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.appRamLabel}</div>
              <div className="mt-1 font-mono text-xs font-semibold text-white">
                {system ? `${system.ramFreeMB} / ${system.ramTotalMB} MB` : '...'}
              </div>
            </div>
            <div className="rounded-xl border border-white/10 bg-slate-950/60 p-3">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.appIpLabel}</div>
              <div className="mt-1 font-mono text-xs font-semibold text-cyan-300">{system?.localIP || '...'}</div>
            </div>
            <div className="rounded-xl border border-white/10 bg-slate-950/60 p-3">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.appApiPortLabel}</div>
              <div className="mt-1 font-mono text-xs font-semibold text-emerald-300">{config?.apiPort || 25580}</div>
            </div>
          </div>
        </div>

        {/* OS Archive & Fixed System Language Card */}
        <div className="glass-card rounded-2xl p-6">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h3 className="flex items-center gap-2 text-base font-bold text-white">
                <FolderOpen className="h-4 w-4 text-emerald-400" />
                {t.archiveTitle}
              </h3>
              <p className="mt-1 text-xs text-slate-400">{t.archiveDesc}</p>
            </div>
            {!androidBridge && archiveInfo?.platformMode !== 'android' && (
              <button
                type="button"
                onClick={async () => {
                  try {
                    await apiFetch('/api/archive/open', { method: 'POST', body: JSON.stringify({ category: '' }) });
                  } catch (e: unknown) {
                    setMsg({ type: 'error', text: e instanceof Error ? e.message : t.catAppTitle });
                  }
                }}
                className="flex items-center gap-1.5 rounded-xl border border-emerald-500/35 bg-emerald-500/15 px-3.5 py-2 text-xs font-semibold text-emerald-200 hover:bg-emerald-500/25"
              >
                <FolderOpen className="h-3.5 w-3.5" />
                {t.portableOpenFolderBtn}
              </button>
            )}
          </div>

          <div className="mt-4 space-y-2.5 text-xs">
            <div className="rounded-xl border border-white/10 bg-slate-950/60 px-3.5 py-2.5">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.portableSavedAt}</div>
              <div className="mt-1 break-all font-mono text-xs text-cyan-300">
                {archiveInfo?.dirs.root || system?.archiveDir || '...'}
              </div>
            </div>

            <div className="rounded-xl border border-white/10 bg-slate-950/60 px-3.5 py-2.5">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-[11px] font-semibold text-slate-300">{t.archiveSystemLangLabel}</span>
                <span className="rounded-full border border-cyan-500/35 bg-cyan-500/15 px-2.5 py-0.5 font-mono text-[10px] font-bold uppercase text-cyan-200">
                  {(archiveInfo?.systemLanguage || config?.systemLanguage || system?.systemLanguage || lang).toUpperCase()}
                </span>
              </div>
              <p className="mt-1 text-[11px] text-slate-400">{t.archiveSystemLangHint}</p>
            </div>

            {archiveInfo?.dirs && (
              <div className="rounded-xl border border-white/10 bg-slate-950/60 px-3.5 py-2.5">
                <div className="mb-1.5 text-[10px] uppercase tracking-wider text-slate-400">{t.archiveSubfoldersLabel}</div>
                <div className="flex flex-wrap gap-1.5 font-mono text-[11px] text-slate-300">
                  {[
                    archiveInfo.dirs.servers,
                    archiveInfo.dirs.worlds,
                    archiveInfo.dirs.templates,
                    archiveInfo.dirs.mods,
                    archiveInfo.dirs.skins,
                  ].map((dirPath) => {
                    const seg = dirPath.split(/[\\/]/).filter(Boolean).pop() || dirPath;
                    return (
                      <span key={dirPath} className="rounded-lg border border-white/10 bg-white/5 px-2 py-0.5">
                        {seg}
                      </span>
                    );
                  })}
                </div>
              </div>
            )}
          </div>
        </div>

        {/* About & Publisher Card */}
        <div className="glass-card rounded-2xl p-6">
          <div className="flex flex-wrap items-center gap-3.5">
            <img
              src="/logo.png"
              alt={tAll.appName}
              className="h-14 w-14 shrink-0 rounded-2xl object-cover shadow-lg ring-1 ring-white/15"
            />
            <div className="min-w-0 flex-1">
              <div className="flex items-center gap-2">
                <ShieldCheck className="h-4 w-4 shrink-0 text-emerald-400" />
                <h3 className="text-base font-bold text-white">{t.aboutTitle}</h3>
              </div>
              <p className="mt-0.5 text-xs text-slate-400 break-words">{tAll.appName}</p>
            </div>
          </div>
          <div className="mt-4 flex flex-wrap gap-2.5 text-xs">
            <div className="min-w-0 flex-1 basis-[140px] rounded-xl border border-white/10 bg-slate-950/60 px-3.5 py-2.5">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.aboutPublisher}</div>
              <div className="mt-1 break-words font-semibold text-white">mkkurisu</div>
            </div>
            <button
              type="button"
              onClick={() => openExternalUrl(GITHUB_REPO_URL)}
              className="group min-w-0 flex-[2] basis-[220px] rounded-xl border border-white/10 bg-slate-950/60 px-3.5 py-2.5 text-left transition hover:border-cyan-500/40 hover:bg-cyan-500/5"
            >
              <div className="flex items-center justify-between text-[10px] uppercase tracking-wider text-slate-400">
                <span>{t.aboutCompany}</span>
                <ExternalLink className="h-3 w-3 text-cyan-400 opacity-75 group-hover:opacity-100" />
              </div>
              <div className="mt-1 break-all font-mono text-[11px] font-semibold text-cyan-300 group-hover:underline">
                github.com/mkkurisu/SekaiLab_MC
              </div>
            </button>
            <button
              type="button"
              onClick={() => openExternalUrl(GITHUB_LICENSE_URL)}
              className="group min-w-0 flex-1 basis-[150px] rounded-xl border border-white/10 bg-slate-950/60 px-3.5 py-2.5 text-left transition hover:border-emerald-500/40 hover:bg-emerald-500/5"
            >
              <div className="flex items-center justify-between text-[10px] uppercase tracking-wider text-slate-400">
                <span>{t.aboutLicense}</span>
                <ExternalLink className="h-3 w-3 text-emerald-400 opacity-75 group-hover:opacity-100" />
              </div>
              <div className="mt-1 break-words font-semibold text-emerald-300 group-hover:underline">{t.aboutLicenseValue}</div>
            </button>
            <button
              type="button"
              onClick={() => openExternalUrl(HOW_TO_USE_URL)}
              className="group min-w-0 flex-1 basis-[180px] rounded-xl border border-violet-500/25 bg-violet-500/10 px-3.5 py-2.5 text-left transition hover:border-violet-400/50 hover:bg-violet-500/15"
            >
              <div className="flex items-center justify-between text-[10px] uppercase tracking-wider text-violet-200/80">
                <span className="flex items-center gap-1">
                  <BookOpen className="h-3 w-3" />
                  {t.aboutHowToUseLabel}
                </span>
                <ExternalLink className="h-3 w-3 text-violet-300 opacity-80 group-hover:opacity-100" />
              </div>
              <div className="mt-1 break-words font-semibold text-violet-200 group-hover:underline">{t.aboutHowToUseValue}</div>
            </button>
          </div>
        </div>

        {/* Android Controls (visible only on Android WebView) */}
        {androidBridge && (
          <div className="glass-card rounded-2xl border border-violet-500/25 p-6">
            <h3 className="flex items-center gap-2 text-base font-bold text-white">
              <Smartphone className="h-4 w-4 text-violet-400" />
              {t.appAndroidTitle}
            </h3>
            <p className="mt-1 text-xs text-slate-400">{t.appBatteryHint}</p>
            <div className="mt-4 flex flex-wrap gap-2.5">
              <button
                type="button"
                onClick={() => androidBridge.requestBatteryUnrestricted()}
                className="flex items-center gap-2 rounded-xl border border-emerald-500/35 bg-emerald-500/15 px-4 py-2 text-xs font-semibold text-emerald-200 hover:bg-emerald-500/25"
              >
                <BatteryCharging className="h-4 w-4" />
                {t.appBatteryBtn}
              </button>
              <button
                type="button"
                onClick={() => androidBridge.stopLocalService()}
                className="flex items-center gap-2 rounded-xl border border-rose-500/35 bg-rose-500/15 px-4 py-2 text-xs font-semibold text-rose-200 hover:bg-rose-500/25"
              >
                <PowerOff className="h-4 w-4" />
                {t.appStopServiceBtn}
              </button>
            </div>
          </div>
        )}
      </div>
    );
  }

  if (section === 'updates') {
    return (
      <div className="mx-auto max-w-4xl space-y-5">
        {renderBackHeader(t.updatesPageTitle, t.updatesPageSubtitle)}

        <div className="glass-panel rounded-3xl border border-cyan-500/30 p-6">
          <div className="flex flex-wrap items-center justify-between gap-4">
            <div className="flex items-center gap-3">
              <div className="rounded-2xl bg-cyan-500/20 p-3 text-cyan-300">
                <RefreshCw className="h-5 w-5" />
              </div>
              <div>
                <div className="flex flex-wrap items-center gap-2">
                  <h3 className="text-base font-bold text-white">{t.updatesPageTitle}</h3>
                  <span className="rounded-full border border-cyan-500/35 bg-cyan-500/15 px-2.5 py-0.5 text-[10px] font-bold uppercase text-cyan-200">
                    {t.updatesSoonBadge}
                  </span>
                </div>
                <p className="mt-0.5 text-xs text-slate-400">{t.updatesPageSubtitle}</p>
              </div>
            </div>

            <button
              type="button"
              onClick={() => setUpdatesChecked(true)}
              className="flex items-center gap-2 rounded-2xl border border-cyan-500/40 bg-cyan-500/15 px-4 py-2 text-xs font-semibold text-cyan-200 hover:bg-cyan-500/25"
            >
              <RefreshCw className="h-3.5 w-3.5" />
              {t.updatesCheckBtn}
            </button>
          </div>

          <div className="mt-4 grid gap-3 sm:grid-cols-2">
            <div className="min-w-0 rounded-2xl border border-white/10 bg-slate-950/60 p-3.5">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.updatesCurrentVerLabel}</div>
              <div className="mt-1 break-words font-mono text-sm font-bold text-white">v0.1.0-dev</div>
            </div>
            <div className="min-w-0 rounded-2xl border border-white/10 bg-slate-950/60 p-3.5">
              <div className="text-[10px] uppercase tracking-wider text-slate-400">{t.updatesChannelLabel}</div>
              <div className="mt-1 break-words font-mono text-xs font-semibold text-cyan-300">GitHub Releases (mkkurisu/SekaiLab_MC)</div>
            </div>
          </div>

          <div
            className={`mt-4 rounded-2xl border px-4 py-3 text-xs transition ${
              updatesChecked
                ? 'border-cyan-400/50 bg-cyan-500/15 text-cyan-100'
                : 'border-amber-500/30 bg-amber-500/10 text-amber-200'
            }`}
          >
            <div className="font-bold">
              {t.updatesSoonBadge} — {t.updatesComingSoonBanner}
            </div>
            <p className="mt-1 text-[11px] opacity-90">{t.updatesRoadmapHint}</p>
          </div>
        </div>

        <div className="glass-card rounded-2xl p-6">
          <div className="flex items-center gap-2">
            <Clock className="h-4 w-4 text-slate-400" />
            <h4 className="text-sm font-bold text-white">{t.updatesChangelogTitle}</h4>
          </div>
          <p className="mt-2 rounded-xl border border-white/10 bg-slate-950/50 px-4 py-3 text-xs text-slate-300">
            {t.updatesChangelogEmpty}
          </p>
        </div>
      </div>
    );
  }

  // section === 'server'
  if (!server) {
    return (
      <div className="space-y-5">
        {renderBackHeader(t.catServerTitle)}
        <div className="glass-card rounded-2xl p-8 text-center text-sm text-slate-400">{t.selectServerFirst}</div>
      </div>
    );
  }

  const isBDS = server.engine === 'bds';
  const isBedrockOnly = server.engine === 'bds' || server.engine === 'powernukkitx';
  const supportsBedrockPort = isBedrockOnly || Boolean(server.crossPlay?.enabled);

  return (
    <div className="space-y-5">
      {renderBackHeader(t.catServerTitle, server.name)}

      {renderMsgBanner()}

      {/* Runtime & Server Settings Card */}
      <div className="glass-panel rounded-3xl p-6">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div className="flex items-center gap-2.5">
            <Cpu className="h-5 w-5 text-emerald-400" />
            <div>
              <h2 className="text-lg font-bold text-white">{t.runtimeTitle}</h2>
              {!isBDS && (
                <p className="text-xs text-slate-400">
                  {t.javaStatusLabel}{' '}
                  <strong className={system?.javaDetected ? 'text-emerald-300' : 'text-amber-300'}>
                    {system?.javaDetected ? `${t.javaReadyPrefix} (${system.javaVersion})` : t.javaNotFound}
                  </strong>
                </p>
              )}
            </div>
          </div>

          <div className="flex flex-wrap items-center gap-2">
            {!isBDS && (
              <button
                disabled={installingJava}
                onClick={handleInstallJava}
                className="flex items-center gap-1.5 rounded-xl border border-cyan-500/30 bg-cyan-500/15 px-3.5 py-2 text-xs font-semibold text-cyan-300 hover:bg-cyan-500/25"
              >
                {installingJava ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
                {t.installJavaBtn}
              </button>
            )}
            {!isBDS && androidBridge?.importArm64JreFile && (
              <button
                onClick={() => androidBridge.importArm64JreFile?.()}
                className="flex items-center gap-1.5 rounded-xl border border-violet-500/30 bg-violet-500/15 px-3.5 py-2 text-xs font-semibold text-violet-300 hover:bg-violet-500/25"
              >
                {t.importAndroidJreBtn}
              </button>
            )}
            <button
              disabled={saving}
              onClick={handleSave}
              className="flex items-center gap-2 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-5 py-2 text-xs font-semibold text-slate-950 hover:brightness-110"
            >
              {saving ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Save className="h-3.5 w-3.5" />}
              {t.saveBtn}
            </button>
          </div>
        </div>

        <div className="mt-5 grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
          <div>
            <label className="mb-1 block text-xs text-slate-400">{t.serverName}</label>
            <input
              value={name}
              onChange={(e) => setName(e.target.value)}
              className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-sm text-white outline-none"
            />
          </div>
          {!isBDS && (
            <div>
              <label className="mb-1 block text-xs text-slate-400">{t.ramLabel} ({memoryMB} MB)</label>
              <input
                type="range"
                min={512}
                max={16384}
                step={512}
                value={memoryMB}
                onChange={(e) => setMemoryMB(Number(e.target.value))}
                className="mt-2 w-full accent-emerald-500"
              />
            </div>
          )}
          {!isBDS && (
            <div>
              <label className="mb-1 block text-xs text-slate-400">{t.jvmProfile}</label>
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
          {!isBedrockOnly && (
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
          {supportsBedrockPort && (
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

        <div className="mt-4 space-y-3">
          <div className="space-y-2 rounded-2xl border border-amber-500/25 bg-amber-500/5 p-4">
            <label className="flex items-start gap-3 text-sm text-slate-200">
              <input
                type="checkbox"
                checked={offlineMode}
                onChange={(e) => {
                  const next = e.target.checked;
                  setOfflineMode(next);
                  setProps((prev) => ({
                    ...prev,
                    'online-mode': next ? 'false' : 'true',
                    ...(server.engine !== 'bds' && server.engine !== 'powernukkitx'
                      ? { 'enforce-secure-profile': next ? 'false' : 'true' }
                      : {}),
                  }));
                }}
                className="mt-0.5 h-4 w-4 accent-amber-400"
              />
              <div>
                <div className="font-semibold text-white">{t.offlineTitle}</div>
                <p className="mt-0.5 text-xs text-slate-400">{t.offlineDesc}</p>
              </div>
            </label>
            {offlineMode && (
              <p className="pl-7 text-[11px] text-amber-300/90">{t.offlineTip}</p>
            )}
          </div>

          <div className="space-y-2 rounded-2xl border border-cyan-500/25 bg-cyan-500/5 p-4">
            <label className="flex items-start gap-3 text-sm text-slate-200">
              <input
                type="checkbox"
                checked={allowCustomSkins}
                onChange={(e) => {
                  const next = e.target.checked;
                  setAllowCustomSkins(next);
                  if (server.engine === 'bds') {
                    setProps((prev) => ({
                      ...prev,
                      'disable-custom-skins': next ? 'false' : 'true',
                    }));
                  }
                }}
                className="mt-0.5 h-4 w-4 accent-cyan-400"
              />
              <div>
                <div className="font-semibold text-white">{t.allowCustomSkinsTitle}</div>
                <p className="mt-0.5 text-xs text-slate-400">{t.allowCustomSkinsDesc}</p>
              </div>
            </label>
            {allowCustomSkins && (
              <p className="pl-7 text-[11px] text-cyan-300/90">{t.allowCustomSkinsTip}</p>
            )}
          </div>
        </div>
      </div>

      {/* Watchdog & Scheduled Auto-Backup Card */}
      <div className="glass-panel rounded-3xl border border-violet-500/25 p-6 space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h3 className="flex items-center gap-2 text-base font-bold text-white">
              <RefreshCw className="h-4 w-4 text-violet-400" />
              {t.watchdogCardTitle}
            </h3>
            <p className="mt-1 text-xs text-slate-400">{t.watchdogCardDesc}</p>
          </div>
          <button
            type="button"
            disabled={testingLiveBackup}
            onClick={handleTestLiveBackup}
            className="flex items-center gap-2 rounded-xl border border-violet-500/40 bg-violet-500/15 px-3.5 py-2 text-xs font-semibold text-violet-200 hover:bg-violet-500/25 disabled:opacity-50"
          >
            {testingLiveBackup ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}
            {testingLiveBackup ? t.autoBackupTestingBtn : t.autoBackupTestBtn}
          </button>
        </div>

        <label className="flex items-center gap-3 rounded-2xl border border-white/10 bg-slate-950/55 px-4 py-3 text-sm text-slate-200">
          <input
            type="checkbox"
            checked={autoRestart}
            onChange={(e) => setAutoRestart(e.target.checked)}
            className="h-4 w-4 accent-emerald-500"
          />
          <span className="font-medium text-white">{t.autoRestartLabel}</span>
        </label>

        <div className="rounded-2xl border border-white/10 bg-slate-950/55 p-4 space-y-3">
          <div className="flex flex-wrap items-center justify-between gap-2">
            <div>
              <div className="flex items-center gap-2 text-sm font-semibold text-white">
                <Clock className="h-4 w-4 text-cyan-400" />
                {t.autoBackupTitle}
              </div>
              <p className="mt-0.5 text-xs text-slate-400">{t.autoBackupDesc}</p>
            </div>
            <label className="flex items-center gap-2 text-xs font-semibold text-emerald-300">
              <input
                type="checkbox"
                checked={autoBackupEnabled}
                onChange={(e) => setAutoBackupEnabled(e.target.checked)}
                className="h-4 w-4 accent-emerald-500"
              />
              {t.autoBackupEnableLabel}
            </label>
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-xs text-slate-400">{t.autoBackupIntervalLabel}</label>
              <select
                value={autoBackupInterval}
                onChange={(e) => setAutoBackupInterval(Number(e.target.value))}
                className="w-full rounded-xl border border-white/10 bg-slate-900 px-3 py-2 text-xs font-semibold text-white outline-none"
              >
                <option value={15}>15 min</option>
                <option value={30}>30 min</option>
                <option value={60}>60 min (1h)</option>
                <option value={120}>120 min (2h)</option>
                <option value={360}>360 min (6h)</option>
              </select>
            </div>
            <div>
              <label className="mb-1 block text-xs text-slate-400">{t.autoBackupMaxKeepLabel}</label>
              <select
                value={autoBackupMaxKeep}
                onChange={(e) => setAutoBackupMaxKeep(Number(e.target.value))}
                className="w-full rounded-xl border border-white/10 bg-slate-900 px-3 py-2 text-xs font-semibold text-white outline-none"
              >
                <option value={3}>3</option>
                <option value={5}>5</option>
                <option value={10}>10</option>
                <option value={20}>20</option>
                <option value={0}>{t.autoBackupUnlimited}</option>
              </select>
            </div>
          </div>

          <label className="flex items-center gap-2.5 text-xs text-slate-300">
            <input
              type="checkbox"
              checked={autoBackupAnnounce}
              onChange={(e) => setAutoBackupAnnounce(e.target.checked)}
              className="h-4 w-4 accent-cyan-400"
            />
            {t.autoBackupAnnounceLabel}
          </label>

          {server.status !== 'online' && (
            <p className="text-[11px] text-slate-400">{t.autoBackupTestOfflineHint}</p>
          )}
        </div>
      </div>

      {/* Smart Eco Mode & Wake-on-Join Card */}
      <div className="glass-panel rounded-3xl border border-indigo-500/25 p-6 space-y-4">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h3 className="flex items-center gap-2 text-base font-bold text-white">
              <Moon className="h-4 w-4 text-indigo-400" />
              {t.ecoCardTitle}
            </h3>
            <p className="mt-1 text-xs text-slate-400">{t.ecoCardDesc}</p>
          </div>
          {server.status !== 'sleeping' && (
            <button
              type="button"
              disabled={sleepingNow}
              onClick={handleSleepNow}
              className="flex items-center gap-2 rounded-xl border border-indigo-500/40 bg-indigo-500/15 px-3.5 py-2 text-xs font-semibold text-indigo-200 hover:bg-indigo-500/25 disabled:opacity-50"
            >
              {sleepingNow ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Moon className="h-3.5 w-3.5" />}
              {t.ecoSleepNowBtn}
            </button>
          )}
        </div>

        <label className="flex items-center gap-3 rounded-2xl border border-white/10 bg-slate-950/55 px-4 py-3 text-sm text-slate-200">
          <input
            type="checkbox"
            checked={ecoEnabled}
            onChange={(e) => setEcoEnabled(e.target.checked)}
            className="h-4 w-4 accent-indigo-400"
          />
          <span className="font-medium text-white">{t.ecoEnableLabel}</span>
        </label>

        <div className="grid gap-3 sm:grid-cols-3">
          <div>
            <label className="mb-1 block text-xs text-slate-400">{t.ecoModeLabel}</label>
            <select
              value={ecoMode}
              onChange={(e) => setEcoMode(e.target.value === 'sleep' ? 'sleep' : 'light')}
              className="w-full rounded-xl border border-white/10 bg-slate-900 px-3 py-2 text-xs font-semibold text-white outline-none"
            >
              {!isBedrockOnly && <option value="light">{t.ecoModeLight}</option>}
              <option value="sleep">{t.ecoModeSleep}</option>
            </select>
          </div>
          <div>
            <label className="mb-1 block text-xs text-slate-400">{t.ecoIdleMinutesLabel}</label>
            <select
              value={ecoIdleMinutes}
              onChange={(e) => setEcoIdleMinutes(Number(e.target.value))}
              className="w-full rounded-xl border border-white/10 bg-slate-900 px-3 py-2 text-xs font-semibold text-white outline-none"
            >
              <option value={5}>5 min</option>
              <option value={10}>10 min</option>
              <option value={15}>15 min</option>
              <option value={30}>30 min</option>
              <option value={60}>60 min</option>
              <option value={120}>120 min</option>
            </select>
          </div>
          {ecoMode === 'light' && !isBedrockOnly && (
            <div>
              <label className="mb-1 block text-xs text-slate-400">{t.ecoTickRateLabel}</label>
              <select
                value={ecoIdleTickRate}
                onChange={(e) => setEcoIdleTickRate(Number(e.target.value))}
                className="w-full rounded-xl border border-white/10 bg-slate-900 px-3 py-2 text-xs font-semibold text-white outline-none"
              >
                <option value={2}>2 TPS</option>
                <option value={4}>4 TPS</option>
                <option value={5}>5 TPS</option>
                <option value={8}>8 TPS</option>
                <option value={10}>10 TPS</option>
              </select>
            </div>
          )}
        </div>

        {(ecoMode === 'sleep' || isBedrockOnly) && (
          <div>
            <label className="mb-1 block text-xs text-slate-400">{t.ecoSleepMotdLabel}</label>
            <input
              value={ecoSleepMotd}
              onChange={(e) => setEcoSleepMotd(e.target.value)}
              placeholder={t.ecoSleepMotdPlaceholder}
              className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2 text-xs text-white outline-none focus:border-indigo-400"
            />
          </div>
        )}

        <p className="text-[11px] text-slate-400">
          {ecoMode === 'sleep' || isBedrockOnly ? t.ecoModeSleepHint : t.ecoModeLightHint}
        </p>
      </div>

      {/* In-Game !sekai OP Chat Commands Card */}
      <div className="glass-panel rounded-3xl border border-emerald-500/20 p-6 space-y-4">
        <div>
          <h3 className="flex items-center gap-2 text-base font-bold text-white">
            <MessageSquare className="h-4 w-4 text-emerald-400" />
            {t.chatCmdCardTitle}
          </h3>
          <p className="mt-1 text-xs text-slate-400">{t.chatCmdCardDesc}</p>
        </div>

        <div className="grid gap-2.5 sm:grid-cols-2">
          <label className="flex items-center gap-3 rounded-2xl border border-white/10 bg-slate-950/55 px-4 py-3 text-xs text-slate-200">
            <input
              type="checkbox"
              checked={chatCmdEnabled}
              onChange={(e) => setChatCmdEnabled(e.target.checked)}
              className="h-4 w-4 accent-emerald-500"
            />
            <span className="font-medium text-white">{t.chatCmdEnableLabel}</span>
          </label>
          <label className="flex items-center gap-3 rounded-2xl border border-white/10 bg-slate-950/55 px-4 py-3 text-xs text-slate-200">
            <input
              type="checkbox"
              checked={chatCmdRequireOp}
              onChange={(e) => setChatCmdRequireOp(e.target.checked)}
              className="h-4 w-4 accent-emerald-500"
            />
            <span className="font-medium text-white">{t.chatCmdRequireOpLabel}</span>
          </label>
        </div>

        <div>
          <label className="mb-1 block text-xs text-slate-400">{t.chatCmdAllowedLabel}</label>
          <input
            value={chatCmdAllowedText}
            onChange={(e) => setChatCmdAllowedText(e.target.value)}
            placeholder={t.chatCmdAllowedPlaceholder}
            className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2 text-xs text-white outline-none focus:border-emerald-400"
          />
        </div>

        <div className="flex flex-wrap items-center gap-1.5 text-[11px]">
          <span className="mr-1 font-medium text-slate-400">{t.chatCmdListLabel}</span>
          {['!durum', '!yedek', '!zaman <isim>', '!saat sabah|gece', '!hava acik|yagmur', '!kaydet', '!sekai'].map((cmd) => (
            <code
              key={cmd}
              className="rounded-lg border border-emerald-500/25 bg-emerald-500/10 px-2 py-0.5 font-mono text-[11px] text-emerald-300"
            >
              {cmd}
            </code>
          ))}
        </div>
      </div>

      {/* Low-Lag Optimization Card */}
      {(() => {
        const viewDist = Number(props['view-distance'] || 0);
        const highViewDist = viewDist > 12;
        return (
          <div className={`rounded-2xl border p-5 ${highViewDist ? 'border-amber-500/40 bg-amber-500/10' : 'border-emerald-500/25 bg-emerald-500/5'}`}>
            <div className="flex flex-wrap items-center justify-between gap-4">
              <div>
                <h3 className="flex items-center gap-2 text-sm font-bold text-white">
                  <Zap className={`h-4 w-4 ${highViewDist ? 'text-amber-400' : 'text-emerald-400'}`} />
                  {t.lagTitle}
                </h3>
                <p className="mt-1 text-xs text-slate-300">
                  {highViewDist
                    ? `${t.lagHighWarnPrefix}${viewDist}${t.lagHighWarnSuffix}`
                    : t.lagDefaultDesc}
                </p>
              </div>
              <button
                disabled={optimizing}
                onClick={handleOptimizeLag}
                className="flex items-center gap-2 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-4 py-2 text-xs font-bold text-slate-950 hover:brightness-110 disabled:opacity-50"
              >
                {optimizing ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Zap className="h-3.5 w-3.5" />}
                {t.lagBtn}
              </button>
            </div>
          </div>
        );
      })()}

      {/* server.properties Editor */}
      <div className="glass-card rounded-2xl p-6">
        <h3 className="mb-4 flex items-center gap-2 text-base font-bold text-white">
          <Settings className="h-4 w-4 text-cyan-400" />
          {t.propsTitle}
        </h3>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
          {PROPERTY_FIELDS.map((f) => {
            const val = props[f.key] ?? '';
            return (
              <div key={f.key} className="rounded-xl border border-white/10 bg-slate-950/50 p-3">
                <label className="mb-1.5 block text-xs font-medium text-slate-300">{f.label}</label>
                {f.type === 'bool' ? (
                  <button
                    onClick={() => {
                      const nextVal = val === 'true' ? 'false' : 'true';
                      setProps({ ...props, [f.key]: nextVal });
                      if (f.key === 'online-mode') {
                        setOfflineMode(nextVal === 'false');
                      }
                    }}
                    className={`rounded-lg px-3 py-1.5 text-xs font-semibold ${val === 'true' ? 'bg-emerald-500/20 text-emerald-300' : 'bg-slate-800 text-slate-400'}`}
                  >
                    {val === 'true' ? t.boolOn : t.boolOff}
                  </button>
                ) : f.type === 'select' ? (
                  <select
                    value={val}
                    onChange={(e) => setProps({ ...props, [f.key]: e.target.value })}
                    className="w-full rounded-lg border border-white/10 bg-slate-900 px-2.5 py-1.5 text-xs text-white outline-none"
                  >
                    {f.options?.map((o) => (
                      <option key={o} value={o}>
                        {o}
                      </option>
                    ))}
                  </select>
                ) : (
                  <input
                    type={f.type}
                    value={val}
                    onChange={(e) => setProps({ ...props, [f.key]: e.target.value })}
                    className="w-full rounded-lg border border-white/10 bg-slate-900 px-2.5 py-1.5 text-xs text-white outline-none"
                  />
                )}
              </div>
            );
          })}
        </div>
      </div>

      {/* Portable Packages (.slsf / .slwp / .sltp) */}
      <div className="glass-card rounded-2xl p-6">
        <div className="flex flex-wrap items-start justify-between gap-3">
          <div>
            <h4 className="flex items-center gap-2 text-base font-bold text-white">
              <Package className="h-4 w-4 text-violet-400" />
              {t.portableTitle}
            </h4>
            <p className="mt-1 text-xs text-slate-400">{t.portableDesc}</p>
          </div>
          {!androidBridge && archiveInfo?.platformMode !== 'android' && (
            <button
              type="button"
              onClick={async () => {
                try {
                  await apiFetch('/api/archive/open', { method: 'POST', body: JSON.stringify({ category: 'servers' }) });
                } catch {
                  // ignore
                }
              }}
              className="flex items-center gap-1.5 rounded-xl border border-white/15 bg-white/5 px-3 py-1.5 text-xs font-semibold text-slate-200 hover:bg-white/10"
            >
              <FolderOpen className="h-3.5 w-3.5" />
              {t.portableOpenFolderBtn}
            </button>
          )}
        </div>

        {(server.status === 'online' || server.status === 'starting') && (
          <div className="mt-3 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3 py-2 text-xs text-amber-200">
            {t.portableStopFirstHint}
          </div>
        )}

        <div className="mt-4 flex flex-wrap gap-2">
          {(['slsf', 'slwp', 'sltp'] as PackageType[]).map((pkgType) => {
            const label = pkgType === 'slsf' ? t.exportSlsfBtn : pkgType === 'slwp' ? t.exportSlwpBtn : t.exportSltpBtn;
            const disabled =
              pkgBusy ||
              ((pkgType === 'slsf' || pkgType === 'slwp') && (server.status === 'online' || server.status === 'starting'));
            return (
              <button
                key={pkgType}
                type="button"
                disabled={disabled}
                onClick={async () => {
                  setPkgBusy(true);
                  setMsg(null);
                  setPkgJob(null);
                  try {
                    const started = await apiFetch<PackageJobStatus>(`/api/servers/${server.id}/packages/export`, {
                      method: 'POST',
                      body: JSON.stringify({ type: pkgType, worldName: server.activeWorld }),
                    });
                    setPkgJob(started);
                    const done = await pollPackageJob(started.id, (j) => setPkgJob(j));
                    setPkgJob(done);
                    setMsg({ type: 'success', text: `${t.portableSavedAt} ${done.outputPath || done.filename || ''}` });
                  } catch (e: unknown) {
                    setMsg({ type: 'error', text: e instanceof Error ? e.message : t.portableWorking });
                  } finally {
                    setPkgBusy(false);
                  }
                }}
                className="flex items-center gap-1.5 rounded-xl border border-violet-500/35 bg-violet-500/15 px-3.5 py-2 text-xs font-semibold text-violet-200 hover:bg-violet-500/25 disabled:opacity-45"
              >
                {pkgBusy ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Archive className="h-3.5 w-3.5" />}
                {label}
              </button>
            );
          })}

          {(['slwp', 'sltp'] as PackageType[]).map((impType) => {
            const label = impType === 'slwp' ? t.importSlwpBtn : t.importSltpBtn;
            const disabled = pkgBusy || server.status === 'online' || server.status === 'starting';
            return (
              <label
                key={impType}
                className={`flex cursor-pointer items-center gap-1.5 rounded-xl border border-cyan-500/35 bg-cyan-500/15 px-3.5 py-2 text-xs font-semibold text-cyan-200 hover:bg-cyan-500/25 ${
                  disabled ? 'pointer-events-none opacity-45' : ''
                }`}
              >
                <Upload className="h-3.5 w-3.5" />
                <span>{label}</span>
                <input
                  type="file"
                  className="hidden"
                  accept={impType === 'slwp' ? '.slwp,.zip' : '.sltp,.zip'}
                  disabled={disabled}
                  onChange={async (e) => {
                    const f = e.target.files?.[0];
                    e.target.value = '';
                    if (!f) return;
                    setPkgBusy(true);
                    setMsg(null);
                    setPkgJob(null);
                    try {
                      const fd = new FormData();
                      fd.append('targetServerId', server.id);
                      fd.append('file', f);
                      const started = await uploadFormDataWithProgress<PackageJobStatus>('/api/packages/import', fd, (upPct) => {
                        setPkgJob({
                          id: 'uploading',
                          kind: 'import',
                          packageType: impType,
                          phase: 'scanning',
                          percent: Math.round(upPct * 0.45),
                          processedBytes: 0,
                          totalBytes: f.size,
                          processedFiles: 0,
                          totalFiles: 0,
                          done: false,
                          updatedAt: new Date().toISOString(),
                        });
                      });
                      setPkgJob(started);
                      const done = await pollPackageJob(started.id, (j) => setPkgJob({ ...j, percent: 45 + Math.round((j.percent || 0) * 0.55) }));
                      setPkgJob(done);
                      setMsg({ type: 'success', text: `${done.serverName || f.name}` });
                      onRefresh();
                    } catch (err: unknown) {
                      setMsg({ type: 'error', text: err instanceof Error ? err.message : t.portableWorking });
                    } finally {
                      setPkgBusy(false);
                    }
                  }}
                />
              </label>
            );
          })}
        </div>

        {pkgJob && (
          <div className="mt-4 space-y-2 rounded-2xl border border-white/10 bg-slate-950/65 p-3.5">
            <div className="flex flex-wrap items-center justify-between gap-2 text-xs">
              <span className="font-mono font-semibold text-cyan-200">
                .{pkgJob.packageType} • {pkgJob.phase} {pkgJob.filename ? `(${pkgJob.filename})` : ''}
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
                    className="flex items-center gap-1 rounded-lg bg-emerald-500 px-3 py-1 text-[11px] font-bold text-slate-950 hover:brightness-110"
                  >
                    <Download className="h-3 w-3" />
                    {t.portableDownloadBtn}
                  </button>
                )}
              </div>
            </div>
            <div className="h-2 overflow-hidden rounded-full bg-slate-800">
              <div
                className="h-full rounded-full bg-gradient-to-r from-violet-500 to-cyan-400 transition-all duration-200"
                style={{ width: `${pkgJob.percent}%` }}
              />
            </div>
            {pkgJob.outputPath && pkgJob.done && !pkgJob.error && (
              <div className="break-all font-mono text-[10px] text-slate-400">
                {t.portableSavedAt} {pkgJob.outputPath}
              </div>
            )}
          </div>
        )}
      </div>

      {/* Danger Zone */}
      <div className="rounded-2xl border border-rose-500/25 bg-rose-500/5 p-5">
        <div className="flex flex-wrap items-center justify-between gap-4">
          <div>
            <h4 className="text-sm font-semibold text-rose-300">{t.dangerTitle}</h4>
            <p className="text-xs text-slate-400">{t.dangerDesc}</p>
          </div>
          {!confirmDelete && (
            <button
              type="button"
              onClick={() => setConfirmDelete(true)}
              className="flex items-center gap-1.5 rounded-xl border border-rose-500/40 bg-rose-500/20 px-4 py-2 text-xs font-semibold text-rose-200 hover:bg-rose-500/30"
            >
              <Trash2 className="h-3.5 w-3.5" />
              {t.deleteBtn}
            </button>
          )}
        </div>

        {confirmDelete && (
          <div className="mt-4 flex flex-wrap items-center justify-between gap-3 rounded-xl border border-rose-500/45 bg-rose-950/50 p-3.5">
            <p className="text-xs font-medium text-rose-200">
              {t.deleteConfirmPrefix}
              <strong>{server.name}</strong>
              {t.deleteConfirmSuffix}
            </p>
            <div className="flex flex-wrap items-center gap-2">
              <button
                type="button"
                disabled={deleting}
                onClick={() => setConfirmDelete(false)}
                className="rounded-xl border border-white/15 bg-white/5 px-3.5 py-2 text-xs font-semibold text-slate-200 hover:bg-white/10 disabled:opacity-50"
              >
                {tAll.actions.cancel}
              </button>
              <button
                type="button"
                disabled={deleting}
                onClick={executeDelete}
                className="flex items-center gap-1.5 rounded-xl bg-rose-500 px-4 py-2 text-xs font-bold text-white hover:bg-rose-400 disabled:opacity-50"
              >
                {deleting ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Trash2 className="h-3.5 w-3.5" />}
                {deleting ? t.deleteDeletingBtn : t.deleteConfirmBtn}
              </button>
            </div>
          </div>
        )}
      </div>
    </div>
  );
};
