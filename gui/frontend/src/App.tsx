import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import Hls from "hls.js";
import {
  cloudHlsUrl,
  cloudMediaUrl,
  cloudVideoUrl,
  errText,
  go,
  isWails,
  mediaUrl,
  type AlbumMediaItem,
  type AlbumView,
  type AutoSyncState,
  type CacheStats,
  type CloudLibraryView,
  type Status,
  type SyncConfig,
  type UpdateInfo,
} from "./bindings";
import {
  IconCheck,
  IconChevronLeft,
  IconChevronRight,
  IconClose,
  IconCloudOff,
  IconCompact,
  IconDownload,
  IconExternal,
  IconFolder,
  IconGpixLogo,
  IconKey,
  IconLogout,
  IconMaximize,
  IconMinimize,
  IconMoon,
  IconPhoto,
  IconPlay,
  IconPlus,
  IconRefresh,
  IconSun,
  IconSync,
  IconTrash,
} from "./icons";
import { MESSAGES, type Lang } from "./i18n";
import LoginDialog from "./LoginDialog";

type NavPage = "albums" | "sync";
type AlbumSource = "local" | "cloud";
type FilterKind = "all" | "pending" | "synced";
type ViewLayout = "grid" | "masonry" | "timeline";

function dateGroupKey(tsMs: number, fallbackModified?: string): string {
  if (tsMs && tsMs > 0) {
    const d = new Date(tsMs);
    return `${d.getFullYear()}年${d.getMonth() + 1}月${d.getDate()}日`;
  }
  if (fallbackModified && fallbackModified.length >= 10) {
    const [y, m, day] = fallbackModified.slice(0, 10).split("-");
    if (y && m && day) return `${y}年${Number(m)}月${Number(day)}日`;
  }
  return "未知日期";
}

function fmtDateMs(ms: number): string {
  if (!ms || ms <= 0) return "";
  return new Date(ms).toLocaleString("zh-CN", { hour12: false });
}

interface Snack {
  text: string;
  error: boolean;
  id: number;
}

function fmtBytes(n: number): string {
  if (!n || n <= 0) return "0 B";
  const units = ["B", "KB", "MB", "GB", "TB"];
  let i = 0;
  let v = n;
  while (v >= 1024 && i < units.length - 1) {
    v /= 1024;
    i++;
  }
  return `${v.toFixed(v < 10 && i > 0 ? 1 : 0)} ${units[i]}`;
}

