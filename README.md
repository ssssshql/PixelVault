# PixelVault (gpix)

一个伪装成 **Pixel XL** 安卓客户端的桌面相册同步工具：将本地相册目录自动增量同步到 **Google Photos**，同时支持浏览云端相册、原画质图片下载与 HLS 高清视频在线播放。

![PixelVault 桌面端预览](docs/screenshot.jpg)

原理取自 [nekohy/guludrive](https://github.com/nekohy/guludrive) 的协议层，保留了最干净的"设备身份 + 原画质相册同步 + 云端媒体浏览"路径。

```
gpix login  →  伪装设备身份（android_id + master token）
gpix sync   →  目录里的图片/视频上传进 Photos 相册
```

---

## 它做了什么

| 环节 | 实现 |
| --- | --- |
| 设备身份 | `objects.google.com/EmbeddedSetup` 的 `oauth_token` → `ac2dm` 换 **master token**，随机 64-bit `android_id`，固定 Pixel XL UA + Play/Photos 签名 |
| 会话 | master token → Photos 作用域 **bearer**（`photos.native` + `mobileapps.native`），到期自动续，进程内串行刷新 |
| 自检 | 换到 bearer 后立刻发一次 `HashCheck`（20 字节零 hash），证明这个 token 真能进 Photos 后端，而不是"能换到但用不了" |
| 上传 | 三步：`uploadmedia/interactive` 拿 `upload_id` → chunked PUT 载体 → `commit` 拿 **media key** |
| 质量 | commit 里 `7=3` 就是 **original quality**，配合 Pixel 的无限容量 |
| 相册 | 第一条 media key 建相册（Google 要求建相册至少带一条），后续 `AddToAlbum` 批量 500 条 |
| 断点 | 每个确认的 media key 立刻写进 `index.json`，重跑自动跳过已上传的 |
| 下载 | `PhotosPrepareDownload` 取 **original** URL（`1.5.3.5` 视频 / `1.5.2.6` 图片，**不用** `1.5.2.5` 的重编码版） |

原项目里那套 BMP/MP4 **载体伪装**（把任意文件塞进图片/视频）在这里是可选模块 `internal/carrier`，因为它属于"网盘"需求，不属于"同步相册"需求。相册同步只需要传真实的图片和视频。

---

## 用法

```sh
go build -o gpix ./cmd/gpix

# 1) 登录
#    浏览器打开 https://accounts.google.com/EmbeddedSetup 并登录
#    DevTools → Application → Cookies → accounts.google.com → oauth_token
./gpix login -oauth-token 'oauth2_4/...'

# 2) 看设备状态 / 验证 bearer 还能刷新
./gpix status

# 3) 同步一个目录（目录名就是相册名）
./gpix sync ~/Pictures/trip

#    常用参数
./gpix sync -recursive -album "2026 京都" ~/Pictures
./gpix sync -dry-run ~/Pictures/trip        # 只看计划，不联网
./gpix sync -date-from 2026-01-01 ~/Pictures/trip

# 4) 查账本 / 重新下载
./gpix list
./gpix download -key <media-key> -size <bytes> -out photo.jpg
```

全局参数：

```sh
./gpix -state ~/.gpix -proxy socks5://127.0.0.1:1080 sync ~/Pictures/trip
```

`-state` 默认 `$GPIX_STATE`，再默认 `./gpix-state`。

---

## 支持的媒体

| 类型 | 扩展名 |
| --- | --- |
| 图片 | jpg jpeg png gif webp heic heif bmp tif tiff dng avif |
| 视频 | mp4 mov m4v 3gp mkv webm avi |

单文件上限取 Google 自己的客户端限制：图片 100 MB、视频 10 GB（4K 视频 256 GB 的额度在私有协议里拿不到，这里按最保守的算）。超限的文件直接拒绝并报错，不做静默截断。

---

## 状态目录

```
gpix-state/
├── account.json   # email / android_id / master_token（0600）
└── index.json     # 本地路径 → media key + 相册 key 的账本
```

`account.json` 里是**能无限续期的凭据**——拿到它等于拿到这个账号的 Photos 读写权。别提交进版本库，别放进共享目录。

`index.json` 是断点续传的依据：删除它会重新上传一遍（Google 侧会出现重复项，因为 dedup 不是我们能控制的）。

---

## 代码地图

```
cmd/gpix/              CLI（login/status/sync/list/download/carrier）
internal/device/       Pixel XL 身份常量：UA、构建号、签名、作用域
internal/wire/         极简 protobuf 编解码（按字段号拼/解，schema 不公开）
internal/photos/
  ├── http.go          传输层 + 端点表 + 表单交换 + 错误归约
  ├── auth.go          两段式换 token、bearer 缓存、HashCheck 自检
  ├── library.go       上传三步 / commit / trash / 取 original URL
  ├── album.go         建相册 / 批量加入
  └── fetch.go         按原始长度拉取内容流
internal/album/        目录遍历、指纹、跳过、相册编排
internal/store/        原子写 JSON，账本
internal/carrier/      可选：BMP 载体封装/解封装（网盘场景用）
```

几个刻意的取舍：

- **不重试 commit**。commit 发出但响应丢了，远端可能已经建了 media。这种情况报错停下来，让人看一眼，而不是自动重发——GuluDrive 里叫 `ErrUncertainCommit`，这里保留同样的语义（`Upload` 无重试）。
- **只对只读 RPC 做 401 重放**。`DownloadURL` 401 时刷新 bearer 重发一次；`commit`/`AddToAlbum`/`Trash` 一律不重放。
- **永远为 original 画质上传**。commit 的 `7=3` 是写死的，没有压缩档选项——伪装 Pixel 的意义就在这。
- **内容 URL 域名白名单**。`DownloadURL` 返回的地址必须是 `*.googleusercontent.com` / `*.ggpht.com` / `photos.google.com` 且强制 HTTPS，防止响应被污染后把凭据带去别处。
- **Windows 上的权限位**。Go 在 Windows 把 `OpenFile` 的 mode 只当作只读位，所以 `store` 写完会再 `Chmod` 一次；测试里对权限的断言在 Windows 下自动跳过（`perm_windows.go`）。

---

## 测试

```
go test ./...          # 全部离线，用 httptest 假装 Google
```

覆盖：

- `carrier` —— BMP 封装往返、头部可解码性、容量拒绝、异种文件拒绝
- `photos` —— 表单交换字段、bearer 缓存不重复交换、`BadAuthentication` 归约、上传→commit→建相册的全链路 golden 断言（含 Pixel 设备块、original 画质标志、media key 解析）、original URL 选取与域名白名单
- `album` —— 遍历过滤/排序、日期窗口、dry-run 不联网、无账号拒绝
- `store` —— 原子写、凭据缺失拒绝、账本按路径排序、无残留 temp

`photos` 的测试服务端是按**真实请求形状**断言的（`1.3.1` 取 media key、`1.3.2.21` 取 dedup、`2.3` 必须是 `Pixel XL`），所以改了 wire 布局测试会立刻挂。

---

## 已知边界

- **proto schema 不公开**。所有字段号来自社区逆向（gotohp / gpmc）与实测。Google 动了 RPC id 或字段号，这里会返回 `malformed protobuf` 而不是静默传错东西——这是有意设计的失败方式。
- **没有 LIST 相册的 RPC**。这条路径（相机胶卷上传）自始至终不读账号里已有的媒体，`gpix list` 读的是本地账本，不是 Google 的库。
- **单账号**。`-state` 隔离多个账号即可，但没有做账号切换 UI。
- **只支持"新建相册"**。往已存在的相册追加需要先拿到那个相册的 key，这一步要 LIST，没做。
- **不是官方 API**。这条路径是 Google Photos 安卓客户端自己的私有协议，账号风险评估不在本工具的控制范围内。

---

## 桌面应用（Wails + React）

本项目**只有 GUI 版本**，没有 CLI。`gui/` 是 Wails v2 桌面应用，业务逻辑在 `internal/app`。

```sh
# 一键构建（图标 + 前端 + 二进制）
build-gui.bat
```

产物：`dist/gpix.exe`（单文件，约 10.5 MB，无外部依赖）

两个链接参数是必须的，`build-gui.bat` 已固化：

- `-tags production` —— 不加的话 Wails v2 会编译进 `app_default_windows.go` 的桩，运行时报
  "Wails applications will not build without the correct build tags" 并弹一个标题为 `Error` 的对话框
- `-H windowsgui` —— 不加的话启动时会多一个黑色 cmd 窗口

### 界面与特性

- **无原生标题栏**（`Frameless: true`），顶栏自绘可拖拽，支持最小化 / 最大化 / 最小化到系统托盘 / 小巧模式
- **明暗双色主题**：深曜石夜间模式与暖白日间模式一键切换
- **本地与云端双视图**：左侧相册清单支持多本地目录监控与云端相册切换，右侧支持网格 / 瀑布流 / 时间线三种浏览布局
- **灯箱与视频播放**：支持原画质大图预览、基于 `hls.js` 的最高清自适应视频播放、下载原图/视频与移入回收站
- **后台守护**：支持单实例运行、开机自启、系统托盘常驻、定时自动增量同步、中英文切换（i18n）及 GitHub Releases 启动自动检测与静默更新

启用开机自启后，PixelVault 会在登录 Windows 时静默启动，可在系统托盘中打开。移动或重命名程序后，请手动运行一次新文件。若原路径已失效，程序会更新已有的启动项。若旧文件仍在，请在希望自启的版本中开启该选项。

播放云端视频时，右上角显示当前播放分辨率和画质选项。手动选择的画质会保存在本机。使用视频自带的全屏模式时，请先退出全屏再切换画质。

- **原画**（默认）直接播放云端原视频。若源站不支持分段读取，缓冲时间可能较长，拖动进度条也可能受限。
- **最高档**选择 HLS 播放清单中分辨率最高的一档。分辨率相同时优先选择码率较高的一档。
- **自动**由播放器根据网络情况调节 HLS 画质。

若原画无法播放，程序会尝试最高档。若 HLS 不可用，则尝试原画。自动切换仅影响当前视频。原视频仍通过当前代理加载，经仅限本机的临时地址交给播放器。

### 前端结构

```
gui/
├── main.go              Wails 入口，绑定 internal/app
├── app.ico / app.png    应用图标
├── winres/              go-winres 资源定义（图标 + 清单）
└── frontend/
    ├── src/
    │   ├── App.tsx          主界面
    │   ├── LoginDialog.tsx  M3 登录对话框
    │   ├── bindings.ts      window.go.main.App 的类型定义
    │   ├── icons.tsx        内联 SVG 图标
    │   ├── tokens.css       M3 设计 token
    │   └── app.css          组件样式
    └── dist/            构建产物，被 //go:embed 打进二进制
```

前端是 Vite + React + TypeScript，没有 UI 库依赖（M3 样式是手写的 token + CSS），
所以 `node_modules` 只包含 react/react-dom/vite/tsc。