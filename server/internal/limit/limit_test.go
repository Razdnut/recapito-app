package limit

import (
	"net"
	"strconv"
	"testing"
	"time"
)

// Intent: "connection limits" - a Gate refuses holders over the global and per-key caps and frees slots on release.
func TestGateGlobalAndPerKey(t *testing.T) {
	g := NewGate(3, 2)
	r1, ok := g.Acquire("a")
	r2, ok2 := g.Acquire("a")
	if !ok || !ok2 {
		t.Fatal("first two holders for a key must be allowed")
	}
	if _, ok := g.Acquire("a"); ok {
		t.Fatal("third holder for one key must be refused")
	}
	if _, ok := g.Acquire("b"); !ok {
		t.Fatal("another key must still be allowed")
	}
	if _, ok := g.Acquire("c"); ok {
		t.Fatal("global cap of 3 must refuse the fourth holder")
	}
	r1()
	r1() // releasing twice must not free a second slot
	if _, ok := g.Acquire("c"); !ok {
		t.Fatal("a released slot must be reusable")
	}
	if _, ok := g.Acquire("c"); ok {
		t.Fatal("double release freed more than one slot")
	}
	r2()
}

// Intent: "rate limits" - bucket refills with time and reports a wait of at least one second.
func TestKeyedRefill(t *testing.T) {
	now := time.Unix(1000, 0)
	k := NewKeyed(60, 2, func() time.Time { return now })
	for i := 0; i < 2; i++ {
		if ok, _ := k.Allow("x"); !ok {
			t.Fatalf("burst request %d refused", i)
		}
	}
	ok, wait := k.Allow("x")
	if ok || wait < time.Second {
		t.Fatalf("over burst: ok=%v wait=%v", ok, wait)
	}
	now = now.Add(time.Second)
	if ok, _ := k.Allow("x"); !ok {
		t.Fatal("one token per second at 60/min must have refilled")
	}
}

// Intent: "connection limits" - the listener never holds more than max open connections.
func TestListenerCapsOpenConnections(t *testing.T) {
	base, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	ln := NewListener(base, 1)
	defer ln.Close()
	accepted := make(chan net.Conn, 2)
	go func() {
		for {
			c, err := ln.Accept()
			if err != nil {
				return
			}
			accepted <- c
		}
	}()
	c1, _ := net.Dial("tcp", base.Addr().String())
	defer c1.Close()
	first := <-accepted
	c2, _ := net.Dial("tcp", base.Addr().String())
	defer c2.Close()
	select {
	case <-accepted:
		t.Fatal("second connection accepted while the first is open")
	case <-time.After(150 * time.Millisecond):
	}
	first.Close()
	select {
	case <-accepted:
	case <-time.After(2 * time.Second):
		t.Fatal("second connection not accepted after the first closed")
	}
}

// Intent: graceful shutdown works at the cap: Close releases an Accept that is waiting for a free slot.
func TestListenerCloseReleasesWaitingAccept(t *testing.T) {
	base, _ := net.Listen("tcp", "127.0.0.1:0")
	ln := NewListener(base, 1)
	got := make(chan net.Conn, 1)
	go func() {
		c, _ := ln.Accept()
		got <- c
	}()
	c1, _ := net.Dial("tcp", base.Addr().String())
	defer c1.Close()
	held := <-got // the single slot is now taken
	defer held.Close()
	errc := make(chan error, 1)
	go func() { _, err := ln.Accept(); errc <- err }()
	time.Sleep(100 * time.Millisecond) // second Accept is now waiting on the cap
	ln.Close()
	select {
	case err := <-errc:
		if err == nil {
			t.Fatal("Accept returned a connection after Close")
		}
	case <-time.After(2 * time.Second):
		t.Fatal("Close did not release the Accept waiting for a slot")
	}
}

// Intent: filling the table with new keys cannot refuse a key seen for the first
// time, and memory stays bounded.
func TestKeyedFullTableStillAdmitsNewKeys(t *testing.T) {
	now := time.Unix(1000, 0)
	k := NewKeyed(60, 1, func() time.Time { return now })
	for i := 0; i < maxBuckets+500; i++ {
		if ok, _ := k.Allow(strconv.Itoa(i)); !ok {
			t.Fatalf("new key %d refused", i)
		}
	}
	if len(k.buckets) != maxBuckets || k.recent.Len() != maxBuckets {
		t.Fatalf("%d buckets, %d in order", len(k.buckets), k.recent.Len())
	}
	if ok, _ := k.Allow(strconv.Itoa(maxBuckets + 499)); ok {
		t.Fatal("a recent key lost its spent budget")
	}
	now = now.Add(maxIdle + time.Second)
	k.Allow("later")
	if len(k.buckets) != 1 {
		t.Fatalf("%d buckets after all went idle", len(k.buckets))
	}
}
