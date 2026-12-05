package app

import "sync"

// flights implements per-key singleflight semantics: concurrent callers for the
// same key share one execution and its result. Documentation requires preview
// and refresh of one profile to merge into a single generation run.
type flights struct {
	mu    sync.Mutex
	calls map[string]*flightCall
}

type flightCall struct {
	done  chan struct{}
	value any
	err   error
}

func newFlights() *flights { return &flights{calls: map[string]*flightCall{}} }

// do runs fn once for the key while callers exist, then shares the outcome.
func (f *flights) do(key string, fn func() (any, error)) (any, error) {
	f.mu.Lock()
	if call, ok := f.calls[key]; ok {
		f.mu.Unlock()
		<-call.done
		return call.value, call.err
	}
	call := &flightCall{done: make(chan struct{})}
	f.calls[key] = call
	f.mu.Unlock()

	value, err := fn()

	f.mu.Lock()
	delete(f.calls, key)
	f.mu.Unlock()
	call.value, call.err = value, err
	close(call.done)
	return value, err
}
