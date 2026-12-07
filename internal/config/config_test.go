package config

import (
	"path/filepath"
	"testing"
)

func TestInWatchWindow(t *testing.T) {
	// 常规时段 00:00-08:00
	c := Config{WatchStartHour: 0, WatchEndHour: 8}
	if !c.InWatchWindow(0) || !c.InWatchWindow(7) {
		t.Errorf("0 和 7 点应在 0-8 时段内")
	}
	if c.InWatchWindow(8) || c.InWatchWindow(23) {
		t.Errorf("8 和 23 点不应在 0-8 时段内")
	}

	// 全天时段
	allDay := Config{WatchStartHour: 0, WatchEndHour: 0}
	if !allDay.InWatchWindow(15) {
		t.Errorf("全天时段任意小时应返回 true")
	}

	// 跨零点时段 22:00-06:00
	cross := Config{WatchStartHour: 22, WatchEndHour: 6}
	if !cross.InWatchWindow(23) || !cross.InWatchWindow(2) || cross.InWatchWindow(12) {
		t.Errorf("跨零点时段判定错误")
	}
}

func TestInIntensiveWindow(t *testing.T) {
	// 跨零点且在自动认证时段内
	c := Config{
		WatchStartHour:   23,
		WatchEndHour:     7,
		IntensiveEnabled: true,
		IntensiveStart:   "23:50",
		IntensiveEnd:     "00:20",
	}
	if !c.InIntensiveWindow(23*60+55, 23) {
		t.Errorf("23:55 应在重点时段内")
	}
	if !c.InIntensiveWindow(10, 0) {
		t.Errorf("00:10 应在跨零点重点时段内")
	}
	if c.InIntensiveWindow(25, 0) {
		t.Errorf("00:25 不应在重点时段内")
	}

	// 超过 60 分钟上限时自动截断为 60 分钟
	cLong := Config{
		WatchStartHour:   0,
		WatchEndHour:     8,
		IntensiveEnabled: true,
		IntensiveStart:   "03:00",
		IntensiveEnd:     "05:30",
	}
	s, e, ok := cLong.IntensiveSpan()
	if !ok || s != 180 || e != 240 {
		t.Fatalf("超长重点时段截断结果错误: ok=%v s=%d e=%d", ok, s, e)
	}
}

func TestSaveAndLoadRoundTrip(t *testing.T) {
	cfgPath := filepath.Join(t.TempDir(), "config.json")
	t.Setenv("CAMPUS_CONFIG", cfgPath)

	in := Default()
	in.Gateway = "10.0.253.14"
	in.Account = "20250001"
	in.Password = "secret-pass"
	in.WatchStartHour = 1
	in.WatchEndHour = 9
	in.IdleInterval = 3600
	in.PrivacyNameLevel = 2
	in.PrivacyNetMasked = false
	in.CustomName = "测试称呼"
	in.TourDone = true

	if err := Save(in); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	out := Load()
	if out.Gateway != in.Gateway || out.Account != in.Account || out.Password != in.Password {
		t.Fatalf("账号凭据往返不一致: got=%+v want=%+v", out, in)
	}
	if out.WatchStartHour != 1 || out.WatchEndHour != 9 || out.IdleInterval != 3600 {
		t.Fatalf("时段配置往返不一致: got=%+v", out)
	}
	if out.PrivacyNameLevel != 2 || out.PrivacyNetMasked != false || out.CustomName != "测试称呼" || !out.TourDone {
		t.Fatalf("界面偏好往返不一致: got=%+v", out)
	}
}
