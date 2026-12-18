package main

import (
	"reflect"
	"testing"
)

func TestSplitSafeArgs(t *testing.T) {
	tests := []struct {
		name     string
		in       string
		wantSafe []string
		wantDrop []string
	}{
		{
			name:     "普通参数保留",
			in:       "--disable-gpu --window-size=1280,720",
			wantSafe: []string{"--disable-gpu", "--window-size=1280,720"},
		},
		{
			name:     "RCE flag 拦截",
			in:       "--disable-gpu --renderer-cmd-prefix=/bin/sh",
			wantSafe: []string{"--disable-gpu"},
			wantDrop: []string{"--renderer-cmd-prefix=/bin/sh"},
		},
		{
			name:     "隔离与调试 flag 拦截",
			in:       "--user-data-dir=/tmp/x --remote-debugging-port=9222 --no-sandbox --lang=zh",
			wantSafe: []string{"--lang=zh"},
			wantDrop: []string{"--user-data-dir=/tmp/x", "--remote-debugging-port=9222", "--no-sandbox"},
		},
		{
			name:     "代理与扩展 flag 拦截",
			in:       "--proxy-server=http://evil --load-extension=/tmp/ext --disable-features=foo",
			wantSafe: []string{"--disable-features=foo"},
			wantDrop: []string{"--proxy-server=http://evil", "--load-extension=/tmp/ext"},
		},
		{
			name:     "大小写不敏感",
			in:       "--NO-SANDBOX --USER-DATA-DIR=/tmp/y --lang=zh",
			wantSafe: []string{"--lang=zh"},
			wantDrop: []string{"--NO-SANDBOX", "--USER-DATA-DIR=/tmp/y"},
		},
		{
			name:     "cmd-prefix 与 launcher 后缀变体",
			in:       "--gpu-launcher=/bin/x --utility-cmd-prefix=evil --safe-flag",
			wantSafe: []string{"--safe-flag"},
			wantDrop: []string{"--gpu-launcher=/bin/x", "--utility-cmd-prefix=evil"},
		},
		{
			name:     "会话恢复 flag 不拦截",
			in:       "--restore-last-session --disable-gpu",
			wantSafe: []string{"--restore-last-session", "--disable-gpu"},
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			safe, drop := splitSafeArgs(tt.in)
			if !reflect.DeepEqual(safe, tt.wantSafe) {
				t.Errorf("safe = %v, want %v", safe, tt.wantSafe)
			}
			if !reflect.DeepEqual(drop, tt.wantDrop) {
				t.Errorf("drop = %v, want %v", drop, tt.wantDrop)
			}
		})
	}
}

func TestRestoreLastSessionNotDangerous(t *testing.T) {
	if dangerousChromeArg("--restore-last-session") {
		t.Fatal("--restore-last-session 不能被当作危险参数，否则用户无法在额外参数里显式声明会话恢复")
	}
}
