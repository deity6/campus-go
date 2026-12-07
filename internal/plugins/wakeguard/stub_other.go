//go:build !windows

package wakeguard

import "fmt"

// IsElevated 在非 Windows 平台返回 false。
func IsElevated() bool { return false }

// EnumerateRawDevices 在非 Windows 平台返回不支持错误。
func EnumerateRawDevices() ([]RawDevice, error) {
	return nil, fmt.Errorf("设备唤醒插件仅支持 Windows 平台")
}

// QueryWakeMap 在非 Windows 平台返回空映射。
func QueryWakeMap() (map[string]bool, error) {
	return map[string]bool{}, nil
}

// SetWakeEnable 在非 Windows 平台返回不支持错误。
func SetWakeEnable(_ []string, _ bool) (WakeSetResult, error) {
	return WakeSetResult{OK: false, Error: "设备唤醒插件仅支持 Windows 平台"}, fmt.Errorf("设备唤醒插件仅支持 Windows 平台")
}

// IsGuardRunning 在非 Windows 平台返回 false。
func IsGuardRunning(_ string) bool { return false }

// StartSleepGuard 在非 Windows 平台返回不支持错误。
func StartSleepGuard(_ string, _ GuardTask) error {
	return fmt.Errorf("设备唤醒插件仅支持 Windows 平台")
}

// RestoreAllDisabled 在非 Windows 平台返回 0。
func RestoreAllDisabled(_ string) (int, error) {
	return 0, nil
}

// RunWakeSetFile 为非 Windows 桩。
func RunWakeSetFile(_ string) int { return 1 }

// RunWakeGuardFile 为非 Windows 桩。
func RunWakeGuardFile(_ string) int { return 1 }
