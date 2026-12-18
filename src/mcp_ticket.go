package main

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"sync/atomic"
	"time"
)

// CDP WebSocket 一次性票据：把长期 MCP key 换成短期票据放进 ws URL，
// 避免长期凭证出现在浏览器地址栏 / 日志里。票据在 TTL 内可复用（支持重连）。
const ticketTTL = 10 * time.Minute

type ticketEntry struct {
	token     string
	profileID string
	expiresAt time.Time
}

var ticketStore = struct {
	sync.RWMutex
	entries map[string]ticketEntry
}{entries: make(map[string]ticketEntry)}

// crypto/rand 在极端情况下可能失败，用单调计数兜底，避免生成空票据。
var ticketFallbackCounter atomic.Uint64

func randomTicketID() string {
	b := make([]byte, 16)
	if _, err := rand.Read(b); err == nil {
		return hex.EncodeToString(b)
	}
	n := time.Now().UnixNano() + int64(ticketFallbackCounter.Add(1))
	for i := 0; i < 8; i++ {
		b[i] = byte(n >> (uint(i) * 8))
	}
	return hex.EncodeToString(b)
}

// mintTicket 为 token/profileID 签一个新票据并登记，TTL 为 10 分钟。
func mintTicket(token, profileID string) string {
	return mintTicketWithTTL(token, profileID, ticketTTL)
}

// mintTicketWithTTL 同 mintTicket，但可指定有效期。
// CDP ws 票据用短的 ticketTTL；下载伪装脚本里写死的票据要活得更久（默认 24h），
// 所以单独留这个入口，两边共用同一张表和同一套 resolveTicket 解析。
func mintTicketWithTTL(token, profileID string, ttl time.Duration) string {
	ticket := randomTicketID()
	now := time.Now()

	ticketStore.Lock()
	defer ticketStore.Unlock()
	for k, e := range ticketStore.entries {
		if !e.expiresAt.After(now) {
			delete(ticketStore.entries, k)
		}
	}
	ticketStore.entries[ticket] = ticketEntry{
		token:     token,
		profileID: profileID,
		expiresAt: now.Add(ttl),
	}
	return ticket
}

// pruneExpiredTickets 清掉全部过期票据。mint 时也会顺带清理，但若长时间没人
// 再 mint（例如服务空闲一夜），过期票据会一直占内存——用定时任务兜底。
func pruneExpiredTickets() {
	now := time.Now()
	ticketStore.Lock()
	defer ticketStore.Unlock()
	for k, e := range ticketStore.entries {
		if !e.expiresAt.After(now) {
			delete(ticketStore.entries, k)
		}
	}
}

// startTicketJanitor 启动过期票据的定期清理（每 5 分钟一次）。
func startTicketJanitor() {
	go func() {
		t := time.NewTicker(5 * time.Minute)
		defer t.Stop()
		for range t.C {
			pruneExpiredTickets()
		}
	}()
}

// resolveTicket 查表解析票据。命中且未过期返回原始 token/profileID；
// 过期项会被删除并返回 false。有效票据不删除，便于客户端在 TTL 内重连。
func resolveTicket(ticket string) (string, string, bool) {
	if ticket == "" {
		return "", "", false
	}
	ticketStore.RLock()
	e, ok := ticketStore.entries[ticket]
	ticketStore.RUnlock()
	if !ok {
		return "", "", false
	}
	if !e.expiresAt.After(time.Now()) {
		ticketStore.Lock()
		delete(ticketStore.entries, ticket)
		ticketStore.Unlock()
		return "", "", false
	}
	return e.token, e.profileID, true
}
