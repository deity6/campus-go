package wakeguard

import (
	"regexp"
	"sort"
	"strings"
)

var (
	vidRe  = regexp.MustCompile(`(?i)VID_([0-9A-F]{4})`)
	pidRe  = regexp.MustCompile(`(?i)PID_([0-9A-F]{4})`)
	acpiRe = regexp.MustCompile(`(?i)^ACPI\\([^\\]+)`)
	miRe   = regexp.MustCompile(`(?i)&MI_([0-9A-F]{2})`)
)

// genericBusNames 过滤总线返回的通用占位描述，保留真正的产品/厂商名。
var genericBusNames = map[string]bool{
	"usb 输入设备":                 true,
	"usb input device":         true,
	"usb composite device":     true,
	"usb 复合设备":                 true,
	"pci 设备":                   true,
	"pci device":               true,
	"pci 到 isa 桥":              true,
	"pci to isa bridge":        true,
	"i2c hid 设备":               true,
	"i2c hid device":           true,
	"通用串行总线(usb)控制器":          true,
	"hid-compliant mouse":      true,
	"hid keyboard device":      true,
	"microsoft input configuration device": true,
}

func isGenericBusName(s string) bool {
	t := strings.TrimSpace(s)
	if t == "" {
		return true
	}
	return genericBusNames[strings.ToLower(t)]
}

