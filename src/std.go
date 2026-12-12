package main

// 应用更新：走飞牛应用中心自己的升级通道
//
// appcenter-cli 没有升级能力：对已安装的应用 `install-fpk` 只会回一句
// [Info]Application [x] is installed. 然后退出码 0 —— 看上去成功，实际什么都没做。
// 真正能保留数据做原地升级的，是应用中心守护进程在 unix socket 上开的 RPC：
// 先把 fpk 交给它暂存（download/task），再走 update/info + update/task，
// 最后用 common/status 盯任务。这条路和网页上点「更新」是同一套逻辑。
//
// 注意：守护进程只允许升级「本地安装」的应用。从飞牛官方商店装的应用
// （source_id 非空）会被它用 10371 拒掉，这不是 bug，也不该绕过去。

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"
)

const (
	stDaemonSock = "/var/run/com.trim.app.center.sock"

	stRouteDownloadTask   = "/rpc/v1/download/task"
	stRouteDownloadStatus = "/rpc/v1/download/status"
	stRouteUpdateInfo     = "/rpc/v1/update/info"
	stRouteUpdateTask     = "/rpc/v1/update/task"
	stRouteCommonStatus   = "/rpc/v1/common/status"

	stTaskRunning = 1
	stTaskSuccess = 2
	// 任务结束得太快时守护进程已经不认这个 id 了，它和「任务丢了」没法区分，
	// 所以这一种只能靠核对已安装版本来收尾，绝不能直接判失败
	stTaskUnknown = 5
)

type stDaemonErr struct {
	Path string
	Code int
	Msg  string
}

func (e *stDaemonErr) Error() string { return stDaemonErrText(e.Code, e.Msg) }

// stDaemonErrText 把守护进程的错误码翻成人话
func stDaemonErrText(code int, msg string) string {
	switch code {
	case 10030:
		return "应用中心说参数不对，这次操作没有生效"
	case 10100:
		return "安装包还没传到应用中心，请重试"
	case 10236, 10237:
		return "这个应用已经装过了，要升级请用「更新」"
	case 10370:
		return "已经是最新版本，不需要更新"
	case 10371:
		return "这个应用是飞牛应用中心装的，应用中心不允许用本地安装包覆盖升级；请到「应用中心」里更新它"
	case 10372:
		return "应用中心升级过程中出错，应用数据没有动，可以重启应用中心后重试"
	case 10373:
		return "升级前的检查没通过（应用可能正在运行或依赖没就绪），稍后重试"
	case 19000:
		return "安装向导里有必填项没填，请到飞牛应用中心里安装这个应用"
	case 10050:
		return "应用中心内部超时，稍后再试"
	}
	if strings.TrimSpace(msg) != "" {
		return fmt.Sprintf("应用中心返回错误 %d：%s", code, strings.TrimSpace(msg))
	}
	return fmt.Sprintf("应用中心返回错误 %d", code)
}

// stDaemonAlive 看升级通道在不在（只要 socket 在就够，调用会自己报错）
func stDaemonAlive() bool {
	fi, err := os.Stat(stDaemonSock)
	return err == nil && fi.Mode()&os.ModeSocket != 0
}

func stDaemonCall(ctx context.Context, path string, body any, out any) error {
	payload, err := json.Marshal(body)
	if err != nil {
		return fmt.Errorf("组装请求失败：%s", err.Error())
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "http://localhost"+path, bytes.NewReader(payload))
	if err != nil {
		return err
	}
	req.Header.Set("Content-Type", "application/json")

	cli := &http.Client{
		Timeout: 60 * time.Second,
		Transport: &http.Transport{
			DisableKeepAlives: true,
			DialContext: func(c context.Context, _, _ string) (net.Conn, error) {
				var d net.Dialer
				return d.DialContext(c, "unix", stDaemonSock)
			},
		},
	}
	res, err := cli.Do(req)
	if err != nil {
		return fmt.Errorf("连不上飞牛应用中心，升级没法做（%s）", stShortErr(err))
	}
	defer res.Body.Close()

	var env struct {
		Code int             `json:"code"`
		Msg  string          `json:"msg"`
		Data json.RawMessage `json:"data"`
	}
	if err := json.NewDecoder(res.Body).Decode(&env); err != nil {
		return fmt.Errorf("应用中心返回了看不懂的内容：%s", stShortErr(err))
	}
	if env.Code != 0 {
		return &stDaemonErr{Path: path, Code: env.Code, Msg: env.Msg}
	}
	if out != nil && len(env.Data) > 0 {
		if err := json.Unmarshal(env.Data, out); err != nil {
			return fmt.Errorf("解析应用中心响应失败：%s", stShortErr(err))
		}
	}
	return nil
}

