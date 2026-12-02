// Package storetest is for tests only: an in-memory keychain that can be
// made to fail, so that no test touches the real keychain.
package storetest

import (
	"errors"
	"fmt"
	"maps"
	"sync"

	"github.com/eswan18/gray/api/internal/cli/store"
)

// MemoryKeychain is a store.Keychain held in memory. It is safe for
// concurrent use.
type MemoryKeychain struct {
	mu      sync.Mutex
	entries map[string]string // service + "/" + account -> secret
	fail    map[string]error  // op -> error
	calls   []string
}

// NewMemoryKeychain returns an empty keychain that fails nothing.
func NewMemoryKeychain() *MemoryKeychain {
	return &MemoryKeychain{entries: map[string]string{}, fail: map[string]error{}}
}

func key(service, account string) string { return service + "/" + account }

// Get returns the secret, or store.ErrNotInKeychain.
func (m *MemoryKeychain) Get(service, account string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, "get "+key(service, account))
	if err := m.fail["get"]; err != nil {
		return "", err
	}
	v, ok := m.entries[key(service, account)]
	if !ok {
		return "", store.ErrNotInKeychain
	}
	return v, nil
}

// Set stores the secret, replacing any.
func (m *MemoryKeychain) Set(service, account, secret string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, "set "+key(service, account))
	if err := m.fail["set"]; err != nil {
		return err
	}
	m.entries[key(service, account)] = secret
	return nil
}

// Delete removes the secret; nil when there is none.
func (m *MemoryKeychain) Delete(service, account string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, "delete "+key(service, account))
	if err := m.fail["delete"]; err != nil {
		return err
	}
	delete(m.entries, key(service, account))
	return nil
}

// Probe is store.Prober's: the error a get, set or delete fails with when
// it is store.ErrKeychainUnavailable (a machine with no keychain), and nil
// otherwise. It is recorded as a call, "probe".
func (m *MemoryKeychain) Probe() error {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.calls = append(m.calls, "probe")
	for _, op := range []string{"get", "set", "delete"} {
		if err := m.fail[op]; errors.Is(err, store.ErrKeychainUnavailable) {
			return err
		}
	}
	return nil
}

// Fail makes op ("get", "set" or "delete") fail with err until Fail(op,
// nil). Fail with err store.ErrKeychainUnavailable (or one wrapping it) acts
// as a machine with no keychain; any other err as a keychain that refuses.
// Any other op is a mistake in the test, and panics.
func (m *MemoryKeychain) Fail(op string, err error) {
	switch op {
	case "get", "set", "delete":
	default:
		panic(fmt.Sprintf("storetest: Fail(%q): the operations are get, set and delete", op))
	}
	m.mu.Lock()
	defer m.mu.Unlock()
	m.fail[op] = err
}

// Entries returns a copy of what is stored, "service/account" -> secret,
// for assertions.
func (m *MemoryKeychain) Entries() map[string]string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return maps.Clone(m.entries)
}

// Calls returns every call made so far, in order, as "get|set|delete
// service/account", for asserting that the keychain was or was not asked.
func (m *MemoryKeychain) Calls() []string {
	m.mu.Lock()
	defer m.mu.Unlock()
	return append([]string(nil), m.calls...)
}
