package username_sniper

import (
	"bufio"
	"context"
	"os"
	"sort"
	"sync"
	"sync/atomic"
	"time"
)

type liveProxy struct {
	url         string
	latency     time.Duration
	rateLimited bool
}

type ProxyCheckSnapshot struct {
	Total       int64 `json:"total"`
	Done        int64 `json:"done"`
	Live        int64 `json:"live"`
	RateLimited int64 `json:"rateLimited"`
	Dead        int64 `json:"dead"`
	ElapsedMs   int64 `json:"elapsedMs"`
}

type ProxyChecker struct {
	cfg     *Config
	input   string
	output  string
	started time.Time

	total, done, live, rl, dead atomic.Int64

	mu    sync.Mutex
	found []liveProxy
}

func NewProxyChecker(cfg *Config, input, output string) *ProxyChecker {
	return &ProxyChecker{cfg: cfg, input: input, output: output, started: time.Now()}
}

func (c *ProxyChecker) Run(ctx context.Context) error {
	lines, err := LoadProxyLines(c.input)
	if err != nil {
		return err
	}
	c.total.Store(int64(len(lines)))
	c.started = time.Now()

	f, err := os.Create(c.output)
	if err != nil {
		return err
	}
	w := bufio.NewWriter(f)
	liveCh := make(chan liveProxy, 1024)
	writerDone := make(chan struct{})
	go func() {
		defer close(writerDone)
		t := time.NewTicker(time.Second)
		defer t.Stop()
		for {
			select {
			case lp, ok := <-liveCh:
				if !ok {
					return
				}
				_, _ = w.WriteString(lp.url + "\n")
			case <-t.C:
				_ = w.Flush()
			}
		}
	}()

	jobs := make(chan string, 4096)
	timeout := time.Duration(c.cfg.ProxyCheck.TimeoutMs) * time.Millisecond
	endpoint := c.cfg.Endpoints[0]
	var wg sync.WaitGroup
	workers := min(c.cfg.ProxyCheck.Concurrency, max(1, len(lines)))
	for i := 0; i < workers; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			for line := range jobs {
				if ctx.Err() != nil {
					continue
				}
				c.checkOne(ctx, line, endpoint, timeout, liveCh)
			}
		}()
	}

feed:
	for _, l := range lines {
		select {
		case jobs <- l:
		case <-ctx.Done():
			break feed
		}
	}
	close(jobs)
	wg.Wait()
	close(liveCh)
	<-writerDone
	_ = w.Flush()
	f.Close()
	return c.writeSorted()
}

func (c *ProxyChecker) checkOne(ctx context.Context, line, endpoint string, timeout time.Duration, liveCh chan<- liveProxy) {
	px := newProxy(line)
	res := checkUsername(ctx, px, endpoint, randomName(8), timeout)
	px.mu.Lock()
	px.closeConnsLocked()
	px.mu.Unlock()
	if ctx.Err() != nil {
		return
	}
	c.done.Add(1)

	lp := liveProxy{url: line, latency: res.Latency}
	switch res.Status {
	case stAvailable, stTaken, stInvalid:
		c.live.Add(1)
	case stRateLimit:
		c.rl.Add(1)
		if !c.cfg.ProxyCheck.KeepRateLimited {
			return
		}
		lp.rateLimited = true
	default:
		c.dead.Add(1)
		return
	}
	c.mu.Lock()
	c.found = append(c.found, lp)
	c.mu.Unlock()
	liveCh <- lp
}

func (c *ProxyChecker) writeSorted() error {
	c.mu.Lock()
	items := append([]liveProxy(nil), c.found...)
	c.mu.Unlock()

	sort.Slice(items, func(i, j int) bool {
		if items[i].rateLimited != items[j].rateLimited {
			return !items[i].rateLimited
		}
		return items[i].latency < items[j].latency
	})

	f, err := os.Create(c.output)
	if err != nil {
		return err
	}
	defer f.Close()
	w := bufio.NewWriter(f)
	for _, lp := range items {
		_, _ = w.WriteString(lp.url + "\n")
	}
	return w.Flush()
}

func (c *ProxyChecker) Snapshot() ProxyCheckSnapshot {
	return ProxyCheckSnapshot{
		Total:       c.total.Load(),
		Done:        c.done.Load(),
		Live:        c.live.Load(),
		RateLimited: c.rl.Load(),
		Dead:        c.dead.Load(),
		ElapsedMs:   time.Since(c.started).Milliseconds(),
	}
}
