//go:build windows

package wakeguard

import (
	"fmt"
	"strings"
	"unicode/utf16"
	"unsafe"

	"golang.org/x/sys/windows"
)

var (
	modSetupAPI = windows.NewLazySystemDLL("setupapi.dll")
	modCfgMgr32 = windows.NewLazySystemDLL("cfgmgr32.dll")
	modUser32   = windows.NewLazySystemDLL("user32.dll")
)

var (
	procSetupDiGetClassDevsW        = modSetupAPI.NewProc("SetupDiGetClassDevsW")
	procSetupDiEnumDeviceInfo       = modSetupAPI.NewProc("SetupDiEnumDeviceInfo")
	procSetupDiDestroyDeviceInfo    = modSetupAPI.NewProc("SetupDiDestroyDeviceInfoList")
	procSetupDiGetDeviceInstanceIDW = modSetupAPI.NewProc("SetupDiGetDeviceInstanceIdW")
	procSetupDiSetClassInstallW     = modSetupAPI.NewProc("SetupDiSetClassInstallParamsW")
	procSetupDiCallClassInstaller   = modSetupAPI.NewProc("SetupDiCallClassInstaller")

	procCMGetParent          = modCfgMgr32.NewProc("CM_Get_Parent")
	procCMGetDeviceIDW       = modCfgMgr32.NewProc("CM_Get_Device_IDW")
	procCMGetDevNodePropW    = modCfgMgr32.NewProc("CM_Get_DevNode_PropertyW")
	procCMGetDevNodeStatus   = modCfgMgr32.NewProc("CM_Get_DevNode_Status")
	procSendMessageTimeoutW  = modUser32.NewProc("SendMessageTimeoutW")
)

const (
	digcfPresent    = 0x00000002
	digcfAllClasses = 0x00000004

	difPropertyChange = 0x00000012
	dicsEnable        = 0x00000001
	dicsDisable       = 0x00000002
	dicsFlagGlobal    = 0x00000001

	crSuccess     = 0x00000000
	crBufferSmall = 0x0000001A

	devpropTypeString     = 0x00000012
	devpropTypeStringList = 0x00002012

	dnHasProblem   = 0x00000400
	cmProbDisabled = 22

	wmSysCommand   = 0x0112
	scMonitorPower = 0xF170
	smtoAbortHung  = 0x0002
	hwndBroadcast  = ^uintptr(0) // (HWND)0xFFFF -> HWND_BROADCAST = 0xFFFF
)

// spDevInfoData 对应 Win64 8 字节对齐下的 SP_DEVINFO_DATA（32 字节）。
type spDevInfoData struct {
	CbSize    uint32
	ClassGuid windows.GUID
	DevInst   uint32
	Reserved  uintptr
}

type spClassInstallHeader struct {
	CbSize          uint32
	InstallFunction uint32
}

type spPropChangeParams struct {
	ClassInstallHeader spClassInstallHeader
	StateChange        uint32
	Scope              uint32
	HwProfile          uint32
}

type devPropKey struct {
	Fmtid windows.GUID
	Pid   uint32
}

