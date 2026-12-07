# Campus Auto Login (`campus-go`) 项目上下文文档

> 本文档面向新对话与后续开发协作，集中说明项目定位、技术栈、模块架构、核心机制、构建发布方式及避坑清单。

---

## 1. 项目简介与定位

- **项目名称**：Campus Auto Login（校园网自动认证）
- **开源仓库**：`deity6/campus-go`（MIT License）
- **核心定位**：面向 WZUT（温州理工学院）校园网的便携式 Windows 自动认证客户端，兼容有线网与无密码校园 Wi-Fi，支持 Dr.COM `/drcom/login` 与 ePortal Web 门户，具备掉线自动重连、分段看护策略与默认隐私加敏能力。
- **当前最新版本**：以 `internal/version/version.txt` 为唯一版本源。

---

## 2. 技术栈与整体框架

本项目采用 **「Go 后端 + Win32 原生外壳 + 系统 WebView2 + 纯原生前端」** 的轻量单进程架构：

- **是否使用 React / Vue / Electron / Tauri？**
  - **否**。前端完全使用**原生 HTML5 + CSS3 + Vanilla JavaScript**（无任何前端框架、无 `package.json`、无 npm/Node/Vite 编译打包步骤）。
  - 桌面容器不使用 Electron 或 Tauri，而是由 Go 直接调用 Win32 API 管理窗口与托盘，并通过 `github.com/jchv/go-webview2` 嵌入 Windows 系统自带的 Microsoft Edge WebView2 Runtime。
- **前端内嵌方式**：通过 Go `//go:embed all:ui` 将 `index.html`、`app.css`、`app.js` 编译进可执行文件；运行需要显示界面时，`api.Service.RenderHTML()` 将 CSS/JS 与进程内 RPC 垫片注入同一个自包含 HTML 字符串，交给 WebView2 `NavigateToString` 渲染。
- **核心依赖（`go.mod`）**：
  - Go `1.23`（需要 `CGO_ENABLED=1` 与 MinGW `gcc` / `windres`）
  - `github.com/jchv/go-webview2`（WebView2 COM 绑定）
  - `github.com/jchv/go-winloader`（内存加载 `WebView2Loader.dll`）
  - `golang.org/x/sys`（Win32 注册表与系统调用）
  - `golang.org/x/text`（`simplifiedchinese.GBK` 转码，解析网关 GB2312/GBK 页面）

---

## 3. 核心优势与设计特点

1. **真便携单文件，无外部运行时**：编译产物仅单个约 7 MB 的 `校园网认证.exe`。配置 `config.json` 与日志 `autologin.log` 优先存放在 exe 同级目录（目录只读时自动回退至 `%LOCALAPPDATA%\CampusAutoLogin`），WebView2 缓存固定位于 `%LOCALAPPDATA%\CampusAutoLogin\WebView2`。
2. **零监听端口，进程内闭环通信**：早期 Python 分离进程方案需监听本地 HTTP 端口与 token；当前 Go 版前端与守护同进程运行，全程走 WebView2 原生消息通道，任务管理器无任何本地监听端口暴露。
3. **极低后台能耗（WebView2 按需懒加载 + 零常驻重绘）**：
   - 开机自启（`--autostart`）或命令行静默模式（`--headless`）下，**不创建 WebView2 进程树**（0 个 `msedgewebview2.exe` 进程、0 GPU 占用），仅保留轻量的 Go 后台守护与托盘线程；直到用户首次点击托盘图标打开主界面时才按需初始化 WebView2。
   - 窗口关闭隐藏到托盘或最小化时，同步隐藏 WebView2 控制器并通知前端 `setAppHidden(true)`，立即暂停全部前端轮询定时器（状态轮询、日志轮询、问候边界定时器）与 CSS 动画。
   - 在线态主标题与状态圆环采用静态渐变与单次轻量入场流光，消除无限 `background-position` / `conic-gradient` / `drop-shadow` 导致的跨进程 GPU 持续合成。
