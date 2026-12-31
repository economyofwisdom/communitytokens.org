package agent

import (
	"context"
	"errors"
	"net/http"
	"strconv"
	"sync"
	"time"

	"github.com/past5/communitytokens.org/internal/agent/event"
	"github.com/past5/communitytokens.org/internal/proto"
)

// The box's state (#229, ADR 0026): an agent tells the gateway with an avail frame when it stops
// taking new calls while its connection stays open, for its sharing hours, for ct-agent pause or for a
// drain, and when it takes them again. One goroutine per connection, follow, decides and sends the
// state. Calls are refused only after a pause is out, so the gateway hears why before the first refusal,
// and they are taken again before a resume is.

const (
	// openRetryAfter is the Retry-After on a call refused during a drain or a pause by hand, whose end
	// nobody knows. With it the gateway counts the refusal as no failure of the box. Most drains are a
	// restart for an update, which has the box back within it.
	openRetryAfter = 30 * time.Second
	// hoursEvery is how often run reads its sharing hours and the computer's time zone again. A computer
	// that slept through a change applies it within this of waking.
	hoursEvery = 30 * time.Second
	// editedEvery is how often run looks in between whether the configuration was written, which costs one
	// stat. It then reads the file at once, so ct-agent pause and new hours apply within this.
	editedEvery = 2 * time.Second
)

// errHoursOver ends the calls still in flight once the grace after the sharing hours is over.
var errHoursOver = errors.New("the box's sharing hours are over")

// call is one relayed call in flight.
type call struct {
	cancel  context.CancelCauseFunc
	jobRead bool // it reads a video job the box took, which a pause leaves alone
}

// refusal is why a connection takes no new call.
type refusal struct {
	msg     string
	until   time.Time // when the box is back, zero when unknown
	open    bool      // a drain or a pause by hand: nobody knows its end
	drained bool      // the agent is stopping: it takes no read of a video job either
}

// answer refuses request id at now.
func (no *refusal) answer(send func(proto.Frame) error, id uint64, now time.Time) {
	var wait time.Duration
	switch {
	case no.open:
		wait = openRetryAfter
	case !no.until.IsZero():
		wait = max(no.until.Sub(now), time.Second)
	}
	var header map[string]string
	if wait > 0 {
		header = map[string]string{"Retry-After": strconv.Itoa(int((wait + time.Second - 1) / time.Second))}
	}
	replyWith(send, id, http.StatusServiceUnavailable, no.msg, header)
}

// hoursRefusal is the refusal of a call while h pauses the box.
func hoursRefusal(h hoursState) *refusal {
	if h.manual {
		return &refusal{msg: "box is paused by its owner", open: true}
	}
	return &refusal{msg: "box is outside its sharing hours", until: h.next}
}

// gate holds a connection's calls in flight, and refuses new ones while it is shut.
type gate struct {
	mu    sync.Mutex
	calls map[uint64]*call
	no    *refusal      // nil while the box takes calls
	quiet chan struct{} // closed once no call the refusal is about is in flight; nil when nobody waits
}

func newGate(h hoursState) *gate {
	g := &gate{calls: map[uint64]*call{}}
	if !h.serves() {
		g.no = hoursRefusal(h)
	}
	return g
}

// enter takes c in as request id, or says why not.
func (g *gate) enter(id uint64, c *call) *refusal {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.no != nil && (g.no.drained || !c.jobRead) {
		return g.no
	}
	if old := g.calls[id]; old != nil {
		old.cancel(nil) // an id reused while its request runs: the older one stops
	}
	g.calls[id] = c
	return nil
}

// leave notes that c, request id, has ended.
func (g *gate) leave(id uint64, c *call) {
	g.mu.Lock()
	defer g.mu.Unlock()
	if g.calls[id] == c {
		delete(g.calls, id)
	}
	g.settle()
}

// settle closes quiet when no call it waits for is left: every call for a drain, and all but the reads
// of video jobs for a pause. The caller holds g.mu.
func (g *gate) settle() {
	if g.quiet == nil {
		return
	}
	for _, c := range g.calls {
		if g.no.drained || !c.jobRead {
			return
		}
	}
	close(g.quiet)
	g.quiet = nil
}

