package username_sniper

import (
	"bufio"
	"context"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"
)

const (
	maxRecentChecks = 18
	maxRecentHits   = 50
	maxLogLines     = 20
	maxErrSamples   = 30
)

type job struct {
	name    string
	attempt int
}

type queueState int

const (
	qGot queueState = iota
	qWait
	qDone
)

type jobQueue struct {
	mu       sync.Mutex
	names    []string
	idx      int
	retries  []job
	inflight int
	doneCh   chan struct{}
	doneOnce sync.Once
}

func newJobQueue(names []string) *jobQueue {
	q := &jobQueue{names: names, doneCh: make(chan struct{})}
	q.mu.Lock()
	q.checkDoneLocked()
	q.mu.Unlock()
	return q
}

func (q *jobQueue) checkDoneLocked() {
	if q.idx >= len(q.names) && len(q.retries) == 0 && q.inflight == 0 {
		q.doneOnce.Do(func() { close(q.doneCh) })
	}
}

func (q *jobQueue) take() (job, queueState) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if n := len(q.retries); n > 0 {
		j := q.retries[n-1]
		q.retries = q.retries[:n-1]
		q.inflight++
		return j, qGot
	}
	if q.idx < len(q.names) {
		j := job{name: q.names[q.idx]}
		q.names[q.idx] = ""
		q.idx++
		q.inflight++
		return j, qGot
	}
	if q.inflight > 0 {
		return job{}, qWait
	}
	return job{}, qDone
}

func (q *jobQueue) finish() {
	q.mu.Lock()
	q.inflight--
	q.checkDoneLocked()
	q.mu.Unlock()
}

func (q *jobQueue) requeue(j job) {
	q.mu.Lock()
	q.inflight--
	q.retries = append(q.retries, j)
	q.mu.Unlock()
}

func (q *jobQueue) remaining() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	return len(q.names) - q.idx + len(q.retries) + q.inflight
}

type outKind int

const (
	outChecked outKind = iota
	outHit
	outLog
)

type outLine struct {
	kind outKind
	text string
}

type outputs struct {
	ch   chan outLine
	done chan struct{}
}

func openOutputs(dir, mode, logPath, header string) (*outputs, error) {
	if err := os.MkdirAll(filepath.Join(dir, "logs"), 0o755); err != nil {
		return nil, err
	}
	open := func(p string, flag int) (*os.File, error) {
		return os.OpenFile(p, flag|os.O_CREATE|os.O_WRONLY, 0o644)
	}
	paths := []string{
		filepath.Join(dir, "checked.txt"),
		filepath.Join(dir, "available.txt"),
		filepath.Join(dir, "available_"+mode+".txt"),
	}
	files := make([]*os.File, 0, 4)
	for _, p := range paths {
		f, err := open(p, os.O_APPEND)
		if err != nil {
			closeAll(files)
			return nil, err
		}
		files = append(files, f)
	}
	lf, err := open(logPath, os.O_TRUNC)
	if err != nil {
		closeAll(files)
		return nil, err
	}
	files = append(files, lf)

	o := &outputs{ch: make(chan outLine, 8192), done: make(chan struct{})}
	writers := make([]*bufio.Writer, len(files))
	for i, f := range files {
		writers[i] = bufio.NewWriterSize(f, 64<<10)
	}
	_, _ = writers[3].WriteString(header)
	go o.loop(files, writers)
	return o, nil
}

func closeAll(files []*os.File) {
	for _, f := range files {
		f.Close()
	}
}

func (o *outputs) loop(files []*os.File, w []*bufio.Writer) {
	defer close(o.done)
	ticker := time.NewTicker(500 * time.Millisecond)
	defer ticker.Stop()
	flushAll := func() {
		for _, bw := range w {
			_ = bw.Flush()
		}
	}
	for {
		select {
		case l, ok := <-o.ch:
			if !ok {
				flushAll()
				closeAll(files)
				return
			}
			switch l.kind {
			case outChecked:
				_, _ = w[0].WriteString(l.text + "\n")
			case outHit:
				_, _ = w[1].WriteString(l.text + "\n")
				_, _ = w[2].WriteString(l.text + "\n")
				_ = w[1].Flush()
				_ = w[2].Flush()
			case outLog:
				_, _ = w[3].WriteString("[" + time.Now().Format("15:04:05") + "] " + l.text + "\n")
			}
		case <-ticker.C:
			flushAll()
		}
	}
}

