import React, { useCallback, useEffect, useMemo, useRef, useState } from 'react';
import {
  Camera,
  Check,
  Clock,
  GitBranch,
  GripHorizontal,
  HardDrive,
  ImagePlus,
  LayoutGrid,
  Loader2,
  Maximize2,
  Plus,
  RefreshCw,
  RotateCcw,
  Save,
  Trash2,
  X,
  ZoomIn,
  ZoomOut,
} from 'lucide-react';
import { apiFetch, buildWsUrl, formatBytes, resolveApiMediaUrl } from '../lib/api';
import { registerBackHandler } from '../lib/backNav';
import { Lang, translations } from '../lib/i18n';
import { ServerInstance, WorldlineAccent, WorldlineGraph as WorldlineGraphModel, WorldlineNode } from '../types';

interface Props {
  server: ServerInstance;
  lang: Lang;
  onServerRefresh: () => void;
  refreshTrigger?: number;
}

type MeterPhase = 'idle' | 'shifting' | 'locking' | 'locked' | 'error';

const NODE_WIDTH = 248;
const PORT_OFFSET_Y = 98;
const CANVAS_HEIGHT = 520;
const DEFAULT_DIVERGENCE = '1.048596';

const ACCENT_STYLES: Record<
  string,
  {
    border: string;
    activeBorder: string;
    glow: string;
    pill: string;
    stroke: string;
    swatch: string;
    skyTop: string;
    skyBottom: string;
    hillFar: string;
    hillNear: string;
  }
> = {
  emerald: {
    border: 'border-emerald-500/40',
    activeBorder: 'border-emerald-400 ring-2 ring-emerald-400/35',
    glow: 'shadow-emerald-500/20',
    pill: 'bg-emerald-500/20 text-emerald-300 border-emerald-500/40',
    stroke: '#10b981',
    swatch: 'bg-emerald-500',
    skyTop: '#064e3b',
    skyBottom: '#0f172a',
    hillFar: '#065f46',
    hillNear: '#047857',
  },
  violet: {
    border: 'border-violet-500/40',
    activeBorder: 'border-violet-400 ring-2 ring-violet-400/35',
    glow: 'shadow-violet-500/20',
    pill: 'bg-violet-500/20 text-violet-300 border-violet-500/40',
    stroke: '#8b5cf6',
    swatch: 'bg-violet-500',
    skyTop: '#4c1d95',
    skyBottom: '#0f172a',
    hillFar: '#5b21b6',
    hillNear: '#6d28d9',
  },
  cyan: {
    border: 'border-cyan-500/40',
    activeBorder: 'border-cyan-400 ring-2 ring-cyan-400/35',
    glow: 'shadow-cyan-500/20',
    pill: 'bg-cyan-500/20 text-cyan-300 border-cyan-500/40',
    stroke: '#06b6d4',
    swatch: 'bg-cyan-500',
    skyTop: '#164e63',
    skyBottom: '#0f172a',
    hillFar: '#155e75',
    hillNear: '#0e7490',
  },
  amber: {
    border: 'border-amber-500/40',
    activeBorder: 'border-amber-400 ring-2 ring-amber-400/35',
    glow: 'shadow-amber-500/20',
    pill: 'bg-amber-500/20 text-amber-300 border-amber-500/40',
    stroke: '#f59e0b',
    swatch: 'bg-amber-500',
    skyTop: '#78350f',
    skyBottom: '#0f172a',
    hillFar: '#92400e',
    hillNear: '#b45309',
  },
  rose: {
    border: 'border-rose-500/40',
    activeBorder: 'border-rose-400 ring-2 ring-rose-400/35',
    glow: 'shadow-rose-500/20',
    pill: 'bg-rose-500/20 text-rose-300 border-rose-500/40',
    stroke: '#f43f5e',
    swatch: 'bg-rose-500',
    skyTop: '#881337',
    skyBottom: '#0f172a',
    hillFar: '#9f1239',
    hillNear: '#be123c',
  },
};

const ACCENT_KEYS: WorldlineAccent[] = ['emerald', 'violet', 'cyan', 'amber', 'rose'];

function getAccentStyle(accent?: string) {
  return ACCENT_STYLES[accent || 'emerald'] || ACCENT_STYLES.emerald;
}

function normalizeDivergence(raw?: string): string {
  const s = (raw || '').trim();
  return s || DEFAULT_DIVERGENCE;
}

function scrambleDivergence(target: string, lockedFromRight: number): string {
  const chars = target.split('');
  const splitAt = Math.max(0, chars.length - Math.max(0, lockedFromRight));
  return chars
    .map((ch, idx) => {
      if (idx >= splitAt) return ch;
      if (ch === '.') return '.';
      return String(Math.floor(Math.random() * 10));
    })
    .join('');
}

