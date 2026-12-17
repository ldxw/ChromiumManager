package main

import (
	"database/sql"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"net/url"
	"strings"
	"time"
)

// 后台 MCP key 管理：key 明文只在写入内存与加密入库的瞬间存在，
// 落库是 AES-GCM 密文，任何列表/详情接口都只回脱敏前缀，绝不回传明文。

type mcpKeyView struct {
	ID        string `json:"_id"`
	MaskedKey string `json:"maskedKey"`
	GroupName string `json:"groupName"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	ProfileID string `json:"profileId"`
	CDPHTTP   string `json:"cdpHttp"`
	CreatedAt int64  `json:"createdAt"`
	UpdatedAt int64  `json:"updatedAt"`
	Source    string `json:"source"`
}

func getMCPKeys(w http.ResponseWriter, r *http.Request) {
	rows, err := db.Query(`SELECT id, key_ciphertext, group_name, name, slug, profile_id, cdp_http, created_at, updated_at
		FROM mcp_keys ORDER BY created_at DESC`)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	defer rows.Close()

	list := []mcpKeyView{}
	for rows.Next() {
		var v mcpKeyView
		var rawID int64
		var ct string
		if err := rows.Scan(&rawID, &ct, &v.GroupName, &v.Name, &v.Slug, &v.ProfileID, &v.CDPHTTP,
			&v.CreatedAt, &v.UpdatedAt); err != nil {
			continue
		}
		v.ID = encodeID(rawID)
		v.Source = "db"
		masked, derr := decryptMCPKey(ct)
		if derr != nil {
			v.MaskedKey = "（解密失败：主密钥可能已变更）"
		} else {
			v.MaskedKey = maskMCPKey(masked)
		}
		list = append(list, v)
	}

	// 环境变量来源的绑定只回概要，不回任何 key 片段（明文只在 os.Getenv 里）。
	envCount := 0
	for token, b := range mcpKeys.bindings {
		if _, ok := dbKeyTokens()[token]; ok {
			continue
		}
		envCount++
		_ = b
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"dbKeys":          list,
		"envBindingCount": envCount,
	}})
}

// dbKeyTokens 返回当前 DB 里所有 key 的明文集合，用于区分 DB / 环境变量来源。
// 仅内存使用，不对外输出。
func dbKeyTokens() map[string]struct{} {
	out := map[string]struct{}{}
	rows, err := db.Query("SELECT key_ciphertext FROM mcp_keys")
	if err != nil {
		return out
	}
	defer rows.Close()
	for rows.Next() {
		var ct string
		if err := rows.Scan(&ct); err != nil {
			continue
		}
		if token, derr := decryptMCPKey(ct); derr == nil {
			out[token] = struct{}{}
		}
	}
	return out
}

type mcpKeyInput struct {
	Key       string `json:"key"`
	GroupName string `json:"groupName"`
	Name      string `json:"name"`
	Slug      string `json:"slug"`
	CDPHTTP   string `json:"cdpHttp"`
}

func addMCPKey(w http.ResponseWriter, r *http.Request) {
	var in mcpKeyInput
	if err := json.NewDecoder(r.Body).Decode(&in); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	key := strings.TrimSpace(in.Key)
	if key == "" {
		writeJSON(w, Response[any]{Code: 400, Message: "key 不能为空"})
		return
	}
	name := strings.TrimSpace(in.Name)
	if name == "" {
		writeJSON(w, Response[any]{Code: 400, Message: "配置名不能为空"})
		return
	}
	group := strings.TrimSpace(in.GroupName)
	if group == "" {
		group = defaultMCPGroupName
	}
	if strings.Contains(name, "/") {
		writeJSON(w, Response[any]{Code: 400, Message: "配置名不能包含 /"})
		return
	}

	fp := mcpKeyFingerprint(key)
	var dup int
	if err := db.QueryRow("SELECT COUNT(*) FROM mcp_keys WHERE key_fp=?", fp).Scan(&dup); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	if dup > 0 {
		writeJSON(w, Response[any]{Code: 400, Message: "该 key 已存在"})
		return
	}

	cdpHTTP, errMsg := normalizeCDPHTTP(in.CDPHTTP)
	if errMsg != "" {
		writeJSON(w, Response[any]{Code: 400, Message: errMsg})
		return
	}

	slug := slugForToken(name, in.Slug)
	if strings.TrimSpace(in.Slug) != "" {
		// 手填后缀严格查重，撞了明确报错。
		if err := checkMCPSlugAvailable(slug, 0); err != nil {
			writeJSON(w, Response[any]{Code: 400, Message: err.Error()})
			return
		}
	} else {
		// 留空按配置名生成，撞了自动追加 -2、-3。
		slug = uniqueDBSlug(slug, 0)
	}

	ct, err := encryptMCPKey(key)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: "加密失败：" + err.Error()})
		return
	}
	gid, err := ensureMCPGroup(group)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	rawPID, _, err := ensureMCPProfile(gid, name)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	profileID := encodeID(rawPID)

	now := time.Now().UnixMilli()
	res, err := db.Exec(`INSERT INTO mcp_keys
		(key_fp, key_ciphertext, profile_id, group_name, name, slug, cdp_http, created_at, updated_at)
		VALUES (?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		fp, ct, profileID, group, name, slug, cdpHTTP, now, now)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	rowID, _ := res.LastInsertId()
	reloadMCPBindings()

	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: mcpKeyView{
		ID: encodeID(rowID), MaskedKey: maskMCPKey(key), GroupName: group,
		Name: name, Slug: slug, ProfileID: profileID, CDPHTTP: cdpHTTP,
		CreatedAt: now, UpdatedAt: now, Source: "db",
	}})
}

