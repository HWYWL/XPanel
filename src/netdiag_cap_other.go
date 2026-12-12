//go:build !linux

package main

/* 抓包靠 AF_PACKET 原始套接字，只有 Linux 有。macOS 要走 BPF、Windows 要走 Npcap，
   都不适合塞进单二进制里，这两个平台直接把替代方案告诉用户。 */

import (
	"errors"
	"net/http"
)

func ndCapUnsupported(w http.ResponseWriter) {
	fail(w, errors.New("抓包只在 Linux 上可用：macOS 用 tcpdump -i en0 -w x.pcap，Windows 用 Wireshark"))
}

func apiNDCapture(w http.ResponseWriter, r *http.Request)         { ndCapUnsupported(w) }
func apiNDCaptureStart(w http.ResponseWriter, r *http.Request)    { ndCapUnsupported(w) }
func apiNDCaptureStop(w http.ResponseWriter, r *http.Request)     { ndCapUnsupported(w) }
func apiNDCaptureDel(w http.ResponseWriter, r *http.Request)      { ndCapUnsupported(w) }
func apiNDCaptureDownload(w http.ResponseWriter, r *http.Request) { ndCapUnsupported(w) }
