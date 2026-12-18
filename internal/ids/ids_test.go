package ids

import (
	"strconv"
	"sync"
	"testing"
)

func TestNewTimestampIDIsUniqueAndIncreasingUnderConcurrency(t *testing.T) {
	const workers, perWorker = 8, 500
	results := make(chan string, workers*perWorker)
	var wg sync.WaitGroup
	for range workers {
		wg.Add(1)
		go func() {
			defer wg.Done()
			previous := int64(0)
			for range perWorker {
				id := NewTimestampID()
				value, err := strconv.ParseInt(id, 10, 64)
				if err != nil {
					t.Errorf("id %q is not numeric: %v", id, err)
					return
				}
				if value <= previous {
					t.Errorf("ids must increase within a goroutine: %d after %d", value, previous)
				}
				previous = value
				results <- id
			}
		}()
	}
	wg.Wait()
	close(results)
	seen := make(map[string]struct{}, workers*perWorker)
	for id := range results {
		if _, duplicate := seen[id]; duplicate {
			t.Fatalf("duplicate id %q", id)
		}
		seen[id] = struct{}{}
	}
}
