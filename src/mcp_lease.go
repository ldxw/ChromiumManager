package main

import (
	"context"
	"errors"
	"fmt"
	"sync"
	"sync/atomic"
	"time"
)

// 排他租约：同一配置在任一时刻只允许一个 AI 客户端操作。
// 绑定 key 下每个 key 是一个独立 owner（binding.String()）；stdio/admin 下
// 统一是 "admin"。没有任何租约时一律放行，保持旧客户端的向后兼容。

const (
	defaultLeaseTTL = 120  // 秒
	maxLeaseTTL     = 1800 // 秒，30 分钟
)

type profileLease struct {
	owner     string
	id        string
	expiresAt time.Time
	handoff   bool   // 是否处于人工接管；此时 checkLease 一律拒绝
	reason    string // handoff 原因
	message   string // handoff 提示
}

var (
	leasesMu sync.RWMutex
	leases   = map[string]*profileLease{}
	leaseSeq atomic.Uint64
)

func nextLeaseID() string {
	return fmt.Sprintf("%x-%x", time.Now().UnixNano(), leaseSeq.Add(1))
}

func clampLeaseTTL(ttlSec int) int {
	if ttlSec <= 0 {
		return defaultLeaseTTL
	}
	if ttlSec > maxLeaseTTL {
		return maxLeaseTTL
	}
	return ttlSec
}

// pruneLeaseLocked 清理一条已过期且未处于人工接管的租约。调用方须持 leasesMu 写锁。
// handoff 租约永不因过期被清理，保证「等待人工接管」一直持续到显式 resume。
func pruneLeaseLocked(profileID string) {
	if l, ok := leases[profileID]; ok && !l.handoff && !time.Now().Before(l.expiresAt) {
		delete(leases, profileID)
	}
}

// leaseOwner 返回当前请求的租约 owner：绑定 key 用 binding.String()，否则 admin。
func leaseOwner(ctx context.Context) string {
	if b := bindingFrom(ctx); b != nil {
		return b.String()
	}
	return "admin"
}

// claimLease 获取（或同 owner 续期）配置的排他租约，返回本次租约 id。
// 被其他 owner 占用且未过期时返回含「已被占用」的错误；ttlSec 缺省 120、上限 1800。
func claimLease(profileID, owner string, ttlSec int) (string, error) {
	ttl := clampLeaseTTL(ttlSec)
	leasesMu.Lock()
	defer leasesMu.Unlock()
	pruneLeaseLocked(profileID)

	expires := time.Now().Add(time.Duration(ttl) * time.Second)
	if l, ok := leases[profileID]; ok {
		if l.owner != "" && l.owner != owner {
			return "", fmt.Errorf("配置 %s 已被占用（占用者：%s）", profileID, l.owner)
		}
		l.id = nextLeaseID()
		l.owner = owner
		l.expiresAt = expires
		return l.id, nil
	}
	id := nextLeaseID()
	leases[profileID] = &profileLease{owner: owner, id: id, expiresAt: expires}
	return id, nil
}

// renewLease 续期属于 owner 的租约；ttlSec 同 claimLease 的缺省/上限规则。
func renewLease(profileID, owner string, ttlSec int) error {
	ttl := clampLeaseTTL(ttlSec)
	leasesMu.Lock()
	defer leasesMu.Unlock()
	pruneLeaseLocked(profileID)
	l, ok := leases[profileID]
	if !ok {
		return fmt.Errorf("配置 %s 当前没有租约，请先 claim", profileID)
	}
	if l.owner != owner {
		return fmt.Errorf("配置 %s 的租约不属于你（占用者：%s）", profileID, l.owner)
	}
	l.expiresAt = time.Now().Add(time.Duration(ttl) * time.Second)
	return nil
}

// releaseLease 释放配置的租约（连同 handoff 状态一并清除）。
func releaseLease(profileID string) error {
	leasesMu.Lock()
	defer leasesMu.Unlock()
	delete(leases, profileID)
	return nil
}

// checkLease 在浏览器操作前校验占用：别人占用或人工接管时报错；
// 无租约或租约已过期时放行（向后兼容，也为租约自然到期兜底）。
func checkLease(profileID, owner string) error {
	leasesMu.Lock()
	defer leasesMu.Unlock()
	l, ok := leases[profileID]
	if !ok {
		return nil
	}
	// handoff 优先于过期：人工接管期间即便租约过期也持续拒绝，直到显式 resume。
	if l.handoff {
		msg := "等待人工接管"
		if l.reason != "" {
			msg += "：" + l.reason
		}
		if l.message != "" {
			msg += "（" + l.message + "）"
		}
		return errors.New(msg)
	}
	if !time.Now().Before(l.expiresAt) {
		pruneLeaseLocked(profileID)
		return nil
	}
	if l.owner != owner {
		return fmt.Errorf("配置 %s 已被其他客户端占用（占用者：%s）", profileID, l.owner)
	}
	return nil
}

// setHandoff 标记配置为人工接管中。此后 checkLease 对该配置一律返回
// 「等待人工接管」，直到 resumeLease 清除标记。
func setHandoff(profileID, reason, message string) error {
	leasesMu.Lock()
	defer leasesMu.Unlock()
	pruneLeaseLocked(profileID)
	l, ok := leases[profileID]
	if !ok {
		l = &profileLease{}
		leases[profileID] = l
	}
	l.handoff = true
	l.reason = reason
	l.message = message
	return nil
}

// resumeLease 清除人工接管标记；若该记录没有实际占用者则一并移除。
func resumeLease(profileID string) error {
	leasesMu.Lock()
	defer leasesMu.Unlock()
	if l, ok := leases[profileID]; ok {
		l.handoff = false
		l.reason = ""
		l.message = ""
		if l.owner == "" {
			delete(leases, profileID)
		}
	}
	return nil
}