type stStaged struct {
	Status      int     `json:"status"`
	Message     string  `json:"message"`
	Progress    float64 `json:"progress"`
	AppName     string  `json:"appName"`
	Version     string  `json:"version"`
	Name        string  `json:"name"`
	PackageType string  `json:"packageType"`
	Installed   bool    `json:"installed"`
	Path        string  `json:"path"`
}

// stStageFpk 把本地 fpk 交给应用中心解开识别，升级和安装都得先过这一步
func stStageFpk(ctx context.Context, pkg string, onp func(float64, string)) (*stStaged, error) {
	var task struct {
		DownloadTaskID string `json:"downloadTaskId"`
	}
	err := stDaemonCall(ctx, stRouteDownloadTask, map[string]any{
		"packageSourceType": "file",
		"path":              pkg,
		"language":          "zh-CN",
	}, &task)
	if err != nil {
		return nil, fmt.Errorf("交给应用中心失败：%s", err.Error())
	}
	if task.DownloadTaskID == "" {
		return nil, errString("应用中心没给出暂存任务号")
	}

	deadline := time.Now().Add(3 * time.Minute)
	blips := 0
	for time.Now().Before(deadline) {
		var st stStaged
		err := stDaemonCall(ctx, stRouteDownloadStatus, map[string]any{"downloadTaskId": task.DownloadTaskID}, &st)
		if err != nil {
			// 应用中心偶尔会回 10050/超时，连着几次才放弃
			blips++
			if blips > 5 {
				return nil, fmt.Errorf("查询暂存状态失败：%s", err.Error())
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(time.Second):
			}
			continue
		}
		blips = 0
		if onp != nil && st.Progress > 0 {
			onp(stPct01(st.Progress), "校验安装包")
		}
		if st.Status == stTaskSuccess {
			if st.AppName == "" || st.Version == "" {
				return nil, errString("应用中心没识别出这个安装包")
			}
			return &st, nil
		}
		if st.Status != stTaskRunning {
			msg := strings.TrimSpace(st.Message)
			if msg == "" {
				msg = "应用中心拒绝了这个安装包"
			}
			return nil, errString("安装包没通过校验：" + msg)
		}
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-time.After(800 * time.Millisecond):
		}
	}
	return nil, errString("安装包暂存超时，应用中心没响应")
}

// stPct01 守护进程的 progress 有时是 0~1，有时是 0~100，统一成 0~1
func stPct01(p float64) float64 {
	if p > 1 {
		p /= 100
	}
	if p < 0 {
		return 0
	}
	if p > 1 {
		return 1
	}
	return p
}

