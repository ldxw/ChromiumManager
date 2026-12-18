package main

import (
	_ "embed"
	"encoding/json"
	"math/rand/v2"
)

// antidetectJS 是应用层指纹注入脚本，随二进制一起编译，运行时经 CDP 注入页面。
// 官方无指纹 Chromium 因此也能带完整指纹，且与内核版本解耦。
//
//go:embed antidetect.js
var antidetectJS string

// buildAntiDetectScript 生成完整注入脚本：先写入该 profile 的指纹配置，再执行注入逻辑。
// cfg 取自 profiles.fingerprint（FingerprintConfig 的 JSON 表示），字段与 JS 侧一一对应。
func buildAntiDetectScript(fg FingerprintConfig) string {
	payload, err := json.Marshal(fg)
	if err != nil {
		// FingerprintConfig 全是可序列化字段，理论上不会失败；失败就退化为无配置（脚本内走默认值）。
		return "window.__CM_FP_CONFIG__={};" + antidetectJS
	}
	return "window.__CM_FP_CONFIG__=" + string(payload) + ";" + antidetectJS
}

// regenerateFingerprint 为 profile 生成一套全新的自洽硬件指纹。
// 换 Seed（注入脚本的伪随机源，决定 Canvas 噪点等），并按新 Seed 重算一组硬件画像值；
// 语言/时区/位置通常由代理与地区决定，保持不变；proxy* 与 disable* 开关原样保留。
// 注意：换 Seed 会改变 user-data-dir 键，等价换了一个浏览器身份，Cookie/登录态不会带上。
func regenerateFingerprint(f FingerprintConfig) FingerprintConfig {
	f.Seed = rand.Int32()
	seed := uint64(uint32(f.Seed)) | 1

	// 把 seed 当简易 PRNG 用，保证同一 seed 得到同一套画像。
	next := func() uint32 {
		seed ^= seed << 13
		seed ^= seed >> 7
		seed ^= seed << 17
		return uint32(seed >> 11)
	}

	platforms := []string{"windows", "windows", "windows", "linux", "macos"}
	f.Platform = platforms[next()%uint32(len(platforms))]

	brands := []string{"Chrome", "Chrome", "Chrome", "Microsoft Edge"}
	f.Brand = brands[next()%uint32(len(brands))]

	hc := []string{"4", "6", "8", "8", "12", "16"}
	f.HardwareConcurrency = hc[next()%uint32(len(hc))]

	mem := []string{"4", "8", "8", "16"}
	f.DeviceMemory = mem[next()%uint32(len(mem))]

	screens := []string{"1366x768", "1920x1080", "1920x1080", "2560x1440", "1536x864"}
	f.Screen = screens[next()%uint32(len(screens))]

	return f
}
