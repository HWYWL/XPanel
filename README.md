# XPanel

**单二进制的 Linux 服务器面板。** 系统总览、体检、硬件、硬盘、Docker、网络、服务、安全、清理、空间分析、SSH 终端都在一个二进制里，前端用 `go:embed` 打包，不依赖任何运行时、不联网也能用。

```bash
make linux                       # 交叉编译 amd64 + arm64
sudo ./scripts/install.sh        # 装二进制 + systemd unit 并启动
# 浏览器打开 http://<服务器IP>:8686，首次访问设置管理员账号
```

## 它做什么

| 分组 | 页面 |
|---|---|
| 看护 | 一键体检、威胁防护、连接监控、网络工具（连通/测速/流量/路由/局域网/抓包）、服务进程、通知中心 |
| 本机 | 硬盘与存储（SMART/快照/擦洗/自检）、硬件信息（传感器/功耗/压测/内核日志）、Docker（七页签：容器/Compose/镜像/网络/操作记录/设置）、系统清理、空间分析 |
| 远程 | SSH 终端（WebSocket + PTY，支持主机簿） |
| 系统 | 软件设置（通用/通知/AI 助手/网络）、关于产品 |

首页把所有指标收在一屏：健康分、CPU/内存/存储/网络/温度、吃资源的进程、告警与体检结论。

## 看别的机器：SSH 数据源

面板只装一处也能看多台机器。侧栏底部「数据源」选中一个 SSH 主机后，整站数据都改成
从那台机器读：**目标机不装任何东西**，有 SSH 账号就行。

- 连接、切换、断线重连都在侧栏/顶部横幅里，重启后自动恢复上次的选择（`data/source.json`）
- 只需要读权限；非 root 时进程 IO、Docker 会有可见的限制（页面会写明原因）
- 只能本机做的动作（抓包、磁盘扫描、CPU 压测、空间分析扫盘）在远端下自动禁用并说明

实现分层与边界见 [docs/design/flow-source.md](docs/design/flow-source.md)。

## 快速开始

```bash
make build     # 本机架构，产物 ./xpanel
make linux     # linux amd64 / arm64，产物 dist/
make run       # 开发模式：127.0.0.1:8686，数据写 ./data
```

手工运行：

```bash
sudo ./xpanel -listen 0.0.0.0:8686 -data /var/lib/xpanel
```

面板需要 root：读 SMART、systemd、`/proc/kmsg`、`docker` 都要权限。首次打开会强制设置管理员密码（bcrypt，存数据目录，权限 0600）。

## 环境变量

| 变量 | 默认 | 说明 |
|---|---|---|
| `XPANEL_LISTEN` | `0.0.0.0:8686` | 监听地址 |
| `XPANEL_SOCK` | 空 | 额外监听一个 unix socket |
| `XPANEL_DATA_DIR` | `/var/lib/xpanel` | 数据目录（不可写时退回家目录 `.xpanel`） |
| `XPANEL_PREFIX` | 空 | 反向代理保留的子路径前缀，如 `/panel` |
| `XPANEL_NO_AUTH` | 空 | `1` 关掉登录（仅限前面有可信网关时） |
| `XPANEL_SETUP_TOKEN` | 空 | 公网首启时用 `X-Setup-Token` 请求头授权设置 |
| `XPANEL_VOL_ROOT` | `/` | 存储卷根（目录浏览器、清理范围的上界） |
| `XPANEL_DOCKER_DIR` | `/var/lib/docker` | Docker 数据目录（用于从磁盘列表排除 overlay） |
| `XPANEL_UPDATE_REPO` | 空 | `owner/repo` 才启用「检查更新」，自建部署默认不联网 |

## 目录

```
src/            Go 源码：main.go 注册路由与启动采样协程，其余按页面分文件
src/web/        前端（原生 JS，无构建）：app.js 骨架 + 每页一个脚本
docs/design/    视觉、认证与数据源规范（改界面前先读）
scripts/        install.sh / uninstall.sh / 前端全局重名检查
systemd/        xpanel.service 模板
```

前端所有脚本共用一个全局作用域，页面脚本靠 `PAGES.<id>` 注册；新增脚本前跑 `python scripts/check_globals.py`，跨脚本重名会被静默覆盖。

## 安全说明

- 单管理员账号；会话只存内存，**重启面板 = 所有人重新登录**（升级后要重登是预期行为）。
- 默认 12 小时过期，「记住我」30 天；同一 IP 连续失败 5 次锁 15 分钟。
- 改密码会踢掉所有会话。
- 数据只落在数据目录：`auth.json`、`settings.json`、`ssh_hosts.json`、`source.json`、各类采样缓存，均为 0600。

## 许可

MIT，见 [LICENSE](LICENSE)。
