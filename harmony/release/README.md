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

## 签名与安装

未签名 HAP 不能直接装（`hdc install` 会报 `9568320 no signature file`）。

### 证书材料

在 `F:/OpenHarmony/Key/XPanel/`（**不进仓库**）：

| 文件 | 用途 |
|---|---|
| `Dev/HelloJson.p12` | 私钥库，alias `hellojson`，调试与发布共用 |
| `Dev/HelloJsonDev.cer` | 调试证书 |
| `Dev/XPanelDevDebug.p7b` | 调试 profile，`bundle-name = com.yi.panel`，绑 5 台设备 UDID |
| `Release/HelloJson.cer` | 发布证书 |
| `Release/XPanelRelease.p7b` | 发布 profile，`bundle-name = com.yi.panel`，不绑设备 |

profile 是华为云端按**包名 +（调试时）设备**签发的。改包名、或换一台没登记的设备，
旧 profile 就作废：`hap-sign-tool` 本身不校验，签得出来，但装的时候设备会报
`verify signature failed`（9568329）。这种情况只能去 AGC 重新申请一份。

### 方式一：DevEco Studio（推荐，Run 即装）

打开 `harmony/`（不是仓库根目录），*File → Project Structure → Signing Configs*
填上面那套材料，连上设备直接 Run。

面板左边那个签名配置列表，读的就是 `build-profile.json5` 的 `signingConfigs` 数组。
DevEco 的「自动生成签名文件」**只会生成 debug 一份**（调试证书 + 绑设备的 debug
profile），release 从来不会自动出现——发布签名必须手动加。本机现在是两条：

| 配置名 | 证书 | profile | 对应 product |
|---|---|---|---|
| `debug` | `Dev/HelloJsonDev.cer` | `Dev/XPanelDevDebug.p7b`（绑 5 台设备） | `default` |
| `release` | `Release/HelloJson.cer` | `Release/XPanelRelease.p7b`（不绑设备） | `release` |

两个配置的 `storeFile` 都指向 `F:/OpenHarmony/Key/HelloJson/Dev/HelloJson.p12`：
三份 p12 是同一个文件（md5 一致），而密文绑死这个绝对路径，换成
`Key/XPanel/Release/HelloJson.p12` 就会解不开。

打发布包（`buildMode=release` 会走 release 的编译选项，`product` 决定用哪套签名）：

```bash
DEVECO_SDK_HOME="F:/OpenHarmony/Huawei/DevEco Studio/sdk" \
  "<DevEco>/tools/hvigor/bin/hvigorw.bat" --mode module \
  -p product=release -p buildMode=release assembleHap --no-daemon
# 产物：harmony/entry/build/release/outputs/default/entry-default-signed.hap
```

打调试包把 `product`/`buildMode` 换回 `default`/`debug`，产物在 `build/default/` 下。
两套签名用的证书不同，**同一台设备上不能直接 `hdc install -r` 覆盖**
（设备会按证书指纹比对），要先 `hdc uninstall com.yi.panel` 再装。

`build-profile.json5` 的 `signingConfigs` 里，**密码必须是 DevEco 加密后的密文**
（形如 `00000022` + 96 位十六进制）。写明文会被 hvigor 直接拒绝：

```
00303116 The length of the storePassword or keyPassword field ... is less than 32
```

还有一点容易踩：**密文跟 `storeFile` 的绝对路径绑定**。把 p12 挪个位置、或者拿别的
工程里的密文来复用，就会变成 `00308018 Unknown Error`——看着像密码错，其实是解不开。
换路径就得在 IDE 里重新填一次密码。

这个文件里有本机绝对路径和密文，**不要提交**（本地用
`git update-index --skip-worktree harmony/build-profile.json5` 挡住）。

### 方式二：命令行（CI / 脚本）

```bash
KEY="F:/OpenHarmony/Key/XPanel/Dev"
java -jar "<DevEco>/tools/hvigor/../sign/libs/hap-sign-tool.jar" sign-app \
  -keyAlias hellojson -keyPwd 'whfR>;O4K@-CkUMdI=' -keystorePwd 'whfR>;O4K@-CkUMdI=' \
  -signCode 1 -signAlg SHA256withECDSA -mode localSign \
  -appCertFile "$KEY/HelloJsonDev.cer" -profileFile "$KEY/XPanelDevDebug.p7b" \
  -keystoreFile "$KEY/HelloJson.p12" \
  -inFile entry-default-unsigned.hap -outFile entry-default-signed.hap
hdc install -r entry-default-signed.hap
```

发布包把 `Dev` 换成 `Release`、证书换 `HelloJson.cer`、profile 换 `XPanelRelease.p7b`，
`-signCode` 改 0。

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
