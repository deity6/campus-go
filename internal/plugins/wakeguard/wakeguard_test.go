package wakeguard

import (
	"runtime"
	"testing"
)

func TestBuildGroupsRealWorldTopologies(t *testing.T) {
	raw := []RawDevice{
		// 1. 虚拟外置鼠标（带宏键盘和扩展 HID 接口，MI_00 为 Mouse）
		{
			InstanceID:   `HID\VID_1234&PID_5678&MI_00\7&1111111&0&0000`,
			Class:        "Mouse",
			FriendlyName: "HID-compliant mouse",
			ParentChain: []ParentNode{
				{InstanceID: `USB\VID_1234&PID_5678&MI_00\6&2222222&0&0000`, BusDesc: "Demo Wireless Mouse"},
				{InstanceID: `USB\VID_1234&PID_5678\SN00012345`, BusDesc: "Demo Wireless Mouse"},
			},
		},
		{
			InstanceID:   `HID\VID_1234&PID_5678&MI_01&COL01\7&3333333&0&0000`,
			Class:        "Keyboard",
			FriendlyName: "HID Keyboard Device",
			ParentChain: []ParentNode{
				{InstanceID: `USB\VID_1234&PID_5678&MI_01\6&2222222&0&0001`, BusDesc: "Demo Wireless Mouse"},
				{InstanceID: `USB\VID_1234&PID_5678\SN00012345`, BusDesc: "Demo Wireless Mouse"},
			},
		},
		{
			InstanceID:   `HID\VID_1234&PID_5678&MI_01&COL02\7&3333333&0&0001`,
			Class:        "HIDClass",
			FriendlyName: "符合 HID 标准的用户控制设备",
			ParentChain: []ParentNode{
				{InstanceID: `USB\VID_1234&PID_5678&MI_01\6&2222222&0&0001`, BusDesc: "Demo Wireless Mouse"},
				{InstanceID: `USB\VID_1234&PID_5678\SN00012345`, BusDesc: "Demo Wireless Mouse"},
			},
		},
		// 2. 虚拟外置键盘（MI_00 为 Keyboard，带鼠标模拟）
		{
			InstanceID:   `HID\VID_ABCD&PID_0001&MI_00\7&4444444&0&0000`,
			Class:        "Keyboard",
			FriendlyName: "HID Keyboard Device",
			ParentChain: []ParentNode{
				{InstanceID: `USB\VID_ABCD&PID_0001&MI_00\6&5555555&0&0000`, BusDesc: "Demo Mechanical Keyboard"},
				{InstanceID: `USB\VID_ABCD&PID_0001\5&6666666&0&4`, BusDesc: "Demo Mechanical Keyboard"},
			},
		},
		{
			InstanceID:   `HID\VID_ABCD&PID_0001&MI_02&COL01\7&7777777&0&0000`,
			Class:        "Mouse",
			FriendlyName: "HID-compliant mouse",
			ParentChain: []ParentNode{
				{InstanceID: `USB\VID_ABCD&PID_0001&MI_02\6&5555555&0&0002`, BusDesc: "Demo Mechanical Keyboard"},
				{InstanceID: `USB\VID_ABCD&PID_0001\5&6666666&0&4`, BusDesc: "Demo Mechanical Keyboard"},
			},
		},
		// 3. 虚拟内置 I2C 触控板
		{
			InstanceID:   `HID\TPAD0001&COL01\5&8888888&0&0000`,
			Class:        "Mouse",
			FriendlyName: "HID-compliant mouse",
			ParentChain: []ParentNode{
				{InstanceID: `ACPI\TPAD0001\4&9999999&0`, Name: "I2C HID 设备"},
				{InstanceID: `PCI\VEN_8086&DEV_0001\3&1111111&1&C9`, Name: "Serial IO I2C Host Controller"},
			},
		},
		{
			InstanceID:   `HID\TPAD0001&COL03\5&8888888&0&0002`,
			Class:        "HIDClass",
			FriendlyName: "符合 HID 标准的触摸板",
			ParentChain: []ParentNode{
				{InstanceID: `ACPI\TPAD0001\4&9999999&0`, Name: "I2C HID 设备"},
			},
		},
		// 4. 虚拟内置 PS/2 键盘（不支持电源唤醒）
		{
			InstanceID:   `ACPI\KBD0001\4&AAAAAAA&0`,
			Class:        "Keyboard",
			FriendlyName: "PS/2 标准键盘",
			ParentChain: []ParentNode{
				{InstanceID: `PCI\VEN_8086&DEV_0002\3&1111111&1&F8`, Name: "PCI 到 ISA 桥", BusDesc: "PCI 到 ISA 桥"},
			},
		},
	}

	wakeMap := map[string]bool{
		`HID\VID_1234&PID_5678&MI_00\7&1111111&0&0000`:       true,
		`HID\VID_1234&PID_5678&MI_01&COL01\7&3333333&0&0000`: false,
		`HID\VID_1234&PID_5678&MI_01&COL02\7&3333333&0&0001`: false,
		`HID\VID_ABCD&PID_0001&MI_00\7&4444444&0&0000`:       false,
		`HID\VID_ABCD&PID_0001&MI_02&COL01\7&7777777&0&0000`: true,
	}

	cfg := DefaultConfig()
	cfg.Aliases[`USB:VID_1234&PID_5678:SN00012345`] = "我的无线鼠标"

	groups := BuildGroups(raw, wakeMap, cfg)
	if len(groups) != 4 {
		t.Fatalf("聚合设备数量 = %d, 期望 4", len(groups))
	}

	byKey := map[string]DeviceGroup{}
	for _, g := range groups {
		byKey[g.StableKey] = g
	}

	// 验证无线鼠标
	m, ok := byKey[`USB:VID_1234&PID_5678:SN00012345`]
	if !ok {
		t.Fatalf("未找到测试鼠标聚合设备")
	}
	if m.Category != "mouse" || m.Transport != "usb" || m.HardwareName != "Demo Wireless Mouse" || m.DisplayName != "我的无线鼠标" {
		t.Errorf("鼠标字段不符合预期: %+v", m)
	}
	if !m.WakeSupported || !m.WakeEnabled || m.WakeEnabledCount != 1 || m.WakeTotalCount != 3 || !m.GuardDisable {
		t.Errorf("鼠标唤醒/静音状态异常: %+v", m)
	}

	// 验证机械键盘（实例尾部带 & 端口串，应剥离以跨 USB 口稳定记住）
	kb, ok := byKey[`USB:VID_ABCD&PID_0001`]
	if !ok {
		t.Fatalf("未找到测试键盘聚合设备")
	}
	if kb.Category != "keyboard" || kb.HardwareName != "Demo Mechanical Keyboard" || kb.GuardDisable {
		t.Errorf("键盘字段异常（键盘默认应不息屏静音）: %+v", kb)
	}
	if !kb.WakeEnabled || kb.WakeEnabledCount != 1 || kb.WakeTotalCount != 2 {
		t.Errorf("键盘唤醒状态异常: %+v", kb)
	}

	// 验证触控板
	tp, ok := byKey[`ACPI:TPAD0001`]
	if !ok {
		t.Fatalf("未找到测试触控板")
	}
	if tp.Category != "touchpad" || tp.Transport != "i2c" || !tp.GuardDisable {
		t.Errorf("触控板字段异常: %+v", tp)
	}

	// 验证 PS/2 内置键盘
	ps2, ok := byKey[`ACPI:KBD0001`]
	if !ok {
		t.Fatalf("未找到 PS/2 内置键盘")
	}
	if ps2.Category != "keyboard" || ps2.Transport != "ps2" || ps2.WakeSupported || ps2.HardwareName != "PS/2 标准键盘" {
		t.Errorf("PS/2 键盘字段异常: %+v", ps2)
	}
}

