package server

import (
	"cmp"
	"fmt"
	"log/slog"
	"time"

	"github.com/mamonth/oasmock/internal/asyncapi"
	"github.com/mamonth/oasmock/internal/eventbus"
	"github.com/mamonth/oasmock/internal/extensions"
	"github.com/mamonth/oasmock/internal/loader"
)

// eventBus orchestrates the event driver (design D3). It owns the subscription
// broker and the interval scheduler, and delegates message rendering/delivery
// to the messageDelivery engine. It never reaches into Server.
type eventBus struct {
	broker    *eventbus.Broker
	scheduler *eventbus.Scheduler
	delivery  *messageDelivery
	verbose   bool
	// observer, when set, is invoked with event and schedule envelopes so the
	// management stream can mirror fired events and job lifecycle. Push
	// envelopes are emitted by the delivery engine (RS.AMG.24-27).
	observer func(env manageEnvelope)
}

// setObserver installs the management-stream observer on the bus and the
// delivery engine (pushes).
func (b *eventBus) setObserver(observer func(env manageEnvelope)) {
	b.observer = observer
	b.delivery.setObserver(observer)
}

// setOutboundRecorder installs the outbound-push history recorder on the
// delivery engine (RS.ATM.20).
func (b *eventBus) setOutboundRecorder(record func(protocol, address string, payload []byte, delayMs ...int)) {
	b.delivery.setOutboundRecorder(record)
}

// newEventBus wires a broker whose delivery goes through the messageDelivery
// engine, plus an interval scheduler.
func newEventBus(renderer MessageRenderer, bus ConsumerBus, verbose bool) *eventBus {
	return newEventBusWithObserver(renderer, bus, verbose, nil)
}

// setGlobalDelay installs the server-wide base delay used when an emission
// example declares no local delay.
func (b *eventBus) setGlobalDelay(delay time.Duration) {
	if b == nil || b.delivery == nil {
		return
	}
	b.delivery.globalDelay = delay
}

// newEventBusWithObserver wires a broker plus an interval scheduler, installing
// the management-stream observer (if any) on the bus and the delivery engine.
// Constructing the bus with its observer avoids a partially-wired bus escaping
// to callbacks after construction.
func newEventBusWithObserver(renderer MessageRenderer, bus ConsumerBus, verbose bool, observer func(env manageEnvelope)) *eventBus {
	delivery := newMessageDelivery(renderer, bus, verbose)
	b := &eventBus{
		scheduler: eventbus.NewScheduler(),
		delivery:  delivery,
		verbose:   verbose,
	}
	b.broker = eventbus.NewBroker(delivery.deliver)
	if observer != nil {
		b.setObserver(observer)
	}
	return b
}

// notifyEventFired emits the event-fired envelope to the management observer.
func (b *eventBus) notifyEventFired(name string, payload map[string]any, firingSchema string, global bool) {
	if b.observer == nil {
		return
	}
	env := manageEnvelope{Type: "event"}
	env.Event = &manageEventEnvelope{Name: name, Schema: firingSchema, Global: global, Payload: payload}
	b.observer(env)
}

// fire dispatches a named event, reusing the broker's delay semantics.
func (b *eventBus) fire(name string, payload map[string]any, firingSchema string, global bool, delay *eventbus.DelaySchedule) {
	if b == nil || b.broker == nil {
		return
	}
	b.notifyEventFired(name, payload, firingSchema, global)
	b.broker.Fire(name, payload, firingSchema, global, delay)
}

// fireManagement dispatches a management-driven event: the matched example's
// local x-mock-delay and the explicit request delay still apply, but the
// server-wide --delay base is suppressed (RS.AMG.33, design D6).
func (b *eventBus) fireManagement(name string, payload map[string]any, firingSchema string, global bool, requestDelayMs int) {
	if b == nil || b.broker == nil {
		return
	}
	b.notifyEventFired(name, payload, firingSchema, global)
	deliver := func(sub eventbus.ChannelSubscription, payload map[string]any) {
		b.delivery.deliverManagement(sub, payload, requestDelayMs)
	}
	b.broker.FireWith(name, payload, firingSchema, global, nil, deliver)
}

// fireTargeted fires a built-in event scoped to a single recipient connection
// (the connecting consumer for the connect built-in, RS.EVT.24). Delivery is
// narrow: the common match is evaluated once, the connection match (if any)
// against the single candidate, and a match delivers to that candidate alone.
func (b *eventBus) fireTargeted(name string, payload map[string]any, firingSchema string, recipient ConsumerInfo) {
	if b == nil || b.broker == nil {
		return
	}
	b.notifyEventFired(name, payload, firingSchema, false)
	subs, _ := b.broker.ResolveSubscribers(name, firingSchema)
	if len(subs) == 0 {
		return
	}
	for _, sub := range subs {
		b.delivery.deliverTargeted(sub, payload, recipient)
	}
}