4. **隐私默认加敏**：
   - 网关返回的姓名在进入界面前已由 `portal.MaskName()` 脱敏为 `X同学`；
   - 首页称呼支持点击三态循环（`X同学 → 同学 → 朋友`）及长按就地自定义；
   - 校园网 IP、MAC、网关地址默认折叠为「已加敏」盾牌胶囊，可按需临时切换明文，偏好持久化至 `config.json`。
5. **高可靠守护与双通道认证/注销**：
   - **源 IP 自动探测**：通过 UDP `DialTimeout` 让内核路由表选出可到达认证网关（或内网网关）的出接口 IP，同时兼容有线与 Wi-Fi 多网卡场景，并按网卡名识别 `wifi` / `wired` 接入方式。
   - **多层连通性判据**：依次探测绑定源 IP 的多公共 DNS IP `Ping` → `CheckHTTPS`（TLS 证书校验防门户劫持）→ `CheckNCSI`（微软连通性探测），结合内网网关 Ping 区分「已在线 / 需要认证 / 未接入校园网 / 网络不通」。
   - **分档节奏 + 指数退避**：重点时段（默认 `03:50-04:15`，支持跨零点，最长 1 小时）高频检测，异常怀疑期加密探测，常规在线低频，时段外挂起；连续失败按 `5s * 2^shift` 退避（封顶 300s）防网关锁账号；主循环每轮带 `recover()` 兜底。
   - **双通道注销**：依次尝试 `/drcom/logout` 与门户 `eportal` 的 `a=Logout` 接口，并延时复核在线状态以识别「无感知认证自动重登」。

---

## 4. 目录结构与模块职责

```text
campus-go/
├── main.go                       # 程序入口、命令行参数、单实例判定、目录回退、组装并启动守护与 UI
├── ui_windows.go                 # Windows UI 桥接：绑定 winapp、RPC 分发、托盘状态同步 goroutine
├── ui_other.go                   # 非 Windows 平台占位桩（仅保留后台守护编译能力）
├── go.mod / go.sum               # Go 模块定义与校验
├── assets/
│   ├── app.ico                   # 多尺寸应用图标
│   ├── app.manifest              # Windows 清单（DPI / 通用控件 / 权限声明）
│   └── app.rc                    # Windows 版本信息与图标资源脚本（由 windres 编译为 .syso）
├── cmd/genicon/main.go           # 从 internal/winapp/icon.go 重新生成 assets/app.ico 的工具
├── scripts/
│   ├── bump_version.py           # 统一递增 internal/version/version.txt、app.rc、使用说明.txt 版本号
│   └── release.py                # 编译资源、跑 go test ./...、构建精简 exe 并打包 dist/*.zip
├── release/使用说明.txt          # 随发布压缩包附带的纯文本说明
├── docs/                         # README 配图
├── contexts/context.md           # 本文档（项目上下文速查）
└── internal/
    ├── version/                  # 唯一版本源（go:embed version.txt）
    ├── config/                   # config.json 读写、默认值、“零值不覆盖默认”策略、时段窗口判定
    ├── state/                    # 并发安全运行时状态容器（watcher 写、api/winapp 读，解耦双方依赖）
    ├── logx/                     # 带 2MB 滚动、Key 限流和高效尾部读取 Tail() 的文件日志
    ├── auth/                     # 源 IP 发现、网卡识别、Ping/HTTPS/NCSI 探测、Dr.COM 登录/注销与响应解析
    ├── portal/                   # 访问网关首页（GBK->UTF-8 解码）、解析在线会话与姓名脱敏、ePortal 注销
    ├── sysproc/                  # Windows 子进程隐藏控制台窗口封装（CREATE_NO_WINDOW，防止 ping 闪黑框）
    ├── watcher/                  # 核心后台守护循环、配置热唤醒（wakeCh）、手动检测/登录/注销/测试账号接口
    ├── api/
    │   ├── api.go                # 进程内 RPC 路由器、插件注册/自动资源注入、配置与账号保存
    │   ├── autostart_windows.go  # 同步读写 HKCU Run 与 StartupApproved\Run（兼容任务管理器禁用状态）
    │   ├── autostart_other.go    # 非 Windows 自启桩
    │   └── ui/                   # 前端三件套与独立插件目录（index.html、app.css、app.js、plugins/）
    ├── plugins/
    │   └── wakeguard/            # 插件「设备唤醒」：PnP 输入硬件聚合、电源唤醒管理与息屏防误触护卫
    └── winapp/
        ├── win32.go              # Win32 DLL/函数懒加载、结构体与消息常量
        ├── icon.go               # 代码化矢量抗锯齿渲染不同状态的托盘 PNG 与多尺寸 ICO
        └── app.go                # 原生窗口生命周期、WebView2 懒加载、单实例互斥量、托盘与气泡通知线程安全队列
```

