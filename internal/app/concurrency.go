package app

import (
	"context"
	"sync"
)

// forEachBounded runs fn for every index in [0,n) with at most limit concurrent
// executions. It owns no shared state: fn writes into caller-provided per-index
// storage, which lets the caller flatten results in index order afterwards even
// though completion order is arbitrary.
func forEachBounded(ctx context.Context, n, limit int, fn func(index int)) {
	if n <= 0 {
		return
	}
	if limit < 1 {
		limit = 1
	}
	if limit > n {
		limit = n
	}
	jobs := make(chan int, n)
	for index := 0; index < n; index++ {
		jobs <- index
	}
	close(jobs)

	var workers sync.WaitGroup
	workers.Add(limit)
	for worker := 0; worker < limit; worker++ {
		go func() {
			defer workers.Done()
			for index := range jobs {
				if ctx.Err() != nil {
					return
				}
				fn(index)
			}
		}()
	}
	workers.Wait()
}

// validateCandidate runs the wired validator under the bounded validation
// semaphore. Singleflight serializes one profile, but distinct profiles (and the
// subscription path) would otherwise spawn one `mihomo -t` subprocess each and
// exhaust process/temp-file budget.
func (s *Service) validateCandidate(ctx context.Context, candidate Candidate) (ValidationResult, error) {
	if s.validateSem == nil {
		return s.Validator.Validate(ctx, candidate)
	}
	select {
	case s.validateSem <- struct{}{}:
	case <-ctx.Done():
		return ValidationResult{}, ctx.Err()
	}
	defer func() { <-s.validateSem }()
	return s.Validator.Validate(ctx, candidate)
}

// fetchConcurrency clamps the documented fetch_concurrency setting for the
// bounded per-generation source and ruleset pulls. Settings validation enforces
// 1..16; the clamp only protects generation from a corrupt stored value.
func fetchConcurrency(settings int) int {
	if settings < 1 {
		return 1
	}
	if settings > 16 {
		return 16
	}
	return settings
}
