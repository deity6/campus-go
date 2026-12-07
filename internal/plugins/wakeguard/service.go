package wakeguard

import (
	"fmt"
	"runtime"
	"strings"
)

// Service 承载设备唤醒插件的全部 RPC 操作，供宿主 api.Service 路由调用。
type Service struct {
	baseDir string
	store   *ConfigStore
}

// New 创建设备唤醒插件实例。
func New(baseDir string) *Service {
	return &Service{
		baseDir: baseDir,
		store:   NewConfigStore(baseDir),
	}
}

// Prefix 返回插件 RPC 方法前缀，确保与宿主其他模块命名完全隔离。
func (s *Service) Prefix() string {
	return "plugin.wakeguard."
}

// Call 处理前端发往插件的 RPC 请求。
func (s *Service) Call(method string, params map[string]any) (any, error) {
	switch method {
	case "plugin.wakeguard.scan":
		return s.scan(""), nil

	case "plugin.wakeguard.set_wake":
		ids := toStringSlice(params["instance_ids"])
		enable, _ := params["enable"].(bool)
		if len(ids) == 0 {
			return map[string]any{"ok": false, "error": "未指定要操作的设备接口"}, nil
		}
		res, err := SetWakeEnable(ids, enable)
		snap := s.scan("")
		if err != nil {
			return map[string]any{
				"ok":       false,
				"error":    err.Error(),
				"result":   res,
				"snapshot": snap,
			}, nil
		}
		return map[string]any{
			"ok":       true,
			"result":   res,
			"snapshot": snap,
		}, nil

	case "plugin.wakeguard.set_alias":
		key := strings.TrimSpace(toStr(params["stable_key"]))
		if key == "" {
			return map[string]any{"ok": false, "error": "缺少设备标识"}, nil
		}
		alias := trimRunes(strings.TrimSpace(toStr(params["alias"])), 32)
		cfg := s.store.Load()
		if alias == "" {
			delete(cfg.Aliases, key)
		} else {
			cfg.Aliases[key] = alias
		}
		if err := s.store.Save(cfg); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true, "snapshot": s.scan("")}, nil

	case "plugin.wakeguard.set_guard_pref":
		cfg := s.store.Load()
		if v, ok := params["also_disable_wake"].(bool); ok {
			cfg.GuardAlsoDisableWake = v
		}
		if key := strings.TrimSpace(toStr(params["stable_key"])); key != "" {
			if gd, ok := params["guard_disable"].(bool); ok {
				cfg.GuardTargets[key] = gd
			}
		}
		if err := s.store.Save(cfg); err != nil {
			return map[string]any{"ok": false, "error": err.Error()}, nil
		}
		return map[string]any{"ok": true, "snapshot": s.scan("")}, nil

	case "plugin.wakeguard.sleep_guard":
		return s.handleSleepGuard(params), nil

	case "plugin.wakeguard.restore_disabled":
		n, err := RestoreAllDisabled(s.baseDir)
		snap := s.scan("")
		if err != nil {
			return map[string]any{"ok": false, "error": err.Error(), "restored": n, "snapshot": snap}, nil
		}
		return map[string]any{"ok": true, "restored": n, "snapshot": snap}, nil
	}

	return nil, fmt.Errorf("未知插件方法: %s", method)
}

