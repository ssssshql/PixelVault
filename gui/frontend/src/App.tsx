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
  IconPhoto,
  IconPlay,
  IconPlus,
  IconRefresh,
  IconSync,
  IconTrash,
} from "./icons";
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
    <div className="segmented" role="group" aria-label="视图布局">
      <button
        className={`seg-btn ${layout === "grid" ? "active" : ""}`}
        onClick={() => changeLayout("grid")}
      >
        网格
      </button>
      <button
        className={`seg-btn ${layout === "masonry" ? "active" : ""}`}
        onClick={() => changeLayout("masonry")}
      >
        瀑布流
      </button>
      <button
        className={`seg-btn ${layout === "timeline" ? "active" : ""}`}
        onClick={() => changeLayout("timeline")}
      >
        时间线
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
      {/* Top App Bar */}
      <header className="topbar">
        <div className="topbar-left">
          <div className="brand">
            <IconGpixLogo size={28} />
            <span>PixelVault</span>
          </div>
          {!compact && (
            <div
              className={`sync-pill ${
                autoState.running ? "syncing" : config.autoSync ? "active" : ""
              }`}
            >
              <span className={`dot ${autoState.running ? "pulse" : ""}`} />
              {autoState.running
                ? `正在同步${autoState.currentFolder ? ` · ${autoState.currentFolder}` : "…"}`
                : config.autoSync
                  ? `自动同步 · 每 ${config.intervalSec} 秒`
                  : "自动同步已暂停"}
            </div>
          )}
        </div>

        <div className="topbar-right">
          <div className="menu-wrap">
            <button
              className="account-pill"
              onClick={() => (signedIn ? setMenuOpen((v) => !v) : setLoginOpen(true))}
              title={signedIn ? status?.email : "点击登录 Google 账号"}
            >
              <span className={`avatar ${signedIn ? "" : "guest"}`}>
                {signedIn && status?.avatarUrl ? (
                  <img src={status.avatarUrl} alt={status.email} referrerPolicy="no-referrer" />
                ) : (
                  emailInitial
                )}
              </span>
              {!compact && <span>{signedIn ? status?.email : "未登录 · 点击登录"}</span>}
              {signedIn && (
                <span className={`status-dot ${status?.bearerOK ? "ok" : "bad"}`} />
              )}
            </button>

            {menuOpen && signedIn && (
              <div className="menu-popover">
                <div className="menu-info">
                  <div><strong>账号：</strong>{status?.email}</div>
                  <div>
                    <strong>凭据：</strong>
                    {status?.bearerOK ? "Bearer 正常" : `失效 (${status?.bearerError || "需重新登录"})`}
                  </div>
                  <div><strong>设备：</strong>{status?.deviceModel} ({status?.deviceBuild})</div>
                </div>
                <button
                  className="menu-btn"
                  onClick={() => {
                    setMenuOpen(false);
                    setLoginOpen(true);
                  }}
                >
                  <IconKey size={16} /> 重新登录 / 更换账号
                </button>
                <button
                  className="menu-btn"
                  onClick={() => {
                    setMenuOpen(false);
                    go()?.OpenStateDir();
                  }}
                >
                  <IconExternal size={16} /> 打开配置与账本目录
                </button>
                <button className="menu-btn danger" onClick={doLogout}>
                  <IconLogout size={16} /> 退出登录
                </button>
                <button
                  className="menu-btn danger"
                  onClick={() => {
                    setMenuOpen(false);
                    void go()?.QuitApp();
                  }}
                >
                  <IconClose size={16} /> 彻底退出软件
                </button>
              </div>
            )}
          </div>

          <button
            className="win-btn"
            onClick={toggleCompact}
            title={compact ? "恢复完整窗口" : "小巧模式"}
            style={compact ? { color: "var(--md-primary)", background: "var(--md-primary-container)" } : undefined}
          >
            <IconCompact size={16} />
          </button>
          <button className="win-btn" onClick={() => window.runtime?.WindowMinimise?.()} title="最小化">
            <IconMinimize size={16} />
          </button>
          {!compact && (
            <button className="win-btn" onClick={() => window.runtime?.WindowToggleMaximise?.()} title="最大化">
              <IconMaximize size={16} />
            </button>
          )}
          <button
            className="win-btn close"
            onClick={() => window.runtime?.Quit?.()}
            title={config.disableTray ? "关闭" : "隐藏到系统托盘"}
          >
            <IconClose size={16} />
          </button>
        </div>
      </header>

      {/* Main Workspace: M3 Navigation Rail + Rounded Content Canvas */}
      <div className="workspace" style={compact ? { padding: "0 8px 8px" } : undefined}>
        {!compact && (
          <aside className="rail" aria-label="主导航">
          <div className="rail-items">
            <button
              className={`rail-item ${page === "albums" ? "active" : ""}`}
              onClick={() => setPage("albums")}
            >
              <span className="rail-pill">
                <IconPhoto size={20} />
              </span>
              <span>相册</span>
            </button>

            <button
              className={`rail-item ${page === "sync" ? "active" : ""}`}
              onClick={() => setPage("sync")}
            >
              <span className="rail-pill">
                <IconSync size={20} />
                {totals.pending > 0 && (
                  <span className="rail-badge">{totals.pending > 99 ? "99+" : totals.pending}</span>
                )}
              </span>
              <span>同步</span>
            </button>
          </div>
        </aside>
        )}

        <main className="canvas">
          <div className="canvas-scroll">
            {!signedIn && (
              <div className="tonal-card" style={{ background: "var(--md-warn-container)" }}>
                <div className="row-between">
                  <div>
                    <div style={{ fontWeight: 600, color: "var(--md-warn)" }}>尚未登录 Google 账号</div>
                    <div style={{ fontSize: 13, color: "var(--md-on-surface-variant)" }}>
                      登录后即可自动将本地相册目录增量同步到 Google Photos。
                    </div>
                  </div>
                  <button className="btn btn-filled" onClick={() => setLoginOpen(true)}>
                    立即登录
                  </button>
                </div>
              </div>
            )}

            {page === "albums" ? (
              <>
                <div className="page-head">
                  <div>
                    <h1 className="page-title">相册预览</h1>
                    <p className="page-sub">
                      {albumSource === "local"
                        ? `共 ${albums.length} 个本地目录 · 已同步 ${totals.synced} 项 · 未同步 ${totals.pending} 项`
                        : `云端共 ${cloudLib.items.length} 项媒体 · ${cloudLib.albums.length} 个相册${
                            cloudLib.updatedAt ? ` · 更新于 ${cloudLib.updatedAt}` : ""
                          }`}
                    </p>
                  </div>
                  <div style={{ display: "flex", gap: 10, alignItems: "center", flexWrap: "wrap" }}>
                    <div className="segmented" role="group" aria-label="相册来源">
                      <button
                        className={`seg-btn ${albumSource === "local" ? "active" : ""}`}
                        onClick={() => setAlbumSource("local")}
                      >
                        {albumSource === "local" && <IconCheck size={14} />}
                        本地目录
                      </button>
                      <button
                        className={`seg-btn ${albumSource === "cloud" ? "active" : ""}`}
                        onClick={() => {
                          setAlbumSource("cloud");
                          if (signedIn && !cloudLib.hasSyncToken && cloudLib.items.length === 0) {
                            void refreshCloud();
                          }
                        }}
                      >
                        {albumSource === "cloud" && <IconCheck size={14} />}
                        云端相册
                      </button>
                    </div>

                    {albumSource === "local" ? (
                      <>
                        <button className="btn btn-tonal" onClick={() => void refreshAll()}>
                          <IconRefresh size={16} /> 刷新
                        </button>
                        <button className="btn btn-filled" onClick={openAddDialog}>
                          <IconPlus size={16} /> 添加目录
                        </button>
                      </>
                    ) : (
                      <button
                        className="btn btn-filled"
                        disabled={!signedIn || cloudLoading}
                        onClick={() => void refreshCloud()}
                      >
                        <IconRefresh size={16} />
                        {cloudLoading ? "增量同步中…" : "增量刷新云端"}
                      </button>
                    )}
                  </div>
                </div>

                {albumSource === "cloud" ? (
                  cloudLib.items.length === 0 && cloudLib.albums.length === 0 ? (
                    <div className="empty-state">
                      <IconPhoto size={40} />
                      <div style={{ fontSize: 16, fontWeight: 500, color: "var(--md-on-surface)" }}>
                        {cloudLoading ? "正在从 Google Photos 同步云端库…" : "暂无云端相册缓存"}
                      </div>
                      <div>
                        首次拉取会建立本地索引缓存，之后仅增量同步变更；缩略图按需下载并缓存到本地磁盘，不会重复拉取原图。
                      </div>
                      {!cloudLoading && (
                        <button
                          className="btn btn-filled"
                          disabled={!signedIn}
                          onClick={() => void refreshCloud()}
                        >
                          <IconRefresh size={16} /> 立即拉取云端库
                        </button>
                      )}
                    </div>
                  ) : (
                    <>
                      {cloudLib.albums.length > 0 && (
                        <div className="album-strip">
                          <div
                            className={`album-card ${selectedCloudAlbum === "__all__" ? "selected" : ""}`}
                            onClick={() => {
                              setSelectedCloudAlbum("__all__");
                              setCloudLimit(120);
                            }}
                          >
                            <div className="album-card-top">
                              <div className="album-name">全部云端媒体</div>
                              <span className="chip info">{cloudLib.items.length} 项</span>
                            </div>
                            <div className="album-path">包含其他设备同步到 Google Photos 的照片</div>
                          </div>

                          {cloudLib.albums.map((ca) => (
                            <div
                              key={ca.key}
                              className={`album-card ${selectedCloudAlbum === ca.key ? "selected" : ""}`}
                              onClick={() => {
                                setSelectedCloudAlbum(ca.key);
                                setCloudLimit(120);
                              }}
                            >
                              <div className="album-card-top">
                                <div className="album-name" title={ca.title}>
                                  {ca.title}
                                </div>
                                <span className="chip info">{ca.totalItems} 项</span>
                              </div>
                              <div className="album-path">云端相册</div>
                            </div>
                          ))}
                        </div>
                      )}

                      <div className="toolbar">
                        <span style={{ fontSize: 13, color: "var(--md-on-surface-variant)" }}>
                          共 {cloudVisibleItems.length} 项云端媒体
                        </span>
                        {renderLayoutSwitch()}
                      </div>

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
                                        <IconPlay size={12} />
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
                                  <IconPlay size={12} />
                                </span>
                              )}
                              <div className="tile-caption">{item.filename}</div>
                            </div>
                          ))}
                        </div>
                      )}

                      {cloudVisibleItems.length > cloudLimit && (
                        <div style={{ display: "flex", justifyContent: "center", paddingTop: 8 }}>
                          <button
                            className="btn btn-tonal"
                            onClick={() => setCloudLimit((n) => n + 120)}
                          >
                            加载更多 ({cloudVisibleItems.length - cloudLimit} 项)
                          </button>
                        </div>
                      )}
                    </>
                  )
                ) : albums.length === 0 ? (
                  <div className="empty-state">
                    <IconFolder size={40} />
                    <div style={{ fontSize: 16, fontWeight: 500, color: "var(--md-on-surface)" }}>
                      还没有添加任何相册目录
                    </div>
                    <div>点击左上角「+」或右上角「添加目录」，可同时管理多个本地相册文件夹。</div>
                    <button className="btn btn-filled" onClick={openAddDialog}>
                      <IconPlus size={16} /> 选择第一个目录
                    </button>
                  </div>
                ) : (
                  <>
                    {/* Multi-directory album cards */}
                    <div className="album-strip">
                      <div
                        className={`album-card ${selectedAlbumPath === "__all__" ? "selected" : ""}`}
                        onClick={() => setSelectedAlbumPath("__all__")}
                      >
                        <div className="album-card-top">
                          <div className="album-name">全部相册</div>
                          <span className="chip info">{totals.total} 项</span>
                        </div>
                        <div className="album-path">汇总所有已监控的本地目录</div>
                        <div className="album-progress-track">
                          <div
                            className="album-progress-fill"
                            style={{
                              width: `${totals.total ? Math.round((totals.synced / totals.total) * 100) : 0}%`,
                            }}
                          />
                        </div>
                        <div className="album-meta">
                          <span>已同步 {totals.synced}</span>
                          <span>未同步 {totals.pending}</span>
                        </div>
                      </div>

                      {albums.map((a) => {
                        const pct = a.totalCount ? Math.round((a.syncedCount / a.totalCount) * 100) : 0;
                        return (
                          <div
                            key={a.path}
                            className={`album-card ${selectedAlbumPath === a.path ? "selected" : ""}`}
                            onClick={() => setSelectedAlbumPath(a.path)}
                          >
                            <div className="album-card-top">
                              <div className="album-name" title={a.albumName}>
                                {a.albumName}
                              </div>
                              <div
                                style={{ display: "flex", alignItems: "center", gap: 4 }}
                                onClick={(e) => e.stopPropagation()}
                              >
                                <button
                                  className={`m3-switch ${a.enabled ? "on" : ""}`}
                                  style={{ transform: "scale(0.75)", transformOrigin: "right center" }}
                                  onClick={() => void toggleFolder(a.path, !a.enabled)}
                                  title={a.enabled ? "已开启自动同步" : "已暂停自动同步"}
                                >
                                  <span className="m3-switch-thumb" />
                                </button>
                                <button
                                  className="icon-btn danger"
                                  onClick={() => void removeFolder(a.path, a.albumName)}
                                  title="移除此目录"
                                >
                                  <IconTrash size={15} />
                                </button>
                              </div>
                            </div>
                            <div className="album-path" title={a.path}>
                              {a.path}
                            </div>
                            <div className="album-progress-track">
                              <div className="album-progress-fill" style={{ width: `${pct}%` }} />
                            </div>
                            <div className="album-meta">
                              <span>{a.error ? "目录不可访问" : `已同步 ${a.syncedCount} / ${a.totalCount}`}</span>
                              <span>{a.pendingCount > 0 ? `待传 ${a.pendingCount}` : "已全部同步"}</span>
                            </div>
                          </div>
                        );
                      })}
                    </div>

                    {/* Filter Segmented Button */}
                    <div className="toolbar">
                      <div className="segmented" role="group" aria-label="同步状态筛选">
                        <button
                          className={`seg-btn ${filter === "all" ? "active" : ""}`}
                          onClick={() => setFilter("all")}
                        >
                          {filter === "all" && <IconCheck size={14} />}
                          全部 ({visibleItems.length})
                        </button>
                        <button
                          className={`seg-btn ${filter === "pending" ? "active" : ""}`}
                          onClick={() => setFilter("pending")}
                        >
                          {filter === "pending" && <IconCheck size={14} />}
                          未同步
                        </button>
                        <button
                          className={`seg-btn ${filter === "synced" ? "active" : ""}`}
                          onClick={() => setFilter("synced")}
                        >
                          {filter === "synced" && <IconCheck size={14} />}
                          已同步
                        </button>
                      </div>

                      <div style={{ display: "flex", gap: 8, alignItems: "center", flexWrap: "wrap" }}>
                        {renderLayoutSwitch()}
                        {totals.pending > 0 && (
                          <button
                            className="btn btn-tonal"
                            disabled={!signedIn || autoState.running}
                            onClick={() => void syncNow()}
                          >
                            <IconSync size={16} /> 立即同步 ({totals.pending})
                          </button>
                        )}
                      </div>
                    </div>

                    {/* Photo Grid / Masonry / Timeline */}
                    {visibleItems.length === 0 ? (
                      <div className="empty-state">
                        <IconPhoto size={36} />
                        <div>当前筛选条件下没有媒体文件</div>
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
                                        <IconPlay size={12} />
                                      </span>
                                    )}
                                    {isUp ? (
                                      <span className="tile-badge uploading">上传中</span>
                                    ) : (
                                      !item.synced && (
                                        <span className="tile-unsynced" title="尚未同步到 Google Photos">
                                          <IconCloudOff size={14} />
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
                                  <IconPlay size={12} />
                                </span>
                              )}

                              {isUp ? (
                                <span className="tile-badge uploading">上传中</span>
                              ) : (
                                !item.synced && (
                                  <span className="tile-unsynced" title="尚未同步到 Google Photos">
                                    <IconCloudOff size={14} />
                                  </span>
                                )
                              )}

                              <div className="tile-caption">{item.name}</div>
                            </div>
                          );
                        })}
                      </div>
                    )}
                  </>
                )}
              </>
            ) : (
              /* Sync Management View */
              <>
                <div className="page-head">
                  <div>
                    <h1 className="page-title">自动同步与状态</h1>
                    <p className="page-sub">
                      后台自动扫描已添加的相册目录，增量上传新照片与视频
                    </p>
                  </div>
                  <button
                    className="btn btn-filled"
                    disabled={!signedIn || autoState.running || albums.length === 0}
                    onClick={() => void syncNow()}
                  >
                    <IconSync size={16} /> {autoState.running ? "正在同步…" : "立即同步全部"}
                  </button>
                </div>

                {/* Auto-sync control card */}
                <div className="tonal-card">
                  <div className="row-between">
                    <div>
                      <div style={{ fontSize: 16, fontWeight: 500 }}>自动同步</div>
                      <div style={{ fontSize: 13, color: "var(--md-on-surface-variant)" }}>
                        开启后将按设定间隔自动检查所有启用目录并上传未同步内容
                        {autoState.lastRunAt ? ` · 上次检查：${autoState.lastRunAt}` : ""}
                      </div>
                    </div>
                    <div style={{ display: "flex", alignItems: "center", gap: 14 }}>
                      <select
                        className="select-pill"
                        value={config.intervalSec}
                        onChange={(e) => void toggleAutoSync(config.autoSync, Number(e.target.value))}
                      >
                        <option value={15}>每 15 秒</option>
                        <option value={30}>每 30 秒</option>
                        <option value={60}>每 1 分钟</option>
                        <option value={300}>每 5 分钟</option>
                      </select>
                      <button
                        className={`m3-switch ${config.autoSync ? "on" : ""}`}
                        onClick={() => void toggleAutoSync(!config.autoSync)}
                        aria-label="切换自动同步"
                      >
                        <span className="m3-switch-thumb">
                          {config.autoSync && <IconCheck size={14} />}
                        </span>
                      </button>
                    </div>
                  </div>
                  {autoState.lastError && (
                    <div style={{ fontSize: 13, color: "var(--md-error)" }}>
                      最近错误：{autoState.lastError}
                    </div>
                  )}
                </div>

                {/* App preferences, proxy & data migration (hidden in ultra-compact mode) */}
                {!compact && (
                  <div className="tonal-card" style={{ background: "var(--md-surface-container-low)" }}>
                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>开机自动启动</div>
                        <div style={{ fontSize: 12, color: "var(--md-on-surface-variant)" }}>
                          登录 Windows 时自动在后台静默启动（缩进系统托盘）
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
                        <div style={{ fontWeight: 500 }}>关闭窗口时最小化到状态栏</div>
                        <div style={{ fontSize: 12, color: "var(--md-on-surface-variant)" }}>
                          隐藏到右下角系统托盘继续自动同步，右键托盘图标可彻底退出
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
                        <div style={{ fontWeight: 500 }}>网络代理</div>
                        <div style={{ fontSize: 12, color: "var(--md-on-surface-variant)" }}>
                          支持 http:// 或 socks5:// 代理地址，留空则跟随系统环境
                        </div>
                      </div>
                      <div style={{ display: "flex", gap: 8, alignItems: "center" }}>
                        <input
                          className="input"
                          style={{ height: 36, width: 220 }}
                          placeholder="如 http://127.0.0.1:7890"
                          value={proxyInput}
                          onChange={(e) => setProxyInput(e.target.value)}
                        />
                        <button className="btn btn-tonal" style={{ height: 36 }} onClick={() => void saveProxy()}>
                          应用
                        </button>
                      </div>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>云端缩略图缓存</div>
                        <div style={{ fontSize: 12, color: "var(--md-on-surface-variant)" }}>
                          当前已缓存 {cacheStats.files} 个文件 · 占用 {fmtBytes(cacheStats.bytes)}
                        </div>
                      </div>
                      <button
                        className="btn btn-outlined"
                        style={{ height: 36 }}
                        disabled={cacheStats.files === 0}
                        onClick={() => void clearCache()}
                      >
                        清理缓存
                      </button>
                    </div>

                    <div className="row-between">
                      <div style={{ minWidth: 0, flex: 1 }}>
                        <div style={{ fontWeight: 500 }}>数据存储目录（可自定义迁移）</div>
                        <div
                          style={{
                            fontSize: 12,
                            color: "var(--md-on-surface-variant)",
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
                          打开目录
                        </button>
                        <button className="btn btn-tonal" style={{ height: 36 }} onClick={() => void migrateDataDir()}>
                          更改并迁移
                        </button>
                      </div>
                    </div>

                    <div className="row-between">
                      <div>
                        <div style={{ fontWeight: 500 }}>
                          版本与在线更新（当前 {status?.version || "dev"}）
                        </div>
                        <div style={{ fontSize: 12, color: "var(--md-on-surface-variant)" }}>
                          {updateInfo
                            ? updateInfo.hasUpdate
                              ? `发现新版本 ${updateInfo.latestVersion}${
                                  updateInfo.assetSize ? ` (${fmtBytes(updateInfo.assetSize)})` : ""
                                }`
                              : `已是最新版本 (${updateInfo.latestVersion})`
                            : "从 GitHub Releases 检查并自动替换升级"}
                        </div>
                      </div>
                      <div style={{ display: "flex", gap: 8 }}>
                        <button
                          className="btn btn-outlined"
                          style={{ height: 36 }}
                          disabled={updateBusy}
                          onClick={() => void checkUpdate()}
                        >
                          {updateBusy ? "检查中…" : "检查更新"}
                        </button>
                        {updateInfo?.hasUpdate && updateInfo.downloadUrl && (
                          <button
                            className="btn btn-filled"
                            style={{ height: 36 }}
                            disabled={updateBusy}
                            onClick={() => void applyUpdate()}
                          >
                            立即更新并重启
                          </button>
                        )}
                      </div>
                    </div>
                  </div>
                )}

                {/* Synced vs Pending detailed list */}
                <div className="toolbar">
                  <div className="segmented">
                    <button
                      className={`seg-btn ${filter === "pending" ? "active" : ""}`}
                      onClick={() => setFilter("pending")}
                    >
                      {filter === "pending" && <IconCheck size={14} />}
                      未同步 ({totals.pending})
                    </button>
                    <button
                      className={`seg-btn ${filter === "synced" ? "active" : ""}`}
                      onClick={() => setFilter("synced")}
                    >
                      {filter === "synced" && <IconCheck size={14} />}
                      已同步 ({totals.synced})
                    </button>
                    <button
                      className={`seg-btn ${filter === "all" ? "active" : ""}`}
                      onClick={() => setFilter("all")}
                    >
                      {filter === "all" && <IconCheck size={14} />}
                      全部 ({totals.total})
                    </button>
                  </div>
                  <span style={{ fontSize: 13, color: "var(--md-on-surface-variant)" }}>
                    待传体积：{fmtBytes(totals.pendingBytes)}
                  </span>
                </div>

                {visibleItems.length === 0 ? (
                  <div className="empty-state">
                    <IconCheck size={36} />
                    <div>{filter === "pending" ? "太棒了，所有目录均已同步完成" : "暂无记录"}</div>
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
                              相册：{item.albumName} · {fmtBytes(item.size)} · {item.path}
                            </div>
                          </div>
                          {isUp ? (
                            <span className="chip info">正在上传</span>
                          ) : item.synced ? (
                            <span className="chip ok">
                              <IconCheck size={13} /> 已同步 {item.uploadedAt || ""}
                            </span>
                          ) : (
                            <span className="chip warn">未同步</span>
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
