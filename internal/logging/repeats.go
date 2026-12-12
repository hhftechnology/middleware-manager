package logging

import (
	"log/slog"
	"sync"
)

// Changes decides the level of a report that a background task makes on
// every pass, such as what a poll fetched. Written each time, such a report
// buries everything else in the log while saying nothing new, so the first
// report for a key is written at its own level and a repeat of the same value
// drops to debug until the value changes.
//
// The zero value is ready to use and safe for concurrent use.
type Changes struct {
	mu   sync.Mutex
	last map[string]string
}

// Level returns level when value differs from the last value reported for
// key, and debug otherwise, and remembers value.
func (c *Changes) Level(key, value string, level slog.Level) slog.Level {
	c.mu.Lock()
	defer c.mu.Unlock()
	if previous, seen := c.last[key]; seen && previous == value {
		return slog.LevelDebug
	}
	if c.last == nil {
		c.last = map[string]string{}
	}
	c.last[key] = value
	return level
}

// Failures decides the level of a recurring task's failures. A failure is a
// warning the first time and whenever its error changes; while the same error
// repeats on every pass it is debug. The first success after a failure is
// reported once, at info, so the log shows when the task came back.
//
// The zero value is ready to use and safe for concurrent use.
type Failures struct {
	mu      sync.Mutex
	failing map[string]string
}

// Failed records that the task named key failed with err and returns the
// level to log it at.
func (f *Failures) Failed(key string, err error) slog.Level {
	f.mu.Lock()
	defer f.mu.Unlock()
	message := err.Error()
	if previous, failing := f.failing[key]; failing && previous == message {
		return slog.LevelDebug
	}
	if f.failing == nil {
		f.failing = map[string]string{}
	}
	f.failing[key] = message
	return slog.LevelWarn
}

// Succeeded records that the task named key succeeded. It returns info and
// true when the task had been failing, and debug and false otherwise.
func (f *Failures) Succeeded(key string) (slog.Level, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if _, failing := f.failing[key]; !failing {
		return slog.LevelDebug, false
	}
	delete(f.failing, key)
	return slog.LevelInfo, true
}

// Notices decides the level of the notices a recurring pass gives about what
// it read, such as a stored middleware it had to skip. A pass that builds the
// configuration runs every few seconds and finds the same problem each time,
// so a notice is written at its own level on the pass where it first appears
// or changes, and at debug while it repeats. A notice that stops and later
// comes back is new again. Call EndPass when a pass has finished.
//
// The zero value is ready to use and safe for concurrent use. A nil *Notices
// returns every notice at its own level.
type Notices struct {
	mu      sync.Mutex
	last    map[string]string
	current map[string]string
}

// Level records notice value under key for the current pass and returns
// level when the last finished pass gave no such notice, and debug when it
// gave the same one or this pass already did.
func (n *Notices) Level(key, value string, level slog.Level) slog.Level {
	if n == nil {
		return level
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	if previous, seen := n.current[key]; seen && previous == value {
		return slog.LevelDebug
	}
	if n.current == nil {
		n.current = map[string]string{}
	}
	n.current[key] = value
	if previous, seen := n.last[key]; seen && previous == value {
		return slog.LevelDebug
	}
	return level
}

// EndPass makes the notices of the pass that just finished the ones the next
// pass is compared with.
func (n *Notices) EndPass() {
	if n == nil {
		return
	}
	n.mu.Lock()
	defer n.mu.Unlock()
	n.last, n.current = n.current, nil
}
