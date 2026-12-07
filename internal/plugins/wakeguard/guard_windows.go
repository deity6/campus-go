//go:build windows

package wakeguard

import (
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"campusautologin/internal/sysproc"
)

var (
	procSetWindowsHookExW   = modUser32.NewProc("SetWindowsHookExW")
	procUnhookWindowsHookEx = modUser32.NewProc("UnhookWindowsHookEx")
	procCallNextHookEx      = modUser32.NewProc("CallNextHookEx")
	procGetMessageW         = modUser32.NewProc("GetMessageW")
	procTranslateMessage    = modUser32.NewProc("TranslateMessage")
	procDispatchMessageW    = modUser32.NewProc("DispatchMessageW")
	procPostQuitMessage     = modUser32.NewProc("PostQuitMessage")
	procSetTimer            = modUser32.NewProc("SetTimer")
	procKillTimer           = modUser32.NewProc("KillTimer")
	procGetModuleHandleW    = windows.NewLazySystemDLL("kernel32.dll").NewProc("GetModuleHandleW")
)

const (
	whKeyboardLL = 13
	wmKeyDown    = 0x0100
	wmSysKeyDown = 0x0104
	wmTimer      = 0x0113
	llkhfInject  = 0x00000010
)

type kbdLLHookStruct struct {
	VkCode      uint32
	ScanCode    uint32
	Flags       uint32
	Time        uint32
	DwExtraInfo uintptr
}

type winMsg struct {
	Hwnd     windows.Handle
	Message  uint32
	WParam   uintptr
	LParam   uintptr
	Time     uint32
	PtX      int32
	PtY      int32
	LPrivate uint32
}

func guardStatePath(baseDir string) string {
	return filepath.Join(baseDir, "wakeguard_guard.json")
}

func guardCancelPath(baseDir string) string {
	return filepath.Join(baseDir, "wakeguard_cancel.flag")
}

// IsGuardRunning 检查息屏防误触护卫进程是否仍在运行。
func IsGuardRunning(baseDir string) bool {
	data, err := os.ReadFile(guardStatePath(baseDir))
	if err != nil {
		return false
	}
	var st GuardState
	if json.Unmarshal(data, &st) != nil || !st.Active || st.PID <= 0 {
		return false
	}
	h, err := windows.OpenProcess(windows.PROCESS_QUERY_LIMITED_INFORMATION, false, uint32(st.PID))
	if err != nil {
		return false
	}
	defer windows.CloseHandle(h)
	var code uint32
	if err := windows.GetExitCodeProcess(h, &code); err != nil {
		return false
	}
	const stillActive = 259
	return code == stillActive
}

// StartSleepGuard 启动无黑窗「息屏防误触」护卫子进程。
func StartSleepGuard(baseDir string, task GuardTask) error {
	if baseDir == "" {
		baseDir = "."
	}
	_ = os.MkdirAll(baseDir, 0o755)
	_ = os.Remove(guardCancelPath(baseDir))

	task.BaseDir = baseDir
	task.CancelFile = guardCancelPath(baseDir)
	task.StateFile = guardStatePath(baseDir)
	if task.DelaySec <= 0 {
		task.DelaySec = 3
	}

	taskFile := filepath.Join(os.TempDir(), "wakeguard-guard-"+randHex(6)+".json")
	data, err := json.Marshal(task)
	if err != nil {
		return err
	}
	if err := os.WriteFile(taskFile, data, 0o600); err != nil {
		return err
	}

	if IsElevated() {
		exe, eErr := os.Executable()
		if eErr != nil {
			_ = os.Remove(taskFile)
			return eErr
		}
		cmd := exec.Command(exe, "--wake-guard-file", taskFile)
		sysproc.Hide(cmd)
		if sErr := cmd.Start(); sErr != nil {
			_ = os.Remove(taskFile)
			return fmt.Errorf("启动护卫进程失败: %v", sErr)
		}
		return nil
	}

	args := fmt.Sprintf(`--wake-guard-file "%s"`, taskFile)
	proc, err := launchSelfElevated(args, false)
	if err != nil {
		_ = os.Remove(taskFile)
		return err
	}
	if proc != 0 {
		_ = windows.CloseHandle(proc)
	}
	return nil
}