func (o *outputs) send(k outKind, s string) { o.ch <- outLine{k, s} }

func (o *outputs) close() {
	close(o.ch)
	<-o.done
}

type Stats struct {
	Requests, Checked, Available, Taken, Invalid             atomic.Int64
	RateLimits, HTTPErrors, ProxyErrors, Timeouts, LocalErrs atomic.Int64
	Retries, Skipped                                         atomic.Int64
}

type RecentItem struct {
	Name   string `json:"name"`
	Status string `json:"status"`
	Tag    string `json:"tag"`
	Time   string `json:"time,omitempty"`
}

type Snapshot struct {
	Requests      int64        `json:"requests"`
	Checked       int64        `json:"checked"`
	Available     int64        `json:"available"`
	Taken         int64        `json:"taken"`
	Invalid       int64        `json:"invalid"`
	RateLimits    int64        `json:"rateLimits"`
	HTTPErrors    int64        `json:"httpErrors"`
	ProxyErrors   int64        `json:"proxyErrors"`
	Timeouts      int64        `json:"timeouts"`
	LocalErrs     int64        `json:"localErrs"`
	Retries       int64        `json:"retries"`
	Skipped       int64        `json:"skipped"`
	Rps           int64        `json:"rps"`
	CheckRps      int64        `json:"checkRps"`
	PeakRps       int64        `json:"peakRps"`
	AvgRps        float64      `json:"avgRps"`
	History       []int64      `json:"history"`
	ElapsedMs     int64        `json:"elapsedMs"`
	Health        PoolHealth   `json:"health"`
	Direct        bool         `json:"direct"`
	ProxyFile     string       `json:"proxyFile"`
	Active        int64        `json:"active"`
	Target        int64        `json:"target"`
	Paused        bool         `json:"paused"`
	Remaining     int          `json:"remaining"`
	TotalTargets  int          `json:"totalTargets"`
	Skippable     int          `json:"skippable"`
	RecentHits    []RecentItem `json:"recentHits"`
	RecentChecks  []RecentItem `json:"recentChecks"`
	Logs          []string     `json:"logs"`
	LogPath       string       `json:"logPath"`
}

type Engine struct {
	cfg     *Config
	root    string
	pool    *Pool
	queue   *jobQueue
	out     *outputs
	timeout time.Duration
	st      Stats

	paused     atomic.Bool
	target     atomic.Int64
	active     atomic.Int64
	epIdx      atomic.Uint64
	errSamples atomic.Int64

	ctx     context.Context
	cancel  context.CancelFunc
	wg      sync.WaitGroup
	spawnMu sync.Mutex
	closed  bool

	mu           sync.Mutex
	recentChecks []RecentItem
	recentHits   []RecentItem
	logs         []string
	history      []int64
	rps, chkRps  int64
	peakRps      int64

	started      chan struct{}
	startTime    time.Time
	totalTargets int
	skippable    int
	proxyFile    string
	logPath      string
}

func NewEngine(cfg *Config, root string) *Engine {
	return &Engine{cfg: cfg, root: root, started: make(chan struct{})}
}

func loadCheckedSet(path string) map[string]struct{} {
	set := make(map[string]struct{})
	f, err := os.Open(path)
	if err != nil {
		return set
	}
	defer f.Close()
	sc := bufio.NewScanner(f)
	for sc.Scan() {
		if s := strings.TrimSpace(sc.Text()); s != "" {
			set[s] = struct{}{}
		}
	}
	return set
}

