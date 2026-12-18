package main

import (
	"context"
	"encoding/json"
	"log"
	"sync"
	"time"
)

// 全局指纹注入器：在 browser 级 CDP 连接上开 Target.setAutoAttach，
// 每个新页面（含新标签、iframe、弹窗）在文档脚本执行前注入指纹脚本，注入后放行 target。
// 与 MCP 工具是否调用无关，覆盖 launch 之后用户自己开的每一个页面。

const injectCallTimeout = 10 * time.Second

type globalInjector struct {
	client   *cdpClient
	script   string
	detached chan struct{}
	once     sync.Once
}

type targetAttachedEvent struct {
	SessionID string `json:"sessionId"`
	TargetID  string `json:"targetId"`
	TargetInfo struct {
		Type string `json:"type"`
		URL  string `json:"url"`
	} `json:"targetInfo"`
	WaitingForDebugger bool `json:"waitingForDebugger"`
}

// startGlobalInjector 在 CDP 就绪后调用。conn 必须是 browser 级 websocket。
// fg 来自该 profile 的指纹配置；脚本内容此时已经固化，profile 停止前有效。
func startGlobalInjector(conn *cdpClient, fg FingerprintConfig) *globalInjector {
	gi := &globalInjector{
		client:   conn,
		script:   buildAntiDetectScript(fg),
		detached: make(chan struct{}),
	}

	// 已有页面补注入（setAutoAttach 之前的 target 不会触发 attachedToTarget）。
	gi.injectExistingTargets()

	// 监听新 target。回调里只解析事件并起 goroutine，避免堵住 readLoop。
	conn.setEventHandler(func(msg cdpMessage) {
		if msg.Method != "Target.attachedToTarget" {
			return
		}
		var ev targetAttachedEvent
		if json.Unmarshal(msg.Params, &ev) != nil || ev.TargetInfo.Type != "page" {
			return
		}
		session := ev.SessionID
		waiting := ev.WaitingForDebugger
		go gi.injectTarget(session, waiting)
	})

	ctx, cancel := context.WithTimeout(context.Background(), injectCallTimeout)
	defer cancel()
	_, err := conn.send(ctx, "", "Target.setAutoAttach", map[string]any{
		"autoAttach":            true,
		"waitForDebuggerOnStart": true,
		"flatten":               true,
	})
	if err != nil {
		log.Printf("[Inject] 开启 Target.setAutoAttach 失败：%v", err)
	}
	return gi
}

// injectExistingTargets 对当前已存在的 page target 补注入。
func (gi *globalInjector) injectExistingTargets() {
	ctx, cancel := context.WithTimeout(context.Background(), injectCallTimeout)
	defer cancel()
	raw, err := gi.client.send(ctx, "", "Target.getTargets", nil)
	if err != nil {
		log.Printf("[Inject] 枚举已有页面失败：%v", err)
		return
	}
	var resp struct {
		TargetInfos []struct {
			TargetID string `json:"targetId"`
			Type     string `json:"type"`
		} `json:"targetInfos"`
	}
	if json.Unmarshal(raw, &resp) != nil {
		return
	}
	for _, t := range resp.TargetInfos {
		if t.Type != "page" {
			continue
		}
		attached, err := gi.client.send(ctx, "", "Target.attachToTarget", map[string]any{
			"targetId": t.TargetID,
			"flatten":  true,
		})
		if err != nil {
			continue
		}
		var a struct {
			SessionID string `json:"sessionId"`
		}
		if json.Unmarshal(attached, &a) == nil && a.SessionID != "" {
			gi.injectTarget(a.SessionID, false)
		}
	}
}

// injectTarget 给一个已 attach 的页面会话注入脚本，并在需要时放行等待调试器的 target。
func (gi *globalInjector) injectTarget(sessionID string, waitingForDebugger bool) {
	ctx, cancel := context.WithTimeout(context.Background(), injectCallTimeout)
	defer cancel()

	_, err := gi.client.send(ctx, sessionID, "Page.enable", nil)
	if err != nil {
		log.Printf("[Inject] Page.enable 失败：%v", err)
	}
	_, err = gi.client.send(ctx, sessionID, "Page.addScriptToEvaluateOnNewDocument", map[string]any{
		"source": gi.script,
	})
	if err != nil {
		log.Printf("[Inject] 注入指纹脚本失败：%v", err)
	}

	// 已经打开的页面，addScript 只对新文档生效，补一次即时执行。
	_, _ = gi.client.send(ctx, sessionID, "Runtime.evaluate", map[string]any{
		"expression": gi.script,
	})

	// 顺序关键：waitForDebuggerOnStart 会让 target 暂停，注入完必须放行，否则页面卡死。
	if waitingForDebugger {
		_, err = gi.client.send(ctx, sessionID, "Runtime.runIfWaitingForDebugger", nil)
		if err != nil {
			log.Printf("[Inject] 放行 target 失败：%v", err)
		}
	}
}

func (gi *globalInjector) stop() {
	if gi == nil {
		return
	}
	gi.once.Do(func() { close(gi.detached) })
}