var (
	// {A45C254E-DF1C-4EFD-8020-67D146A850E0}
	guidDevPKey = windows.GUID{
		Data1: 0xA45C254E,
		Data2: 0xDF1C,
		Data3: 0x4EFD,
		Data4: [8]byte{0x80, 0x20, 0x67, 0xD1, 0x46, 0xA8, 0x50, 0xE0},
	}
	// {B725F130-47EF-101A-A5F1-02608C9EEBAC}
	guidDevName = windows.GUID{
		Data1: 0xB725F130,
		Data2: 0x47EF,
		Data3: 0x101A,
		Data4: [8]byte{0xA5, 0xF1, 0x02, 0x60, 0x8C, 0x9E, 0xEB, 0xAC},
	}
	// {540B947E-8B40-45BC-A8A2-6A0B894CBDA2}
	guidBusDesc = windows.GUID{
		Data1: 0x540B947E,
		Data2: 0x8B40,
		Data3: 0x45BC,
		Data4: [8]byte{0xA8, 0xA2, 0x6A, 0x0B, 0x89, 0x4C, 0xBD, 0xA2},
	}

	keyDeviceDesc   = devPropKey{Fmtid: guidDevPKey, Pid: 2}
	keyHardwareIDs  = devPropKey{Fmtid: guidDevPKey, Pid: 3}
	keyClass        = devPropKey{Fmtid: guidDevPKey, Pid: 9}
	keyManufacturer = devPropKey{Fmtid: guidDevPKey, Pid: 13}
	keyFriendlyName = devPropKey{Fmtid: guidDevPKey, Pid: 14}
	keyEnumerator   = devPropKey{Fmtid: guidDevPKey, Pid: 24}
	keyDisplayName  = devPropKey{Fmtid: guidDevName, Pid: 10}
	keyBusDesc      = devPropKey{Fmtid: guidBusDesc, Pid: 4}
)

// EnumerateRawDevices 扫描当前连接的所有 Keyboard、Mouse 与 HIDClass 节点及父设备链。
func EnumerateRawDevices() ([]RawDevice, error) {
	devs, _, err := procSetupDiGetClassDevsW.Call(0, 0, 0, digcfAllClasses|digcfPresent)
	if devs == uintptr(windows.InvalidHandle) || devs == 0 {
		return nil, fmt.Errorf("枚举设备树失败: %v", err)
	}
	defer procSetupDiDestroyDeviceInfo.Call(devs)

	var out []RawDevice
	var did spDevInfoData
	did.CbSize = uint32(unsafe.Sizeof(did))
	idBuf := make([]uint16, 512)

	for i := uint32(0); ; i++ {
		r, _, _ := procSetupDiEnumDeviceInfo.Call(devs, uintptr(i), uintptr(unsafe.Pointer(&did)))
		if r == 0 {
			break
		}
		className := readDevNodeString(did.DevInst, &keyClass)
		if !strings.EqualFold(className, "Keyboard") &&
			!strings.EqualFold(className, "Mouse") &&
			!strings.EqualFold(className, "HIDClass") {
			continue
		}

		rID, _, _ := procSetupDiGetDeviceInstanceIDW.Call(
			devs,
			uintptr(unsafe.Pointer(&did)),
			uintptr(unsafe.Pointer(&idBuf[0])),
			uintptr(len(idBuf)),
			0,
		)
		if rID == 0 {
			continue
		}
		instID := windows.UTF16ToString(idBuf)
		if instID == "" {
			continue
		}

		raw := RawDevice{
			InstanceID:   instID,
			Class:        className,
			FriendlyName: readDevNodeString(did.DevInst, &keyFriendlyName),
			DeviceDesc:   readDevNodeString(did.DevInst, &keyDeviceDesc),
			Manufacturer: readDevNodeString(did.DevInst, &keyManufacturer),
			Enumerator:   readDevNodeString(did.DevInst, &keyEnumerator),
			BusDesc:      readDevNodeString(did.DevInst, &keyBusDesc),
			HardwareIDs:  readDevNodeStringList(did.DevInst, &keyHardwareIDs),
			Disabled:     isDevNodeDisabled(did.DevInst),
		}

		// 沿父节点向上读取最多 4 层，提取总线汇报的真实设备产品名
		cur := did.DevInst
		for depth := 0; depth < 4; depth++ {
			var parent uint32
			cr, _, _ := procCMGetParent.Call(uintptr(unsafe.Pointer(&parent)), uintptr(cur), 0)
			if cr != crSuccess || parent == 0 {
				break
			}
			pid := readDevNodeID(parent)
			if pid == "" {
				break
			}
			if depth == 0 {
				raw.ParentID = pid
			}
			pName := firstNonEmpty(
				readDevNodeString(parent, &keyDisplayName),
				readDevNodeString(parent, &keyFriendlyName),
				readDevNodeString(parent, &keyDeviceDesc),
			)
			pBus := readDevNodeString(parent, &keyBusDesc)
			raw.ParentChain = append(raw.ParentChain, ParentNode{
				InstanceID: pid,
				Name:       pName,
				BusDesc:    pBus,
			})
			cur = parent
		}

		out = append(out, raw)
	}

	return out, nil
}