function formatDurationDelta(seconds: number, lang: Lang): string {
  const total = Math.max(0, Math.round(seconds));
  if (total <= 0) return '';
  const hours = Math.floor(total / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (lang === 'tr') {
    if (hours > 0 && mins > 0) return `+${hours} sa ${mins} dk`;
    if (hours > 0) return `+${hours} sa`;
    if (mins > 0) return `+${mins} dk`;
    return `+${secs} sn`;
  }
  if (hours > 0 && mins > 0) return `+${hours}h ${mins}m`;
  if (hours > 0) return `+${hours}h`;
  if (mins > 0) return `+${mins}m`;
  return `+${secs}s`;
}

function formatSignedBytes(delta: number): string {
  if (delta === 0) return '0 B';
  const sign = delta > 0 ? '+' : '-';
  return `${sign}${formatBytes(Math.abs(delta))}`;
}

interface WorldDiffSummary {
  timeLabel: string;
  sizeLabel: string;
  sizePositive: boolean | null;
  parentName?: string;
}

function computeNodeDiff(
  node: WorldlineNode,
  nodeMap: Map<string, WorldlineNode>,
  lang: Lang,
  diffPlayedSuffix: string,
  diffAfterParent: string,
): WorldDiffSummary | null {
  const parent = node.parentId ? nodeMap.get(node.parentId) : undefined;
  const playSec = node.playSeconds || 0;
  let timeLabel = '';

  if (playSec > 0) {
    const dur = formatDurationDelta(playSec, lang);
    if (dur) timeLabel = `${dur} ${diffPlayedSuffix}`;
  } else if (parent?.createdAt && node.createdAt) {
    const parentMs = Date.parse(parent.createdAt);
    const nodeMs = Date.parse(node.createdAt);
    if (Number.isFinite(parentMs) && Number.isFinite(nodeMs) && nodeMs - parentMs >= 60_000) {
      const dur = formatDurationDelta(Math.round((nodeMs - parentMs) / 1000), lang);
      if (dur) timeLabel = `${dur} ${diffAfterParent}`;
    }
  }

  let sizeLabel = '';
  let sizePositive: boolean | null = null;
  if (parent && node.sizeBytes > 0) {
    const delta = node.sizeBytes - (parent.sizeBytes || 0);
    if (delta !== 0) {
      sizeLabel = formatSignedBytes(delta);
      sizePositive = delta > 0;
    }
  }

  if (!timeLabel && !sizeLabel) return null;
  return {
    timeLabel,
    sizeLabel,
    sizePositive,
    parentName: parent?.name,
  };
}

function ProceduralNodeBackdrop({
  node,
  spawnBiome,
}: {
  node: WorldlineNode;
  spawnBiome?: string;
}) {
  const st = getAccentStyle(node.accentColor);
  const gradId = `wl-sky-${node.id.replace(/[^a-zA-Z0-9_-]/g, '')}`;
  const isCherry = Boolean(spawnBiome?.includes('cherry'));
  const skyTop = isCherry ? '#831843' : st.skyTop;
  const hillNear = isCherry ? '#9d174d' : st.hillNear;

  return (
    <svg viewBox="0 0 240 135" className="h-full w-full select-none" preserveAspectRatio="xMidYMid slice">
      <defs>
        <linearGradient id={gradId} x1="0" y1="0" x2="0" y2="1">
          <stop offset="0%" stopColor={skyTop} stopOpacity="0.95" />
          <stop offset="100%" stopColor={st.skyBottom} stopOpacity="1" />
        </linearGradient>
      </defs>
      <rect width="240" height="135" fill={`url(#${gradId})`} />
      {/* Square pixelated Minecraft-style moon/sun */}
      <rect x="184" y="16" width="22" height="22" rx="2" fill="#fef3c7" fillOpacity="0.88" />
      <circle cx="42" cy="24" r="1.4" fill="#e2e8f0" fillOpacity="0.65" />
      <circle cx="95" cy="18" r="1.1" fill="#e2e8f0" fillOpacity="0.55" />
      <circle cx="145" cy="34" r="1.3" fill="#e2e8f0" fillOpacity="0.7" />
      {/* Far blocky mountain ridge */}
      <path
        d="M0 95 L28 95 L28 78 L66 78 L66 88 L108 88 L108 66 L152 66 L152 84 L195 84 L195 72 L240 72 L240 135 L0 135 Z"
        fill={st.hillFar}
        fillOpacity="0.75"
      />
      {/* Near voxel terrain */}
      <path
        d="M0 108 L40 108 L40 96 L92 96 L92 104 L144 104 L144 92 L200 92 L200 102 L240 102 L240 135 L0 135 Z"
        fill={hillNear}
        fillOpacity="0.92"
      />
      {/* Grass/grid top highlight */}
      <rect x="0" y="106" width="240" height="2" fill="#ffffff" fillOpacity="0.08" />
      <text
        x="12"
        y="124"
        fill="#f8fafc"
        fillOpacity="0.32"
        fontSize="11"
        fontFamily="ui-monospace, SFMono-Regular, monospace"
        fontWeight="700"
      >
        {node.divergence}
      </text>
    </svg>
  );
}

function NixieDivergenceMeter({
  value,
  phase,
  lockedRightCount,
  tooltipText,
}: {
  value: string;
  phase: MeterPhase;
  lockedRightCount: number;
  tooltipText: string;
}) {
  const chars = (value || DEFAULT_DIVERGENCE).split('');
  const lockedFromIdx = phase === 'locking' ? Math.max(0, chars.length - lockedRightCount) : chars.length;

  const containerBorder =
    phase === 'error'
      ? 'border-rose-500/80 bg-rose-950/35 shadow-[0_0_22px_rgba(244,63,94,0.45)]'
      : phase === 'locked'
        ? 'border-amber-300 bg-amber-950/35 shadow-[0_0_26px_rgba(251,191,36,0.65)]'
        : phase === 'shifting' || phase === 'locking'
          ? 'border-amber-400/75 bg-slate-950/95 shadow-[0_0_18px_rgba(245,158,11,0.35)]'
          : 'border-amber-500/35 bg-slate-950/95 shadow-inner shadow-amber-500/10';

  return (
    <div className="group relative inline-flex flex-col">
      <div
        title={tooltipText}
        className={`inline-flex items-center gap-1 rounded-xl border px-2.5 py-1.5 transition-all duration-300 ${containerBorder}`}
      >
        {chars.map((ch, idx) => {
          const isJustLocked = phase === 'locking' && idx >= lockedFromIdx;
          const isDot = ch === '.';

          let tubeClass =
            'border-amber-500/30 bg-gradient-to-b from-amber-500/15 via-slate-950 to-orange-950/40 text-amber-300 shadow-[0_0_10px_rgba(245,158,11,0.28)]';
          if (phase === 'error') {
            tubeClass =
              'border-rose-500/55 bg-gradient-to-b from-rose-500/20 via-slate-950 to-rose-950/50 text-rose-300 shadow-[0_0_12px_rgba(244,63,94,0.5)]';
          } else if (phase === 'locked') {
            tubeClass =
              'border-amber-300/85 bg-gradient-to-b from-amber-400/30 via-amber-950/40 to-orange-950/50 text-amber-100 shadow-[0_0_16px_rgba(251,191,36,0.8)]';
          } else if (isJustLocked) {
            tubeClass =
              'border-amber-300/80 bg-gradient-to-b from-amber-400/25 via-slate-950 to-orange-950/45 text-amber-100 shadow-[0_0_14px_rgba(251,191,36,0.7)] scale-[1.03]';
          } else if (phase === 'shifting' || phase === 'locking') {
            tubeClass =
              'border-amber-500/45 bg-gradient-to-b from-amber-500/20 via-slate-950 to-orange-950/45 text-amber-200/90 shadow-[0_0_12px_rgba(245,158,11,0.38)]';
          }

          return (
            <span
              key={idx}
              className={`inline-flex h-8 items-center justify-center rounded-md border font-mono text-lg font-extrabold tracking-tight transition-all duration-150 ${
                isDot
                  ? `w-3 border-transparent bg-transparent ${phase === 'error' ? 'text-rose-400' : 'text-amber-400'}`
                  : `w-6 ${tubeClass}`
              }`}
            >
              {ch}
            </span>
          );
        })}
      </div>

      {/* Hover / Active Transition Status Pill */}
      {tooltipText && (
        <div
          className={`pointer-events-none absolute -top-8 left-0 z-30 whitespace-nowrap rounded-lg border px-2.5 py-1 text-[10px] font-semibold shadow-lg backdrop-blur-md transition-opacity duration-200 ${
            phase === 'error'
              ? 'border-rose-500/50 bg-rose-950/95 text-rose-200 opacity-100'
              : phase === 'shifting' || phase === 'locking'
                ? 'border-amber-400/50 bg-slate-950/95 text-amber-200 opacity-0 group-hover:opacity-100'
                : phase === 'locked'
                  ? 'border-emerald-400/50 bg-slate-950/95 text-emerald-200 opacity-100'
                  : 'border-white/15 bg-slate-950/95 text-slate-200 opacity-0 group-hover:opacity-100'
          }`}
        >
          {tooltipText}
        </div>
      )}
    </div>
  );
}

export const WorldlineGraph: React.FC<Props> = ({ server, lang, onServerRefresh, refreshTrigger }) => {
  const tw = translations[lang].worlds.worldline;
  const [graph, setGraph] = useState<WorldlineGraphModel | null>(null);
  const [loading, setLoading] = useState(true);
  const [selectedId, setSelectedId] = useState<string>('');
  const [pan, setPan] = useState<{ x: number; y: number }>({ x: 36, y: 28 });
  const [zoom, setZoom] = useState<number>(0.92);
  const [busyAction, setBusyAction] = useState(false);
  const [msg, setMsg] = useState<{ type: 'success' | 'error'; text: string } | null>(null);

  // Divergence meter animation state machine
  const [meterPhase, setMeterPhase] = useState<MeterPhase>('idle');
  const [displayDiv, setDisplayDiv] = useState<string>(DEFAULT_DIVERGENCE);
  const [lockedCharCount, setLockedCharCount] = useState<number>(DEFAULT_DIVERGENCE.length);

  // Inspector edit form state
  const [editName, setEditName] = useState('');
  const [editDiv, setEditDiv] = useState('');
  const [editNote, setEditNote] = useState('');
  const [editAccent, setEditAccent] = useState<WorldlineAccent>('emerald');
  const [autoSaveCurrent, setAutoSaveCurrent] = useState(true);
  const [autoStopRestart, setAutoStopRestart] = useState(true);
  const [confirmDeleteId, setConfirmDeleteId] = useState<string>('');

  // Create branch modal state
  const [createModalOpen, setCreateModalOpen] = useState(false);

  useEffect(() => {
    if (!createModalOpen) return;
    return registerBackHandler(() => {
      if (!busyAction) {
        setCreateModalOpen(false);
      }
      return true;
    });
  }, [createModalOpen, busyAction]);
  const [branchParentId, setBranchParentId] = useState('');
  const [branchName, setBranchName] = useState('');
  const [branchNote, setBranchNote] = useState('');
  const [branchAccent, setBranchAccent] = useState<WorldlineAccent>('violet');
  const [branchSwitchNow, setBranchSwitchNow] = useState(true);

  const canvasRef = useRef<HTMLDivElement | null>(null);
  const thumbInputRef = useRef<HTMLInputElement | null>(null);
  const uploadTargetNodeRef = useRef<string>('');

  const zoomRef = useRef(zoom);
  zoomRef.current = zoom;
  const panRef = useRef(pan);
  panRef.current = pan;

  const meterPhaseRef = useRef<MeterPhase>(meterPhase);
  meterPhaseRef.current = meterPhase;

  const previousDivRef = useRef<string>(DEFAULT_DIVERGENCE);
  const targetDivRef = useRef<string>(DEFAULT_DIVERGENCE);
  const lockedRightRef = useRef<number>(0);
  const awaitingServerReadyRef = useRef<boolean>(false);
  const sawRestartLifecycleRef = useRef<boolean>(false);
  const prevServerStatusRef = useRef<string>(server.status);

  const scrambleTimerRef = useRef<number | null>(null);
  const lockStepTimerRef = useRef<number | null>(null);
  const safetyTimeoutRef = useRef<number | null>(null);
  const flashResetTimerRef = useRef<number | null>(null);

  const dragRef = useRef<{
    kind: 'none' | 'pan' | 'node';
    nodeId?: string;
    startClientX: number;
    startClientY: number;
    startPanX: number;
    startPanY: number;
    startNodeX: number;
    startNodeY: number;
    moved: boolean;
  }>({
    kind: 'none',
    startClientX: 0,
    startClientY: 0,
    startPanX: 0,
    startPanY: 0,
    startNodeX: 0,
    startNodeY: 0,
    moved: false,
  });

  const graphRef = useRef<WorldlineGraphModel | null>(null);
  graphRef.current = graph;

  const clearMeterTimers = useCallback(() => {
    if (scrambleTimerRef.current !== null) {
      window.clearInterval(scrambleTimerRef.current);
      scrambleTimerRef.current = null;
    }
    if (lockStepTimerRef.current !== null) {
      window.clearInterval(lockStepTimerRef.current);
      lockStepTimerRef.current = null;
    }
    if (safetyTimeoutRef.current !== null) {
      window.clearTimeout(safetyTimeoutRef.current);
      safetyTimeoutRef.current = null;
    }
    if (flashResetTimerRef.current !== null) {
      window.clearTimeout(flashResetTimerRef.current);
      flashResetTimerRef.current = null;
    }
  }, []);

  useEffect(() => clearMeterTimers, [clearMeterTimers]);

  const triggerErrorRevert = useCallback(() => {
    clearMeterTimers();
    awaitingServerReadyRef.current = false;
    sawRestartLifecycleRef.current = false;
    lockedRightRef.current = 0;
    meterPhaseRef.current = 'error';
    setMeterPhase('error');
    setDisplayDiv(previousDivRef.current);
    flashResetTimerRef.current = window.setTimeout(() => {
      meterPhaseRef.current = 'idle';
      setMeterPhase('idle');
    }, 3500);
  }, [clearMeterTimers]);

  const beginGradualLock = useCallback(
    (overrideTargetDiv?: string) => {
      if (meterPhaseRef.current !== 'shifting') return;
      if (safetyTimeoutRef.current !== null) {
        window.clearTimeout(safetyTimeoutRef.current);
        safetyTimeoutRef.current = null;
      }
      if (lockStepTimerRef.current !== null) {
        window.clearInterval(lockStepTimerRef.current);
        lockStepTimerRef.current = null;
      }

      awaitingServerReadyRef.current = false;
      sawRestartLifecycleRef.current = false;

      const target = normalizeDivergence(overrideTargetDiv || targetDivRef.current);
      targetDivRef.current = target;
      lockedRightRef.current = 0;
      setLockedCharCount(0);
      meterPhaseRef.current = 'locking';
      setMeterPhase('locking');

      let locked = 0;
      lockStepTimerRef.current = window.setInterval(() => {
        locked += 1;
        lockedRightRef.current = locked;
        setLockedCharCount(locked);
        setDisplayDiv(scrambleDivergence(target, locked));

        if (locked >= target.length) {
          if (lockStepTimerRef.current !== null) {
            window.clearInterval(lockStepTimerRef.current);
            lockStepTimerRef.current = null;
          }
          if (scrambleTimerRef.current !== null) {
            window.clearInterval(scrambleTimerRef.current);
            scrambleTimerRef.current = null;
          }
          setDisplayDiv(target);
          meterPhaseRef.current = 'locked';
          setMeterPhase('locked');
          if (flashResetTimerRef.current !== null) {
            window.clearTimeout(flashResetTimerRef.current);
          }
          flashResetTimerRef.current = window.setTimeout(() => {
            meterPhaseRef.current = 'idle';
            setMeterPhase('idle');
          }, 1100);
        }
      }, 100);
    },
    [],
  );

  const startShiftAnimation = useCallback(
    (prevDiv: string, nextDiv: string, waitForRestart: boolean) => {
      clearMeterTimers();
      const prevNorm = normalizeDivergence(prevDiv);
      const nextNorm = normalizeDivergence(nextDiv);
      previousDivRef.current = prevNorm;
      targetDivRef.current = nextNorm;
      lockedRightRef.current = 0;
      awaitingServerReadyRef.current = waitForRestart;
      sawRestartLifecycleRef.current = false;

      setLockedCharCount(0);
      meterPhaseRef.current = 'shifting';
      setMeterPhase('shifting');
      setDisplayDiv(scrambleDivergence(nextNorm, 0));

      scrambleTimerRef.current = window.setInterval(() => {
        setDisplayDiv(scrambleDivergence(targetDivRef.current, lockedRightRef.current));
      }, 70);

      // Guardrail so the Nixie tubes never spin forever if a restart hangs
      safetyTimeoutRef.current = window.setTimeout(() => {
        if (meterPhaseRef.current === 'shifting') {
          triggerErrorRevert();
        }
      }, 90_000);
    },
    [clearMeterTimers, triggerErrorRevert],
  );

  const loadGraph = useCallback(async () => {
    setLoading(true);
    try {
      const g = await apiFetch<WorldlineGraphModel>(`/api/servers/${server.id}/worldlines`);
      setGraph(g);
      setSelectedId((prev) => {
        if (prev && g.nodes.some((n) => n.id === prev)) return prev;
        return g.activeNodeId || g.nodes[0]?.id || '';
      });
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : 'Worldline load error' });
    } finally {
      setLoading(false);
    }
  }, [server.id]);

  useEffect(() => {
    setMsg(null);
    setConfirmDeleteId('');
    clearMeterTimers();
    meterPhaseRef.current = 'idle';
    setMeterPhase('idle');
    awaitingServerReadyRef.current = false;
    void loadGraph();
  }, [loadGraph, clearMeterTimers]);

  useEffect(() => {
    if (refreshTrigger && refreshTrigger > 0) {
      void loadGraph();
    }
  }, [refreshTrigger, loadGraph]);

  const activeNode = useMemo(
    () => graph?.nodes.find((n) => n.id === graph.activeNodeId) || graph?.nodes[0] || null,
    [graph],
  );

  const selectedNode = useMemo(
    () => graph?.nodes.find((n) => n.id === selectedId) || activeNode,
    [graph, selectedId, activeNode],
  );

  // Keep idle meter synchronized with active node divergence
  useEffect(() => {
    if (meterPhase === 'idle' && activeNode) {
      const div = normalizeDivergence(activeNode.divergence);
      setDisplayDiv(div);
      setLockedCharCount(div.length);
    }
  }, [meterPhase, activeNode?.id, activeNode?.divergence]);

  // Monitor server.status transitions while awaiting restart lock
  useEffect(() => {
    const prev = prevServerStatusRef.current;
    prevServerStatusRef.current = server.status;

    if (meterPhase !== 'shifting' || !awaitingServerReadyRef.current) return;

    if (server.status === 'error') {
      triggerErrorRevert();
      return;
    }
    if (server.status === 'starting') {
      sawRestartLifecycleRef.current = true;
      return;
    }
    if (server.status === 'online' && (sawRestartLifecycleRef.current || prev === 'starting')) {
      beginGradualLock();
    } else if (server.status === 'offline' && prev === 'starting') {
      // Server returned to offline after attempting startup without becoming online
      triggerErrorRevert();
    }
  }, [server.status, meterPhase, beginGradualLock, triggerErrorRevert]);

  // Refresh server status periodically while waiting for a restart lock
  useEffect(() => {
    if (meterPhase !== 'shifting' || !awaitingServerReadyRef.current) return;
    const poll = window.setInterval(() => {
      onServerRefresh();
    }, 1500);
    return () => window.clearInterval(poll);
  }, [meterPhase, onServerRefresh]);

  // Subscribe to console WebSocket while waiting for Done (...s)! For help, type "help"
  useEffect(() => {
    if (meterPhase !== 'shifting' || !awaitingServerReadyRef.current) return;
    let cancelled = false;
    const ws = new WebSocket(buildWsUrl(`/api/ws/console/${server.id}`));

    ws.onmessage = (ev) => {
      if (cancelled || meterPhaseRef.current !== 'shifting' || !awaitingServerReadyRef.current) return;
      try {
        const packet = JSON.parse(ev.data);
        if (packet.type !== 'console') return;
        const text = typeof packet.data === 'string' ? packet.data : String(packet.data?.text || '');
        if (!text) return;

        if (/Done\s*\([^)]+\)!\s*For help,\s*type\s+"help"/i.test(text) || /Server started\./i.test(text)) {
          beginGradualLock();
          onServerRefresh();
          return;
        }
        if (/Failed to start the minecraft server/i.test(text) || /Encountered an unexpected exception/i.test(text)) {
          triggerErrorRevert();
          onServerRefresh();
        }
      } catch {
        // ignore malformed packets
      }
    };

    return () => {
      cancelled = true;
      if (ws.readyState === WebSocket.OPEN || ws.readyState === WebSocket.CONNECTING) {
        ws.close();
      }
    };
  }, [meterPhase, server.id, beginGradualLock, triggerErrorRevert, onServerRefresh]);

  // Sync inspector fields when selection changes
  useEffect(() => {
    if (!selectedNode) return;
    setEditName(selectedNode.name);
    setEditDiv(selectedNode.divergence);
    setEditNote(selectedNode.note || '');
    setEditAccent(selectedNode.accentColor || 'emerald');
    setConfirmDeleteId('');
  }, [selectedNode?.id, selectedNode?.updatedAt]);

  // Native non-passive wheel zoom over the dark Line-Graph canvas (prevents outer page scroll)
  useEffect(() => {
    const el = canvasRef.current;
    if (!el) return;

    const onWheel = (e: WheelEvent) => {
      e.preventDefault();
      e.stopPropagation();
      const rect = el.getBoundingClientRect();
      const cx = e.clientX - rect.left;
      const cy = e.clientY - rect.top;

      const prevZoom = zoomRef.current;
      const factor = e.deltaY < 0 ? 1.09 : 0.92;
      const nextZoom = Math.max(0.45, Math.min(1.6, Number((prevZoom * factor).toFixed(2))));
      if (nextZoom === prevZoom) return;

      const prevPan = panRef.current;
      const ratio = nextZoom / prevZoom;
      const nextPan = {
        x: Math.round(cx - (cx - prevPan.x) * ratio),
        y: Math.round(cy - (cy - prevPan.y) * ratio),
      };

      zoomRef.current = nextZoom;
      panRef.current = nextPan;
      setZoom(nextZoom);
      setPan(nextPan);
    };

    el.addEventListener('wheel', onWheel, { passive: false });
    return () => el.removeEventListener('wheel', onWheel);
  }, []);

  // Upload screenshot helper (used by file input + Ctrl+V clipboard paste)
  const uploadThumbnailFile = useCallback(
    async (nodeId: string, file: File | Blob) => {
      setBusyAction(true);
      setMsg(null);
      try {
        const fd = new FormData();
        fd.append('file', file, 'snapshot.png');
        const updated = await apiFetch<WorldlineGraphModel>(
          `/api/servers/${server.id}/worldlines/${encodeURIComponent(nodeId)}/thumbnail`,
          { method: 'POST', body: fd },
        );
        setGraph(updated);
        setMsg({ type: 'success', text: tw.thumbUpdatedMsg });
      } catch (e: unknown) {
        setMsg({ type: 'error', text: e instanceof Error ? e.message : 'Thumbnail upload failed' });
      } finally {
        setBusyAction(false);
      }
    },
    [server.id, tw.thumbUpdatedMsg],
  );

  // Ctrl+V clipboard screenshot paste onto selected Worldline node
  useEffect(() => {
    const onPaste = (ev: ClipboardEvent) => {
      if (!selectedNode) return;
      const items = ev.clipboardData?.items;
      if (!items) return;
      for (let i = 0; i < items.length; i++) {
        if (items[i].type.startsWith('image/')) {
          const blob = items[i].getAsFile();
          if (blob) {
            ev.preventDefault();
            void uploadThumbnailFile(selectedNode.id, blob);
          }
          break;
        }
      }
    };
    window.addEventListener('paste', onPaste);
    return () => window.removeEventListener('paste', onPaste);
  }, [selectedNode?.id, uploadThumbnailFile]);

  const activeLineageSet = useMemo(() => {
    const set = new Set<string>();
    if (!graph) return set;
    const byId = new Map(graph.nodes.map((n) => [n.id, n]));
    let cur = graph.activeNodeId;
    const guard = new Set<string>();
    while (cur && !guard.has(cur)) {
      guard.add(cur);
      set.add(cur);
      cur = byId.get(cur)?.parentId || '';
    }
    return set;
  }, [graph]);

  const nodeMap = useMemo(() => {
    const m = new Map<string, WorldlineNode>();
    if (graph) {
      for (const n of graph.nodes) m.set(n.id, n);
    }
    return m;
  }, [graph]);

  const selectedDiff = useMemo(
    () =>
      selectedNode
        ? computeNodeDiff(selectedNode, nodeMap, lang, tw.diffPlayedSuffix, tw.diffAfterParent)
        : null,
    [selectedNode, nodeMap, lang, tw.diffPlayedSuffix, tw.diffAfterParent],
  );

  const totalSnapshotBytes = useMemo(
    () => (graph?.nodes || []).reduce((acc, n) => acc + (n.sizeBytes || 0), 0),
    [graph],
  );

  const persistLayout = async (nodes: WorldlineNode[]) => {
    try {
      const points = nodes.map((n) => ({ id: n.id, x: Math.round(n.x), y: Math.round(n.y) }));
      await apiFetch<WorldlineGraphModel>(`/api/servers/${server.id}/worldlines/layout`, {
        method: 'PUT',
        body: JSON.stringify({ points }),
      });
    } catch {
      // ignore transient layout write error
    }
  };

  const fitView = useCallback((targetNodes?: WorldlineNode[]) => {
    const list = targetNodes || graphRef.current?.nodes || [];
    const el = canvasRef.current;
    if (!el || list.length === 0) return;
    const w = el.clientWidth || 720;
    const h = el.clientHeight || CANVAS_HEIGHT;
    const minX = Math.min(...list.map((n) => n.x));
    const maxX = Math.max(...list.map((n) => n.x + NODE_WIDTH));
    const minY = Math.min(...list.map((n) => n.y));
    const maxY = Math.max(...list.map((n) => n.y + 220));
    const spanX = Math.max(300, maxX - minX + 120);
    const spanY = Math.max(240, maxY - minY + 120);
    const nextZoom = Math.max(0.45, Math.min(1.15, Math.min(w / spanX, h / spanY)));
    setZoom(nextZoom);
    setPan({
      x: Math.round((w - (minX + maxX) * nextZoom) / 2),
      y: Math.round((h - (minY + maxY) * nextZoom) / 2),
    });
  }, []);

  const autoArrangeTree = async () => {
    if (!graph || graph.nodes.length === 0) return;
    const nodes = graph.nodes.map((n) => ({ ...n }));
    const childrenMap = new Map<string, WorldlineNode[]>();
    const roots: WorldlineNode[] = [];
    const idSet = new Set(nodes.map((n) => n.id));
    for (const n of nodes) {
      if (!n.parentId || !idSet.has(n.parentId)) {
        roots.push(n);
      } else {
        const list = childrenMap.get(n.parentId) || [];
        list.push(n);
        childrenMap.set(n.parentId, list);
      }
    }

    let nextLeafRow = 0;
    const depthWidth = 300;
    const rowHeight = 230;
    const visited = new Set<string>();

    const placeNode = (node: WorldlineNode, depth: number): number => {
      if (visited.has(node.id)) return node.y;
      visited.add(node.id);
      const kids = childrenMap.get(node.id) || [];
      node.x = 70 + depth * depthWidth;
      if (kids.length === 0) {
        node.y = 60 + nextLeafRow * rowHeight;
        nextLeafRow += 1;
      } else {
        const childYs = kids.map((c) => placeNode(c, depth + 1));
        node.y = Math.round((Math.min(...childYs) + Math.max(...childYs)) / 2);
      }
      return node.y;
    };

    for (const r of roots) placeNode(r, 0);
    for (const n of nodes) {
      if (!visited.has(n.id)) placeNode(n, 0);
    }

    setGraph({ ...graph, nodes });
    fitView(nodes);
    await persistLayout(nodes);
    setMsg({ type: 'success', text: tw.layoutSavedMsg });
  };

  // Pointer drag handlers for pan & node move
  const onCanvasPointerDown = (e: React.PointerEvent<HTMLDivElement>) => {
    if (e.button !== 0) return;
    e.currentTarget.setPointerCapture(e.pointerId);
    dragRef.current = {
      kind: 'pan',
      startClientX: e.clientX,
      startClientY: e.clientY,
      startPanX: pan.x,
      startPanY: pan.y,
      startNodeX: 0,
      startNodeY: 0,
      moved: false,
    };
  };

  const onNodePointerDown = (e: React.PointerEvent<HTMLDivElement>, node: WorldlineNode) => {
    if (e.button !== 0) return;
    e.stopPropagation();
    e.currentTarget.setPointerCapture(e.pointerId);
    dragRef.current = {
      kind: 'node',
      nodeId: node.id,
      startClientX: e.clientX,
      startClientY: e.clientY,
      startPanX: pan.x,
      startPanY: pan.y,
      startNodeX: node.x,
      startNodeY: node.y,
      moved: false,
    };
  };

  const onPointerMove = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (d.kind === 'none') return;
    const dx = e.clientX - d.startClientX;
    const dy = e.clientY - d.startClientY;
    if (!d.moved && Math.hypot(dx, dy) >= 5) {
      d.moved = true;
    }
    if (!d.moved) return;

    if (d.kind === 'pan') {
      setPan({ x: d.startPanX + dx, y: d.startPanY + dy });
    } else if (d.kind === 'node' && d.nodeId) {
      const nextX = d.startNodeX + dx / zoom;
      const nextY = d.startNodeY + dy / zoom;
      setGraph((prev) =>
        prev
          ? {
              ...prev,
              nodes: prev.nodes.map((n) => (n.id === d.nodeId ? { ...n, x: nextX, y: nextY } : n)),
            }
          : prev,
      );
    }
  };

  const onPointerUp = (e: React.PointerEvent<HTMLDivElement>) => {
    const d = dragRef.current;
    if (d.kind === 'none') return;
    if (e.currentTarget.hasPointerCapture(e.pointerId)) {
      e.currentTarget.releasePointerCapture(e.pointerId);
    }
    dragRef.current.kind = 'none';

    if (d.kind === 'node' && d.nodeId) {
      setSelectedId(d.nodeId);
      if (d.moved && graphRef.current) {
        void persistLayout(graphRef.current.nodes);
      }
    }
  };

  const openCreateModal = (parentNodeId?: string) => {
    const pId = parentNodeId || graph?.activeNodeId || 'wl-root';
    setBranchParentId(pId);
    setBranchName('');
    setBranchNote('');
    const idx = (graph?.nodes.length || 0) % ACCENT_KEYS.length;
    setBranchAccent(ACCENT_KEYS[idx]);
    setBranchSwitchNow(pId === graph?.activeNodeId);
    setCreateModalOpen(true);
  };

  const submitCreateBranch = async (e: React.FormEvent) => {
    e.preventDefault();
    setBusyAction(true);
    setMsg(null);
    const prevDiv = activeNode?.divergence || DEFAULT_DIVERGENCE;
    const shouldAnimateSwitch = branchSwitchNow && branchParentId === graph?.activeNodeId;
    try {
      const res = await apiFetch<{ graph: WorldlineGraphModel; node: WorldlineNode }>(
        `/api/servers/${server.id}/worldlines`,
        {
          method: 'POST',
          body: JSON.stringify({
            parentId: branchParentId,
            name: branchName.trim(),
            note: branchNote.trim(),
            accentColor: branchAccent,
            switchToNew: branchSwitchNow,
          }),
        },
      );
      setGraph(res.graph);
      setSelectedId(res.node.id);
      setCreateModalOpen(false);
      setMsg({ type: 'success', text: `${tw.createdMsg} ${res.node.name} (${res.node.divergence})` });
      if (shouldAnimateSwitch) {
        startShiftAnimation(prevDiv, res.node.divergence, false);
        window.setTimeout(() => beginGradualLock(res.node.divergence), 280);
      }
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : 'Create branch failed' });
    } finally {
      setBusyAction(false);
    }
  };

  const saveNodeMetadata = async () => {
    if (!selectedNode) return;
    setBusyAction(true);
    setMsg(null);
    try {
      const updated = await apiFetch<WorldlineGraphModel>(
        `/api/servers/${server.id}/worldlines/${encodeURIComponent(selectedNode.id)}`,
        {
          method: 'PUT',
          body: JSON.stringify({
            name: editName.trim(),
            divergence: editDiv.trim(),
            note: editNote.trim(),
            accentColor: editAccent,
          }),
        },
      );
      setGraph(updated);
      setMsg({ type: 'success', text: tw.savedMsg });
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : 'Save failed' });
    } finally {
      setBusyAction(false);
    }
  };

  const captureFromWorldIcon = async (nodeId: string) => {
    setBusyAction(true);
    setMsg(null);
    try {
      const updated = await apiFetch<WorldlineGraphModel>(
        `/api/servers/${server.id}/worldlines/${encodeURIComponent(nodeId)}/thumbnail`,
        {
          method: 'POST',
          body: JSON.stringify({ refreshFromWorld: true }),
        },
      );
      setGraph(updated);
      setMsg({ type: 'success', text: tw.thumbUpdatedMsg });
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : 'Capture failed' });
    } finally {
      setBusyAction(false);
    }
  };

  const switchToNode = async (target: WorldlineNode) => {
    if (!graph || target.id === graph.activeNodeId) return;
    const isRunningNow = server.status === 'online' || server.status === 'starting';
    if (isRunningNow && !autoStopRestart) {
      setMsg({ type: 'error', text: tw.switchRunningWarn });
      return;
    }

    const prevDiv = activeNode?.divergence || DEFAULT_DIVERGENCE;
    const willRestart = isRunningNow && autoStopRestart;

    setBusyAction(true);
    setMsg(null);
    startShiftAnimation(prevDiv, target.divergence, willRestart);

    try {
      const res = await apiFetch<{ graph: WorldlineGraphModel; server: ServerInstance }>(
        `/api/servers/${server.id}/worldlines/${encodeURIComponent(target.id)}/switch`,
        {
          method: 'POST',
          body: JSON.stringify({
            autoSaveCurrent,
            autoStop: willRestart,
            autoRestart: willRestart,
          }),
        },
      );
      setGraph(res.graph);
      setSelectedId(target.id);
      setMsg({ type: 'success', text: `${tw.switchedMsg} ${target.name} (${target.divergence})` });
      onServerRefresh();

      if (!willRestart) {
        // Server was offline: show brief Nixie scramble then lock right-to-left
        window.setTimeout(() => beginGradualLock(target.divergence), 280);
      }
    } catch (e: unknown) {
      triggerErrorRevert();
      setMsg({ type: 'error', text: e instanceof Error ? e.message : 'Switch failed' });
    } finally {
      setBusyAction(false);
    }
  };

  const deleteNode = async (nodeId: string) => {
    setBusyAction(true);
    setMsg(null);
    try {
      const updated = await apiFetch<WorldlineGraphModel>(
        `/api/servers/${server.id}/worldlines/${encodeURIComponent(nodeId)}`,
        { method: 'DELETE' },
      );
      setGraph(updated);
      setSelectedId(updated.activeNodeId || updated.nodes[0]?.id || '');
      setConfirmDeleteId('');
      setMsg({ type: 'success', text: tw.deletedMsg });
    } catch (e: unknown) {
      setMsg({ type: 'error', text: e instanceof Error ? e.message : 'Delete failed' });
    } finally {
      setBusyAction(false);
    }
  };

  const isRunning = server.status === 'online' || server.status === 'starting';

  const meterTooltip =
    meterPhase === 'shifting'
      ? tw.meterShiftingTip
      : meterPhase === 'locking'
        ? tw.meterLockingTip
        : meterPhase === 'locked'
          ? tw.meterLockedTip
          : meterPhase === 'error'
            ? tw.meterErrorTip
            : `${activeNode?.name || ''} • ${tw.divergenceLabel}`;

  return (
    <div className="glass-panel rounded-3xl border border-amber-500/20 p-5 space-y-4">
      {/* Header + Nixie Divergence Meter */}
      <div className="flex flex-wrap items-center justify-between gap-4">
        <div className="flex flex-wrap items-center gap-4">
          <NixieDivergenceMeter
            value={displayDiv}
            phase={meterPhase}
            lockedRightCount={lockedCharCount}
            tooltipText={meterTooltip}
          />
          <div>
            <div className="flex flex-wrap items-center gap-2">
              <span className="text-[10px] font-bold uppercase tracking-widest text-amber-400/90">
                {tw.divergenceLabel}
              </span>
              {activeNode && (
                <span
                  className={`rounded-full border px-2 py-0.5 text-[10px] font-bold transition-all duration-300 ${
                    meterPhase === 'error'
                      ? 'border-rose-500/45 bg-rose-500/15 text-rose-300'
                      : meterPhase === 'shifting' || meterPhase === 'locking'
                        ? 'border-amber-500/45 bg-amber-500/15 text-amber-200 animate-pulse'
                        : meterPhase === 'locked'
                          ? 'border-emerald-400 bg-emerald-500/30 text-emerald-100 ring-2 ring-emerald-400/50'
                          : 'border-emerald-500/35 bg-emerald-500/15 text-emerald-300'
                  }`}
                >
                  {activeNode.name}
                </span>
              )}
            </div>
            <h3 className="mt-0.5 text-base font-bold text-white">{tw.meterTitle}</h3>
            <p className="text-xs text-slate-400">
              {graph?.nodes.length || 1} {tw.branchesUnit} • {formatBytes(totalSnapshotBytes)}
            </p>
          </div>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <button
            type="button"
            disabled={busyAction}
            onClick={() => openCreateModal()}
            className="flex items-center gap-2 rounded-xl bg-gradient-to-r from-amber-400 via-orange-400 to-emerald-400 px-4 py-2 text-xs font-bold text-slate-950 shadow-lg shadow-amber-500/20 hover:brightness-110 disabled:opacity-50"
          >
            <Plus className="h-4 w-4" />
            {tw.newBranchBtn}
          </button>
        </div>
      </div>

      {msg && (
        <div
          className={`rounded-2xl border px-4 py-2.5 text-xs ${
            msg.type === 'error'
              ? 'border-rose-500/30 bg-rose-500/10 text-rose-200'
              : 'border-emerald-500/30 bg-emerald-500/10 text-emerald-200'
          }`}
        >
          {msg.text}
        </div>
      )}

      {/* Main Line-Graph Canvas + Selected Node Inspector */}
      <div className="grid gap-4 xl:grid-cols-[1fr_320px]">
        {/* Interactive Line-Graph Canvas */}
        <div
          ref={canvasRef}
          onPointerDown={onCanvasPointerDown}
          onPointerMove={onPointerMove}
          onPointerUp={onPointerUp}
          style={{
            height: CANVAS_HEIGHT,
            touchAction: 'none',
            backgroundColor: '#050811',
            backgroundImage: 'radial-gradient(rgba(148, 163, 184, 0.22) 1px, transparent 1px)',
            backgroundSize: `${24 * zoom}px ${24 * zoom}px`,
            backgroundPosition: `${pan.x}px ${pan.y}px`,
          }}
          className="relative w-full cursor-grab overflow-hidden overscroll-contain rounded-2xl border border-white/15 active:cursor-grabbing select-none"
        >
          {/* Floating Graph Controls Toolbar */}
          <div
            onPointerDown={(e) => e.stopPropagation()}
            className="absolute left-3 top-3 z-20 flex flex-wrap items-center gap-1.5 rounded-xl border border-white/15 bg-slate-950/90 px-2 py-1.5 backdrop-blur-md"
          >
            <button
              type="button"
              onClick={() => setZoom((z) => Math.min(1.6, Number((z + 0.12).toFixed(2))))}
              className="rounded-lg p-1.5 text-slate-300 hover:bg-white/10 hover:text-white"
              title={tw.zoomInTitle}
            >
              <ZoomIn className="h-3.5 w-3.5" />
            </button>
            <span className="min-w-[40px] text-center font-mono text-[11px] font-bold text-cyan-300">
              {Math.round(zoom * 100)}%
            </span>
            <button
              type="button"
              onClick={() => setZoom((z) => Math.max(0.45, Number((z - 0.12).toFixed(2))))}
              className="rounded-lg p-1.5 text-slate-300 hover:bg-white/10 hover:text-white"
              title={tw.zoomOutTitle}
            >
              <ZoomOut className="h-3.5 w-3.5" />
            </button>
            <div className="mx-0.5 h-4 w-px bg-white/15" />
            <button
              type="button"
              onClick={() => fitView()}
              className="flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] font-semibold text-slate-200 hover:bg-white/10"
            >
              <Maximize2 className="h-3 w-3 text-cyan-400" />
              {tw.fitViewBtn}
            </button>
            <button
              type="button"
              onClick={() => void autoArrangeTree()}
              className="flex items-center gap-1 rounded-lg px-2 py-1 text-[11px] font-semibold text-slate-200 hover:bg-white/10"
            >
              <LayoutGrid className="h-3 w-3 text-emerald-400" />
              {tw.autoArrangeBtn}
            </button>
          </div>

          <div className="pointer-events-none absolute bottom-2.5 left-3 z-20 rounded-lg border border-white/10 bg-slate-950/80 px-2.5 py-1 text-[10px] text-slate-400 backdrop-blur-sm">
            {tw.dragHint}
          </div>

          {loading ? (
            <div className="flex h-full items-center justify-center text-xs text-slate-400">
              <Loader2 className="mr-2 h-4 w-4 animate-spin text-amber-400" />
              {translations[lang].common.loadingPage}
            </div>
          ) : (
            <div
              style={{
                transform: `translate(${pan.x}px, ${pan.y}px) scale(${zoom})`,
                transformOrigin: '0 0',
              }}
              className="absolute left-0 top-0"
            >
              {/* Bezier Edge SVG Layer */}
              <svg
                width="4000"
                height="4000"
                className="pointer-events-none absolute -left-[1000px] -top-[1000px] overflow-visible"
                viewBox="-1000 -1000 4000 4000"
              >
                <defs>
                  <marker id="wl-arrow" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="6" markerHeight="6" orient="auto-start-reverse">
                    <path d="M 0 1 L 10 5 L 0 9 z" fill="#64748b" />
                  </marker>
                  <marker id="wl-arrow-active" viewBox="0 0 10 10" refX="8" refY="5" markerWidth="7" markerHeight="7" orient="auto-start-reverse">
                    <path d="M 0 1 L 10 5 L 0 9 z" fill="#34d399" />
                  </marker>
                </defs>
                {(graph?.nodes || []).map((child) => {
                  if (!child.parentId) return null;
                  const parent = nodeMap.get(child.parentId);
                  if (!parent) return null;
                  const x1 = parent.x + NODE_WIDTH;
                  const y1 = parent.y + PORT_OFFSET_Y;
                  const x2 = child.x;
                  const y2 = child.y + PORT_OFFSET_Y;
                  const dx = Math.max(60, Math.abs(x2 - x1) * 0.48);
                  const pathD = `M ${x1} ${y1} C ${x1 + dx} ${y1}, ${x2 - dx} ${y2}, ${x2} ${y2}`;
                  const onActivePath = activeLineageSet.has(child.id) && activeLineageSet.has(parent.id);
                  const st = getAccentStyle(child.accentColor);
                  return (
                    <g key={`${parent.id}->${child.id}`}>
                      <path
                        d={pathD}
                        fill="none"
                        stroke={onActivePath ? '#34d399' : st.stroke}
                        strokeOpacity={onActivePath ? 0.9 : 0.42}
                        strokeWidth={onActivePath ? 3 : 2}
                        strokeDasharray={onActivePath ? '8 5' : undefined}
                        markerEnd={onActivePath ? 'url(#wl-arrow-active)' : 'url(#wl-arrow)'}
                      />
                    </g>
                  );
                })}
              </svg>

              {/* Draggable Worldline Node Cards */}
              {(graph?.nodes || []).map((node) => {
                const isActive = node.id === graph?.activeNodeId;
                const isSelected = node.id === selectedNode?.id;
                const st = getAccentStyle(node.accentColor);
                const thumbUrl = node.hasThumbnail
                  ? resolveApiMediaUrl(
                      `/api/servers/${server.id}/worldlines/${encodeURIComponent(node.id)}/thumbnail?v=${encodeURIComponent(node.updatedAt)}`,
                    )
                  : '';
                const diff = computeNodeDiff(node, nodeMap, lang, tw.diffPlayedSuffix, tw.diffAfterParent);
                const diffTooltip = diff
                  ? [diff.timeLabel, diff.sizeLabel].filter(Boolean).join(' • ')
                  : undefined;

                return (
                  <div
                    key={node.id}
                    title={diffTooltip}
                    onPointerDown={(e) => onNodePointerDown(e, node)}
                    style={{
                      width: NODE_WIDTH,
                      transform: `translate(${node.x}px, ${node.y}px)`,
                    }}
                    className={`absolute left-0 top-0 cursor-move rounded-2xl border bg-[#0c1324]/95 shadow-2xl backdrop-blur-md transition-shadow ${
                      isActive
                        ? st.activeBorder
                        : isSelected
                          ? 'border-cyan-400/80 ring-2 ring-cyan-400/25'
                          : st.border
                    } ${st.glow}`}
                  >
                    {/* Input/Output Line-Graph Ports */}
                    {node.parentId && (
                      <span className="pointer-events-none absolute -left-2 top-[92px] h-3.5 w-3.5 rounded-full border-2 border-slate-900 bg-cyan-400 shadow" />
                    )}
                    <span className="pointer-events-none absolute -right-2 top-[92px] h-3.5 w-3.5 rounded-full border-2 border-slate-900 bg-emerald-400 shadow" />

                    {/* Node Drag Header */}
                    <div className="flex items-center justify-between gap-1.5 border-b border-white/10 px-3 py-2">
                      <div className="flex min-w-0 items-center gap-1.5">
                        <GripHorizontal className="h-3.5 w-3.5 shrink-0 text-slate-500" />
                        <span className="truncate text-xs font-bold text-white">{node.name}</span>
                      </div>
                      <span className="shrink-0 rounded-md border border-amber-500/35 bg-amber-500/15 px-1.5 py-0.5 font-mono text-[10px] font-bold text-amber-300">
                        {node.divergence}
                      </span>
                    </div>

                    {/* 16:9 Snapshot Preview */}
                    <div className="group relative h-[112px] w-full overflow-hidden bg-slate-950">
                      {thumbUrl ? (
                        <img src={thumbUrl} alt={node.name} className="h-full w-full object-cover" draggable={false} />
                      ) : (
                        <ProceduralNodeBackdrop node={node} spawnBiome={server.spawnBiome} />
                      )}

                      {isActive && (
                        <span className="absolute left-2 top-2 inline-flex items-center gap-1 rounded-full bg-emerald-500/90 px-2 py-0.5 text-[9px] font-extrabold tracking-wide text-slate-950 shadow">
                          <span className="h-1.5 w-1.5 animate-ping rounded-full bg-slate-950" />
                          {tw.activeBadge}
                        </span>
                      )}

                      <button
                        type="button"
                        onPointerDown={(e) => e.stopPropagation()}
                        onClick={(e) => {
                          e.stopPropagation();
                          uploadTargetNodeRef.current = node.id;
                          setSelectedId(node.id);
                          thumbInputRef.current?.click();
                        }}
                        className="absolute bottom-2 right-2 flex items-center gap-1 rounded-lg border border-white/20 bg-slate-950/80 px-2 py-1 text-[10px] font-semibold text-slate-100 opacity-0 transition group-hover:opacity-100 hover:bg-slate-900"
                      >
                        <Camera className="h-3 w-3 text-cyan-300" />
                        {tw.addThumbOverlay}
                      </button>
                    </div>

                    {/* Footer Metadata + World Diff + Quick Node Actions */}
                    <div className="space-y-1.5 px-3 py-2">
                      <div className="flex items-center justify-between gap-2">
                        <div className="min-w-0">
                          <div className="truncate text-[10px] text-slate-400">
                            {node.snapshotFile ? formatBytes(node.sizeBytes) : tw.noSnapshotYet}
                          </div>
                          {node.note && <div className="truncate text-[10px] text-slate-300">{node.note}</div>}
                        </div>

                        <div className="flex shrink-0 items-center gap-1" onPointerDown={(e) => e.stopPropagation()}>
                          <button
                            type="button"
                            onClick={(e) => {
                              e.stopPropagation();
                              openCreateModal(node.id);
                            }}
                            title={tw.quickBranchTitle}
                            className="rounded-lg border border-white/10 bg-white/5 p-1.5 text-violet-300 hover:bg-violet-500/20"
                          >
                            <GitBranch className="h-3 w-3" />
                          </button>
                          {!isActive && (
                            <button
                              type="button"
                              disabled={busyAction}
                              onClick={(e) => {
                                e.stopPropagation();
                                void switchToNode(node);
                              }}
                              title={tw.quickSwitchTitle}
                              className="rounded-lg border border-emerald-500/30 bg-emerald-500/15 p-1.5 text-emerald-300 hover:bg-emerald-500/30 disabled:opacity-40"
                            >
                              <RotateCcw className="h-3 w-3" />
                            </button>
                          )}
                        </div>
                      </div>

                      {diff && (
                        <div className="flex flex-wrap items-center gap-1">
                          {diff.timeLabel && (
                            <span className="inline-flex items-center gap-1 rounded-md border border-cyan-500/25 bg-cyan-500/10 px-1.5 py-0.5 text-[9px] font-medium text-cyan-300">
                              <Clock className="h-2.5 w-2.5" />
                              {diff.timeLabel}
                            </span>
                          )}
                          {diff.sizeLabel && (
                            <span
                              className={`inline-flex items-center gap-1 rounded-md border px-1.5 py-0.5 font-mono text-[9px] font-semibold ${
                                diff.sizePositive === false
                                  ? 'border-amber-500/25 bg-amber-500/10 text-amber-300'
                                  : 'border-emerald-500/25 bg-emerald-500/10 text-emerald-300'
                              }`}
                            >
                              <HardDrive className="h-2.5 w-2.5" />
                              {diff.sizeLabel}
                            </span>
                          )}
                        </div>
                      )}
                    </div>
                  </div>
                );
              })}
            </div>
          )}
        </div>

        {/* Selected Node Inspector Drawer */}
        <div className="glass-card flex flex-col justify-between rounded-2xl border border-white/10 p-4 space-y-4">
          {selectedNode ? (
            <>
              <div className="space-y-3">
                <div>
                  <h4 className="text-sm font-bold text-white">{tw.inspectorTitle}</h4>
                  <p className="text-[11px] text-slate-400">{tw.inspectorSub}</p>
                </div>

                {/* World Diff Summary Card */}
                {selectedDiff && (
                  <div className="rounded-xl border border-cyan-500/25 bg-cyan-950/20 p-2.5 space-y-1.5">
                    <div className="flex items-center justify-between gap-2 text-[10px] font-bold uppercase tracking-wider text-cyan-300">
                      <span>{tw.diffTitle}</span>
                      {selectedDiff.parentName && (
                        <span className="truncate font-normal normal-case text-slate-400">
                          ← {selectedDiff.parentName}
                        </span>
                      )}
                    </div>
                    <div className="flex flex-wrap gap-1.5">
                      {selectedDiff.timeLabel && (
                        <span className="inline-flex items-center gap-1 rounded-lg border border-cyan-500/30 bg-cyan-500/15 px-2 py-0.5 text-[11px] font-semibold text-cyan-200">
                          <Clock className="h-3 w-3" />
                          {selectedDiff.timeLabel}
                        </span>
                      )}
                      {selectedDiff.sizeLabel && (
                        <span
                          className={`inline-flex items-center gap-1 rounded-lg border px-2 py-0.5 font-mono text-[11px] font-semibold ${
                            selectedDiff.sizePositive === false
                              ? 'border-amber-500/30 bg-amber-500/15 text-amber-200'
                              : 'border-emerald-500/30 bg-emerald-500/15 text-emerald-200'
                          }`}
                        >
                          <HardDrive className="h-3 w-3" />
                          {selectedDiff.sizeLabel}
                        </span>
                      )}
                    </div>
                  </div>
                )}

                <div className="space-y-2.5">
                  <div>
                    <label className="mb-1 block text-[11px] font-medium text-slate-400">{tw.fieldName}</label>
                    <input
                      value={editName}
                      onChange={(e) => setEditName(e.target.value)}
                      className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-1.5 text-xs text-white outline-none focus:border-cyan-400"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-[11px] font-medium text-slate-400">{tw.fieldDivergence}</label>
                    <input
                      value={editDiv}
                      onChange={(e) => setEditDiv(e.target.value)}
                      className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-1.5 font-mono text-xs text-amber-300 outline-none focus:border-amber-400"
                    />
                  </div>
                  <div>
                    <label className="mb-1 block text-[11px] font-medium text-slate-400">{tw.fieldNote}</label>
                    <textarea
                      rows={2}
                      value={editNote}
                      onChange={(e) => setEditNote(e.target.value)}
                      placeholder={tw.fieldNotePlaceholder}
                      className="w-full resize-none rounded-xl border border-white/10 bg-slate-950/80 px-3 py-1.5 text-xs text-white outline-none focus:border-cyan-400"
                    />
                  </div>

                  <div className="flex items-center justify-between">
                    <span className="text-[11px] text-slate-400">{tw.fieldColor}</span>
                    <div className="flex items-center gap-1.5">
                      {ACCENT_KEYS.map((ak) => {
                        const st = getAccentStyle(ak);
                        return (
                          <button
                            key={ak}
                            type="button"
                            onClick={() => setEditAccent(ak)}
                            className={`h-5 w-5 rounded-full ${st.swatch} ${
                              editAccent === ak ? 'ring-2 ring-white ring-offset-2 ring-offset-slate-950' : 'opacity-65 hover:opacity-100'
                            }`}
                          />
                        );
                      })}
                    </div>
                  </div>

                  <button
                    type="button"
                    disabled={busyAction}
                    onClick={saveNodeMetadata}
                    className="flex w-full items-center justify-center gap-1.5 rounded-xl border border-cyan-500/35 bg-cyan-500/15 px-3 py-2 text-xs font-semibold text-cyan-200 hover:bg-cyan-500/25 disabled:opacity-50"
                  >
                    <Save className="h-3.5 w-3.5" />
                    {tw.saveMetaBtn}
                  </button>
                </div>

                {/* Screenshot / Last-look Controls */}
                <div className="rounded-xl border border-white/10 bg-slate-950/50 p-3 space-y-2">
                  <div className="text-xs font-semibold text-white">{tw.thumbTitle}</div>
                  {selectedNode.thumbnailSource && (
                    <div className="text-[10px] text-emerald-300">
                      {selectedNode.thumbnailSource === 'custom'
                        ? tw.thumbSourceCustom
                        : selectedNode.thumbnailSource === 'server_icon'
                          ? tw.thumbSourceServer
                          : selectedNode.thumbnailSource === 'world_map'
                            ? tw.thumbSourceMap
                            : tw.thumbSourceWorld}
                    </div>
                  )}
                  <div className="grid grid-cols-2 gap-1.5">
                    <button
                      type="button"
                      disabled={busyAction}
                      onClick={() => {
                        uploadTargetNodeRef.current = selectedNode.id;
                        thumbInputRef.current?.click();
                      }}
                      className="flex items-center justify-center gap-1 rounded-lg border border-white/15 bg-white/5 px-2 py-1.5 text-[11px] font-medium text-slate-200 hover:bg-white/10"
                    >
                      <ImagePlus className="h-3.5 w-3.5 text-cyan-300" />
                      {tw.thumbUploadBtn}
                    </button>
                    <button
                      type="button"
                      disabled={busyAction}
                      onClick={() => void captureFromWorldIcon(selectedNode.id)}
                      className="flex items-center justify-center gap-1 rounded-lg border border-white/15 bg-white/5 px-2 py-1.5 text-[11px] font-medium text-slate-200 hover:bg-white/10"
                    >
                      <RefreshCw className="h-3.5 w-3.5 text-emerald-300" />
                      {tw.thumbCaptureBtn}
                    </button>
                  </div>
                  <p className="text-[10px] text-slate-400">{tw.thumbPasteHint}</p>
                </div>
              </div>

              {/* Switch / Rewind & Delete Controls */}
              <div className="space-y-2.5 border-t border-white/10 pt-3">
                {selectedNode.id !== graph?.activeNodeId && (
                  <div className="space-y-1.5">
                    <label className="flex items-center gap-2 text-[11px] text-slate-300">
                      <input
                        type="checkbox"
                        checked={autoSaveCurrent}
                        onChange={(e) => setAutoSaveCurrent(e.target.checked)}
                        className="h-3.5 w-3.5 accent-emerald-500"
                      />
                      <span>{tw.switchAutoSaveLabel}</span>
                    </label>
                    {isRunning && (
                      <label className="flex items-center gap-2 text-[11px] text-amber-200">
                        <input
                          type="checkbox"
                          checked={autoStopRestart}
                          onChange={(e) => setAutoStopRestart(e.target.checked)}
                          className="h-3.5 w-3.5 accent-amber-400"
                        />
                        <span>{tw.switchAutoStopLabel}</span>
                      </label>
                    )}
                  </div>
                )}

                {selectedNode.id === graph?.activeNodeId ? (
                  <div className="flex items-center justify-center gap-1.5 rounded-xl border border-emerald-500/35 bg-emerald-500/15 px-3 py-2 text-xs font-bold text-emerald-300">
                    <Check className="h-4 w-4" />
                    {tw.alreadyActiveBtn}
                  </div>
                ) : (
                  <button
                    type="button"
                    disabled={busyAction}
                    onClick={() => void switchToNode(selectedNode)}
                    className="flex w-full items-center justify-center gap-1.5 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-3 py-2.5 text-xs font-bold text-slate-950 hover:brightness-110 disabled:opacity-50"
                  >
                    {busyAction ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <RotateCcw className="h-3.5 w-3.5" />}
                    {busyAction ? tw.switchingBtn : tw.switchBtn}
                  </button>
                )}

                <div className="flex gap-2">
                  <button
                    type="button"
                    disabled={busyAction}
                    onClick={() => openCreateModal(selectedNode.id)}
                    className="flex flex-1 items-center justify-center gap-1.5 rounded-xl border border-violet-500/35 bg-violet-500/15 px-3 py-2 text-xs font-semibold text-violet-200 hover:bg-violet-500/25"
                  >
                    <GitBranch className="h-3.5 w-3.5" />
                    {tw.branchFromSelectedBtn}
                  </button>

                  {selectedNode.id !== graph?.activeNodeId && (graph?.nodes.length || 0) > 1 && (
                    <button
                      type="button"
                      disabled={busyAction}
                      onClick={() => {
                        if (confirmDeleteId === selectedNode.id) {
                          void deleteNode(selectedNode.id);
                        } else {
                          setConfirmDeleteId(selectedNode.id);
                        }
                      }}
                      className={`flex items-center gap-1 rounded-xl border px-3 py-2 text-xs font-semibold ${
                        confirmDeleteId === selectedNode.id
                          ? 'border-rose-400 bg-rose-500 text-white'
                          : 'border-rose-500/30 bg-rose-500/15 text-rose-300 hover:bg-rose-500/25'
                      }`}
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                      {confirmDeleteId === selectedNode.id ? tw.deleteConfirmBtn : tw.deleteBtn}
                    </button>
                  )}
                </div>
              </div>
            </>
          ) : (
            <div className="py-10 text-center text-xs text-slate-500">{tw.noThumbTitle}</div>
          )}
        </div>
      </div>

      {/* Hidden File Input for Node Thumbnails */}
      <input
        ref={thumbInputRef}
        type="file"
        accept="image/png,image/jpeg,image/jpg"
        className="hidden"
        onChange={(e) => {
          const f = e.target.files?.[0];
          e.target.value = '';
          const targetId = uploadTargetNodeRef.current || selectedNode?.id;
          if (f && targetId) {
            void uploadThumbnailFile(targetId, f);
          }
        }}
      />

      {/* Create Worldline Branch Modal */}
      {createModalOpen && (
        <div
          className="fixed inset-0 z-50 flex items-center justify-center bg-black/75 p-4 backdrop-blur-sm"
          onClick={() => !busyAction && setCreateModalOpen(false)}
        >
          <form
            onSubmit={submitCreateBranch}
            onClick={(e) => e.stopPropagation()}
            className="glass-panel w-full max-w-md rounded-2xl border border-amber-500/30 p-5 space-y-4"
          >
            <div className="flex items-center justify-between">
              <div className="flex items-center gap-2 text-amber-300">
                <GitBranch className="h-5 w-5" />
                <h3 className="font-bold text-white">{tw.modalTitle}</h3>
              </div>
              <button
                type="button"
                disabled={busyAction}
                onClick={() => setCreateModalOpen(false)}
                className="rounded-lg p-1 text-slate-400 hover:bg-white/10 hover:text-white"
              >
                <X className="h-4 w-4" />
              </button>
            </div>

            <div className="space-y-3">
              <div>
                <label className="mb-1 block text-xs text-slate-400">{tw.modalParentLabel}</label>
                <select
                  value={branchParentId}
                  onChange={(e) => setBranchParentId(e.target.value)}
                  className="w-full rounded-xl border border-white/10 bg-slate-950 px-3 py-2 text-xs text-white outline-none"
                >
                  {(graph?.nodes || []).map((n) => (
                    <option key={n.id} value={n.id}>
                      {n.name} ({n.divergence}) {n.id === graph?.activeNodeId ? `— ${tw.activeBadge}` : ''}
                    </option>
                  ))}
                </select>
              </div>

              <div>
                <label className="mb-1 block text-xs text-slate-400">{tw.modalNameLabel}</label>
                <input
                  value={branchName}
                  onChange={(e) => setBranchName(e.target.value)}
                  placeholder={tw.modalNamePlaceholder}
                  autoFocus
                  className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs text-white outline-none focus:border-amber-400"
                />
              </div>

              <div>
                <label className="mb-1 block text-xs text-slate-400">{tw.modalNoteLabel}</label>
                <textarea
                  rows={2}
                  value={branchNote}
                  onChange={(e) => setBranchNote(e.target.value)}
                  placeholder={tw.modalNotePlaceholder}
                  className="w-full resize-none rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs text-white outline-none focus:border-cyan-400"
                />
              </div>

              <div className="flex items-center justify-between">
                <span className="text-xs text-slate-400">{tw.modalColorLabel}</span>
                <div className="flex items-center gap-2">
                  {ACCENT_KEYS.map((ak) => (
                    <button
                      key={ak}
                      type="button"
                      onClick={() => setBranchAccent(ak)}
                      className={`h-6 w-6 rounded-full ${getAccentStyle(ak).swatch} ${
                        branchAccent === ak ? 'ring-2 ring-white ring-offset-2 ring-offset-slate-950' : 'opacity-65 hover:opacity-100'
                      }`}
                    />
                  ))}
                </div>
              </div>

              {branchParentId === graph?.activeNodeId && (
                <label className="flex items-center gap-2 text-xs text-slate-300">
                  <input
                    type="checkbox"
                    checked={branchSwitchNow}
                    onChange={(e) => setBranchSwitchNow(e.target.checked)}
                    className="h-4 w-4 accent-emerald-500"
                  />
                  <span>{tw.modalSwitchNowLabel}</span>
                </label>
              )}
            </div>

            <div className="flex justify-end gap-2 pt-2">
              <button
                type="button"
                disabled={busyAction}
                onClick={() => setCreateModalOpen(false)}
                className="rounded-xl border border-white/10 bg-white/5 px-4 py-2 text-xs font-semibold text-slate-300 hover:bg-white/10"
              >
                {translations[lang].actions.cancel}
              </button>
              <button
                type="submit"
                disabled={busyAction}
                className="flex items-center gap-2 rounded-xl bg-gradient-to-r from-amber-400 to-emerald-400 px-4 py-2 text-xs font-bold text-slate-950 hover:brightness-110 disabled:opacity-50"
              >
                {busyAction ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <GitBranch className="h-3.5 w-3.5" />}
                {busyAction ? tw.modalCreatingBtn : tw.modalCreateBtn}
              </button>
            </div>
          </form>
        </div>
      )}
    </div>
  );
};
