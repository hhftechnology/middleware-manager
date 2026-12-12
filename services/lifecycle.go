package services

import (
	"log/slog"
	"sync"
	"sync/atomic"
	"time"
)

// taskStopTimeout bounds how long Stop waits for a loop to leave its current
// pass. A pass is one fetch from the data source and the database writes that
// follow it, so a few seconds is normal and a minute is not. Waiting at all is
// the point: the database is closed when the process stops, and a loop still
// inside a pass would be writing to it.
const taskStopTimeout = 20 * time.Second

// backgroundTask is the lifecycle shared by this service's background loops:
// the resource watcher, the service watcher and the file generator.
//
// It exists because each of them had its own copy and they had drifted. One
// guarded its state with a mutex and the others with an atomic, one tested a
// flag and then set it, so two concurrent stops could close the same channel
// twice and panic, and none of them waited for the loop to actually leave its
// current pass: Stop signalled and returned, so the process could close the
// database while a pass was still writing to it.
//
// A task runs once. Once stopped it stays stopped, because a restarted loop
// would need a second set of channels and nothing in this service restarts
// one; begin reports that a second Start is a no-op rather than running a
// second copy of the loop over the same database.
type backgroundTask struct {
	// started is set by the first begin and never cleared: it says there is a
	// loop whose exit Stop has to wait for.
	started atomic.Bool
	// running is true from begin until the loop returns, which is what an
	// observer and the tests ask about.
	running  atomic.Bool
	stop     chan struct{}
	done     chan struct{}
	stopOnce sync.Once
	doneOnce sync.Once
	// stopWait is how long halt waits. It is a field only so a test can set
	// it: nothing in the service changes it.
	stopWait time.Duration
}

// newBackgroundTask returns a task that has not run.
func newBackgroundTask() *backgroundTask {
	return &backgroundTask{
		stop:     make(chan struct{}),
		done:     make(chan struct{}),
		stopWait: taskStopTimeout,
	}
}

// begin claims the task for one loop. It returns false when the task has
// already been begun, in which case the caller must not run its loop.
func (t *backgroundTask) begin() bool {
	if !t.started.CompareAndSwap(false, true) {
		return false
	}
	t.running.Store(true)
	return true
}

// finish records that the loop has returned. A loop defers it, so it runs on
// every exit path, including the ones that give up before the first pass.
func (t *backgroundTask) finish() {
	t.running.Store(false)
	t.doneOnce.Do(func() { close(t.done) })
}

// stopping is the channel a loop selects on to learn it should return.
func (t *backgroundTask) stopping() <-chan struct{} {
	return t.stop
}

// isRunning reports whether the loop is between begin and its return.
func (t *backgroundTask) isRunning() bool {
	return t.running.Load()
}

// halt asks the loop to return and waits for it. It is safe to call more than
// once and from more than one goroutine, and it returns at once for a task
// that was never begun.
//
// name identifies the task in the one line this can log, which is the case
// worth seeing: a loop that did not come back inside the timeout, which means
// the process is about to close a database that something may still be using.
func (t *backgroundTask) halt(name string) {
	t.stopOnce.Do(func() { close(t.stop) })

	if !t.started.Load() {
		return
	}

	select {
	case <-t.done:
	case <-time.After(t.stopWait):
		slog.Warn("a background task did not stop in time",
			slog.String("task", name),
			slog.Duration("waited", t.stopWait),
		)
	}
}