func (e *Engine) Run(parent context.Context) (Snapshot, error) {
	cfg := e.cfg
	outDir := filepath.Join(e.root, "output")
	e.timeout = time.Duration(cfg.TimeoutMs) * time.Millisecond

	e.proxyFile = cfg.ResolveProxyFile(e.root)
	lines, err := LoadProxyLines(e.proxyFile)
	if err != nil {
		return Snapshot{}, fmt.Errorf("đọc proxy lỗi: %w", err)
	}
	e.pool = newPool(lines, cfg)

	checked := map[string]struct{}{}
	if cfg.SkipChecked {
		checked = loadCheckedSet(filepath.Join(outDir, "checked.txt"))
	}
	targets, total, err := BuildTargets(cfg, filepath.Join(e.root, "usernames.txt"), checked)
	if err != nil {
		e.pool.Close()
		return Snapshot{}, err
	}
	e.totalTargets, e.skippable = total, len(checked)
	e.queue = newJobQueue(targets)

	e.logPath = filepath.Join(outDir, "logs", "run_"+time.Now().Format("2006-01-02_15-04-05")+".log")
	e.out, err = openOutputs(outDir, cfg.Mode, e.logPath, e.logHeader(len(targets)))
	if err != nil {
		e.pool.Close()
		return Snapshot{}, err
	}

	e.ctx, e.cancel = context.WithCancel(parent)
	defer e.cancel()
	e.startTime = time.Now()
	close(e.started)

	samplerDone := make(chan struct{})
	go e.sampler(samplerDone)

	e.wg.Add(1)
	go func() {
		select {
		case <-e.ctx.Done():
		case <-e.queue.doneCh:
		}
		e.spawnMu.Lock()
		e.closed = true
		e.spawnMu.Unlock()
		e.wg.Done()
	}()
	e.SetConcurrency(cfg.Concurrency)
	e.wg.Wait()

	close(samplerDone)
	e.pool.Close()
	snap := e.Snapshot()
	e.writeSummary(snap)
	e.out.close()
	return snap, nil
}

func (e *Engine) logHeader(ready int) string {
	return strings.Join([]string{
		"=== DISCORD USERNAME SNIPER RUN LOG ===",
		"Started   : " + time.Now().Format(time.RFC3339),
		fmt.Sprintf("Mode      : %s (%s)", strings.ToUpper(e.cfg.Mode), e.cfg.Generation),
		fmt.Sprintf("Threads   : %d", e.cfg.Concurrency),
		fmt.Sprintf("Proxies   : %d from %s (rest %d-%dms)", e.pool.Count(), filepath.Base(e.proxyFile), e.cfg.Proxy.MinIntervalMs, e.cfg.Proxy.MaxIntervalMs),
		fmt.Sprintf("Timeout   : %dms", e.cfg.TimeoutMs),
		fmt.Sprintf("Targets   : %d", ready),
		"=======================================", "", "",
	}, "\n")
}

func (e *Engine) writeSummary(s Snapshot) {
	hits := make([]string, 0, len(s.RecentHits))
	for _, h := range s.RecentHits {
		hits = append(hits, h.Name)
	}
	list := "none"
	if len(hits) > 0 {
		list = strings.Join(hits, ", ")
	}
	e.out.send(outLog, fmt.Sprintf("=== SUMMARY === requests=%d peak=%drq/s checked=%d hit=%d taken=%d invalid=%d 429=%d timeout=%d proxy=%d http=%d retry=%d skip=%d hits=[%s]",
		s.Requests, s.PeakRps, s.Checked, s.Available, s.Taken, s.Invalid,
		s.RateLimits, s.Timeouts, s.ProxyErrors, s.HTTPErrors, s.Retries, s.Skipped, list))
}

func (e *Engine) sampler(done <-chan struct{}) {
	t := time.NewTicker(time.Second)
	defer t.Stop()
	var lastReq, lastChk int64
	for {
		select {
		case <-done:
			return
		case <-t.C:
		}
		req, chk := e.st.Requests.Load(), e.st.Checked.Load()
		e.mu.Lock()
		e.rps, e.chkRps = req-lastReq, chk-lastChk
		e.peakRps = max(e.peakRps, e.rps)
		e.history = append(e.history, e.rps)
		if len(e.history) > 40 {
			e.history = e.history[1:]
		}
		e.mu.Unlock()
		lastReq, lastChk = req, chk
	}
}

func (e *Engine) SetConcurrency(n int) {
	n = clampInt(n, 1, 20000)
	e.cfg.Concurrency = n
	e.target.Store(int64(n))
	e.spawnMu.Lock()
	defer e.spawnMu.Unlock()
	if e.closed || e.ctx == nil {
		return
	}
	for e.active.Load() < int64(n) {
		e.active.Add(1)
		e.wg.Add(1)
		go e.worker()
	}
}

