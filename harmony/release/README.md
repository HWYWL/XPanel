# 鸿蒙安装包

`xpanel-harmony-unsigned.hap` 是 `harmony/` 工程的**未签名**构建产物，由 CI 直接挂到 Release 上。
CI 里没有鸿蒙 SDK 与签名证书，所以它不进构建矩阵，靠提交进仓库的这份文件分发。

> 这是**完整客户端**：面板本体（Go）编成动态库随 HAP 打进 `libs/arm64-v8a/libxpanel.so`，
> `libentry.so` 只做 NAPI 桥，进程内起服务、Web 组件加载 `127.0.0.1`，
> 不需要连另一台机器上的 XPanel。HAP 约 14MB，其中 `libxpanel.so` 12MB。
>
> 因为 CI 编不了，每版都要本地重编一次再覆盖这个文件（见文末「什么时候要重新生成」）。
> 仓库里存的是未签名包，签名材料在个人机器上，不进库。

## 构建

先编原生库，再编 HAP：

```bash
# 1. 面板服务 → libxpanel.so（12MB，不进库）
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

> `build-so.sh` 用的是 `GOOS=android`，不是笔误：linux 的 Go runtime 用
> initial-exec 重定位访问 `runtime.tls_g`，鸿蒙的 so 是 dlopen 进来的，musl 会拒绝
> （`initial-exec TLS resolves to dynamic definition`）；android 的 runtime 把
> `tls_g` 编成普通变量，动态加载才过得去。细节和另外两个坑见
> `docs/design/flow-platform.md` 的「鸿蒙客户端」一节。

## 安装

未签名 HAP 不能直接装（`hdc install` 会报 `9568320 no signature file`）。两种方式：

- 用 DevEco Studio 打开 `harmony/`，在 *Project Structure → Signing Configs* 勾选自动签名，
  连上设备后直接 Run；
- 或用本机 HoKit 的签名材料在命令行签（`hdc install` 只认已签名的 HAP）：

  ```bash
  # 包名在 harmony/AppScope/app.json5 的 bundleName，profile 文件名跟着它走
  HOOKIT="D:/Program Files/HoKit/resources/assets/tools"
  PROFILE="$APPDATA/ho-kit/signing/provisions/com.yi.panel_*.p7b"
  "$HOOKIT/jre/bin/java.exe" -jar "$HOOKIT/sign/libs/hap-sign-tool.jar" sign-app \
    -keyAlias hokit -keyPwd hokit9527 -keystorePwd hokit9527 \
    -signCode 1 -signAlg SHA256withECDSA -mode localSign \
    -appCertFile "$APPDATA/ho-kit/signing/certs/hokit_debug_*.cer" \
    -profileFile $PROFILE -keystoreFile "$HOOKIT/sign/store/ho-kit.p12" \
    -inFile entry-default-unsigned.hap -outFile entry-default-signed.hap
  hdc install -r entry-default-signed.hap
  ```

  注意 profile 是**按包名 + 设备**绑的：`com.yi.panel_*.p7b` 里同时写着 bundle-name
  和允许调试安装的设备 UDID。换设备、或者**改包名**，旧的 profile 都不能用了 ——
  `hap-sign-tool` 本身不校验，签得出来，但装的时候设备会报
  `verify signature failed`（9568329）。这两种情况都得在 HoKit 里对新的 HAP
  做一次「应用重签名」，它会按包名向云端重新申请一份 profile 并缓存到
  `%APPDATA%/ho-kit/signing/provisions/`，之后命令行就能继续用。

装好后**打开就是面板**，不需要填任何地址：Go 服务在应用进程里起来，绑 `127.0.0.1`
的随机端口，Web 组件加载它。数据（认证、设置、主机列表、历史）存在应用沙箱里。

第一次用要去「我的主机」加一台要监控的 Linux 机器（SSH 账号密码/密钥），
之后的采集、终端、告警和 Windows 桌面版完全一样 —— 是同一份 Go 代码。

如果原生服务在这台设备上起不来（fail 页会显示原因），可以点「连远程面板」，
填另一台跑着 XPanel 的机器地址，行为退回上一版的壳模式。

## 出问题了看哪里

应用的 stderr 进不了 hilog，所以 `XPStart` 会把日志同时写到
`<应用沙箱>/files/xpanel.log`。设备没 root 时读不到应用私有目录，可以：

```bash
# 模块有没有加载起来（最常见的问题）
hdc shell hilog -x | grep -iE "libentry|libxpanel|export objects"
# 服务有没有在听
hdc shell "netstat -tlnp | grep 127.0.0.1"
```

`export objects of native so is undefined` 基本只有两种原因：`import` 的 so 名写错，
或者 `napi_init.cpp` 里的 `nm_modname` 跟 so 文件名不一致。

## 什么时候要重新生成

只要 `src/`（面板本体）或 `harmony/` 里任何东西变了，都要重编 —— 现在 HAP 里带着 Go 服务，
不再是「壳升级才需要重编」。

如果确认要发布：把产物覆盖到 `harmony/release/xpanel-harmony-unsigned.hap` 再提交，
CI 的「附上鸿蒙 HAP」那一步会用它。
