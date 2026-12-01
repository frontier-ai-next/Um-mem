package memory

import (
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"math/big"
	"slices"
	"strconv"
	"strings"
)

// Prediction is frozen in the immutable decision before the host acts.
type Prediction struct {
	Note     string   `json:"note"`
	Revision string   `json:"revision"`
	Path     []string `json:"path"`
	Operator string   `json:"operator"`
	Expected string   `json:"expected_json,omitempty"`
	Stream   string   `json:"stream"`
	Producer string   `json:"producer"`
	Sequence int64    `json:"sequence"`
}

func scalar(v any) bool {
	switch v.(type) {
	case json.Number, string, bool, nil:
		return true
	}
	return false
}

func decodeScalar(s string) (any, error) {
	if len(s) > 2048 || !json.Valid([]byte(s)) {
		return nil, errors.New("equals requires a JSON scalar")
	}
	var v any
	d := json.NewDecoder(strings.NewReader(s))
	d.UseNumber()
	if d.Decode(&v) != nil || !scalar(v) {
		return nil, errors.New("equals requires a JSON scalar")
	}
	return v, nil
}

func (p Prediction) Validate() error {
	if p.Note == "" || p.Revision == "" || p.Stream == "" || p.Producer == "" || p.Sequence < 0 || len(p.Path) < 1 || len(p.Path) > 12 ||
		!slices.Contains([]string{"equals", "increases", "decreases"}, p.Operator) {
		return errors.New("invalid prediction identity, field or operator")
	}
	for _, k := range p.Path {
		if k == "" || len(k) > 256 {
			return errors.New("invalid prediction field")
		}
	}
	if p.Operator == "equals" {
		_, err := decodeScalar(p.Expected)
		return err
	}
	if p.Expected != "" {
		return errors.New("a change predicate has no expected literal")
	}
	return nil
}

// Snapshot comes from the host, never from the agent's action arguments.
type Snapshot struct {
	Stream   string      `json:"stream"`
	Sequence int64       `json:"sequence"`
	Ref      EvidenceRef `json:"ref"`
	JSON     string      `json:"json"`
}

func (s Snapshot) field(path []string) (any, bool, error) {
	sum := sha256.Sum256([]byte(s.JSON))
	if err := s.Ref.Validate(); err != nil {
		return nil, false, err
	}
	if s.Ref.Hash == nil || strings.TrimPrefix(*s.Ref.Hash, "sha256:") != hex.EncodeToString(sum[:]) || !json.Valid([]byte(s.JSON)) {
		return nil, false, errors.New("snapshot bytes do not match valid JSON and its evidence hash")
	}
	d := json.NewDecoder(strings.NewReader(s.JSON))
	d.UseNumber()
	var v any
	if err := d.Decode(&v); err != nil {
		return nil, false, err
	}
	for _, key := range path {
		switch obj := v.(type) {
		case map[string]any:
			var ok bool
			v, ok = obj[key]
			if !ok {
				return nil, false, nil
			}
		case []any:
			i, err := strconv.Atoi(key)
			if err != nil || i < 0 || i >= len(obj) {
				return nil, false, nil
			}
			v = obj[i]
		default:
			return nil, false, nil
		}
	}
	return v, scalar(v), nil
}

type PredictionOutcome struct {
	Status      string `json:"status"`
	Description string `json:"description"`
}

func predictionNumber(v any) (*big.Rat, bool) {
	n, ok := v.(json.Number)
	if !ok || len(n) > 128 {
		return nil, false
	}
	// Bound exponent expansion independently of the size of the JSON literal.
	if i := strings.IndexAny(n.String(), "eE"); i >= 0 {
		e, err := strconv.Atoi(n.String()[i+1:])
		if err != nil || e < -350 || e > 350 {
			return nil, false
		}
	}
	return new(big.Rat).SetString(n.String())
}

func (p Prediction) Evaluate(before, after *Snapshot) (PredictionOutcome, error) {
	missing := PredictionOutcome{"inconclusive", "No comparable observations for the predicted field."}
	if err := p.Validate(); err != nil {
		return missing, err
	}
	if before == nil || after == nil {
		return missing, nil
	}
	a, hasA, err := before.field(p.Path)
	if err != nil {
		return missing, err
	}
	b, hasB, err := after.field(p.Path)
	if err != nil {
		return missing, err
	}
	if before.Stream != p.Stream || after.Stream != p.Stream || before.Ref.ProducerID != p.Producer || after.Ref.ProducerID != p.Producer ||
		before.Sequence < p.Sequence || after.Sequence <= before.Sequence || before.Ref.RefID == after.Ref.RefID || !hasB {
		return missing, nil
	}
	var matched bool
	if p.Operator == "equals" {
		want, err := decodeScalar(p.Expected)
		if err != nil {
			return missing, err
		}
		if _, ok := want.(json.Number); ok {
			x, ok := predictionNumber(want)
			if !ok {
				return missing, nil
			}
			if _, numeric := b.(json.Number); numeric {
				y, ok := predictionNumber(b)
				if !ok {
					return missing, nil
				}
				matched = x.Cmp(y) == 0
			}
		} else {
			matched = want == b
		}
	} else {
		x, ok := predictionNumber(a)
		y, ok2 := predictionNumber(b)
		if !hasA || !ok || !ok2 {
			return missing, nil
		}
		cmp := y.Cmp(x)
		matched = p.Operator == "increases" && cmp > 0 || p.Operator == "decreases" && cmp < 0
	}
	status := "contradicted"
	if matched {
		status = "supported"
	}
	first := "(missing)"
	if hasA {
		encoded, _ := json.Marshal(a)
		first = string(encoded)
	}
	last, _ := json.Marshal(b)
	check := strings.TrimSpace(p.Operator + " " + p.Expected)
	return PredictionOutcome{status, fmt.Sprintf("%s %s · %s → %s", strings.Join(p.Path, "."), check, first, last)}, nil
}
