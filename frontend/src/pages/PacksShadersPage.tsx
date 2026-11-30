import React, { useEffect, useState } from 'react';
import {
  CheckCircle2,
  Download,
  Globe2,
  Info,
  Loader2,
  Package,
  Plus,
  RotateCcw,
  Search,
  Sparkles,
  Trash2,
  Upload,
  UserCheck,
  Users,
} from 'lucide-react';
import { apiFetch, formatBytes, getApiBaseUrl, getRemoteConnection, saveImageSafe } from '../lib/api';
import { Lang, translations } from '../lib/i18n';
import {
  CustomSkinUploadResult,
  CustomSkinsResponse,
  OnlineSkinItem,
  OnlineSkinSearchResponse,
  PackInfo,
  ServerInstance,
} from '../types';

function extractMojangSkinHash(textureUrl?: string): string | null {
  if (!textureUrl) return null;
  const m = /\/texture\/([a-fA-F0-9]{16,128})(?:[?#]|$)/.exec(textureUrl.trim());
  return m ? m[1].toLowerCase() : null;
}

function resolveMediaUrl(raw?: string): string {
  if (!raw || !raw.trim()) return '';
  const trimmed = raw.trim();
  if (!trimmed.startsWith('/')) return trimmed;
  const full = `${getApiBaseUrl()}${trimmed}`;
  const remote = getRemoteConnection();
  if (remote.enabled && remote.token) {
    const sep = full.includes('?') ? '&' : '?';
    return `${full}${sep}token=${encodeURIComponent(remote.token)}`;
  }
  return full;
}

function isPixelArtPreviewUrl(url: string): boolean {
  const lower = url.toLowerCase();
  return (
    lower.includes('skinmc.net/api/v1/renders/') ||
    lower.includes('/api/skins/preview') ||
    lower.includes('mcskins.top/assets/images/p/') ||
    (lower.includes('/skins/') && lower.includes('/image'))
  );
}

const SkinPreviewImg: React.FC<{
  primaryUrl: string;
  fallbackUrl?: string;
  rawTextureUrl?: string;
  alt: string;
  className?: string;
}> = ({ primaryUrl, fallbackUrl, rawTextureUrl, alt, className }) => {
  const candidates = [primaryUrl, fallbackUrl, rawTextureUrl].map(resolveMediaUrl).filter(Boolean);
  const [idx, setIdx] = useState(0);

  useEffect(() => {
    setIdx(0);
  }, [primaryUrl, fallbackUrl, rawTextureUrl]);

  const src = candidates[idx] || '';
  if (!src) {
    return (
      <div className={`flex items-center justify-center rounded-lg border border-white/10 bg-slate-900 text-[10px] font-bold text-violet-300 ${className || ''}`}>
        PNG
      </div>
    );
  }

  return (
    <img
      src={src}
      alt={alt}
      loading="lazy"
      referrerPolicy="no-referrer"
      onError={() => {
        if (idx + 1 < candidates.length) {
          setIdx((i) => i + 1);
        }
      }}
      style={{ imageRendering: isPixelArtPreviewUrl(src) ? 'pixelated' : 'auto' }}
      className={className}
    />
  );
};

interface Props {
  server: ServerInstance | null;
  lang: Lang;
}

export const PacksShadersPage: React.FC<Props> = ({ server, lang }) => {
  const t = translations[lang].packs;
  const [packs, setPacks] = useState<PackInfo[]>([]);
  const [required, setRequired] = useState(false);
  const [uploading, setUploading] = useState(false);
  const [applying, setApplying] = useState('');
  const [status, setStatus] = useState<{ type: 'success' | 'error'; text: string } | null>(null);

  const [skinsData, setSkinsData] = useState<CustomSkinsResponse | null>(null);
  const [skinName, setSkinName] = useState('');
  const [skinVariant, setSkinVariant] = useState<'classic' | 'slim'>('classic');
  const [playerName, setPlayerName] = useState('');
  const [uploadingSkin, setUploadingSkin] = useState(false);
  const [applyingSkin, setApplyingSkin] = useState('');
  const [installingPlugin, setInstallingPlugin] = useState(false);
  const [skinStatus, setSkinStatus] = useState<{ type: 'success' | 'error'; text: string } | null>(null);

  const GALLERY_SOURCES: { id: string; label: string }[] = [
    { id: 'all', label: t.skinGallerySourceAll },
    { id: 'skinmc', label: 'SkinMC' },
    { id: 'ncs', label: 'NeedCoolerShoes' },
    { id: 'mcskins', label: 'MCSkins.top' },
    { id: 'mskins', label: 'MSkins' },
    { id: 'mineskin', label: 'MineSkin' },
    { id: 'crafty', label: 'Crafty.gg' },
    { id: 'player', label: t.skinGallerySourcePlayer },
  ];

  const GALLERY_TAGS = [
    { q: '', label: t.skinGalleryCatTrending },
    { q: 'girl', label: t.skinGalleryCatGirl },
    { q: 'boy', label: t.skinGalleryCatBoy },
    { q: 'anime', label: t.skinGalleryCatAnime },
    { q: 'gojo', label: t.skinGalleryCatGojo },
    { q: 'knight', label: t.skinGalleryCatKnight },
    { q: 'samurai', label: t.skinGalleryCatSamurai },
    { q: 'cute', label: t.skinGalleryCatCute },
    { q: 'cat', label: t.skinGalleryCatCat },
    { q: 'ninja', label: t.skinGalleryCatNinja },
    { q: 'demon', label: t.skinGalleryCatDemon },
    { q: 'hoodie', label: t.skinGalleryCatHoodie },
    { q: 'pvp', label: t.skinGalleryCatPvP },
    { q: 'aesthetic', label: t.skinGalleryCatAesthetic },
    { q: 'steve', label: t.skinGalleryCatSteve },
  ];
  const [galleryQuery, setGalleryQuery] = useState('');
  const [activeGalleryQuery, setActiveGalleryQuery] = useState('');
  const [gallerySource, setGallerySource] = useState('all');
  const [galleryMode, setGalleryMode] = useState('');
  const [galleryPage, setGalleryPage] = useState(1);
  const [galleryHasMore, setGalleryHasMore] = useState(false);
  const [gallerySkins, setGallerySkins] = useState<OnlineSkinItem[]>([]);
  const [loadingGallery, setLoadingGallery] = useState(false);
  const [galleryErr, setGalleryErr] = useState('');
  const [importingSkinKey, setImportingSkinKey] = useState('');
  const [downloadingSkinKey, setDownloadingSkinKey] = useState('');
  const [galleryLoadedServerId, setGalleryLoadedServerId] = useState('');

  useEffect(() => {
    setStatus(null);
    setSkinStatus(null);
    setPlayerName('');
    setGalleryErr('');
    if (server) {
      void loadPacks();
      void loadCustomSkins();
    } else {
      setSkinsData(null);
      setGalleryLoadedServerId('');
    }
  }, [server?.id]);

  const skinItemUniqueKey = (x: OnlineSkinItem) => x.textureHash || x.downloadUrl || x.id;

  const fetchGallery = async (
    q: string,
    page: number,
    append: boolean,
    sourceOverride?: string,
    modeOverride?: string,
  ) => {
    const src = sourceOverride ?? gallerySource;
    const mode = modeOverride ?? galleryMode;
    setLoadingGallery(true);
    setGalleryErr('');
    try {
      const res = await apiFetch<OnlineSkinSearchResponse>(
        `/api/skins/gallery?q=${encodeURIComponent(q)}&page=${page}&source=${encodeURIComponent(src)}&mode=${encodeURIComponent(mode)}`,
      );
      setActiveGalleryQuery(q);
      setGalleryPage(res.page || page);
      setGalleryHasMore(Boolean(res.hasMore));
      setGallerySkins((prev) => {
        if (!append) return res.skins || [];
        const seen = new Set(prev.map(skinItemUniqueKey));
        const merged = [...prev];
        for (const item of res.skins || []) {
          const k = skinItemUniqueKey(item);
          if (!seen.has(k)) {
            seen.add(k);
            merged.push(item);
          }
        }
        return merged;
      });
    } catch (e: unknown) {
      setGalleryErr(e instanceof Error ? e.message : t.skinGalleryErr);
    } finally {
      setLoadingGallery(false);
    }
  };

  useEffect(() => {
    if (!server || !skinsData?.supported) return;
    if (galleryLoadedServerId === server.id) return;
    setGalleryLoadedServerId(server.id);
    void fetchGallery('', 1, false, gallerySource, '');
  }, [server?.id, skinsData?.supported, galleryLoadedServerId]);

  const loadPacks = async () => {
    if (!server) return;
    try {
      const list = await apiFetch<PackInfo[]>(`/api/servers/${server.id}/packs`);
      setPacks(list || []);
    } catch {
      // ignore transient load failure
    }
  };

  const loadCustomSkins = async () => {
    if (!server) return;
    try {
      const res = await apiFetch<CustomSkinsResponse>(`/api/servers/${server.id}/skins`);
      setSkinsData(res);
      if (res?.knownPlayers?.length) {
        setPlayerName((prev) => prev || res.knownPlayers[0]);
      }
    } catch {
      // ignore transient load failure
    }
  };

  const handleInstallSkinsPlugin = async () => {
    if (!server) return;
    if (server.status === 'online' || server.status === 'starting') {
      setSkinStatus({ type: 'error', text: t.pngSkinInstallStopFirst });
      return;
    }
    setInstallingPlugin(true);
    setSkinStatus(null);
    try {
      await apiFetch(`/api/servers/${server.id}/skins/install-plugin`, { method: 'POST' });
      setSkinStatus({ type: 'success', text: t.pngSkinInstallPluginSuccess });
      await loadCustomSkins();
    } catch (e: unknown) {
      setSkinStatus({ type: 'error', text: e instanceof Error ? e.message : t.applyErr });
    } finally {
      setInstallingPlugin(false);
    }
  };

  const showSkinSavedStatus = (res: CustomSkinUploadResult) => {
    if (res.mode === 'bedrock_pack' || skinsData?.mode === 'bedrock_pack') {
      const dim = res.skin.width && res.skin.height ? ` (${res.skin.width}x${res.skin.height})` : '';
      setSkinStatus({ type: 'success', text: `"${res.skin.name}" ${t.bedrockSkinAddedMsg}${dim}` });
      return;
    }
    const resizeTag = res.resized ? ` (${t.pngSkinResizedNote})` : '';
    if (res.appliedLive && res.appliedTo) {
      setSkinStatus({ type: 'success', text: `"${res.skin.name}" ${t.pngSkinAppliedLiveMsg} ${res.appliedTo}${resizeTag}` });
    } else if (res.queuedForJoin && res.appliedTo) {
      setSkinStatus({ type: 'success', text: `"${res.skin.name}" ${t.pngSkinQueuedMsg} ${res.appliedTo} ${t.pngSkinQueuedNote}${resizeTag}` });
    } else {
      setSkinStatus({ type: 'success', text: `"${res.skin.name}" ${t.pngSkinSavedOfflineMsg}${resizeTag}` });
    }
  };

  const handleUploadPngSkin = async (file: File) => {
    if (!server) return;
    setUploadingSkin(true);
    setSkinStatus(null);
    try {
      const fd = new FormData();
      fd.append('file', file);
      if (skinName.trim()) fd.append('skinName', skinName.trim());
      fd.append('variant', skinVariant);
      if (skinsData?.mode === 'skinsrestorer' && playerName.trim()) {
        fd.append('playerName', playerName.trim());
      }
      const res = await apiFetch<CustomSkinUploadResult>(`/api/servers/${server.id}/skins/upload-png`, {
        method: 'POST',
        body: fd,
      });
      showSkinSavedStatus(res);
      setSkinName('');
      await loadCustomSkins();
    } catch (e: unknown) {
      setSkinStatus({ type: 'error', text: e instanceof Error ? e.message : t.uploadErr });
    } finally {
      setUploadingSkin(false);
    }
  };

  const handleImportOnlineSkin = async (item: OnlineSkinItem) => {
    if (!server) return;
    const key = skinItemUniqueKey(item);
    setImportingSkinKey(key);
    setSkinStatus(null);
    try {
      const chosenName = skinName.trim() || item.name;
      const res = await apiFetch<CustomSkinUploadResult>(`/api/servers/${server.id}/skins/import-online`, {
        method: 'POST',
        body: JSON.stringify({
          name: chosenName,
          textureHash: item.textureHash || '',
          downloadUrl: item.downloadUrl || '',
          variant: item.variant || skinVariant,
          playerName: skinsData?.mode === 'skinsrestorer' ? playerName.trim() : '',
        }),
      });
      showSkinSavedStatus(res);
      setSkinName('');
      await loadCustomSkins();
    } catch (e: unknown) {
      setSkinStatus({ type: 'error', text: e instanceof Error ? e.message : t.uploadErr });
    } finally {
      setImportingSkinKey('');
    }
  };

  const handleDownloadSkin = async (apiPath: string, suggestedBaseName: string, busyKey: string) => {
    setDownloadingSkinKey(busyKey);
    try {
      const base = getApiBaseUrl();
      const remote = getRemoteConnection();
      const headers = new Headers();
      if (remote.enabled && remote.token) {
        headers.set('X-Sekai-Token', remote.token);
      }
      const res = await fetch(`${base}${apiPath}`, { headers });
      if (!res.ok) {
        let errMsg = `${t.skinDownloadFail} (HTTP ${res.status})`;
        try {
          const parsed = await res.json();
          if (parsed?.error) errMsg = parsed.error;
        } catch {
          // ignore
        }
        throw new Error(errMsg);
      }
      const blob = await res.blob();
      const ctype = (blob.type || res.headers.get('Content-Type') || '').toLowerCase();
      let ext = '.png';
      if (ctype.includes('webp')) ext = '.webp';
      else if (ctype.includes('jpeg') || ctype.includes('jpg')) ext = '.jpg';
      else if (ctype.includes('gif')) ext = '.gif';

      const cleanBase = suggestedBaseName.replace(/[^a-zA-Z0-9_-]+/g, '_').replace(/^_+|_+$/g, '') || 'skin';
      await saveImageSafe(`${cleanBase}${ext}`, blob);
    } catch (e: unknown) {
      setSkinStatus({ type: 'error', text: e instanceof Error ? e.message : t.skinDownloadFail });
    } finally {
      setDownloadingSkinKey('');
    }
  };

  const handleApplyPngSkin = async (targetSkinName: string) => {
    if (!server) return;
    const pName = playerName.trim();
    if (!pName) {
      setSkinStatus({ type: 'error', text: t.pngSkinNeedPlayerWarn });
      return;
    }
    setApplyingSkin(targetSkinName || '__clear__');
    setSkinStatus(null);
    try {
      const res = await apiFetch<{ applied: boolean; appliedLive?: boolean; queuedForJoin?: boolean; skinName: string; playerName: string }>(
        `/api/servers/${server.id}/skins/apply`,
        {
          method: 'POST',
          body: JSON.stringify({ skinName: targetSkinName, playerName: pName }),
        },
      );
      if (!targetSkinName) {
        setSkinStatus({ type: 'success', text: `${res.playerName} ${t.pngSkinClearedMsg}` });
      } else if (res.appliedLive) {
        setSkinStatus({ type: 'success', text: `"${res.skinName}" ${t.pngSkinAppliedToMsg} ${res.playerName}` });
      } else {
        setSkinStatus({ type: 'success', text: `"${res.skinName}" ${t.pngSkinQueuedMsg} ${res.playerName} ${t.pngSkinQueuedNote}` });
      }
      await loadCustomSkins();
    } catch (e: unknown) {
      setSkinStatus({ type: 'error', text: e instanceof Error ? e.message : t.applyErr });
    } finally {
      setApplyingSkin('');
    }
  };

  const handleDeletePngSkin = async (name: string) => {
    if (!server) return;
    try {
      await apiFetch(`/api/servers/${server.id}/skins/${encodeURIComponent(name)}`, { method: 'DELETE' });
      await loadCustomSkins();
    } catch (e: unknown) {
      setSkinStatus({ type: 'error', text: e instanceof Error ? e.message : t.pngSkinDeleteErr });
    }
  };

  const handleUpload = async (file: File) => {
    if (!server) return;
    setUploading(true);
    setStatus(null);
    try {
      const fd = new FormData();
      fd.append('file', file);
      await apiFetch<PackInfo>(`/api/servers/${server.id}/packs/upload`, { method: 'POST', body: fd });
      setStatus({ type: 'success', text: `${t.uploadedMsgPrefix} ${file.name}` });
      await loadPacks();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.uploadErr });
    } finally {
      setUploading(false);
    }
  };

  const applyToServer = async (filename: string) => {
    if (!server) return;
    setApplying(filename);
    setStatus(null);
    try {
      await apiFetch(`/api/servers/${server.id}/packs/apply`, {
        method: 'POST',
        body: JSON.stringify({ filename, required }),
      });
      setStatus({ type: 'success', text: `${filename} ${t.appliedMsgSuffix}` });
      await loadPacks();
    } catch (e: unknown) {
      setStatus({ type: 'error', text: e instanceof Error ? e.message : t.applyErr });
    } finally {
      setApplying('');
    }
  };

  if (!server) {
    return <div className="glass-card rounded-2xl p-8 text-center text-sm text-slate-400">{t.selectServerFirst}</div>;
  }

  const sourceBadgeClass = (src: string) => {
    switch (src) {
      case 'player':
        return 'bg-emerald-500/20 text-emerald-300';
      case 'skinmc':
        return 'bg-cyan-500/20 text-cyan-300';
      case 'ncs':
        return 'bg-amber-500/20 text-amber-300';
      case 'mcskins':
        return 'bg-sky-500/20 text-sky-300';
      case 'mskins':
        return 'bg-fuchsia-500/20 text-fuchsia-300';
      case 'mineskin':
        return 'bg-indigo-500/20 text-indigo-300';
      default:
        return 'bg-white/10 text-slate-300';
    }
  };

  const renderOnlineGalleryBlock = () => (
    <div className="mt-2 space-y-3 rounded-2xl border border-cyan-500/25 bg-slate-950/55 p-4">
      <div className="flex flex-wrap items-start justify-between gap-2">
        <div>
          <h4 className="flex items-center gap-2 text-sm font-bold text-white">
            <Globe2 className="h-4 w-4 text-cyan-400" />
            {t.skinGalleryTitle}
          </h4>
          <p className="mt-0.5 text-[11px] text-slate-400">{t.skinGalleryDesc}</p>
        </div>
      </div>

      {/* Site / Source Filter Tabs */}
      <div className="flex flex-wrap gap-1.5">
        {GALLERY_SOURCES.map((src) => {
          const active = gallerySource === src.id;
          return (
            <button
              key={src.id}
              type="button"
              onClick={() => {
                const nextMode = src.id === 'player' ? '' : galleryMode;
                setGallerySource(src.id);
                if (nextMode !== galleryMode) setGalleryMode(nextMode);
                void fetchGallery(galleryQuery.trim(), 1, false, src.id, nextMode);
              }}
              className={`rounded-xl border px-2.5 py-1 text-[11px] font-semibold transition ${
                active
                  ? 'border-violet-400/70 bg-violet-500/25 text-violet-100'
                  : 'border-white/10 bg-white/5 text-slate-300 hover:border-white/25 hover:bg-white/10'
              }`}
            >
              {src.label}
            </button>
          );
        })}
      </div>

      <form
        onSubmit={(e) => {
          e.preventDefault();
          setGalleryMode('');
          void fetchGallery(galleryQuery.trim(), 1, false, gallerySource, '');
        }}
        className="flex flex-wrap gap-2"
      >
        <div className="relative min-w-[200px] flex-1">
          <Search className="pointer-events-none absolute left-3 top-1/2 h-3.5 w-3.5 -translate-y-1/2 text-slate-400" />
          <input
            value={galleryQuery}
            onChange={(e) => setGalleryQuery(e.target.value)}
            placeholder={t.skinGallerySearchPlaceholder}
            className="w-full rounded-xl border border-white/10 bg-slate-900/90 py-2 pl-9 pr-3 text-xs text-white outline-none focus:border-cyan-400"
          />
        </div>
        <button
          type="submit"
          disabled={loadingGallery}
          className="flex items-center gap-1.5 rounded-xl bg-cyan-500/20 px-4 py-2 text-xs font-semibold text-cyan-200 hover:bg-cyan-500/30 disabled:opacity-50"
        >
          {loadingGallery && gallerySkins.length === 0 ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Search className="h-3.5 w-3.5" />}
          {t.skinGallerySearchBtn}
        </button>
      </form>

      {/* Theme Category Chips (strictly themed, never triggers player IGN lookup) */}
      <div className="flex flex-wrap gap-1.5">
        {GALLERY_TAGS.map((tag) => {
          const active = activeGalleryQuery.toLowerCase() === tag.q.toLowerCase();
          return (
            <button
              key={tag.q || '_trending'}
              type="button"
              onClick={() => {
                const nextSrc = gallerySource === 'player' ? 'all' : gallerySource;
                const nextMode = tag.q ? 'tag' : '';
                if (nextSrc !== gallerySource) setGallerySource(nextSrc);
                setGalleryQuery(tag.q);
                setGalleryMode(nextMode);
                void fetchGallery(tag.q, 1, false, nextSrc, nextMode);
              }}
              className={`rounded-lg border px-2.5 py-1 text-[11px] font-medium transition ${
                active
                  ? 'border-cyan-400/60 bg-cyan-500/20 text-cyan-200'
                  : 'border-white/10 bg-white/5 text-slate-300 hover:border-white/20 hover:bg-white/10'
              }`}
            >
              {tag.label}
            </button>
          );
        })}
      </div>

      <p className="text-[10px] text-slate-400">{t.skinGallerySourceHint}</p>

      {galleryErr && (
        <div className="rounded-xl border border-rose-500/30 bg-rose-500/10 px-3 py-2 text-xs text-rose-200">
          {galleryErr}
        </div>
      )}

      {loadingGallery && gallerySkins.length === 0 ? (
        <div className="flex items-center justify-center gap-2 py-8 text-xs text-slate-400">
          <Loader2 className="h-4 w-4 animate-spin text-cyan-400" />
          {t.skinGallerySearching}
        </div>
      ) : gallerySkins.length === 0 ? (
        <div className="rounded-xl border border-dashed border-white/10 py-6 text-center text-xs text-slate-500">
          {t.skinGalleryEmpty}
        </div>
      ) : (
        <>
          <div className="grid grid-cols-2 gap-2.5 sm:grid-cols-3 lg:grid-cols-5">
            {gallerySkins.map((item) => {
              const key = skinItemUniqueKey(item);
              const isAdding = importingSkinKey === key;
              return (
                <div
                  key={`${item.source}-${key}`}
                  className="flex flex-col justify-between gap-2 rounded-2xl border border-white/10 bg-slate-900/70 p-2.5 transition hover:border-cyan-400/35"
                >
                  <div className="flex flex-col items-center">
                    <div className="flex h-28 w-full items-center justify-center rounded-xl bg-slate-950/80 p-1.5">
                      <SkinPreviewImg
                        primaryUrl={item.previewUrl}
                        fallbackUrl={item.fallbackPreviewUrl}
                        rawTextureUrl={
                          item.textureHash
                            ? `/api/skins/preview?hash=${encodeURIComponent(item.textureHash)}&variant=${encodeURIComponent(item.variant || 'classic')}`
                            : undefined
                        }
                        alt={item.name}
                        className="h-full max-w-full object-contain"
                      />
                    </div>
                    <div className="mt-2 w-full text-center">
                      <div className="truncate text-xs font-bold text-white" title={item.name}>
                        {item.name}
                      </div>
                      <div className="mt-1 flex flex-wrap items-center justify-center gap-1">
                        <span className={`rounded px-1.5 py-0.5 text-[9px] font-semibold uppercase ${sourceBadgeClass(item.source)}`}>
                          {item.source === 'player'
                            ? t.skinGalleryPlayerBadge
                            : item.sourceLabel || t.skinGalleryCommunityBadge}
                        </span>
                        <span className="rounded bg-violet-500/20 px-1.5 py-0.5 text-[9px] uppercase text-violet-300">
                          {item.variant}
                        </span>
                      </div>
                      {typeof item.playersCount === 'number' && item.playersCount > 0 && (
                        <div className="mt-1 flex items-center justify-center gap-1 text-[10px] text-slate-400">
                          <Users className="h-2.5 w-2.5" />
                          <span>{item.playersCount.toLocaleString()} {t.skinGalleryUsersSuffix}</span>
                        </div>
                      )}
                    </div>
                  </div>

                  <div className="flex items-center gap-1.5">
                    <button
                      type="button"
                      disabled={isAdding || Boolean(importingSkinKey)}
                      onClick={() => void handleImportOnlineSkin(item)}
                      className="flex flex-1 items-center justify-center gap-1 rounded-xl bg-gradient-to-r from-violet-500/80 to-cyan-500/80 px-2.5 py-1.5 text-[11px] font-bold text-slate-950 hover:brightness-110 disabled:opacity-50"
                    >
                      {isAdding ? <Loader2 className="h-3 w-3 animate-spin" /> : <Plus className="h-3 w-3" />}
                      {isAdding ? t.skinGalleryAdding : t.skinGalleryAddBtn}
                    </button>
                    <button
                      type="button"
                      disabled={downloadingSkinKey === `gal-${key}`}
                      title={t.skinGalleryDownloadBtn}
                      onClick={() => {
                        const params = new URLSearchParams();
                        if (item.textureHash) params.set('hash', item.textureHash);
                        if (item.downloadUrl) params.set('url', item.downloadUrl);
                        params.set('name', item.name);
                        void handleDownloadSkin(`/api/skins/download?${params.toString()}`, item.name, `gal-${key}`);
                      }}
                      className="flex shrink-0 items-center justify-center rounded-xl border border-cyan-500/35 bg-cyan-500/15 p-1.5 text-cyan-200 hover:bg-cyan-500/25 disabled:opacity-50"
                    >
                      {downloadingSkinKey === `gal-${key}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
                    </button>
                  </div>
                </div>
              );
            })}
          </div>

          {galleryHasMore && (
            <div className="flex justify-center pt-1">
              <button
                type="button"
                disabled={loadingGallery}
                onClick={() => void fetchGallery(activeGalleryQuery, galleryPage + 1, true)}
                className="flex items-center gap-1.5 rounded-xl border border-white/15 bg-white/5 px-4 py-2 text-xs font-semibold text-slate-200 hover:bg-white/10 disabled:opacity-50"
              >
                {loadingGallery && <Loader2 className="h-3.5 w-3.5 animate-spin" />}
                {t.skinGalleryLoadMore}
              </button>
            </div>
          )}
        </>
      )}
    </div>
  );

  return (
    <div className="space-y-4">
      <div className="glass-panel flex flex-wrap items-center justify-between gap-3 rounded-3xl p-5">
        <div>
          <h2 className="flex items-center gap-2 text-lg font-bold text-white">
            <Sparkles className="h-5 w-5 text-cyan-400" />
            {t.title}
          </h2>
          <p className="mt-1 text-xs text-slate-400">{t.subtitle}</p>
        </div>

        <div className="flex flex-wrap items-center gap-2">
          <a
            href={`${getApiBaseUrl()}/api/servers/${server.id}/packs/export-mrpack`}
            className="flex items-center gap-2 rounded-xl border border-white/10 bg-white/5 px-3.5 py-2 text-xs font-semibold text-slate-200 hover:bg-white/10"
          >
            <Download className="h-4 w-4 text-emerald-400" />
            {t.exportMrpack}
          </a>
          <label className="flex cursor-pointer items-center gap-2 rounded-xl bg-gradient-to-r from-emerald-500 to-cyan-500 px-4 py-2 text-xs font-semibold text-slate-950 hover:brightness-110">
            {uploading ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}
            <span>{t.uploadBtn}</span>
            <input
              type="file"
              className="hidden"
              accept=".zip,.mcpack,.mcaddon"
              onChange={(e) => {
                const f = e.target.files?.[0];
                e.target.value = '';
                if (f) handleUpload(f);
              }}
            />
          </label>
        </div>
      </div>

      <div className="flex items-start gap-3 rounded-2xl border border-cyan-500/25 bg-cyan-500/10 p-4 text-xs text-cyan-100">
        <Info className="mt-0.5 h-4 w-4 shrink-0 text-cyan-400" />
        <div className="space-y-1">
          <p>
            <strong>{t.javaShaderTitle}</strong> {t.javaShaderDesc}
          </p>
          <p>
            <strong>{t.serverPackTitle}</strong> {t.serverPackDesc}
          </p>
          <p className="text-cyan-200/90">{t.skinPackNote}</p>
        </div>
      </div>

      {/* Custom PNG Skin Studio (Java / Modded / Cross-Play via SkinsRestorer) */}
      {skinsData?.mode === 'skinsrestorer' && (
        <div className="glass-panel rounded-3xl border border-violet-500/30 p-5 space-y-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h3 className="flex items-center gap-2 text-base font-bold text-white">
                <UserCheck className="h-5 w-5 text-violet-400" />
                {t.pngSkinTitle}
              </h3>
              <p className="mt-1 text-xs text-slate-400">{t.pngSkinDesc}</p>
            </div>
            <label className="flex cursor-pointer items-center gap-2 rounded-xl bg-gradient-to-r from-violet-500 to-cyan-500 px-4 py-2 text-xs font-bold text-slate-950 shadow-lg shadow-violet-500/20 hover:brightness-110">
              {uploadingSkin ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}
              <span>{uploadingSkin ? t.pngSkinUploading : t.pngSkinUploadBtn}</span>
              <input
                type="file"
                className="hidden"
                accept="image/png,.png"
                disabled={uploadingSkin}
                onChange={(e) => {
                  const f = e.target.files?.[0];
                  e.target.value = '';
                  if (f) void handleUploadPngSkin(f);
                }}
              />
            </label>
          </div>

          {!skinsData.hasPlugin && (
            <div className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-amber-500/35 bg-amber-500/10 px-3.5 py-2.5 text-xs text-amber-200">
              <span>{t.pngSkinMissingPluginWarn}</span>
              <button
                type="button"
                disabled={installingPlugin}
                onClick={() => void handleInstallSkinsPlugin()}
                className="flex items-center gap-1.5 rounded-lg bg-amber-400 px-3 py-1.5 text-[11px] font-bold text-slate-950 hover:brightness-110 disabled:opacity-50"
              >
                {installingPlugin ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
                {installingPlugin ? t.pngSkinInstallingPlugin : t.pngSkinInstallPluginBtn}
              </button>
            </div>
          )}

          <div className="grid gap-3 sm:grid-cols-3">
            <div>
              <label className="mb-1 block text-[11px] font-medium text-slate-300">{t.pngSkinPlayerLabel}</label>
              <div className="flex gap-1.5">
                <input
                  value={playerName}
                  onChange={(e) => setPlayerName(e.target.value)}
                  placeholder={t.pngSkinPlayerPlaceholder}
                  className="min-w-0 flex-1 rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs text-white outline-none focus:border-violet-400"
                />
                {playerName.trim() && (
                  <button
                    type="button"
                    disabled={applyingSkin === '__clear__'}
                    onClick={() => handleApplyPngSkin('')}
                    title={t.pngSkinClearPlayerBtn}
                    className="flex items-center gap-1 rounded-xl border border-white/15 bg-white/5 px-2.5 py-2 text-[11px] font-semibold text-slate-300 hover:bg-white/10 disabled:opacity-50"
                  >
                    <RotateCcw className="h-3.5 w-3.5" />
                  </button>
                )}
              </div>
              {skinsData.knownPlayers.length > 0 && (
                <div className="mt-1.5 flex flex-wrap items-center gap-1">
                  <span className="text-[10px] text-slate-500">{t.pngSkinQuickPlayers}</span>
                  {skinsData.knownPlayers.slice(0, 8).map((p) => (
                    <button
                      key={p}
                      type="button"
                      onClick={() => setPlayerName(p)}
                      className={`rounded-md border px-1.5 py-0.5 font-mono text-[10px] transition ${
                        playerName === p
                          ? 'border-violet-400/60 bg-violet-500/25 text-violet-200'
                          : 'border-white/10 bg-white/5 text-slate-300 hover:bg-white/10'
                      }`}
                    >
                      {p}
                    </button>
                  ))}
                </div>
              )}
            </div>

            <div>
              <label className="mb-1 block text-[11px] font-medium text-slate-300">{t.pngSkinNameLabel}</label>
              <input
                value={skinName}
                onChange={(e) => setSkinName(e.target.value)}
                placeholder={t.pngSkinNamePlaceholder}
                className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs text-white outline-none focus:border-violet-400"
              />
            </div>

            <div>
              <label className="mb-1 block text-[11px] font-medium text-slate-300">Model</label>
              <select
                value={skinVariant}
                onChange={(e) => setSkinVariant(e.target.value === 'slim' ? 'slim' : 'classic')}
                className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs text-white outline-none focus:border-violet-400"
              >
                <option value="classic">{t.pngSkinVariantClassic}</option>
                <option value="slim">{t.pngSkinVariantSlim}</option>
              </select>
            </div>
          </div>

          {skinsData.assignments && Object.keys(skinsData.assignments).length > 0 && (
            <div className="flex flex-wrap items-center gap-1.5 rounded-xl border border-white/10 bg-slate-950/50 px-3 py-2">
              <span className="text-[11px] text-slate-400">{t.pngSkinAssignmentsLabel}</span>
              {Object.entries(skinsData.assignments).map(([p, sName]) => (
                <button
                  key={p}
                  type="button"
                  onClick={() => setPlayerName(p)}
                  className="inline-flex items-center gap-1 rounded-lg border border-violet-400/30 bg-violet-500/15 px-2 py-0.5 font-mono text-[11px] text-violet-200 hover:bg-violet-500/25"
                >
                  <span>{p}</span>
                  <span className="text-slate-400">→</span>
                  <span className="font-semibold text-cyan-300">{sName}</span>
                </button>
              ))}
            </div>
          )}

          {skinStatus && (
            <div
              className={`rounded-xl border px-3.5 py-2 text-xs ${
                skinStatus.type === 'error'
                  ? 'border-rose-500/35 bg-rose-500/10 text-rose-200'
                  : 'border-emerald-500/35 bg-emerald-500/10 text-emerald-200'
              }`}
            >
              {skinStatus.text}
            </div>
          )}

          {skinsData.skins.length === 0 ? (
            <div className="rounded-2xl border border-dashed border-white/10 py-5 text-center text-xs text-slate-500">
              {t.pngSkinEmpty}
            </div>
          ) : (
            <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
              {skinsData.skins.map((s) => {
                const texHash = extractMojangSkinHash(s.textureUrl);
                return (
                <div
                  key={s.name}
                  className="flex items-center justify-between gap-2.5 rounded-2xl border border-white/10 bg-slate-950/60 p-3"
                >
                  <div className="flex min-w-0 items-center gap-2.5">
                    {texHash ? (
                      <SkinPreviewImg
                        primaryUrl={`https://visage.surgeplay.com/full/192/${texHash}`}
                        fallbackUrl={`https://mc-heads.net/body/${texHash}/120`}
                        rawTextureUrl={`/api/skins/preview?hash=${encodeURIComponent(texHash)}&variant=${encodeURIComponent(s.variant || 'classic')}`}
                        alt={s.name}
                        className="h-12 w-10 shrink-0 rounded-lg border border-white/10 bg-slate-900 object-contain p-0.5"
                      />
                    ) : s.textureUrl ? (
                      <img
                        src={s.textureUrl}
                        alt={s.name}
                        style={{ imageRendering: 'pixelated' }}
                        className="h-10 w-10 shrink-0 rounded-lg border border-white/10 bg-slate-900 object-contain p-0.5"
                      />
                    ) : (
                      <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border border-white/10 bg-slate-900 text-xs font-bold text-violet-300">
                        PNG
                      </div>
                    )}
                    <div className="min-w-0">
                      <div className="truncate text-xs font-bold text-white">{s.name}</div>
                      <span className="inline-block rounded bg-violet-500/20 px-1.5 py-0.5 text-[10px] uppercase text-violet-300">
                        {s.variant}
                      </span>
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    {s.textureUrl && (
                      <button
                        type="button"
                        disabled={downloadingSkinKey === `java-${s.name}`}
                        title={t.skinDownloadBtn}
                        onClick={() =>
                          void handleDownloadSkin(
                            `/api/servers/${server.id}/skins/${encodeURIComponent(s.name)}/image?download=1`,
                            s.name,
                            `java-${s.name}`,
                          )
                        }
                        className="rounded-lg border border-cyan-500/35 bg-cyan-500/15 p-1.5 text-cyan-200 hover:bg-cyan-500/25 disabled:opacity-50"
                      >
                        {downloadingSkinKey === `java-${s.name}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
                      </button>
                    )}
                    <button
                      type="button"
                      disabled={applyingSkin === s.name}
                      onClick={() => void handleApplyPngSkin(s.name)}
                      className="rounded-lg bg-violet-500/25 px-2.5 py-1.5 text-[11px] font-semibold text-violet-200 hover:bg-violet-500/35 disabled:opacity-50"
                    >
                      {applyingSkin === s.name ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : t.pngSkinApplyBtn}
                    </button>
                    <button
                      type="button"
                      onClick={() => void handleDeletePngSkin(s.name)}
                      className="rounded-lg p-1.5 text-slate-400 hover:bg-rose-500/20 hover:text-rose-300"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
                );
              })}
            </div>
          )}

          {renderOnlineGalleryBlock()}

          <p className="text-[11px] text-cyan-200/80">{t.pngSkinBedrockTip}</p>
        </div>
      )}

      {/* Bedrock .PNG Skin Pack Studio (BDS / PowerNukkitX) */}
      {skinsData?.mode === 'bedrock_pack' && (
        <div className="glass-panel rounded-3xl border border-violet-500/30 p-5 space-y-4">
          <div className="flex flex-wrap items-start justify-between gap-3">
            <div>
              <h3 className="flex items-center gap-2 text-base font-bold text-white">
                <Package className="h-5 w-5 text-violet-400" />
                {t.bedrockSkinTitle}
              </h3>
              <p className="mt-1 text-xs text-slate-400">{t.bedrockSkinDesc}</p>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              {skinsData.skins.length > 0 && (
                <a
                  href={`${getApiBaseUrl()}/api/servers/${server.id}/skins/export-mcpack`}
                  className="flex items-center gap-1.5 rounded-xl border border-emerald-500/35 bg-emerald-500/15 px-3.5 py-2 text-xs font-semibold text-emerald-200 hover:bg-emerald-500/25"
                >
                  <Download className="h-4 w-4" />
                  {t.bedrockSkinExportAllBtn}
                </a>
              )}
              <label className="flex cursor-pointer items-center gap-2 rounded-xl bg-gradient-to-r from-violet-500 to-cyan-500 px-4 py-2 text-xs font-bold text-slate-950 shadow-lg shadow-violet-500/20 hover:brightness-110">
                {uploadingSkin ? <Loader2 className="h-4 w-4 animate-spin" /> : <Upload className="h-4 w-4" />}
                <span>{t.bedrockSkinUploadBtn}</span>
                <input
                  type="file"
                  className="hidden"
                  accept="image/png,.png"
                  disabled={uploadingSkin}
                  onChange={(e) => {
                    const f = e.target.files?.[0];
                    e.target.value = '';
                    if (f) void handleUploadPngSkin(f);
                  }}
                />
              </label>
            </div>
          </div>

          <div className="grid gap-3 sm:grid-cols-2">
            <div>
              <label className="mb-1 block text-[11px] font-medium text-slate-300">{t.pngSkinNameLabel}</label>
              <input
                value={skinName}
                onChange={(e) => setSkinName(e.target.value)}
                placeholder={t.pngSkinNamePlaceholder}
                className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs text-white outline-none focus:border-violet-400"
              />
            </div>
            <div>
              <label className="mb-1 block text-[11px] font-medium text-slate-300">Model</label>
              <select
                value={skinVariant}
                onChange={(e) => setSkinVariant(e.target.value === 'slim' ? 'slim' : 'classic')}
                className="w-full rounded-xl border border-white/10 bg-slate-950/80 px-3 py-2 text-xs text-white outline-none focus:border-violet-400"
              >
                <option value="classic">{t.pngSkinVariantClassic}</option>
                <option value="slim">{t.pngSkinVariantSlim}</option>
              </select>
            </div>
          </div>

          {skinStatus && (
            <div
              className={`rounded-xl border px-3.5 py-2 text-xs ${
                skinStatus.type === 'error'
                  ? 'border-rose-500/35 bg-rose-500/10 text-rose-200'
                  : 'border-emerald-500/35 bg-emerald-500/10 text-emerald-200'
              }`}
            >
              {skinStatus.text}
            </div>
          )}

          {skinsData.skins.length === 0 ? (
            <div className="rounded-2xl border border-dashed border-white/10 py-5 text-center text-xs text-slate-500">
              {t.bedrockSkinEmpty}
            </div>
          ) : (
            <div className="grid gap-2.5 sm:grid-cols-2 lg:grid-cols-3">
              {skinsData.skins.map((s) => (
                <div
                  key={s.name}
                  className="flex items-center justify-between gap-2.5 rounded-2xl border border-white/10 bg-slate-950/60 p-3"
                >
                  <div className="flex min-w-0 items-center gap-2.5">
                    {s.textureUrl ? (
                      <SkinPreviewImg
                        primaryUrl={`${s.textureUrl}?preview=1&variant=${encodeURIComponent(s.variant || 'classic')}`}
                        fallbackUrl={s.textureUrl}
                        alt={s.name}
                        className="h-12 w-10 shrink-0 rounded-lg border border-white/10 bg-slate-900 object-contain p-0.5"
                      />
                    ) : (
                      <div className="flex h-10 w-10 shrink-0 items-center justify-center rounded-lg border border-white/10 bg-slate-900 text-xs font-bold text-violet-300">
                        PNG
                      </div>
                    )}
                    <div className="min-w-0">
                      <div className="truncate text-xs font-bold text-white">{s.name}</div>
                      <div className="mt-0.5 flex flex-wrap items-center gap-1">
                        <span className="rounded bg-violet-500/20 px-1.5 py-0.5 text-[10px] uppercase text-violet-300">
                          {s.variant}
                        </span>
                        {s.width && s.height ? (
                          <span className="rounded bg-cyan-500/15 px-1.5 py-0.5 font-mono text-[10px] text-cyan-300">
                            {s.width}x{s.height}
                          </span>
                        ) : null}
                      </div>
                    </div>
                  </div>
                  <div className="flex shrink-0 items-center gap-1">
                    <button
                      type="button"
                      disabled={downloadingSkinKey === `bedrock-${s.name}`}
                      title={t.skinDownloadBtn}
                      onClick={() =>
                        void handleDownloadSkin(
                          `/api/servers/${server.id}/skins/${encodeURIComponent(s.name)}/image?download=1`,
                          s.name,
                          `bedrock-${s.name}`,
                        )
                      }
                      className="rounded-lg border border-cyan-500/35 bg-cyan-500/15 p-1.5 text-cyan-200 hover:bg-cyan-500/25 disabled:opacity-50"
                    >
                      {downloadingSkinKey === `bedrock-${s.name}` ? <Loader2 className="h-3.5 w-3.5 animate-spin" /> : <Download className="h-3.5 w-3.5" />}
                    </button>
                    <a
                      href={`${getApiBaseUrl()}/api/servers/${server.id}/skins/export-mcpack?skin=${encodeURIComponent(s.name)}`}
                      className="flex items-center gap-1 rounded-lg bg-emerald-500/20 px-2.5 py-1.5 text-[11px] font-semibold text-emerald-200 hover:bg-emerald-500/30"
                    >
                      <Download className="h-3 w-3" />
                      {t.bedrockSkinExportOneBtn}
                    </a>
                    <button
                      type="button"
                      onClick={() => void handleDeletePngSkin(s.name)}
                      className="rounded-lg p-1.5 text-slate-400 hover:bg-rose-500/20 hover:text-rose-300"
                    >
                      <Trash2 className="h-3.5 w-3.5" />
                    </button>
                  </div>
                </div>
              ))}
            </div>
          )}

          <p className="text-[11px] text-cyan-200/80">{t.bedrockSkinHowTo}</p>

          {renderOnlineGalleryBlock()}
        </div>
      )}

      {/* Pure Vanilla Java note */}
      {skinsData?.mode === 'unsupported' && (
        <div className="flex items-start gap-3 rounded-2xl border border-amber-500/25 bg-amber-500/10 p-4 text-xs text-amber-100">
          <UserCheck className="mt-0.5 h-4 w-4 shrink-0 text-amber-400" />
          <div>
            <strong className="text-white">{t.vanillaSkinTitle}:</strong> {t.vanillaSkinDesc}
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

      <div className="glass-card rounded-2xl p-4">
        <label className="mb-3 flex items-center gap-2 text-xs text-slate-300">
          <input
            type="checkbox"
            checked={required}
            onChange={(e) => setRequired(e.target.checked)}
            className="h-4 w-4 accent-emerald-500"
          />
          {t.requireLabel} (<code>require-resource-pack=true</code>)
        </label>

        {packs.length === 0 ? (
          <div className="py-10 text-center text-sm text-slate-500">{t.empty}</div>
        ) : (
          <div className="space-y-2.5">
            {packs.map((p) => (
              <div key={p.filename} className="flex flex-wrap items-center justify-between gap-3 rounded-xl border border-white/10 bg-slate-950/60 p-4">
                <div>
                  <div className="flex items-center gap-2">
                    <span className="font-semibold text-white">{p.filename}</span>
                    <span className="rounded bg-white/10 px-2 py-0.5 text-[10px] uppercase text-cyan-300">{p.kind}</span>
                    {p.applied && (
                      <span className="flex items-center gap-1 rounded-full bg-emerald-500/20 px-2.5 py-0.5 text-[10px] font-semibold text-emerald-300">
                        <CheckCircle2 className="h-3 w-3" /> {t.activeBadge}
                      </span>
                    )}
                  </div>
                  <div className="mt-1 font-mono text-[11px] text-slate-500">
                    {formatBytes(p.sizeBytes)} • SHA-1: {p.sha1}
                  </div>
                </div>
                <button
                  disabled={applying === p.filename}
                  onClick={() => applyToServer(p.filename)}
                  className="rounded-xl bg-emerald-500/20 px-4 py-2 text-xs font-semibold text-emerald-300 hover:bg-emerald-500/30 disabled:opacity-50"
                >
                  {applying === p.filename ? t.applyingBtn : t.applyBtn}
                </button>
              </div>
            ))}
          </div>
        )}
      </div>
    </div>
  );
};
