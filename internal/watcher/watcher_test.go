package watcher

import (
	"testing"
	"time"

	"campusautologin/internal/config"
	"campusautologin/internal/state"
)

type noopNotifier struct{}

func (noopNotifier) Notify(string, string) {}

func TestUpdateConfigWakesAndApplies(t *testing.T) {
	cfg := config.Default()
	cfg.CheckInterval = 120
	w := New(cfg, state.New(), noopNotifier{})

	next := cfg
	next.CheckInterval = 30
	next.WatchStartHour = 2
	next.WatchEndHour = 10

	// 连续两次 UpdateConfig 不应阻塞，且应向 wakeCh 发送至少一次唤醒信号
	w.UpdateConfig(next)
	w.UpdateConfig(next)

	select {
	case <-w.wakeCh:
	case <-time.After(100 * time.Millisecond):
		t.Fatalf("UpdateConfig 后未收到 wakeCh 唤醒信号")
	}

	got := w.Config()
	if got.CheckInterval != 30 || got.WatchStartHour != 2 || got.WatchEndHour != 10 {
		t.Fatalf("更新后配置不匹配: %+v", got)
	}
}

func TestIntervalAndThreshold(t *testing.T) {
	cfg := config.Default()
	cfg.WatchStartHour = 0
	cfg.WatchEndHour = 8
	cfg.CheckInterval = 60
	cfg.IdleInterval = 1800
	cfg.SuspectInterval = 15
	cfg.IntensiveEnabled = true
	cfg.IntensiveStart = "03:50"
	cfg.IntensiveEnd = "04:15"
	cfg.IntensiveInterval = 5
	cfg.IntensiveThreshold = 1

	w := New(cfg, state.New(), noopNotifier{})

	// 重点时段（04:00）
	intensiveAt := time.Date(2026, 12, 7, 4, 0, 0, 0, time.Local)
	if d := w.interval(intensiveAt); d != 5*time.Second {
		t.Errorf("重点时段间隔 = %v, 期望 5s", d)
	}
	if thr := w.threshold(intensiveAt); thr != 1 {
		t.Errorf("重点时段阈值 = %d, 期望 1", thr)
	}

	// 自动认证时段内常规在线（02:00）
	watchAt := time.Date(2026, 12, 7, 2, 0, 0, 0, time.Local)
	if d := w.interval(watchAt); d != 60*time.Second {
		t.Errorf("常规时段间隔 = %v, 期望 60s", d)
	}
	if thr := w.threshold(watchAt); thr != failureThreshold {
		t.Errorf("常规时段阈值 = %d, 期望 %d", thr, failureThreshold)
	}

	// 出现异常迹象后加密到 suspectInterval
	w.failCount = 1
	if d := w.interval(watchAt); d != 15*time.Second {
		t.Errorf("异常状态间隔 = %v, 期望 15s", d)
	}
	w.failCount = 0

	// 时段外（15:00）
	idleAt := time.Date(2026, 12, 7, 15, 0, 0, 0, time.Local)
	if d := w.interval(idleAt); d != 1800*time.Second {
		t.Errorf("时段外间隔 = %v, 期望 1800s", d)
	}
}
