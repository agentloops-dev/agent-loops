package controlplane

import (
	"encoding/json"
	"fmt"
	"hash/fnv"
	"sync"
	"sync/atomic"
	"time"

	"github.com/agentloops-dev/agent-loops/Go/internal/controllink"
	"github.com/agentloops-dev/agent-loops/Go/internal/controlplane/providers"
	"github.com/agentloops-dev/agent-loops/Go/wire"
)

// A host's calls on channel 0 run off its link's read loop (#6223). The loop must keep
// reading: coder/websocket answers a ping only while something reads, so one slow
// HostSaid (a store write on a slow disk, say) held every other line and the pong, and
// the host dropped the link after 20 s, sent its hello and its calls again, and stalled
// again.
const (
	// hostCallLanes is how many of one host's calls run at once. Each method has a lane of
	// its own, so one slow method holds only its own calls, and they are answered in the
	// order they came; past this many methods, a method shares a lane.
	hostCallLanes = 16
	// hostCallQueue is how many calls wait in one lane. A call past it is refused at once,
	// and the host asks again later, as it does for a store that does not answer.
	hostCallQueue = 64
	// hostCallBytes is how many bytes of params wait in one link's lanes together (#8201). A
	// count alone let 64 calls of 5 MB each wait in one lane, and four hosts held 810 MB on a
	// control plane of under 1 GB. A call past it is refused as one past the queue is.
	hostCallBytes = 16 << 20
	// slowHostCall is a call the log names, so the next slow handler shows by its method.
	slowHostCall = 2 * time.Second
)

type hostCall struct {
	id     json.RawMessage
	method string
	params json.RawMessage
	// key, when set, says the call waits by (method, key) in hostCalls.pending: the lane
	// holds a token, and a newer call of the same key takes the older one's place (#8201).
	key string
}

// coalesceKey is the key of a call that a newer one of the same key replaces while it
// waits, or "": a builds/sync is each repository's days, and the machine sends again the
// days that it has not seen taken.
func coalesceKey(method string, params json.RawMessage) string {
	if method != wire.CallBuildsSync.Name {
		return ""
	}
	var p struct {
		Repo string `json:"repo"`
	}
	if json.Unmarshal(params, &p) != nil {
		return ""
	}
	return method + " " + p.Repo
}

// hostCalls is one link's lanes, each started at its first call. They end with the link.
// Only the link's read loop calls take, so it needs no lock.
type hostCalls struct {
	r     *Router
	host  string
	gen   int64
	lanes []chan hostCall
	of    map[string]chan hostCall
	done  chan struct{}
	// parts holds a place for each part of a send that runs off its lane.
	parts chan struct{}
	// refused is how many calls were refused since the last one a lane took. Its log
	// lines go off the read loop (#6569): a write to a log file on a disk that is slow
	// held the loop, and the loop answers the pings.
	refused int
	// waiting is the bytes of params of the calls in the lanes; pending the call that waits
	// for each coalesced key (mu guards pending).
	waiting atomic.Int64
	mu      sync.Mutex
	pending map[string]hostCall
}

// startHostCalls makes the lanes for host's link gen.
func (r *Router) startHostCalls(host string, gen int64) *hostCalls {
	return &hostCalls{r: r, host: host, gen: gen, of: map[string]chan hostCall{}, pending: map[string]hostCall{}, done: make(chan struct{}),
		parts: make(chan struct{}, providers.SendPartsAtOnce)}
}

// lane is a method's lane: its own while there is room for one more, else one it shares.
func (c *hostCalls) lane(method string) chan hostCall {
	if lane, ok := c.of[method]; ok {
		return lane
	}
	if len(c.lanes) == hostCallLanes {
		h := fnv.New32a()
		_, _ = h.Write([]byte(method))
		return c.lanes[h.Sum32()%hostCallLanes]
	}
	lane := make(chan hostCall, hostCallQueue)
	c.lanes = append(c.lanes, lane)
	c.of[method] = lane
	go func() {
		for {
			select {
			case <-c.done:
				return
			case call := <-lane:
				if call.key != "" {
					c.mu.Lock()
					call = c.pending[call.key]
					delete(c.pending, call.key)
					c.mu.Unlock()
				}
				c.waiting.Add(-int64(len(call.params)))
				c.run(call)
			}
		}
	}()
	return lane
}

