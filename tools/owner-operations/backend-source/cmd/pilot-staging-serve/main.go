// Command pilot-staging-serve is a distinct localhost staging binary. Running
// without an explicit core/approved-scope command is a side-effect-free OFF check.
package main

import (
	"bufio"
	"context"
	"crypto/rand"
	"crypto/tls"
	"crypto/x509"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/audit"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/authz"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/clock"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/database"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/emailotp"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollmentsecure"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/httpapi"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/iot"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/migrations"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotcv"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotkeys"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotmode"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pilotruntime"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/pushnotify"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/scanapproval"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/session"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/transporttrace"
	"io"
	"log"
	"log/slog"
	"net"
	"net/http"
	"os"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"sync"
	"time"
)

// ownerRunName mengenali direktori runtime privat yang dibuat provisioner proyek.
var ownerRunName = regexp.MustCompile(`^DEPLOY03-\d{8}-[A-Z0-9]+$`)

type privateOutbox struct {
	path string
	mu   sync.Mutex
}

func (s *privateOutbox) Send(_ context.Context, _ string, code string) error {
	s.mu.Lock()
	defer s.mu.Unlock()
	tmp := s.path + ".tmp"
	if e := os.WriteFile(tmp, []byte(code+"\n"), 0600); e != nil {
		return e
	}
	return os.Rename(tmp, s.path)
}
func main() {
	if err := run(); err != nil {
		fmt.Fprintln(os.Stderr, "PILOT_STARTUP_REFUSED; inspect authorized local configuration; no secrets emitted")
		os.Exit(1)
	}
}

type statusWriter struct {
	http.ResponseWriter
	status int
}

func (w *statusWriter) Unwrap() http.ResponseWriter { return w.ResponseWriter }

func (w *statusWriter) WriteHeader(code int) {
	w.status = code
	w.ResponseWriter.WriteHeader(code)
}