func updateMCPKey(w http.ResponseWriter, r *http.Request) {
	var body struct {
		ID        string  `json:"id"`
		Key       *string `json:"key"`
		GroupName *string `json:"groupName"`
		Name      *string `json:"name"`
		Slug      *string `json:"slug"`
		CDPHTTP   *string `json:"cdpHttp"`
	}
	if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	rawID := decodeID(body.ID)
	var fp, ct, group, name, slug, profileID, cdpHTTP string
	var createdAt int64
	err := db.QueryRow(`SELECT key_fp, key_ciphertext, group_name, name, slug, profile_id, cdp_http, created_at
		FROM mcp_keys WHERE id=?`, rawID).Scan(&fp, &ct, &group, &name, &slug, &profileID, &cdpHTTP, &createdAt)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, Response[any]{Code: 404, Message: "key 不存在"})
		return
	}
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}

	var plain string
	if body.Key != nil {
		plain = strings.TrimSpace(*body.Key)
		if plain == "" {
			writeJSON(w, Response[any]{Code: 400, Message: "key 不能为空"})
			return
		}
		newFP := mcpKeyFingerprint(plain)
		var dup int
		if err := db.QueryRow("SELECT COUNT(*) FROM mcp_keys WHERE key_fp=? AND id<>?", newFP, rawID).Scan(&dup); err != nil {
			writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
			return
		}
		if dup > 0 {
			writeJSON(w, Response[any]{Code: 400, Message: "该 key 已存在"})
			return
		}
		encrypted, err := encryptMCPKey(plain)
		if err != nil {
			writeJSON(w, Response[any]{Code: 500, Message: "加密失败：" + err.Error()})
			return
		}
		fp, ct = newFP, encrypted
	}
	if body.GroupName != nil {
		g := strings.TrimSpace(*body.GroupName)
		if g != "" {
			group = g
		}
	}
	if body.Name != nil {
		n := strings.TrimSpace(*body.Name)
		if n == "" || strings.Contains(n, "/") {
			writeJSON(w, Response[any]{Code: 400, Message: "配置名不能为空且不能包含 /"})
			return
		}
		name = n
	}
	if body.Slug != nil {
		if strings.TrimSpace(*body.Slug) == "" {
			// 留空按（可能已更新的）配置名重新生成，撞了自动追加 -2、-3。
			slug = uniqueDBSlug(slugForToken(name, ""), rawID)
		} else {
			// 手填后缀严格查重。
			slug = slugForToken(name, *body.Slug)
			if err := checkMCPSlugAvailable(slug, rawID); err != nil {
				writeJSON(w, Response[any]{Code: 400, Message: err.Error()})
				return
			}
		}
	} else if err := checkMCPSlugAvailable(slug, rawID); err != nil {
		// 未提交 slug 字段时保持原值，仍校验不与其它 key 冲突。
		writeJSON(w, Response[any]{Code: 400, Message: err.Error()})
		return
	}
	if body.CDPHTTP != nil {
		norm, errMsg := normalizeCDPHTTP(*body.CDPHTTP)
		if errMsg != "" {
			writeJSON(w, Response[any]{Code: 400, Message: errMsg})
			return
		}
		cdpHTTP = norm
	}

	gid, err := ensureMCPGroup(group)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	rawPID, _, err := ensureMCPProfile(gid, name)
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	profileID = encodeID(rawPID)

	now := time.Now().UnixMilli()
	if _, err := db.Exec(`UPDATE mcp_keys SET key_fp=?, key_ciphertext=?, profile_id=?,
		group_name=?, name=?, slug=?, cdp_http=?, updated_at=? WHERE id=?`,
		fp, ct, profileID, group, name, slug, cdpHTTP, now, rawID); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	reloadMCPBindings()

	masked := maskMCPKey(plain)
	if masked == "" || masked == "****" {
		if dec, derr := decryptMCPKey(ct); derr == nil {
			masked = maskMCPKey(dec)
		}
	}
	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: mcpKeyView{
		ID: body.ID, MaskedKey: masked, GroupName: group, Name: name,
		Slug: slug, ProfileID: profileID, CDPHTTP: cdpHTTP, CreatedAt: createdAt, UpdatedAt: now, Source: "db",
	}})
}

