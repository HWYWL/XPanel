#!/usr/bin/env bash
# 把面板服务（Go）编成鸿蒙能用的 c-archive，供 harmony/entry/src/main/cpp 静态链接。
#
# 用法：scripts/ohos/build-so.sh
#   OHOS_NDK  鸿蒙 NDK 的 native 目录，例如 /path/to/sdk/default/openharmony/native
#             不填就按常见位置猜（DevEco 默认安装路径、$HOME/ohosndk 联接）
#
# 注意：Go 调交叉编译器时按空格切参数，所以 NDK 路径里不能有空格。
# Windows 上 DevEco 的默认路径带 "DevEco Studio"，先建个无空格的目录联接：
#   mklink /J E:\ohosndk "C:\...\sdk\default\openharmony\native"
set -euo pipefail

root="$(cd "$(dirname "$0")/../.." && pwd)"
out="$root/harmony/entry/src/main/cpp/prebuilt/arm64-v8a/libxpanel.a"

pick_ndk() {
  if [ -n "${OHOS_NDK:-}" ]; then
    printf '%s' "$OHOS_NDK"
    return
  fi
  for c in \
    "$HOME/ohosndk" \
    "/e/ohosndk" \
    "/d/ohosndk" \
    "/opt/ohos-sdk/openharmony/native" \
    "/usr/local/ohos-sdk/openharmony/native"; do
    if [ -d "$c/llvm/bin" ]; then
      printf '%s' "$c"
      return
    fi
  done
  printf ''
}

ndk="$(pick_ndk)"
if [ -z "$ndk" ]; then
  echo "找不到鸿蒙 NDK。设一下 OHOS_NDK=<sdk>/default/openharmony/native 再跑。" >&2
  exit 1
fi
case "$ndk" in
  *" "*)
    echo "NDK 路径里有空格：$ndk" >&2
    echo "Go 传 CC 时按空格切参数，会编译失败。建一个无空格的目录联接再用：" >&2
    echo "  mklink /J E:\\ohosndk \"$ndk\"   然后 OHOS_NDK=E:/ohosndk scripts/ohos/build-so.sh" >&2
    exit 1
    ;;
esac

if [ -x "$ndk/llvm/bin/clang.exe" ]; then
  clang="$ndk/llvm/bin/clang.exe"
else
  clang="$ndk/llvm/bin/clang"
fi
if [ ! -x "$clang" ]; then
  echo "NDK 里没有 clang：$clang" >&2
  exit 1
fi

# 鸿蒙用户态是 musl，sysroot 必须指到 NDK 那份，否则链到宿主 libc 上
cc="$clang --target=aarch64-linux-ohos --sysroot=$ndk/sysroot -D__MUSL__"

mkdir -p "$(dirname "$out")"
cd "$root/src"
echo "编译 c-archive → $out"
CGO_ENABLED=1 GOOS=linux GOARCH=arm64 CC="$cc" \
  go build -tags ohos -buildmode=c-archive -trimpath -o "$out" .
ls -lh "$out"
echo "完成。接着编 HAP：make hap（或在 DevEco 里直接 Run）"
