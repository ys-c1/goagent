package authz

import (
	"encoding/json"
	"fmt"
	"os"
	"sync"
	"time"
)

// 审计决策取值。
const (
	DecisionAllow   = "allow"   // 边界/数据层放行
	DecisionDeny    = "deny"    // 身份或授权不通过
	DecisionScoped  = "scoped"  // 已按租户过滤后返回
	DecisionProject = "project" // 已做字段裁剪
)

// AuditEvent 是一条可证明的授权决策记录：谁（Principal）在什么时候对哪个
// 工具做了什么决策、命中哪条策略、影响多少行/列。
type AuditEvent struct {
	TS        time.Time `json:"ts"`
	Stage     string    `json:"stage"` // gate=调用边界；data=服务端数据层
	Decision  string    `json:"decision"`
	UserID    string    `json:"user_id"`
	TenantID  string    `json:"tenant_id"`
	Role      string    `json:"role"`
	Tool      string    `json:"tool"`
	Reason    string    `json:"reason,omitempty"`
	Rows      int       `json:"rows,omitempty"`
	Fields    int       `json:"fields,omitempty"`
	Principal string    `json:"principal,omitempty"`
}

// AuditLog 是并发安全的内存审计环，可同时落 JSONL 文件。
type AuditLog struct {
	mu     sync.Mutex
	events []AuditEvent
	sink   *os.File // 可选 JSONL 追加文件
}

// NewAuditLog 建内存审计日志。
func NewAuditLog() *AuditLog { return &AuditLog{} }

// SetJSONL 把审计事件追加写入 path（每行一个 JSON）。打开失败返回错误。
func (l *AuditLog) SetJSONL(path string) error {
	f, err := os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0o644)
	if err != nil {
		return fmt.Errorf("打开审计文件 %s: %w", path, err)
	}
	l.mu.Lock()
	l.sink = f
	l.mu.Unlock()
	return nil
}

// Close 关闭 JSONL sink。
func (l *AuditLog) Close() error {
	l.mu.Lock()
	defer l.mu.Unlock()
	if l.sink != nil {
		err := l.sink.Close()
		l.sink = nil
		return err
	}
	return nil
}

// Log 追加一条事件；带时间戳并在有 sink 时同步写 JSONL。
func (l *AuditLog) Log(e AuditEvent) {
	if e.TS.IsZero() {
		e.TS = time.Now().UTC()
	}
	if e.Principal == "" && (e.UserID != "" || e.TenantID != "" || e.Role != "") {
		e.Principal = Principal{UserID: e.UserID, TenantID: e.TenantID, Role: e.Role}.String()
	}
	l.mu.Lock()
	l.events = append(l.events, e)
	sink := l.sink
	l.mu.Unlock()
	if sink != nil {
		raw, err := json.Marshal(e)
		if err == nil {
			_, _ = sink.Write(append(raw, '\n'))
		}
	}
}

// LogPrincipal 是 Log 的便捷封装。
func (l *AuditLog) LogPrincipal(p Principal, stage, decision, tool, reason string, rows, fields int) {
	l.Log(AuditEvent{
		Stage: stage, Decision: decision,
		UserID: p.UserID, TenantID: p.TenantID, Role: p.Role,
		Tool: tool, Reason: reason, Rows: rows, Fields: fields,
	})
}

// Events 返回事件快照（按记录顺序）。
func (l *AuditLog) Events() []AuditEvent {
	l.mu.Lock()
	defer l.mu.Unlock()
	return append([]AuditEvent(nil), l.events...)
}

// CountDecision 统计某决策的事件数。
func (l *AuditLog) CountDecision(decision string) int {
	n := 0
	for _, e := range l.Events() {
		if e.Decision == decision {
			n++
		}
	}
	return n
}