func deleteMCPKey(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeJSON(w, Response[any]{Code: 400, Message: "invalid request body"})
		return
	}
	if _, err := db.Exec("DELETE FROM mcp_keys WHERE id=?", decodeID(req.ID)); err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	reloadMCPBindings()
	writeJSON(w, Response[any]{Code: 200, Message: "success"})
}

// writeReissueError 用真实 HTTP 状态码回错误。续期是下载型接口，前端用原生 fetch +
// res.ok 判断成败（不能走 JSON 拦截器），所以不能用 writeJSON 的固定 200。
func writeReissueError(w http.ResponseWriter, status int, msg string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	json.NewEncoder(w).Encode(Response[any]{Code: status, Message: msg})
}

// reissueMCPKeyTicket 从后台为某个 DB key 重新签发一张下载票据，并直接下发预填脚本。
// 用于票据过期或 manager 重启后给使用方换一张新脚本，不必手工拿长期 key 重新处理。
// 票据有效期与公开下载一致（默认 24h，MCP_SHIM_TICKET_TTL 可覆盖）。
// 长期 key 只在内存里解密一次用于签票据，绝不写进响应或日志。
func reissueMCPKeyTicket(w http.ResponseWriter, r *http.Request) {
	var req struct {
		ID string `json:"id"`
	}
	if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
		writeReissueError(w, http.StatusBadRequest, "invalid request body")
		return
	}

	var ct, profileID, slug, cdpHTTP string
	err := db.QueryRow(`SELECT key_ciphertext, profile_id, slug, cdp_http FROM mcp_keys WHERE id=?`, decodeID(req.ID)).
		Scan(&ct, &profileID, &slug, &cdpHTTP)
	if errors.Is(err, sql.ErrNoRows) {
		writeReissueError(w, http.StatusNotFound, "key 不存在")
		return
	}
	if err != nil {
		writeReissueError(w, http.StatusInternalServerError, err.Error())
		return
	}
	longToken, derr := decryptMCPKey(ct)
	if derr != nil {
		writeReissueError(w, http.StatusInternalServerError, "解密失败：主密钥可能已变更")
		return
	}

	target := &shimPrefill{
		token:    shimTicket(longToken, profileID),
		httpBase: keyHTTPBase(r, cdpHTTP),
		slug:     slug,
	}
	data, path, rerr := readShimSource()
	if rerr != nil {
		writeReissueError(w, http.StatusNotFound, "chrome-mcp 不在本机（"+path+"），可从镜像里 docker cp 取出")
		return
	}
	body, filename := buildShimScript(data, target)
	writeShimDownload(w, body, filename)
}

