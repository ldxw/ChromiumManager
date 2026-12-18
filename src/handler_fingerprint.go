package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"net/http"
	"time"
)

// regenerateProfileFingerprint 给一个配置换一套全新指纹：换 Seed（注入脚本的伪随机源），
// 并按新 Seed 重算平台/品牌/核心/内存/分辨率等硬件画像。语言/时区/位置由代理与地区决定，
// 保持原值不变；各类开关原样保留。
//
// 换 Seed 会改变 user-data-dir 键，等价换了一个浏览器身份——Cookie/登录态不会带上。
// 因此要求配置处于"未运行"状态；若正在运行先拒绝，避免运行中的实例读到旧指纹。
func regenerateProfileFingerprint(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	rawID := decodeID(req.ID)
	if rawID <= 0 {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}

	if isRunning(req.ID) {
		writeJSON(w, Response[any]{Code: 409, Message: "配置正在运行，请先关闭后再重新生成指纹"})
		return
	}

	var fg FingerprintConfig
	if err := db.QueryRow("SELECT fingerprint FROM profiles WHERE id=?", rawID).Scan(&fg); err != nil {
		code := 500
		if errors.Is(err, sql.ErrNoRows) {
			code = 404
		}
		writeJSON(w, Response[any]{Code: code, Message: "配置不存在"})
		return
	}

	newFP := regenerateFingerprint(fg)
	newFPBlob, err := json.Marshal(newFP)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: "指纹序列化失败：" + err.Error()})
		return
	}
	if _, err := db.Exec("UPDATE profiles SET fingerprint=?, updated_at=? WHERE id=?", string(newFPBlob), time.Now().UnixMilli(), rawID); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: "保存新指纹失败：" + err.Error()})
		return
	}

	writeJSON(w, Response[any]{Code: 200, Message: "指纹已重新生成", Data: newFP})
}
