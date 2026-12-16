package server

import (
	"context"
	"fmt"
	"log/slog"
	"sync"
	"time"

	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/runtime"
)

// dynamicExample is a management-injected mock response with optional
// conditions, one-time use and TTL (RS.MAPI.2-9, RS.MSC.25-32).
type dynamicExample struct {
	onceID     string
	addedAt    time.Time
	ttl        int
	once       bool
	delay      int
	hasDelay   bool
	drop       extensions.DropMode
	conditions map[string]any
	response   struct {
		code    int
		headers map[string]string
		body    any
	}
}

// copyDynamicExample returns a deep-enough copy for a selected example so
// rendering and concurrent delete/append/reallocation never share reference
// maps or slices with the stored registry entry (design D3/D10).
func copyDynamicExample(ex dynamicExample) dynamicExample {
	out := ex
	out.conditions = cloneJSONMap(ex.conditions)
	out.response.headers = cloneStringMap(ex.response.headers)
	out.response.body = cloneJSONValue(ex.response.body)
	return out
}

// cloneStringMap copies a header map.
func cloneStringMap(in map[string]string) map[string]string {
	if in == nil {
		return nil
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// cloneJSONMap copies a map[string]any used for conditions.
func cloneJSONMap(in map[string]any) map[string]any {
	if in == nil {
		return nil
	}
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = cloneJSONValue(v)
	}
	return out
}

// cloneJSONValue copies nested JSON-like maps and slices while preserving
// scalar types.
func cloneJSONValue(v any) any {
	switch x := v.(type) {
	case map[string]any:
		return cloneJSONMap(x)
	case []any:
		out := make([]any, len(x))
		for i, item := range x {
			out[i] = cloneJSONValue(item)
		}
		return out
	case map[string]string:
		return cloneStringMap(x)
	case []string:
		out := make([]string, len(x))
		copy(out, x)
		return out
	default:
		return v
	}
}

// isExpired reports whether the example's TTL has elapsed.
// Examples without a TTL (ttl <= 0) never expire.
func isExpired(ex dynamicExample) bool {
	if ex.ttl <= 0 {
		return false
	}
	return !ex.addedAt.Add(time.Duration(ex.ttl) * time.Second).After(time.Now())
}

const ttlSweepInterval = time.Second

// exampleRegistry owns the x-mock-once marker set, the management-injected
// dynamic example store and the TTL sweep goroutine (RS.MSC.48-49).
type exampleRegistry struct {
	onceMu          sync.RWMutex
	onceExamples    map[string]bool
	dyMu            sync.RWMutex
	dynamicExamples map[string][]dynamicExample
	sweepCtx        context.Context
	sweepCancel     context.CancelFunc
	verbose         bool
}

func newExampleRegistry(verbose bool) *exampleRegistry {
	return &exampleRegistry{
		onceExamples:    make(map[string]bool),
		dynamicExamples: make(map[string][]dynamicExample),
		verbose:         verbose,
	}
}

// markOnceUsed marks an example as used (for x-mock-once).
func (r *exampleRegistry) markOnceUsed(id string) {
	r.dyMu.Lock()
	defer r.dyMu.Unlock()
	r.onceExamples[id] = true
}

// isOnceUsed checks if an example has been used.
func (r *exampleRegistry) isOnceUsed(id string) bool {
	r.dyMu.RLock()
	defer r.dyMu.RUnlock()
	return r.onceExamples[id]
}

// consumeOnce atomically checks and marks an example as used, returning true
// only for the single goroutine that won the check-and-mark. It is the atomic
// one-shot primitive used by static reply selection (RS.MAPI.80, RS.ATM.27).
func (r *exampleRegistry) consumeOnce(id string) bool {
	r.dyMu.Lock()
	defer r.dyMu.Unlock()
	if r.onceExamples[id] {
		return false
	}
	r.onceExamples[id] = true
	return true
}

// addDynamic stores a management-injected dynamic example under a route key.
func (r *exampleRegistry) addDynamic(key string, ex dynamicExample) {
	r.dyMu.Lock()
	defer r.dyMu.Unlock()
	r.dynamicExamples[key] = append(r.dynamicExamples[key], ex)
}

// removeDynamic removes every dynamic example with the given id (onceID) from
// all route keys and its once marker, reporting whether any was removed.
func (r *exampleRegistry) removeDynamic(id string) bool {
	r.dyMu.Lock()
	defer r.dyMu.Unlock()
	removed := false
	for key, examples := range r.dynamicExamples {
		kept := make([]dynamicExample, 0, len(examples))
		for _, ex := range examples {
			if ex.onceID == id {
				removed = true
				delete(r.onceExamples, id)
				continue
			}
			kept = append(kept, ex)
		}
		if len(kept) == 0 {
			delete(r.dynamicExamples, key)
		} else {
			r.dynamicExamples[key] = kept
		}
	}
	return removed
}

// selectDynamic returns the first dynamic example matching a route key that is
// not once-used, not expired and whose conditions evaluate, along with its
// index key. Selection and one-shot consumption happen in one critical section
// (design D3). It returns nil when none matches.
func (r *exampleRegistry) selectDynamic(key string, eval runtime.Evaluator) (*dynamicExample, string) {
	return r.selectDynamicFiltered(key, eval, false)
}

// selectUnconditionedDynamic selects only dynamic examples with no conditions;
// WS receive connect snapshots use it so conditioned reply examples do not
// override the snapshot while unconditional examples retain the legacy
// override (RS.MAPI.73, RS.ASP.19).
func (r *exampleRegistry) selectUnconditionedDynamic(key string, eval runtime.Evaluator) (*dynamicExample, string) {
	return r.selectDynamicFiltered(key, eval, true)
}

// selectDynamicFiltered is the single selection+consume critical section for
// dynamic examples.
func (r *exampleRegistry) selectDynamicFiltered(key string, eval runtime.Evaluator, requireUnconditioned bool) (*dynamicExample, string) {
	r.dyMu.Lock()
	defer r.dyMu.Unlock()
	examples := r.dynamicExamples[key]
	if r.verbose {
		slog.Debug("selectDynamicExample", "key", key, "numExamples", len(examples))
	}
	for idx := range examples {
		ex := examples[idx]
		if !r.exampleEligibleLocked(ex, eval, requireUnconditioned) {
			continue
		}
		if ex.once {
			r.onceExamples[ex.onceID] = true
		}
		if r.verbose {
			slog.Debug("selectDynamicExample: returning matched example", "idx", idx)
		}
		safe := copyDynamicExample(ex)
		return &safe, fmt.Sprintf("dynamic:%d", idx)
	}
	if r.verbose {
		slog.Debug("selectDynamicExample: no matching examples found", "key", key)
	}
	return nil, ""
}

// exampleEligibleLocked reports whether a dynamic example is selectable while
// the registry lock is held: it is not once-used or expired, and its conditions
// evaluate true (or it has none). A conditioned example is skipped when
// requireUnconditioned is set.
func (r *exampleRegistry) exampleEligibleLocked(ex dynamicExample, eval runtime.Evaluator, requireUnconditioned bool) bool {
	if ex.once && r.onceExamples[ex.onceID] {
		return false
	}
	if isExpired(ex) {
		return false
	}
	if len(ex.conditions) == 0 {
		return true
	}
	if requireUnconditioned {
		return false
	}
	matched, err := extensions.EvaluateParamsMatch(extensions.ParamsMatch(ex.conditions), eval, r.verbose)
	return err == nil && matched
}

// sweepExpired removes expired dynamic examples and their once markers.
func (r *exampleRegistry) sweepExpired() {
	r.dyMu.Lock()
	defer r.dyMu.Unlock()

	for key, examples := range r.dynamicExamples {
		kept := make([]dynamicExample, 0, len(examples))
		for idx, ex := range examples {
			if !isExpired(ex) {
				kept = append(kept, ex)
				continue
			}
			delete(r.onceExamples, ex.onceID)
			if r.verbose {
				slog.Debug("Removed expired dynamic example", "key", key, "idx", idx, "ttl", ex.ttl)
			}
		}
		if len(kept) == 0 {
			delete(r.dynamicExamples, key)
		} else {
			r.dynamicExamples[key] = kept
		}
	}
}

// startSweep launches the background goroutine that periodically removes
// expired dynamic examples from memory.
func (r *exampleRegistry) startSweep() {
	ctx, cancel := context.WithCancel(context.Background())
	r.sweepCtx = ctx
	r.sweepCancel = cancel
	go func() {
		ticker := time.NewTicker(ttlSweepInterval)
		defer ticker.Stop()
		for {
			select {
			case <-ctx.Done():
				return
			case <-ticker.C:
				r.sweepExpired()
			}
		}
	}()
}

// stopSweep cancels the TTL sweep goroutine.
func (r *exampleRegistry) stopSweep() {
	if r.sweepCancel != nil {
		r.sweepCancel()
	}
}
