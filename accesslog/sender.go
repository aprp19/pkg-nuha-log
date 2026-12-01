package accesslog

import (
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/rs/zerolog/log"
)

const (
	defaultIngestPath      = "/api/logs"
	defaultIngestKeyHeader = "X-Ingest-Key"
	defaultQueueSize       = 1000
	defaultWorkers         = 4
	defaultSendTimeout     = 5 * time.Second
	defaultMaxRetries      = 3
	defaultRetryBackoff    = 500 * time.Millisecond
	maxRetryBackoff        = 30 * time.Second
)

var (
	// ErrQueueFull is reported when an event is dropped because the queue is full.
	ErrQueueFull = errors.New("accesslog: send queue full, event dropped")
	// ErrClientClosed is reported for events produced after Shutdown.
	ErrClientClosed = errors.New("accesslog: client is shut down, event dropped")
)

// Sender delivers events. Implementations must be safe for concurrent use and
// should return when ctx ends. Failed sends are retried unless the error is
// marked with Permanent.
type Sender interface {
	Send(ctx context.Context, event AccessLogEvent) error
}

type permanentError struct{ err error }

func (e permanentError) Error() string { return e.err.Error() }
func (e permanentError) Unwrap() error { return e.err }

// Permanent marks a delivery error that retrying cannot fix.
func Permanent(err error) error {
	if err == nil {
		return nil
	}
	return permanentError{err: err}
}

func isPermanent(err error) bool {
	var target permanentError
	return errors.As(err, &target)
}

// HTTPSender posts events as JSON. It is the default Sender.
type HTTPSender struct {
	// URL is the full ingestion endpoint.
	URL string
	// APIKey is sent in APIKeyHeader (default X-Ingest-Key) when set.
	APIKey       string
	APIKeyHeader string
	// Headers are added to every request.
	Headers map[string]string
	// Client defaults to http.DefaultClient.
	Client *http.Client
}

// Send posts one event and reports any non-2xx response as an error. Client
// errors other than 408 and 429 are permanent.
func (s *HTTPSender) Send(ctx context.Context, event AccessLogEvent) error {
	payload, err := jsonMarshal(event)
	if err != nil {
		return Permanent(err)
	}

	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.URL, bytes.NewReader(payload))
	if err != nil {
		return Permanent(err)
	}
	req.Header.Set("Content-Type", "application/json")
	for key, value := range s.Headers {
		req.Header.Set(key, value)
	}
	if s.APIKey != "" {
		header := s.APIKeyHeader
		if header == "" {
			header = defaultIngestKeyHeader
		}
		req.Header.Set(header, s.APIKey)
	}

	client := s.Client
	if client == nil {
		client = http.DefaultClient
	}
	resp, err := client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()
	// Drain so the connection can be reused.
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 64<<10))

	if resp.StatusCode < 300 {
		return nil
	}
	err = fmt.Errorf("accesslog: ingest returned status %d", resp.StatusCode)
	retryable := resp.StatusCode >= 500 ||
		resp.StatusCode == http.StatusRequestTimeout ||
		resp.StatusCode == http.StatusTooManyRequests
	if !retryable {
		return Permanent(err)
	}
	return err
}

func ingestEndpoint(baseURL, path string) string {
	if path == "" {
		path = defaultIngestPath
	}
	return strings.TrimRight(baseURL, "/") + "/" + strings.TrimLeft(path, "/")
}

type dispatcherConfig struct {
	queueSize    int
	workers      int
	timeout      time.Duration
	maxRetries   int
	retryBackoff time.Duration
	onError      func(error, AccessLogEvent)
}

// dispatcher sends events from a bounded queue using a fixed set of workers.
type dispatcher struct {
	sender Sender
	cfg    dispatcherConfig

	// ctx is cancelled when Shutdown runs out of time.
	ctx    context.Context
	cancel context.CancelFunc

	start   sync.Once
	mu      sync.RWMutex
	closed  bool
	closing chan struct{}
	queue   chan AccessLogEvent
	done    sync.WaitGroup
	dropped atomic.Uint64
}

