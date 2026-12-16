package server

import (
	"cmp"
	"encoding/json"
	"log/slog"
	"sync"
	"time"

	"github.com/mamonth/oasmock/internal/eventbus"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/loader"
	"github.com/mamonth/oasmock/internal/runtime"
)

// messageDelivery renders and delivers subscribed AsyncAPI message examples
// through the MessageRenderer and ConsumerBus contracts. It is the cohesive
// delivery engine behind the event driver (design D6): it owns the sources of
// per-emission rendering (state, env, event, connection), the recipient
// partition, the delayed-emission cancellation and the push/observer side
// effects. It never reaches into Server or the broker/scheduler registries.
type messageDelivery struct {
	renderer MessageRenderer
	bus      ConsumerBus
	verbose  bool

	// observer, when set, is invoked with push envelopes so the management
	// stream can mirror deliveries (RS.AMG.25).
	observer func(env manageEnvelope)
	// recordOutbound, when set, records each delivered server-initiated push in
	// request history with direction="out" (RS.ATM.20).
	recordOutbound func(protocol, address string, payload []byte, delayMs ...int)
	// done is closed on shutdown so pending delayed emissions no longer run.
	done        chan struct{}
	stopOne     sync.Once
	globalDelay time.Duration
}

// setOutboundRecorder installs the outbound-push history recorder.
func (d *messageDelivery) setOutboundRecorder(record func(protocol, address string, payload []byte, delayMs ...int)) {
	d.recordOutbound = record
}

// recordPush records a delivered outbound push, if a recorder is installed.
func (d *messageDelivery) recordPush(protocol, address string, payload []byte, delayMs int) {
	if d.recordOutbound == nil {
		return
	}
	d.recordOutbound(protocol, address, payload, delayMs)
}

// newMessageDelivery wires a delivery engine over a renderer and consumer bus.
func newMessageDelivery(renderer MessageRenderer, bus ConsumerBus, verbose bool) *messageDelivery {
	return &messageDelivery{
		renderer: renderer,
		bus:      bus,
		verbose:  verbose,
		done:     make(chan struct{}),
	}
}

// setObserver installs the management-stream push observer.
func (d *messageDelivery) setObserver(observer func(env manageEnvelope)) {
	d.observer = observer
}

// doneChannel returns the delivery shutdown signal so callers that schedule
// work on their own goroutines can cancel it on shutdown.
func (d *messageDelivery) doneChannel() <-chan struct{} {
	if d == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return d.done
}

// shutdown cancels pending delayed emissions so no delivery happens after
// shutdown.
func (d *messageDelivery) shutdown() {
	if d == nil {
		return
	}
	d.stopOne.Do(func() { close(d.done) })
}

// deliver delivers an event payload to a subscription's consumers (broadcast).
func (d *messageDelivery) deliver(sub eventbus.ChannelSubscription, payload map[string]any) {
	d.deliverTo(sub, payload, nil, 0, d.globalDelay, 0)
}

// deliverManagement delivers an event fired through the management API: the
// matched example's local x-mock-delay and the explicit request delay still
// apply, but the server-wide --delay base is suppressed (RS.AMG.33, design D6).
func (d *messageDelivery) deliverManagement(sub eventbus.ChannelSubscription, payload map[string]any, requestDelayMs int) {
	d.deliverTo(sub, payload, nil, 0, 0, requestDelayMs)
}

// deliverTargeted delivers a built-in event to a single candidate connection.
// The connection bucket (if any) is evaluated against that one recipient only;
// with no connection conditions the message is pushed to the recipient alone
// (RS.EVT.24, RS.EXT.26).
func (d *messageDelivery) deliverTargeted(sub eventbus.ChannelSubscription, payload map[string]any, recipient ConsumerInfo) {
	d.deliverTo(sub, payload, &recipient, 0, d.globalDelay, 0)
}