// ListDisabledInputDeviceIDs 列出当前在设备管理器中被禁用的所有键盘/鼠标接口 ID。
func ListDisabledInputDeviceIDs() ([]string, error) {
	devs, _, err := procSetupDiGetClassDevsW.Call(0, 0, 0, digcfAllClasses)
	if devs == uintptr(windows.InvalidHandle) || devs == 0 {
		return nil, fmt.Errorf("枚举设备树失败: %v", err)
	}
	defer procSetupDiDestroyDeviceInfo.Call(devs)

	var out []string
	var did spDevInfoData
	did.CbSize = uint32(unsafe.Sizeof(did))
	idBuf := make([]uint16, 512)

	for i := uint32(0); ; i++ {
		r, _, _ := procSetupDiEnumDeviceInfo.Call(devs, uintptr(i), uintptr(unsafe.Pointer(&did)))
		if r == 0 {
			break
		}
		className := readDevNodeString(did.DevInst, &keyClass)
		if !strings.EqualFold(className, "Keyboard") && !strings.EqualFold(className, "Mouse") {
			continue
		}
		if !isDevNodeDisabled(did.DevInst) {
			continue
		}
		rID, _, _ := procSetupDiGetDeviceInstanceIDW.Call(
			devs,
			uintptr(unsafe.Pointer(&did)),
			uintptr(unsafe.Pointer(&idBuf[0])),
			uintptr(len(idBuf)),
			0,
		)
		if rID != 0 {
			if id := windows.UTF16ToString(idBuf); id != "" {
				out = append(out, id)
			}
		}
	}
	return out, nil
}

// SetDeviceEnabled 在设备管理器中启用或禁用精确匹配的设备接口（需要管理员权限）。
func SetDeviceEnabled(instanceID string, enable bool) error {
	target := strings.TrimSpace(instanceID)
	if target == "" {
		return fmt.Errorf("设备实例 ID 不能为空")
	}

	var flags uintptr = digcfAllClasses
	if !enable {
		flags |= digcfPresent
	}
	devs, _, err := procSetupDiGetClassDevsW.Call(0, 0, 0, flags)
	if devs == uintptr(windows.InvalidHandle) || devs == 0 {
		return fmt.Errorf("打开设备列表失败: %v", err)
	}
	defer procSetupDiDestroyDeviceInfo.Call(devs)

	var did spDevInfoData
	did.CbSize = uint32(unsafe.Sizeof(did))
	idBuf := make([]uint16, 512)

	for i := uint32(0); ; i++ {
		r, _, _ := procSetupDiEnumDeviceInfo.Call(devs, uintptr(i), uintptr(unsafe.Pointer(&did)))
		if r == 0 {
			break
		}
		rID, _, _ := procSetupDiGetDeviceInstanceIDW.Call(
			devs,
			uintptr(unsafe.Pointer(&did)),
			uintptr(unsafe.Pointer(&idBuf[0])),
			uintptr(len(idBuf)),
			0,
		)
		if rID == 0 {
			continue
		}
		id := windows.UTF16ToString(idBuf)
		if !strings.EqualFold(id, target) {
			continue
		}

		state := uint32(dicsDisable)
		if enable {
			state = dicsEnable
		}
		pcp := spPropChangeParams{
			ClassInstallHeader: spClassInstallHeader{
				CbSize:          uint32(unsafe.Sizeof(spClassInstallHeader{})),
				InstallFunction: difPropertyChange,
			},
			StateChange: state,
			Scope:       dicsFlagGlobal,
			HwProfile:   0,
		}
		r1, _, e1 := procSetupDiSetClassInstallW.Call(
			devs,
			uintptr(unsafe.Pointer(&did)),
			uintptr(unsafe.Pointer(&pcp)),
			unsafe.Sizeof(pcp),
		)
		if r1 == 0 {
			return fmt.Errorf("设置设备安装参数失败 (%s): %v", target, e1)
		}
		r2, _, e2 := procSetupDiCallClassInstaller.Call(
			difPropertyChange,
			devs,
			uintptr(unsafe.Pointer(&did)),
		)
		if r2 == 0 {
			return fmt.Errorf("变更设备状态失败 (%s): %v", target, e2)
		}
		return nil
	}

	return fmt.Errorf("未找到设备: %s", target)
}

