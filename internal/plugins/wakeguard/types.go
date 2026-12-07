// Package wakeguard 实现「设备唤醒」插件：
// 读取真实连接的键盘、鼠标与触控板硬件信息，管理设备管理器的
// 「允许此设备唤醒计算机」电源设置，并提供无黑窗息屏防误触护卫。
//
// 本包与校园网业务完全解耦，仅依赖标准库、sysproc 及持久化配置，
// 后续可直接迁移到独立仓库运行。
package wakeguard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sync"
)

// ParentNode 表示设备父链上的一个祖先设备节点。
type ParentNode struct {
	InstanceID string `json:"instance_id"`
	Name       string `json:"name"`
	BusDesc    string `json:"bus_desc"`
}

// RawDevice 表示从系统 PnP 树直接读取到的原始设备信息。
type RawDevice struct {
	InstanceID   string       `json:"instance_id"`
	Class        string       `json:"class"`
	FriendlyName string       `json:"friendly_name"`
	DeviceDesc   string       `json:"device_desc"`
	Manufacturer string       `json:"manufacturer"`
	Enumerator   string       `json:"enumerator"`
	BusDesc      string       `json:"bus_desc"`
	HardwareIDs  []string     `json:"hardware_ids"`
	Disabled     bool         `json:"disabled"`
	ParentID     string       `json:"parent_id"`
	ParentChain  []ParentNode `json:"parent_chain"`
}

// Endpoint 表示设备管理器中的一个独立底层接口（如单个 HID 集合）。
type Endpoint struct {
	InstanceID    string `json:"instance_id"`
	Class         string `json:"class"`
	Name          string `json:"name"`
	WakeSupported bool   `json:"wake_supported"`
	WakeEnabled   bool   `json:"wake_enabled"`
	Disabled      bool   `json:"disabled"`
	Primary       bool   `json:"primary"`
}

// DeviceGroup 表示按真实物理硬件聚合后的展示设备单元。
type DeviceGroup struct {
	StableKey           string     `json:"stable_key"`
	PhysicalRoot        string     `json:"physical_root"`
	HardwareName        string     `json:"hardware_name"`
	CustomName          string     `json:"custom_name"`
	DisplayName         string     `json:"display_name"`
	Category            string     `json:"category"` // mouse / keyboard / touchpad / input
	Transport           string     `json:"transport"` // usb / bluetooth / i2c / ps2 / acpi / other
	TransportLabel      string     `json:"transport_label"`
	HardwareCode        string     `json:"hardware_code"`
	Roles               []string   `json:"roles"`
	WakeSupported       bool       `json:"wake_supported"`
	WakeEnabled         bool       `json:"wake_enabled"`
	WakeEnabledCount    int        `json:"wake_enabled_count"`
	WakeTotalCount      int        `json:"wake_total_count"`
	GuardDisable        bool       `json:"guard_disable"`
	HasDisabledEndpoint bool       `json:"has_disabled_endpoint"`
	Endpoints           []Endpoint `json:"endpoints"`
}

// Config 为设备唤醒插件的独立持久化配置（保存在 wakeguard.json）。
type Config struct {
	Aliases              map[string]string `json:"aliases"`
	GuardTargets         map[string]bool   `json:"guard_targets"`
	GuardAlsoDisableWake bool              `json:"guard_also_disable_wake"`
}

// DefaultConfig 返回默认插件配置。
func DefaultConfig() Config {
	return Config{
		Aliases:              map[string]string{},
		GuardTargets:         map[string]bool{},
		GuardAlsoDisableWake: true,
	}
}

// ConfigStore 管理 wakeguard.json 的并发安全读写。
type ConfigStore struct {
	mu   sync.Mutex
	path string
}

// NewConfigStore 创建配置存储器。
func NewConfigStore(baseDir string) *ConfigStore {
	if baseDir == "" {
		baseDir = "."
	}
	return &ConfigStore{
		path: filepath.Join(baseDir, "wakeguard.json"),
	}
}

// Load 读取 wakeguard.json；不存在或损坏时返回默认配置。
func (s *ConfigStore) Load() Config {
	s.mu.Lock()
	defer s.mu.Unlock()

	cfg := DefaultConfig()
	data, err := os.ReadFile(s.path)
	if err != nil {
		return cfg
	}
	if err := json.Unmarshal(data, &cfg); err != nil {
		return DefaultConfig()
	}
	if cfg.Aliases == nil {
		cfg.Aliases = map[string]string{}
	}
	if cfg.GuardTargets == nil {
		cfg.GuardTargets = map[string]bool{}
	}
	return cfg
}

// Save 原子写回 wakeguard.json。
func (s *ConfigStore) Save(cfg Config) error {
	s.mu.Lock()
	defer s.mu.Unlock()

	if cfg.Aliases == nil {
		cfg.Aliases = map[string]string{}
	}
	if cfg.GuardTargets == nil {
		cfg.GuardTargets = map[string]bool{}
	}
	if err := os.MkdirAll(filepath.Dir(s.path), 0o755); err != nil {
		return err
	}
	data, err := json.MarshalIndent(cfg, "", "  ")
	if err != nil {
		return err
	}
	tmp := s.path + ".tmp"
	if err := os.WriteFile(tmp, data, 0o600); err != nil {
		return fmt.Errorf("写入插件配置失败: %w", err)
	}
	return os.Rename(tmp, s.path)
}

// Snapshot 是返回给前端的完整页面状态快照。
type Snapshot struct {
	Supported            bool          `json:"supported"`
	Elevated             bool          `json:"elevated"`
	GuardActive          bool          `json:"guard_active"`
	TotalDevices         int           `json:"total_devices"`
	WakeCapableEndpoints int           `json:"wake_capable_endpoints"`
	WakeEnabledEndpoints int           `json:"wake_enabled_endpoints"`
	DisabledCount        int           `json:"disabled_count"`
	GuardAlsoDisableWake bool          `json:"guard_also_disable_wake"`
	Devices              []DeviceGroup `json:"devices"`
	Message              string        `json:"message,omitempty"`
}

// WakeSetTask 描述需要提权执行的电源唤醒或设备恢复任务。
type WakeSetTask struct {
	Action      string   `json:"action"` // set_wake / restore_devices
	InstanceIDs []string `json:"instance_ids"`
	Enable      bool     `json:"enable"`
	BaseDir     string   `json:"base_dir,omitempty"`
	ResultFile  string   `json:"result_file"`
}

// WakeSetResult 记录提权任务执行结果。
type WakeSetResult struct {
	OK      bool     `json:"ok"`
	Updated int      `json:"updated"`
	Failed  []string `json:"failed,omitempty"`
	Error   string   `json:"error,omitempty"`
}

// GuardTask 描述息屏防误触无窗守护子进程任务。
type GuardTask struct {
	BaseDir        string   `json:"base_dir"`
	DisableIDs     []string `json:"disable_ids"`
	WakeDisableIDs []string `json:"wake_disable_ids"`
	DelaySec       int      `json:"delay_sec"`
	CancelFile     string   `json:"cancel_file"`
	StateFile      string   `json:"state_file"`
}

// GuardState 记录运行中的息屏护卫状态，确保异常退出可追溯恢复。
type GuardState struct {
	PID         int      `json:"pid"`
	Active      bool     `json:"active"`
	DisabledIDs []string `json:"disabled_ids"`
	StartedAt   string   `json:"started_at"`
}