// run answers a call, a part of a send off the lane when there is a place for it, so the
// machine's next part, and its calls about other things, do not wait for its answer (#7120).
func (c *hostCalls) run(call hostCall) { //nolint:gocritic // hugeParam: a closure or goroutine keeps its copy
	if !providers.IsPart(call.method, call.params) {
		c.r.answerHost(c.host, c.gen, &call)
		return
	}
	select {
	case c.parts <- struct{}{}:
		go func() {
			defer func() { <-c.parts }()
			c.r.answerHost(c.host, c.gen, &call)
		}()
	default:
		c.r.answerHost(c.host, c.gen, &call)
	}
}

// take queues a call in its method's lane; false when that lane is full, the lanes hold too
// many bytes, or the link ended. A coalesced call takes the place of an older one of its key
// that still waits: that older call is the second answer, to be told it was replaced.
func (c *hostCalls) take(call hostCall) (bool, *hostCall) { //nolint:gocritic // hugeParam: it changes its own copy
	select {
	case <-c.done:
		return false, nil
	default:
	}
	size := int64(len(call.params))
	call.key = coalesceKey(call.method, call.params)
	if call.key == "" {
		if c.waiting.Load()+size > hostCallBytes {
			return false, nil
		}
		select {
		case c.lane(call.method) <- call:
			c.waiting.Add(size)
			return true, nil
		default:
			return false, nil
		}
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	old, replaced := c.pending[call.key]
	delta := size
	if replaced {
		delta -= int64(len(old.params))
	}
	if c.waiting.Load()+delta > hostCallBytes {
		return false, nil
	}
	if !replaced {
		select {
		case c.lane(call.method) <- hostCall{method: call.method, key: call.key}:
		default:
			return false, nil
		}
	}
	c.pending[call.key] = call
	c.waiting.Add(delta)
	if replaced {
		return true, &old
	}
	return true, nil
}

func (c *hostCalls) stop() { close(c.done) }

// noteTaken and noteRefused say a call went into a lane or was refused, and log the first
// refusal of a burst and, at its end, how many there were: two lines a burst at most, each
// written off the read loop.
func (c *hostCalls) noteTaken() {
	if c.refused == 0 {
		return
	}
	n := c.refused
	c.refused = 0
	go c.r.log(fmt.Sprintf("host %s: %d calls refused while a lane was %d behind", c.host, n, hostCallQueue))
}

func (c *hostCalls) noteRefused(method string) {
	c.refused++
	if c.refused == 1 {
		go c.r.log(fmt.Sprintf("host %s: %s refused; its calls are %d behind", c.host, method, hostCallQueue))
	}
}

// answerHost runs one call and answers it on the link it came on, not on a newer one.
func (r *Router) answerHost(host string, gen int64, call *hostCall) {
	began := time.Now()
	var result any
	var err error
	if call.method == wire.CallMachineMapReport.Name {
		result, err = r.acceptMapReport(host, gen, call.params)
	} else {
		result, err = r.handler.HostSaid(host, call.method, call.params)
	}
	if took := time.Since(began); took > slowHostCall {
		r.log(fmt.Sprintf("host %s: %s took %.1fs", host, call.method, took.Seconds()))
	}
	line := ""
	if err != nil {
		line = replyError(call.id, err)
	} else {
		line = reply(call.id, result)
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	if h := r.hosts[host]; h != nil && h.gen == gen {
		send := h.conn.Send
		if call.method == providers.MethodHostMachines && len(line) >= controllink.BulkLine {
			send = func(line string) bool { return sendBulk(h.conn, line) }
		}
		send(channelFrame(0, line))
	}
}

// hostBusy is the answer to a call its lane has no room for.
var hostBusy = fail(storeUnavailable, "The control plane is behind on this machine's calls. Ask again in a moment.")

// hostSuperseded is the answer to a call that a newer one of its repository replaced while
// it waited: the machine sends what it has not seen taken again.
var hostSuperseded = fail(storeUnavailable, "A newer send of the same repository replaced this one.")
