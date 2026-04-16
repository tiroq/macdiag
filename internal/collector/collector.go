package collector

import (
	"context"
	"sync"
	"time"

	"github.com/tiroq/macdiag/internal/model"
	"github.com/tiroq/macdiag/internal/runner"
)

// Collector collects a system Sample.
type Collector interface {
	Collect(ctx context.Context) (*model.Sample, error)
}

// MultiCollector runs all sub-collectors concurrently.
type MultiCollector struct {
	run runner.Runner
}

// New creates a MultiCollector using the given runner.
func New(r runner.Runner) *MultiCollector {
	return &MultiCollector{run: r}
}

func (c *MultiCollector) Collect(ctx context.Context) (*model.Sample, error) {
	s := &model.Sample{Timestamp: time.Now()}

	host, hostErrs := collectHost(ctx, c.run)
	s.Host = host
	s.Errors = append(s.Errors, hostErrs...)

	var mu sync.Mutex
	var wg sync.WaitGroup
	errchan := make(chan model.CollectorError, 20)

	add := func(name string, fn func() error) {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if err := fn(); err != nil {
				errchan <- model.CollectorError{Collector: name, Message: err.Error()}
			}
		}()
	}

	add("cpu", func() error {
		cpu, err := collectCPU(ctx, c.run)
		mu.Lock()
		s.CPU = cpu
		mu.Unlock()
		return err
	})
	add("memory", func() error {
		mem, err := collectMemory(ctx, c.run)
		mu.Lock()
		s.Memory = mem
		mu.Unlock()
		return err
	})
	add("disk", func() error {
		disk, err := collectDisk(ctx, c.run)
		mu.Lock()
		s.Disk = disk
		mu.Unlock()
		return err
	})
	add("background", func() error {
		bg, err := collectBackground(ctx, c.run)
		mu.Lock()
		s.Background = bg
		mu.Unlock()
		return err
	})
	add("power", func() error {
		pwr, err := collectPower(ctx, c.run)
		mu.Lock()
		s.Power = pwr
		mu.Unlock()
		return err
	})
	add("thermal", func() error {
		th, err := collectThermal(ctx, c.run)
		mu.Lock()
		s.Thermal = th
		mu.Unlock()
		return err
	})
	add("processes", func() error {
		procs, err := collectProcesses(ctx, c.run)
		mu.Lock()
		s.Processes = procs
		mu.Unlock()
		return err
	})

	wg.Wait()
	close(errchan)
	for e := range errchan {
		s.Errors = append(s.Errors, e)
	}
	return s, nil
}