// doneChannel returns the bus shutdown signal so callers that schedule work on
// their own goroutines (e.g. delayed management pushes) can cancel it when the
// bus shuts down.
func (b *eventBus) doneChannel() <-chan struct{} {
	if b == nil {
		ch := make(chan struct{})
		close(ch)
		return ch
	}
	return b.delivery.doneChannel()
}

// hasSubscribers reports whether any event-driven example could match an
// event identity within a schema scope (cheap gate for built-in firing).
func (b *eventBus) hasSubscribers(name, schema string) bool {
	return b.broker != nil && b.broker.HasSubscribers(name, schema)
}

// shutdown cancels all periodic interval jobs and cancels pending delayed
// emissions (broker and delivery) so no delivery happens after shutdown.
func (b *eventBus) shutdown() {
	if b == nil {
		return
	}
	if b.scheduler != nil {
		b.scheduler.Shutdown()
	}
	b.delivery.shutdown()
	b.broker.Stop()
}

// registerEventSubscriptions scans AsyncAPI schemas, classifies each message
// example by trigger kind (event-driven via {$event.*} match, periodic via
// x-mock-interval, or reply), and registers event-driven subscriptions keyed by
// identity + schema. A legacy x-send-events key, if present, is silently
// ignored. Load errors (mixed match contexts, dual triggers) abort schema setup
// (RS.EXT.20, RS.EXT.28).
func (b *eventBus) registerEventSubscriptions(schemas []SchemaInfo) error {
	if b == nil || b.broker == nil {
		return nil
	}
	for _, schema := range schemas {
		if schema.Kind != loader.KindAsyncAPI || schema.Async == nil {
			continue
		}
		if err := b.registerSchema(schema.Prefix, schema.Async); err != nil {
			return err
		}
	}
	return nil
}

// registerSchema classifies and registers every event-driven example of one
// AsyncAPI schema, and schedules its periodically driven examples. Classifying
// is two-phase so a late classification error aborts the whole schema without
// leaking already-started interval jobs: every example is validated first, and
// only when all pass are subscriptions and scheduler jobs committed (design
// D4, RS.EXT.20/22/28).
func (b *eventBus) registerSchema(prefix string, doc *asyncapi.Document) error {
	var subs []eventbus.ChannelSubscription
	var periodic []periodicRegistration
	for _, ch := range doc.Channels {
		address := asyncAddressWithPrefix(prefix, ch.Address)
		for _, msg := range ch.Messages {
			for _, ex := range msg.Examples {
				if err := b.classifyMessageExample(ch.ID, msg.Name, address, prefix, ex, &subs, &periodic); err != nil {
					return err
				}
			}
		}
	}
	// Commit phase: nothing above has side effects, so a classification error
	// from any example leaves the eventBus untouched.
	b.broker.AddSubscriptions(prefix, subs)
	for _, p := range periodic {
		if _, err := b.registerPeriodic(p.address, p.prefix, p.exampleID, p.spec, p.interval, p.delay, p.hasDelay); err != nil {
			return err
		}
	}
	return nil
}

// classifyMessageExample classifies one spec example into an event
// subscription, a periodic registration, or nothing (a plain reply), appending
// to the commit-stage accumulators. Classification is driven purely by the
// example's x-mock-match/x-mock-interval trigger extensions; a legacy
// x-send-events key, if present, is silently ignored (RS.EVT.18 removed).
func (b *eventBus) classifyMessageExample(channelID, msgName, address, prefix string, ex *asyncapi.Example, subs *[]eventbus.ChannelSubscription, periodic *[]periodicRegistration) error {
	if ex == nil {
		return nil
	}
	spec := &loader.MessageExampleSpec{
		Name:       ex.Name,
		Headers:    ex.Headers,
		Payload:    ex.Payload,
		Extensions: ex.Extensions,
	}
	trig, err := extensions.ClassifyTrigger(&MessageExampleView{spec: spec})
	if err != nil {
		return fmt.Errorf("channel %q example %q: %w", channelID, ex.Name, err)
	}
	switch trig.Kind {
	case extensions.TriggerEvent:
		*subs = append(*subs, eventbus.ChannelSubscription{
			Address:  address,
			Event:    trig.Identity,
			Delay:    trig.Delay,
			HasDelay: trig.HasDelay,
			Messages: []*eventbus.MessageDeliverable{{
				Spec:   &loader.MessageSpec{Name: msgName, Examples: []*loader.MessageExampleSpec{spec}},
				Prefix: prefix,
			}},
		})
	case extensions.TriggerPeriodic:
		*periodic = append(*periodic, periodicRegistration{
			address: address, prefix: prefix, exampleID: ex.Name, spec: spec, interval: trig.Interval,
			delay: trig.Delay, hasDelay: trig.HasDelay,
		})
	case extensions.TriggerReply:
		// Reply examples are served by the channel's normal reply path;
		// nothing to register here. {$connection.*} resolves on WS/SignalR
		// reply paths (HTTP targets reject it at registration), so only emit
		// a protocol-neutral note in verbose mode.
		if b.verbose && extensions.MatchReferencesConnection(trig.Match) {
			slog.Warn("reply example references {$connection.*}; connection context resolves only on WS/SignalR reply paths",
				"channel", channelID, "example", ex.Name)
		}
	}
	return nil
}

