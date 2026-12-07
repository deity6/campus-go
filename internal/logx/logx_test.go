package logx

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

func TestTail(t *testing.T) {
	dir := t.TempDir()
	p := filepath.Join(dir, "test.log")
	t.Cleanup(func() {
		Close()
		mu.Lock()
		filePath = ""
		written = 0
		mu.Unlock()
	})

	cases := []struct {
		name    string
		content string
		n       int
		want    []string
	}{
		{
			name:    "空文件",
			content: "",
			n:       10,
			want:    nil,
		},
		{
			name:    "单行无换行",
			content: "first line",
			n:       10,
			want:    []string{"first line"},
		},
		{
			name:    "少于n行含末尾换行",
			content: "line1\nline2\nline3\n",
			n:       10,
			want:    []string{"line1", "line2", "line3"},
		},
		{
			name:    "恰好等于n行",
			content: "line1\nline2\nline3\n",
			n:       3,
			want:    []string{"line1", "line2", "line3"},
		},
		{
			name:    "超过n行取末尾n行",
			content: "line1\nline2\nline3\nline4\n",
			n:       2,
			want:    []string{"line3", "line4"},
		},
		{
			name:    "CRLF换行",
			content: "a\r\nb\r\nc\r\n",
			n:       2,
			want:    []string{"b", "c"},
		},
		{
			name:    "n为0",
			content: "a\nb\n",
			n:       0,
			want:    nil,
		},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			Close()
			if err := os.WriteFile(p, []byte(tc.content), 0o600); err != nil {
				t.Fatalf("写入测试日志失败: %v", err)
			}
			Init(p)
			got := Tail(tc.n)
			if !reflect.DeepEqual(got, tc.want) {
				t.Fatalf("Tail(%d) = %#v, 期望 %#v", tc.n, got, tc.want)
			}
		})
	}
}