func run() error {
	root := flag.String("data-root", "", "explicit private staging directory, never a personal DB")
	keyRoot := flag.String("key-root", "", "private DPAPI root outside the database directory")
	configFile := flag.String("config", "", "owner-approved scope JSON, never accepted over HTTP")
	core := flag.Bool("bootstrap-core", false, "core Admin/account/class/device management only, no biometrics")
	adminEmail := flag.String("bootstrap-admin-email", "", "explicit first Admin; creates no participant account")
	activate := flag.Bool("activate-approved-human-pilot", false, "requires separate Product Owner and participant approvals")
	physicalDir := flag.String("physical-fixture-approval-dir", "", "Local private directory for explicit single-frame synthetic approval")
	physicalReference := flag.String("physical-fixture-reference", "", "Pinned local reference A (JPEG)")
	automaticScan := flag.Bool("automatic-synthetic-scan", false, "enable session-based scan only in the existing approved fixture scope")
	fixture := flag.Bool("offline-fixture", false, "hash-pinned nonhuman contract scope only")
	initKeys := flag.Bool("init-keys", false, "explicitly provision fresh private keys; refuses existing material")
	initScope := flag.Bool("init-scope", false, "explicit fresh checkpoint initialization; never repair")
	migrate := flag.String("migrations", "migrations", "delivery migration directory with verified ledger")
	addr := flag.String("addr", "127.0.0.1:8845", "loopback only; no LAN support in this candidate")
	cert := flag.String("cert", "", "existing trusted server leaf")
	key := flag.String("tls-key", "", "existing matching server private key; never copied/logged")
	ca := flag.String("ca", "", "existing public app-trusted CA")
	python := flag.String("cv-python", "", "trusted local Python")
	engine := flag.String("cv-engine-dir", "", "delivered isolated face-engine directory")
	models := flag.String("cv-model-dir", "", "checksum-pinned local YuNet/SFace models")
	tracePeer := flag.String("trace-peer", "", "Verified ESP32 lease")
	uploadReadTimeout := flag.Duration("synthetic-read-timeout", 10*time.Second, "Synthetic LAN experiment: 10s or 13s")
	approvedLAN := flag.Bool("activate-approved-lan", false, "separate PO network approval required; exact immutable config LANBind and certificate SAN")
	androidBind := flag.String("android-bind", "192.168.1.5:8844", "Exact Android LAN address verified against leaf SAN")
	androidCert := flag.String("android-cert", "", "Separate existing STARLINK leaf")
	androidKey := flag.String("android-tls-key", "", "Existing STARLINK server key")
	androidPeers := flag.String("android-peers", "", "Exact verified Android IPv4 addresses")
	androidAnyLAN := flag.Bool("android-any-lan", false, "operational: admit any Android peer inside the LAN /24 after TLS+auth")
	androidApproval := flag.String("android-lan-approval", "", "Separate scoped Android firewall approval")
	otpTransport := flag.String("otp-transport", "private-outbox", "private-outbox or explicitly approved smtp; no automatic fallback")
	smtpConfig := flag.String("smtp-config", "", "approved backend-only private JSON path; never APK/repository")
	smtpApproval := flag.String("smtp-approval", "", "separate approval reference for real email delivery")
	pushOffline := flag.Bool("push-offline", false, "enable local encrypted registrations/outbox, NO cloud dispatcher")
	liveOrigin := flag.String("live-origin", "", "Enable private Live telemetry for this exact browser origin")
	pushLive := flag.Bool("enable-live-push", false, "SEPARATE Product Owner cloud approval required")
	pushApproval := flag.String("live-push-approval", "", "separate cloud approval reference")
	pushProject := flag.String("firebase-project", "", "approved Firebase project identifier")
	pushAccount := flag.String("fcm-service-account", "", "explicit approved private service-account path, never auto-discovered")
	pushPackage := flag.String("push-package", "ai.facelink.push01staging", "exact approved Android package")
	previewEnabled := flag.Bool("fixture-preview", false, "Local synthetic camera framing only")
	flag.Parse()
	if *uploadReadTimeout != 10*time.Second &&
		(*uploadReadTimeout != 13*time.Second || !*fixture || !*approvedLAN || *tracePeer == "") {
		return pilotmode.ErrScope
	}
	if (*physicalDir != "") != (*physicalReference != "") || (*physicalDir != "" && !*automaticScan) {
		return pilotmode.ErrDisabled
	}
	if *physicalDir != "" {
		private := filepath.Join(os.Getenv("LOCALAPPDATA"), "FaceLinkAI", "DemoRuntime")
		run := filepath.Dir(filepath.Clean(*root))
		matched := ownerRunName.MatchString(filepath.Base(run))
		if !matched || scanapproval.OwnerOnly(run) != nil || scanapproval.OwnerOnly(filepath.Clean(*physicalDir)) != nil || !strings.EqualFold(filepath.Dir(run), private) || filepath.Clean(*root) != filepath.Join(run, "data") ||
			filepath.Clean(*configFile) != filepath.Join(run, "scope.json") || filepath.Clean(*keyRoot) != filepath.Join(run, "key-root") ||
			filepath.Clean(*physicalDir) != filepath.Join(run, "approval") {
			return pilotmode.ErrDisabled
		}
	}
	if *automaticScan && (!*fixture || *activate || *core) {
		return pilotmode.ErrDisabled
	}
	if *pushLive && (*pushOffline || *pushApproval == "" || *pushProject == "" || *pushAccount == "") {
		return pushnotify.ErrDenied
	}

	if (*core && (*activate || *fixture)) || (*activate && *fixture) {
		return pilotmode.ErrDisabled
	}
	if !*core && !*activate && !*fixture {
		_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"capable": true, "human_enabled": false, "policy_approved": false, "state": "PILOT_DISABLED", "side_effects": false})
		return nil
	}
	var cfg pilotmode.Config
	if !*core {
		raw, e := os.ReadFile(*configFile)
		if e != nil || len(raw) > 65536 {
			return pilotmode.ErrDisabled
		}
		decoder := json.NewDecoder(strings.NewReader(string(raw)))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&cfg) != nil {
			return pilotmode.ErrDisabled
		}
		var extra any
		if decoder.Decode(&extra) != io.EOF {
			return pilotmode.ErrDisabled
		}
		if cfg.Validate() != nil {
			return pilotmode.ErrDisabled
		}
		if (*activate && cfg.Mode != pilotmode.Human) || (*fixture && cfg.Mode != pilotmode.Fixture) {
			return pilotmode.ErrDisabled
		}
		if cfg.Mode == pilotmode.Human && !*activate {
			return pilotmode.ErrDisabled
		}
	}
	if *approvedLAN && (*core || cfg.LANBind == "" || cfg.LANApprovalReference == "") {
		return pilotmode.ErrScope
	}
	androidAddress := *androidBind
	allowedAndroid := make(map[string]bool)
	androidLAN := *androidCert != "" || *androidKey != "" || *androidPeers != "" || *androidApproval != ""
	sharedLAN := androidLAN && *approvedLAN && *fixture && androidAddress == cfg.LANBind
	lanHost, _, lanSplitErr := net.SplitHostPort(cfg.LANBind)
	lanLocal := net.ParseIP(lanHost)
	lanNet := net.IPNet{}
	if lanSplitErr == nil && lanLocal != nil && lanLocal.To4() != nil {
		lanNet = net.IPNet{IP: lanLocal.Mask(net.CIDRMask(24, 32)), Mask: net.CIDRMask(24, 32)}
	}
	inLAN := func(addr string) bool {
		ip := net.ParseIP(addr)
		return *androidAnyLAN && lanLocal != nil && ip != nil && ip.To4() != nil && !ip.Equal(lanLocal) &&
			lanNet.Contains(ip)
	}
	if *androidAnyLAN && (!*fixture || !*approvedLAN || *androidCert == "" || *androidKey == "" || *androidApproval == "") {
		return pilotmode.ErrScope
	}
	if androidLAN {
		if !*fixture || *physicalDir == "" || *androidCert == "" || *androidKey == "" || *androidApproval == "" {
			return pilotmode.ErrScope
		}
		localIP, localPort, splitErr := net.SplitHostPort(androidAddress)
		hostIP := net.ParseIP(localIP)
		if splitErr != nil || localPort != "8844" || hostIP == nil || hostIP.To4() == nil || !hostIP.IsPrivate() ||
			hostIP.String() != localIP || (androidAddress == cfg.LANBind && *approvedLAN && !sharedLAN) {
			return pilotmode.ErrScope
		}
		values := strings.Split(*androidPeers, ",")
		if *androidPeers == "" {
			values = nil
		} else if len(values) > 2 {
			return pilotmode.ErrScope
		}
		for _, value := range values {
			ip := net.ParseIP(value)
			if ip == nil || ip.To4() == nil || ip.String() != value || !ip.IsPrivate() || !hostIP.Mask(net.CIDRMask(24, 32)).Equal(ip.Mask(net.CIDRMask(24, 32))) ||
				ip.To4()[3] == 0 || ip.Equal(hostIP) || ip.To4()[3] == 255 || allowedAndroid[value] {
				return pilotmode.ErrScope
			}
			allowedAndroid[value] = true
		}
	}
	host, _, e := net.SplitHostPort(*addr)
	if e != nil || host != "127.0.0.1" {
		return pilotmode.ErrScope
	}
	data, e := filepath.Abs(*root)
	if e != nil || *root == "" {
		return pilotmode.ErrScope
	}
	for _, part := range []string{"/facelink-ai/", "/facelink-ai-fast02/", "/facelink-ai-integration-fl-git01/"} {
		if strings.Contains(strings.ToLower(filepath.ToSlash(data))+"/", part) {
			return pilotmode.ErrScope
		}
	}
	sentinel := filepath.Join(data, ".facelink-pilot-staging")
	if info, e := os.Stat(data); e == nil && info.IsDir() {
		items, _ := os.ReadDir(data)
		if len(items) > 0 {
			b, e := os.ReadFile(sentinel)
			if e != nil || string(b) != "FACELINK_PILOT_STAGING_V1" {
				return pilotmode.ErrScope
			}
		}
	}
	if e = enrollmentsecure.PreparePrivateDirectory(data); e != nil {
		return e
	}
	if e = os.WriteFile(sentinel, []byte("FACELINK_PILOT_STAGING_V1"), 0600); e != nil {
		return e
	}
	ctx, cancel := signal.NotifyContext(context.Background(), os.Interrupt)
	defer cancel()
	db, e := database.Open(ctx, filepath.Join(data, "pilot.db"))
	if e != nil {
		return e
	}
	defer db.Close()
	state, e := migrations.Run(ctx, db, *migrate)
	if e != nil || state.CurrentVersion != 11 {
		return errors.New("isolated push ledger must be 11")
	}
	if *core {
		var n int
		if db.QueryRowContext(ctx, `SELECT count(*) FROM pilot_runtime_state`).Scan(&n) != nil || n != 0 {
			return pilotmode.ErrScope
		}
	}
	clk := clock.Real{}
	accounts := auth.NewStore(db, clk)
	if *adminEmail != "" {
		if !*core {
			return errors.New("bootstrap requires core-only mode")
		}
		if _, e = accounts.CreateFirstAdmin(ctx, *adminEmail, "Pilot Admin"); e != nil {
			return e
		}
	}
	otpKey := make([]byte, 32)
	if _, e = rand.Read(otpKey); e != nil {
		return e
	}
	defer clear(otpKey)
	sender, e := chooseOTPSender(*otpTransport, *smtpConfig, *smtpApproval, filepath.Join(data, "otp.txt"))
	if e != nil {
		return e
	}
	otpPolicy := emailotp.DefaultPolicy()
	otpPolicy.FaceLinkDomainOnly = *otpTransport == "resend-dpapi"
	var live *httpapi.LiveConfig
	if *liveOrigin != "" {
		live, e = httpapi.NewLive(*liveOrigin, clk.Now)
		if e != nil {
			return e
		}
	}
	otp, e := emailotp.NewObserved(db, clk, otpKey, sender, otpPolicy, live.Observe)
	if e != nil {
		return e
	}
	defer otp.Close()
	server := httpapi.Server{Config: httpapi.ServerConfig{Version: "FLPUSH01-isolated-pilot", ReadTimeout: 10 * time.Second, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, MaxBodyBytes: httpapi.DefaultMaxBodyBytes, RequestTimeout: httpapi.DefaultRequestTimeout}, DB: db, Migrations: state, Live: live, Logger: slog.New(slog.NewJSONHandler(io.Discard, nil)), Accounts: accounts, Sessions: session.NewStore(db, clk, session.Config{}), EmailOTP: otp, Audit: audit.NewWriter(db, clk), Scope: authz.NewSQLDirectory(db), Clock: clk}
	var push *pushnotify.Service
	var dispatcher *pushnotify.Dispatcher

	pushConfigurationError := false
	if *pushOffline || *pushLive {
		// Push key/provider failure degrades notification transport, not attendance.
		push = pushnotify.QueueOnly(db, clk, *pushPackage)
		initialized, er := func() (*pushnotify.Service, error) {
			root := filepath.Join(data, "push-transport-keys")
			if _, e := os.Lstat(root); os.IsNotExist(e) {
				if e = enrollmentsecure.Provision(root); e != nil {
					return nil, e
				}
			}
			provider, e := enrollmentsecure.LoadKeyProvider(root)
			if e != nil {
				return nil, e
			}
			_, key, e := provider.Active(ctx, enrollmentsecure.Template)
			if e != nil {
				return nil, e
			}
			defer clear(key)
			return pushnotify.New(db, clk, key, *pushPackage)
		}()
		if er == nil {
			push = initialized
		} else {
			pushConfigurationError = true
		}
		defer push.Close()
		accounts.SetAttendanceNotifications(push)
		server.Push = push
		if *pushLive && !pushConfigurationError {
			sender, er := func() (*pushnotify.FCM, error) {
				raw, e := os.ReadFile(*pushAccount)
				if e != nil {
					return nil, e
				}
				defer clear(raw)
				tokens, e := pushnotify.ApprovedServiceAccount(ctx, raw, *pushProject, true)
				if e != nil {
					return nil, e
				}
				return pushnotify.NewFCM(*pushProject, tokens, nil, true)
			}()
			if er != nil {
				pushConfigurationError = true
			} else {
				dispatcher = &pushnotify.Dispatcher{Service: push, Sender: sender, Observe: live.Observe}
			}
		}
	}

	var scope *pilotmode.Gate
	var keys *pilotkeys.Ring
	var runtime *pilotruntime.Runtime
	var done <-chan struct{}
	if *core {
		server.IoT, e = iot.NewRegistration(db, clk)
		if e != nil {
			return e
		}
	} else {
		kr, e := filepath.Abs(*keyRoot)
		if e != nil || *keyRoot == "" || strings.HasPrefix(strings.ToLower(kr)+string(os.PathSeparator), strings.ToLower(data)+string(os.PathSeparator)) || strings.HasPrefix(strings.ToLower(data)+string(os.PathSeparator), strings.ToLower(kr)+string(os.PathSeparator)) {
			return pilotmode.ErrScope
		}
		if *initKeys {
			keys, e = pilotkeys.ProvisionRing(pilotkeys.DPAPIPersistent, kr)
		} else {
			keys, e = pilotkeys.OpenRing(pilotkeys.DPAPIPersistent, kr, 1)
		}
		if e != nil {
			return e
		}
		defer keys.Close()
		scope, e = pilotmode.Bind(ctx, db, keys, cfg, filepath.Join(kr, "pilot-checkpoint.json"), clk.Now, *initScope)
		if e != nil {
			return e
		}
		defer scope.Close()
		files, e := enrollmentsecure.NewFileStore(filepath.Join(data, "photos"))
		if e != nil {
			return e
		}
		processor, e := pilotcv.New(*python, *engine, *models)
		if e != nil {
			return e
		}
		runtime, e = pilotruntime.New(ctx, db, clk, keys, files, processor, accounts, scope)
		if e != nil {
			return e
		}
		server.Enrollment = runtime.HTTPEnrollment()
		server.IoT = runtime.Devices
		if *automaticScan {
			if cfg.HumanEnabled || cfg.Mode != pilotmode.Fixture {
				return pilotmode.ErrDisabled
			}
			if err := runtime.Devices.EnableAutomaticScan(); err != nil {
				return err
			}
			if *physicalDir != "" {
				if len(cfg.Participants) != 1 {
					return pilotmode.ErrScope
				}
				var fixtureEmail string
				if e := db.QueryRowContext(ctx, "SELECT u.email FROM people p JOIN users u ON u.id=p.account_user_id WHERE p.id=?", cfg.Participants[0]).Scan(&fixtureEmail); e != nil || fixtureEmail != "mahasiswa.v103synthetic@facelink.online" {
					return pilotmode.ErrScope
				}
				broker, e := scanapproval.New(*physicalDir, cfg.PilotID, cfg.DeviceID, cfg.Participants[0], clk.Now)
				if e != nil {
					return e
				}
				info, e := os.Stat(*physicalReference)
				if e != nil || info.Size() > enrollmentsecure.MaxImageBytes {
					return pilotmode.ErrScope
				}
				bytes, e := os.ReadFile(*physicalReference)
				if e != nil || scanapproval.Hash(bytes) != "cf572a3ef381f4b52087c9dac062d0af4da6ca352b1e55742674a1c308e6cabe" {
					return pilotmode.ErrScope
				}
				canonical, _, _, e := enrollmentsecure.NormalizeJPEG(bytes)
				clear(bytes)
				if e != nil || scope.AllowJPEG(canonical) != nil {
					return pilotmode.ErrScope
				}
				ref, e := processor.Process(ctx, canonical)
				clear(canonical)
				if e != nil {
					return e
				}
				e = broker.SetReference(ref.Embedding, auth.SyntheticRosterThreshold)
				clear(ref.Embedding)
				if e != nil {
					return e
				}
				if e = runtime.Devices.EnablePhysicalFixture(broker); e != nil {
					return e
				}
				if e = runtime.Enrollment.EnablePhysicalFixture(broker); e != nil {
					return e
				}
			}
		}
	}
	pair, e := tls.LoadX509KeyPair(*cert, *key)
	if e != nil {
		return e
	}
	leaf, e := x509.ParseCertificate(pair.Certificate[0])
	if e != nil || leaf.VerifyHostname("127.0.0.1") != nil {
		return errors.New("TLS SAN mismatch")
	}
	public, e := os.ReadFile(*ca)
	if e != nil {
		return e
	}
	if *approvedLAN {
		lanHost, _, _ := net.SplitHostPort(cfg.LANBind)
		if leaf.VerifyHostname(lanHost) != nil {
			return errors.New("LAN TLS SAN mismatch")
		}
	}
	pool := x509.NewCertPool()
	if !pool.AppendCertsFromPEM(public) {
		return errors.New("TLS CA invalid")
	}
	if _, e = leaf.Verify(x509.VerifyOptions{Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); e != nil {
		return e
	}

	var androidTLS *tls.Config
	if androidLAN {
		androidPair, err := tls.LoadX509KeyPair(*androidCert, *androidKey)
		if err != nil {
			return errors.New("Android server certificate or key invalid")
		}
		androidLeaf, err := x509.ParseCertificate(androidPair.Certificate[0])
		if err != nil {
			return errors.New("Android server leaf invalid")
		}
		if _, err = androidLeaf.Verify(x509.VerifyOptions{DNSName: strings.TrimSuffix(androidAddress, ":8844"), Roots: pool, KeyUsages: []x509.ExtKeyUsage{x509.ExtKeyUsageServerAuth}}); err != nil {
			return errors.New("Android server certificate SAN or chain invalid")
		}
		androidTLS = &tls.Config{Certificates: []tls.Certificate{androidPair}, MinVersion: tls.VersionTLS12}
	}

	// Only the authorized physical ESP32 contributes to this bounded staging trace.
	if *approvedLAN && *tracePeer != "" {
		ip := net.ParseIP(*tracePeer)
		host, port, err := net.SplitHostPort(cfg.LANBind)
		local := net.ParseIP(host)
		mask := net.CIDRMask(24, 32)
		if err != nil || port != "8844" || local == nil ||
			(host != "192.168.1.4" && host != "10.134.233.103") ||
			ip == nil || ip.To4() == nil || ip.String() != *tracePeer ||
			!local.Mask(mask).Equal(ip.Mask(mask)) || ip.Equal(local) ||
			ip.To4()[3] <= 1 || ip.To4()[3] == 255 || allowedAndroid[*tracePeer] {
			return pilotmode.ErrScope
		}
	}
	peerPort := func(addr string) string {
		peer, port, err := net.SplitHostPort(addr)
		if err != nil || peer != *tracePeer {
			return ""
		}
		return port
	}
	if *previewEnabled {
		if !*fixture || !*approvedLAN || *pushLive || cfg.HumanEnabled || cfg.OwnerApproved || *physicalDir == "" {
			return pilotmode.ErrScope
		}
		token := os.Getenv("FACELINK_SYNTHETIC_PREVIEW")
		os.Unsetenv("FACELINK_SYNTHETIC_PREVIEW")
		if len(token) != 64 {
			return pilotmode.ErrScope
		}
		scanapproval.EnableFramePreview(token)
		defer scanapproval.EnableFramePreview("")
	}
	if server.IoT != nil && live != nil {
		server.IoT.SetTelemetry(live.Observe)
	}
	router := httpapi.NewRouter(server)
	accessPath := filepath.Join(data, "http-access.log")
	if info, statErr := os.Stat(accessPath); statErr == nil && info.Size() > 5<<20 {
		_ = os.Rename(accessPath, accessPath+".1")
	}
	accessLog, _ := os.OpenFile(accessPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if accessLog != nil {
		defer accessLog.Close()
	}
	observed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		localAddress, ok := r.Context().Value(http.LocalAddrContextKey).(net.Addr)
		if !ok {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		remoteIP, _, err := net.SplitHostPort(r.RemoteAddr)
		local := localAddress.String()
		isESP := remoteIP == *tracePeer && strings.HasPrefix(r.URL.Path, "/api/v1/devices/")
		allowed := true
		switch {
		case sharedLAN && local == cfg.LANBind:
			allowed = isESP || allowedAndroid[remoteIP] || inLAN(remoteIP)
		case local == androidAddress && androidLAN && !*approvedLAN:
			allowed = allowedAndroid[remoteIP] || inLAN(remoteIP)
		case local == cfg.LANBind:
			allowed = remoteIP == *tracePeer || inLAN(remoteIP)
		case local == androidAddress:
			allowed = allowedAndroid[remoteIP] || inLAN(remoteIP)
		}
		if err != nil || !allowed {
			if accessLog != nil {
				fmt.Fprintf(accessLog, "%s peer_denied local=%s remote=%s path=%s\n", time.Now().UTC().Format(time.RFC3339), local, remoteIP, r.URL.Path)
			}
			w.WriteHeader(http.StatusForbidden)
			return
		}
		port := peerPort(r.RemoteAddr)
		if port != "" {
			route := ""
			switch {
			case r.Method == "GET" && strings.HasSuffix(r.URL.Path, "/scan-status"):
				route = "scan_status"
			case r.Method == "POST" && strings.HasSuffix(r.URL.Path, "/capture-challenges"):
				route = "challenge"
			case r.Method == "PUT" && strings.HasSuffix(r.URL.Path, "/part"):
				route = "part"
			case r.Method == "POST" && strings.Contains(r.URL.Path, "/captures/"):
				route = "upload"
			case r.Method == "GET" && strings.Contains(r.URL.Path, "/captures/"):
				route = "receipt"
			}
			if route != "" && r.TLS != nil {
				fmt.Fprintf(os.Stderr, "transport_observe event=request route=%s peer_port=%s content_length=%d tls_version=0x%04x cipher=0x%04x utc_ms=%d\n", route, port, r.ContentLength, r.TLS.Version, r.TLS.CipherSuite, time.Now().UnixMilli())
			}
		}
		if r.URL.Path == "/esp-preview" || r.URL.Path == "/esp-preview.jpg" {
			if *previewEnabled && localAddress.String() == "127.0.0.1:8846" && remoteIP == "127.0.0.1" {
				scanapproval.ServeFramePreview(w, r)
			} else {
				http.NotFound(w, r)
			}
			return
		}
		sw := &statusWriter{ResponseWriter: w, status: http.StatusOK}
		start := time.Now()
		router.ServeHTTP(sw, r)
		if accessLog != nil {
			ua := r.UserAgent()
			if len(ua) > 24 {
				ua = ua[:24]
			}
			fmt.Fprintf(accessLog, "%s %s %s %d %s %s\n", start.UTC().Format(time.RFC3339), r.Method, r.URL.Path, sw.status, time.Since(start).Round(time.Millisecond), ua)
		}
	})

	httpServer := &http.Server{Handler: observed, ErrorLog: log.New(transporttrace.Errors{Peer: *tracePeer, Output: os.Stderr}, "", 0), ReadHeaderTimeout: 5 * time.Second, ReadTimeout: *uploadReadTimeout, WriteTimeout: 20 * time.Second, IdleTimeout: 60 * time.Second, TLSConfig: &tls.Config{Certificates: []tls.Certificate{pair}, MinVersion: tls.VersionTLS12}}
	httpServer.ConnState = func(c net.Conn, state http.ConnState) {
		if port := peerPort(c.RemoteAddr().String()); port != "" {
			fmt.Fprintf(os.Stderr, "transport_observe event=conn state=%s peer_port=%s utc_ms=%d\n", state, port, time.Now().UnixMilli())
		}
	}
	listener, e := net.Listen("tcp", *addr)
	if e != nil {
		return e
	}
	defer listener.Close()
	var lanListener net.Listener
	if *approvedLAN {
		lanListener, e = net.Listen("tcp", cfg.LANBind)
		if e != nil {
			return e
		}
		defer lanListener.Close()
	}
	var androidListener net.Listener
	if androidLAN && !sharedLAN {
		androidListener, e = net.Listen("tcp4", androidAddress)
		if e != nil {
			return e
		}
		defer androidListener.Close()
	}
	// No processing scheduler can start before TLS validation and approved
	// listener binding have succeeded. Drain before deferred key/DB closure.
	if runtime != nil {
		done, e = runtime.Start(ctx, time.Minute)
		if e != nil {
			return e
		}
		defer func() { cancel(); <-done }()
	}
	if dispatcher != nil {
		pushDone, er := dispatcher.Start(ctx, 5*time.Second)
		if er != nil {
			return er
		}
		defer func() { cancel(); <-pushDone }()
	}
	failures := make(chan error, 3)
	go func() { failures <- httpServer.Serve(tls.NewListener(listener, httpServer.TLSConfig)) }()
	if lanListener != nil {
		go func() {
			failures <- httpServer.Serve(tls.NewListener(transporttrace.Wrap(lanListener, *tracePeer, os.Stderr), httpServer.TLSConfig))
		}()
	}
	if androidListener != nil {
		go func() {
			failures <- httpServer.Serve(tls.NewListener(androidListener, androidTLS))
		}()
	}
	go func() {
		scanner := bufio.NewScanner(os.Stdin)
		for scanner.Scan() {
			if scanner.Text() == "stop" {
				break
			}
		}
		cancel()
	}()
	_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ready": true, "live_telemetry_enabled": live != nil, "bind": *addr, "android_lan_enabled": androidLAN, "schema": 11, "push_queue_enabled": push != nil, "live_push_enabled": dispatcher != nil, "push_configuration_error": pushConfigurationError, "human_enabled": !*core && cfg.Mode == pilotmode.Human, "mode": cfg.Mode, "biometric_backup": false, "OTP_transport": *otpTransport, "OTP_digits": 4})
	select {
	case <-ctx.Done():
	case e = <-failures:
		if e != http.ErrServerClosed {
			cancel()
			return e
		}
	}
	cancel()
	shutdown, stop := context.WithTimeout(context.Background(), 5*time.Second)
	defer stop()
	e = httpServer.Shutdown(shutdown)
	if done != nil {
		select {
		case <-done:
		case <-shutdown.Done():
			return shutdown.Err()
		}
	}
	return e
}