func newDispatcher(sender Sender, cfg dispatcherConfig) *dispatcher {
	if cfg.queueSize <= 0 {
		cfg.queueSize = defaultQueueSize
	}
	if cfg.workers <= 0 {
		cfg.workers = defaultWorkers
	}
	if cfg.timeout <= 0 {
		cfg.timeout = defaultSendTimeout
	}
	switch {
	case cfg.maxRetries == 0:
		cfg.maxRetries = defaultMaxRetries
	case cfg.maxRetries < 0:
		cfg.maxRetries = 0
	}
	if cfg.retryBackoff <= 0 {
		cfg.retryBackoff = defaultRetryBackoff
	}
	ctx, cancel := context.WithCancel(context.Background())
	return &dispatcher{
		sender:  sender,
		cfg:     cfg,
		ctx:     ctx,
		cancel:  cancel,
		closing: make(chan struct{}),
		queue:   make(chan AccessLogEvent, cfg.queueSize),
	}
}

// enqueue never blocks the request that produced the event.
func (d *dispatcher) enqueue(event AccessLogEvent) {
	d.mu.RLock()
	closed, queued := d.closed, false
	if !closed {
		d.start.Do(func() {
			d.done.Add(d.cfg.workers)
			for i := 0; i < d.cfg.workers; i++ {
				go d.work()
			}
		})
		select {
		case d.queue <- event:
			queued = true
		default:
		}
	}
	d.mu.RUnlock()

	// Report outside the lock so OnError cannot deadlock Shutdown.
	switch {
	case closed:
		d.report(ErrClientClosed, event)
	case !queued:
		d.report(ErrQueueFull, event)
	}
}

func (d *dispatcher) work() {
	defer d.done.Done()
	for event := range d.queue {
		d.deliver(event)
	}
}

// deliver sends one event, retrying with exponential backoff. During shutdown
// each remaining event gets one attempt and no backoff.
func (d *dispatcher) deliver(event AccessLogEvent) {
	backoff := d.cfg.retryBackoff
	for attempt := 0; ; attempt++ {
		err := d.attempt(event)
		if err == nil {
			return
		}
		if isPermanent(err) || attempt >= d.cfg.maxRetries {
			d.report(err, event)
			return
		}

		timer := time.NewTimer(backoff)
		select {
		case <-timer.C:
		case <-d.closing:
			timer.Stop()
			d.report(err, event)
			return
		}
		backoff = min(backoff*2, maxRetryBackoff)
	}
}

func (d *dispatcher) attempt(event AccessLogEvent) (err error) {
	// A faulty custom Sender must not crash the application.
	defer func() {
		if r := recover(); r != nil {
			err = Permanent(fmt.Errorf("accesslog: sender panic: %v", r))
		}
	}()

	ctx, cancel := context.WithTimeout(d.ctx, d.cfg.timeout)
	defer cancel()
	return d.sender.Send(ctx, event)
}

func (d *dispatcher) report(err error, event AccessLogEvent) {
	if d.cfg.onError != nil {
		defer func() { _ = recover() }()
		d.cfg.onError(err, event)
		return
	}
	// Dropped events arrive in bursts, so only a sample is logged.
	if errors.Is(err, ErrQueueFull) && d.dropped.Add(1)%1000 != 1 {
		return
	}
	log.Error().Err(err).Str("service", event.Service).Str("path", event.Path).Msg("failed to send activity log")
}

func (d *dispatcher) shutdown(ctx context.Context) error {
	d.mu.Lock()
	if !d.closed {
		d.closed = true
		close(d.closing)
		close(d.queue)
	}
	d.mu.Unlock()

	finished := make(chan struct{})
	go func() {
		d.done.Wait()
		close(finished)
	}()

	select {
	case <-finished:
		return nil
	case <-ctx.Done():
		d.cancel()
		return ctx.Err()
	}
}
