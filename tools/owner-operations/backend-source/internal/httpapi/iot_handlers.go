package httpapi

import (
	"encoding/hex"
	"errors"
	"io"
	"log"
	"mime"
	"net"
	"net/http"
	"strconv"
	"strings"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/audit"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/auth"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/iot"
	"github.com/Ardian3D/FaceLink-Ai/backend/internal/livetelemetry"
	"github.com/go-chi/chi/v5"
)

// Only record the server's status, never client-controlled paths, IDs or headers.
type iotStatusWriter struct {
	http.ResponseWriter
	status int
}

func (w *iotStatusWriter) WriteHeader(status int) {
	if w.status == 0 {
		w.status = status
		w.ResponseWriter.WriteHeader(status)
	}
}
func (w *iotStatusWriter) Write(body []byte) (int, error) {
	if w.status == 0 {
		w.WriteHeader(http.StatusOK)
	}
	return w.ResponseWriter.Write(body)
}

func (s Server) iotError(w http.ResponseWriter, r *http.Request, err error) {
	var e *iot.Error
	if errors.As(err, &e) {
		if e.Status == 429 {
			w.Header().Set("Retry-After", "90")
		}
		writeErrorCode(w, r, e.Status, e.Code, "Permintaan kamera tidak dapat diselesaikan.")
		return
	}
	writeErrorCode(w, r, 503, "IOT_UNAVAILABLE", "Layanan kamera tidak tersedia.")
}
func (s Server) registerIoTRoutes(r chi.Router) {
	if s.IoT == nil {
		return
	}
	// Management keeps the existing authenticated Admin boundary. Device routes
	// use a distinct authorization scheme and are never accepted as user sessions.
	r.Group(func(r chi.Router) {
		r.Use(func(next http.Handler) http.Handler {
			return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				w.Header().Set("Cache-Control", "no-store")
				if r.TLS == nil {
					writeErrorCode(w, r, 403, "HTTPS_REQUIRED", "Administrasi kamera memerlukan HTTPS.")
					return
				}
				next.ServeHTTP(w, r)
			})
		})
		r.Use(requireAuth(s))
		r.Use(requireRole(s, auth.RoleAdmin))
		r.Post("/devices", func(w http.ResponseWriter, r *http.Request) {
			var body struct {
				Label string `json:"display_name"`
				Kind  string `json:"kind"`
			}
			if decodeJSON(w, r, &body) != nil || body.Kind != "esp32_cam" {
				core02BadRequest(w, r)
				return
			}
			v, e := s.IoT.Create(r.Context(), principalID(r), body.Label)
			if e != nil {
				s.iotError(w, r, e)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeData(w, r, 201, v)
		})
		r.Get("/devices", func(w http.ResponseWriter, r *http.Request) {
			v, e := s.IoT.List(r.Context(), principalID(r))
			if e != nil {
				s.iotError(w, r, e)
				return
			}
			writeData(w, r, 200, v)
		})
		r.Post("/devices/{device_id}/rotate-token", func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength != 0 {
				core02BadRequest(w, r)
				return
			}
			v, e := s.IoT.Change(r.Context(), principalID(r), chi.URLParam(r, "device_id"), false)
			if e != nil {
				s.iotError(w, r, e)
				return
			}
			w.Header().Set("Cache-Control", "no-store")
			writeData(w, r, 200, map[string]string{"device_token": v})
		})
		r.Delete("/devices/{device_id}", func(w http.ResponseWriter, r *http.Request) {
			if r.ContentLength != 0 {
				core02BadRequest(w, r)
				return
			}
			_, e := s.IoT.Change(r.Context(), principalID(r), chi.URLParam(r, "device_id"), true)
			if e != nil {
				s.iotError(w, r, e)
				return
			}
			w.WriteHeader(204)
		})
	})
	device := func(next func(http.ResponseWriter, *http.Request, iot.Ticket)) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Content-Type-Options", "nosniff")
			ip, _, e := net.SplitHostPort(r.RemoteAddr)
			if e != nil {
				ip = r.RemoteAddr
			}
			if !s.IoT.AllowIP(ip) {
				s.iotError(w, r, &iot.Error{Code: "RATE_LIMITED", Status: 429})
				return
			}
			// Bound denial-audit volume by the same ingress budget. Excess requests
			// are still rejected, without an unbounded per-request SQLite write.
			recorded := &iotStatusWriter{ResponseWriter: w}
			w = recorded
			defer func() {
				if recorded.status >= 400 {
					s.catatAudit(r, audit.Event{
						ActorType: audit.ActorSystem, Action: "device.request.denied",
						Result:   audit.ResultFailure,
						Metadata: map[string]string{"reason_code": "HTTP_" + strconv.Itoa(recorded.status)},
					})
				}
			}()
			if r.TLS == nil {
				writeErrorCode(w, r, 403, "HTTPS_REQUIRED", "Kamera memerlukan HTTPS.")
				return
			}
			if r.URL.RawQuery != "" {
				core02BadRequest(w, r)
				return
			}
			header := r.Header.Get("Authorization")
			if !strings.HasPrefix(header, "Device ") {
				writeErrorCode(w, r, 401, "DEVICE_AUTH_INVALID", "Kredensial kamera tidak sah.")
				return
			}
			ticket, e := s.IoT.Authenticate(r.Context(), chi.URLParam(r, "device_id"), strings.TrimPrefix(header, "Device "))
			if e != nil {
				s.iotError(w, r, e)
				return
			}
			pilot, notice, mode := s.IoT.PilotMetadata()
			if pilot != "" {
				if r.Header.Get("X-FaceLink-Pilot") != pilot {
					s.iotError(w, r, &iot.Error{Code: "PILOT_SCOPE_REQUIRED", Status: 403})
					return
				}
				w.Header().Set("X-FaceLink-Pilot", pilot)
				w.Header().Set("X-FaceLink-Notice", notice)
				w.Header().Set("X-FaceLink-Data-Class", mode)
			}
			next(w, r, ticket)
		}
	}
	r.Get("/devices/{device_id}/scan-status", device(func(w http.ResponseWriter, r *http.Request, t iot.Ticket) {
		if r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			core02BadRequest(w, r)
			return
		}
		active, err := s.IoT.ScanOpen(r.Context(), t)
		if err != nil {
			s.iotError(w, r, err)
			return
		}
		stage := "device_standby"
		if active {
			stage = "armed"
		}
		s.observe(livetelemetry.Observation{Stage: stage, Heartbeat: true})
		writeData(w, r, 200, map[string]bool{"session_open": active})
	}))
	r.Post("/devices/{device_id}/capture-challenges", device(func(w http.ResponseWriter, r *http.Request, t iot.Ticket) {
		if r.ContentLength != 0 || len(r.TransferEncoding) > 0 {
			core02BadRequest(w, r)
			return
		}
		v, e := s.IoT.Challenge(r.Context(), t)
		if e != nil {
			s.iotError(w, r, e)
			return
		}
		s.observe(livetelemetry.Observation{Stage: "armed", Scope: "capture", Reference: v.ID, ClassSession: v.Session, Heartbeat: true})
		writeData(w, r, 201, v)
	}))
	r.Get("/devices/{device_id}/captures/{capture_id}", device(func(w http.ResponseWriter, r *http.Request, t iot.Ticket) {
		v, e := s.IoT.Status(r.Context(), t, chi.URLParam(r, "capture_id"))
		if e != nil {
			s.iotError(w, r, e)
			return
		}
		writeData(w, r, 200, v)
	}))
	r.Put("/devices/{device_id}/captures/{capture_id}/part", device(func(w http.ResponseWriter, r *http.Request, t iot.Ticket) {
		id := chi.URLParam(r, "capture_id")
		if r.Header.Get("Idempotency-Key") != id || r.Header.Get("Content-Type") != "application/octet-stream" ||
			r.ContentLength < 1 || r.ContentLength > iot.ChunkSize || len(r.TransferEncoding) != 0 {
			core02BadRequest(w, r)
			return
		}
		offset, e1 := strconv.Atoi(r.Header.Get("X-Chunk-Offset"))
		total, e2 := strconv.Atoi(r.Header.Get("X-Frame-Bytes"))
		var digest [32]byte
		encoded := r.Header.Get("X-Frame-SHA256")
		if e1 != nil || e2 != nil || len(encoded) != 64 {
			core02BadRequest(w, r)
			return
		}
		if _, err := hex.Decode(digest[:], []byte(encoded)); err != nil {
			core02BadRequest(w, r)
			return
		}
		var data [iot.ChunkSize]byte
		defer clear(data[:])
		if _, err := io.ReadFull(r.Body, data[:int(r.ContentLength)]); err != nil {
			core02BadRequest(w, r)
			return
		}
		next, err := s.IoT.StoreChunk(r.Context(), t, id, r.Header.Get("X-Capture-Nonce"), offset, total, digest, data[:int(r.ContentLength)])
		if err != nil {
			s.iotError(w, r, err)
			return
		}
		writeData(w, r, 200, map[string]int{"next_offset": next})
	}))
	r.Post("/devices/{device_id}/captures/{capture_id}/finish", device(func(w http.ResponseWriter, r *http.Request, t iot.Ticket) {
		id := chi.URLParam(r, "capture_id")
		if r.Header.Get("Idempotency-Key") != id || r.ContentLength != 0 || len(r.TransferEncoding) != 0 {
			core02BadRequest(w, r)
			return
		}
		result, err := s.IoT.FinishChunks(r.Context(), t, id, r.Header.Get("X-Capture-Nonce"))
		if err != nil {
			s.iotError(w, r, err)
			return
		}
		writeData(w, r, 200, result)
	}))
	r.Post("/devices/{device_id}/captures/{capture_id}", device(func(w http.ResponseWriter, r *http.Request, t iot.Ticket) {
		media, _, e := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if e != nil || media != "image/jpeg" {
			writeErrorCode(w, r, 415, "UNSUPPORTED_MEDIA_TYPE", "Gunakan image/jpeg.")
			return
		}
		if r.ContentLength <= 0 || r.ContentLength > iot.MaxJPEG || len(r.TransferEncoding) > 0 {
			writeErrorCode(w, r, 413, "IMAGE_TOO_LARGE", "Ukuran JPEG kamera tidak sesuai batas.")
			return
		}
		id := chi.URLParam(r, "capture_id")
		if r.Header.Get("Idempotency-Key") != id {
			core02BadRequest(w, r)
			return
		}
		// Authenticate and bound Content-Length before allocating the body. The
		// service consumes the challenge and rejects replay before costly decoding.
		body, e := io.ReadAll(io.LimitReader(r.Body, iot.MaxJPEG+1))
		defer clear(body)
		if e != nil || int64(len(body)) != r.ContentLength {
			log.Printf("capture_body_incomplete declared=%d received=%d", r.ContentLength, len(body))
			w.Header().Set("Connection", "close")
			writeErrorCode(w, r, http.StatusBadRequest, "INCOMPLETE_UPLOAD", "Unggahan kamera tidak selesai.")
			return
		}
		log.Printf("capture_body_complete received=%d", len(body))
		v, e := s.IoT.Capture(r.Context(), t, id, r.Header.Get("X-Capture-Nonce"), body)
		if e != nil {
			var captureErr *iot.Error
			if errors.As(e, &captureErr) {
				switch captureErr.Code {
				case "PHYSICAL_FRAME_NOT_APPROVED", "INVALID_IMAGE", "NO_FACE", "MULTIPLE_FACES", "LOW_QUALITY", "FACE_TOO_SMALL", "AI_ENGINE_TIMEOUT", "MODEL_UNAVAILABLE", "INFERENCE_FAILED", "INVALID_RESULT", "ATTENDANCE_UNAVAILABLE":
					log.Printf("synthetic_capture_rejected http=%d reason_code=%s", captureErr.Status, captureErr.Code)
				}
			}
			s.iotError(w, r, e)
			return
		}
		writeData(w, r, 200, v)
	}))
}
