// Bindings exposed by Wails. Wails injects window.go before the app mounts.

export interface Status {
  stateDir: string;
  signedIn: boolean;
  email: string;
  avatarUrl?: string;
  androidId: string;
  deviceModel: string;
  deviceBuild: string;
  bearerOK: boolean;
  bearerError: string;
  uploaded: number;
  version: string;
  lastSyncedAt?: string;
}

export interface SyncFolder {
  path: string;
  albumName: string;
  recursive: boolean;
  enabled: boolean;
  addedAt: string;
}

export interface SyncConfig {
  autoSync: boolean;
  intervalSec: number;
  disableTray?: boolean;
  proxy?: string;
  ignoredPaths?: string[];
  folders: SyncFolder[];
}

export interface CacheStats {
  files: number;
  bytes: number;
}

export interface UpdateInfo {
  repo: string;
  currentVersion: string;
  latestVersion: string;
  hasUpdate: boolean;
  releaseNotes?: string;
  downloadUrl?: string;
  assetName?: string;
  assetSize?: number;
  htmlUrl?: string;
}

export interface AutoSyncState {
  enabled: boolean;
  intervalSec: number;
  running: boolean;
  currentFolder?: string;
  lastRunAt?: string;
  lastError?: string;
}

export interface AlbumMediaItem {
  path: string;
  name: string;
  size: number;
  isVideo: boolean;
  modified: string;
  synced: boolean;
  ignored?: boolean;
  albumKey?: string;
  uploadedAt?: string;
}

export interface AlbumView {
  path: string;
  albumName: string;
  recursive: boolean;
  enabled: boolean;
  totalCount: number;
  syncedCount: number;
  pendingCount: number;
  pendingBytes: number;
  error?: string;
  files: AlbumMediaItem[];
}

export interface CloudAlbum {
  key: string;
  title: string;
  coverMediaKey?: string;
  totalItems: number;
}

export interface CloudMediaItem {
  mediaKey: string;
  dedupKey?: string;
  filename: string;
  collectionId?: string;
  sizeBytes: number;
  utcTimestamp: number;
  isVideo: boolean;
  width?: number;
  height?: number;
}

export interface CloudLibraryView {
  hasSyncToken: boolean;
  updatedAt?: string;
  albums: CloudAlbum[];
  items: CloudMediaItem[];
}

export interface PreviewRow {
  path: string;
  name: string;
  size: number;
  skipped: boolean;
  skipWhy?: string;
  isVideo: boolean;
  modified: string;
}

export interface Preview {
  root: string;
  album: string;
  files: PreviewRow[] | null;
  pending: number;
  skipped: number;
  bytes: number;
}

export interface SyncOptions {
  root: string;
  recursive: boolean;
  albumName: string;
  dryRun: boolean;
  force: boolean;
}

export interface LedgerRow {
  path: string;
  size: number;
  parts: number;
  albumKey: string;
  uploaded: string;
}

interface GoApp {
  Status(): Promise<Status>;
  CachedStatus(): Promise<Status>;
  Login(token: string): Promise<Status>;
  LoginWithBrowser(): Promise<void>;
  Logout(): Promise<void>;
  Preview(root: string, recursive: boolean): Promise<Preview>;
  StartSync(opts: SyncOptions): Promise<void>;
  Records(): Promise<LedgerRow[]>;
  StateDir(): string;
  PickFolder(): Promise<string>;
  OpenStateDir(): void;
  GetConfig(): Promise<SyncConfig>;
  SetAutoSync(enabled: boolean, intervalSec: number): Promise<SyncConfig>;
  AddFolder(path: string, recursive: boolean, albumName: string): Promise<SyncConfig>;
  RemoveFolder(path: string): Promise<SyncConfig>;
  ToggleFolder(path: string, enabled: boolean): Promise<SyncConfig>;
  AlbumsOverview(): Promise<AlbumView[]>;
  AutoSyncState(): Promise<AutoSyncState>;
  SyncNow(): Promise<void>;
  CloudLibrary(): Promise<CloudLibraryView>;
  RefreshCloudLibrary(): Promise<CloudLibraryView>;
  TrashCloudMedia(mediaKey: string, dedupKey: string): Promise<void>;
  IgnoreLocalPath(path: string, ignored: boolean): Promise<SyncConfig>;
  CloudOriginalURL(mediaKey: string, sizeBytes: number): Promise<string>;
  OpenVideoStream(mediaKey: string, sizeBytes: number): Promise<string>;
  CloseVideoStream(url: string): Promise<void>;
  VideoStreamBytes(url: string): Promise<number>;
  SetDisableTray(disable: boolean): Promise<SyncConfig>;
  SetProxy(proxy: string): Promise<SyncConfig>;
  CacheStats(): Promise<CacheStats>;
  ClearCache(): Promise<void>;
  GetAutoStart(): Promise<boolean>;
  SetAutoStart(enabled: boolean): Promise<void>;
  SetCompactMode(compact: boolean): void;
  QuitApp(): Promise<void>;
  MigrateStateDir(newDir: string, copyExisting: boolean): Promise<void>;
  CheckUpdate(): Promise<UpdateInfo>;
  ApplyUpdate(downloadUrl: string): Promise<void>;
}

declare global {
  interface Window {
    go?: { main?: { App?: GoApp } };
    runtime?: {
      EventsOn(name: string, cb: (data: unknown) => void): () => void;
      WindowMinimise?(): void;
      WindowToggleMaximise?(): void;
      Quit?(): void;
      BrowserOpenURL?(url: string): void;
    };
  }
}

export function go(): GoApp | null {
  return window.go?.main?.App ?? null;
}

export function isWails(): boolean {
  return go() !== null;
}

export function mediaUrl(path: string): string {
  return `/media?path=${encodeURIComponent(path)}`;
}

export function cloudMediaUrl(key: string, kind: "thumbs" | "preview" | "original" = "thumbs"): string {
  return `/cloud-media?key=${encodeURIComponent(key)}&kind=${kind}`;
}

export function cloudHlsUrl(key: string): string {
  return `/cloud-hls?key=${encodeURIComponent(key)}`;
}

export function errText(e: unknown): string {
  if (!e) return "未知错误";
  if (typeof e === "string") return e;
  if (typeof e === "object") {
    const o = e as Record<string, unknown>;
    if (typeof o.message === "string") return o.message;
    if (typeof o.error === "string") return o.error;
  }
  return String(e);
}
