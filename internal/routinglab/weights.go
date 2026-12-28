// Package routinglab computes offline proposals for a single eligible Codex tier.
// No production package imports it. The caller supplies normalized snapshots.
package routinglab

import (
	"github.com/router-for-me/CLIProxyAPI/v8/internal/credentialweight"
	"math"
	"time"
)

type Window struct {
	Model, Status   string
	Remaining       float64 // percentage
	Observed, Reset time.Time
	Duration        time.Duration
	Stale           bool
}
type Sample struct {
	Active, Limit int
	Windows       []Window
}

func factor(now time.Time, model string, s Sample) (float64, bool) {
	q, pace := 1., 2.
	found := false
	for _, w := range s.Windows {
		if w.Status == "inactive" || w.Status == "removed" || (w.Model != "" && w.Model != model) {
			continue
		}
		age := now.Sub(w.Observed)
		if w.Status != "active" || w.Stale || age < 0 || age >= 15*time.Minute || math.IsNaN(w.Remaining) || w.Remaining < 0 || w.Remaining > 100 || (!w.Reset.IsZero() && !w.Reset.After(now)) {
			return 0, false
		}
		found = true
		r := w.Remaining / 100
		p := 1.
		if left := w.Reset.Sub(now); left > 0 && left <= w.Duration {
			reserve := 0.
			switch w.Duration {
			case 5 * time.Hour:
				reserve = .03
			case 168 * time.Hour:
				reserve = .05
			}
			u := max(.05, float64(left)/float64(w.Duration))
			p = min(2., max(.25, (r-reserve)/u/(1-reserve)))
		}
		if age > 5*time.Minute {
			trust := float64(15*time.Minute-age) / float64(10*time.Minute)
			r = .5 + (r-.5)*trust
			p = 1 + (p-1)*trust
		}
		q = min(q, r)
		pace = min(pace, p)
	}
	if !found || s.Active < 0 || s.Limit < 0 {
		return 0, false
	}
	capacity := 1.
	if s.Limit > 0 {
		free := float64(max(0, s.Limit-s.Active)) / float64(s.Limit)
		capacity = max(.01, free*free)
	}
	return math.Pow(max(.02, q), 1.5) * pace * capacity, true
}

// Propose degrades incomplete accounts independently using a neutral quota estimate.
func Propose(now time.Time, model string, base map[string]int64, samples map[string]Sample) (map[string]int64, bool) {
	if model == "" {
		return base, false
	}
	scores := map[string]float64{}
	fresh := 0
	peak, lo, hi := 0., math.Inf(1), 0.
	for id, b := range base {
		if b <= 0 {
			continue
		}
		f, ok := factor(now, model, samples[id])
		if !ok {
			f = math.Pow(.5, 1.5)
			sample := samples[id]
			if sample.Limit > 0 && sample.Active >= 0 {
				free := float64(max(0, sample.Limit-sample.Active)) / float64(sample.Limit)
				f *= max(.01, free*free)
			}
		} else {
			fresh++
		}
		scores[id] = float64(b) * f
		peak = max(peak, scores[id])
		lo = min(lo, f)
		hi = max(hi, f)
	}
	if len(scores) == 0 || fresh == 0 {
		return base, false
	}
	if lo == hi {
		return base, true
	}
	out := map[string]int64{}
	for id, b := range base {
		out[id] = b
		if b > 0 {
			out[id] = max(int64(1), int64(math.Round(scores[id]/peak*float64(credentialweight.Max))))
		}
	}
	return out, true
}

// Epoch belongs to one fixed pool. Only call at a settled batch boundary.
// completed counts free, committed selections since the previous adoption.
type Epoch struct {
	weights map[string]int64
	since   time.Time
}

func (e *Epoch) Update(now time.Time, next map[string]int64, completed int64, settled bool) map[string]int64 {
	if !settled {
		return e.weights
	}
	if e.weights != nil {
		var total int64
		smallest := int64(credentialweight.Max)
		changed := false
		for id, w := range e.weights {
			if w > 0 {
				smallest = min(smallest, w)
				total += w
				if math.Abs(float64(next[id]-w)) >= .05*float64(w) {
					changed = true
				}
			}
		}
		if !changed || now.Sub(e.since) < 30*time.Second || completed < (total+smallest-1)/smallest {
			return e.weights
		}
	}
	e.weights = next
	e.since = now
	return next
}

// Refresh is called by a single offline batch owner. Recreate Epoch on
// membership, static weight, model or quota generation changes.
func (e *Epoch) Refresh(now time.Time, model string, base map[string]int64, samples map[string]Sample, completed int64, settled bool) map[string]int64 {
	next, valid := Propose(now, model, base, samples)
	if !settled {
		return e.weights
	}
	if !valid {
		*e = Epoch{}
		return base
	}
	if now.Sub(e.since) >= 15*time.Minute {
		*e = Epoch{}
	}
	return e.Update(now, next, completed, true)
}
