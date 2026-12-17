package main

import (
	"context"
	"encoding/json"
	"strings"
	"time"
)

// 协作工具：让多个 AI 客户端能显式声明对配置窗口的占用、交回人工、再恢复，
// 与六个浏览器工具的 checkLease 配合实现「同一窗口同时只被一个客户端操作」。

// init 把协作工具纳入绑定 key 白名单，并允许绑定 key 省略 id（由 resolveTarget
// 落到绑定配置），避免改动其他成员负责的 mcp_keys.go。
func init() {
	for _, name := range []string{
		"claim_profile", "release_profile", "renew_profile",
		"handoff_profile", "resume_profile",
	} {
		bindingAllowedTools[name] = true
		bindingIDOptional[name] = true
	}
}

func registerCollabTools(s *mcpServer) {
	s.tools["claim_profile"] = mcpTool{
		Name:        "claim_profile",
		Description: "获取配置的排他租约，占用期间其他客户端的浏览器操作会被拒绝。同 owner 可续期。绑定 key 下以本 key 为 owner。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":     map[string]any{"type": "string", "description": "配置 _id，绑定 key 可省"},
				"owner":  map[string]any{"type": "string", "description": "占用者标识，缺省取当前 key（admin 下为 admin）"},
				"ttlSec": map[string]any{"type": "integer", "description": "租约秒数，默认 120，上限 1800"},
			},
		},
		Handler: toolClaimProfile,
	}

	s.tools["release_profile"] = mcpTool{
		Name:        "release_profile",
		Description: "释放配置的租约，交还给其他客户端。",
		InputSchema: collabIDSchema(),
		Handler:     toolReleaseProfile,
	}

	s.tools["renew_profile"] = mcpTool{
		Name:        "renew_profile",
		Description: "续期本客户端持有的租约。",
		InputSchema: collabIDSchema(),
		Handler:     toolRenewProfile,
	}

	s.tools["handoff_profile"] = mcpTool{
		Name: "handoff_profile",
		Description: "把配置交回人工接管：标记后所有客户端的浏览器操作都会被拒绝，直到 resume_profile。" +
			"若配置正在运行，会把对应浏览器窗口置顶。",
		InputSchema: map[string]any{
			"type": "object",
			"properties": map[string]any{
				"id":      map[string]any{"type": "string", "description": "配置 _id，绑定 key 可省"},
				"reason":  map[string]any{"type": "string", "description": "交回原因，例如「遇到验证码」"},
				"message": map[string]any{"type": "string", "description": "给人工看的提示信息"},
			},
		},
		Handler: toolHandoffProfile,
	}

	s.tools["resume_profile"] = mcpTool{
		Name:        "resume_profile",
		Description: "结束人工接管，恢复 AI 客户端对配置的浏览器操作。",
		InputSchema: collabIDSchema(),
		Handler:     toolResumeProfile,
	}
}

func collabIDSchema() map[string]any {
	return map[string]any{
		"type":       "object",
		"properties": map[string]any{"id": map[string]any{"type": "string", "description": "配置 _id，绑定 key 可省"}},
	}
}

// collabOwner 决定协作工具的 owner：绑定 key 下强制用绑定标识（防止冒充其他 key），
// admin 下允许显式 owner，缺省 admin。
func collabOwner(ctx context.Context, explicit string) string {
	if bindingFrom(ctx) != nil {
		return leaseOwner(ctx)
	}
	if s := strings.TrimSpace(explicit); s != "" {
		return s
	}
	return leaseOwner(ctx)
}

type collabIDArgs struct {
	ID string `json:"id"`
}

func collabProfileID(ctx context.Context, args json.RawMessage) (string, error) {
	var a collabIDArgs
	if err := decodeArgs(args, &a); err != nil {
		return "", err
	}
	return resolveTarget(ctx, a.ID)
}

func toolClaimProfile(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		ID     string `json:"id"`
		Owner  string `json:"owner"`
		TTLSec int    `json:"ttlSec"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	profileID, err := resolveTarget(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	owner := collabOwner(ctx, a.Owner)
	id, err := claimLease(profileID, owner, a.TTLSec)
	if err != nil {
		return nil, err
	}
	return map[string]any{"leased": true, "id": id, "owner": owner, "ttlSec": clampLeaseTTL(a.TTLSec)}, nil
}

func toolReleaseProfile(ctx context.Context, args json.RawMessage) (any, error) {
	profileID, err := collabProfileID(ctx, args)
	if err != nil {
		return nil, err
	}
	if err := releaseLease(profileID); err != nil {
		return nil, err
	}
	return map[string]any{"released": true}, nil
}

func toolRenewProfile(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		ID     string `json:"id"`
		Owner  string `json:"owner"`
		TTLSec int    `json:"ttlSec"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	profileID, err := resolveTarget(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	owner := collabOwner(ctx, a.Owner)
	if err := renewLease(profileID, owner, a.TTLSec); err != nil {
		return nil, err
	}
	return map[string]any{"renewed": true, "owner": owner, "ttlSec": clampLeaseTTL(a.TTLSec)}, nil
}

func toolHandoffProfile(ctx context.Context, args json.RawMessage) (any, error) {
	var a struct {
		ID      string `json:"id"`
		Reason  string `json:"reason"`
		Message string `json:"message"`
	}
	if err := decodeArgs(args, &a); err != nil {
		return nil, err
	}
	profileID, err := resolveTarget(ctx, a.ID)
	if err != nil {
		return nil, err
	}
	if err := setHandoff(profileID, a.Reason, a.Message); err != nil {
		return nil, err
	}

	// 运行中则把窗口置顶，方便人工立刻接管。
	runningMu.Lock()
	rp := runningProfiles[profileID]
	runningMu.Unlock()
	fronted := false
	if rp != nil && rp.cmd != nil && rp.cmd.Process != nil {
		pid := uint32(rp.cmd.Process.Pid)
		fronted = true
		go func() {
			time.Sleep(200 * time.Millisecond)
			bringWindowToFront(pid)
		}()
	}
	return map[string]any{
		"handoff": true,
		"reason":  a.Reason,
		"message": a.Message,
		"fronted": fronted,
	}, nil
}

func toolResumeProfile(ctx context.Context, args json.RawMessage) (any, error) {
	profileID, err := collabProfileID(ctx, args)
	if err != nil {
		return nil, err
	}
	if err := resumeLease(profileID); err != nil {
		return nil, err
	}
	return map[string]any{"resumed": true}, nil
}