---

## 5. 核心机制与数据流

### 5.1 进程内 RPC 通信链路
1. **前端发起**：`app.js` 的 `api(path, opts)` 将路径映射为方法名（如 `GET /api/state` → `state.get`），调用 `window.__rpc(method, params)`。
2. **跨边界投递**：`window.__rpc` 分配自增 `id` 存入 `pending` Map（带 40s 超时），调用 `window.chrome.webview.postMessage(...)`。
3. **异步处理**：`winapp.App` 的 `MessageCallback` 将请求派发到独立 Go goroutine 执行 `handleRPC` → `api.Service.Call()`，避免网络探测卡死 Win32 UI 线程。
4. **安全回传**：结果序列化为 `window.__rpcResolve(id, ok, payload)` 脚本，通过 `EvalAsync` 投递进 `evalCh` 并发送 `wmEval` 消息，由 `wndProc` 在 UI 线程批量排空调用 `chromium.Eval()`。

### 5.2 问候语实时刷新与生命周期
- **时段划分（`greetingWord()`）**：`<6` 点「夜深了」、`<11` 点「早上好」、`<14` 点「中午好」、`<18` 点「下午好」、`≥18` 点「晚上好」。
- **零延迟同步**：
  1. `window.setAppHidden(false)` 从托盘/最小化恢复时**同步**调用 `refreshGreetingIfNeeded()` 并重启轮询与时段边界定时器；
  2. Win32 `WM_ACTIVATE`（窗口获焦）与 `WM_POWERBROADCAST`（休眠/睡眠唤醒）主动触发前端 `window.onAppForeground()`；
  3. 前端 `visibilitychange`、`focus` 事件及切换回概览页时均实时校验；
  4. `scheduleGreetingBoundary()` 计算距离下一整点边界（`00/06/11/14/18:00:01`）的精确毫秒数设单次 `setTimeout`，后台静置时由 `setAppHidden(true)` 清理。

### 5.3 状态存储与托盘同步
- `watcher` 更新 `state.Store`（`Phase`：`unknown` / `checking` / `online` / `offline` / `authenticating` / `suspended`）。
- `ui_windows.go` 中的 `syncTray` 每 1.5s 对比 `Store.Snapshot()`，仅当状态或提示变化时通过 `app.SetStatus` 发送 `wmApplyStatus` / `wmApplyTip` 到 UI 线程更新图标和悬停提示。
- `watcher` 的气泡通知通过 `uiApp`（`atomic.Pointer[winapp.App]`）调用 `app.Notify()`，经由 `notifyCh` + `wmNotify` 在 UI 线程复制临时 `notifyIconData`（仅带 `NIF_INFO`）安全弹窗。

