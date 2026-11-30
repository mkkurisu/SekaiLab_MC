import React, { useEffect, useMemo, useRef, useState } from 'react';
import { ArrowDown, Check, Copy, Download, Search, Send, Terminal, Trash2 } from 'lucide-react';
import { buildWsUrl, copyTextSafe, getAndroidBridge } from '../lib/api';
import { Lang, translations } from '../lib/i18n';
import { ConsoleLine, ServerInstance } from '../types';

const SYSTEM_PREFIXES = [
  '[Kurulum]',
  '[Setup]',
  '[Kurulum Hatası]',
  '[Kurulum Hatasi]',
  '[Setup Error]',
  '[Bağımlılık]',
  '[Bagimlilik]',
  '[Dependencies]',
  '[Güncelleme]',
  '[Guncelleme]',
  '[Update]',
  '[SekaiLab MC]',
];

function localizeConsoleLine(rawText: string, lang: Lang): string {
  if (!SYSTEM_PREFIXES.some((p) => rawText.startsWith(p))) {
    return rawText;
  }
  let text = rawText;
  if (lang === 'en') {
    text = text
      .replace(/^\[Kurulum\] /, '[Setup] ')
      .replace(/^\[Kurulum Hatas[ıi]\] /, '[Setup Error] ')
      .replace(/^\[Ba[ğg][ıi]ml[ıi]l[ıi]k\] /, '[Dependencies] ')
      .replace(/^\[G[üu]ncelleme\] /, '[Update] ')
      .replace('Kurulum tamamlandı.', 'Installation complete.')
      .replace('Kurulum tamamlandi.', 'Installation complete.')
      .replace('Sunucu başlatılıyor (', 'Starting server (')
      .replace('Sunucu baslatiliyor (', 'Starting server (')
      .replace('Sunucu durduruldu.', 'Server stopped.')
      .replace('Sunucu beklenmedik şekilde kapandı:', 'Server stopped unexpectedly:')
      .replace('Sunucu beklenmedik sekilde kapandi:', 'Server stopped unexpectedly:')
      .replace('Auto-Restart aktif, 3 saniye içinde yeniden başlatılıyor...', 'Auto-Restart enabled, restarting in 3 seconds...')
      .replace('Auto-Restart aktif, 3 saniye icinde yeniden baslatiliyor...', 'Auto-Restart enabled, restarting in 3 seconds...')
      .replace('En güncel Java sürümü denetleniyor...', 'Checking latest Java release...')
      .replace('En guncel Java surumu denetleniyor...', 'Checking latest Java release...')
      .replace(/En g[üu]ncel uyumlu Java \((\d+\+)\) otomatik indiriliyor\.\.\./, 'Auto-downloading latest compatible Java ($1)...')
      .replace(/Java (\d+) JRE indiriliyor \((\d+%)\)\.\.\./, 'Downloading Java $1 JRE ($2)...')
      .replace(/Java (\d+) JRE indiriliyor\.\.\./, 'Downloading Java $1 JRE...')
      .replace(/Java (\d+) JRE ar[şs]ivden [çc][ıi]kar[ıi]l[ıi]yor\.\.\./, 'Extracting Java $1 JRE archive...')
      .replace(/Java (\d+) [çc]al[ıi][şs]ma testi yap[ıi]l[ıi]yor\.\.\./, 'Testing Java $1 runtime...')
      .replace(/Java (\d+) haz[ıi]r \(/, 'Java $1 ready (')
      .replace('GeyserMC en güncel sürümü denetleniyor...', 'Checking latest GeyserMC release...')
      .replace('GeyserMC en guncel surumu denetleniyor...', 'Checking latest GeyserMC release...')
      .replace('Floodgate en güncel sürümü denetleniyor...', 'Checking latest Floodgate release...')
      .replace('Floodgate en guncel surumu denetleniyor...', 'Checking latest Floodgate release...')
      .replace(/Fabric API \(([^)]+)\) en g[üu]ncel s[üu]r[üu]m[üu] denetleniyor\.\.\./, 'Checking latest Fabric API ($1)...')
      .replace('ViaVersion en güncel sürümü denetleniyor...', 'Checking latest ViaVersion release...')
      .replace('ViaVersion en guncel surumu denetleniyor...', 'Checking latest ViaVersion release...')
      .replace('SkinsRestorer en güncel sürümü denetleniyor...', 'Checking latest SkinsRestorer release...')
      .replace('SkinsRestorer en guncel surumu denetleniyor...', 'Checking latest SkinsRestorer release...')
      .replace('SkinsRestorer en güncel sürümü kuruluyor...', 'Installing latest SkinsRestorer...')
      .replace('SkinsRestorer en guncel surumu kuruluyor...', 'Installing latest SkinsRestorer...')
      .replace('Fabric API bağımlılığı kuruluyor...', 'Installing Fabric API dependency...')
      .replace('Fabric API bagimliligi kuruluyor...', 'Installing Fabric API dependency...')
      .replace('Paket kontrolü atlandı (çevrimiçi değil):', 'Package check skipped (offline):')
      .replace('Paket kontrolu atlandi (cevrimeci degil):', 'Package check skipped (offline):')
      .replace(/(\d+) paket en g[üu]ncel s[üu]r[üu]me g[üu]ncellendi\./, 'Updated $1 package(s) to latest release.')
      .replace('güncellendi (', 'updated (')
      .replace('guncellendi (', 'updated (')
      .replace(/UYARI: '([^']+)' i[çc]in eksik ba[ğg][ıi]ml[ıi]l[ıi]k\(lar\):/, "WARNING: Missing dependencies for '$1':")
      .replace(/UYARI: '/, "WARNING: '");
  } else {
    text = text
      .replace(/^\[Setup\] /, '[Kurulum] ')
      .replace(/^\[Setup Error\] /, '[Kurulum Hatası] ')
      .replace(/^\[Dependencies\] /, '[Bağımlılık] ')
      .replace(/^\[Update\] /, '[Güncelleme] ')
      .replace('Installation complete.', 'Kurulum tamamlandı.')
      .replace('Starting server (', 'Sunucu başlatılıyor (')
      .replace('Server stopped.', 'Sunucu durduruldu.')
      .replace('Server stopped unexpectedly:', 'Sunucu beklenmedik şekilde kapandı:')
      .replace('Auto-Restart enabled, restarting in 3 seconds...', 'Auto-Restart aktif, 3 saniye içinde yeniden başlatılıyor...')
      .replace('Checking latest Java release...', 'En güncel Java sürümü denetleniyor...')
      .replace(/Auto-downloading latest compatible Java \((\d+\+)\)\.\.\./, 'En güncel uyumlu Java ($1) otomatik indiriliyor...')
      .replace(/Downloading Java (\d+) JRE \((\d+%)\)\.\.\./, 'Java $1 JRE indiriliyor ($2)...')
      .replace(/Downloading Java (\d+) JRE\.\.\./, 'Java $1 JRE indiriliyor...')
      .replace(/Extracting Java (\d+) JRE archive\.\.\./, 'Java $1 JRE arşivden çıkarılıyor...')
      .replace(/Testing Java (\d+) runtime\.\.\./, 'Java $1 çalışma testi yapılıyor...')
      .replace(/Java (\d+) ready \(/, 'Java $1 hazır (')
      .replace('Checking latest GeyserMC release...', 'GeyserMC en güncel sürümü denetleniyor...')
      .replace('Checking latest Floodgate release...', 'Floodgate en güncel sürümü denetleniyor...')
      .replace(/Checking latest Fabric API \(([^)]+)\)\.\.\./, 'Fabric API ($1) en güncel sürümü denetleniyor...')
      .replace('Checking latest ViaVersion release...', 'ViaVersion en güncel sürümü denetleniyor...')
      .replace('Checking latest SkinsRestorer release...', 'SkinsRestorer en güncel sürümü denetleniyor...')
      .replace('Installing latest SkinsRestorer...', 'SkinsRestorer en güncel sürümü kuruluyor...')
      .replace('Installing Fabric API dependency...', 'Fabric API bağımlılığı kuruluyor...')
      .replace('Package check skipped (offline):', 'Paket kontrolü atlandı (çevrimiçi değil):')
      .replace(/Updated (\d+) package\(s\) to latest release\./, '$1 paket en güncel sürüme güncellendi.')
      .replace('updated (', 'güncellendi (')
      .replace(/WARNING: Missing dependencies for '([^']+)':/, "UYARI: '$1' için eksik bağımlılık(lar):")
      .replace(/WARNING: '/, "UYARI: '");
  }
  return text;
}

