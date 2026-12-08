package scanapproval

import (
	"bytes"
	"context"
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"math"
	"net/http"
	"os"
	"path/filepath"
	"sync"
	"time"
)

const (
	Enrollment = "ENROLLMENT"
	Attendance = "ATTENDANCE"
)

var ErrDenied = errors.New("physical fixture not approved")

type Binding struct {
	Phase     string
	Scope     string
	Device    string
	Session   string
	Challenge string
	Subject   string // authenticated synthetic account for enrollment
	Consent   string
}
type Arm struct {
	Phase     string
	Scope     string
	Device    string
	Session   string
	Fixture   string
	ExpiresAt time.Time
}
type Grant struct {
	Binding
	Fixture         string
	ExpectedPerson  string
	RawSHA256       string
	CanonicalSHA256 string
	ReviewNonce     string
	ExpiresAt       time.Time
}
type key struct{}
type referenceKey struct{}

type Broker struct {
	Dir, Scope, Device, ExpectedPerson string
	now                                func() time.Time
	slot                               chan struct{}
	mu                                 sync.Mutex
	enrollments                        map[string]Grant
	reference                          []float32
	threshold                          float64
}

func New(dir, scope, device, person string, now func() time.Time) (*Broker, error) {
	info, err := os.Lstat(dir)
	if err != nil || !info.IsDir() || !filepath.IsAbs(dir) || scope == "" || device == "" || person == "" || now == nil {
		return nil, ErrDenied
	}
	files, err := os.ReadDir(dir)
	if err != nil || len(files) != 0 {
		return nil, ErrDenied
	}
	return &Broker{Dir: dir, Scope: scope, Device: device, ExpectedPerson: person, now: now, slot: make(chan struct{}, 1), enrollments: make(map[string]Grant)}, nil
}
func Hash(jpeg []byte) string {
	sum := sha256.Sum256(jpeg)
	return hex.EncodeToString(sum[:])
}
func read(path string) ([]byte, error) {
	info, e := os.Lstat(path)
	if e != nil || !info.Mode().IsRegular() || info.Size() > 4096 {
		return nil, ErrDenied
	}
	f, e := os.Open(path)
	if e != nil {
		return nil, ErrDenied
	}
	defer f.Close()
	data, e := io.ReadAll(io.LimitReader(f, 4097))
	if e != nil || len(data) > 4096 {
		return nil, ErrDenied
	}
	return data, nil
}

// Only fixed stage labels go to the isolated staging console.
func enrollmentStage(phase, stage string) {
	if phase == Enrollment {
		fmt.Fprintf(os.Stderr, "enrollment_approval stage=%s utc_ms=%d\n", stage, time.Now().UnixMilli())
	} else if phase == Attendance {
		fmt.Fprintf(os.Stderr, "attendance_approval stage=%s utc_ms=%d\n", stage, time.Now().UnixMilli())
	}
}

func reviewWindow(phase string) time.Duration {
	if phase == Enrollment {
		return 8 * time.Second
	}
	return 11 * time.Second
}

