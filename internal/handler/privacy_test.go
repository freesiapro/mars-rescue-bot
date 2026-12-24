package handler

import (
	"strings"
	"testing"
)

func TestFormatPrivacy(t *testing.T) {
	out := formatPrivacy(90)
	for _, want := range []string{
		"HMAC-SHA256",
		"file_unique_id",
		"不保存原文或原始链接",
		"用户姓名与用户名",
		"向 Telegram 查询",
		"Unix 秒",
		"仍在群内",
		"用户 &lt;ID&gt;",
		"90 天",
		"DATA_RETENTION_DAYS",
		"仅统计保留期内成功发出的提醒次数",
	} {
		if !strings.Contains(out, want) {
			t.Errorf("formatPrivacy() = %q, want containing %q", out, want)
		}
	}
}