// BuildGroups 将零散的 PnP 键盘、鼠标与可唤醒 HID 接口按真实物理硬件聚合成卡片列表。
func BuildGroups(raw []RawDevice, wakeMap map[string]bool, cfg Config) []DeviceGroup {
	// 1. 预扫描各物理根下是否存在触摸板 HID 集合以及真实的键盘/鼠标节点
	touchpadDescByRoot := map[string]string{}
	inputRoots := map[string]bool{}

	roots := make([]string, len(raw))
	for i, r := range raw {
		root := extractPhysicalRoot(r)
		roots[i] = root
		normRoot := strings.ToUpper(root)

		if isInputClass(r.Class) {
			inputRoots[normRoot] = true
		}
		if isTouchpadRaw(r) {
			inputRoots[normRoot] = true
			if touchpadDescByRoot[normRoot] == "" {
				name := firstNonEmpty(r.FriendlyName, r.DeviceDesc)
				if name != "" {
					touchpadDescByRoot[normRoot] = name
				}
			}
		}
	}

	type acc struct {
		root        string
		raws        []RawDevice
		endpoints   []Endpoint
		seenEP      map[string]bool
		hasMouse    bool
		hasKeyboard bool
		hasTouchpad bool
		hasDisabled bool
		mi00Class   string
	}

	byRoot := map[string]*acc{}
	var order []string

	for i, r := range raw {
		normID := strings.ToUpper(strings.TrimSpace(r.InstanceID))
		if normID == "" {
			continue
		}
		normRoot := strings.ToUpper(roots[i])
		_, hasWake := wakeMap[normID]

		isInput := isInputClass(r.Class)
		isTouchpadNode := isTouchpadRaw(r)
		isBoundWakeHID := strings.EqualFold(r.Class, "HIDClass") && hasWake && inputRoots[normRoot]

		if !isInput && !isTouchpadNode && !isBoundWakeHID {
			continue
		}

		g, ok := byRoot[normRoot]
		if !ok {
			g = &acc{
				root:   roots[i],
				seenEP: map[string]bool{},
			}
			byRoot[normRoot] = g
			order = append(order, normRoot)
		}
		g.raws = append(g.raws, r)
		if touchpadDescByRoot[normRoot] != "" || isTouchpadNode {
			g.hasTouchpad = true
		}
		if strings.EqualFold(r.Class, "Mouse") {
			g.hasMouse = true
		}
		if strings.EqualFold(r.Class, "Keyboard") {
			g.hasKeyboard = true
		}
		if m := miRe.FindStringSubmatch(r.InstanceID); len(m) == 2 && m[1] == "00" {
			if isInput {
				g.mi00Class = strings.ToLower(r.Class)
			}
		}
		if r.Disabled {
			g.hasDisabled = true
		}

		// 对于同根下的普通接口或拥有电源唤醒能力的 HIDClass 节点均纳入端点清单
		if isInput || hasWake || isTouchpadNode {
			if !g.seenEP[normID] {
				g.seenEP[normID] = true
				wakeEn := wakeMap[normID]
				epName := firstNonEmpty(r.FriendlyName, r.DeviceDesc, r.InstanceID)
				g.endpoints = append(g.endpoints, Endpoint{
					InstanceID:    r.InstanceID,
					Class:         r.Class,
					Name:          epName,
					WakeSupported: hasWake,
					WakeEnabled:   wakeEn,
					Disabled:      r.Disabled,
					Primary:       isInput,
				})
			}
		}
	}

	groups := make([]DeviceGroup, 0, len(order))
	for _, normRoot := range order {
		g := byRoot[normRoot]
		if len(g.endpoints) == 0 {
			continue
		}
		// 仅当包含至少一个 Mouse/Keyboard 或触控板节点时才展示为输入设备组
		if !g.hasMouse && !g.hasKeyboard && !g.hasTouchpad {
			continue
		}

		// 端点排序：主要键盘/鼠标接口优先，其次可唤醒 HID 接口，最后其余接口
		sort.SliceStable(g.endpoints, func(i, j int) bool {
			a, b := g.endpoints[i], g.endpoints[j]
			if a.Primary != b.Primary {
				return a.Primary
			}
			if a.WakeSupported != b.WakeSupported {
				return a.WakeSupported
			}
			return strings.ToUpper(a.InstanceID) < strings.ToUpper(b.InstanceID)
		})

		var wakeTotal, wakeEnabled int
		for _, ep := range g.endpoints {
			if ep.WakeSupported {
				wakeTotal++
				if ep.WakeEnabled {
					wakeEnabled++
				}
			}
		}

		category := resolveCategory(g.hasTouchpad, g.hasMouse, g.hasKeyboard, g.mi00Class)
		transport, transportLabel := resolveTransport(g.root, g.raws)
		hwCode := extractHardwareCode(g.root, g.raws)
		stableKey := buildStableKey(g.root, g.raws)
		hwName := resolveHardwareName(g.root, g.raws, touchpadDescByRoot[normRoot], hwCode)

		customName := strings.TrimSpace(cfg.Aliases[stableKey])
		displayName := hwName
		if customName != "" {
			displayName = customName
		}

		roles := buildRoles(category, g.hasMouse, g.hasKeyboard, g.hasTouchpad, transport)

		guardDisable, hasPref := cfg.GuardTargets[stableKey]
		if !hasPref {
			guardDisable = (category == "mouse" || category == "touchpad")
		}

		groups = append(groups, DeviceGroup{
			StableKey:           stableKey,
			PhysicalRoot:        g.root,
			HardwareName:        hwName,
			CustomName:          customName,
			DisplayName:         displayName,
			Category:            category,
			Transport:           transport,
			TransportLabel:      transportLabel,
			HardwareCode:        hwCode,
			Roles:               roles,
			WakeSupported:       wakeTotal > 0,
			WakeEnabled:         wakeEnabled > 0,
			WakeEnabledCount:    wakeEnabled,
			WakeTotalCount:      wakeTotal,
			GuardDisable:        guardDisable,
			HasDisabledEndpoint: g.hasDisabled,
			Endpoints:           g.endpoints,
		})
	}

	// 排序：外置 USB / 蓝牙优先，其次内置触控板与键盘；同级别按显示名排序
	sort.SliceStable(groups, func(i, j int) bool {
		pi := transportRank(groups[i].Transport)
		pj := transportRank(groups[j].Transport)
		if pi != pj {
			return pi < pj
		}
		if groups[i].Category != groups[j].Category {
			return categoryRank(groups[i].Category) < categoryRank(groups[j].Category)
		}
		return strings.ToLower(groups[i].DisplayName) < strings.ToLower(groups[j].DisplayName)
	})

	return groups
}

func isInputClass(class string) bool {
	return strings.EqualFold(class, "Keyboard") || strings.EqualFold(class, "Mouse")
}

func isTouchpadRaw(r RawDevice) bool {
	if !strings.EqualFold(r.Class, "HIDClass") {
		return false
	}
	for _, s := range []string{r.FriendlyName, r.DeviceDesc, r.BusDesc} {
		low := strings.ToLower(s)
		if strings.Contains(low, "触摸板") || strings.Contains(low, "touchpad") {
			return true
		}
	}
	return false
}