// deliverTo runs the shared delayed-emission + delivery pipeline for a
// subscription. When target is non-nil, delivery is restricted to that single
// candidate (built-in connect recipient). baseDelay is the global delay base
// for this delivery (0 suppresses it) and extraDelayMs is an additional
// request-scoped delay (management fire).
func (d *messageDelivery) deliverTo(sub eventbus.ChannelSubscription, payload map[string]any, target *ConsumerInfo, appliedDelay int, baseDelay time.Duration, extraDelayMs int) {
	if len(sub.Messages) == 0 {
		return
	}
	if delayMs := effectiveDelayMs(baseDelay, sub.Delay, sub.HasDelay) + extraDelayMs; delayMs > 0 {
		sub.Delay = 0
		sub.HasDelay = true
		d.scheduleDelayed(delayMs, func() { d.deliverTo(sub, payload, target, appliedDelay+delayMs, 0, 0) })
		return
	}
	deliverable := sub.Messages[0]
	addr := sub.Address
	prefix := deliverable.Prefix
	eventName := sub.Event
	opID := "event:" + cmp.Or(eventName, eventbus.AnyEventIdentity) + ":" + addr

	d.deliverExample(sub, deliverable.Spec.Examples, addr, prefix, eventName, payload, opID, target, appliedDelay)
}

// stateEnvEvaluator wires the fixed state and environment sources shared by
// every emission path (periodic deliveries have no event/connection context).
func (d *messageDelivery) stateEnvEvaluator(prefix string) runtime.Evaluator {
	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceState, d.renderer.NewStateSource(prefix))
	eval.AddSource(runtime.SourceEnv, d.renderer.NewEnvSource())
	return eval
}

// eventEvaluator wires the fixed emission sources (state, env, event) plus an
// optional per-connection source into a fresh evaluator.
func (d *messageDelivery) eventEvaluator(state, env runtime.DataSource, eventName string, payload map[string]any, connection *runtime.ConnectionSource) runtime.Evaluator {
	eval := runtime.NewEvaluator()
	eval.AddSource(runtime.SourceState, state)
	eval.AddSource(runtime.SourceEnv, env)
	eval.AddSource(runtime.SourceEvent, &runtime.EventSource{Name: eventName, Data: payload})
	if connection != nil {
		eval.AddSource(runtime.SourceConnection, connection)
	}
	return eval
}

// renderExample renders a single example's payload against an evaluator,
// honoring x-mock-skip and x-mock-set-state. It returns the rendered body, or
// nil when the example is skipped or rendering fails (verbose-logged).
func (d *messageDelivery) renderExample(view *MessageExampleView, eval runtime.Evaluator, prefix, opID string) []byte {
	if extensions.ValueSkip(view) {
		return nil
	}
	if stateMap, ok := extensions.ValueSetState(view); ok {
		d.renderer.ApplySetState(stateMap, eval, prefix)
	}
	body, err := d.renderer.RenderAsyncPayload(view, eval)
	if err != nil {
		if d.verbose {
			slog.Debug("Example delivery render failed", "opID", opID, "err", err)
		}
		return nil
	}
	return body
}

// evaluateConnectionBucket evaluates an example's connection conditions
// against one candidate recipient. An empty bucket matches every candidate.
func (d *messageDelivery) evaluateConnectionBucket(bucket extensions.ParamsMatch, state, env runtime.DataSource, eventName string, payload map[string]any, candidate ConsumerInfo) (bool, error) {
	if len(bucket) == 0 {
		return true, nil
	}
	eval := d.eventEvaluator(state, env, eventName, payload, connectionSourceFromInfo(candidate))
	return extensions.EvaluateParamsMatch(bucket, eval, d.verbose)
}