// stDaemonUpgrade 原地升级：暂存 -> 升级前检查 -> 升级任务 -> 盯进度 -> 核对版本
// pct 区间按 78~100 走，前面 78% 是下载
func stDaemonUpgrade(j *StJob, appName, pkg string) error {
	if !stDaemonAlive() {
		return errString("这台机器的应用中心没开升级通道，没法原地升级；请到飞牛应用中心里更新")
	}
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Minute)
	defer cancel()

	stJobSet(j, 80, "交给应用中心校验安装包")
	staged, err := stStageFpk(ctx, pkg, func(p float64, msg string) {
		stJobSet(j, 80+p*6, fmt.Sprintf("%s %d%%", msg, int(p*100)))
	})
	if err != nil {
		return err
	}
	if !staged.Installed {
		return fmt.Errorf("应用中心说 %s 还没安装，这不是升级", staged.AppName)
	}

	stJobSet(j, 87, "升级前检查")
	var info struct {
		WizardInfo struct {
			InstalledVolumeID int `json:"installedVolumeID"`
		} `json:"wizardInfo"`
	}
	if err := stDaemonCall(ctx, stRouteUpdateInfo, map[string]any{
		"appName":       staged.AppName,
		"updateVersion": staged.Version,
		"packageType":   staged.PackageType,
		"language":      "zh-CN",
	}, &info); err != nil {
		return err
	}
	vol := info.WizardInfo.InstalledVolumeID
	if vol <= 0 {
		return errString("没查到应用当前所在的存储卷，为了不动数据，这次升级先停下")
	}

	stJobSet(j, 90, "应用中心正在升级")
	var task struct {
		TaskID string `json:"taskId"`
	}
	if err := stDaemonCall(ctx, stRouteUpdateTask, map[string]any{
		"appName":       staged.AppName,
		"updateVersion": staged.Version,
		"packageType":   staged.PackageType,
		"systemParameters": map[string]any{
			"agreedToProtocol": true,
			"installVolumeID":  vol,
			"dataVolumeId":     vol,
			"immediateStart":   false,
		},
		"customParameters": []any{},
		"language":         "zh-CN",
	}, &task); err != nil {
		return err
	}
	if task.TaskID == "" {
		return errString("应用中心没给出升级任务号")
	}

	target := staged.Version
	if err := stDaemonWait(ctx, j, task.TaskID, func() bool {
		return stInstalledVersion(appName) == target
	}); err != nil {
		return err
	}

	stJobSet(j, 98, "核对升级结果")
	if got := stInstalledVersion(appName); got != target {
		return fmt.Errorf("应用中心说升级完成，但本机版本还是 %s（目标 %s），请到应用中心看一眼", stNone(got), target)
	}
	stCleanStaged(staged.Path)
	return nil
}

// stDaemonWait 盯任务到结束。任务丢了不算失败，改用 verify 判断真实结果
func stDaemonWait(ctx context.Context, j *StJob, taskID string, verify func() bool) error {
	deadline := time.Now().Add(15 * time.Minute)
	var lastErr error
	for time.Now().Before(deadline) {
		var st struct {
			Status     int     `json:"status"`
			Message    string  `json:"message"`
			Progress   float64 `json:"progress"`
			OutputText string  `json:"outputText"`
		}
		err := stDaemonCall(ctx, stRouteCommonStatus, map[string]any{"taskId": taskID}, &st)
		if err != nil {
			// 读不到状态不代表任务失败，忍一会儿再试
			lastErr = err
			select {
			case <-ctx.Done():
				return errString("等升级结果时和应用程序中心断开了，请到「应用中心」看结果")
			case <-time.After(2 * time.Second):
			}
			continue
		}
		lastErr = nil
		switch st.Status {
		case stTaskSuccess:
			return nil
		case stTaskRunning:
			if st.Progress > 0 {
				p := stPct01(st.Progress)
				stJobSet(j, 90+p*8, fmt.Sprintf("应用中心正在升级 %d%%", int(p*100)))
			} else if strings.TrimSpace(st.Message) != "" {
				stJobSet(j, 92, strings.TrimSpace(st.Message))
			}
		case stTaskUnknown:
			if verify != nil && verify() {
				return nil
			}
			return errString("应用中心已经不认这个升级任务了，请到「应用中心」确认结果")
		default:
			detail := strings.TrimSpace(st.Message)
			if detail == "" {
				detail = strings.TrimSpace(st.OutputText)
			}
			if detail == "" {
				detail = fmt.Sprintf("状态 %d", st.Status)
			}
			return errString("升级失败：" + detail)
		}
		select {
		case <-ctx.Done():
			return errString("升级超时，请到「应用中心」看结果")
		case <-time.After(1500 * time.Millisecond):
		}
	}
	if lastErr != nil {
		return fmt.Errorf("一直查不到升级进度：%s", stShortErr(lastErr))
	}
	return errString("升级超过 15 分钟还没结束，请到「应用中心」看结果")
}

// stCleanStaged 删掉应用中心解开的临时包：它自己从不回收
func stCleanStaged(p string) {
	clean := filepath.Clean(strings.TrimSpace(p))
	if clean == "" || clean == "." || !filepath.IsAbs(clean) {
		return
	}
	if !strings.Contains(clean, "/appcenter-downloads/") || !strings.HasSuffix(clean, "-tpk") {
		return
	}
	_ = os.RemoveAll(clean)
}

func stInstalledVersion(name string) string {
	for _, a := range installedApps() {
		if strings.EqualFold(a.Name, name) {
			return a.Version
		}
	}
	return ""
}

func stNone(s string) string {
	if strings.TrimSpace(s) == "" {
		return "未知"
	}
	return s
}