// extractPhysicalRoot 沿父链查找能够唯一代表整台物理外设/内置控制器的根节点。
func extractPhysicalRoot(r RawDevice) string {
	// 1. USB 设备：优先找带 VID_ 且不含 &MI_ 的物理根（例如 USB Composite Device 或单接口 USB 设备）
	var usbWithMI string
	for _, p := range r.ParentChain {
		up := strings.ToUpper(p.InstanceID)
		if strings.HasPrefix(up, "USB\\VID_") {
			if !strings.Contains(up, "&MI_") {
				return p.InstanceID
			}
			if usbWithMI == "" {
				usbWithMI = p.InstanceID
			}
		}
	}
	if usbWithMI != "" {
		return usbWithMI
	}

	// 2. 蓝牙外设节点（排除最底层的宿主枚举器）
	for _, p := range r.ParentChain {
		up := strings.ToUpper(p.InstanceID)
		if strings.HasPrefix(up, "BTHENUM\\") || strings.HasPrefix(up, "BTHLE\\") || strings.HasPrefix(up, "BTHLEDEVICE\\") {
			if !strings.Contains(up, "MS_BTHBRB") {
				return p.InstanceID
			}
		}
	}

	// 3. I2C / ACPI 内置控制器（跳过根复合体 ACPI\PNP0A08 与 ACPI_HAL）
	for _, p := range r.ParentChain {
		up := strings.ToUpper(p.InstanceID)
		if strings.HasPrefix(up, "ACPI\\") && !strings.HasPrefix(up, "ACPI\\PNP0A") {
			return p.InstanceID
		}
	}

	// 4. 自身直接挂在 ACPI（例如内置 PS/2 键盘节点）
	if strings.HasPrefix(strings.ToUpper(r.InstanceID), "ACPI\\") {
		return r.InstanceID
	}

	return r.InstanceID
}

// extractHardwareCode 提取真实的 VID/PID 或 ACPI 硬件代号。
func extractHardwareCode(root string, raws []RawDevice) string {
	candidates := make([]string, 0, len(raws)*2+1)
	candidates = append(candidates, root)
	for _, r := range raws {
		candidates = append(candidates, r.InstanceID)
		candidates = append(candidates, r.HardwareIDs...)
	}

	for _, s := range candidates {
		vm := vidRe.FindStringSubmatch(s)
		pm := pidRe.FindStringSubmatch(s)
		if len(vm) == 2 && len(pm) == 2 {
			return "VID_" + strings.ToUpper(vm[1]) + " · PID_" + strings.ToUpper(pm[1])
		}
	}
	for _, s := range candidates {
		if m := acpiRe.FindStringSubmatch(s); len(m) == 2 {
			return "ACPI\\" + strings.ToUpper(m[1])
		}
	}
	return root
}

// buildStableKey 生成稳定的设备标识键，跨 USB 插槽或重启保持一致以记住别名。
func buildStableKey(root string, raws []RawDevice) string {
	upRoot := strings.ToUpper(root)
	vm := vidRe.FindStringSubmatch(upRoot)
	pm := pidRe.FindStringSubmatch(upRoot)
	if len(vm) == 2 && len(pm) == 2 {
		key := "USB:VID_" + vm[1] + "&PID_" + pm[1]
		if parts := strings.Split(root, "\\"); len(parts) >= 3 {
			tail := strings.TrimSpace(parts[len(parts)-1])
			// USB 序列号通常不含 '&' 且至少 4 位；含 '&' 是系统按端口生成的实例串，换口会变
			if len(tail) >= 4 && !strings.Contains(tail, "&") {
				key += ":" + strings.ToUpper(tail)
			}
		}
		return key
	}

	if strings.HasPrefix(upRoot, "BTH") {
		return "BTH:" + upRoot
	}
	if m := acpiRe.FindStringSubmatch(upRoot); len(m) == 2 {
		return "ACPI:" + m[1]
	}

	for _, r := range raws {
		if len(r.HardwareIDs) > 0 && strings.TrimSpace(r.HardwareIDs[0]) != "" {
			return "HW:" + strings.ToUpper(strings.TrimSpace(r.HardwareIDs[0]))
		}
	}
	return "ID:" + upRoot
}