func TestParseWakeTable(t *testing.T) {
	input := "HID\\VID_1234&PID_5678&MI_00\\7&1111111&0&0000_0\tTrue\r\n" +
		"HID\\VID_ABCD&PID_0001&MI_00\\7&4444444&0&0000_0\tFalse\n\n"
	got := parseWakeTable(input)
	if len(got) != 2 {
		t.Fatalf("解析条数 = %d, 期望 2", len(got))
	}
	if !got[`HID\VID_1234&PID_5678&MI_00\7&1111111&0&0000`] {
		t.Errorf("期望鼠标端点的 WakeEnable 为 true")
	}
	if v, ok := got[`HID\VID_ABCD&PID_0001&MI_00\7&4444444&0&0000`]; !ok || v {
		t.Errorf("期望键盘端点的 WakeEnable 为 false, ok=%v val=%v", ok, v)
	}
}

func TestConfigStoreRoundTrip(t *testing.T) {
	store := NewConfigStore(t.TempDir())
	cfg := store.Load()
	if !cfg.GuardAlsoDisableWake {
		t.Fatalf("默认应开启 GuardAlsoDisableWake")
	}
	cfg.Aliases["USB:VID_1234&PID_5678:SN00012345"] = "无线鼠标"
	cfg.GuardTargets["USB:VID_ABCD&PID_0001"] = false
	cfg.GuardAlsoDisableWake = false
	if err := store.Save(cfg); err != nil {
		t.Fatalf("Save 失败: %v", err)
	}

	loaded := store.Load()
	if loaded.Aliases["USB:VID_1234&PID_5678:SN00012345"] != "无线鼠标" ||
		loaded.GuardTargets["USB:VID_ABCD&PID_0001"] != false ||
		loaded.GuardAlsoDisableWake {
		t.Fatalf("加载结果与写入不符: %+v", loaded)
	}
}

func TestEnumerateRealDevicesReadOnly(t *testing.T) {
	if runtime.GOOS != "windows" {
		t.Skip("仅在 Windows 环境运行真实硬件只读枚举校验")
	}

	raw, err := EnumerateRawDevices()
	if err != nil {
		t.Fatalf("EnumerateRawDevices 失败: %v", err)
	}
	if len(raw) == 0 {
		t.Fatalf("未读取到任何本机键盘/鼠标/HID 设备")
	}

	wakeMap, err := QueryWakeMap()
	if err != nil {
		t.Fatalf("QueryWakeMap 失败: %v", err)
	}

	groups := BuildGroups(raw, wakeMap, DefaultConfig())
	if len(groups) == 0 {
		t.Fatalf("BuildGroups 聚合结果为空")
	}
	t.Logf("只读扫描通过：共识别 %d 个物理输入设备，%d 个支持唤醒记录", len(groups), len(wakeMap))
}
