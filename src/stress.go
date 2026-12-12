package main

import (
	"encoding/json"
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// CPU 压力测试：起 N 个 goroutine 满载跑，2 秒采一次温度 / 频率 / 使用率，
// 到时间或超温自动停，结果存下来给「最近几次」用。

type StressPoint struct {
	At   int64   `json:"at"`
	Temp float64 `json:"temp"`
	Freq float64 `json:"freq"`
	CPU  float64 `json:"cpu"`
}

type StressTest struct {
	ID        string        `json:"id"`
	State     string        `json:"state"` // running / paused / done / stopped / error
	Workers   int           `json:"workers"`
	TotalMs   int64         `json:"total_ms"`
	ElapsedMs int64         `json:"elapsed_ms"`
	StartedAt string        `json:"started_at"`
	Paused    bool          `json:"paused"`
	TempLimit int           `json:"temp_limit"`
	Curve     []StressPoint `json:"curve"`
	CurTemp   float64       `json:"cur_temp"`
	MaxTemp   float64       `json:"max_temp"`
	CurFreq   float64       `json:"cur_freq"`
	MinFreq   float64       `json:"min_freq"`
	MaxFreq   float64       `json:"max_freq"`
	CurCPU    float64       `json:"cur_cpu"`
	CurLoad   float64       `json:"cur_load"`
	Throttled bool          `json:"throttled"`
	OK        bool          `json:"ok"`
	Error     string        `json:"error,omitempty"`
}

var (
	stressMu          sync.Mutex
	stressCur         *StressTest
	stressStop        chan struct{}
	stressPause       atomic.Bool
	stressBusy        atomic.Bool
	stressStart       time.Time
	stressPauseAt     time.Time
	stressPausedTotal time.Duration
)

func stressFilePath() string { return dataPath("hw-stress.json") }

func loadStressHistory() []StressTest {
	var list []StressTest
	if b, err := hostReadFile(stressFilePath()); err == nil {
		_ = json.Unmarshal(b, &list)
	}
	return list
}

func saveStressHistory(t StressTest) {
	list := loadStressHistory()
	list = append([]StressTest{t}, list...)
	if len(list) > 10 {
		list = list[:10]
	}
	b, _ := json.Marshal(list)
	_ = hostWriteFile(stressFilePath(), b, 0o644)
}

func stressCopy() *StressTest {
	stressMu.Lock()
	defer stressMu.Unlock()
	if stressCur == nil {
		return nil
	}
	c := *stressCur
	c.Curve = append([]StressPoint{}, stressCur.Curve...)
	return &c
}

func startStressTest(workers, durationSec, tempLimit int) *StressTest {
	if workers < 1 {
		workers = 1
	}
	if workers > 32 {
		workers = 32
	}
	if durationSec < 10 {
		durationSec = 60
	}
	if tempLimit <= 0 {
		tempLimit = 90
	}
	stopStressTest("stopped")

	stressPause.Store(false)
	stressBusy.Store(true)
	stressStart = time.Now()
	stressPausedTotal = 0

	t := &StressTest{
		ID:        randID(),
		State:     "running",
		Workers:   workers,
		TotalMs:   int64(durationSec) * 1000,
		StartedAt: time.Now().Format("2006-01-02 15:04:05"),
		TempLimit: tempLimit,
		Curve:     []StressPoint{},
	}
	stop := make(chan struct{})
	stressMu.Lock()
	stressCur = t
	stressStop = stop
	stressMu.Unlock()

	// 满载线程：纯整数运算，pause 时让出 CPU
	for i := 0; i < workers; i++ {
		go func() {
			var x uint64 = 1
			for stressBusy.Load() {
				select {
				case <-stop:
					return
				default:
				}
				if stressPause.Load() {
					time.Sleep(50 * time.Millisecond)
					continue
				}
				for j := 0; j < 50000; j++ {
					x = x*6364136223846793005 + 1442695040888963407
					x ^= x >> 33
				}
			}
		}()
	}

	go func() {
		tick := time.NewTicker(2 * time.Second)
		defer tick.Stop()
		for {
			select {
			case <-stop:
				return
			case <-tick.C:
			}
			temp := maxTemp()
			if temp == 0 {
				if ss := hwSensorSet(); len(ss.Temps) > 0 {
					temp = ss.Temps[0].Celsius
				}
			}
			freq := hwCPUMhz()
			cpu := lastSample().CPU
			load := loadAvg1()

			stressMu.Lock()
			cur := stressCur
			if cur == nil {
				stressMu.Unlock()
				return
			}
			cur.CurTemp = round2(temp)
			if temp > cur.MaxTemp {
				cur.MaxTemp = round2(temp)
			}
			cur.CurFreq = round2(freq)
			if freq > 0 {
				if cur.MinFreq == 0 || freq < cur.MinFreq {
					cur.MinFreq = round2(freq)
				}
				if freq > cur.MaxFreq {
					cur.MaxFreq = round2(freq)
				}
			}
			cur.CurCPU = round2(cpu)
			cur.CurLoad = round2(load)
			cur.Curve = append(cur.Curve, StressPoint{At: time.Now().Unix(), Temp: round2(temp), Freq: round2(freq), CPU: round2(cpu)})
			if len(cur.Curve) > 900 {
				cur.Curve = cur.Curve[len(cur.Curve)-900:]
			}
			run := time.Since(stressStart) - stressPausedTotal
			if stressPause.Load() {
				run = stressPauseAt.Sub(stressStart) - stressPausedTotal
			}
			cur.ElapsedMs = run.Milliseconds()
			over := temp >= float64(cur.TempLimit)
			finished := cur.ElapsedMs >= cur.TotalMs
			if over {
				cur.State = "done"
				cur.Throttled = true
			} else if finished {
				cur.State = "done"
			}
			state := cur.State
			copied := *cur
			copied.Curve = append([]StressPoint{}, cur.Curve...)
			stressMu.Unlock()

			if state == "done" {
				stressBusy.Store(false)
				close(stop)
				finishStress(copied)
				return
			}
		}
	}()
	return t
}

func finishStress(t StressTest) {
	stressMu.Lock()
	if stressCur != nil && stressCur.ID == t.ID {
		stressCur.State = t.State
		stressCur.ElapsedMs = t.ElapsedMs
		if stressCur.MinFreq > 0 && stressCur.MaxFreq > 0 && stressCur.MinFreq < stressCur.MaxFreq*0.75 {
			stressCur.Throttled = true
		}
		stressCur.OK = !stressCur.Throttled
		t = *stressCur
		t.Curve = append([]StressPoint{}, stressCur.Curve...)
	}
	stressMu.Unlock()
	if t.State == "stopped" && t.ElapsedMs < 3000 {
		return
	}
	saveStressHistory(t)
}

func stopStressTest(state string) {
	stressMu.Lock()
	if stressCur == nil || stressBusy.Load() == false {
		stressMu.Unlock()
		return
	}
	stop := stressStop
	cur := stressCur
	run := time.Since(stressStart) - stressPausedTotal
	if stressPause.Load() {
		run = stressPauseAt.Sub(stressStart) - stressPausedTotal
	}
	cur.ElapsedMs = run.Milliseconds()
	cur.Curve = append([]StressPoint{}, cur.Curve...)
	if state == "" {
		state = "stopped"
	}
	cur.State = state
	copied := *cur
	stressMu.Unlock()

	stressBusy.Store(false)
	stressPause.Store(false)
	if stop != nil {
		select {
		case <-stop:
		default:
			close(stop)
		}
	}
	finishStress(copied)
}

func pauseStress(on bool) *StressTest {
	if on && !stressPause.Load() {
		stressPauseAt = time.Now()
		stressPause.Store(true)
	} else if !on && stressPause.Load() {
		stressPausedTotal += time.Since(stressPauseAt)
		stressPause.Store(false)
	}
	return stressCopy()
}

func apiStressStatus(w http.ResponseWriter, r *http.Request) {
	t := stressCopy()
	if t != nil {
		t.Paused = stressPause.Load()
		if t.Paused {
			t.ElapsedMs = (stressPauseAt.Sub(stressStart) - stressPausedTotal).Milliseconds()
		}
	}
	ok(w, map[string]any{"test": t, "live": stressBusy.Load(), "cores": srcNumCPU()})
}

func apiStressStart(w http.ResponseWriter, r *http.Request) {
	if err := requireLocal("CPU 压力测试"); err != nil {
		fail(w, err)
		return
	}
	var in struct {
		Workers   int `json:"workers"`
		Duration  int `json:"duration"`
		TempLimit int `json:"temp_limit"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	if in.Workers == 0 {
		in.Workers = 4
	}
	if in.Duration == 0 {
		in.Duration = 300
	}
	t := startStressTest(in.Workers, in.Duration, in.TempLimit)
	ok(w, map[string]any{"test": t})
}

func apiStressStop(w http.ResponseWriter, r *http.Request) {
	stopStressTest("stopped")
	ok(w, map[string]any{"test": stressCopy()})
}

func apiStressPause(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Paused bool `json:"paused"`
	}
	_ = json.NewDecoder(r.Body).Decode(&in)
	t := pauseStress(in.Paused)
	ok(w, map[string]any{"test": t})
}

func apiStressHistory(w http.ResponseWriter, r *http.Request) {
	ok(w, map[string]any{"tests": loadStressHistory()})
}