// RunWakeGuardFile 是无控制台窗口的「息屏防误触」守护子进程主体。
// 流程：禁用目标电源唤醒 -> 倒计时 -> 禁用目标鼠标/触控板 -> 关屏 -> 等待真实物理按键或取消信号 -> 恢复全部设备。
func RunWakeGuardFile(path string) int {
	defer os.Remove(path)

	raw, err := os.ReadFile(path)
	if err != nil {
		return 1
	}
	var task GuardTask
	if err := json.Unmarshal(raw, &task); err != nil {
		return 1
	}

	// 仅在独立单线程上执行窗口消息循环，保证 WH_KEYBOARD_LL 与 SetTimer 正常工作
	runtime.LockOSThread()
	defer runtime.UnlockOSThread()

	state := GuardState{
		PID:       os.Getpid(),
		Active:    true,
		StartedAt: time.Now().Format("2006-01-02 15:04:05"),
	}
	saveGuardState(task.StateFile, state)
	defer func() {
		_ = os.Remove(task.StateFile)
		_ = os.Remove(task.CancelFile)
	}()

	// 1. 延迟期间允许外部立即取消
	for i := 0; i < task.DelaySec*10; i++ {
		if fileExists(task.CancelFile) {
			return 0
		}
		time.Sleep(100 * time.Millisecond)
	}

	// 2. 如勾选「同时禁止唤醒」，先关闭目标设备的电源唤醒开关
	if len(task.WakeDisableIDs) > 0 {
		_, _, _ = applyWakeDirect(task.WakeDisableIDs, false)
	}

	// 3. 禁用目标指针设备，并即时写入状态文件以便异常重启恢复
	var disabled []string
	defer func() {
		for _, id := range disabled {
			_ = SetDeviceEnabled(id, true)
		}
	}()

	for _, id := range task.DisableIDs {
		if err := SetDeviceEnabled(id, false); err == nil {
			disabled = append(disabled, id)
		}
	}
	state.DisabledIDs = disabled
	saveGuardState(task.StateFile, state)

	// 4. 熄灭显示器，同时忽略 1500ms 内的惯性操作输入
	time.Sleep(350 * time.Millisecond)
	_ = MonitorOff()
	readyAt := time.Now().Add(1500 * time.Millisecond)

	// 如果没有任何设备被禁用且仅要求纯关屏，不必挂键盘死等
	if len(disabled) == 0 {
		return 0
	}

	// 5. 安装低级键盘钩子，等待真实物理键盘按键或取消文件信号（不设自动过期，整晚守护）
	var armed atomic.Bool
	cb := windows.NewCallback(func(nCode int32, wParam, lParam uintptr) uintptr {
		if nCode >= 0 && (wParam == wmKeyDown || wParam == wmSysKeyDown) && !armed.Load() {
			if time.Now().After(readyAt) && lParam != 0 {
				kb := (*kbdLLHookStruct)(unsafe.Pointer(lParam))
				if (kb.Flags & llkhfInject) == 0 {
					armed.Store(true)
					procPostQuitMessage.Call(0)
				}
			}
		}
		r, _, _ := procCallNextHookEx.Call(0, uintptr(nCode), wParam, lParam)
		return r
	})

	hmod, _, _ := procGetModuleHandleW.Call(0)
	hook, _, _ := procSetWindowsHookExW.Call(whKeyboardLL, cb, hmod, 0)
	if hook == 0 {
		// 钩子安装失败，立即由 defer 恢复全部已禁用设备，防止鼠标锁死
		return 3
	}
	defer procUnhookWindowsHookEx.Call(hook)

	timerID, _, _ := procSetTimer.Call(0, 0, 400, 0)
	if timerID != 0 {
		defer procKillTimer.Call(0, timerID)
	}

	var msg winMsg
	for {
		r, _, _ := procGetMessageW.Call(uintptr(unsafe.Pointer(&msg)), 0, 0, 0)
		if int32(r) <= 0 {
			break
		}
		if msg.Message == wmTimer && fileExists(task.CancelFile) {
			break
		}
		procTranslateMessage.Call(uintptr(unsafe.Pointer(&msg)))
		procDispatchMessageW.Call(uintptr(unsafe.Pointer(&msg)))
	}

	return 0
}

// RestoreAllDisabled 向运行中的护卫发取消信号，并恢复所有被禁用的键盘/鼠标设备。
func RestoreAllDisabled(baseDir string) (int, error) {
	if baseDir != "" {
		_ = os.WriteFile(guardCancelPath(baseDir), []byte("cancel"), 0o600)
		// 若护卫正在运行，先稍等其自行退出并释放设备
		for i := 0; i < 10; i++ {
			if !IsGuardRunning(baseDir) {
				break
			}
			time.Sleep(150 * time.Millisecond)
		}
	}

	if IsElevated() {
		return restoreDisabledDirect(baseDir)
	}

	// 检查是否真有需要提权恢复的残余禁用设备，避免无意义弹 UAC
	targets := collectDisabledTargets(baseDir)
	if len(targets) == 0 {
		if baseDir != "" {
			_ = os.Remove(guardStatePath(baseDir))
			_ = os.Remove(guardCancelPath(baseDir))
		}
		return 0, nil
	}

	res, err := runElevatedTask(WakeSetTask{
		Action:  "restore_devices",
		BaseDir: baseDir,
	})
	return res.Updated, err
}

func collectDisabledTargets(baseDir string) []string {
	seen := map[string]bool{}
	var targets []string
	add := func(id string) {
		up := strings.ToUpper(strings.TrimSpace(id))
		if up != "" && !seen[up] {
			seen[up] = true
			targets = append(targets, id)
		}
	}

	if baseDir != "" {
		if raw, err := os.ReadFile(guardStatePath(baseDir)); err == nil {
			var st GuardState
			if json.Unmarshal(raw, &st) == nil {
				for _, id := range st.DisabledIDs {
					add(id)
				}
			}
		}
	}
	if ids, err := ListDisabledInputDeviceIDs(); err == nil {
		for _, id := range ids {
			add(id)
		}
	}
	return targets
}

func restoreDisabledDirect(baseDir string) (int, error) {
	targets := collectDisabledTargets(baseDir)
	restored := 0
	var lastErr error
	for _, id := range targets {
		if err := SetDeviceEnabled(id, true); err != nil {
			lastErr = err
		} else {
			restored++
		}
	}
	if baseDir != "" && lastErr == nil {
		_ = os.Remove(guardStatePath(baseDir))
		_ = os.Remove(guardCancelPath(baseDir))
	}
	return restored, lastErr
}

func saveGuardState(path string, st GuardState) {
	if path == "" {
		return
	}
	if b, err := json.MarshalIndent(st, "", "  "); err == nil {
		_ = os.WriteFile(path, b, 0o600)
	}
}

func fileExists(path string) bool {
	if path == "" {
		return false
	}
	_, err := os.Stat(path)
	return err == nil
}