func (e *Engine) SetRest(ms int) {
	ms = clampInt(ms, 0, 30000)
	lo, hi := max(0, ms-500), ms+500
	e.cfg.Proxy.MinIntervalMs, e.cfg.Proxy.MaxIntervalMs = lo, hi
	if e.pool != nil {
		e.pool.SetRest(lo, hi)
	}
	e.addLog("info", fmt.Sprintf("Proxy rest -> %d-%dms", lo, hi))
}

func (e *Engine) TogglePause() {
	p := !e.paused.Load()
	e.paused.Store(p)
	if p {
		e.addLog("warn", "Đã tạm dừng sniping")
	} else {
		e.addLog("info", "Tiếp tục sniping")
	}
}

func (e *Engine) Stop() {
	if e.cancel != nil {
		e.cancel()
	}
}

func (e *Engine) shrink() bool {
	for {
		a := e.active.Load()
		if a <= e.target.Load() {
			return false
		}
		if e.active.CompareAndSwap(a, a-1) {
			return true
		}
	}
}

func (e *Engine) sleep(d time.Duration) {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-t.C:
	case <-e.ctx.Done():
	}
}

func (e *Engine) worker() {
	defer e.wg.Done()
	for {
		if e.shrink() {
			return
		}
		if e.ctx.Err() != nil {
			e.active.Add(-1)
			return
		}
		if e.paused.Load() {
			e.sleep(150 * time.Millisecond)
			continue
		}
		j, st := e.queue.take()
		if st == qDone {
			e.active.Add(-1)
			return
		}
		if st == qWait {
			e.sleep(50 * time.Millisecond)
			continue
		}
		px, err := e.pool.Acquire(e.ctx)
		if err != nil {
			e.queue.requeue(j)
			if errors.Is(err, errAllDead) {
				e.addLog("error", "[407/DEAD] "+err.Error())
				e.out.send(outLog, "[FATAL] "+err.Error())
				e.cancel()
			}
			e.active.Add(-1)
			return
		}
		ep := e.cfg.Endpoints[e.epIdx.Add(1)%uint64(len(e.cfg.Endpoints))]
		res := checkUsername(e.ctx, px, ep, j.name, e.timeout)
		if e.ctx.Err() != nil {
			e.pool.Release(px, outLocal, 0)
			e.queue.requeue(j)
			e.active.Add(-1)
			return
		}
		e.handle(px, ep, j, res)
	}
}

func (e *Engine) handle(px *Proxy, ep string, j job, res CheckResult) {
	e.st.Requests.Add(1)
	tag := endpointTag(ep)
	switch res.Status {
	case stAvailable:
		e.pool.Release(px, outOK, 0)
		e.queue.finish()
		e.st.Checked.Add(1)
		e.st.Available.Add(1)
		e.out.send(outHit, j.name)
		e.out.send(outChecked, j.name)
		e.out.send(outLog, fmt.Sprintf("[HIT] %s (%s)", j.name, tag))
		e.pushHit(j.name, tag)
		e.pushCheck(j.name, "available", tag)
		sendWebhook(e.cfg.WebhookURL, j.name, e.cfg.Mode, ep)
	case stTaken, stInvalid:
		e.pool.Release(px, outOK, 0)
		e.queue.finish()
		e.st.Checked.Add(1)
		status := "taken"
		if res.Status == stInvalid {
			status = "invalid"
			e.st.Invalid.Add(1)
		} else {
			e.st.Taken.Add(1)
		}
		e.out.send(outChecked, j.name)
		e.pushCheck(j.name, status, tag)
	case stRateLimit:
		e.st.RateLimits.Add(1)
		e.pool.Release(px, outRateLimit, res.RetryAfter)
		e.retry(j, false)
	case stProxyAuth:
		e.st.ProxyErrors.Add(1)
		e.pool.Release(px, outAuth, 0)
		e.sample("407 " + redactProxy(px.template))
		e.retry(j, false)
	default:
		e.countError(res)
		o := outError
		if res.Kind == ekLocal {
			o = outLocal
		}
		e.pool.Release(px, o, 0)
		e.sample(fmt.Sprintf("%s: %s", kindName(res.Kind), res.Message))
		e.retry(j, res.Kind == ekHTTP)
	}
}

