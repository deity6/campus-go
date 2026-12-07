package auth

import "testing"

func TestParseReplyHTMLAndJSON(t *testing.T) {
	// 验证 HTML 错误页中的括号错误码提取（回归测试：修复正则 // 转义失效问题）
	htmlBody := `<html><body>Error code: 205 System Error1(-98)</body></html>`
	reply, ok := ParseReply(htmlBody)
	if !ok {
		t.Fatalf("ParseReply 对有效 HTML 错误页应返回 true")
	}
	if reply.HTMLCode != -98 {
		t.Fatalf("HTMLCode = %d, 期望 -98", reply.HTMLCode)
	}
	if !reply.AlreadyOnline() {
		t.Fatalf("HTMLCode == -98 时 AlreadyOnline() 应为 true")
	}
	if reply.Accepted() {
		t.Fatalf("HTML 错误页不应判定为 Accepted")
	}

	// 验证 JSONP 登录成功响应与 OLMAC 提取
	jsonOK := `dr1004({"result":1,"v46ip":"172.30.1.2","olmac":"c0515c8a7aa6"})`
	replyOK, ok := ParseReply(jsonOK)
	if !ok {
		t.Fatalf("ParseReply 对 JSONP 成功响应应返回 true")
	}
	if !replyOK.Accepted() {
		t.Fatalf("result=1 时 Accepted() 应为 true")
	}
	if replyOK.AlreadyOnline() {
		t.Fatalf("result=1 时 AlreadyOnline() 应为 false")
	}
	if got := formatMAC(replyOK.OLMAC); got != "C0-51-5C-8A-7A-A6" {
		t.Fatalf("formatMAC(%q) = %q, 期望 C0-51-5C-8A-7A-A6", replyOK.OLMAC, got)
	}

	// 验证 JSON 形式的 -98（已在线）
	jsonAlready := `dr1004({"result":0,"msg":1,"hidn":-98})`
	replyAlready, ok := ParseReply(jsonAlready)
	if !ok || !replyAlready.AlreadyOnline() {
		t.Fatalf("hidn=-98 时 AlreadyOnline() 应为 true, ok=%v", ok)
	}

	// 验证 JSON 密码错误拒绝响应
	jsonReject := `dr1004({"result":0,"msg":1,"hidn":-1})`
	replyReject, ok := ParseReply(jsonReject)
	if !ok {
		t.Fatalf("ParseReply 对拒绝响应应返回 true")
	}
	if replyReject.Accepted() || replyReject.AlreadyOnline() {
		t.Fatalf("拒绝响应不应 Accepted 或 AlreadyOnline")
	}

	// 空响应应返回 false
	if _, ok := ParseReply("   \r\n  "); ok {
		t.Fatalf("纯空白响应应返回 false")
	}
}

func TestFormatMAC(t *testing.T) {
	cases := []struct {
		in   string
		want string
	}{
		{"c0515c8a7aa6", "C0-51-5C-8A-7A-A6"},
		{"c0:51:5c:8a:7a:a6", "C0-51-5C-8A-7A-A6"},
		{"c051.5c8a.7aa6", "C0-51-5C-8A-7A-A6"},
		{"1234", ""},
	}
	for _, tc := range cases {
		if got := formatMAC(tc.in); got != tc.want {
			t.Errorf("formatMAC(%q) = %q, 期望 %q", tc.in, got, tc.want)
		}
	}
}

func TestSameIPv4Subnet(t *testing.T) {
	if !sameIPv4Subnet("192.168.5.23", "192.168.5.1") {
		t.Errorf("同 /24 网段应返回 true")
	}
	if sameIPv4Subnet("10.0.1.2", "192.168.5.1") {
		t.Errorf("不同网段应返回 false")
	}
	if sameIPv4Subnet("invalid", "192.168.5.1") {
		t.Errorf("非法 IP 应返回 false")
	}
}
