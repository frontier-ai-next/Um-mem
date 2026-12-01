package memory

import (
	"crypto/sha256"
	"fmt"
	"testing"
)

func TestPredictionObservations(t *testing.T) {
	p := Prediction{Note: "n", Revision: "r", Path: []string{"items", "0"}, Operator: "increases", Stream: "meter", Producer: "meter", Sequence: 8}
	snap := func(seq int64, raw string) *Snapshot {
		h := fmt.Sprintf("%x", sha256.Sum256([]byte(raw)))
		return &Snapshot{Stream: p.Stream, Sequence: seq, Ref: EvidenceRef{RefType: "file_snapshot", RefID: fmt.Sprint("snap-", seq), ProducedBy: "harness", ProducerID: p.Producer, Hash: &h}, JSON: raw}
	}
	start := snap(8, `{"items":[9007199254740992]}`)
	for _, tc := range []struct {
		name  string
		after *Snapshot
		want  string
	}{
		{"next integer", snap(9, `{"items":[9007199254740993]}`), "supported"},
		{"unchanged", snap(9, start.JSON), "contradicted"},
		{"missing key", snap(9, `{}`), "inconclusive"},
		{"wrong type", snap(9, `{"items":["3"]}`), "inconclusive"},
		{"same sample", snap(8, start.JSON), "inconclusive"},
		{"no sample", nil, "inconclusive"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			res, err := p.Evaluate(start, tc.after)
			if err != nil || res.Status != tc.want {
				t.Fatal(res, err)
			}
		})
	}
	tampered := snap(9, start.JSON)
	tampered.JSON = `{}`
	if _, err := p.Evaluate(start, tampered); err == nil {
		t.Fatal("accepted changed evidence bytes")
	}
	p.Operator = "equals"
	p.Expected = "null"
	end := snap(9, `{"items":[null]}`)
	r, err := p.Evaluate(start, end)
	if err != nil || r.Status != "supported" {
		t.Fatal(r, err)
	}
	end.Stream = "elsewhere"
	r, err = p.Evaluate(start, end)
	if err != nil || r.Status != "inconclusive" {
		t.Fatal(r, err)
	}
}
