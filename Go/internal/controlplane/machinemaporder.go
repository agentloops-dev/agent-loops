package controlplane

import (
	"sync"
	"time"
)

// A Machines map read sorts the visible inventory on its first page. A refresh of a loaded
// map then reads each later page by cursor (#9663). Those pages use the order the first
// page kept, so they do not read the pools and projects or sort again. Each row is checked
// again when its page is read.
const (
	mapOrderLife  = time.Minute
	mapOrdersKept = 256
)

type mapOrder struct {
	ids     []string
	expires time.Time
}

// mapOrders is the order each scope's first page sorted, by scope.
type mapOrders struct {
	mu     sync.Mutex
	scopes map[string]mapOrder
}

// keep keeps a scope's order. With every place taken by an order that has not expired, it
// keeps none, and the next page sorts again.
func (o *mapOrders) keep(scope string, ids []string, now time.Time) {
	o.mu.Lock()
	defer o.mu.Unlock()
	if o.scopes == nil {
		o.scopes = make(map[string]mapOrder)
	}
	if _, ok := o.scopes[scope]; !ok && len(o.scopes) >= mapOrdersKept {
		for key, order := range o.scopes {
			if !now.Before(order.expires) {
				delete(o.scopes, key)
			}
		}
		if len(o.scopes) >= mapOrdersKept {
			return
		}
	}
	o.scopes[scope] = mapOrder{ids: ids, expires: now.Add(mapOrderLife)}
}

// order is a scope's kept order, or false when it has none or it has expired.
func (o *mapOrders) order(scope string, now time.Time) ([]string, bool) {
	o.mu.Lock()
	defer o.mu.Unlock()
	order, ok := o.scopes[scope]
	if !ok || !now.Before(order.expires) {
		delete(o.scopes, scope)
		return nil, false
	}
	return order.ids, true
}
