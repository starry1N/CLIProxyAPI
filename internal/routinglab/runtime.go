package routinglab

import (
	"github.com/router-for-me/CLIProxyAPI/v8/sdk/cliproxy/auth"
	"math"
	"strconv"
	"time"
)

// RuntimeSample reads an already-copied CPA runtime observation. Scope must
// come from the existing normalized model catalog or CPAMP window mapping.
// Empty or ambiguous scope returns unknown instead of guessing applicability.
func RuntimeSample(q auth.QuotaState, scope string, active, limit int) Sample {
	s := Sample{Active: active, Limit: limit}
	if scope == "" {
		return s
	}
	for _, part := range []string{"Primary", "Secondary"} {
		prefix := "X-Codex-" + part + "-"
		used, e1 := strconv.ParseFloat(q.Signals[prefix+"Used-Percent"], 64)
		mins, e2 := strconv.ParseFloat(q.Signals[prefix+"Window-Minutes"], 64)
		if e1 != nil || e2 != nil || math.IsNaN(mins) || math.IsInf(mins, 0) || mins <= 0 || mins > 525600 {
			s.Windows = append(s.Windows, Window{Model: scope, Status: "unknown"})
			continue
		}
		w := Window{Model: scope, Status: "active", Remaining: 100 - used, Observed: q.ObservedAt, Duration: time.Duration(mins * float64(time.Minute))}
		if at, e := strconv.ParseInt(q.Signals[prefix+"Reset-At"], 10, 64); e == nil && at > 0 {
			w.Reset = time.Unix(at, 0)
		} else if seconds, e := strconv.ParseFloat(q.Signals[prefix+"Reset-After-Seconds"], 64); e == nil && seconds > 0 && seconds <= 31536000 {
			w.Reset = q.ObservedAt.Add(time.Duration(seconds * float64(time.Second)))
		}
		s.Windows = append(s.Windows, w)
	}
	return s
}
