# 鸿蒙安装包

`xpanel-harmony-unsigned.hap` 是 `harmony/` 工程的**未签名**构建产物，由 CI 直接挂到 Release 上。
CI 里没有鸿蒙 SDK 与签名证书，所以它不进构建矩阵，靠提交进仓库的这份文件分发。

> **分支说明**：`feat/harmony-native` 上鸿蒙改成了**完整客户端** —— 面板本体（Go）编成
> c-archive 静态链进 `libentry.so`，进程内起服务、Web 组件加载 `127.0.0.1`，不再需要
> 连另一台机器上的 XPanel。这版 HAP 有 14MB（内含 12MB 的 `libentry.so`），
> **暂时不进仓库**（二进制太大，等真机验证通过再决定是提交还是让 CI 现场编）。
> 需要装的话按下面的命令自己编一份。

## 构建

先编原生库，再编 HAP：

```bash
# 1. 面板服务 → c-archive（35MB，不进库）
#    NDK 路径不能有空格，Windows 上先建联接：
#    mklink /J E:\ohosndk "C:\...\sdk\default\openharmony\native"
OHOS_NDK=E:/ohosndk scripts/ohos/build-so.sh    # 或 make ohos-so

# 2. HAP
DEVECO_HOME="F:/OpenHarmony/Huawei/DevEco Studio"
DEVECO_SDK_HOME="$DEVECO_HOME/sdk" \
  "$DEVECO_HOME/tools/node/node.exe" \
  "$DEVECO_HOME/tools/hvigor/bin/hvigorw.js" \
  --mode module -p product=default assembleHap --no-daemon
```

产物在 `harmony/entry/build/default/outputs/default/entry-default-unsigned.hap`。

## 安装

未签名 HAP 不能直接装。两种方式：

- 用 DevEco Studio 打开 `harmony/`，在 *Project Structure → Signing Configs* 勾选自动签名，
  连上设备后直接 Run；
- 或命令行构建时带签名配置，产出 `entry-default-signed.hap` 再用 `hdc install` 装机。

装好后**打开就是面板**，不需要填任何地址：Go 服务在应用进程里起来，绑 `127.0.0.1`
的随机端口，Web 组件加载它。数据（认证、设置、主机列表、历史）存在应用沙箱里。

第一次用要去「我的主机」加一台要监控的 Linux 机器（SSH 账号密码/密钥），
之后的采集、终端、告警和 Windows 桌面版完全一样 —— 是同一份 Go 代码。

如果原生服务在这台设备上起不来（fail 页会显示原因），可以点「连远程面板」，
填另一台跑着 XPanel 的机器地址，行为退回上一版的壳模式。

## 什么时候要重新生成

只要 `src/`（面板本体）或 `harmony/` 里任何东西变了，都要重编 —— 现在 HAP 里带着 Go 服务，
不再是「壳升级才需要重编」。

如果确认要发布：把产物覆盖到 `harmony/release/xpanel-harmony-unsigned.hap` 再提交，
CI 的「附上鸿蒙 HAP」那一步会用它。
