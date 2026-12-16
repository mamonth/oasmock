package server

import (
	"sync"
	"time"
)

// maxPendingReplyWrites is the default per-connection cap for pending reply
// writes on WebSocket and SignalR connections (design D5).
const maxPendingReplyWrites = 1024

// scheduledReply is one ordered reply write with its absolute due time.
type scheduledReply struct {
	due   time.Time
	write func()
}

// replyScheduler serializes all reply writes on a WebSocket or SignalR
// connection in match order. Each write carries an absolute due time (match
// time + delay); the worker still processes entries strictly FIFO so a later
// zero-delay reply cannot overtake an earlier delayed one. The read loop never
// blocks on the delay. Pending writes are bounded and cancelled on close or
// shutdown.
type replyScheduler struct {
	mu         sync.Mutex
	queue      []scheduledReply
	closed     bool
	done       chan struct{}
	wake       chan struct{}
	maxPending int
	onOverflow func()
}

// newReplyScheduler starts an ordered reply scheduler. A non-positive cap uses
// the default maxPendingReplyWrites. onOverflow (if set) is invoked once after
// the queue is cleared when an enqueue exceeds the cap.
func newReplyScheduler(maxPending int, onOverflow func()) *replyScheduler {
	if maxPending <= 0 {
		maxPending = maxPendingReplyWrites
	}
	s := &replyScheduler{
		done:       make(chan struct{}),
		wake:       make(chan struct{}, 1),
		maxPending: maxPending,
		onOverflow: onOverflow,
	}
	go s.run()
	return s
}

// submitAction enqueues a transport-neutral action (write or drop) in match
// order with the given delay in milliseconds.
func (s *replyScheduler) submitAction(delayMs int, action func()) bool {
	return s.submit(delayMs, action)
}

// submit enqueues write in match order with the given delay in milliseconds.
// It returns false when the scheduler is closed or the pending queue is full
// (overflow closes the connection via onOverflow and cancels pending writes).
func (s *replyScheduler) submit(delayMs int, write func()) bool {
	if s == nil || write == nil {
		return true
	}
	if delayMs < 0 {
		delayMs = 0
	}
	due := time.Now().Add(time.Duration(delayMs) * time.Millisecond)

	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return false
	}
	if len(s.queue) >= s.maxPending {
		s.closed = true
		s.queue = nil
		close(s.done)
		overflow := s.onOverflow
		s.mu.Unlock()
		if overflow != nil {
			overflow()
		}
		return false
	}
	s.queue = append(s.queue, scheduledReply{due: due, write: write})
	s.mu.Unlock()
	select {
	case s.wake <- struct{}{}:
	default:
	}
	return true
}

// close cancels all pending writes and stops the worker. It is idempotent.
func (s *replyScheduler) close() {
	if s == nil {
		return
	}
	s.mu.Lock()
	if s.closed {
		s.mu.Unlock()
		return
	}
	s.closed = true
	s.queue = nil
	close(s.done)
	s.mu.Unlock()
}

func (s *replyScheduler) run() {
	for {
		due, hasHead, closed := s.nextHead()
		if closed {
			return
		}
		if !hasHead {
			select {
			case <-s.done:
				return
			case <-s.wake:
			}
			continue
		}
		if wait := time.Until(due); wait > 0 && !s.waitOrDone(time.NewTimer(wait)) {
			return
		}
		write, closed := s.takeDue(time.Now())
		if closed {
			return
		}
		if write != nil {
			write()
		}
	}
}

// nextHead returns the due time of the queue head without removing it.
func (s *replyScheduler) nextHead() (due time.Time, hasHead, closed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return time.Time{}, false, true
	}
	if len(s.queue) == 0 {
		return time.Time{}, false, false
	}
	return s.queue[0].due, true, false
}

// waitOrDone waits for timer or scheduler close; it reports whether the timer
// fired (false means the scheduler closed).
func (s *replyScheduler) waitOrDone(timer *time.Timer) bool {
	defer timer.Stop()
	select {
	case <-s.done:
		return false
	case <-timer.C:
		return true
	}
}

// takeDue removes and returns the queue head when due. A nil write means the
// queue is empty or its head is not due yet; closed reports scheduler closure.
func (s *replyScheduler) takeDue(now time.Time) (write func(), closed bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.closed {
		return nil, true
	}
	if len(s.queue) == 0 || now.Before(s.queue[0].due) {
		return nil, false
	}
	write = s.queue[0].write
	s.queue = s.queue[1:]
	return write, false
}