// cancel ends request id at the gateway's word.
func (g *gate) cancel(id uint64) {
	g.mu.Lock()
	c := g.calls[id]
	g.mu.Unlock()
	if c != nil {
		c.cancel(nil)
	}
}

// shut refuses new calls for no. It returns the calls in flight, and a channel that closes once those
// no is about have ended.
func (g *gate) shut(no *refusal) (inFlight int, quiet <-chan struct{}) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.no = no
	ch := make(chan struct{})
	g.quiet = ch
	g.settle()
	return len(g.calls), ch
}

// tell replaces what a shut gate says, and leaves what waits for its calls waiting.
func (g *gate) tell(no *refusal) {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.no = no
}

func (g *gate) open() {
	g.mu.Lock()
	defer g.mu.Unlock()
	g.no, g.quiet = nil, nil
}

// cut ends the calls in flight whose grace is over.
func (g *gate) cut() {
	g.mu.Lock()
	defer g.mu.Unlock()
	for _, c := range g.calls {
		if !c.jobRead {
			c.cancel(errHoursOver)
		}
	}
}

// count is the calls in flight.
func (g *gate) count() int {
	g.mu.Lock()
	defer g.mu.Unlock()
	return len(g.calls)
}

// following is what follow works on for one connection.
type following struct {
	hours hoursState // what the gateway knows
	door  *gate
	codec *proto.Codec
	stop  <-chan struct{} // closes when the connection has ended
	warm  func(context.Context)
	close func() // closes the connection

	cutAt time.Time          // when the grace of the calls in flight ends, zero when none runs
	due   time.Time          // when look reads the configuration again, written or not
	side  context.CancelFunc // ends the work beside the calls
	done  chan struct{}      // closes once that work has returned
}

// follow keeps one connection to the box's sharing hours and to ct-agent pause until ctx ends, for a stop
// or a drain, or the connection does. Every hoursEvery, when the hours change and once the configuration
// is written, it reads them again and tells the gateway what is new. While the box serves, warm runs. At
// the end of the hours the calls in flight get PauseGrace, and at a pause by hand all the time they take.
// Once the last has ended, Ollama unloads what the agent had it keep. calls is the context of the engine
// calls, which a stop ends at once.
func (r *runner) follow(ctx, calls context.Context, f *following) {
	f.done = make(chan struct{})
	close(f.done)
	f.due = r.env.Now().Add(hoursEvery)
	r.relay.resting.Store(!f.hours.serves())
	if f.hours.serves() {
		f.beside(calls, f.warm)
	} else {
		_, quiet := f.door.shut(hoursRefusal(f.hours))
		f.beside(calls, r.unloadOnce(quiet))
	}
	defer func() {
		f.side()
		<-f.done
	}()
	for {
		select {
		case <-ctx.Done():
			r.shutDown(calls, f)
			return
		case <-f.stop:
			return
		case <-r.env.HoursAfter(f.nextLook(r.env.Now())):
		}
		if f.nextLook(r.env.Now()) <= 0 || !sameFile(r.read, r.env.statConfig()) {
			r.look(calls, f)
		}
	}
}

// beside ends the work beside the calls and starts do in its place, once that has returned.
func (f *following) beside(calls context.Context, do func(context.Context)) {
	if f.side != nil {
		f.side()
	}
	ctx, cancel := context.WithCancel(calls)
	before, done := f.done, make(chan struct{})
	f.side, f.done = cancel, done
	go func() {
		defer close(done)
		<-before
		do(ctx)
	}()
}

// unloadOnce is the work beside the calls while the box is paused: it unloads what the agent had Ollama
// keep once quiet closes.
func (r *runner) unloadOnce(quiet <-chan struct{}) func(context.Context) {
	return func(ctx context.Context) {
		select {
		case <-quiet:
			r.relay.unloadKept(ctx)
		case <-ctx.Done():
		}
	}
}

