//go:build windows

package pilotkeys

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/ids"
	"golang.org/x/sys/windows"
	"io"
	"os"
	"path/filepath"
	"slices"
	"sync"
)

// Ring adds explicit operator rotation to independent DPAPI generations. The
// public generation is authenticated by AADv2; historical keys are read-only.
// Revocation is access denial, NOT proof that wrapped copies/backups were erased.
type Ring struct {
	mu       sync.Mutex
	root     string
	identity os.FileInfo
	last     uint64
	closed   bool
}
type ringState struct {
	Revision uint64   `json:"revision"`
	Active   string   `json:"active"`
	Versions []string `json:"versions"`
	Revoked  []string `json:"revoked"`
}
type signedState struct {
	State json.RawMessage `json:"state"`
	MAC   string          `json:"mac"`
}

func validGeneration(v string) bool {
	if len(v) != 36 {
		return false
	}
	for i, c := range v {
		if i == 8 || i == 13 || i == 18 || i == 23 {
			if c != '-' {
				return false
			}
		} else if !(c >= '0' && c <= '9' || c >= 'a' && c <= 'f') {
			return false
		}
	}
	return true
}
func unavailable() error { return enrollmentsecure.ErrUnavailable }
func ProvisionRing(policy Policy, root string) (*Ring, error) {
	if policy != DPAPIPersistent || root == "" {
		return nil, unavailable()
	}
	if err := enrollmentsecure.Provision(root); err != nil {
		return nil, err
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, err
	}
	r := &Ring{root: root, identity: info}
	if err = os.Mkdir(filepath.Join(root, "versions"), 0700); err != nil {
		return nil, err
	}
	version := ids.New()
	if err = enrollmentsecure.Provision(filepath.Join(root, "versions", version)); err != nil {
		return nil, err
	}
	if err = r.write(ringState{Revision: 1, Active: version, Versions: []string{version}, Revoked: []string{}}); err != nil {
		return nil, err
	}
	return r, nil
}
func OpenRing(policy Policy, root string, minimumRevision uint64) (*Ring, error) {
	if policy != DPAPIPersistent || root == "" || minimumRevision == 0 {
		return nil, unavailable()
	}
	info, err := os.Lstat(root)
	if err != nil {
		return nil, unavailable()
	}
	r := &Ring{root: root, identity: info, last: minimumRevision}
	state, err := r.read()
	if err != nil {
		return nil, err
	}
	if _, err = enrollmentsecure.LoadKeyProvider(filepath.Join(root, "versions", state.Active)); err != nil {
		return nil, err
	}
	return r, nil
}
func (r *Ring) control() ([]byte, error) {
	info, err := os.Lstat(r.root)
	if err != nil || !os.SameFile(info, r.identity) {
		return nil, unavailable()
	}
	provider, err := enrollmentsecure.LoadKeyProvider(r.root)
	if err != nil {
		return nil, err
	}
	return provider.ByVersion(context.Background(), enrollmentsecure.Template, "1")
}
func (r *Ring) read() (ringState, error) {
	var zero ringState
	if r.closed {
		return zero, unavailable()
	}
	key, err := r.control()
	if err != nil {
		return zero, err
	}
	defer clear(key)
	path := filepath.Join(r.root, "ring-state.json")
	info, err := os.Lstat(path)
	if err != nil || !info.Mode().IsRegular() || info.Size() > 16384 {
		return zero, unavailable()
	}
	attrs, err := windows.GetFileAttributes(windows.StringToUTF16Ptr(path))
	if err != nil || attrs&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 {
		return zero, unavailable()
	}
	f, err := os.Open(path)
	if err != nil {
		return zero, unavailable()
	}
	raw, err := io.ReadAll(io.LimitReader(f, 16385))
	f.Close()
	if err != nil || len(raw) > 16384 {
		return zero, unavailable()
	}
	var signed signedState
	if json.Unmarshal(raw, &signed) != nil {
		return zero, unavailable()
	}
	want, err := hex.DecodeString(signed.MAC)
	if err != nil {
		return zero, unavailable()
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("FaceLink/PilotKeyState/v1\x00"))
	mac.Write(signed.State)
	if !hmac.Equal(want, mac.Sum(nil)) {
		return zero, unavailable()
	}
	var s ringState
	if json.Unmarshal(signed.State, &s) != nil || s.Revision < r.last || !validGeneration(s.Active) || len(s.Versions) == 0 || len(s.Versions) > 32 || !slices.Contains(s.Versions, s.Active) || slices.Contains(s.Revoked, s.Active) {
		return zero, unavailable()
	}
	seen := map[string]bool{}
	for _, v := range s.Versions {
		if !validGeneration(v) || seen[v] {
			return zero, unavailable()
		}
		seen[v] = true
	}
	for _, v := range s.Revoked {
		if !seen[v] {
			return zero, unavailable()
		}
	}
	r.last = s.Revision
	return s, nil
}
func (r *Ring) write(s ringState) error {
	key, err := r.control()
	if err != nil {
		return err
	}
	defer clear(key)
	body, err := json.Marshal(s)
	if err != nil {
		return unavailable()
	}
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("FaceLink/PilotKeyState/v1\x00"))
	mac.Write(body)
	raw, err := json.Marshal(signedState{State: body, MAC: hex.EncodeToString(mac.Sum(nil))})
	if err != nil {
		return unavailable()
	}
	f, err := os.CreateTemp(r.root, ".ring-state-*.tmp")
	if err != nil {
		return unavailable()
	}
	tmp := f.Name()
	defer os.Remove(tmp)
	if _, err = f.Write(raw); err == nil {
		err = f.Sync()
	}
	closeErr := f.Close()
	if err != nil || closeErr != nil {
		return unavailable()
	}
	from, err := windows.UTF16PtrFromString(tmp)
	if err != nil {
		return unavailable()
	}
	to, err := windows.UTF16PtrFromString(filepath.Join(r.root, "ring-state.json"))
	if err != nil {
		return unavailable()
	}
	if err = windows.MoveFileEx(from, to, windows.MOVEFILE_REPLACE_EXISTING|windows.MOVEFILE_WRITE_THROUGH); err != nil {
		return unavailable()
	}
	r.last = s.Revision
	return nil
}
func (r *Ring) key(ctx context.Context, s ringState, purpose, version string) ([]byte, error) {
	if ctx.Err() != nil || !validGeneration(version) || !slices.Contains(s.Versions, version) || slices.Contains(s.Revoked, version) {
		return nil, unavailable()
	}
	provider, err := enrollmentsecure.LoadKeyProvider(filepath.Join(r.root, "versions", version))
	if err != nil {
		return nil, err
	}
	return provider.ByVersion(ctx, purpose, "1")
}
func (r *Ring) Active(ctx context.Context, purpose string) (string, []byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	release, e := r.operatorLock()
	if e != nil {
		return "", nil, e
	}
	defer release()
	s, err := r.read()
	if err != nil {
		return "", nil, err
	}
	k, err := r.key(ctx, s, purpose, s.Active)
	if err != nil {
		return "", nil, err
	}
	return s.Active, k, nil
}
func (r *Ring) ByVersion(ctx context.Context, purpose, version string) ([]byte, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	release, e := r.operatorLock()
	if e != nil {
		return nil, e
	}
	defer release()
	s, err := r.read()
	if err != nil {
		return nil, err
	}
	return r.key(ctx, s, purpose, version)
}
func (r *Ring) Rotate() (string, error) {
	r.mu.Lock()
	defer r.mu.Unlock()
	release, e := r.operatorLock()
	if e != nil {
		return "", e
	}
	defer release()
	s, err := r.read()
	if err != nil {
		return "", err
	}
	if len(s.Versions) >= 32 {
		return "", unavailable()
	}
	if _, err = enrollmentsecure.LoadKeyProvider(filepath.Join(r.root, "versions", s.Active)); err != nil {
		return "", err
	}
	v := ids.New()
	if err = enrollmentsecure.Provision(filepath.Join(r.root, "versions", v)); err != nil {
		return "", err
	}
	s.Active = v
	s.Versions = append(s.Versions, v)
	s.Revision++
	if err = r.write(s); err != nil {
		return "", err
	}
	return v, nil
}
func (r *Ring) Revoke(version string) error {
	r.mu.Lock()
	defer r.mu.Unlock()
	release, e := r.operatorLock()
	if e != nil {
		return e
	}
	defer release()
	s, err := r.read()
	if err != nil {
		return err
	}
	if version == s.Active || !slices.Contains(s.Versions, version) {
		return unavailable()
	}
	if slices.Contains(s.Revoked, version) {
		return nil
	}
	s.Revoked = append(s.Revoked, version)
	s.Revision++
	return r.write(s)
}
func (r *Ring) Close() { r.mu.Lock(); defer r.mu.Unlock(); r.closed = true }

