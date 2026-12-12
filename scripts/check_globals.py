#!/usr/bin/env python3
# -*- coding: utf-8 -*-
"""前端全局重名检查。

所有页面脚本都是普通 <script>，顶层 function/const/let/var 全部落在同一个全局作用域里：
后加载的脚本会静默覆盖前面同名的函数。曾经就撞过一次——storage.js 的 stLoad 被
store.js 的 stLoad 覆盖，硬盘页首屏永远停在「正在读取硬盘信息…」（数据进得来，
画面刷不出来），而且控制台一声不响。

用法：python3 scripts/check_globals.py     有重名时退出码 1
"""
import os
import re
import sys

ROOT = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))
WEB = os.path.join(ROOT, "src", "web")
INDEX = os.path.join(WEB, "index.html")

DECL = re.compile(r"^(?:async\s+)?function\s+([A-Za-z_$][\w$]*)\s*\(")
ASSIGN = re.compile(r"^(?:const|let|var)\s+([A-Za-z_$][\w$]*)\s*=")
# 顶层上的 window.X = ... 也算污染全局
WIN = re.compile(r"^window\.([A-Za-z_$][\w$]*)\s*=")


def main():
    html = open(INDEX, encoding="utf-8").read()
    files = re.findall(r'<script[^>]*src="([^"?]+)', html)

    owners = {}
    for name in files:
        path = os.path.join(WEB, name)
        if not os.path.exists(path):
            print("缺少脚本文件：%s（index.html 里引用了它）" % name)
            return 1
        for line in open(path, encoding="utf-8"):
            m = DECL.match(line) or ASSIGN.match(line) or WIN.match(line)
            if not m:
                continue
            owners.setdefault(m.group(1), []).append(name)

    dups = {k: v for k, v in owners.items() if len(set(v)) > 1}
    if not dups:
        print("全局名检查通过：%d 个脚本，无重名" % len(files))
        return 0

    print("发现跨脚本的全局重名（后加载的会覆盖前面的，且不报错）：")
    for name, files_ in sorted(dups.items()):
        print("  %-24s %s" % (name, " -> ".join(files_)))
    print("改掉其中一个的名字再打包。")
    return 1


if __name__ == "__main__":
    sys.exit(main())
