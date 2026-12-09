import React, { useEffect, useRef, useState } from 'react';
import { Check, Copy, Download, MessageSquare, Share2, Sparkles, X } from 'lucide-react';
import {
  apiFetch,
  canShareImage,
  copyImageSafe,
  copyTextSafe,
  resolveApiMediaUrl,
  saveImageSafe,
  shareImageSafe,
} from '../lib/api';
import { registerBackHandler } from '../lib/backNav';
import { Lang, translations } from '../lib/i18n';
import { ServerInstance, WorldlineGraph, WorldlineNode } from '../types';

interface Props {
  open: boolean;
  onClose: () => void;
  server: ServerInstance;
  javaAddress?: string;
  bedrockAddress?: string;
  p2pRoomCode?: string;
  nickname?: string;
  playerCount?: number;
  maxPlayers?: number;
  lang: Lang;
}

function drawRoundedRect(
  ctx: CanvasRenderingContext2D,
  x: number,
  y: number,
  w: number,
  h: number,
  r: number,
) {
  const rad = Math.min(r, w / 2, h / 2);
  ctx.beginPath();
  ctx.moveTo(x + rad, y);
  ctx.arcTo(x + w, y, x + w, y + h, rad);
  ctx.arcTo(x + w, y + h, x, y + h, rad);
  ctx.arcTo(x, y + h, x, y, rad);
  ctx.arcTo(x, y, x + w, y, rad);
  ctx.closePath();
}

function loadImg(src: string): Promise<HTMLImageElement | null> {
  return new Promise((resolve) => {
    const img = new Image();
    img.crossOrigin = 'anonymous';
    img.onload = () => resolve(img);
    img.onerror = () => resolve(null);
    img.src = src;
  });
}

function biomePalette(spawnBiome?: string): { primary: string; secondary: string } {
  const b = (spawnBiome || '').toLowerCase();
  if (b.includes('cherry')) return { primary: '#ec4899', secondary: '#8b5cf6' };
  if (b.includes('pale')) return { primary: '#94a3b8', secondary: '#38bdf8' };
  if (b.includes('deep_dark')) return { primary: '#8b5cf6', secondary: '#06b6d4' };
  if (b.includes('badlands') || b.includes('mesa')) return { primary: '#f59e0b', secondary: '#ea580c' };
  if (b.includes('mushroom')) return { primary: '#d946ef', secondary: '#8b5cf6' };
  return { primary: '#10b981', secondary: '#06b6d4' };
}

function truncateCanvasText(ctx: CanvasRenderingContext2D, text: string, maxW: number): string {
  if (maxW <= 12) return '…';
  if (ctx.measureText(text).width <= maxW) return text;
  let end = text.length;
  while (end > 1 && ctx.measureText(`${text.slice(0, end)}…`).width > maxW) {
    end -= 1;
  }
  return `${text.slice(0, end)}…`;
}

function drawNicknameBadge(
  ctx: CanvasRenderingContext2D,
  nick: string,
  x: number,
  baselineY: number,
  maxWidth: number,
): number {
  ctx.save();
  ctx.font = '700 13px system-ui, -apple-system, Segoe UI, sans-serif';
  const padX = 10;
  const label = truncateCanvasText(ctx, nick, Math.max(24, maxWidth - padX * 2));
  const w = Math.min(maxWidth, ctx.measureText(label).width + padX * 2);
  const h = 24;
  const topY = baselineY - 17;
  drawRoundedRect(ctx, x, topY, w, h, 8);
  ctx.fillStyle = 'rgba(34, 211, 238, 0.16)';
  ctx.fill();
  ctx.strokeStyle = 'rgba(34, 211, 238, 0.5)';
  ctx.lineWidth = 1.2;
  ctx.stroke();
  ctx.fillStyle = '#67e8f9';
  ctx.fillText(label, x + padX, baselineY);
  ctx.restore();
  return w;
}