interface Props {
  server: ServerInstance | null;
  lang: Lang;
}

export const ConsolePage: React.FC<Props> = ({ server, lang }) => {
  const t = translations[lang].console;
  const [lines, setLines] = useState<ConsoleLine[]>([]);
  const [input, setInput] = useState('');
  const [targetPlayer, setTargetPlayer] = useState('@a');
  const [filter, setFilter] = useState('');
  const [autoScroll, setAutoScroll] = useState(true);
  const [connected, setConnected] = useState(false);
  const [history, setHistory] = useState<string[]>([]);
  const [histIdx, setHistIdx] = useState(-1);
  const [copiedLog, setCopiedLog] = useState(false);
  const [bangSelIdx, setBangSelIdx] = useState(0);

  const wsRef = useRef<WebSocket | null>(null);
  const endRef = useRef<HTMLDivElement | null>(null);

  const bangSuggestions = useMemo(() => {
    const trimmed = input.trim().toLowerCase();
    if (!trimmed.startsWith('!')) return [];
    const catalog = [
      { cmd: '!durum', descTr: 'Anlık TPS, RAM ve oyuncu sayısı', descEn: 'Live TPS, RAM & player count' },
      { cmd: '!yedek', descTr: '5 sn geri sayımlı canlı yedek', descEn: 'Live backup with countdown' },
      { cmd: '!zaman ', descTr: 'Anlık Worldline noktası oluştur', descEn: 'Create Worldline checkpoint' },
      { cmd: '!saat sabah', descTr: 'Saati gündüz yap', descEn: 'Set time to day' },
      { cmd: '!saat gece', descTr: 'Saati gece yap', descEn: 'Set time to night' },
      { cmd: '!hava acik', descTr: 'Havayı açık yap', descEn: 'Clear weather' },
      { cmd: '!hava yagmur', descTr: 'Yağmur başlat', descEn: 'Set weather to rain' },
      { cmd: '!kaydet', descTr: 'Dünyayı diske kaydet', descEn: 'Flush world to disk' },
      { cmd: '!reskin', descTr: 'Kendi atanmış skinini yeniden uygula (herkes)', descEn: 'Re-apply your own assigned skin (everyone)' },
      { cmd: '!sekai', descTr: 'Tüm !sekai OP komutları', descEn: 'List all OP commands' },
    ];
    if (trimmed === '!') return catalog;
    return catalog.filter((item) => item.cmd.toLowerCase().includes(trimmed));
  }, [input]);

  useEffect(() => {
    setBangSelIdx(0);
  }, [bangSuggestions.length]);

  useEffect(() => {
    if (!server) {
      setLines([]);
      setConnected(false);
      return;
    }
    let cancelled = false;
    let attempt = 0;
    let reconnectTimer: ReturnType<typeof setTimeout> | null = null;

    const connect = () => {
      if (cancelled) return;
      const url = buildWsUrl(`/api/ws/console/${server.id}`);
      const ws = new WebSocket(url);
      wsRef.current = ws;

      ws.onopen = () => {
        attempt = 0;
        if (!cancelled) setConnected(true);
      };
      ws.onclose = () => {
        if (!cancelled) {
          setConnected(false);
          const delay = Math.min(8000, 1000 * Math.pow(2, Math.min(attempt, 3)));
          attempt += 1;
          reconnectTimer = setTimeout(connect, delay);
        }
      };
      ws.onerror = () => {
        ws.close();
      };
      ws.onmessage = (ev) => {
        try {
          const msg = JSON.parse(ev.data);
          if (msg.type === 'history' && Array.isArray(msg.data)) {
            setLines(msg.data);
          } else if (msg.type === 'console' && msg.data) {
            setLines((prev) => [...prev.slice(-999), msg.data]);
          }
        } catch {
          // ignore malformed packets
        }
      };
    };

    connect();

    return () => {
      cancelled = true;
      if (reconnectTimer) clearTimeout(reconnectTimer);
      if (wsRef.current) {
        wsRef.current.close();
        wsRef.current = null;
      }
      setConnected(false);
    };
  }, [server?.id]);

  useEffect(() => {
    if (autoScroll) {
      endRef.current?.scrollIntoView({ behavior: 'auto' });
    }
  }, [lines, autoScroll]);

  const sendCmd = (cmdText: string) => {
    const trimmed = cmdText.trim();
    if (!trimmed || !wsRef.current || wsRef.current.readyState !== WebSocket.OPEN) return;
    wsRef.current.send(JSON.stringify({ type: 'command', command: trimmed }));
    setHistory((prev) => [trimmed, ...prev.slice(0, 49)]);
    setHistIdx(-1);
    setInput('');
  };

  const handleKeyDown = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (bangSuggestions.length > 0) {
      if (e.key === 'Tab') {
        e.preventDefault();
        const picked = bangSuggestions[bangSelIdx] || bangSuggestions[0];
        if (picked) setInput(picked.cmd);
        return;
      }
      if (e.key === 'ArrowUp') {
        e.preventDefault();
        setBangSelIdx((i) => (i - 1 + bangSuggestions.length) % bangSuggestions.length);
        return;
      }
      if (e.key === 'ArrowDown') {
        e.preventDefault();
        setBangSelIdx((i) => (i + 1) % bangSuggestions.length);
        return;
      }
    }
    if (e.key === 'Enter') {
      sendCmd(input);
    } else if (e.key === 'ArrowUp') {
      e.preventDefault();
      const next = Math.min(histIdx + 1, history.length - 1);
      if (history[next] !== undefined) {
        setHistIdx(next);
        setInput(history[next]);
      }
    } else if (e.key === 'ArrowDown') {
      e.preventDefault();
      const next = histIdx - 1;
      if (next < 0) {
        setHistIdx(-1);
        setInput('');
      } else if (history[next] !== undefined) {
        setHistIdx(next);
        setInput(history[next]);
      }
    }
  };

  const formatLogContent = () =>
    lines
      .map((l) => `[${new Date(l.timestamp).toLocaleTimeString([], { hour12: false })}] [${l.level}] ${localizeConsoleLine(l.text, lang)}`)
      .join('\n');

  const copyAllLogs = async () => {
    const content = formatLogContent();
    if (!content) return;
    const ok = await copyTextSafe(content);
    if (ok) {
      setCopiedLog(true);
      setTimeout(() => setCopiedLog(false), 1800);
    }
  };

  const downloadLog = () => {
    const content = formatLogContent();
    const rawName = `${server?.name || 'server'}-console.log`;
    const filename = rawName.replace(/[\\/:*?"<>|\r\n]+/g, '_');
    const bridge = getAndroidBridge();
    if (bridge?.saveTextFile && bridge.saveTextFile(filename, content)) {
      return;
    }
    const blob = new Blob([content], { type: 'text/plain;charset=utf-8' });
    const objectUrl = URL.createObjectURL(blob);
    const a = document.createElement('a');
    a.href = objectUrl;
    a.download = filename;
    a.click();
    setTimeout(() => URL.revokeObjectURL(objectUrl), 1000);
  };

  const visibleLines = useMemo(() => {
    const localized = lines.map((l) => ({ ...l, text: localizeConsoleLine(l.text, lang) }));
    const q = filter.trim().toLowerCase();
    return q ? localized.filter((l) => l.text.toLowerCase().includes(q)) : localized;
  }, [lines, filter, lang]);

  if (!server) {
    return <div className="glass-card rounded-2xl p-8 text-center text-sm text-slate-400">{t.selectServerFirst}</div>;
  }

  const target = targetPlayer.trim() || '@a';
  const gamemodeChips = [
    { label: t.gmCreative, cmd: `gamemode creative ${target}` },
    { label: t.gmSurvival, cmd: `gamemode survival ${target}` },
    { label: t.gmAdventure, cmd: `gamemode adventure ${target}` },
    { label: t.gmSpectator, cmd: `gamemode spectator ${target}` },
  ];
  const worldChips = [
    { label: t.cmdDay, cmd: 'time set day' },
    { label: t.cmdClearWeather, cmd: 'weather clear' },
    { label: t.cmdPeaceful, cmd: 'difficulty peaceful' },
    { label: t.cmdNormal, cmd: 'difficulty normal' },
    { label: t.cmdHard, cmd: 'difficulty hard' },
    { label: t.cmdKeepInvOn, cmd: 'gamerule keepInventory true' },
    { label: t.cmdKeepInvOff, cmd: 'gamerule keepInventory false' },
  ];
  const serverChips = [
    { label: t.cmdPlayers, cmd: 'list' },
    { label: t.cmdTps, cmd: 'tps' },
    { label: t.cmdSaveAll, cmd: 'save-all' },
  ];

  return (
    <div className="glass-panel flex h-[calc(100vh-7.5rem)] min-h-[340px] flex-col overflow-hidden rounded-3xl">
      <div className="flex flex-wrap items-center justify-between gap-3 border-b border-white/10 px-5 py-3.5">
        <div className="flex items-center gap-2.5">
          <Terminal className="h-5 w-5 text-emerald-400" />
          <h2 className="font-semibold text-white">{t.titlePrefix} {server.name}</h2>
          <span className={`rounded-full px-2 py-0.5 text-[10px] font-semibold ${connected ? 'bg-emerald-500/20 text-emerald-300' : 'bg-slate-700 text-slate-400'}`}>
            {connected ? t.wsConnected : t.wsDisconnected}
          </span>
        </div>

        <div className="flex items-center gap-2">
          <div className="relative">
            <Search className="absolute left-2.5 top-2 h-3.5 w-3.5 text-slate-500" />
            <input
              value={filter}
              onChange={(e) => setFilter(e.target.value)}
              placeholder={t.filterPlaceholder}
              className="w-40 rounded-xl border border-white/10 bg-slate-950/70 py-1.5 pl-8 pr-3 text-xs text-white outline-none focus:border-emerald-500"
            />
          </div>
          <button
            onClick={() => setAutoScroll(!autoScroll)}
            className={`rounded-xl border px-2.5 py-1.5 text-xs ${autoScroll ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300' : 'border-white/10 text-slate-400'}`}
            title={t.autoScrollTitle}
          >
            <ArrowDown className="h-3.5 w-3.5" />
          </button>
          <button
            onClick={() => void copyAllLogs()}
            className={`rounded-xl border p-1.5 transition ${copiedLog ? 'border-emerald-500/40 bg-emerald-500/15 text-emerald-300' : 'border-white/10 text-slate-400 hover:text-white'}`}
            title={copiedLog ? t.copiedLogTitle : t.copyLogTitle}
          >
            {copiedLog ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
          </button>
          <button onClick={downloadLog} className="rounded-xl border border-white/10 p-1.5 text-slate-400 hover:text-white" title={t.downloadLogTitle}>
            <Download className="h-3.5 w-3.5" />
          </button>
          <button onClick={() => setLines([])} className="rounded-xl border border-white/10 p-1.5 text-slate-400 hover:text-rose-300" title={t.clearTitle}>
            <Trash2 className="h-3.5 w-3.5" />
          </button>
        </div>
      </div>

      {/* Organized Quick Actions */}
      <div className="space-y-1.5 border-b border-white/5 bg-slate-950/40 px-5 py-2.5">
        <div className="flex flex-wrap items-center gap-1.5">
          <span className="mr-1 text-[10px] font-semibold uppercase tracking-wider text-emerald-400">{t.groupGamemode}</span>
          <div className="flex items-center gap-1 rounded-lg border border-white/10 bg-slate-900/80 px-2 py-0.5">
            <span className="text-[10px] text-slate-400">{t.targetLabel}</span>
            <input
              value={targetPlayer}
              onChange={(e) => setTargetPlayer(e.target.value)}
              placeholder={t.targetPlaceholder}
              className="w-20 bg-transparent font-mono text-[11px] text-cyan-300 outline-none"
            />
          </div>
          {gamemodeChips.map((item) => (
            <button
              key={item.cmd}
              onClick={() => sendCmd(item.cmd)}
              title={`/${item.cmd}`}
              className="rounded-lg border border-emerald-500/25 bg-emerald-500/10 px-2.5 py-1 text-[11px] font-medium text-emerald-200 hover:border-emerald-400 hover:bg-emerald-500/20"
            >
              {item.label}
            </button>
          ))}
        </div>

        <div className="flex flex-wrap items-center gap-1.5">
          <span className="mr-1 text-[10px] font-semibold uppercase tracking-wider text-cyan-400">{t.groupWorld}</span>
          {worldChips.map((item) => (
            <button
              key={item.cmd}
              onClick={() => sendCmd(item.cmd)}
              title={`/${item.cmd}`}
              className="rounded-lg border border-white/10 bg-white/5 px-2.5 py-1 text-[11px] text-slate-300 hover:border-cyan-500/40 hover:text-cyan-200"
            >
              {item.label}
            </button>
          ))}
          <span className="mx-1 h-3.5 w-px bg-white/10" />
          <span className="mr-1 text-[10px] font-semibold uppercase tracking-wider text-violet-400">{t.groupServer}</span>
          {serverChips.map((item) => (
            <button
              key={item.cmd}
              onClick={() => sendCmd(item.cmd)}
              title={`/${item.cmd}`}
              className="rounded-lg border border-white/10 bg-white/5 px-2.5 py-1 text-[11px] text-slate-300 hover:border-violet-400/50 hover:text-violet-200"
            >
              {item.label}
            </button>
          ))}
        </div>
      </div>

      {/* Terminal Output */}
      <div className="flex-1 overflow-y-auto bg-[#050811] p-4 font-mono text-xs leading-relaxed">
        {visibleLines.length === 0 ? (
          <div className="py-12 text-center text-slate-600">{t.empty}</div>
        ) : (
          visibleLines.map((l, i) => {
            const color =
              l.level === 'ERROR'
                ? 'text-rose-400'
                : l.level === 'WARN'
                ? 'text-amber-300'
                : l.level === 'CMD'
                ? 'text-cyan-300 font-semibold'
                : 'text-slate-300';
            return (
              <div key={i} className="whitespace-pre-wrap break-all py-0.5">
                <span className="mr-2 text-slate-600">[{new Date(l.timestamp).toLocaleTimeString([], { hour12: false })}]</span>
                <span className={color}>{l.text}</span>
              </div>
            );
          })
        )}
        <div ref={endRef} />
      </div>

      {/* Command Input + !sekai Autocomplete */}
      <div className="relative flex items-center gap-2 border-t border-white/10 bg-slate-950/80 px-4 py-3">
        {bangSuggestions.length > 0 && (
          <div className="absolute bottom-full left-4 right-4 z-30 mb-1.5 max-h-56 overflow-y-auto rounded-2xl border border-emerald-500/35 bg-[#091122]/95 p-1.5 shadow-2xl backdrop-blur-xl">
            {bangSuggestions.map((item, idx) => (
              <button
                key={item.cmd}
                type="button"
                onMouseDown={(e) => {
                  e.preventDefault();
                  setInput(item.cmd);
                }}
                className={`flex w-full items-center justify-between gap-3 rounded-xl px-3 py-1.5 text-left text-xs transition ${
                  idx === bangSelIdx ? 'bg-emerald-500/20 text-emerald-200' : 'text-slate-300 hover:bg-white/5'
                }`}
              >
                <code className="font-mono font-bold text-emerald-300">{item.cmd}</code>
                <span className="truncate text-[11px] text-slate-400">{lang === 'en' ? item.descEn : item.descTr}</span>
              </button>
            ))}
          </div>
        )}
        <span className="font-mono text-sm font-bold text-emerald-400">&gt;</span>
        <input
          value={input}
          onChange={(e) => setInput(e.target.value)}
          onKeyDown={handleKeyDown}
          placeholder={t.inputPlaceholder}
          className="flex-1 bg-transparent font-mono text-sm text-white outline-none placeholder:text-slate-600"
        />
        <button
          onClick={() => sendCmd(input)}
          className="flex items-center gap-1.5 rounded-xl bg-emerald-500 px-4 py-2 text-xs font-semibold text-slate-950 hover:brightness-110"
        >
          <Send className="h-3.5 w-3.5" />
          {t.send}
        </button>
      </div>
    </div>
  );
};
