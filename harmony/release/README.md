# 鸿蒙安装包（预编译）

`xpanel-harmony-unsigned.hap` 是 `harmony/` 工程的**未签名**构建产物，由 CI 直接挂到 Release 上。
CI 里没有鸿蒙 SDK 与签名证书，所以它不进构建矩阵，靠提交进仓库的这份文件分发。

## 为什么是预编译

鸿蒙应用沙箱只执行方舟字节码，Go 的 linux/arm64 ELF 在真机上跑不起来，`harmony/` 是一个
ArkTS 壳（Web 组件加载局域网里的面板）。它的构建依赖 DevEco Studio 自带工具链：

```bash
DEVECO_HOME="F:/OpenHarmony/Huawei/DevEco Studio"   # 换成你的路径
DEVECO_SDK_HOME="$DEVECO_HOME/sdk" \
  "$DEVECO_HOME/tools/node/node.exe" \
  "$DEVECO_HOME/tools/hvigor/bin/hvigorw.js" \
  --mode module -p product=default assembleHap --no-daemon
```

产物在 `harmony/entry/build/default/outputs/default/entry-default-unsigned.hap`。

## 什么时候要重新生成

只有 `harmony/` 里的 ArkTS 代码、图标、权限、`compatibleSdkVersion` 变了才需要重编；
面板本身（Go 端）升级不影响这个壳，它只是加载地址。

刷新步骤：

```bash
# 1. 用上面的命令重新构建
# 2. 覆盖仓库里的这份
cp harmony/entry/build/default/outputs/default/entry-default-unsigned.hap \
   harmony/release/xpanel-harmony-unsigned.hap
# 3. 提交（注意：这是二进制，提交说明写清改了壳的什么）
git add harmony/release/xpanel-harmony-unsigned.hap && git commit -m "chore(harmony): 重打 HAP"

# 4. 让已发布的版本也换上：
gh release upload v1.0.0 harmony/release/xpanel-harmony-unsigned.hap --clobber
```

## 安装

未签名 HAP 不能直接装。两种方式：

- 用 DevEco Studio 打开 `harmony/`，在 *Project Structure → Signing Configs* 勾选自动签名，
  连上设备后直接 Run；
- 或命令行构建时带签名配置，产出 `entry-default-signed.hap` 再用 `hdc install` 装机。

装好后首次打开填**跑着 XPanel 的那台机器**的地址（如 `http://172.16.10.127:8686`），
壳会先探活 `/api/host` 再加载；之后每次打开直接进面板，不再问地址。

注意区分两件事：这个地址是「面板服务」的地址，不是面板里监控的那台服务器的地址。
桌面版默认只监听 127.0.0.1，手机连不上，要在电脑上打开
**软件设置 → 网络 → 手机 / 平板访问**，先设访问密码再打开开关，页面上会直接给出手机要填的地址。
第一次开放时 Windows 可能弹防火墙提示，勾「专用网络」允许即可。

面板里按返回键：先退网页历史，退到顶了回地址页（换地址 / 删除），再按一次退出应用。