func (b *Broker) wait(ctx context.Context, g Grant, payload []byte) (context.Context, error) {
	timeout := time.NewTimer(reviewWindow(g.Phase))
	defer timeout.Stop()
	tick := time.NewTicker(50 * time.Millisecond)
	defer tick.Stop()
	approval := filepath.Join(b.Dir, "approved.json")
	for {
		select {
		case <-ctx.Done():
			enrollmentStage(g.Phase, "request_cancelled")
			return ctx, ErrDenied
		case <-timeout.C:
			enrollmentStage(g.Phase, "approval_timeout")
			return ctx, ErrDenied
		case <-tick.C:
			if ctx.Err() != nil || !b.now().Before(g.ExpiresAt) {
				enrollmentStage(g.Phase, "review_window_closed")
				return ctx, ErrDenied
			}
			if _, e := os.Lstat(approval); errors.Is(e, os.ErrNotExist) {
				continue
			}
			raw, e := read(approval)
			enrollmentStage(g.Phase, "approval_received")
			if e != nil || !bytes.Equal(bytes.TrimSpace(raw), payload) || ctx.Err() != nil || !b.now().Before(g.ExpiresAt) {
				var offered Grant
				switch {
				case e != nil || json.Unmarshal(raw, &offered) != nil:
					enrollmentStage(g.Phase, "approval_record_unreadable")
				case offered.RawSHA256 != g.RawSHA256 || offered.CanonicalSHA256 != g.CanonicalSHA256:
					enrollmentStage(g.Phase, "hash_mismatch")
				case offered.Binding != g.Binding:
					enrollmentStage(g.Phase, "approval_binding_mismatch")
				case ctx.Err() != nil || !b.now().Before(g.ExpiresAt):
					enrollmentStage(g.Phase, "review_window_closed")
				default:
					enrollmentStage(g.Phase, "approval_record_mismatch")
				}
				return ctx, ErrDenied
			}
			enrollmentStage(g.Phase, "approval_confirmed")
			if g.Phase == Attendance {
				fmt.Fprintf(os.Stderr, "capture_approval stage=validated_consumed challenge=%s session=%s canonical_sha256=%s expires_utc=%s\n", g.Challenge, g.Session, g.CanonicalSHA256, g.ExpiresAt.UTC().Format(time.RFC3339Nano))
			}
			return context.WithValue(ctx, key{}, g), nil
		}
	}
}