// deliverExample runs the shared selection + render + recipient-partition
// pipeline for one subscription's examples. When target is non-nil, delivery
// is restricted to that single candidate (built-in connect recipient). The
// branches cover per-example match/target/broadcast/per-connection partition
// paths that are inherent to the two-phase delivery design (design D6).
//
//nolint:gocyclo // intentional two-phase recipient-partition pipeline
func (d *messageDelivery) deliverExample(sub eventbus.ChannelSubscription, examples []*loader.MessageExampleSpec, addr, prefix, eventName string, payload map[string]any, opID string, target *ConsumerInfo, appliedDelay int) {
	// Fixed (non-connection) sources evaluated once per emission.
	state := d.renderer.NewStateSource(prefix)
	env := d.renderer.NewEnvSource()

	for _, example := range examples {
		view := &MessageExampleView{spec: example}
		common, connection := d.partitionedMatch(view)
		var connSource *runtime.ConnectionSource
		if target != nil {
			connSource = connectionSourceFromInfo(*target)
		}
		evaluator := d.eventEvaluator(state, env, eventName, payload, connSource)
		if len(common) > 0 {
			ok, cErr := extensions.EvaluateParamsMatch(common, evaluator, d.verbose)
			if cErr != nil || !ok {
				continue
			}
		}
		body := d.renderExample(view, evaluator, prefix, opID)
		if body == nil {
			continue
		}
		if target != nil {
			// Built-in recipient: evaluate the connection bucket against the
			// single candidate and deliver on match (or immediately when there
			// is no connection bucket).
			ok, okErr := d.evaluateConnectionBucket(connection, state, env, eventName, payload, *target)
			if okErr != nil || !ok {
				continue
			}
			d.notifyPush(addr, target.ConnectionID, body)
			d.recordPush(target.Protocol, addr, body, appliedDelay)
			d.bus.PushTo(*target, addr, body)
			continue
		}
		if len(connection) == 0 {
			// Broadcast fast path (RS.EXT.25). Record one outbound exchange per
			// consumer transport actually reached.
			d.notifyPush(addr, "", body)
			d.bus.SignalRPush(addr, body)
			d.bus.WSBroadcast(addr, body)
			d.recordBroadcast(addr, body, appliedDelay)
			continue
		}
		// Per-connection partition: evaluate the connection bucket against each
		// candidate with its connection context (design D6).
		for _, candidate := range d.bus.Candidates(addr) {
			ok, okErr := d.evaluateConnectionBucket(connection, state, env, eventName, payload, candidate)
			if okErr != nil || !ok {
				continue
			}
			d.notifyPush(addr, candidate.ConnectionID, body)
			d.recordPush(candidate.Protocol, addr, body, appliedDelay)
			d.bus.PushTo(candidate, addr, body)
		}
	}
}

// deliverPeriodic renders a periodically driven example against current state
// and environment and broadcasts it to the channel's consumers after the
// effective delay.
func (d *messageDelivery) deliverPeriodic(address, prefix string, spec *loader.MessageExampleSpec, opID string, localDelayMs int, hasLocal bool) {
	if delayMs := effectiveDelayMs(d.globalDelay, localDelayMs, hasLocal); delayMs > 0 {
		d.scheduleDelayed(delayMs, func() { d.deliverPeriodicNow(address, prefix, spec, opID, delayMs) })
		return
	}
	d.deliverPeriodicNow(address, prefix, spec, opID, 0)
}

func (d *messageDelivery) deliverPeriodicNow(address, prefix string, spec *loader.MessageExampleSpec, opID string, appliedDelay int) {
	view := &MessageExampleView{spec: spec}
	body := d.renderExample(view, d.stateEnvEvaluator(prefix), prefix, opID)
	if body == nil {
		return
	}
	d.notifyPush(address, "", body)
	d.bus.SignalRPush(address, body)
	d.bus.WSBroadcast(address, body)
	d.recordBroadcast(address, body, appliedDelay)
}

// scheduleDelayed runs fn after delayMs unless the delivery engine shuts down.
func (d *messageDelivery) scheduleDelayed(delayMs int, fn func()) {
	go func() {
		timer := time.NewTimer(time.Duration(delayMs) * time.Millisecond)
		defer timer.Stop()
		select {
		case <-d.done:
			return
		case <-timer.C:
			fn()
		}
	}()
}

// recordBroadcast records one outbound push per consumer transport reached by
// a broadcast delivery.
func (d *messageDelivery) recordBroadcast(address string, body []byte, delayMs int) {
	for _, candidate := range d.bus.Candidates(address) {
		d.recordPush(candidate.Protocol, address, body, delayMs)
	}
}

// notifyPush emits a push envelope to the management observer (RS.AMG.25).
func (d *messageDelivery) notifyPush(channel, connectionID string, body []byte) {
	if d.observer == nil {
		return
	}
	var payload map[string]any
	if err := json.Unmarshal(body, &payload); err != nil {
		payload = map[string]any{"raw": string(body)}
	}
	env := manageEnvelope{Type: "push"}
	env.Push = &managePushEnvelope{Channel: channel, ConnectionID: connectionID, Payload: payload}
	d.observer(env)
}

// partitionedMatch splits an example's x-mock-match into common conditions
// (evaluated once per emission) and connection conditions (evaluated per
// candidate recipient). A nil/absent match yields empty buckets.
func (d *messageDelivery) partitionedMatch(view *MessageExampleView) (extensions.ParamsMatch, extensions.ParamsMatch) {
	match, _ := extensions.ValueMatch(view)
	return extensions.PartitionConnectionConditions(extensions.ParamsMatch(match))
}