// periodicRegistration is a validated periodically driven example awaiting
// scheduler registration after the classification pass of registerSchema.
type periodicRegistration struct {
	address   string
	prefix    string
	exampleID string
	spec      *loader.MessageExampleSpec
	interval  int
	delay     int
	hasDelay  bool
}

// registerRuntimeExample registers a dynamically added async example (POST
// /_mock/examples with match or interval, RS.MAPI.24-26). Event-driven
// examples subscribe by identity; periodic examples schedule a delivery job.
// It returns the example trigger kind (TriggerEvent or TriggerPeriodic) and
// the scheduler job id ("" when none).
func (b *eventBus) registerRuntimeExample(id, address, prefix string, spec *loader.MessageExampleSpec) (extensions.TriggerKind, string, error) {
	if b == nil || b.broker == nil {
		return 0, "", fmt.Errorf("event broker not initialized")
	}
	trig, err := extensions.ClassifyTrigger(&MessageExampleView{spec: spec})
	if err != nil {
		return 0, "", err
	}
	switch trig.Kind {
	case extensions.TriggerEvent:
		b.broker.AddSubscriptions(prefix, []eventbus.ChannelSubscription{{
			Address:  address,
			Event:    trig.Identity,
			Delay:    trig.Delay,
			HasDelay: trig.HasDelay,
			Messages: []*eventbus.MessageDeliverable{{
				Spec:   &loader.MessageSpec{Name: "runtime-" + id, Examples: []*loader.MessageExampleSpec{spec}},
				Prefix: prefix,
			}},
		}})
		return extensions.TriggerEvent, "", nil
	case extensions.TriggerPeriodic:
		if _, err := b.registerPeriodic(address, prefix, id, spec, trig.Interval, trig.Delay, trig.HasDelay); err != nil {
			return 0, "", err
		}
		return extensions.TriggerPeriodic, fmt.Sprintf("interval-%s-%s-%s", prefix, address, id), nil
	default:
		return 0, "", fmt.Errorf("unsupported runtime trigger: async examples require an {$event.*} match or an interval")
	}
}

// removeEventSubscription unregisters a runtime event-driven subscription by
// its example id (deliverable spec name "runtime-<id>").
func (b *eventBus) removeEventSubscription(prefix, id string) {
	if b == nil || b.broker == nil {
		return
	}
	b.broker.RemoveRuntimeExample(prefix, id)
}

// registerPeriodic schedules a scheduler job delivering a periodically driven
// example at its cadence, notifying management observers (RS.AMG.27). The job
// id is scoped by prefix, address and example identity so distinct examples
// never collide.
func (b *eventBus) registerPeriodic(address, prefix, exampleID string, spec *loader.MessageExampleSpec, interval, delay int, hasDelay bool) (string, error) {
	if interval <= 0 {
		return "", fmt.Errorf("x-mock-interval must be a positive integer")
	}
	jobID := fmt.Sprintf("interval-%s-%s-%s", prefix, address, exampleID)
	opID := "event:interval:" + address
	job := b.scheduler.Add(&eventbus.ScheduledJob{
		ID:        jobID,
		Interval:  time.Duration(interval) * time.Millisecond,
		ExampleID: exampleID,
		Channel:   address,
		Deliver: func() {
			b.delivery.deliverPeriodic(address, prefix, spec, opID, delay, hasDelay)
		},
	})
	go b.scheduler.Run(job)
	if b.observer != nil {
		env := manageEnvelope{Type: "schedule"}
		env.Schedule = &manageScheduleEnvelope{Action: "started", ExampleID: exampleID, Channel: address, Interval: interval}
		b.observer(env)
	}
	return jobID, nil
}

// removeIntervalJob cancels a runtime interval job by its scheduler id,
// emitting a stopped envelope carrying the same identity as the started one.
func (b *eventBus) removeIntervalJob(jobID string) {
	if b == nil || b.scheduler == nil || jobID == "" {
		return
	}
	job, cancelled := b.scheduler.Cancel(jobID)
	if cancelled && b.observer != nil {
		env := manageEnvelope{Type: "schedule"}
		env.Schedule = &manageScheduleEnvelope{
			Action:    "stopped",
			ExampleID: cmp.Or(job.ExampleID, jobID),
			Channel:   job.Channel,
			Interval:  int(job.Interval.Milliseconds()),
		}
		b.observer(env)
	}
}

// deliver renders the subscribed message with the event payload and emits it
// to the channel's consumers, narrowing to per-connection recipients when the
// example's match references {$connection.*} (design D6, RS.EXT.24-25). An
// example-level x-mock-delay schedules the emission that far after the fire
// (RS.EXT.23).
