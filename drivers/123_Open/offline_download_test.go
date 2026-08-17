package pan123open

import (
	"testing"

	"litepan/internal/driver"
)

func TestIsMagnetLink(t *testing.T) {
	cases := map[string]bool{
		"magnet:?xt=urn:btih:abcdef0123456789abcdef0123456789abcdef01": true,
		"MAGNET:?xt=urn:btih:abcd":                                     true,
		"  magnet:?xt=urn:btih:abcd  ":                                 true,
		"https://example.com/file.mp4":                                 false,
		"http://example.com/file.mp4":                                  false,
		"":                                                             false,
		"ftp://example.com/file":                                       false,
	}
	for raw, want := range cases {
		if got := isMagnetLink(raw); got != want {
			t.Errorf("isMagnetLink(%q) = %v, want %v", raw, got, want)
		}
	}
}

func TestOfflineDownloadCapabilities_MagnetToggle(t *testing.T) {
	d := &Driver{}
	schemes := d.OfflineDownloadCapabilities().URLSchemes
	if contains(schemes, "magnet") {
		t.Fatalf("默认应不开启磁力原生离线，got %v", schemes)
	}

	d.add.EnableNativeMagnetBT = true
	schemes = d.OfflineDownloadCapabilities().URLSchemes
	if !contains(schemes, "magnet") {
		t.Fatalf("开启后 URLSchemes 应包含 magnet，got %v", schemes)
	}
	if !contains(schemes, "http") || !contains(schemes, "https") {
		t.Fatalf("http/https 不应丢失，got %v", schemes)
	}
}

func TestMagnetUploadDir(t *testing.T) {
	d := &Driver{}

	// 根目录 → 0。
	got, err := d.magnetUploadDir("0")
	if err != nil || got != 0 {
		t.Fatalf("root → 0, got %d err %v", got, err)
	}
	// 空白归一化到根。
	got, err = d.magnetUploadDir("")
	if err != nil || got != 0 {
		t.Fatalf("empty → 0, got %d err %v", got, err)
	}
	// 正常目录 ID。
	got, err = d.magnetUploadDir("27610239")
	if err != nil || got != 27610239 {
		t.Fatalf("dir id, got %d err %v", got, err)
	}
	// 非法 ID。
	if _, err := d.magnetUploadDir("abc"); err == nil {
		t.Fatalf("非法目录 ID 应报错")
	}
}

// 确保 OfflineAddResult 的导出字段被 driver 包约束（编译期回归）。
var _ = driver.OfflineAddResult{}

func TestMagnetResolveErrMsg(t *testing.T) {
	cases := map[int]string{
		0: "",
		1: "链接无法访问或不支持",
		2: "链接已失效",
		3: "服务繁忙（限流），请稍后重试",
		4: "链接格式错误",
		5: "链接已存在离线任务",
	}
	for code, want := range cases {
		if got := magnetResolveErrMsg(code, ""); got != want {
			t.Errorf("magnetResolveErrMsg(%d) = %q, want %q", code, got, want)
		}
	}
	// 未知码回退到原始 msg。
	if got := magnetResolveErrMsg(999, "奇怪错误"); got != "奇怪错误" {
		t.Errorf("未知码回退 raw 失败: %q", got)
	}
	if got := magnetResolveErrMsg(999, ""); got == "" {
		t.Errorf("未知码无 raw 时应给占位，got 空")
	}
}

func contains(s []string, v string) bool {
	for _, x := range s {
		if x == v {
			return true
		}
	}
	return false
}