### 5.4 插件化扩展机制（以 `wakeguard` 设备唤醒插件为例）
- **后端插件接口**：`api.Service` 定义了轻量的 `Plugin` 接口（`Prefix() string` + `Call(method, params)`），并通过 `RegisterPlugin(...)` 注册；`internal/plugins/wakeguard/` 独立持有自身的配置存储（`wakeguard.json`），零耦合校园网业务包。
- **前端自动注入**：`api.Service.RenderHTML()` 自动扫描并合并 `internal/api/ui/plugins/*.css` 与 `*.js`；`index.html` 仅保留导航按钮与空白 `<section class="view" id="view-wakeguard">`，全部交互与 `<dialog>` 由插件自主渲染，后续可直接迁出为独立仓库。
- **按需提权模型**：保持主程序 `asInvoker` 清单以兼顾普通开机自启；`wakeguard` 仅在用户修改设备管理器电源唤醒（`MSPower_DeviceWakeEnable`）或启动「息屏防误触」无黑窗护卫时，通过 `ShellExecuteExW("runas", selfExe, "--wake-set-file / --wake-guard-file", SW_HIDE)` 临时提权执行。

---

## 6. 开发、测试与发布命令

> **工具链要求**：需要 Go 1.23+（启用 CGO）、MinGW（`gcc` / `windres`）以及 Python 3.8+（用于版本递增与发版脚本），并确保 `go`、`windres`、`gcc` 位于 `PATH`。

### 日常检查与测试
```powershell
go vet ./...
go test -v -race ./...
```

### 版本递增与打包发布
```powershell
# 1. 递增版本号（默认 patch +1，例如 4.3.5 -> 4.3.6；大改用 --set x.y.z）
python scripts/bump_version.py

# 2. 编译资源、执行测试并打包至 dist/CampusAutoLogin-vX.Y.Z-win64/ 与 .zip（严禁覆盖已有版本目录）
python scripts/release.py
```

### 调试参数
- `--debug`：开启 WebView2 开发者工具（DevTools）、右键菜单、缩放与快捷键。
- `--autostart`：按开机自启模式运行（不显示主窗口，懒加载延后创建 WebView2）。
- `--headless`：纯后台守护模式，不创建窗口与托盘。
- `--version`：打印版本号与平台信息后退出（注意 `-H windowsgui` 构建无控制台输出）。
- `--wake-set-file` / `--wake-guard-file`：内部提权任务入口（无黑窗执行电源唤醒写入或息屏防误触护卫）。

---

## 7. 注意事项、已知限制与扩展建议

### 关键避坑清单
1. **Dr.COM 参数顺序敏感**：`auth.LoginURLFor` 的 QUERY_STRING 参数顺序必须固定，不可使用 `url.Values.Encode()`（按字母序重排会导致网关直接返回 `404 URL no found`），且参数 `v=4391` 为实测必需版本握手值。
2. **网关编码与字段**：门户首页 HTML 通常为 GB2312/GBK 编码，`portal.decodeGBK` 需先判断 UTF-8 再转 GBK；`auth.GatewayReply` 中 `Result` / `Msg` / `Hidn` 使用 `json.Number` 解析（注意避免非数字空串混入）。
3. **敏感文件保护**：本地调试生成的 `config.json` 含明文校园网密码，`.gitignore` 已忽略，切勿提交到仓库或外传。
4. **便携自启路径问题**：移动或升级 exe 所在目录后，Windows 注册表 `Run` 项仍会指向旧路径；程序在设置页「开机自启」下方会自动检测 `mismatch` 并提示重新开关一次以更新到新路径。
5. **非 Windows 限制**：托盘与 WebView2 仅支持 Windows；日常时段仅支持不跨零点（相等代表全天），重点时段支持跨零点（上限 60 分钟）。

### 后续新功能扩展建议
- **多网关 / 多校配置模板**：在 `app.js` 的 `GATEWAY_PRESETS` 及 `auth`/`portal` 中抽象适配器，支持不同学校 Dr.COM / 锐捷 / 深澜变体。
- **流量/断网统计持久化**：当前 `SessionInfo` 与 `Events` 仅驻留内存；可扩展 `internal/state` 落盘每日断网恢复次数与在线统计。
- **系统网络事件驱动**：在 `internal/watcher` 中接入 Windows 网络接口变更通知（如 `NotifyIpInterfaceChange`），插拔网线或切换 Wi-Fi 时不等定时间隔即刻触发检测与认证。
- **自动更新 / 版本切换引导**：结合 GitHub Releases 检查更新与自启路径一键迁移。
