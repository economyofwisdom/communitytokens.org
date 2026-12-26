package gateway

import (
	"fmt"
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

// TestBrowserNodeWriteDeadline: each write of a tab's answer to its caller has the proxy's
// WriteTimeout. Past it the call ends as a caller who left, on the tab's own route and through the
// pool, and the slot is free once the tab stops.
func TestBrowserNodeWriteDeadline(t *testing.T) {
	for _, route := range []string{"direct", "pool"} {
		for _, stream := range []bool{true, false} {
			t.Run(fmt.Sprintf("%s/stream=%v", route, stream), func(t *testing.T) {
				e := newGatewayEnv(t, nil, quietHub, func(g *Gateway) { g.proxy.WriteTimeout = 300 * time.Millisecond })
				key := e.enroll("sev", testCard("sev-mac"), "").ownerKey
				tab := shareTab(t, e, key, true)

				addr := strings.TrimPrefix(e.srv.URL, "http://")
				var d net.Dialer
				conn, err := d.DialContext(t.Context(), "tcp", addr)
				if err != nil {
					t.Fatal(err)
				}
				defer func() { _ = conn.Close() }()
				if tc, ok := conn.(*net.TCPConn); ok {
					_ = tc.SetReadBuffer(4 << 10)
				}
				path, body := "/api/browser-nodes/"+tab.id+"/v1/chat/completions", tabBody(stream)
				if route == "pool" {
					path, body = "/v1/chat/completions", strings.Replace(body, "{", `{"model":"browser:auto",`, 1)
				}
				if _, err := fmt.Fprintf(conn, "POST %s HTTP/1.1\r\nHost: communitytokens.org\r\nAuthorization: Bearer %s\r\n"+
					"Content-Type: application/json\r\nContent-Length: %d\r\n\r\n%s", path, key, len(body), body); err != nil {
					t.Fatal(err)
				}
				id := tab.next("req").ReqID
				piece := strings.Repeat("x", 64<<10)
				for range 110 { // 7 MB, read by nobody
					tab.send(chunkFrame(id, piece))
				}
				if !stream {
					tab.send(doneFrame(id))
				} else {
					if f := tab.next("cancel"); f.ReqID != id {
						t.Fatalf("cancel for %q, want %q", f.ReqID, id)
					}
					tab.send(doneFrame(id))
				}
				waitFor(t, "the slot", func() bool { return !e.gw.listBrowserNodeViews()[0].Busy })
				if row := tabRows(t, e, tab, 1)[0]; row.Status != 499 {
					t.Errorf("ledger status %d, want 499", row.Status)
				}
			})
		}
	}
}