func (s *Service) handleSleepGuard(params map[string]any) map[string]any {
	cfg := s.store.Load()
	alsoWake := cfg.GuardAlsoDisableWake
	if v, ok := params["also_disable_wake"].(bool); ok {
		alsoWake = v
		cfg.GuardAlsoDisableWake = v
		_ = s.store.Save(cfg)
	}
	disablePointers := true
	if v, ok := params["disable_pointers"].(bool); ok {
		disablePointers = v
	}
	delaySec := 3
	if v, ok := params["delay_sec"].(float64); ok && v >= 1 && v <= 10 {
		delaySec = int(v)
	}

	snap := s.scan("")
	if !snap.Supported {
		return map[string]any{"ok": false, "error": "仅支持 Windows 平台"}
	}
	if snap.GuardActive {
		return map[string]any{"ok": false, "error": "息屏防误触护卫已在运行中"}
	}

	var disableIDs []string
	var wakeDisableIDs []string
	allKeyboardCount := 0
	disabledKeyboardCount := 0

	for _, dev := range snap.Devices {
		if dev.Category == "keyboard" {
			allKeyboardCount++
		}
		if disablePointers && dev.GuardDisable {
			if dev.Category == "keyboard" {
				disabledKeyboardCount++
			}
			for _, ep := range dev.Endpoints {
				if ep.Primary && !ep.Disabled {
					disableIDs = append(disableIDs, ep.InstanceID)
				}
			}
		}
		if alsoWake {
			for _, ep := range dev.Endpoints {
				if ep.WakeSupported && ep.WakeEnabled {
					wakeDisableIDs = append(wakeDisableIDs, ep.InstanceID)
				}
			}
		}
	}

	// 安全保护：绝不允许把全部键盘也一并禁用，否则用户按任意键也无法唤醒恢复鼠标
	if len(disableIDs) > 0 && allKeyboardCount > 0 && disabledKeyboardCount >= allKeyboardCount {
		return map[string]any{
			"ok":    false,
			"error": "安全拦截：至少需保留一个键盘不加入「息屏静音」，否则无法通过按键唤醒恢复设备",
		}
	}

	task := GuardTask{
		DisableIDs:     disableIDs,
		WakeDisableIDs: wakeDisableIDs,
		DelaySec:       delaySec,
	}
	if err := StartSleepGuard(s.baseDir, task); err != nil {
		return map[string]any{"ok": false, "error": err.Error(), "snapshot": s.scan("")}
	}

	return map[string]any{
		"ok":            true,
		"disabled_num":  len(disableIDs),
		"wake_off_num":  len(wakeDisableIDs),
		"delay_sec":     delaySec,
		"snapshot":      s.scan(""),
	}
}

func (s *Service) scan(msg string) Snapshot {
	if runtime.GOOS != "windows" {
		return Snapshot{Supported: false, Message: "当前仅支持 Windows 平台"}
	}

	cfg := s.store.Load()
	raw, err := EnumerateRawDevices()
	if err != nil {
		return Snapshot{
			Supported:            true,
			Elevated:             IsElevated(),
			GuardActive:          IsGuardRunning(s.baseDir),
			GuardAlsoDisableWake: cfg.GuardAlsoDisableWake,
			Message:              err.Error(),
		}
	}
	wakeMap, wErr := QueryWakeMap()
	if wakeMap == nil {
		wakeMap = map[string]bool{}
	}
	if wErr != nil && msg == "" {
		msg = wErr.Error()
	}

	groups := BuildGroups(raw, wakeMap, cfg)

	var wakeCapable, wakeEnabled, disabledCount int
	for _, g := range groups {
		wakeCapable += g.WakeTotalCount
		wakeEnabled += g.WakeEnabledCount
		for _, ep := range g.Endpoints {
			if ep.Disabled {
				disabledCount++
			}
		}
	}

	return Snapshot{
		Supported:            true,
		Elevated:             IsElevated(),
		GuardActive:          IsGuardRunning(s.baseDir),
		TotalDevices:         len(groups),
		WakeCapableEndpoints: wakeCapable,
		WakeEnabledEndpoints: wakeEnabled,
		DisabledCount:        disabledCount,
		GuardAlsoDisableWake: cfg.GuardAlsoDisableWake,
		Devices:              groups,
		Message:              msg,
	}
}

func toStr(v any) string {
	if s, ok := v.(string); ok {
		return s
	}
	return ""
}

func toStringSlice(v any) []string {
	arr, ok := v.([]any)
	if !ok {
		return nil
	}
	out := make([]string, 0, len(arr))
	for _, item := range arr {
		if s, ok := item.(string); ok && strings.TrimSpace(s) != "" {
			out = append(out, strings.TrimSpace(s))
		}
	}
	return out
}

func trimRunes(s string, max int) string {
	r := []rune(s)
	if len(r) <= max {
		return s
	}
	return string(r[:max])
}