// nextLook is how long to wait from now for the next look at the hours or at the file, and 0 when a look
// at the hours is due.
func (f *following) nextLook(now time.Time) time.Duration {
	wait := editedEvery
	for _, at := range []time.Time{f.due, f.hours.next, f.cutAt} {
		if !at.IsZero() {
			wait = min(wait, max(at.Sub(now), 0))
		}
	}
	return wait
}

// look reads the hours and the pause, and tells the gateway and the gate what has changed.
func (r *runner) look(calls context.Context, f *following) {
	f.due = r.env.Now().Add(hoursEvery)
	r.readHours()
	was, h := f.hours, r.hoursNow()
	f.hours = h
	switch {
	case h.same(was):
	case !h.serves() && was.serves():
		r.relay.resting.Store(true)
		r.sendAvail(calls, f.codec, h.avail())
		_, quiet := f.door.shut(hoursRefusal(h))
		f.beside(calls, r.unloadOnce(quiet))
		r.say("%s", r.hoursText(h))
	case h.serves() && !was.serves():
		r.relay.resting.Store(false)
		f.door.open()
		r.sendAvail(calls, f.codec, h.avail())
		f.beside(calls, f.warm)
		r.say("%s", r.hoursText(h))
	default: // other hours, another time of the next change, or a pause for another reason
		if !h.serves() {
			f.door.tell(hoursRefusal(h))
		}
		r.sendAvail(calls, f.codec, h.avail())
		if h.manual != was.manual {
			r.say("%s", r.hoursText(h))
		} else {
			r.say("sharing hours: %s; %s", r.sharing, r.hoursText(h))
		}
	}
	// The grace is the hours' own: it runs from their end, whether or not the box is paused by hand too.
	if h.open {
		f.cutAt = time.Time{}
	} else if was.open && f.door.count() > 0 {
		f.cutAt = h.now.Add(r.env.PauseGrace)
	}
	if !f.cutAt.IsZero() && !h.now.Before(f.cutAt) {
		f.cutAt = time.Time{}
		f.door.cut()
	}
}

// shutDown ends the connection after ctx of follow ended. A stop at once closes it, so the box shows
// offline at once. A drain (r.aborted stays open) tells the gateway that the box is paused, answers each
// call that still comes with 503 and Retry-After, and closes the connection once the calls in flight
// end. The gateway's own limits end a call that runs long, with a cancel frame, so a drain waits no
// longer than the gateway would; r.aborted stops it at once. A grace that runs goes on.
func (r *runner) shutDown(calls context.Context, f *following) {
	r.stopping = true
	if r.stoppedAtOnce() {
		r.report(&event.ShuttingDown{Mode: event.ModeAbort, InFlight: f.door.count()})
		f.close()
		return
	}
	// Before the first refusal. A stop at once ends calls.
	r.sendAvail(calls, f.codec, &proto.Avail{State: proto.StatePaused, Reason: proto.ReasonDrain, Schedule: f.hours.info})
	n, quiet := f.door.shut(&refusal{msg: "box is shutting down", open: true, drained: true})
	r.report(&event.ShuttingDown{Mode: event.ModeDrain, InFlight: n})
	var grace <-chan time.Time // nil, which never fires, unless a grace runs
	if !f.cutAt.IsZero() {
		grace = r.env.HoursAfter(max(f.cutAt.Sub(r.env.Now()), 0))
	}
	for {
		select {
		case <-grace:
			f.door.cut()
			grace = nil
			continue
		case <-quiet:
		case <-r.aborted:
		case <-f.stop: // the connection ended first
			return
		}
		f.close()
		return
	}
}

// sendAvail tells the gateway a. ctx ends the wait on a connection that takes no frames.
func (r *runner) sendAvail(ctx context.Context, codec *proto.Codec, a *proto.Avail) {
	ctx, cancel := context.WithTimeout(ctx, sendTimeout)
	defer cancel()
	if err := codec.Send(ctx, proto.Frame{T: "avail", Avail: a}); err != nil {
		r.say("telling the gateway that the box is %s failed: %v", a.State, err)
	}
}
