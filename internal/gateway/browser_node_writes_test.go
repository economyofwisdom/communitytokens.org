package gateway

import (
	"net"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"
)

// gate is a listener whose connections hold each write while it is shut.
type gate struct {
	net.Listener
	mu      sync.Mutex
	open    chan struct{} // closed while writes pass
	waiting chan struct{} // gets a value for each write held
}

type gatedConn struct {
	net.Conn
	g *gate
}

func (g *gate) Accept() (net.Conn, error) {
	c, err := g.Listener.Accept()
	if err != nil {
		return nil, err
	}
	return &gatedConn{c, g}, nil
}

func (g *gate) shut() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.open = make(chan struct{})
}

func (c *gatedConn) Write(b []byte) (int, error) {
	c.g.mu.Lock()
	open := c.g.open
	c.g.mu.Unlock()
	select {
	case <-open:
	default:
		c.g.waiting <- struct{}{}
		<-open
	}
	return c.Conn.Write(b)
}

// TestBrowserNodeOutlastsACallersRequest: the frame that hands a call to a tab goes out whole,
// whenever the caller leaves, and the tab serves the next call.
func TestBrowserNodeOutlastsACallersRequest(t *testing.T) {
	e := newGatewayEnv(t, nil, quietHub)
	key := e.enroll("sev", testCard("sev-mac"), "").ownerKey
	open := make(chan struct{})
	close(open)
	srv := httptest.NewUnstartedServer(e.gw)
	g := &gate{Listener: srv.Listener, open: open, waiting: make(chan struct{}, 16)}
	srv.Listener = g
	srv.Start()
	t.Cleanup(srv.Close)
	e.srv = srv // the tab connects here
	tab := shareTab(t, e, key, true)

	g.shut()
	first := callTab(e, tab, key, httptest.NewRecorder(), tabBody(true))
	waitClosed(t, "the request's write to begin", func() <-chan struct{} {
		began := make(chan struct{})
		go func() { <-g.waiting; close(began) }()
		return began
	}())
	first.leave()
	pause(t.Context(), 100*time.Millisecond) // a write that ends with its caller ends here
	close(g.open)
	waitClosed(t, "the first call's end", first.ended)
	id := tab.next("req").ReqID
	if f := tab.next("cancel"); f.ReqID != id {
		t.Fatalf("cancel for %q, want %q", f.ReqID, id)
	}
	tab.send(doneFrame(id))
	tab.taken()

	w := httptest.NewRecorder()
	next := callTab(e, tab, key, w, tabBody(false))
	id = tab.next("req").ReqID
	tab.send(chunkFrame(id, "served"), doneFrame(id))
	waitClosed(t, "the next call's end", next.ended)
	if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "served") {
		t.Errorf("the next call got %d %s", w.Code, w.Body)
	}
}