// resolveHardwareName 沿父设备链查找硬件真实产品名，禁止捏造未读取到的文字。
func resolveHardwareName(root string, raws []RawDevice, touchpadDesc, hwCode string) string {
	// 1. 优先从任一子节点的父设备链中选取最靠近外设根的非通用 BusReportedDeviceDesc
	for _, r := range raws {
		for _, p := range r.ParentChain {
			if !isGenericBusName(p.BusDesc) {
				return strings.TrimSpace(p.BusDesc)
			}
		}
		if !isGenericBusName(r.BusDesc) {
			return strings.TrimSpace(r.BusDesc)
		}
	}

	// 2. 无总线产品字符串时，若有触摸板描述，结合硬件代号返回（例如 "符合 HID 标准的触摸板 (TPAD0001)"）
	if touchpadDesc != "" {
		short := shortACPICode(hwCode)
		if short != "" {
			return touchpadDesc + " (" + short + ")"
		}
		return touchpadDesc
	}

	// 3. 回退到主输入节点自身的真实系统显示名（例如 "PS/2 标准键盘"）
	for _, r := range raws {
		if isInputClass(r.Class) {
			if n := firstNonEmpty(r.FriendlyName, r.DeviceDesc); n != "" {
				return n
			}
		}
	}
	if len(raws) > 0 {
		if n := firstNonEmpty(raws[0].FriendlyName, raws[0].DeviceDesc); n != "" {
			return n
		}
	}
	return root
}

func shortACPICode(hwCode string) string {
	if strings.HasPrefix(strings.ToUpper(hwCode), "ACPI\\") {
		return hwCode[len("ACPI\\"):]
	}
	return ""
}

func resolveCategory(hasTouchpad, hasMouse, hasKeyboard bool, mi00Class string) string {
	if hasTouchpad {
		return "touchpad"
	}
	if mi00Class == "mouse" {
		return "mouse"
	}
	if mi00Class == "keyboard" {
		return "keyboard"
	}
	if hasMouse && !hasKeyboard {
		return "mouse"
	}
	if hasKeyboard {
		return "keyboard"
	}
	return "input"
}

func resolveTransport(root string, raws []RawDevice) (string, string) {
	upRoot := strings.ToUpper(root)
	if strings.HasPrefix(upRoot, "USB\\") {
		return "usb", "USB 连接"
	}
	if strings.HasPrefix(upRoot, "BTH") {
		return "bluetooth", "蓝牙连接"
	}
	for _, r := range raws {
		for _, p := range r.ParentChain {
			pn := strings.ToLower(p.Name + " " + p.BusDesc)
			if strings.Contains(pn, "i2c") {
				return "i2c", "内置 I2C"
			}
		}
		fn := strings.ToLower(r.FriendlyName + " " + r.DeviceDesc)
		if strings.Contains(fn, "ps/2") {
			return "ps2", "内置 PS/2"
		}
	}
	if strings.HasPrefix(upRoot, "ACPI\\") {
		return "acpi", "内置设备"
	}
	return "other", "输入设备"
}

func buildRoles(category string, hasMouse, hasKeyboard, hasTouchpad bool, transport string) []string {
	var roles []string
	if transport == "usb" || transport == "bluetooth" {
		roles = append(roles, "外置")
	} else if transport == "i2c" || transport == "ps2" || transport == "acpi" {
		roles = append(roles, "内置")
	}

	if hasTouchpad {
		roles = append(roles, "触控板")
		return roles
	}
	switch category {
	case "mouse":
		roles = append(roles, "鼠标")
		if hasKeyboard {
			roles = append(roles, "含宏键盘接口")
		}
	case "keyboard":
		roles = append(roles, "键盘")
		if hasMouse {
			roles = append(roles, "含指针模拟")
		}
	default:
		roles = append(roles, "输入设备")
	}
	return roles
}

func transportRank(t string) int {
	switch t {
	case "usb":
		return 0
	case "bluetooth":
		return 1
	case "i2c":
		return 2
	case "ps2", "acpi":
		return 3
	default:
		return 4
	}
}

func categoryRank(c string) int {
	switch c {
	case "mouse":
		return 0
	case "keyboard":
		return 1
	case "touchpad":
		return 2
	default:
		return 3
	}
}

func firstNonEmpty(vals ...string) string {
	for _, v := range vals {
		if t := strings.TrimSpace(v); t != "" {
			return t
		}
	}
	return ""
}