// MonitorOff 向系统广播关闭显示器指令（仅熄屏，不休眠，保持网络和后台持续运行）。
func MonitorOff() error {
	var res uintptr
	// HWND_BROADCAST 在 Win32 中固定为 0xFFFF
	r, _, err := procSendMessageTimeoutW.Call(
		0xFFFF,
		wmSysCommand,
		scMonitorPower,
		2,
		smtoAbortHung,
		2000,
		uintptr(unsafe.Pointer(&res)),
	)
	if r == 0 {
		return fmt.Errorf("发送关屏消息失败: %v", err)
	}
	return nil
}

func isDevNodeDisabled(devInst uint32) bool {
	var status, problem uint32
	cr, _, _ := procCMGetDevNodeStatus.Call(
		uintptr(unsafe.Pointer(&status)),
		uintptr(unsafe.Pointer(&problem)),
		uintptr(devInst),
		0,
	)
	if cr != crSuccess {
		return false
	}
	return (status&dnHasProblem) != 0 && problem == cmProbDisabled
}

func readDevNodeID(devInst uint32) string {
	buf := make([]uint16, 512)
	cr, _, _ := procCMGetDeviceIDW.Call(uintptr(devInst), uintptr(unsafe.Pointer(&buf[0])), uintptr(len(buf)), 0)
	if cr != crSuccess {
		return ""
	}
	return windows.UTF16ToString(buf)
}

func readDevNodeRaw(devInst uint32, key *devPropKey) (uint32, []byte) {
	var propType uint32
	var size uint32
	cr, _, _ := procCMGetDevNodePropW.Call(
		uintptr(devInst),
		uintptr(unsafe.Pointer(key)),
		uintptr(unsafe.Pointer(&propType)),
		0,
		uintptr(unsafe.Pointer(&size)),
		0,
	)
	if cr != crBufferSmall || size == 0 {
		return 0, nil
	}
	buf := make([]byte, size)
	cr, _, _ = procCMGetDevNodePropW.Call(
		uintptr(devInst),
		uintptr(unsafe.Pointer(key)),
		uintptr(unsafe.Pointer(&propType)),
		uintptr(unsafe.Pointer(&buf[0])),
		uintptr(unsafe.Pointer(&size)),
		0,
	)
	if cr != crSuccess {
		return 0, nil
	}
	return propType, buf[:size]
}

func readDevNodeString(devInst uint32, key *devPropKey) string {
	propType, buf := readDevNodeRaw(devInst, key)
	if len(buf) < 2 || propType != devpropTypeString {
		return ""
	}
	u16 := bytesToUTF16(buf)
	return strings.TrimSpace(windows.UTF16ToString(u16))
}

func readDevNodeStringList(devInst uint32, key *devPropKey) []string {
	propType, buf := readDevNodeRaw(devInst, key)
	if len(buf) < 2 || propType != devpropTypeStringList {
		return nil
	}
	u16 := bytesToUTF16(buf)
	var out []string
	start := 0
	for i, c := range u16 {
		if c == 0 {
			if i > start {
				out = append(out, string(utf16.Decode(u16[start:i])))
			}
			start = i + 1
			if start < len(u16) && u16[start] == 0 {
				break
			}
		}
	}
	return out
}

func bytesToUTF16(b []byte) []uint16 {
	n := len(b) / 2
	out := make([]uint16, n)
	for i := 0; i < n; i++ {
		out[i] = uint16(b[2*i]) | uint16(b[2*i+1])<<8
	}
	return out
}
