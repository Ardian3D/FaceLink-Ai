// Package pilotkeys is an isolated candidate adapter. Selection is mandatory;
// it does not enable human processing or change the synthetic staging server.
package pilotkeys

import (
	"context"
	"crypto/rand"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"sync"
)

type Policy string

const (
	Unset           Policy = ""
	DPAPIPersistent Policy = "DPAPI_CURRENT_USER"
	Disposable      Policy = "DISPOSABLE_NO_RESTART_RECOVERY"
)

// Keys returns owned copies. Close cannot erase copies held by callers, paging,
// process dumps or backups. Workers must be drained before closing the provider.
type Keys struct {
	mu     sync.RWMutex
	closed bool
	disk   enrollmentsecure.KeyProvider
	memory map[string][]byte
}

func Provision(policy Policy, root string) error {
	if policy != DPAPIPersistent || root == "" {
		return enrollmentsecure.ErrUnavailable
	}
	return enrollmentsecure.Provision(root)
}
func Open(policy Policy, root string) (*Keys, error) {
	switch policy {
	case DPAPIPersistent:
		if root == "" {
			return nil, enrollmentsecure.ErrUnavailable
		}
		disk, err := enrollmentsecure.LoadKeyProvider(root)
		if err != nil {
			return nil, err
		}
		return &Keys{disk: disk}, nil
	case Disposable:
		if root != "" {
			return nil, enrollmentsecure.ErrUnavailable
		}
		k := &Keys{memory: make(map[string][]byte)}
		for _, purpose := range []string{enrollmentsecure.PendingPhoto, enrollmentsecure.Template} {
			value := make([]byte, 32)
			if _, err := rand.Read(value); err != nil {
				k.Close()
				return nil, enrollmentsecure.ErrUnavailable
			}
			k.memory[purpose] = value
		}
		return k, nil
	default:
		return nil, enrollmentsecure.ErrUnavailable
	}
}
func (k *Keys) Active(ctx context.Context, purpose string) (string, []byte, error) {
	value, err := k.ByVersion(ctx, purpose, "1")
	if err != nil {
		return "", nil, err
	}
	return "1", value, nil
}
func (k *Keys) ByVersion(ctx context.Context, purpose, version string) ([]byte, error) {
	k.mu.RLock()
	defer k.mu.RUnlock()
	if k.closed || ctx.Err() != nil || version != "1" || (purpose != enrollmentsecure.PendingPhoto && purpose != enrollmentsecure.Template) {
		return nil, enrollmentsecure.ErrUnavailable
	}
	if k.disk != nil {
		return k.disk.ByVersion(ctx, purpose, version)
	}
	value := k.memory[purpose]
	if len(value) != 32 {
		return nil, enrollmentsecure.ErrUnavailable
	}
	return append([]byte(nil), value...), nil
}
func (k *Keys) Close() {
	k.mu.Lock()
	defer k.mu.Unlock()
	if k.closed {
		return
	}
	k.closed = true
	for name, value := range k.memory {
		clear(value)
		delete(k.memory, name)
	}
	k.disk = nil
}
