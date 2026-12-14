#!/usr/bin/env bash
# 把面板服务（Go）编成鸿蒙能用的动态库，随 HAP 一起装进应用的 libs 目录。
#
# 两个坑，都跟 TLS 有关：
#
# 1) 不能编成 c-archive 静态链进 libentry.so。那样 Go runtime 的 g 指针存在 TLS
#    变量里（runtime.tls_g），用的是 initial-exec 重定位；鸿蒙的应用 so 是 dlopen
#    进来的，musl 的 ldso 直接拒绝：「initial-exec TLS resolves to dynamic
#    definition in libentry.so」。
# 2) 也不能用默认的 GOOS=linux 编 c-shared —— 同样会留下 R_AARCH64_TLS_TPREL64。
#
# 解法是借 GOOS=android 的 runtime：它把 tls_g 编译成普通全局变量
# （tls_arm64.h 里的 TLSG_IS_VARIABLE），启动时用 pthread key 在 TLS 块里占一个
# 槽位、把偏移写进这个变量。动态库加载时没有 TLS 重定位，musl 就放行了。
# 代价是 android 构建会无条件 -llog（鸿蒙没有），所以下面造一个空壳 liblog 用
# --as-needed 链掉，最终 NEEDED 里只剩 libc.so。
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
out="$root/harmony/entry/libs/arm64-v8a/libxpanel.so"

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

# GOOS=android 的 Go 链接命令里固定带 -llog。造一个只有空实现的 liblog，
# 再用 --as-needed 让链接器把它丢掉（没有符号引用），别让 so 真去依赖它。
# Windows 上 clang.exe 不认 /e/... 这种 MSYS 路径（Go 拼给它的 -L 不经过转换），
# 这里统一转成 E:/...
winpath() {
  case "$1" in
    /[a-zA-Z]/*) printf '%s:/%s' "$(printf '%s' "${1:1:1}" | tr 'a-z' 'A-Z')" "${1:3}" ;;
    *) printf '%s' "$1" ;;
  esac
}
stub="$(winpath "$root")/.cache/ohos-stub"
mkdir -p "$stub"
cat > "$stub/liblog_stub.c" <<'EOF'
/* 鸿蒙没有 android 的 liblog。这里只为了让 GOOS=android 的链接命令有个 -llog 可找，
   实际不会被引用（--as-needed 会把它丢掉）。 */
int __android_log_write(int prio, const char *tag, const char *text) {
  (void)prio; (void)tag; (void)text; return 0;
}
int __android_log_print(int prio, const char *tag, const char *fmt, ...) {
  (void)prio; (void)tag; (void)fmt; return 0;
}
EOF
"$clang" --target=aarch64-linux-ohos --sysroot="$ndk/sysroot" -shared -fPIC \
  -o "$stub/liblog.so" "$stub/liblog_stub.c"

mkdir -p "$(dirname "$out")"
cd "$root/src"
echo "编译 c-shared → $out"
# -soname 必须显式给：libentry.so 链接它时会把 soname 记成 NEEDED，写死绝对路径
# 装上手机就找不到了。
# netgo/osusergo：android 的 cgo 版 net 跟鸿蒙 sysroot 的 socklen_t 类型对不上
# （getnameinfo 的参数类型冲突），而且手机上也不需要 libc 的 NSS，纯 Go 实现更稳。
# -s -w 去掉符号表和调试信息：HAP 里就这一个 so，不 strip 是 22MB、strip 后 12MB。
# Go 的 panic 栈靠自己的 pclntab，strip 后照样能打出函数名和行号。
CGO_LDFLAGS="-L$stub -Wl,--as-needed" \
CGO_ENABLED=1 GOOS=android GOARCH=arm64 CC="$cc" \
  go build -tags "ohos netgo osusergo" -buildmode=c-shared -trimpath \
  -ldflags "-s -w -extldflags=-Wl,-soname,libxpanel.so" -o "$out" .
rm -f "${out%.so}.h"
ls -lh "$out"
echo "完成。接着编 HAP：make hap（或在 DevEco 里直接 Run）"