func (b *Broker) Await(ctx context.Context, binding Binding, raw, canonical []byte, deadline time.Time) (context.Context, Grant, error) {
	if binding.Scope != b.Scope || binding.Device != b.Device || binding.Session == "" || binding.Challenge == "" || ctx.Err() != nil {
		enrollmentStage(binding.Phase, "request_binding_invalid")
		return ctx, Grant{}, ErrDenied
	}
	select {
	case b.slot <- struct{}{}:
		defer func() { <-b.slot }()
	default:
		return ctx, Grant{}, ErrDenied
	}
	armPath := filepath.Join(b.Dir, "arm.json")
	armBytes, e := read(armPath)
	if e != nil {
		enrollmentStage(binding.Phase, "arm_unavailable")
		return ctx, Grant{}, ErrDenied
	}
	var arm Arm
	now := b.now()
	if json.Unmarshal(armBytes, &arm) != nil || arm.Phase != binding.Phase || arm.Scope != binding.Scope ||
		arm.Device != binding.Device || arm.Session != binding.Session ||
		!now.Before(arm.ExpiresAt) || arm.ExpiresAt.After(now.Add(time.Minute)) {
		if !arm.ExpiresAt.IsZero() && !now.Before(arm.ExpiresAt) {
			enrollmentStage(binding.Phase, "arm_expired")
		} else {
			enrollmentStage(binding.Phase, "arm_binding_or_format_invalid")
		}
		return ctx, Grant{}, ErrDenied
	}
	if (arm.Phase != Enrollment && arm.Phase != Attendance) || (arm.Fixture != "A" && arm.Fixture != "B" && arm.Fixture != "OBJECT") ||
		(arm.Phase == Enrollment && (arm.Fixture != "A" || binding.Subject == "" || binding.Consent == "")) {
		return ctx, Grant{}, ErrDenied
	}
	if e = os.Remove(armPath); e != nil {
		return ctx, Grant{}, ErrDenied
	}
	for _, name := range []string{"pending.json", "pending.tmp", "approved.json"} {
		if _, e = os.Lstat(filepath.Join(b.Dir, name)); !errors.Is(e, os.ErrNotExist) {
			return ctx, Grant{}, ErrDenied
		}
	}
	g := Grant{Binding: binding, Fixture: arm.Fixture, ExpectedPerson: b.ExpectedPerson,
		RawSHA256: Hash(raw), CanonicalSHA256: Hash(canonical), ReviewNonce: reviewNonce(), ExpiresAt: now.Add(reviewWindow(binding.Phase))}
	if g.ReviewNonce == "" {
		return ctx, Grant{}, ErrDenied
	}
	// Preparation admits the attendance frame. Its expiry cannot shorten review
	// after the exact hashes are published. The challenge still bounds review.
	if binding.Phase == Enrollment && arm.ExpiresAt.Before(g.ExpiresAt) {
		g.ExpiresAt = arm.ExpiresAt
	}
	if !deadline.IsZero() && deadline.Before(g.ExpiresAt) {
		g.ExpiresAt = deadline
	}
	if !now.Before(g.ExpiresAt) {
		return ctx, Grant{}, ErrDenied
	}
	payload, e := json.Marshal(g)
	if e != nil {
		return ctx, Grant{}, ErrDenied
	}
	temporary := filepath.Join(b.Dir, "pending.tmp")
	pending := filepath.Join(b.Dir, "pending.json")
	defer os.Remove(temporary)
	defer os.Remove(pending)
	defer os.Remove(filepath.Join(b.Dir, "approved.json"))
	f, e := os.OpenFile(temporary, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if e != nil {
		return ctx, Grant{}, ErrDenied
	}
	_, w := f.Write(payload)
	c := f.Close()
	if w != nil || c != nil || os.Rename(temporary, pending) != nil {
		return ctx, Grant{}, ErrDenied
	}
	if binding.Phase == Attendance {
		shareAlignmentFrame(raw)
	}
	enrollmentStage(binding.Phase, "pending_published")
	if binding.Phase == Attendance {
		fmt.Fprintf(os.Stderr, "capture_approval stage=pending_published challenge=%s session=%s canonical_sha256=%s expires_utc=%s\n", g.Challenge, g.Session, g.CanonicalSHA256, g.ExpiresAt.UTC().Format(time.RFC3339Nano))
	}
	admitted, e := b.wait(ctx, g, payload)
	return admitted, g, e
}

func FromContext(ctx context.Context) (Grant, bool) {
	g, ok := ctx.Value(key{}).(Grant)
	return g, ok
}

func PinMatches(ctx context.Context, scope, device string, jpeg []byte) bool {
	g, ok := FromContext(ctx)
	return ok && g.Scope == scope && g.Device == device && g.CanonicalSHA256 == Hash(jpeg)
}

// Bind an approved photo to a single encrypted submission and a single worker claim.
// No state is recovered after restart and failed processing requires a new capture.
func (b *Broker) RememberEnrollment(id string, g Grant) {
	if g.Phase != Enrollment || g.Scope != b.Scope || g.Device != b.Device || g.ExpectedPerson != b.ExpectedPerson || id == "" {
		return
	}
	b.mu.Lock()
	defer b.mu.Unlock()
	clear(b.enrollments)
	b.enrollments[id] = g
}

func (b *Broker) ClaimEnrollment(ctx context.Context, id, person, consent string, jpeg []byte) (context.Context, error) {
	b.mu.Lock()
	g, ok := b.enrollments[id]
	delete(b.enrollments, id)
	b.mu.Unlock()
	if !ok || g.ExpectedPerson != person || g.Consent != consent || g.CanonicalSHA256 != Hash(jpeg) || ctx.Err() != nil {
		return ctx, ErrDenied
	}
	return context.WithValue(context.WithValue(ctx, referenceKey{}, b), key{}, g), nil
}

func reviewNonce() string {
	var data [16]byte
	if _, e := rand.Read(data[:]); e != nil {
		return ""
	}
	return hex.EncodeToString(data[:])
}

func (b *Broker) SetReference(ref []float32, threshold float64) error {
	if len(ref) != 128 || threshold <= 0 || threshold > 1 {
		return ErrDenied
	}
	norm := 0.0
	for _, v := range ref {
		norm += float64(v) * float64(v)
	}
	if math.IsNaN(norm) || math.Abs(norm-1) > 1e-5 {
		return ErrDenied
	}
	b.reference = append([]float32(nil), ref...)
	b.threshold = threshold
	return nil
}

func VerifyEnrollmentIdentity(ctx context.Context, probe []float32) bool {
	g, ok := FromContext(ctx)
	if !ok || g.Phase != Enrollment {
		return true
	}
	b, ok := ctx.Value(referenceKey{}).(*Broker)
	if !ok || len(b.reference) != 128 || len(probe) != 128 || g.Fixture != "A" {
		return false
	}
	dot, norm := 0., 0.
	for i, v := range probe {
		dot += float64(v) * float64(b.reference[i])
		norm += float64(v) * float64(v)
	}
	return !math.IsNaN(norm) && math.Abs(norm-1) <= 1e-5 && dot >= b.threshold
}

var framePreview struct {
	sync.Mutex
	token      string
	expires    time.Time
	frame      []byte
	timer      *time.Timer
	generation uint64
}

func EnableFramePreview(token string) {
	framePreview.Lock()
	defer framePreview.Unlock()
	clear(framePreview.frame)
	framePreview.frame = nil
	if framePreview.timer != nil {
		framePreview.timer.Stop()
	}
	framePreview.generation++
	if len(token) == 64 {
		framePreview.token = token
	} else {
		framePreview.token = ""
	}
	framePreview.expires = time.Now().Add(4 * time.Minute)
}

func shareAlignmentFrame(raw []byte) {
	framePreview.Lock()
	defer framePreview.Unlock()
	if framePreview.token == "" || !time.Now().Before(framePreview.expires) || len(raw) == 0 || len(raw) > 32*1024 {
		return
	}
	clear(framePreview.frame)
	if framePreview.timer != nil {
		framePreview.timer.Stop()
	}
	framePreview.generation++
	generation := framePreview.generation
	framePreview.frame = bytes.Clone(raw)
	framePreview.timer = time.AfterFunc(15*time.Second, func() {
		framePreview.Lock()
		defer framePreview.Unlock()
		if generation != framePreview.generation {
			return
		}
		clear(framePreview.frame)
		framePreview.frame = nil
	})
}

func ServeFramePreview(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store, max-age=0")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Referrer-Policy", "no-referrer")
	if r.Method != http.MethodGet || r.TLS == nil || r.Host != "127.0.0.1:8846" {
		http.NotFound(w, r)
		return
	}
	framePreview.Lock()
	defer framePreview.Unlock()
	if framePreview.token == "" || !time.Now().Before(framePreview.expires) {
		http.NotFound(w, r)
		return
	}
	if r.URL.Path == "/esp-preview" {
		w.Header().Set("Content-Type", "text/html; charset=utf-8")
		w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src blob:; connect-src 'self'; style-src 'unsafe-inline'; script-src 'unsafe-inline'; frame-ancestors 'none'")
		io.WriteString(w, `<!doctype html><html lang="id"><meta charset="utf-8"><meta name="viewport" content="width=device-width">
<title>Preview OV5640 · FaceLink</title><style>body{background:#111;color:#eee;font:16px system-ui;max-width:740px;margin:32px auto;padding:0 16px}img{display:block;width:100%;max-width:640px;background:#202020;aspect-ratio:4/3;object-fit:contain}p{color:#bbb}</style>
<h1>Preview OV5640</h1><p id="status">Menunggu capture fixture A.</p><img id="frame" alt="Frame kamera ESP32">
<script>
const token=location.hash.slice(1), statusText=document.querySelector('#status'), frame=document.querySelector('#frame');
history.replaceState(null,'',location.pathname);
let previous;
async function tick(){
 try {
  const response=await fetch('/esp-preview.jpg',{cache:'no-store',headers:{'X-Preview-Key':token}});
  if(response.ok && response.status!==204){const next=URL.createObjectURL(await response.blob());frame.src=next;if(previous)URL.revokeObjectURL(previous);previous=next;statusText.textContent='Frame aktual ESP32 · VGA 640 × 480';}
  else {if(previous){URL.revokeObjectURL(previous);previous=null;frame.removeAttribute('src')}statusText.textContent=response.status===204?'Menunggu frame berikutnya.':'Preview ditutup atau token tidak berlaku.';}
 } catch {statusText.textContent='Backend preview tidak aktif.';}
}
if(!/^[a-f0-9]{64}$/.test(token)){statusText.textContent='Buka browser dari launcher FaceLink.';}else{tick();setInterval(tick,650);}
</script></html>`)
		return
	}
	if r.URL.Path != "/esp-preview.jpg" || subtle.ConstantTimeCompare([]byte(r.Header.Get("X-Preview-Key")), []byte(framePreview.token)) != 1 {
		http.NotFound(w, r)
		return
	}
	if len(framePreview.frame) == 0 {
		w.WriteHeader(http.StatusNoContent)
		return
	}
	w.Header().Set("Content-Type", "image/jpeg")
	w.Write(framePreview.frame)
}
