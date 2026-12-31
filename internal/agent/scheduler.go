package agent

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"log"
	"net/http"
	"os"
	"os/exec"
	"reflect"
	"slices"
	"strings"
	"sync"
	"syscall"
	"time"

	"infrared/internal/protocol"
)

type job struct {
	Target
	interval  time.Duration
	next      time.Time
	running   bool
	requestID string
	recheck   bool
}

// Version-only edits can be applied by the scheduler without interrupting
// a download or advancing another component's deadline.
type watchEvent struct {
	request  protocol.ManualUpdate
	versions []job
	queued   string
}

type result struct {
	index   int
	version string
	changed bool
	err     error
}

func (c *Client) report(ctx context.Context, u protocol.UpdateReport, failure error) {
	if ctx.Err() != nil {
		return
	}
	if failure != nil {
		// Subprocess stderr can include credentials. Keep that in local logs.
		var exit *exec.ExitError
		if errors.As(failure, &exit) {
			failure = exit
		}
		message := []rune(strings.ReplaceAll(failure.Error(), c.token, "[token]"))
		u.Error = string(message[:min(256, len(message))])
	}
	data, err := json.Marshal(u)
	if err != nil {
		return
	}
	ctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/status", bytes.NewReader(data))
	if err != nil {
		return
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("Content-Type", "application/json")
	resp, err := c.HTTP.Do(req)
	if err != nil {
		if !errors.Is(err, context.Canceled) {
			log.Printf("invio stato: %v", err)
		}
		return
	}
	resp.Body.Close()
	if resp.StatusCode != http.StatusNoContent {
		log.Printf("invio stato: %s", resp.Status)
	}
}

func (c *Client) reconcile(ctx context.Context, t Target, catalog []protocol.Release, once bool, requestID string) result {
	u := protocol.UpdateReport{Name: t.Name, Kind: t.Command, Version: t.version, Stage: "resolve", RequestID: requestID}
	r, err := protocol.Resolve(catalog, t.Name, t.version)
	if err != nil {
		c.report(ctx, u, err)
		return result{err: err}
	}
	u.Version = r.Version
	changed, err := c.Apply(ctx, t, r)
	if err != nil {
		u.Stage = "install"
		c.report(ctx, u, err)
		return result{err: err}
	}
	if changed {
		log.Printf("%s@%s installata", r.Name, r.Version)
	} else if once && t.pending == "" {
		log.Printf("%s@%s già presente", r.Name, r.Version)
	}
	if !changed && t.composeFile != "" {
		changed, err = t.composeChanged(r, requestID != "")
	}
	if err == nil && t.pending != "" {
		err = t.activate(ctx, r, changed)
	}
	u.Stage = "ok"
	u.Changed = changed
	if err != nil {
		u.Stage = "activate"
	}
	c.report(ctx, u, err)
	return result{changed: changed, version: r.Version, err: err}
}

// One catalog request serves all jobs due at the same time. Only this loop
// changes the schedule. Workers receive a copy of their target and never overlap
// another update of the same component.
func (c *Client) watch(ctx context.Context, jobs []job, once bool, events <-chan watchEvent) error {
	ctx, cancelWorkers := context.WithCancel(ctx)
	done := make(chan result, len(jobs))
	var workers sync.WaitGroup
	defer workers.Wait()
	defer cancelWorkers()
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
			if j.recheck || j.requestID != "" || !j.next.After(now) {
				due = append(due, i)
			} else if next.IsZero() || j.next.Before(next) {
				next = j.next
			}
		}

		if len(due) > 0 {
			catalog, err := c.List(ctx)
			started := time.Now()
			for _, i := range due {
				jobs[i].recheck = false
				if !jobs[i].next.After(started) {
					jobs[i].next = started.Add(jobs[i].interval)
				}
			}
			if err != nil {
				// Bound the total reporting delay when the server is unreachable.
				reportCtx, cancel := context.WithTimeout(ctx, 3*time.Second)
				for _, i := range due {
					t := jobs[i].Target
					c.report(reportCtx, protocol.UpdateReport{Name: t.Name, Kind: t.Command, Version: t.version, Stage: "catalog", RequestID: jobs[i].requestID}, err)
					jobs[i].requestID = ""
				}
				cancel()
				if once || ctx.Err() != nil {
					return err
				}
				log.Printf("catalogo: %v", err)

				continue
			}
			for _, i := range due {
				jobs[i].running = true
				t := jobs[i].Target
				id := jobs[i].requestID
				jobs[i].requestID = ""
				workers.Add(1)
				go func() {
					defer workers.Done()
					res := c.reconcile(ctx, t, catalog, once, id)
					res.index = i
					done <- res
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
		case event := <-events:
			if event.versions != nil {
				for i, next := range event.versions {
					if jobs[i].version != next.version {
						jobs[i].version = next.version
						// A pending manual request will supply the report ID.
						jobs[i].recheck = next.Name != event.queued
					}
				}
				continue
			}
			request := event.request
			for i := range jobs {
				if jobs[i].Name == request.Component && jobs[i].Command != "self-update" {
					// When an automatic check is already running, follow it with
					// a fresh check instead of starting two overlapping installs.
					jobs[i].requestID = request.ID
					break
				}
			}
		case res := <-done:
			j := &jobs[res.index]
			if res.err != nil {
				if once {
					failures = append(failures, fmt.Errorf("%s: %w", j.Name, res.err))
				} else if ctx.Err() == nil {
					log.Printf("%s: %v, riprovo tra %s", j.Name, res.err, j.interval)
				}
			}
			if once {
				remaining--
				if remaining == 0 {
					return errors.Join(failures...)
				}
				continue
			}
			if res.changed && res.err == nil && j.Command == "self-update" {
				workers.Wait()
				if err := ctx.Err(); err != nil {
					return err
				}
				err := syscall.Exec(j.Out, os.Args, os.Environ())
				if err != nil {
					c.report(ctx, protocol.UpdateReport{Name: j.Name, Kind: j.Command, Version: res.version, Stage: "restart"}, err)
				}
				return err
			}
			j.running = false
			if !j.next.After(time.Now()) {
				j.next = time.Now().Add(j.interval)
			}
		}
	}
}

func (c *Client) FetchConfig(ctx context.Context, poll time.Duration) (Config, error) {
	ctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	var cfg Config
	body, err := c.Get(ctx, fmt.Sprintf("/v1/config?poll_ms=%d", max(1, poll.Milliseconds())))
	if err != nil {
		return cfg, err
	}
	defer body.Close()
	err = protocol.DecodeJSON(body, &cfg)
	return cfg, err
}

func sameTargets(a, b []job) bool {
	return slices.EqualFunc(a, b, func(x, y job) bool {
		x.version, y.version = "", ""
		return x.Target == y.Target && x.interval == y.interval
	})
}

func (c *Client) startWatch(ctx context.Context, jobs []job, events <-chan watchEvent) (context.CancelFunc, <-chan error) {
	run, cancel := context.WithCancel(ctx)
	done := make(chan error, 1)
	go func() { done <- c.watch(run, jobs, false, events) }()
	return cancel, done
}

func (c *Client) startListener(ctx context.Context, cfg Config, events chan<- watchEvent) (context.CancelFunc, <-chan string) {
	listen, cancel := context.WithCancel(ctx)
	reload := make(chan string)
	go c.listenUpdates(listen, cfg.Fingerprint(), events, reload)
	return cancel, reload
}

func (c *Client) RunAgent(ctx context.Context, poll time.Duration, once bool) error {
	registered := false
	var active *Config
	var targets []job
	var cancel, stopListener context.CancelFunc
	var done <-chan error
	var events chan watchEvent
	var reload <-chan string
	var queued string
	stop := func() {
		if stopListener != nil {
			stopListener()
			stopListener = nil
			reload = nil
		}
		if cancel != nil {
			cancel()
			<-done
			cancel = nil
			done = nil
		}
		active = nil
	}
	defer stop()
	for {
		// Generate the identity on the first run, even while offline.
		// Enrollment failure must not stop unrelated deployments.
		if !registered {
			if err := c.registerAgeKey(ctx); err != nil {
				if ctx.Err() == nil {
					log.Printf("registrazione age: %v", err)
				}
			} else {
				registered = true
			}
		}
		cfg, err := c.FetchConfig(ctx, poll)
		if ctx.Err() != nil {
			return ctx.Err()
		}
		if err == nil && (active == nil || queued != "" || !reflect.DeepEqual(*active, cfg)) {
			var jobs []job
			jobs, err = cfg.jobs(true)
			if err == nil {
				c.report(ctx, protocol.UpdateReport{Stage: "config"}, nil)
				if once {
					if len(jobs) == 0 {
						return nil
					}
					return c.watch(ctx, jobs, true, nil)
				}
				if active != nil && sameTargets(targets, jobs) {
					stopListener()
					select {
					case events <- watchEvent{versions: jobs, queued: queued}:
					case <-ctx.Done():
						return ctx.Err()
					case err := <-done:
						cancel()
						cancel = nil
						return err
					}
				} else {
					// Only structural changes require stopping and joining workers.
					stop()
					events = make(chan watchEvent)
					targets = slices.Clone(jobs)
					cancel, done = c.startWatch(ctx, jobs, events)
				}
				active = &cfg
				log.Printf("piano aggiornato: %d componenti", len(jobs))
				stopListener, reload = c.startListener(ctx, cfg, events)
			}
		}
		queued = ""
		if err != nil {
			stop()
			c.report(ctx, protocol.UpdateReport{Stage: "config"}, err)
			if once {
				return err
			}
			log.Printf("piano non disponibile: %v, riprovo tra %s", err, poll)
		}
		select {
		case <-ctx.Done():
			return ctx.Err()
		case err := <-done:
			cancel()
			cancel = nil
			return err
		case queued = <-reload:
		case <-time.After(poll):
		}
	}
}

// An outbound long poll is independent of both the plan refresh and the
// scheduled release checks. Failure of this optional path never stops them.
func (c *Client) listenUpdates(ctx context.Context, plan string, out chan<- watchEvent, reload chan<- string) {
	for ctx.Err() == nil {
		m, err := c.waitUpdate(ctx, plan)
		if ctx.Err() != nil {
			return
		}
		if errors.Is(err, protocol.ErrStale) {
			select {
			case <-ctx.Done():
			case reload <- m.Component:
			}
			return
		}
		if err != nil {
			log.Printf("aggiornamenti manuali: %v", err)
			select {
			case <-ctx.Done():
				return
			case <-time.After(5 * time.Second):
			}
			continue
		}
		if m.ID != "" {
			select {
			case <-ctx.Done():
				return
			case out <- watchEvent{request: m}:
			}
		}
	}
}

func (c *Client) waitUpdate(ctx context.Context, plan string) (protocol.ManualUpdate, error) {
	var m protocol.ManualUpdate
	ctx, cancel := context.WithTimeout(ctx, 35*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, c.base+"/v1/updates/next", nil)
	if err != nil {
		return m, err
	}
	req.Header.Set("Authorization", "Bearer "+c.token)
	req.Header.Set("X-Infrared-Plan", plan)
	resp, err := c.HTTP.Do(req)
	if err != nil {
		return m, err
	}
	defer resp.Body.Close()
	switch resp.StatusCode {
	case http.StatusNoContent:
		return m, nil
	case http.StatusConflict:
		m.Component = resp.Header.Get("X-Infrared-Component")
		return m, protocol.ErrStale
	case http.StatusOK:
		if err := protocol.DecodeJSON(resp.Body, &m); err != nil {
			return m, err
		}
		if !protocol.ValidDigest.MatchString(m.ID) || !protocol.ValidName.MatchString(m.Component) {
			return m, errors.New("richiesta di aggiornamento non valida")
		}
		return m, nil
	default:
		return m, fmt.Errorf("attesa aggiornamenti: %s", resp.Status)
	}
}

func (c *Client) Sync(ctx context.Context, t Target, interval time.Duration) error {
	return c.watch(ctx, []job{{Target: t, interval: interval}}, interval == 0, nil)
}
