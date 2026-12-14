//go:build ohos

package main

// c-shared / c-archive 都要求 package main 有 main 函数。鸿蒙这边真正的入口是
// ohos.go 里的 XPStart（由 ArkTS 通过 NAPI 调用），这里留空即可。
func main() {}
