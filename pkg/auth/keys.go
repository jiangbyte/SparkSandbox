package auth

import (
	"strings"
	"sync/atomic"
)

// KeyTable 不可变密钥快照，请求路径无锁只读。
type KeyTable struct {
	byID map[string]string
}

// NewKeyTable 构建密钥表；忽略空 Id/Secret。
func NewKeyTable(pairs map[string]string) *KeyTable {
	m := make(map[string]string, len(pairs))
	for id, secret := range pairs {
		id = strings.TrimSpace(id)
		secret = strings.TrimSpace(secret)
		if id == "" || secret == "" {
			continue
		}
		m[id] = secret
	}
	return &KeyTable{byID: m}
}

func (t *KeyTable) Lookup(id string) (secret string, ok bool) {
	if t == nil {
		return "", false
	}
	secret, ok = t.byID[id]
	return secret, ok
}

func (t *KeyTable) Len() int {
	if t == nil {
		return 0
	}
	return len(t.byID)
}

func (t *KeyTable) FirstID() string {
	if t == nil {
		return ""
	}
	for id := range t.byID {
		return id
	}
	return ""
}

func (t *KeyTable) FirstSecret() string {
	if t == nil {
		return ""
	}
	for _, s := range t.byID {
		return s
	}
	return ""
}

// AtomicKeys 支持热替换的密钥表。
type AtomicKeys struct {
	v atomic.Value // *KeyTable
}

func (a *AtomicKeys) Store(t *KeyTable) {
	if t == nil {
		t = NewKeyTable(nil)
	}
	a.v.Store(t)
}

func (a *AtomicKeys) Load() *KeyTable {
	v := a.v.Load()
	if v == nil {
		return NewKeyTable(nil)
	}
	return v.(*KeyTable)
}

func (a *AtomicKeys) Lookup(id string) (string, bool) {
	return a.Load().Lookup(id)
}