// getMCPKeyDownloadURL 为某个 DB key 签发下载票据，并拼出可直接 curl 的完整下载地址。
// 地址里只放短期票据，绝不放长期 key；票据到期/manager 重启后需重新获取。
// 长期 key 只在内存里解密一次用于签票据，不写进响应或日志。
func getMCPKeyDownloadURL(w http.ResponseWriter, r *http.Request) {
	idStr := strings.TrimSpace(r.URL.Query().Get("id"))
	if idStr == "" {
		writeJSON(w, Response[any]{Code: 400, Message: "缺少 id"})
		return
	}

	var ct, profileID, slug, cdpHTTP string
	err := db.QueryRow(`SELECT key_ciphertext, profile_id, slug, cdp_http FROM mcp_keys WHERE id=?`, decodeID(idStr)).
		Scan(&ct, &profileID, &slug, &cdpHTTP)
	if errors.Is(err, sql.ErrNoRows) {
		writeJSON(w, Response[any]{Code: 404, Message: "key 不存在"})
		return
	}
	if err != nil {
		writeJSON(w, Response[any]{Code: 500, Message: err.Error()})
		return
	}
	longToken, derr := decryptMCPKey(ct)
	if derr != nil {
		writeJSON(w, Response[any]{Code: 500, Message: "解密失败：主密钥可能已变更"})
		return
	}

	base := keyHTTPBase(r, cdpHTTP)
	ticket := shimTicket(longToken, profileID)
	filename := "chrome-mcp"
	if slug != "" {
		filename += "-" + slug
	}
	dlPath := "/chrome-mcp"
	if slug != "" {
		dlPath += "-" + url.PathEscape(slug)
	}
	downloadURL := strings.TrimRight(base, "/") + dlPath + "?token=" + url.QueryEscape(ticket)

	writeJSON(w, Response[any]{Code: 200, Message: "success", Data: map[string]any{
		"url":       downloadURL,
		"filename":  filename,
		"expiresIn": shimTicketTTL().String(),
	}})
}

// checkMCPSlugAvailable 校验 slug 未被其它 DB key 占用；excludeID 为 0 时表示新增。
func checkMCPSlugAvailable(slug string, excludeID int64) error {
	var dup int
	if err := db.QueryRow("SELECT COUNT(*) FROM mcp_keys WHERE slug=? AND id<>?", slug, excludeID).Scan(&dup); err != nil {
		return err
	}
	if dup > 0 {
		return fmt.Errorf("下载名后缀「%s」已被其他 key 使用", slug)
	}
	return nil
}

// reloadMCPBindings 在后台 CRUD 后让改动立即生效。env 来源的绑定按原逻辑重建，
// DB 来源覆盖同 token 的 env 绑定，解密失败的单条只记日志跳过，不影响服务。
func reloadMCPBindings() {
	if err := initMCPKeys(); err != nil {
		log.Printf("[MCP] WARNING: 重新加载 key 绑定失败：%v", err)
	}
}
