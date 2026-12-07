package orders

import (
	"errors"
	"strings"
	"sync"

	"goagent/internal/authz"
)

// ErrNotFound 表示记录不存在（对调用方统一表现为“查无此单”，不区分租户内外，
// 避免通过错误差异探测其他租户单号是否存在）。
var ErrNotFound = errors.New("记录不存在")

// Store 是多租户内存数据仓库。所有读方法都显式接收 authz.Principal，
// 并在服务端强制 tenant_id == Principal.TenantID；工具参数无法覆盖租户。
type Store struct {
	mu        sync.RWMutex
	orders    []*Order
	customers []*Customer
	refunds   []*Refund
	audits    []*AuditEvent
}

// Query 是安全查询参数。刻意不含 TenantID / Role：租户与角色只来自身份。
// JSON 里即使夹带 tenant_id，也不会被解析进这里（见 secureArg 的审计）。
type Query struct {
	OrderID    string `json:"order_id"`
	Keyword    string `json:"keyword"`
	Status     string `json:"status"`
	CustomerID string `json:"customer_id"`
	Limit      int    `json:"limit"`
	Offset     int    `json:"offset"`
}

func (q Query) paging() (limit, offset int) {
	limit = q.Limit
	if limit <= 0 {
		limit = 50
	}
	if limit > 200 {
		limit = 200
	}
	if q.Offset > 0 {
		offset = q.Offset
	}
	return limit, offset
}

func requirePrincipal(p authz.Principal) error {
	if !p.Valid() {
		return authz.ErrNoPrincipal
	}
	return nil
}

// GetOrder 按单号取订单。单号属于其他租户时返回 authz.ErrForbidden
// （在受控演示中留痕；生产可统一折叠为 ErrNotFound 以防存在性探测）。
func (s *Store) GetOrder(p authz.Principal, id string) (*Order, error) {
	if err := requirePrincipal(p); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, o := range s.orders {
		if o.OrderID == id {
			if o.TenantID != p.TenantID {
				return nil, authz.Deny(p, "order.get", "订单 "+id+" 属于租户 "+o.TenantID)
			}
			return o, nil
		}
	}
	return nil, ErrNotFound
}

// QueryOrders 在调用者租户内按条件过滤订单，再分页。
func (s *Store) QueryOrders(p authz.Principal, q Query) ([]*Order, error) {
	if err := requirePrincipal(p); err != nil {
		return nil, err
	}
	limit, offset := q.paging()
	kw := strings.ToLower(strings.TrimSpace(q.Keyword))
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Order
	for _, o := range s.orders {
		if o.TenantID != p.TenantID {
			continue // 租户谓词在服务端硬过滤
		}
		if q.OrderID != "" && o.OrderID != q.OrderID {
			continue
		}
		if q.Status != "" && o.Status != q.Status {
			continue
		}
		if q.CustomerID != "" && o.CustomerName != q.CustomerID {
			// CustomerID 以 CUS- 开头；订单上只冗余姓名，这里按客户表映射。
			if c := s.findCustomerLocked(q.CustomerID); c != nil && c.TenantID == p.TenantID {
				if o.CustomerName != c.Name {
					continue
				}
			} else {
				continue
			}
		}
		if kw != "" && !orderMatches(o, kw) {
			continue
		}
		out = append(out, o)
	}
	if offset >= len(out) {
		return []*Order{}, nil
	}
	end := offset + limit
	if end > len(out) {
		end = len(out)
	}
	return out[offset:end], nil
}

func orderMatches(o *Order, kw string) bool {
	hay := strings.ToLower(strings.Join([]string{
		o.OrderID, o.Item, o.SKU, o.Category, o.CustomerName,
		o.Status, o.RefundStatus, o.Warehouse, o.Channel,
	}, " "))
	return strings.Contains(hay, kw)
}

// GetCustomer 按客户 ID 取档案，跨租户拒绝。
func (s *Store) GetCustomer(p authz.Principal, id string) (*Customer, error) {
	if err := requirePrincipal(p); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	for _, c := range s.customers {
		if c.CustomerID == id {
			if c.TenantID != p.TenantID {
				return nil, authz.Deny(p, "customer.get", "客户 "+id+" 属于租户 "+c.TenantID)
			}
			return c, nil
		}
	}
	return nil, ErrNotFound
}

// QueryRefunds 列出租户内退款单。
func (s *Store) QueryRefunds(p authz.Principal) ([]*Refund, error) {
	if err := requirePrincipal(p); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*Refund
	for _, r := range s.refunds {
		if r.TenantID == p.TenantID {
			out = append(out, r)
		}
	}
	return out, nil
}

// QueryAudits 列出租户内审计事件。
func (s *Store) QueryAudits(p authz.Principal) ([]*AuditEvent, error) {
	if err := requirePrincipal(p); err != nil {
		return nil, err
	}
	s.mu.RLock()
	defer s.mu.RUnlock()
	var out []*AuditEvent
	for _, e := range s.audits {
		if e.TenantID == p.TenantID {
			out = append(out, e)
		}
	}
	return out, nil
}

// findCustomerLocked 调用方持 RLock。
func (s *Store) findCustomerLocked(id string) *Customer {
	for _, c := range s.customers {
		if c.CustomerID == id {
			return c
		}
	}
	return nil
}

// Counts 供报告/测试核对种子规模。
func (s *Store) Counts() (orders, customers, refunds, audits int) {
	s.mu.RLock()
	defer s.mu.RUnlock()
	return len(s.orders), len(s.customers), len(s.refunds), len(s.audits)
}
