# XPanel 数据源（本机 / SSH 远端）· 实现说明 v1.0

一句话：**面板只装一处，就能看很多机器。** 目标机上不装 agent、不开额外端口，
只要有一个能 SSH 登录的账号，面板就把那台机器的数据当成自己的来展示。

## 1. 为什么这样做

原来的面板只能看「自己所在的那台机器」。运维常见的场景是：一台小主机跑着面板，
另外几台 NAS / 树莓派 / 软路由需要看温度、磁盘、进程 —— 如果每台都装一份面板，
升级、账号、端口全要维护多份。

SSH 已经是这些机器上必然开着的通道，复用它是成本最低的做法：
- 目标机零安装（不写文件、不起服务、不留进程）
- 复用已有的账号体系与密钥
- 断开就恢复本机视图，不会留下半装状态

## 2. 分层

```
页面 / 接口
   ↓
采集逻辑（sys.go、disks.go、proc.go、services.go …）—— 只写「要什么数据」
   ↓
host* 抽象层（hostio.go）—— 本机走标准库，远端走 SFTP / ssh exec
   ↓
数据源（hostsrc.go）—— 连接、保活、切换、持久化
```

所有「碰系统」的动作都必须经过 `host*`，目前有：

| 类别 | 函数 |
|---|---|
| 文件 | `hostReadFile` `hostOpen` `hostStat` `hostLstat` `hostReadDir` `hostGlob` `hostWriteFile` `hostRemove` `hostRemoveAll` `hostMkdirAll` |
| 遍历 | `hostWalk` `hostWalkDir` |
| 命令 | `hostCommand` `hostCommandContext`（`Run/Output/CombinedOutput/Start/Wait/StdoutPipe`） |
| 探针 | `hostHasCmd` `hostFSStats` `hostStatfs` `hostKill` |
| 采样 | `srcSnapshot`（一次取回 CPU/内存/网络/负载/温度/进程 jiffies） |

规范：**新代码不要直接 `os.ReadFile` / `exec.Command` / `syscall.Statfs`。**
`syscall` 是本机系统调用，在远端模式下会读到面板自己这台机器，是最隐蔽的一类 bug
（曾出现过「连着 NAS 却显示 1TB 根分区」，实际是 WSL 的磁盘）。

例外只有三类，且都成立：
- 面板自身数据（`data/` 下的凭据、设置、缓存）——`srcLocalPath()` 保证永不发往远端
- 只能在面板本机做的事：抓包、磁盘扫描、CPU 压测、空间分析的扫盘
- 真正长驻的本地进程（PTY 终端、SSH 主机簿）

## 3. 连接

- 首连时记下主机指纹，之后固定校验（`host_key_fp`）
- 每 20 秒发 `keepalive@openssh.com`，防止 NAT/防火墙掐空闲连接
- `sftp` 子连接与 `ssh` 主连接共用一个 `ssh.Client`，切源时一起关
- 所有远端命令前置 `PATH` 兜底（`/usr/local/sbin:/usr/local/bin:…`），
  避免非登录 shell 找不到 `docker`、`systemctl`

## 4. 切换与状态

- `srcSet(id, persist)` **先连后切**：连不上就保持原数据源并把错误回给前端，
  不会因为选错一台机器导致全站每页超时
- 切换时 `resetSamplesForSource()` 清空所有采样基线与缓存（CPU 历史、网络速率、
  进程速率、磁盘缓存、Docker 概览、端口/连接快照），并把 `gen` 加一；
  带 `gen` 判断的缓存因此自动失效
- 选择结果写 `data/source.json`（`{ "id": "…" }`），重启后同步恢复；
  同步连接是为了避免「启动头几秒所有采样先按本机算一遍再被缓存」的混合画面

## 5. 前端

- 侧栏底部数据源按钮 `#srcChip`：绿点=本机，蓝点=远端，红点=连不上
- 顶部横幅 `#srcBanner`：远端时始终可见，写明「主机 · 用户@地址 · SSH 读取 · 延迟」；
  断线变红并可一键重试/更换
- 选择弹窗列出「本机 + SSH 主机簿」，当前项打标
- 每 30 秒复查 `/api/host`，机器重启或断网时横幅自己变红，而不是满屏「—」
- 移动端抽屉里也有入口（`fs-src`）

## 6. 接口

| 接口 | 说明 |
|---|---|
| `GET /api/host` | 当前数据源状态（`id/remote/ok/ms/user/host/err/gen`）+ 可选主机列表 |
| `POST /api/host/select` | `{ "id": "local" 或主机 id }`，先连后切 |
| `POST /api/host/reconnect` | 断开重连当前远端 |

## 7. 已知边界

| 场景 | 表现 |
|---|---|
| 账号非 root | `/proc/<pid>/io` 只看到自己的进程，多数进程读/写显示「—」 |
| 账号不在 docker 组 | Docker 报「当前账号没有 docker.sock 权限」，不会误报「未安装」 |
| 抓包 / 扫盘 / 压测 | 只在面板本机可用，远端下按钮禁用并说明原因 |
| 断线 | 横幅变红，页面数据保持最后一次成功值，不会静默回退到本机 |
| 首次打开服务页 | `systemctl list-unit-files` 在 NAS 上约 4 秒，之后走 15 秒缓存 |
