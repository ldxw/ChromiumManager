package main

import (
	"encoding/json"
	"log"
	"sync"
	"sync/atomic"
	"time"
)

// appShuttingDown 在应用退出流程开始时置位，此后运行态变化（stopAllBrowsers 关窗口
// 触发的 delete）不再覆盖快照，从而保留退出前最后的状态供下次恢复。
var appShuttingDown atomic.Bool

// launchMu 让「检查是否已运行 + 启动」原子化。开机自启与会话恢复两条路径可能撞上
// 同一个配置，各自 isRunning 后都去 launchProfileByID 会把它起两次（抢同一
// user-data-dir、runningProfiles 互相覆盖）。两条路径都改走 ensureProfileRunning。
var launchMu sync.Mutex

// launchProfileFn 是 launchProfileByID 的可替换入口，单测据此注入计数实现验证去重。
var launchProfileFn = launchProfileByID

// ensureProfileRunning 确保配置已运行，后到的路径看到已启动就直接跳过。
func ensureProfileRunning(id string) error {
	launchMu.Lock()
	defer launchMu.Unlock()
	if isRunning(id) {
		return nil
	}
	return launchProfileFn(id)
}

// 会话恢复：把「退出前正在运行的配置」记到库里，下次启动自动重开。
//
// 快照在运行态每次变化时实时写入（挂 broadcastRunning），而不是退出时抓——这样
// Windows 托盘退出、SIGTERM、甚至被强杀都能保留最后状态。键是稳定的配置 ID，
// 读取时用 launchProfileByID 拉起；配置若已被删除会启动失败，只记日志不影响其余。
const sessionRunningProfilesKey = "session_running_profiles"

// saveRunningSnapshot 把当前运行中的配置 ID 写成 JSON 数组并存库。
// 由 broadcastRunning 传入刚算好的运行态快照，避免重复加锁或取到不一致的状态。
func saveRunningSnapshot(ids []string) {
	if db == nil || appShuttingDown.Load() {
		return
	}
	data, err := json.Marshal(ids)
	if err != nil {
		log.Printf("[Restore] 序列化运行快照失败：%v", err)
		return
	}
	if err := mcpSettingSet(sessionRunningProfilesKey, string(data)); err != nil {
		log.Printf("[Restore] 保存运行快照失败：%v", err)
	}
}

// loadRunningSnapshot 读取上次运行中的配置 ID。空库/损坏 JSON 都当作「没有要恢复的」。
func loadRunningSnapshot() []string {
	var ids []string
	raw := mcpSettingGet(sessionRunningProfilesKey)
	if raw == "" {
		return nil
	}
	if err := json.Unmarshal([]byte(raw), &ids); err != nil {
		log.Printf("[Restore] 运行快照解析失败，忽略：%v", err)
		return nil
	}
	return ids
}

// restoreRunningProfiles 在启动后重开上次运行中的配置。
// 内部起 goroutine，由 startServer 调用后立即返回，不拖慢 HTTP 监听；多个配置
// 间隔一秒，让上一个先稳住，避免一起抢 CPU 与磁盘。
func restoreRunningProfiles() {
	ids := loadRunningSnapshot()
	if len(ids) == 0 {
		return
	}
	go func() {
		log.Printf("[Restore] 正在恢复上次运行的 %d 个配置", len(ids))
		for i, id := range ids {
			if i > 0 {
				time.Sleep(time.Second)
			}
			if err := ensureProfileRunning(id); err != nil {
				log.Printf("[Restore] 恢复配置「%s」失败：%v", id, err)
				continue
			}
			log.Printf("[Restore] 已恢复配置「%s」", id)
		}
	}()
}
