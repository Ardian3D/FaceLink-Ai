package faceverify

import (
	"context"
	"math"
	"testing"

	"github.com/Ardian3D/FaceLink-Ai/backend/internal/enrollment"
)

type partialProcessor struct {
	manifest enrollment.Manifest
	vector   []float32
	timeout  bool
	cancel   context.CancelFunc
}

func (p partialProcessor) Manifest() enrollment.Manifest { return p.manifest }
func (p partialProcessor) Process(ctx context.Context, _ []byte) (enrollment.ProcessingResult, error) {
	if p.timeout {
		p.cancel()
		return enrollment.ProcessingResult{Embedding: p.vector}, nil
	}
	return enrollment.ProcessingResult{Embedding: p.vector}, &enrollment.ProcessingError{Code: "LOW_QUALITY"}
}

func TestBIO01PartialEmbeddingClearedOnFailure(t *testing.T) {
	for _, timeout := range []bool{false, true} {
		t.Run(map[bool]string{false: "quality", true: "deadline"}[timeout], func(t *testing.T) {
			probe := normalizedEmbedding(1)
			m := testManifest()
			ctx, cancel := context.WithCancel(context.Background())
			defer cancel()
			f := setupVerify(t, partialProcessor{manifest: m, vector: probe, timeout: timeout, cancel: cancel})
			f.seed(t, normalizedEmbedding(1), m, false)
			_, err := f.verifier.Verify(ctx, f.personID, []byte("synthetic"))
			code := "LOW_QUALITY"
			if timeout {
				code = "AI_ENGINE_TIMEOUT"
			}
			if !isCode(err, code) {
				t.Fatal("failure not mapped safely")
			}
			for _, v := range probe {
				if v != 0 {
					t.Fatal("partial probe retained after failure")
				}
			}
		})
	}
}

type countedProcessor struct {
	stubProcessor
	calls *int
}

func (p countedProcessor) Process(ctx context.Context, jpeg []byte) (enrollment.ProcessingResult, error) {
	*p.calls++
	return p.stubProcessor.Process(ctx, jpeg)
}

func TestBIO01MalformedAuthenticatedTemplateRejectedBeforeInference(t *testing.T) {
	for _, seed := range []float32{0, 2, float32(math.NaN()), float32(math.Inf(1))} {
		m := testManifest()
		p := stubProcessor{manifest: m, result: enrollment.ProcessingResult{Embedding: normalizedEmbedding(1), FaceCount: 1, Manifest: m}}
		calls := 0
		f := setupVerify(t, countedProcessor{stubProcessor: p, calls: &calls})
		f.seed(t, normalizedEmbedding(seed), m, false)
		if _, err := f.verifier.Verify(context.Background(), f.personID, []byte("synthetic")); !isCode(err, "BIOMETRIC_INTEGRITY") {
			t.Fatal("invalid template did not fail closed")
		}
		if calls != 0 {
			t.Fatal("malformed stored vector reached inference")
		}
	}
}
