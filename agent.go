package main

import (
	"context"
	"errors"
	"fmt"
	"log"
	"os"
	"sync"
	"syscall"
	"time"
)

type job struct {
	target
	interval time.Duration
	next     time.Time
	running  bool
}

type result struct {
	index   int
	changed bool
	err     error
}

func (c *client) reconcile(ctx context.Context, t target, catalog []release, once bool) (bool, error) {
	r, err := resolve(catalog, t.name, t.version)
	if err != nil {
		return false, err
	}
	changed, err := c.apply(ctx, t, r)
	if err != nil {
		return false, err
	}
	if changed {
		log.Printf("%s@%s installata", r.Name, r.Version)
	} else if once && t.pending == "" {
		log.Printf("%s@%s già presente", r.Name, r.Version)
	}
	if t.pending != "" {
		err = t.activate(ctx, r, changed)
	}
	return changed, err
}

// One catalog request serves all jobs due at the same time. Only this loop
// changes the schedule. Workers receive a copy of their target and never overlap
// another update of the same component.
func (c *client) watch(ctx context.Context, jobs []job, once bool) error {
	done := make(chan result, len(jobs))
	var workers sync.WaitGroup
	defer workers.Wait()
	remaining := len(jobs)
	var failures []error
	for {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		now := time.Now()
		var next time.Time
		var due []int
		for i, j := range jobs {
			if j.running {
				continue
			}
			if !j.next.After(now) {
				due = append(due, i)
			} else if next.IsZero() || j.next.Before(next) {
				next = j.next
			}
		}

		if len(due) > 0 {
			catalog, err := c.list(ctx)
			started := time.Now()
			for _, i := range due {
				jobs[i].next = started.Add(jobs[i].interval)
			}
			if err != nil {
				if once || ctx.Err() != nil {
					return err
				}
				log.Printf("catalogo: %v", err)

				continue
			}
			for _, i := range due {
				jobs[i].running = true
				t := jobs[i].target
				workers.Add(1)
				go func() {
					defer workers.Done()
					changed, err := c.reconcile(ctx, t, catalog, once)
					done <- result{index: i, changed: changed, err: err}
				}()
			}
		}

		var timer <-chan time.Time
		if !next.IsZero() {
			timer = time.After(time.Until(next))
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-timer:
			continue
		case res := <-done:
			j := &jobs[res.index]
			if res.err != nil {
				if once {
					failures = append(failures, fmt.Errorf("%s: %w", j.name, res.err))
				} else if ctx.Err() == nil {
					log.Printf("%s: %v, riprovo tra %s", j.name, res.err, j.interval)
				}
			}
			if once {
				remaining--
				if remaining == 0 {
					return errors.Join(failures...)
				}
				continue
			}
			if res.changed && res.err == nil && j.command == "self-update" {
				workers.Wait()
				if err := ctx.Err(); err != nil {
					return err
				}
				return syscall.Exec(j.out, os.Args, os.Environ())
			}
			j.running = false
			if !j.next.After(time.Now()) {
				j.next = time.Now().Add(j.interval)
			}
		}
	}
}