export default function App() {
  const [theme, setTheme] = useState<"dark" | "light">(() => {
    const saved = window.localStorage.getItem("pv_theme");
    return saved === "light" ? "light" : "dark";
  });
  const [lang, setLang] = useState<Lang>(() => {
    const saved = window.localStorage.getItem("pv_lang");
    return saved === "en" ? "en" : "zh";
  });
  const t = MESSAGES[lang];

  useEffect(() => {
    document.documentElement.dataset.theme = theme;
    window.localStorage.setItem("pv_theme", theme);
  }, [theme]);

  useEffect(() => {
    window.localStorage.setItem("pv_lang", lang);
  }, [lang]);

  useEffect(() => {
    const timer = window.setTimeout(() => {
      void go()
        ?.CheckUpdate()
        .then((info) => {
          if (info?.hasUpdate) setUpdateInfo(info);
        })
        .catch(() => {});
    }, 2000);
    return () => window.clearTimeout(timer);
  }, []);

  const [page, setPage] = useState<NavPage>("albums");
  const [albumSource, setAlbumSource] = useState<AlbumSource>("local");
  const [status, setStatus] = useState<Status | null>(null);
  const [config, setConfig] = useState<SyncConfig>({ autoSync: true, intervalSec: 30, folders: [] });
  const [autoState, setAutoState] = useState<AutoSyncState>({ enabled: true, intervalSec: 30, running: false });
  const [albums, setAlbums] = useState<AlbumView[]>([]);
  const [selectedAlbumPath, setSelectedAlbumPath] = useState<string>("__all__");
  const [filter, setFilter] = useState<FilterKind>("all");
  const [layout, setLayout] = useState<ViewLayout>(() => {
    const saved = window.localStorage.getItem("pv_layout");
    return saved === "masonry" || saved === "timeline" ? saved : "grid";
  });
  const [uploadingPaths, setUploadingPaths] = useState<Record<string, boolean>>({});

  const [cloudLib, setCloudLib] = useState<CloudLibraryView>({ hasSyncToken: false, albums: [], items: [] });
  const [cloudLoading, setCloudLoading] = useState(false);
  const [selectedCloudAlbum, setSelectedCloudAlbum] = useState<string>("__all__");
  const [cloudLimit, setCloudLimit] = useState(120);
  const [cloudLightboxIdx, setCloudLightboxIdx] = useState<number | null>(null);
  const [cloudBusy, setCloudBusy] = useState(false);

  const [compact, setCompact] = useState(false);
  const [sidebarOpen, setSidebarOpen] = useState(true);
  const [autoStart, setAutoStart] = useState(false);
  const [proxyInput, setProxyInput] = useState("");
  const [cacheStats, setCacheStats] = useState<CacheStats>({ files: 0, bytes: 0 });
  const [updateInfo, setUpdateInfo] = useState<UpdateInfo | null>(null);
  const [updateBusy, setUpdateBusy] = useState(false);

  const [loginOpen, setLoginOpen] = useState(false);
  const [menuOpen, setMenuOpen] = useState(false);
  const [addOpen, setAddOpen] = useState(false);
  const [newPath, setNewPath] = useState("");
  const [newAlbumName, setNewAlbumName] = useState("");
  const [newRecursive, setNewRecursive] = useState(false);

  const [lightboxIdx, setLightboxIdx] = useState<number | null>(null);
  const [snack, setSnack] = useState<Snack | null>(null);
  const snackTimer = useRef<number | undefined>(undefined);
  const cloudVideoRef = useRef<HTMLVideoElement | null>(null);
  const menuWrapRef = useRef<HTMLDivElement | null>(null);

  useEffect(() => {
    if (!menuOpen) return;
    const onDown = (e: MouseEvent) => {
      if (menuWrapRef.current && !menuWrapRef.current.contains(e.target as Node)) {
        setMenuOpen(false);
      }
    };
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") setMenuOpen(false);
    };
    window.addEventListener("mousedown", onDown);
    window.addEventListener("keydown", onKey);
    return () => {
      window.removeEventListener("mousedown", onDown);
      window.removeEventListener("keydown", onKey);
    };
  }, [menuOpen]);

  const notify = useCallback((text: string, error = false) => {
    setSnack({ text, error, id: Date.now() });
    window.clearTimeout(snackTimer.current);
    snackTimer.current = window.setTimeout(() => setSnack(null), 3600);
  }, []);

  const refreshAll = useCallback(async () => {
    const api = go();
    if (!api) return;
    try {
      const [st, cfg, ov, as, cl, astart, cs] = await Promise.all([
        api.CachedStatus(),
        api.GetConfig(),
        api.AlbumsOverview(),
        api.AutoSyncState(),
        api.CloudLibrary(),
        api.GetAutoStart(),
        api.CacheStats(),
      ]);
      setStatus(st);
      setConfig(cfg);
      setProxyInput(cfg.proxy ?? "");
      setAlbums(ov ?? []);
      setAutoState(as);
      setCloudLib(cl ?? { hasSyncToken: false, albums: [], items: [] });
      setAutoStart(astart);
      setCacheStats(cs);

      // Verify bearer health & avatar in the background without blocking first paint.
      void api
        .Status()
        .then((live) => setStatus(live))
        .catch(() => {});
    } catch (e) {
      notify("刷新数据失败：" + errText(e), true);
    }
  }, [notify]);

  useEffect(() => {
    if (!isWails()) return;
    void refreshAll();
  }, [refreshAll]);

  // Prevent Ctrl+wheel and Ctrl+Plus/Minus/0 zooming in the desktop WebView.
  useEffect(() => {
    const onWheel = (e: WheelEvent) => {
      if (e.ctrlKey || e.metaKey) e.preventDefault();
    };
    const onKeyDown = (e: KeyboardEvent) => {
      if ((e.ctrlKey || e.metaKey) && (e.key === "+" || e.key === "-" || e.key === "=" || e.key === "0")) {
        e.preventDefault();
      }
    };
    window.addEventListener("wheel", onWheel, { passive: false });
    window.addEventListener("keydown", onKeyDown);
    return () => {
      window.removeEventListener("wheel", onWheel);
      window.removeEventListener("keydown", onKeyDown);
    };
  }, []);

  useEffect(() => {
    const rt = window.runtime;
    if (!rt?.EventsOn) return;
    const offs = [
      rt.EventsOn("autosync:state", (d) => {
        setAutoState(d as AutoSyncState);
      }),
      rt.EventsOn("sync:upload", (d) => {
        const p = (d as { path: string }).path;
        setUploadingPaths((prev) => ({ ...prev, [p]: true }));
      }),
      rt.EventsOn("sync:done", (d) => {
        const p = (d as { path: string }).path;
        setUploadingPaths((prev) => {
          const next = { ...prev };
          delete next[p];
          return next;
        });
        void refreshAll();
      }),
      rt.EventsOn("sync:fail", (d) => {
        const x = d as { path: string; error: string };
        setUploadingPaths((prev) => {
          const next = { ...prev };
          delete next[x.path];
          return next;
        });
      }),
      rt.EventsOn("cloud:updated", () => {
        void go()
          ?.CloudLibrary()
          .then((cl) => setCloudLib(cl ?? { hasSyncToken: false, albums: [], items: [] }))
          .catch(() => {});
      }),
      rt.EventsOn("sync:finish", (d) => {
        const x = d as { ok: boolean; error?: string; uploaded?: number };
        setUploadingPaths({});
        if (!x.ok && x.error) {
          notify("同步出错：" + x.error, true);
        } else if ((x.uploaded ?? 0) > 0) {
          notify(`已自动同步 ${x.uploaded} 个项目`);
        }
        void refreshAll();
      }),
    ];
    return () => offs.forEach((off) => off && off());
  }, [notify, refreshAll]);

  // Flatten items for current album selection + filter.
  const visibleItems = useMemo(() => {
    const list: Array<AlbumMediaItem & { albumName: string }> = [];
    for (const a of albums) {
      if (selectedAlbumPath !== "__all__" && a.path !== selectedAlbumPath) continue;
      for (const f of a.files ?? []) {
        if (filter === "pending" && f.synced) continue;
        if (filter === "synced" && !f.synced) continue;
        list.push({ ...f, albumName: a.albumName });
      }
    }
    return list;
  }, [albums, selectedAlbumPath, filter]);

  const totals = useMemo(() => {
    let total = 0;
    let synced = 0;
    let pending = 0;
    let pendingBytes = 0;
    for (const a of albums) {
      total += a.totalCount;
      synced += a.syncedCount;
      pending += a.pendingCount;
      pendingBytes += a.pendingBytes;
    }
    return { total, synced, pending, pendingBytes };
  }, [albums]);

  const refreshCloud = useCallback(async () => {
    const api = go();
    if (!api || cloudLoading) return;
    setCloudLoading(true);
    try {
      const res = await api.RefreshCloudLibrary();
      setCloudLib(res);
      notify(`云端同步完成：${res.items.length} 项媒体，${res.albums.length} 个相册`);
    } catch (e) {
      notify("拉取云端相册失败：" + errText(e), true);
    } finally {
      setCloudLoading(false);
    }
  }, [cloudLoading, notify]);

  const cloudVisibleItems = useMemo(() => {
    if (selectedCloudAlbum === "__all__") return cloudLib.items ?? [];
    return (cloudLib.items ?? []).filter((it) => it.collectionId === selectedCloudAlbum);
  }, [cloudLib.items, selectedCloudAlbum]);

  const cloudPagedItems = useMemo(
    () => cloudVisibleItems.slice(0, cloudLimit),
    [cloudVisibleItems, cloudLimit],
  );

  // Keyboard navigation in Lightbox (local or cloud).
  useEffect(() => {
    if (lightboxIdx === null && cloudLightboxIdx === null) return;
    const onKey = (e: KeyboardEvent) => {
      if (e.key === "Escape") {
        setLightboxIdx(null);
        setCloudLightboxIdx(null);
      }
      if (e.key === "ArrowLeft") {
        if (lightboxIdx !== null) setLightboxIdx((i) => (i !== null && i > 0 ? i - 1 : i));
        if (cloudLightboxIdx !== null) setCloudLightboxIdx((i) => (i !== null && i > 0 ? i - 1 : i));
      }
      if (e.key === "ArrowRight") {
        if (lightboxIdx !== null) setLightboxIdx((i) => (i !== null && i < visibleItems.length - 1 ? i + 1 : i));
        if (cloudLightboxIdx !== null)
          setCloudLightboxIdx((i) => (i !== null && i < cloudPagedItems.length - 1 ? i + 1 : i));
      }
    };
    window.addEventListener("keydown", onKey);
    return () => window.removeEventListener("keydown", onKey);
  }, [lightboxIdx, cloudLightboxIdx, visibleItems.length, cloudPagedItems.length]);

  async function openAddDialog() {
    const api = go();
    if (!api) return;
    try {
      const dir = await api.PickFolder();
      if (!dir) return;
      const parts = dir.split(/[\\/]/).filter(Boolean);
      setNewPath(dir);
      setNewAlbumName(parts[parts.length - 1] || "gpix");
      setNewRecursive(false);
      setAddOpen(true);
    } catch (e) {
      notify("选择目录失败：" + errText(e), true);
    }
  }

  async function confirmAddFolder() {
    const api = go();
    if (!api || !newPath) return;
    try {
      await api.AddFolder(newPath, newRecursive, newAlbumName.trim());
      setAddOpen(false);
      notify("已添加相册目录");
      await refreshAll();
    } catch (e) {
      notify("添加失败：" + errText(e), true);
    }
  }

  async function removeFolder(path: string, name: string) {
    const api = go();
    if (!api) return;
    if (!window.confirm(`确定移除目录「${name}」？（已上传的云端相册不会被删除）`)) return;
    try {
      await api.RemoveFolder(path);
      if (selectedAlbumPath === path) setSelectedAlbumPath("__all__");
      notify("已移除目录");
      await refreshAll();
    } catch (e) {
      notify("移除失败：" + errText(e), true);
    }
  }

  async function toggleFolder(path: string, enabled: boolean) {
    const api = go();
    if (!api) return;
    try {
      await api.ToggleFolder(path, enabled);
      await refreshAll();
    } catch (e) {
      notify("更新目录状态失败：" + errText(e), true);
    }
  }

  async function toggleAutoSync(enabled: boolean, intervalSec = config.intervalSec) {
    const api = go();
    if (!api) return;
    try {
      const cfg = await api.SetAutoSync(enabled, intervalSec);
      setConfig(cfg);
      notify(enabled ? `已开启自动同步（每 ${cfg.intervalSec} 秒）` : "已暂停自动同步");
      await refreshAll();
    } catch (e) {
      notify("设置失败：" + errText(e), true);
    }
  }

  async function syncNow() {
    const api = go();
    if (!api) return;
    try {
      await api.SyncNow();
      notify("已触发立即同步");
    } catch (e) {
      notify("触发同步失败：" + errText(e), true);
    }
  }

  async function doLogout() {
    const api = go();
    if (!api) return;
    if (!window.confirm("退出后本地凭据会被清除，需重新登录。继续？")) return;
    try {
      await api.Logout();
      setMenuOpen(false);
      notify("已退出登录");
      await refreshAll();
    } catch (e) {
      notify("退出失败：" + errText(e), true);
    }
  }

  function toggleCompact() {
    const next = !compact;
    setCompact(next);
    if (next) setPage("sync");
    go()?.SetCompactMode(next);
  }

  async function toggleAutoStart(next: boolean) {
    const api = go();
    if (!api) return;
    try {
      await api.SetAutoStart(next);
      setAutoStart(next);
      notify(next ? "已开启开机自启（静默缩进托盘）" : "已关闭开机自启");
    } catch (e) {
      notify("设置开机自启失败：" + errText(e), true);
    }
  }

  async function toggleTray(minimizeToTray: boolean) {
    const api = go();
    if (!api) return;
    try {
      const cfg = await api.SetDisableTray(!minimizeToTray);
      setConfig(cfg);
      notify(minimizeToTray ? "关闭窗口时将最小化到状态栏" : "关闭窗口时将直接退出");
    } catch (e) {
      notify("设置失败：" + errText(e), true);
    }
  }

  async function saveProxy() {
    const api = go();
    if (!api) return;
    try {
      const cfg = await api.SetProxy(proxyInput.trim());
      setConfig(cfg);
      notify(proxyInput.trim() ? "代理已生效" : "已清除代理设置");
    } catch (e) {
      notify("代理格式无效：" + errText(e), true);
    }
  }

  async function clearCache() {
    const api = go();
    if (!api) return;
    try {
      await api.ClearCache();
      setCacheStats({ files: 0, bytes: 0 });
      notify("已清理本地缩略图缓存");
    } catch (e) {
      notify("清理缓存失败：" + errText(e), true);
    }
  }

  async function migrateDataDir() {
    const api = go();
    if (!api) return;
    try {
      const dir = await api.PickFolder();
      if (!dir) return;
      await api.MigrateStateDir(dir, true);
      notify("数据已迁移到新目录，重启软件后生效");
    } catch (e) {
      notify("迁移数据目录失败：" + errText(e), true);
    }
  }

  async function checkUpdate() {
    const api = go();
    if (!api || updateBusy) return;
    setUpdateBusy(true);
    try {
      const info = await api.CheckUpdate();
      setUpdateInfo(info);
      if (info.hasUpdate) {
        notify(`发现新版本 ${info.latestVersion}`);
      } else {
        notify("当前已是最新版本");
      }
    } catch (e) {
      notify("检查更新失败：" + errText(e), true);
    } finally {
      setUpdateBusy(false);
    }
  }

  async function applyUpdate() {
    const api = go();
    if (!api || !updateInfo?.downloadUrl || updateBusy) return;
    setUpdateBusy(true);
    notify("正在下载更新包并准备重启…");
    try {
      await api.ApplyUpdate(updateInfo.downloadUrl);
    } catch (e) {
      setUpdateBusy(false);
      notify("更新失败：" + errText(e), true);
    }
  }

  async function toggleIgnoreLocal(path: string, ignored: boolean) {
    const api = go();
    if (!api) return;
    try {
      await api.IgnoreLocalPath(path, ignored);
      notify(ignored ? "已标记为不上传" : "已恢复上传");
      await refreshAll();
    } catch (e) {
      notify("操作失败：" + errText(e), true);
    }
  }

  async function trashCloudItem(mediaKey: string, dedupKey?: string) {
    const api = go();
    if (!api || cloudBusy) return;
    if (!window.confirm("确定将这张云端照片移入 Google Photos 回收站？\n如果本地目录仍有该文件，也会自动标记为不再上传。")) return;
    setCloudBusy(true);
    try {
      await api.TrashCloudMedia(mediaKey, dedupKey || mediaKey);
      setCloudLightboxIdx(null);
      notify("已移入云端回收站并跳过本地重复上传");
      await refreshAll();
    } catch (e) {
      notify("删除失败：" + errText(e), true);
    } finally {
      setCloudBusy(false);
    }
  }

  async function openOriginal(mediaKey: string, sizeBytes: number) {
    const api = go();
    if (!api || cloudBusy) return;
    setCloudBusy(true);
    try {
      const url = await api.CloudOriginalURL(mediaKey, sizeBytes);
      window.runtime?.BrowserOpenURL?.(url);
    } catch (e) {
      notify("获取原文件地址失败：" + errText(e), true);
    } finally {
      setCloudBusy(false);
    }
  }

  const changeLayout = useCallback((next: ViewLayout) => {
    setLayout(next);
    window.localStorage.setItem("pv_layout", next);
  }, []);

  const renderLayoutSwitch = () => (
    <div className="segmented" role="group" aria-label="View layout">
      <button
        className={`seg-btn ${layout === "grid" ? "active" : ""}`}
        onClick={() => changeLayout("grid")}
      >
        {t.layoutGrid}
      </button>
      <button
        className={`seg-btn ${layout === "masonry" ? "active" : ""}`}
        onClick={() => changeLayout("masonry")}
      >
        {t.layoutMasonry}
      </button>
      <button
        className={`seg-btn ${layout === "timeline" ? "active" : ""}`}
        onClick={() => changeLayout("timeline")}
      >
        {t.layoutTimeline}
      </button>
    </div>
  );

  const signedIn = !!status?.signedIn;
  const emailInitial = status?.email ? status.email[0].toUpperCase() : "?";
  const activeLightbox = lightboxIdx !== null ? visibleItems[lightboxIdx] : null;
  const activeCloudLightbox = cloudLightboxIdx !== null ? cloudPagedItems[cloudLightboxIdx] : null;

  // Mount HLS adaptive stream for cloud videos and abort all downloads on close/switch.
  useEffect(() => {
    const el = cloudVideoRef.current;
    if (!el || !activeCloudLightbox?.isVideo) return;

    let hls: Hls | null = null;
    if (Hls.isSupported()) {
      hls = new Hls({
        startLevel: -1,
        capLevelToPlayerSize: false,
        maxBufferLength: 20,
        maxMaxBufferLength: 40,
      });
      hls.loadSource(cloudHlsUrl(activeCloudLightbox.mediaKey));
      hls.attachMedia(el);
      hls.on(Hls.Events.MANIFEST_PARSED, (_evt, data) => {
        if (hls && data.levels.length > 0) {
          // Pick the highest resolution level immediately instead of ramping up from 116x256.
          const topIdx = data.levels.length - 1;
          hls.currentLevel = topIdx;
          hls.nextLevel = topIdx;
        }
        void el.play().catch(() => {});
      });
      hls.on(Hls.Events.ERROR, (_evt, data) => {
        if (data.fatal) {
          hls?.destroy();
          hls = null;
          el.src = cloudVideoUrl(activeCloudLightbox.mediaKey, activeCloudLightbox.sizeBytes);
          void el.play().catch(() => {});
        }
      });
    } else {
      el.src = cloudVideoUrl(activeCloudLightbox.mediaKey, activeCloudLightbox.sizeBytes);
    }

    return () => {
      if (hls) {
        hls.destroy();
        hls = null;
      }
      el.pause();
      el.removeAttribute("src");
      el.load();
    };
  }, [activeCloudLightbox?.mediaKey, activeCloudLightbox?.isVideo, activeCloudLightbox?.sizeBytes]);

  return (
    <div className="shell">
      {/* Editorial Top Bar with Floating Center Pill Nav */}
      <header className="topbar">
        <div className="topbar-left">
          <div className="brand">
            <IconGpixLogo size={22} />
            <span>PixelVault</span>
            {!compact && <span className="brand-tag">{t.brandTag}</span>}
          </div>
          {!compact && page === "albums" && (
            <button
              className="win-btn"
              onClick={() => setSidebarOpen((v) => !v)}
              title={t.toggleSidebar}
              style={{ "--wails-draggable": "no-drag" } as React.CSSProperties}
            >
              <IconCompact size={15} />
            </button>
          )}
        </div>

        {!compact && (
          <nav className="top-nav" aria-label={t.albums}>
            <button
              className={`top-nav-btn ${page === "albums" ? "active" : ""}`}
              onClick={() => setPage("albums")}
            >
              <IconPhoto size={14} /> {t.albums}
            </button>
            <button
              className={`top-nav-btn ${page === "sync" ? "active" : ""}`}
              onClick={() => setPage("sync")}
            >
              <IconSync size={14} /> {t.syncSettings}
              {totals.pending > 0 && (
                <span className="nav-badge">{totals.pending > 99 ? "99+" : totals.pending}</span>
              )}
            </button>
          </nav>
        )}

        <div className="topbar-right">
          {!compact && updateInfo?.hasUpdate && (
            <button
              className="btn"
              style={{
                height: 28,
                padding: "0 10px",
                fontSize: 12,
                borderRadius: 999,
                background: "rgba(255, 140, 168, 0.16)",
                color: "var(--accent-rose)",
                border: "1px solid var(--accent-rose)",
              }}
              onClick={() => setPage("sync")}
              title={`${t.newVersionAvailable} ${updateInfo.latestVersion}`}
            >
              {t.updatePill} {updateInfo.latestVersion}
            </button>
          )}
          {!compact && page === "albums" && albumSource === "local" && totals.pending > 0 && (
            <button
              className="btn btn-filled"
              style={{ height: 30, padding: "0 12px" }}
              disabled={!signedIn || autoState.running}
              onClick={() => void syncNow()}
            >
              {t.syncBtn} ({totals.pending}) →
            </button>
          )}
          <div className="menu-wrap" ref={menuWrapRef}>
            <button
              className="account-pill"
              onClick={() => (signedIn ? setMenuOpen((v) => !v) : setLoginOpen(true))}
              title={signedIn ? status?.email : t.signInNow}
            >
              <span className={`avatar ${signedIn ? "" : "guest"}`}>
                {signedIn && status?.avatarUrl ? (
                  <img src={status.avatarUrl} alt={status.email} referrerPolicy="no-referrer" />
                ) : (
                  emailInitial
                )}
              </span>
              {!compact && <span>{signedIn ? status?.email : t.notSignedIn}</span>}
              {signedIn && <span className={`status-dot ${status?.bearerOK ? "ok" : "bad"}`} />}
            </button>

            {menuOpen && signedIn && (
              <div className="menu-popover">
                <div className="menu-info">
                  <div><strong>{t.account}: </strong>{status?.email}</div>
                  <div>
                    <strong>{t.credentials}: </strong>
                    {status?.bearerOK ? t.bearerOk : `${t.bearerBad} (${status?.bearerError || ""})`}
                  </div>
                  <div><strong>{t.device}: </strong>{status?.deviceModel} ({status?.deviceBuild})</div>
                </div>
                <button
                  className="menu-btn"
                  onClick={() => {
                    setMenuOpen(false);
                    setLoginOpen(true);
                  }}
                >
                  <IconKey size={15} /> {t.relogin}
                </button>
                <button
                  className="menu-btn"
                  onClick={() => {
                    setMenuOpen(false);
                    go()?.OpenStateDir();
                  }}
                >
                  <IconExternal size={15} /> {t.openDataDir}
                </button>
                <button className="menu-btn danger" onClick={doLogout}>
                  <IconLogout size={15} /> {t.signOut}
                </button>
                <button
                  className="menu-btn danger"
                  onClick={() => {
                    setMenuOpen(false);
                    void go()?.QuitApp();
                  }}
                >
                  <IconClose size={15} /> {t.quitApp}
                </button>
              </div>
            )}
          </div>

          <button
            className="win-btn"
            onClick={() => setTheme((prev) => (prev === "dark" ? "light" : "dark"))}
            title={theme === "dark" ? t.toggleThemeLight : t.toggleThemeDark}
          >
            {theme === "dark" ? <IconSun size={15} /> : <IconMoon size={15} />}
          </button>
          <button
            className="win-btn"
            onClick={toggleCompact}
            title={compact ? t.restoreWindow : t.compactMode}
            style={compact ? { color: "var(--accent-rose)", background: "var(--bg-elevated)" } : undefined}
          >
            <IconCompact size={15} />
          </button>
          <button className="win-btn" onClick={() => window.runtime?.WindowMinimise?.()} title={t.minimize}>
            <IconMinimize size={15} />
          </button>
          {!compact && (
            <button className="win-btn" onClick={() => window.runtime?.WindowToggleMaximise?.()} title={t.maximize}>
              <IconMaximize size={15} />
            </button>
          )}
          <button
            className="win-btn close"
            onClick={() => window.runtime?.Quit?.()}
            title={config.disableTray ? t.closeWindow : t.closeToTray}
          >
            <IconClose size={15} />
          </button>
        </div>
      </header>

      {/* Split Workspace: Warm Cream Paper Card + Dark Obsidian Gallery */}
      <div className="workspace">
        {!compact && page === "albums" && sidebarOpen && (
          <aside className="paper-card" aria-label={t.localFolders}>
            <div className="paper-head">
              <span className="paper-eyebrow">{t.archiveSlip}</span>
              <span className="paper-badge">
                {albumSource === "local" ? `${albums.length} ${t.dirsCount}` : `${cloudLib.items.length} ${t.cloudCount}`}
              </span>
            </div>

            <div className="paper-tabs" role="group" aria-label={t.albums}>
              <button
                className={`paper-tab ${albumSource === "local" ? "active" : ""}`}
                onClick={() => setAlbumSource("local")}
              >
                {t.localFolders}
              </button>
              <button
                className={`paper-tab ${albumSource === "cloud" ? "active" : ""}`}
                onClick={() => {
                  setAlbumSource("cloud");
                  if (signedIn && !cloudLib.hasSyncToken && cloudLib.items.length === 0) {
                    void refreshCloud();
                  }
                }}
              >
                {t.cloudAlbums}
              </button>
            </div>

            <div className="paper-tools">
              <span style={{ fontSize: 12, fontWeight: 600 }}>
                {albumSource === "local" ? t.watchedFolders : t.googlePhotos}
              </span>
              {albumSource === "local" ? (
                <div style={{ display: "flex", gap: 4 }}>
                  <button className="btn btn-paper" onClick={openAddDialog}>
                    {t.addFolder}
                  </button>
                  <button className="icon-btn paper" onClick={() => void refreshAll()} title={t.refresh}>
                    <IconRefresh size={13} />
                  </button>
                </div>
              ) : (
                <button
                  className="btn btn-paper"
                  disabled={!signedIn || cloudLoading}
                  onClick={() => void refreshCloud()}
                >
                  {cloudLoading ? t.syncing : t.deltaRefresh}
                </button>
              )}
            </div>

            <div className="paper-list paper-scroll">
              {albumSource === "local" ? (
                <>
                  <div
                    className={`paper-item ${selectedAlbumPath === "__all__" ? "selected" : ""}`}
                    onClick={() => setSelectedAlbumPath("__all__")}
                  >
                    <div className="paper-item-top">
                      <span className="paper-item-name">{t.allLocal}</span>
                      <span className="paper-item-num">{totals.synced}/{totals.total}</span>
                    </div>
                    <div className="paper-track">
                      <div
                        className={`paper-fill ${totals.pending === 0 && totals.total > 0 ? "complete" : ""}`}
                        style={{ width: `${totals.total ? Math.round((totals.synced / totals.total) * 100) : 0}%` }}
                      />
                    </div>
                    <div className="paper-item-foot">
                      <span>{totals.pending > 0 ? `${t.pendingItems} ${totals.pending}` : t.allSynced}</span>
                      <span>{totals.total ? Math.round((totals.synced / totals.total) * 100) : 0}%</span>
                    </div>
                  </div>

                  {albums.map((a) => {
                    const pct = a.totalCount ? Math.round((a.syncedCount / a.totalCount) * 100) : 0;
                    return (
                      <div
                        key={a.path}
                        className={`paper-item ${selectedAlbumPath === a.path ? "selected" : ""}`}
                        onClick={() => setSelectedAlbumPath(a.path)}
                        title={a.path}
                      >
                        <div className="paper-item-top">
                          <span className="paper-item-name">{a.albumName}</span>
                          <span className="paper-item-num">{a.syncedCount}/{a.totalCount}</span>
                        </div>
                        <div className="paper-track">
                          <div
                            className={`paper-fill ${a.pendingCount === 0 && a.totalCount > 0 ? "complete" : ""}`}
                            style={{ width: `${pct}%` }}
                          />
                        </div>
                        <div className="paper-item-foot">
                          <span>{a.enabled ? (a.pendingCount > 0 ? `${t.pendingItems} ${a.pendingCount}` : t.syncDone) : t.paused}</span>
                          <span className="paper-hover-actions" onClick={(e) => e.stopPropagation()}>
                            <button
                              className="icon-btn paper"
                              onClick={() => void toggleFolder(a.path, !a.enabled)}
                              title={a.enabled ? t.paused : t.autoSyncTitle}
                            >
                              <IconSync size={12} />
                            </button>
                            <button
                              className="icon-btn paper"
                              onClick={() => void removeFolder(a.path, a.albumName)}
                              title={a.albumName}
                            >
                              <IconTrash size={12} />
                            </button>
                          </span>
                        </div>
                      </div>
                    );
                  })}
                </>
              ) : (
                <>
                  <div
                    className={`paper-item ${selectedCloudAlbum === "__all__" ? "selected" : ""}`}
                    onClick={() => {
                      setSelectedCloudAlbum("__all__");
                      setCloudLimit(120);
                    }}
                  >
                    <div className="paper-item-top">
                      <span className="paper-item-name">{t.allCloud}</span>
                      <span className="paper-item-num">{cloudLib.items.length}</span>
                    </div>
                    <div className="paper-item-foot">
                      <span>{t.cloudSub}</span>
                    </div>
                  </div>
                  {cloudLib.albums.map((ca) => (
                    <div
                      key={ca.key}
                      className={`paper-item ${selectedCloudAlbum === ca.key ? "selected" : ""}`}
                      onClick={() => {
                        setSelectedCloudAlbum(ca.key);
                        setCloudLimit(120);
                      }}
                      title={ca.title}
                    >
                      <div className="paper-item-top">
                        <span className="paper-item-name">{ca.title}</span>
                        <span className="paper-item-num">{ca.totalItems}</span>
                      </div>
                    </div>
                  ))}
                </>
              )}
            </div>

            <div className="paper-foot">
              <div className="paper-seal">
                {totals.total > 0 ? `${Math.round((totals.synced / totals.total) * 100)}%` : "OK"}
              </div>
              <div style={{ minWidth: 0, flex: 1 }}>
                <div style={{ fontSize: 11, fontWeight: 700, color: "var(--accent-crimson)", letterSpacing: "0.05em" }}>
                  {autoState.running ? t.autoSyncSyncing : config.autoSync ? t.autoSyncOn : t.autoSyncPaused}
                </div>
                <div style={{ fontSize: 11, color: "var(--ink-paper-sub)" }}>
                  {totals.pending > 0 ? `${t.stillPending} ${totals.pending}` : t.inSync}
                </div>
              </div>
            </div>
          </aside>
        )}

        <main className="canvas">
          <div className="gallery-head">
            <div>
              <div className="gallery-eyebrow">
                <span>●</span>
                <span>
                  {page === "sync"
                    ? t.eyebrowSync
                    : albumSource === "cloud"
                      ? t.eyebrowCloud
                      : t.eyebrowLocal}
                </span>
              </div>
              <h1 className="gallery-title">
                {page === "sync" ? (
                  <>
                    {t.titleSync} <em>{t.titleSyncEm}</em>
                  </>
                ) : albumSource === "cloud" ? (
                  <>
                    {selectedCloudAlbum === "__all__"
                      ? t.allCloud
                      : cloudLib.albums.find((x) => x.key === selectedCloudAlbum)?.title || t.cloudAlbums}{" "}
                    <em>({cloudVisibleItems.length})</em>
                  </>
                ) : (
                  <>
                    {selectedAlbumPath === "__all__"
                      ? t.allLocal
                      : albums.find((x) => x.path === selectedAlbumPath)?.albumName || t.localFolders}{" "}
                    <em>({visibleItems.length})</em>
                  </>
                )}
              </h1>
            </div>

            <div className="gallery-tools">
              {page === "albums" ? (
                <>
                  {albumSource === "local" && (
                    <div className="segmented" role="group" aria-label="Sync status filter">
                      <button
                        className={`seg-btn ${filter === "all" ? "active" : ""}`}
                        onClick={() => setFilter("all")}
                      >
                        {t.filterAll}
                      </button>
                      <button
                        className={`seg-btn ${filter === "pending" ? "active" : ""}`}
                        onClick={() => setFilter("pending")}
                      >
                        {t.filterPending}
                      </button>
                      <button
                        className={`seg-btn ${filter === "synced" ? "active" : ""}`}
                        onClick={() => setFilter("synced")}
                      >
                        {t.filterSynced}
                      </button>
                    </div>
                  )}
                  {renderLayoutSwitch()}
                  {albumSource === "cloud" && (
                    <button
                      className="btn btn-tonal"
                      disabled={!signedIn || cloudLoading}
                      onClick={() => void refreshCloud()}
                    >
                      <IconRefresh size={14} /> {cloudLoading ? t.syncing : t.deltaRefresh}
                    </button>
                  )}
                </>
              ) : (
                <button
                  className="btn btn-filled"
                  disabled={!signedIn || autoState.running || albums.length === 0}
                  onClick={() => void syncNow()}
                >
                  <IconSync size={14} /> {autoState.running ? t.syncing : t.syncAllNow}
                </button>
              )}
            </div>
          </div>

          <div className="canvas-scroll">
            {!signedIn && (
              <div className="tonal-card" style={{ borderColor: "var(--accent-crimson)" }}>
                <div className="row-between">
                  <div>
                    <div style={{ fontWeight: 600, color: "var(--accent-rose)" }}>{t.notSignedInBanner}</div>
                    <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>
                      {t.notSignedInDesc}
                    </div>
                  </div>
                  <button className="btn btn-filled" onClick={() => setLoginOpen(true)}>
                    {t.signInNow}
                  </button>
                </div>
              </div>
            )}

            {page === "albums" ? (
              albumSource === "cloud" ? (
                cloudLib.items.length === 0 && cloudLib.albums.length === 0 ? (
                  <div className="empty-state">
                    <IconPhoto size={36} />
                    <div style={{ fontSize: 14, fontWeight: 500, color: "var(--ink-primary)" }}>
                      {cloudLoading ? t.loadingCloud : t.noCloudCache}
                    </div>
                    <div>
                      {t.noCloudCacheDesc}
                    </div>
                    {!cloudLoading && (
                      <button
                        className="btn btn-filled"
                        disabled={!signedIn}
                        onClick={() => void refreshCloud()}
                      >
                        <IconRefresh size={14} /> {t.fetchCloudNow}
                      </button>
                    )}
                  </div>
                ) : (
                  <>
                    {layout === "timeline" ? (
                      <div className="timeline-groups">
                        {Object.entries(
                          cloudPagedItems.reduce<Record<string, Array<{ item: (typeof cloudPagedItems)[0]; idx: number }>>>(
                            (acc, item, idx) => {
                              const k = dateGroupKey(item.utcTimestamp);
                              (acc[k] ??= []).push({ item, idx });
                              return acc;
                            },
                            {},
                          ),
                        ).map(([dateLabel, group]) => (
                          <section key={dateLabel}>
                            <h3 className="timeline-date">
                              {dateLabel}
                              <span className="timeline-count">{group.length} 项</span>
                            </h3>
                            <div className="photo-grid">
                              {group.map(({ item, idx }) => (
                                <div
                                  key={item.mediaKey}
                                  className="photo-tile"
                                  onClick={() => setCloudLightboxIdx(idx)}
                                  title={`${item.filename} (${fmtBytes(item.sizeBytes)})`}
                                >
                                  <img
                                    src={cloudMediaUrl(item.mediaKey, "thumbs")}
                                    alt={item.filename}
                                    loading="lazy"
                                  />
                                  {item.isVideo && (
                                    <span className="tile-video-mark">
                                      <IconPlay size={14} />
                                    </span>
                                  )}
                                  <div className="tile-caption">{item.filename}</div>
                                </div>
                              ))}
                            </div>
                          </section>
                        ))}
                      </div>
                    ) : (
                      <div className={layout === "masonry" ? "photo-masonry" : "photo-grid"}>
                        {cloudPagedItems.map((item, idx) => (
                          <div
                            key={item.mediaKey}
                            className="photo-tile"
                            onClick={() => setCloudLightboxIdx(idx)}
                            title={`${item.filename} (${fmtBytes(item.sizeBytes)})`}
                          >
                            <img
                              src={cloudMediaUrl(item.mediaKey, layout === "masonry" ? "preview" : "thumbs")}
                              alt={item.filename}
                              loading="lazy"
                            />
                            {item.isVideo && (
                              <span className="tile-video-mark">
                                <IconPlay size={14} />
                              </span>
                            )}
                            <div className="tile-caption">{item.filename}</div>
                          </div>
                        ))}
                      </div>
                    )}

                    {cloudVisibleItems.length > cloudLimit && (
                      <div style={{ display: "flex", justifyContent: "center", paddingTop: 6 }}>
                        <button
                          className="btn btn-outlined"
                          onClick={() => setCloudLimit((n) => n + 120)}
                        >
                          {t.loadMore} ({cloudVisibleItems.length - cloudLimit})
                        </button>
                      </div>
                    )}
                  </>
                )
              ) : albums.length === 0 ? (
                <div className="empty-state">
                  <IconFolder size={36} />
                  <div style={{ fontSize: 14, fontWeight: 500, color: "var(--ink-primary)" }}>
                    {t.noLocalFolders}
                  </div>
                  <div>{t.noLocalFoldersDesc}</div>
                  <button className="btn btn-filled" onClick={openAddDialog}>
                    <IconPlus size={14} /> {t.addFirstFolder}
                  </button>
                </div>
              ) : visibleItems.length === 0 ? (
                <div className="empty-state">
                  <IconPhoto size={32} />
                  <div>{t.noMatchingMedia}</div>
                </div>
              ) : layout === "timeline" ? (
                <div className="timeline-groups">
                  {Object.entries(
                    visibleItems.reduce<Record<string, Array<{ item: (typeof visibleItems)[0]; idx: number }>>>(
                      (acc, item, idx) => {
                        const k = dateGroupKey(0, item.modified);
                        (acc[k] ??= []).push({ item, idx });
                        return acc;
                      },
                      {},
                    ),
                  ).map(([dateLabel, group]) => (
                    <section key={dateLabel}>
                      <h3 className="timeline-date">
                        {dateLabel}
                        <span className="timeline-count">{group.length} 项</span>
                      </h3>
                      <div className="photo-grid">
                        {group.map(({ item, idx }) => {
                          const isUp = !!uploadingPaths[item.path];
                          return (
                            <div
                              key={item.path}
                              className="photo-tile"
                              onClick={() => setLightboxIdx(idx)}
                              title={`${item.name} (${fmtBytes(item.size)})`}
                            >
                              {item.isVideo ? (
                                <video src={mediaUrl(item.path)} preload="metadata" muted />
                              ) : (
                                <img src={mediaUrl(item.path)} alt={item.name} loading="lazy" />
                              )}
                              {item.isVideo && (
                                <span className="tile-video-mark">
                                  <IconPlay size={14} />
                                </span>
                              )}
                              {isUp ? (
                                <span className="tile-badge">上传中</span>
                              ) : (
                                !item.synced && (
                                  <span className="tile-unsynced" title="尚未同步到 Google Photos">
                                    <IconCloudOff size={13} />
                                  </span>
                                )
                              )}
                              <div className="tile-caption">{item.name}</div>
                            </div>
                          );
                        })}
                      </div>
                    </section>
                  ))}
                </div>
              ) : (
                <div className={layout === "masonry" ? "photo-masonry" : "photo-grid"}>
                  {visibleItems.map((item, idx) => {
                    const isUp = !!uploadingPaths[item.path];
                    return (
                      <div
                        key={item.path}
                        className="photo-tile"
                        onClick={() => setLightboxIdx(idx)}
                        title={`${item.name} (${fmtBytes(item.size)})`}
                      >
                        {item.isVideo ? (
                          <video src={mediaUrl(item.path)} preload="metadata" muted />
                        ) : (
                          <img src={mediaUrl(item.path)} alt={item.name} loading="lazy" />
                        )}
                        {item.isVideo && (
                          <span className="tile-video-mark">
                            <IconPlay size={14} />
                          </span>
                        )}
                        {isUp ? (
                          <span className="tile-badge">上传中</span>
                        ) : (
                          !item.synced && (
                            <span className="tile-unsynced" title="尚未同步到 Google Photos">
                              <IconCloudOff size={13} />
                            </span>
                          )
                        )}
                        <div className="tile-caption">{item.name}</div>
                      </div>
                    );
                  })}
                </div>
              )
            ) : (
              /* Sync & Settings View */
              <>

                {/* Auto-sync control card */}
                <div className="tonal-card">
                  <div className="row-between">
                    <div>
                      <div style={{ fontSize: 16, fontWeight: 500 }}>{t.autoSyncTitle}</div>
                      <div style={{ fontSize: 13, color: "var(--ink-secondary)" }}>
                        {t.autoSyncDesc}
                        {autoState.lastRunAt ? ` · ${t.lastCheck}: ${autoState.lastRunAt}` : ""}
                      </div>
                    </div>
                    <div style={{ display: "flex", alignItems: "center", gap: 14 }}>
                      <select
                        className="select-pill"
                        value={config.intervalSec}
                        onChange={(e) => void toggleAutoSync(config.autoSync, Number(e.target.value))}
                      >
                        <option value={15}>{t.every15s}</option>
                        <option value={30}>{t.every30s}</option>
                        <option value={60}>{t.every1m}</option>
                        <option value={300}>{t.every5m}</option>
                      </select>
                      <button
                        className={`m3-switch ${config.autoSync ? "on" : ""}`}
                        onClick={() => void toggleAutoSync(!config.autoSync)}
                        aria-label={t.autoSyncTitle}
                      >
                        <span className="m3-switch-thumb">
                          {config.autoSync && <IconCheck size={14} />}
                        </span>
                      </button>
                    </div>
                  </div>
                  {autoState.lastError && (
                    <div style={{ fontSize: 13, color: "var(--accent-rose)" }}>
                      {autoState.lastError}
                    </div>
                  )}
                </div>

                {/* App preferences, proxy & data migration (hidden in ultra-compact mode) */}
                {!compact && (
                  <div className="tonal-card">
                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>{t.themeTitle}</div>
                        <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>{t.themeDesc}</div>
                      </div>
                      <div className="segmented">
                        <button
                          className={`seg-btn ${theme === "dark" ? "active" : ""}`}
                          onClick={() => setTheme("dark")}
                        >
                          {t.themeDark}
                        </button>
                        <button
                          className={`seg-btn ${theme === "light" ? "active" : ""}`}
                          onClick={() => setTheme("light")}
                        >
                          {t.themeLight}
                        </button>
                      </div>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>{t.langTitle}</div>
                        <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>{t.langDesc}</div>
                      </div>
                      <div className="segmented">
                        <button
                          className={`seg-btn ${lang === "zh" ? "active" : ""}`}
                          onClick={() => setLang("zh")}
                        >
                          中文
                        </button>
                        <button
                          className={`seg-btn ${lang === "en" ? "active" : ""}`}
                          onClick={() => setLang("en")}
                        >
                          English
                        </button>
                      </div>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>{t.autoStartTitle}</div>
                        <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>
                          {t.autoStartDesc}
                        </div>
                      </div>
                      <button
                        className={`m3-switch ${autoStart ? "on" : ""}`}
                        onClick={() => void toggleAutoStart(!autoStart)}
                      >
                        <span className="m3-switch-thumb">{autoStart && <IconCheck size={14} />}</span>
                      </button>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>{t.trayTitle}</div>
                        <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>
                          {t.trayDesc}
                        </div>
                      </div>
                      <button
                        className={`m3-switch ${!config.disableTray ? "on" : ""}`}
                        onClick={() => void toggleTray(!!config.disableTray)}
                      >
                        <span className="m3-switch-thumb">{!config.disableTray && <IconCheck size={14} />}</span>
                      </button>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>{t.proxyTitle}</div>
                        <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>
                          {t.proxyDesc}
                        </div>
                      </div>
                      <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
                        <input
                          className="input-dark"
                          style={{ width: 220 }}
                          placeholder="http://127.0.0.1:7890"
                          value={proxyInput}
                          onChange={(e) => setProxyInput(e.target.value)}
                        />
                        <button className="btn btn-tonal" onClick={() => void saveProxy()}>
                          {t.apply}
                        </button>
                      </div>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>{t.cacheTitle}</div>
                        <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>
                          {cacheStats.files} · {fmtBytes(cacheStats.bytes)}
                        </div>
                      </div>
                      <button
                        className="btn btn-outlined"
                        disabled={cacheStats.files === 0}
                        onClick={() => void clearCache()}
                      >
                        {t.clearCache}
                      </button>
                    </div>

                    <div className="row-between">
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <div style={{ fontWeight: 500 }}>{t.dataDirTitle}</div>
                        <div
                          style={{
                            fontSize: 12,
                            color: "var(--ink-secondary)",
                            overflow: "hidden",
                            textOverflow: "ellipsis",
                            whiteSpace: "nowrap",
                          }}
                          title={status?.stateDir}
                        >
                          {status?.stateDir || "~/.gpix"}
                        </div>
                      </div>
                      <div style={{ display: "flex", gap: 8 }}>
                        <button className="btn btn-text" onClick={() => go()?.OpenStateDir()}>
                          {t.openDir}
                        </button>
                        <button className="btn btn-tonal" onClick={() => void migrateDataDir()}>
                          {t.migrateDir}
                        </button>
                      </div>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>
                          {t.updateTitle} ({status?.version || "dev"})
                        </div>
                        <div style={{ fontSize: 12, color: "var(--ink-secondary)" }}>
                          {updateInfo
                            ? updateInfo.hasUpdate
                              ? `${t.newVersionAvailable} ${updateInfo.latestVersion}${
                                  updateInfo.assetSize ? ` (${fmtBytes(updateInfo.assetSize)})` : ""
                                }`
                              : `${t.upToDate} (${updateInfo.latestVersion})`
                            : t.updateFromGithub}
                        </div>
                      </div>
                      <div style={{ display: "flex", gap: 8 }}>
                        <button
                          className="btn btn-outlined"
                          disabled={updateBusy}
                          onClick={() => void checkUpdate()}
                        >
                          {updateBusy ? t.checking : t.checkUpdate}
                        </button>
                        {updateInfo?.hasUpdate && updateInfo.downloadUrl && (
                          <button
                            className="btn btn-filled"
                            disabled={updateBusy}
                            onClick={() => void applyUpdate()}
                          >
                            {t.updateNow}
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                )}

                {/* Synced vs Pending detailed list */}
                <div className="row-between">
                  <div className="segmented">
                    <button
                      className={`seg-btn ${filter === "pending" ? "active" : ""}`}
                      onClick={() => setFilter("pending")}
                    >
                      {t.filterPending} ({totals.pending})
                    </button>
                    <button
                      className={`seg-btn ${filter === "synced" ? "active" : ""}`}
                      onClick={() => setFilter("synced")}
                    >
                      {t.filterSynced} ({totals.synced})
                    </button>
                    <button
                      className={`seg-btn ${filter === "all" ? "active" : ""}`}
                      onClick={() => setFilter("all")}
                    >
                      {t.filterAll} ({totals.total})
                    </button>
                  </div>
                  <span style={{ fontSize: 12, color: "var(--ink-secondary)" }}>
                    {t.pendingVolume}{fmtBytes(totals.pendingBytes)}
                  </span>
                </div>

                {visibleItems.length === 0 ? (
                  <div className="empty-state">
                    <IconCheck size={36} />
                    <div>{filter === "pending" ? t.allDoneMsg : t.noRecords}</div>
                  </div>
                ) : (
                  <div className="list-card">
                    {visibleItems.map((item) => {
                      const isUp = !!uploadingPaths[item.path];
                      return (
                        <div key={item.path} className="list-row">
                          <div className="list-row-main">
                            <div className="list-row-title">{item.name}</div>
                            <div className="list-row-sub">
                              {item.albumName} · {fmtBytes(item.size)} · {item.path}
                            </div>
                          </div>
                          {isUp ? (
                            <span className="chip info">{t.statusUploading}</span>
                          ) : item.synced ? (
                            <span className="chip ok">
                              <IconCheck size={13} /> {t.statusSynced} {item.uploadedAt || ""}
                            </span>
                          ) : (
                            <span className="chip warn">{t.statusPending}</span>
                          )}
                        </div>
                      );
                    })}
                  </div>
                )}
              </>
            )}
          </div>
        </main>
      </div>

      {/* Minimal Bottom Status Bar */}
      <footer className="statusbar">
        <div className="status-left">
          <span className="status-item">
            <span className={`dot ${autoState.running ? "syncing" : config.autoSync ? "active" : ""}`} />
            {autoState.running
              ? `${t.syncing}${autoState.currentFolder ? ` · ${autoState.currentFolder}` : ""}`
              : config.autoSync
                ? `${t.autoSyncTitle} · ${config.intervalSec}s`
                : t.paused}
          </span>
          {autoState.lastRunAt && (
            <span className="status-item">
              {t.lastCheck} {autoState.lastRunAt}
            </span>
          )}
        </div>
        <div className="status-right">
          {!compact && (
            <>
              <span className="status-item">
                {t.statusSynced} {totals.synced}
              </span>
              <span className="status-item">
                {t.statusPending} {totals.pending}
              </span>
            </>
          )}
          <span className="status-item">{status?.version || "dev"}</span>
        </div>
      </footer>

      {/* Add Folder M3 Dialog */}
      {addOpen && (
        <div className="backdrop" onClick={() => setAddOpen(false)}>
          <div className="dialog" onClick={(e) => e.stopPropagation()}>
            <div className="dialog-head">
              <h2>添加相册目录</h2>
              <button className="icon-btn" onClick={() => setAddOpen(false)}>
                <IconClose size={18} />
              </button>
            </div>
            <div className="field">
              <label>本地目录</label>
              <input className="input" value={newPath} readOnly />
            </div>
            <div className="field">
              <label>同步到 Google Photos 相册名</label>
              <input
                className="input"
                value={newAlbumName}
                onChange={(e) => setNewAlbumName(e.target.value)}
                placeholder="默认使用目录名"
              />
            </div>
            <label style={{ display: "flex", alignItems: "center", gap: 10, fontSize: 14, cursor: "pointer" }}>
              <input
                type="checkbox"
                checked={newRecursive}
                onChange={(e) => setNewRecursive(e.target.checked)}
              />
              包含子目录中的照片和视频
            </label>
            <div style={{ display: "flex", justifyContent: "flex-end", gap: 8, marginTop: 8 }}>
              <button className="btn btn-text" onClick={() => setAddOpen(false)}>
                取消
              </button>
              <button className="btn btn-filled" onClick={() => void confirmAddFolder()}>
                添加并同步
              </button>
            </div>
          </div>
        </div>
      )}

      {/* Fullscreen Lightbox Preview */}
      {activeLightbox && lightboxIdx !== null && (
        <div className="lightbox" onClick={() => setLightboxIdx(null)}>
          <div className="lightbox-top" onClick={(e) => e.stopPropagation()}>
            <div style={{ fontWeight: 500, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
              {activeLightbox.name}
            </div>
            <div className="lightbox-actions">
              <button
                className="icon-btn"
                onClick={() => void toggleIgnoreLocal(activeLightbox.path, !activeLightbox.ignored)}
                title={activeLightbox.ignored ? "恢复自动上传" : "标记为不上传"}
              >
                <IconCloudOff size={18} />
              </button>
              <button className="icon-btn" onClick={() => setLightboxIdx(null)} title="关闭">
                <IconClose size={20} />
              </button>
            </div>
          </div>
          <div className="lightbox-stage" onClick={(e) => e.stopPropagation()}>
            {lightboxIdx > 0 && (
              <button
                className="lb-nav prev"
                onClick={() => setLightboxIdx(lightboxIdx - 1)}
                title="上一张"
              >
                <IconChevronLeft size={24} />
              </button>
            )}
            {activeLightbox.isVideo ? (
              <video src={mediaUrl(activeLightbox.path)} controls autoPlay />
            ) : (
              <img src={mediaUrl(activeLightbox.path)} alt={activeLightbox.name} />
            )}
            {lightboxIdx < visibleItems.length - 1 && (
              <button
                className="lb-nav next"
                onClick={() => setLightboxIdx(lightboxIdx + 1)}
                title="下一张"
              >
                <IconChevronRight size={24} />
              </button>
            )}
          </div>
          <div className="lightbox-foot" onClick={(e) => e.stopPropagation()}>
            <span>
              相册：{activeLightbox.albumName} · {fmtBytes(activeLightbox.size)} · 修改于 {activeLightbox.modified}
            </span>
            <span style={{ opacity: 0.75 }}>
              {activeLightbox.ignored ? "已忽略（不上传）" : activeLightbox.synced ? "已同步" : "尚未同步"}
            </span>
          </div>
        </div>
      )}

      {activeCloudLightbox && cloudLightboxIdx !== null && (
        <div
          className="lightbox"
          onClick={() => setCloudLightboxIdx(null)}
        >
          <div className="lightbox-top" onClick={(e) => e.stopPropagation()}>
            <div style={{ fontWeight: 500, overflow: "hidden", textOverflow: "ellipsis", whiteSpace: "nowrap" }}>
              {activeCloudLightbox.filename}
            </div>
            <div className="lightbox-actions">
              <button
                className="icon-btn"
                disabled={cloudBusy}
                onClick={() =>
                  void openOriginal(activeCloudLightbox.mediaKey, activeCloudLightbox.sizeBytes)
                }
                title="下载原图/原视频"
              >
                <IconDownload size={19} />
              </button>
              <button
                className="icon-btn danger"
                disabled={cloudBusy}
                onClick={() =>
                  void trashCloudItem(activeCloudLightbox.mediaKey, activeCloudLightbox.dedupKey)
                }
                title="移入云端回收站（并标记本地不上传）"
              >
                <IconTrash size={19} />
              </button>
              <button
                className="icon-btn"
                onClick={() => setCloudLightboxIdx(null)}
                title="关闭"
              >
                <IconClose size={20} />
              </button>
            </div>
          </div>
          <div className="lightbox-stage" onClick={(e) => e.stopPropagation()}>
            {cloudLightboxIdx > 0 && (
              <button
                className="lb-nav prev"
                onClick={() => setCloudLightboxIdx(cloudLightboxIdx - 1)}
                title="上一张"
              >
                <IconChevronLeft size={24} />
              </button>
            )}
            {activeCloudLightbox.isVideo ? (
              <video
                ref={cloudVideoRef}
                key={activeCloudLightbox.mediaKey}
                poster={cloudMediaUrl(activeCloudLightbox.mediaKey, "thumbs")}
                controls
                autoPlay
                playsInline
              />
            ) : (
              <img
                src={cloudMediaUrl(activeCloudLightbox.mediaKey, "original")}
                onError={(e) => {
                  const img = e.currentTarget;
                  if (!img.dataset.fallback) {
                    img.dataset.fallback = "1";
                    img.src = cloudMediaUrl(activeCloudLightbox.mediaKey, "preview");
                  }
                }}
                alt={activeCloudLightbox.filename}
              />
            )}
            {cloudLightboxIdx < cloudPagedItems.length - 1 && (
              <button
                className="lb-nav next"
                onClick={() => setCloudLightboxIdx(cloudLightboxIdx + 1)}
                title="下一张"
              >
                <IconChevronRight size={24} />
              </button>
            )}
          </div>
          <div className="lightbox-foot" onClick={(e) => e.stopPropagation()}>
            <span>
              {fmtBytes(activeCloudLightbox.sizeBytes)}
              {activeCloudLightbox.utcTimestamp ? ` · ${fmtDateMs(activeCloudLightbox.utcTimestamp)}` : ""}
            </span>
            <span style={{ opacity: 0.7 }}>ESC 关闭 · ← / → 切换</span>
          </div>
        </div>
      )}

      <LoginDialog
        open={loginOpen}
        onClose={() => setLoginOpen(false)}
        onDone={() => {
          setLoginOpen(false);
          void refreshAll();
        }}
        notify={notify}
      />

      {snack && <div className={`snackbar ${snack.error ? "error" : ""}`}>{snack.text}</div>}
    </div>
  );
}