export const InviteCardModal: React.FC<Props> = ({
  open,
  onClose,
  server,
  javaAddress,
  bedrockAddress,
  p2pRoomCode,
  nickname,
  playerCount = 0,
  maxPlayers = 20,
  lang,
}) => {
  const ti = translations[lang].worlds.inviteCard;
  const canvasRef = useRef<HTMLCanvasElement | null>(null);
  const [tagline, setTagline] = useState('');
  const [activeWL, setActiveWL] = useState<WorldlineNode | null>(null);
  const [copiedPng, setCopiedPng] = useState(false);
  const [copiedDiscord, setCopiedDiscord] = useState(false);
  const [notice, setNotice] = useState('');

  useEffect(() => {
    if (!open) return;
    return registerBackHandler(() => {
      onClose();
      return true;
    });
  }, [open, onClose]);

  useEffect(() => {
    if (!open || !server) return;
    setNotice('');
    setCopiedPng(false);
    setCopiedDiscord(false);
    apiFetch<WorldlineGraph>(`/api/servers/${server.id}/worldlines`)
      .then((g) => {
        const cur = g.nodes.find((n) => n.id === g.activeNodeId) || g.nodes[0] || null;
        setActiveWL(cur);
      })
      .catch(() => setActiveWL(null));
  }, [open, server?.id]);

  useEffect(() => {
    if (!open) return;
    let cancelled = false;

    const render = async () => {
      const canvas = canvasRef.current;
      if (!canvas) return;
      const ctx = canvas.getContext('2d');
      if (!ctx) return;

      const W = 1200;
      const H = 630;
      const pal = biomePalette(server.spawnBiome);

      const [logoImg, thumbImg] = await Promise.all([
        loadImg('/logo.png'),
        activeWL?.hasThumbnail
          ? loadImg(
              resolveApiMediaUrl(
                `/api/servers/${server.id}/worldlines/${encodeURIComponent(activeWL.id)}/thumbnail?v=${encodeURIComponent(activeWL.updatedAt)}`,
              ),
            )
          : Promise.resolve(null),
      ]);
      if (cancelled) return;

      // Deep space lab base gradient
      const bg = ctx.createLinearGradient(0, 0, W, H);
      bg.addColorStop(0, '#060a14');
      bg.addColorStop(0.55, '#0b1224');
      bg.addColorStop(1, '#071421');
      ctx.fillStyle = bg;
      ctx.fillRect(0, 0, W, H);

      // Soft blended Worldline screenshot backdrop on the right if available
      if (thumbImg) {
        ctx.save();
        ctx.globalAlpha = 0.24;
        const scale = Math.max(W / thumbImg.width, H / thumbImg.height);
        const dw = thumbImg.width * scale;
        const dh = thumbImg.height * scale;
        ctx.drawImage(thumbImg, W - dw * 0.72, (H - dh) / 2, dw, dh);
        ctx.restore();

        const mask = ctx.createLinearGradient(0, 0, W, 0);
        mask.addColorStop(0, 'rgba(6, 10, 20, 0.98)');
        mask.addColorStop(0.52, 'rgba(6, 10, 20, 0.88)');
        mask.addColorStop(1, 'rgba(6, 10, 20, 0.45)');
        ctx.fillStyle = mask;
        ctx.fillRect(0, 0, W, H);
      }

      // Ambient accent glows
      const glow1 = ctx.createRadialGradient(140, 100, 10, 140, 100, 420);
      glow1.addColorStop(0, `${pal.primary}38`);
      glow1.addColorStop(1, 'transparent');
      ctx.fillStyle = glow1;
      ctx.fillRect(0, 0, W, H);

      const glow2 = ctx.createRadialGradient(1040, 520, 10, 1040, 520, 460);
      glow2.addColorStop(0, `${pal.secondary}35`);
      glow2.addColorStop(1, 'transparent');
      ctx.fillStyle = glow2;
      ctx.fillRect(0, 0, W, H);

      // Subtle blueprint dot grid
      ctx.fillStyle = 'rgba(148, 163, 184, 0.14)';
      for (let gx = 32; gx < W; gx += 32) {
        for (let gy = 32; gy < H; gy += 32) {
          ctx.fillRect(gx, gy, 1.5, 1.5);
        }
      }

      // Outer border & top accent bar
      drawRoundedRect(ctx, 22, 22, W - 44, H - 44, 28);
      ctx.strokeStyle = 'rgba(255, 255, 255, 0.14)';
      ctx.lineWidth = 2;
      ctx.stroke();

      const topBar = ctx.createLinearGradient(22, 22, W - 22, 22);
      topBar.addColorStop(0, pal.primary);
      topBar.addColorStop(0.5, pal.secondary);
      topBar.addColorStop(1, '#f59e0b');
      ctx.fillStyle = topBar;
      drawRoundedRect(ctx, 48, 22, W - 96, 5, 3);
      ctx.fill();

      // Header: Logo + Brand + Worldline Divergence Pill
      if (logoImg) {
        ctx.save();
        drawRoundedRect(ctx, 56, 54, 72, 72, 18);
        ctx.clip();
        ctx.drawImage(logoImg, 56, 54, 72, 72);
        ctx.restore();
        drawRoundedRect(ctx, 56, 54, 72, 72, 18);
        ctx.strokeStyle = 'rgba(255, 255, 255, 0.25)';
        ctx.lineWidth = 2;
        ctx.stroke();
      }

      ctx.fillStyle = '#94a3b8';
      ctx.font = '700 18px system-ui, -apple-system, Segoe UI, sans-serif';
      ctx.fillText('SEKAILAB MC • WORLDLINE SERVER INVITE', 146, 80);

      ctx.fillStyle = '#ffffff';
      ctx.font = '800 44px system-ui, -apple-system, Segoe UI, sans-serif';
      const titleText = server.name.length > 26 ? `${server.name.slice(0, 25)}…` : server.name;
      ctx.fillText(titleText, 146, 126);

      // Right Top: Divergence Nixie Badge
      const divText = `WL ${activeWL?.divergence || '1.048596'}`;
      ctx.font = '700 22px ui-monospace, SFMono-Regular, monospace';
      const divW = Math.max(210, ctx.measureText(divText).width + 38);
      drawRoundedRect(ctx, W - 56 - divW, 56, divW, 52, 14);
      ctx.fillStyle = 'rgba(15, 23, 42, 0.9)';
      ctx.fill();
      ctx.strokeStyle = 'rgba(245, 158, 11, 0.55)';
      ctx.lineWidth = 2;
      ctx.stroke();
      ctx.fillStyle = '#fcd34d';
      ctx.fillText(divText, W - 56 - divW + 19, 90);

      // Feature Badges Row
      const badges = [
        `${server.engine.toUpperCase()} ${server.mcVersion}`,
        server.crossPlay?.enabled ? 'JAVA + BEDROCK CROSS-PLAY' : server.engine === 'bds' || server.engine === 'powernukkitx' ? 'BEDROCK' : 'JAVA EDITION',
        server.offlineMode ? 'OFFLINE / CRACKED OK' : 'PREMIUM',
        `${playerCount} / ${maxPlayers} PLAYERS`,
      ];
      let bx = 56;
      const by = 158;
      ctx.font = '700 15px system-ui, -apple-system, Segoe UI, sans-serif';
      for (const b of badges) {
        const bw = ctx.measureText(b).width + 26;
        drawRoundedRect(ctx, bx, by, bw, 34, 10);
        ctx.fillStyle = 'rgba(255, 255, 255, 0.08)';
        ctx.fill();
        ctx.strokeStyle = 'rgba(255, 255, 255, 0.14)';
        ctx.lineWidth = 1;
        ctx.stroke();
        ctx.fillStyle = '#e2e8f0';
        ctx.fillText(b, bx + 13, by + 22);
        bx += bw + 12;
      }

      // Optional Tagline
      const cleanTag = tagline.trim();
      if (cleanTag) {
        ctx.fillStyle = '#cbd5e1';
        ctx.font = '500 22px system-ui, -apple-system, Segoe UI, sans-serif';
        const showTag = cleanTag.length > 68 ? `${cleanTag.slice(0, 67)}…` : cleanTag;
        ctx.fillText(`“${showTag}”`, 56, 234);
      }

      // Connection Boxes Section
      let rowY = cleanTag ? 268 : 232;
      const boxW = thumbImg ? 710 : W - 112;

      const drawAddrBox = (label: string, val: string, accent: string) => {
        drawRoundedRect(ctx, 56, rowY, boxW, 78, 16);
        ctx.fillStyle = 'rgba(7, 11, 20, 0.86)';
        ctx.fill();
        ctx.strokeStyle = `${accent}66`;
        ctx.lineWidth = 1.5;
        ctx.stroke();

        ctx.fillStyle = accent;
        ctx.font = '700 14px system-ui, -apple-system, Segoe UI, sans-serif';
        ctx.fillText(label.toUpperCase(), 78, rowY + 26);

        ctx.fillStyle = '#ffffff';
        ctx.font = '700 27px ui-monospace, SFMono-Regular, monospace';
        const shown = val.length > 42 ? `${val.slice(0, 41)}…` : val;
        ctx.fillText(shown, 78, rowY + 59);
        rowY += 94;
      };

      if (javaAddress) {
        drawAddrBox('JAVA EDITION', javaAddress, '#34d399');
      }
      if (bedrockAddress) {
        drawAddrBox('BEDROCK EDITION', bedrockAddress, '#22d3ee');
      }
      if (p2pRoomCode) {
        drawAddrBox(ti.p2pRoomLabel, p2pRoomCode, '#a78bfa');
      }

      // Right-hand snapshot preview frame (when thumbnail exists)
      if (thumbImg) {
        const fx = 796;
        const fy = 228;
        const fw = 348;
        const fh = 196;
        ctx.save();
        drawRoundedRect(ctx, fx, fy, fw, fh, 18);
        ctx.clip();
        const sc = Math.max(fw / thumbImg.width, fh / thumbImg.height);
        const tw = thumbImg.width * sc;
        const th = thumbImg.height * sc;
        ctx.drawImage(thumbImg, fx + (fw - tw) / 2, fy + (fh - th) / 2, tw, th);
        ctx.restore();

        drawRoundedRect(ctx, fx, fy, fw, fh, 18);
        ctx.strokeStyle = 'rgba(255, 255, 255, 0.28)';
        ctx.lineWidth = 2;
        ctx.stroke();

        if (activeWL) {
          ctx.fillStyle = '#94a3b8';
          ctx.font = '600 13px system-ui, -apple-system, Segoe UI, sans-serif';
          ctx.fillText(ti.activeWorldlineLabel.toUpperCase(), fx, fy + fh + 26);

          const cleanNick = (nickname || '').trim();
          const nameY = fy + fh + 52;
          ctx.fillStyle = '#f8fafc';
          ctx.font = '700 20px system-ui, -apple-system, Segoe UI, sans-serif';
          if (cleanNick) {
            ctx.save();
            ctx.font = '700 13px system-ui, -apple-system, Segoe UI, sans-serif';
            const desiredPillW = Math.min(160, ctx.measureText(cleanNick).width + 20);
            ctx.restore();
            const maxWlW = Math.max(80, fw - desiredPillW - 10);
            const shownWl = truncateCanvasText(ctx, activeWL.name, maxWlW);
            ctx.fillText(shownWl, fx, nameY);
            const wlW = ctx.measureText(shownWl).width;
            drawNicknameBadge(ctx, cleanNick, fx + wlW + 10, nameY - 2, fw - wlW - 10);
          } else {
            ctx.fillText(truncateCanvasText(ctx, activeWL.name, fw), fx, nameY);
          }
        }
      }

      // Footer
      const cleanNick = (nickname || '').trim();
      const footerY = H - 46;
      const rightBrand = 'SekaiLab MC • mkkurisu';
      ctx.font = '600 15px system-ui, -apple-system, Segoe UI, sans-serif';
      const rightW = ctx.measureText(rightBrand).width;

      if (!thumbImg) {
        const wlText = `${ti.activeWorldlineLabel}: ${activeWL?.name || server.activeWorld}`;
        const maxLeftW = cleanNick ? W - 112 - rightW - 190 : W - 112 - rightW - 24;
        const shownLeft = truncateCanvasText(ctx, wlText, maxLeftW);
        ctx.fillStyle = 'rgba(226, 232, 240, 0.9)';
        ctx.fillText(shownLeft, 56, footerY);
        if (cleanNick) {
          const leftW = ctx.measureText(shownLeft).width;
          const availNickW = Math.max(60, W - 56 - rightW - 20 - (56 + leftW + 12));
          drawNicknameBadge(ctx, cleanNick, 56 + leftW + 12, footerY - 1, Math.min(200, availNickW));
        }
        ctx.fillStyle = 'rgba(148, 163, 184, 0.75)';
        ctx.fillText(rightBrand, W - 56 - rightW, footerY);
      } else {
        ctx.fillStyle = 'rgba(148, 163, 184, 0.75)';
        ctx.fillText(`World: ${server.activeWorld} • ${rightBrand}`, 56, footerY);
      }
    };

    void render();
    return () => {
      cancelled = true;
    };
  }, [open, server, javaAddress, bedrockAddress, p2pRoomCode, nickname, playerCount, maxPlayers, tagline, activeWL, ti.activeWorldlineLabel, ti.p2pRoomLabel]);

  if (!open) return null;

  const inviteFilename = () =>
    `${server.name.replace(/[^a-zA-Z0-9_-]+/g, '_') || 'sekailab'}-invite.png`;

  const exportCanvasBlob = async (): Promise<{ blob: Blob; dataUrl: string } | null> => {
    const canvas = canvasRef.current;
    if (!canvas) return null;
    const dataUrl = canvas.toDataURL('image/png');
    const blob = await new Promise<Blob | null>((resolve) => {
      try {
        canvas.toBlob(resolve, 'image/png');
      } catch {
        resolve(null);
      }
    });
    if (blob) {
      return { blob, dataUrl };
    }
    const base64 = dataUrl.split(',')[1] || '';
    const bin = atob(base64);
    const bytes = new Uint8Array(bin.length);
    for (let i = 0; i < bin.length; i++) bytes[i] = bin.charCodeAt(i);
    return { blob: new Blob([bytes], { type: 'image/png' }), dataUrl };
  };

  const downloadPng = async () => {
    setNotice('');
    const exported = await exportCanvasBlob();
    if (!exported) return;
    const result = await saveImageSafe(inviteFilename(), exported.blob);
    if (result === 'saved') {
      setNotice(ti.savedPngMsg);
    }
  };

  const copyPng = async () => {
    setNotice('');
    const exported = await exportCanvasBlob();
    if (!exported) return;
    const res = await copyImageSafe(inviteFilename(), exported.blob, exported.dataUrl);
    if (res === 'copied') {
      setCopiedPng(true);
      setTimeout(() => setCopiedPng(false), 2000);
      return;
    }
    if (res === 'saved') {
      setNotice(ti.clipboardUnsupported);
    }
  };

  const sharePng = async () => {
    setNotice('');
    const exported = await exportCanvasBlob();
    if (!exported) return;
    await shareImageSafe(inviteFilename(), exported.blob);
  };

  const copyDiscordText = async () => {
    const lines = [
      `🧪 **SekaiLab MC — ${server.name}**`,
      `> ⚙️ \`${server.engine.toUpperCase()} ${server.mcVersion}\` • 🌀 Worldline: \`${activeWL?.name || server.activeWorld}\` (\`${activeWL?.divergence || '1.048596'}\`)`,
    ];
    if (javaAddress) lines.push(`☕ **Java:** \`${javaAddress}\``);
    if (bedrockAddress) lines.push(`🪨 **Bedrock:** \`${bedrockAddress}\``);
    if (p2pRoomCode) lines.push(`📡 **Direct P2P Room Code:** \`${p2pRoomCode}\``);
    if (tagline.trim()) lines.push(`💬 *${tagline.trim()}*`);

    await copyTextSafe(lines.join('\n'));
    setCopiedDiscord(true);
    setTimeout(() => setCopiedDiscord(false), 2000);
  };

  return (
    <div
      className="fixed inset-0 z-50 flex items-center justify-center bg-black/80 p-4 backdrop-blur-sm"
      onClick={onClose}
    >
      <div
        onClick={(e) => e.stopPropagation()}
        className="glass-panel w-full max-w-3xl rounded-3xl border border-cyan-500/30 p-5 space-y-4"
      >
        <div className="flex items-center justify-between">
          <div className="flex items-center gap-2.5">
            <Sparkles className="h-5 w-5 text-cyan-400" />
            <div>
              <h3 className="text-base font-bold text-white">{ti.title}</h3>
              <p className="text-xs text-slate-400">{ti.subtitle}</p>
            </div>
          </div>
          <button
            type="button"
            onClick={onClose}
            className="rounded-lg p-1.5 text-slate-400 hover:bg-white/10 hover:text-white"
          >
            <X className="h-4 w-4" />
          </button>
        </div>

        <div className="overflow-hidden rounded-2xl border border-white/15 bg-slate-950 shadow-2xl">
          <canvas ref={canvasRef} width={1200} height={630} className="block h-auto w-full" />
        </div>

        <div className="flex flex-wrap items-center justify-between gap-2 rounded-xl border border-white/10 bg-slate-950/60 px-3.5 py-2 text-xs">
          <div className="flex flex-wrap items-center gap-2 min-w-0">
            <span className="text-[11px] uppercase tracking-wider text-slate-400">{ti.activeWorldlineLabel}:</span>
            <span className="font-semibold text-white">{activeWL?.name || server.activeWorld}</span>
            {nickname?.trim() && (
              <span className="rounded-lg border border-cyan-500/40 bg-cyan-500/15 px-2 py-0.5 text-[11px] font-bold text-cyan-200">
                {nickname.trim()}
              </span>
            )}
          </div>
          {activeWL?.divergence && (
            <span className="font-mono text-[11px] font-semibold text-amber-300">WL {activeWL.divergence}</span>
          )}
        </div>

        <div>
          <label className="mb-1 block text-xs text-slate-400">{ti.taglineLabel}</label>
          <input
            value={tagline}
            onChange={(e) => setTagline(e.target.value)}
            placeholder={ti.taglinePlaceholder}
            className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3.5 py-2 text-xs text-white outline-none focus:border-cyan-400"
          />
        </div>

        {notice && (
          <div className="rounded-xl border border-amber-500/30 bg-amber-500/10 px-3 py-2 text-xs text-amber-200">
            {notice}
          </div>
        )}

        <div className="flex flex-wrap items-center justify-end gap-2">
          <button
            type="button"
            onClick={copyDiscordText}
            className="flex items-center gap-1.5 rounded-xl border border-violet-500/35 bg-violet-500/15 px-3.5 py-2 text-xs font-semibold text-violet-200 hover:bg-violet-500/25"
          >
            {copiedDiscord ? <Check className="h-3.5 w-3.5 text-emerald-400" /> : <MessageSquare className="h-3.5 w-3.5" />}
            {copiedDiscord ? ti.copiedDiscordBtn : ti.copyDiscordBtn}
          </button>
          <button
            type="button"
            onClick={() => void downloadPng()}
            className="flex items-center gap-1.5 rounded-xl border border-white/15 bg-white/5 px-3.5 py-2 text-xs font-semibold text-slate-200 hover:bg-white/10"
          >
            <Download className="h-3.5 w-3.5" />
            {ti.downloadPngBtn}
          </button>
          {canShareImage() && (
            <button
              type="button"
              onClick={() => void sharePng()}
              className="flex items-center gap-1.5 rounded-xl border border-cyan-500/35 bg-cyan-500/15 px-3.5 py-2 text-xs font-semibold text-cyan-200 hover:bg-cyan-500/25"
            >
              <Share2 className="h-3.5 w-3.5" />
              {ti.sharePngBtn}
            </button>
          )}
          <button
            type="button"
            onClick={() => void copyPng()}
            className="flex items-center gap-1.5 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-4 py-2 text-xs font-bold text-slate-950 hover:brightness-110"
          >
            {copiedPng ? <Check className="h-3.5 w-3.5" /> : <Copy className="h-3.5 w-3.5" />}
            {copiedPng ? ti.copiedPngBtn : ti.copyPngBtn}
          </button>
        </div>
      </div>
    </div>
  );
};