func (e *Engine) countError(res CheckResult) {
	switch res.Kind {
	case ekTimeout:
		e.st.Timeouts.Add(1)
	case ekHTTP:
		e.st.HTTPErrors.Add(1)
	case ekLocal:
		e.st.LocalErrs.Add(1)
	default:
		e.st.ProxyErrors.Add(1)
	}
}

func kindName(k errKind) string {
	switch k {
	case ekTimeout:
		return "timeout"
	case ekHTTP:
		return "http"
	case ekLocal:
		return "local"
	}
	return "proxy"
}

func (e *Engine) retry(j job, countAttempt bool) {
	if countAttempt {
		j.attempt++
	}
	if j.attempt > e.cfg.MaxRetries {
		e.queue.finish()
		e.st.Skipped.Add(1)
		return
	}
	e.st.Retries.Add(1)
	e.queue.requeue(j)
}

func (e *Engine) sample(msg string) {
	if e.errSamples.Add(1) <= maxErrSamples {
		e.out.send(outLog, "[ERR_SAMPLE] "+msg)
	}
}

func (e *Engine) addLog(level, msg string) {
	e.mu.Lock()
	e.logs = append(e.logs, level+"|"+time.Now().Format("15:04:05")+" "+msg)
	if len(e.logs) > maxLogLines {
		e.logs = e.logs[len(e.logs)-maxLogLines:]
	}
	e.mu.Unlock()
}

func (e *Engine) pushHit(name, tag string) {
	e.mu.Lock()
	e.recentHits = append([]RecentItem{{Name: name, Status: "available", Tag: tag, Time: time.Now().Format("15:04:05")}}, e.recentHits...)
	if len(e.recentHits) > maxRecentHits {
		e.recentHits = e.recentHits[:maxRecentHits]
	}
	e.mu.Unlock()
}

func (e *Engine) pushCheck(name, status, tag string) {
	e.mu.Lock()
	e.recentChecks = append(e.recentChecks, RecentItem{Name: name, Status: status, Tag: tag})
	if len(e.recentChecks) > maxRecentChecks {
		e.recentChecks = e.recentChecks[len(e.recentChecks)-maxRecentChecks:]
	}
	e.mu.Unlock()
}

func (e *Engine) Snapshot() Snapshot {
	if e.pool == nil || e.queue == nil {
		return Snapshot{}
	}
	elapsed := time.Since(e.startTime)
	s := Snapshot{
		Requests: e.st.Requests.Load(), Checked: e.st.Checked.Load(), Available: e.st.Available.Load(),
		Taken: e.st.Taken.Load(), Invalid: e.st.Invalid.Load(), RateLimits: e.st.RateLimits.Load(),
		HTTPErrors: e.st.HTTPErrors.Load(), ProxyErrors: e.st.ProxyErrors.Load(), Timeouts: e.st.Timeouts.Load(),
		LocalErrs: e.st.LocalErrs.Load(), Retries: e.st.Retries.Load(), Skipped: e.st.Skipped.Load(),
		ElapsedMs: elapsed.Milliseconds(), Health: e.pool.Health(), Direct: e.pool.direct, ProxyFile: filepath.Base(e.proxyFile),
		Active: e.active.Load(), Target: e.target.Load(), Paused: e.paused.Load(),
		Remaining: e.queue.remaining(), TotalTargets: e.totalTargets, Skippable: e.skippable, LogPath: e.logPath,
	}
	if sec := elapsed.Seconds(); sec > 0 {
		s.AvgRps = float64(s.Checked) / sec
	}
	e.mu.Lock()
	s.Rps, s.CheckRps, s.PeakRps = e.rps, e.chkRps, e.peakRps
	s.History = append([]int64(nil), e.history...)
	s.RecentHits = append([]RecentItem(nil), e.recentHits...)
	s.RecentChecks = append([]RecentItem(nil), e.recentChecks...)
	s.Logs = append([]string(nil), e.logs...)
	e.mu.Unlock()
	return s
}
