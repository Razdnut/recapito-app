// Package limit holds Recapito's request-rate and connection limits.
package limit

import (
	"container/list"
	"net"
	"sync"
	"time"
)

// Keyed is a token-bucket rate limiter with one bucket per key. Idle buckets are dropped.
type Keyed struct {
	mu      sync.Mutex
	rate    float64 // tokens per second
	burst   float64
	buckets map[string]*list.Element // of *bucket
	recent  *list.List               // most recently used first
	now     func() time.Time
}

type bucket struct {
	key    string
	tokens float64
	last   time.Time
}

// maxBuckets bounds memory when an attacker varies the key. At the cap the
// longest unused key is forgotten: a new key always gets a budget of its own,
// so filling the table cannot lock out clients seen for the first time.
const maxBuckets = 10000

// maxIdle is how long an unused bucket is kept.
const maxIdle = 5 * time.Minute

// NewKeyed allows burst requests at once per key and perMinute sustained.
func NewKeyed(perMinute, burst int, now func() time.Time) *Keyed {
	if now == nil {
		now = time.Now
	}
	return &Keyed{rate: float64(perMinute) / 60, burst: float64(burst), buckets: map[string]*list.Element{}, recent: list.New(), now: now}
}

// Allow takes a token for key. When none is left it returns the wait until one is.
func (k *Keyed) Allow(key string) (ok bool, retryAfter time.Duration) {
	k.mu.Lock()
	defer k.mu.Unlock()
	now := k.now()
	for e := k.recent.Back(); e != nil && now.Sub(e.Value.(*bucket).last) > maxIdle; e = k.recent.Back() {
		k.forget(e)
	}
	e, found := k.buckets[key]
	if found {
		k.recent.MoveToFront(e)
	} else {
		if len(k.buckets) >= maxBuckets {
			k.forget(k.recent.Back())
		}
		e = k.recent.PushFront(&bucket{key: key, tokens: k.burst, last: now})
		k.buckets[key] = e
	}
	b := e.Value.(*bucket)
	b.tokens = min(b.tokens+now.Sub(b.last).Seconds()*k.rate, k.burst)
	b.last = now
	if b.tokens >= 1 {
		b.tokens--
		return true, 0
	}
	wait := time.Duration((1 - b.tokens) / k.rate * float64(time.Second))
	if wait < time.Second {
		wait = time.Second
	}
	return false, wait
}

func (k *Keyed) forget(e *list.Element) {
	delete(k.buckets, e.Value.(*bucket).key)
	k.recent.Remove(e)
}

// Gate limits concurrent holders, globally and per key.
type Gate struct {
	mu     sync.Mutex
	max    int
	perKey int
	total  int
	byKey  map[string]int
}

// NewGate allows max holders overall and perKey for any one key.
func NewGate(max, perKey int) *Gate {
	return &Gate{max: max, perKey: perKey, byKey: map[string]int{}}
}

// Acquire reserves a slot for key; the returned func releases it once.
func (g *Gate) Acquire(key string) (release func(), ok bool) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.total >= g.max || g.byKey[key] >= g.perKey {
		return nil, false
	}
	g.total++
	g.byKey[key]++
	var once sync.Once
	return func() {
		once.Do(func() {
			g.mu.Lock()
			defer g.mu.Unlock()
			g.total--
			if g.byKey[key]--; g.byKey[key] <= 0 {
				delete(g.byKey, key)
			}
		})
	}, true
}

// Listener caps the number of simultaneously open TCP connections.
type Listener struct {
	net.Listener
	sem  chan struct{}
	done chan struct{}
	once sync.Once
}

// NewListener wraps l so at most max connections are open; further accepts wait.
func NewListener(l net.Listener, max int) *Listener {
	return &Listener{Listener: l, sem: make(chan struct{}, max), done: make(chan struct{})}
}

// Accept waits for a free slot, then accepts. Close ends the wait: net/http
// shuts down by closing the listener, which must work while the cap is reached.
func (l *Listener) Accept() (net.Conn, error) {
	select {
	case l.sem <- struct{}{}:
	case <-l.done:
		return nil, net.ErrClosed
	}
	c, err := l.Listener.Accept()
	if err != nil {
		<-l.sem
		return nil, err
	}
	return &conn{Conn: c, release: sync.OnceFunc(func() { <-l.sem })}, nil
}

// Close stops accepting and releases a waiting Accept.
func (l *Listener) Close() error {
	l.once.Do(func() { close(l.done) })
	return l.Listener.Close()
}

type conn struct {
	net.Conn
	release func()
}

func (c *conn) Close() error {
	c.release()
	return c.Conn.Close()
}