// Share-none handle serializes operators/providers across processes. Contention
// fails closed without retry; the OS releases the handle on process death.
func (r *Ring) operatorLock() (func(), error) {
	if r.closed {
		return nil, unavailable()
	}
	control, err := r.control()
	if err != nil {
		return nil, err
	}
	clear(control)
	path, err := windows.UTF16PtrFromString(filepath.Join(r.root, ".operator.lock"))
	if err != nil {
		return nil, unavailable()
	}
	handle, err := windows.CreateFile(path, windows.GENERIC_READ|windows.GENERIC_WRITE, 0, nil, windows.OPEN_ALWAYS, windows.FILE_ATTRIBUTE_NORMAL|windows.FILE_FLAG_OPEN_REPARSE_POINT, 0)
	if err != nil {
		return nil, unavailable()
	}
	var info windows.ByHandleFileInformation
	if err = windows.GetFileInformationByHandle(handle, &info); err != nil || info.FileAttributes&windows.FILE_ATTRIBUTE_REPARSE_POINT != 0 || info.NumberOfLinks != 1 {
		windows.CloseHandle(handle)
		return nil, unavailable()
	}
	return func() { windows.CloseHandle(handle) }, nil
}

// Revision is public recovery metadata, never key material.
func (r *Ring) Revision(ctx context.Context) (uint64, error) {
	if ctx.Err() != nil {
		return 0, ctx.Err()
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	release, e := r.operatorLock()
	if e != nil {
		return 0, e
	}
	defer release()
	s, e := r.read()
	return s.Revision, e
}
