package store

import (
	"context"
	"sync"

	"git.kuhree.com/kuhree.com/carbonctl/printer"
)

// Memory is a Store that forgets when the process ends: for tests and for
// running without a state directory.
type Memory struct {
	mutex   sync.Mutex
	records []Record
	closed  bool
}

func NewMemory() *Memory { return &Memory{} }

func (memory *Memory) Append(_ context.Context, events []printer.Event) ([]Record, error) {
	memory.mutex.Lock()
	defer memory.mutex.Unlock()
	if memory.closed {
		return nil, ErrClosed
	}
	added := number(events, int64(len(memory.records)))
	memory.records = append(memory.records, added...)
	return added, nil
}

func (memory *Memory) Records(_ context.Context, query Query) ([]Record, error) {
	memory.mutex.Lock()
	defer memory.mutex.Unlock()
	if memory.closed {
		return nil, ErrClosed
	}
	return Select(memory.records, query), nil
}

func (memory *Memory) Close() error {
	memory.mutex.Lock()
	defer memory.mutex.Unlock()
	memory.closed = true
	return nil
}
