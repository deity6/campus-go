//go:build windows

package wakeguard

import (
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"

	"campusautologin/internal/sysproc"
)

var (
	modShell32          = windows.NewLazySystemDLL("shell32.dll")
	procShellExecuteExW = modShell32.NewProc("ShellExecuteExW")
)

const (
	seeMaskNoCloseProcess = 0x00000040
)

// shellExecuteInfoW 对应 Win64 下的 SHELLEXECUTEINFOW（112 字节）。
type shellExecuteInfoW struct {
	CbSize       uint32
	FMask        uint32
	Hwnd         windows.Handle
	LpVerb       *uint16
	LpFile       *uint16
	LpParameters *uint16
	LpDirectory  *uint16
	NShow        int32
	HInstApp     windows.Handle
	LpIDList     uintptr
	LpClass      *uint16
	HkeyClass    windows.Handle
	DwHotKey     uint32
	HMonitor     windows.Handle
	HProcess     windows.Handle
}

// IsElevated 返回当前进程是否已具备管理员权限。
func IsElevated() bool {
	return windows.GetCurrentProcessToken().IsElevated()
}

// QueryWakeMap 查询设备管理器的「允许此设备唤醒计算机」当前状态表。
// 返回 map[大写InstanceID]是否启用（键仅包含支持电源唤醒管理的设备）。
func QueryWakeMap() (map[string]bool, error) {
	script := `[Console]::OutputEncoding = [System.Text.Encoding]::UTF8; foreach($x in (Get-WmiObject -Namespace root\wmi -Class MSPower_DeviceWakeEnable)){ Write-Output ($x.InstanceName + "` + "`t" + `" + $x.Enable) }`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	sysproc.Hide(cmd)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return nil, fmt.Errorf("查询电源唤醒状态失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}
	return parseWakeTable(string(out)), nil
}

// parseWakeTable 解析 `InstanceName<TAB>Enable` 行列表，去掉尾部的 `_0` 并规范为大写。
func parseWakeTable(text string) map[string]bool {
	res := map[string]bool{}
	for _, rawLine := range strings.Split(text, "\n") {
		line := strings.TrimSpace(strings.ReplaceAll(rawLine, "\r", ""))
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		name := strings.TrimSpace(parts[0])
		name = strings.TrimSuffix(name, "_0")
		name = strings.ToUpper(name)
		if name == "" {
			continue
		}
		val := strings.EqualFold(strings.TrimSpace(parts[1]), "true")
		res[name] = val
	}
	return res
}

// applyWakeDirect 在已提权环境中修改指定设备的 WMI 电源唤醒状态。
func applyWakeDirect(instanceIDs []string, enable bool) (int, []string, error) {
	if len(instanceIDs) == 0 {
		return 0, nil, nil
	}

	var clean []string
	seen := map[string]bool{}
	for _, id := range instanceIDs {
		t := strings.TrimSpace(id)
		up := strings.ToUpper(t)
		if t != "" && !seen[up] {
			seen[up] = true
			clean = append(clean, t)
		}
	}
	if len(clean) == 0 {
		return 0, nil, nil
	}

	script := `[Console]::OutputEncoding = [System.Text.Encoding]::UTF8
$enable = ($env:WG_WAKE_ENABLE -eq '1')
$targets = @{}
foreach ($line in ($env:WG_WAKE_IDS -split "` + "`n" + `")) {
  $t = $line.Trim().ToUpperInvariant()
  if ($t) { $targets[$t + "_0"] = $true }
}
$all = Get-WmiObject -Namespace root\wmi -Class MSPower_DeviceWakeEnable
foreach ($item in $all) {
  $key = $item.InstanceName.ToUpperInvariant()
  if ($targets.ContainsKey($key)) {
    try {
      $item.Enable = $enable
      $null = $item.Put()
      Write-Output ("OK` + "`t" + `" + $item.InstanceName)
    } catch {
      Write-Output ("ERR` + "`t" + `" + $item.InstanceName + "` + "`t" + `" + $_.Exception.Message)
    }
  }
}`
	cmd := exec.Command("powershell.exe", "-NoProfile", "-NonInteractive", "-ExecutionPolicy", "Bypass", "-Command", script)
	sysproc.Hide(cmd)
	enableFlag := "0"
	if enable {
		enableFlag = "1"
	}
	cmd.Env = append(os.Environ(),
		"WG_WAKE_ENABLE="+enableFlag,
		"WG_WAKE_IDS="+strings.Join(clean, "\n"),
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		return 0, clean, fmt.Errorf("写入电源唤醒设置失败: %v (%s)", err, strings.TrimSpace(string(out)))
	}

	okSet := map[string]bool{}
	var failed []string
	for _, rawLine := range strings.Split(string(out), "\n") {
		line := strings.TrimSpace(strings.ReplaceAll(rawLine, "\r", ""))
		if line == "" {
			continue
		}
		cols := strings.SplitN(line, "\t", 3)
		if len(cols) < 2 {
			continue
		}
		id := strings.ToUpper(strings.TrimSuffix(strings.TrimSpace(cols[1]), "_0"))
		if cols[0] == "OK" {
			okSet[id] = true
		} else if cols[0] == "ERR" {
			failed = append(failed, id)
		}
	}

	// 回读验证一次，确保返回真实系统状态
	if wakeNow, qErr := QueryWakeMap(); qErr == nil {
		updated := 0
		failed = nil
		for _, id := range clean {
			up := strings.ToUpper(id)
			val, exists := wakeNow[up]
			if exists && val == enable {
				updated++
			} else if okSet[up] && !exists {
				updated++
			} else {
				failed = append(failed, id)
			}
		}
		return updated, failed, nil
	}

	return len(okSet), failed, nil
}

// SetWakeEnable 开启或关闭指定设备接口的「允许此设备唤醒计算机」开关。
// 若当前进程未提权，将通过自身以 runas + SW_HIDE 无黑窗执行。
func SetWakeEnable(instanceIDs []string, enable bool) (WakeSetResult, error) {
	if IsElevated() {
		n, failed, err := applyWakeDirect(instanceIDs, enable)
		res := WakeSetResult{OK: err == nil && len(failed) == 0, Updated: n, Failed: failed}
		if err != nil {
			res.Error = err.Error()
		}
		return res, err
	}

	return runElevatedTask(WakeSetTask{
		Action:      "set_wake",
		InstanceIDs: instanceIDs,
		Enable:      enable,
	})
}

func runElevatedTask(task WakeSetTask) (WakeSetResult, error) {
	token := randHex(6)
	taskFile := filepath.Join(os.TempDir(), "wakeguard-task-"+token+".json")
	resultFile := filepath.Join(os.TempDir(), "wakeguard-res-"+token+".json")
	task.ResultFile = resultFile
	defer os.Remove(taskFile)
	defer os.Remove(resultFile)

	data, err := json.Marshal(task)
	if err != nil {
		return WakeSetResult{}, err
	}
	if err := os.WriteFile(taskFile, data, 0o600); err != nil {
		return WakeSetResult{}, err
	}

	args := fmt.Sprintf(`--wake-set-file "%s"`, taskFile)
	proc, err := launchSelfElevated(args, true)
	if err != nil {
		return WakeSetResult{OK: false, Error: err.Error()}, err
	}
	if proc != 0 {
		defer windows.CloseHandle(proc)
		_, _ = windows.WaitForSingleObject(proc, 30000)
	}

	rawRes, readErr := os.ReadFile(resultFile)
	if readErr != nil {
		errMsg := "提权子进程未返回结果（可能被安全软件拦截）"
		return WakeSetResult{OK: false, Error: errMsg}, fmt.Errorf("%s", errMsg)
	}
	var res WakeSetResult
	if err := json.Unmarshal(rawRes, &res); err != nil {
		return WakeSetResult{OK: false, Error: "解析提权结果失败"}, err
	}
	if !res.OK && res.Error != "" {
		return res, fmt.Errorf("%s", res.Error)
	}
	return res, nil
}

// launchSelfElevated 使用 runas 以无窗口（SW_HIDE）方式拉起自身执行提权任务。
func launchSelfElevated(args string, waitHandle bool) (windows.Handle, error) {
	exe, err := os.Executable()
	if err != nil {
		return 0, err
	}
	exe, err = filepath.Abs(exe)
	if err != nil {
		return 0, err
	}

	verbPtr, _ := windows.UTF16PtrFromString("runas")
	filePtr, _ := windows.UTF16PtrFromString(exe)
	argsPtr, _ := windows.UTF16PtrFromString(args)

	var mask uint32
	if waitHandle {
		mask = seeMaskNoCloseProcess
	}
	sei := shellExecuteInfoW{
		CbSize:       uint32(unsafe.Sizeof(shellExecuteInfoW{})),
		FMask:        mask,
		LpVerb:       verbPtr,
		LpFile:       filePtr,
		LpParameters: argsPtr,
		NShow:        windows.SW_HIDE,
	}

	r, _, callErr := procShellExecuteExW.Call(uintptr(unsafe.Pointer(&sei)))
	if r == 0 {
		if errno, ok := callErr.(syscall.Errno); ok && errno == windows.ERROR_CANCELLED {
			return 0, fmt.Errorf("已取消管理员授权，未更改系统设备设置")
		}
		return 0, fmt.Errorf("请求管理员权限失败: %v", callErr)
	}
	return sei.HProcess, nil
}

// RunWakeSetFile 为提权子进程入口，执行唤醒开关或恢复禁用设备后写回结果文件。
func RunWakeSetFile(path string) int {
	raw, err := os.ReadFile(path)
	if err != nil {
		return 1
	}
	var task WakeSetTask
	if err := json.Unmarshal(raw, &task); err != nil {
		return 1
	}

	var res WakeSetResult
	switch task.Action {
	case "restore_devices":
		n, rErr := restoreDisabledDirect(task.BaseDir)
		res.Updated = n
		if rErr != nil {
			res.OK = false
			res.Error = rErr.Error()
		} else {
			res.OK = true
		}
	default:
		n, failed, sErr := applyWakeDirect(task.InstanceIDs, task.Enable)
		res.Updated = n
		res.Failed = failed
		if sErr != nil {
			res.OK = false
			res.Error = sErr.Error()
		} else if len(failed) > 0 && n == 0 {
			res.OK = false
			res.Error = "未能修改目标设备的电源唤醒设置"
		} else {
			res.OK = true
		}
	}

	if task.ResultFile != "" {
		if b, mErr := json.Marshal(res); mErr == nil {
			_ = os.WriteFile(task.ResultFile, b, 0o600)
		}
	}
	if res.OK {
		return 0
	}
	return 2
}

func randHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}
