package services

import (
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

// notYet is how long a test waits before concluding that something has not
// happened. It is only ever used for a negative assertion, never to wait for
// something to happen: every positive assertion below synchronises on a
// channel.
const notYet = 100 * time.Millisecond

// loop runs the shape every background task in this package has: claim the
// task, work until told to stop, and record that it has left.

// taskRunning reports whether a loop has begun and not yet returned, which is
// what the done channel records.
func taskRunning(task *backgroundTask) bool {
	if !task.started.Load() {
		return false
	}
	select {
	case <-task.done:
		return false
	default:
		return true
	}
}

func loop(task *backgroundTask, inPass chan<- struct{}, release <-chan struct{}, left *atomic.Bool) {
	if !task.begin() {
		return
	}
	defer task.finish()

	close(inPass)
	<-task.stopping()
	// The pass this loop was in when it was told to stop. A watcher is
	// fetching from the data source and writing to the database here.
	<-release
	left.Store(true)
}

// TestBackgroundTaskHaltWaitsForTheCurrentPass is the point of this type. The
// three loops that use it used to signal and return, so the process closed the
// database while a pass was still writing to it.
func TestBackgroundTaskHaltWaitsForTheCurrentPass(t *testing.T) {
	task := newBackgroundTask()
	inPass := make(chan struct{})
	release := make(chan struct{})
	var left atomic.Bool

	go loop(task, inPass, release, &left)
	<-inPass

	halted := make(chan struct{})
	go func() {
		task.halt("test")
		close(halted)
	}()

	select {
	case <-halted:
		t.Fatal("halt returned while the loop was still in its pass")
	case <-time.After(notYet):
	}

	close(release)

	select {
	case <-halted:
	case <-time.After(30 * time.Second):
		t.Fatal("halt did not return after the loop left")
	}

	if !left.Load() {
		t.Error("halt returned before the loop had left")
	}
	if taskRunning(task) {
		t.Error("the task still reports itself as running")
	}
}

// TestBackgroundTaskHaltTimesOut covers a loop that does not come back. halt
// must return anyway: a shutdown that waits forever is worse than one that
// reports what it gave up on.
func TestBackgroundTaskHaltTimesOut(t *testing.T) {
	task := newBackgroundTask()
	task.stopWait = notYet

	inPass := make(chan struct{})
	never := make(chan struct{})
	var left atomic.Bool

	go loop(task, inPass, never, &left)
	<-inPass

	start := time.Now()
	task.halt("test")
	waited := time.Since(start)

	if waited < notYet {
		t.Errorf("halt waited %v, less than the timeout of %v", waited, notYet)
	}
	if left.Load() {
		t.Error("the loop reported leaving, so this did not cover the timeout")
	}

	close(never)
}

// TestBackgroundTaskHaltIsSafeConcurrently covers the panic the watchers could
// hit: each tested a flag and then closed its channel, so two stops at once
// could close the same channel twice.
func TestBackgroundTaskHaltIsSafeConcurrently(t *testing.T) {
	task := newBackgroundTask()
	inPass := make(chan struct{})
	release := make(chan struct{})
	var left atomic.Bool

	go loop(task, inPass, release, &left)
	<-inPass
	close(release)

	var wg sync.WaitGroup
	for range 8 {
		wg.Add(1)
		go func() {
			defer wg.Done()
			task.halt("test")
		}()
	}
	wg.Wait()

	if !left.Load() {
		t.Error("the loop did not leave")
	}
}

// TestBackgroundTaskHaltWithoutABegin covers stopping something that never
// started, which is what happens when a watcher could not be constructed.
func TestBackgroundTaskHaltWithoutABegin(t *testing.T) {
	task := newBackgroundTask()
	task.stopWait = 30 * time.Second

	done := make(chan struct{})
	go func() {
		task.halt("test")
		close(done)
	}()

	select {
	case <-done:
	case <-time.After(notYet):
		t.Fatal("halt waited for a loop that was never begun")
	}
}

func TestBackgroundTaskBeginsOnce(t *testing.T) {
	task := newBackgroundTask()

	if !task.begin() {
		t.Fatal("the first begin was refused")
	}
	if task.begin() {
		t.Error("a second begin was allowed, so two loops would run over one database")
	}

	task.finish()

	if task.begin() {
		t.Error("begin was allowed after the task finished; a stopped task stays stopped")
	}
	if taskRunning(task) {
		t.Error("a finished task reports itself as running")
	}
}

func TestBackgroundTaskFinishIsIdempotent(t *testing.T) {
	task := newBackgroundTask()
	task.begin()
	task.finish()
	task.finish()
}
