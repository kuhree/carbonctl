// Package session holds the one websocket to the printer: it connects and
// reconnects, sends requests, matches each reply to its request and hands
// every message the printer sends to a handler. It decides nothing about
// the printer; that is the printer package's work.
package session

import "time"

// Limits bounds everything the session waits for or holds.
type Limits struct {
	DialTimeout           time.Duration
	RequestTimeout        time.Duration
	HeartbeatInterval     time.Duration
	SilenceMaximum        time.Duration
	ReconnectDelayMinimum time.Duration
	ReconnectDelayMaximum time.Duration
	MessageMaximumBytes   int64
	PendingMaximum        int
}

var DefaultLimits = Limits{
	DialTimeout:           5 * time.Second,
	RequestTimeout:        10 * time.Second,
	HeartbeatInterval:     15 * time.Second,
	SilenceMaximum:        45 * time.Second,
	ReconnectDelayMinimum: 250 * time.Millisecond,
	ReconnectDelayMaximum: 10 * time.Second,
	MessageMaximumBytes:   4 << 20,
	PendingMaximum:        32,
}

// nextReconnectDelay doubles the delay up to the maximum.
func nextReconnectDelay(limits Limits, delay time.Duration) time.Duration {
	if delay < limits.ReconnectDelayMinimum {
		return limits.ReconnectDelayMinimum
	}
	if delay *= 2; delay > limits.ReconnectDelayMaximum {
		return limits.ReconnectDelayMaximum
	}
	return delay
}
