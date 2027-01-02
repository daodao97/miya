package server

import (
	"bufio"
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net"
	"os"
	"sync"
	"sync/atomic"
	"time"

	"miya/internal/async"
	"miya/internal/chat/model"
	mcpproto "miya/internal/mcp/protocol"
	"miya/internal/remote"
	"miya/internal/selfupdate"
	svcproto "miya/internal/service/protocol"
)

const (
	// serviceIdleTimeout is how long a service with no window and no running
	// turn waits before it exits.
	serviceIdleTimeout = 10 * time.Minute
	peerOutCapacity    = 64
	peerMaxQueued      = 64 << 20
	localWriteTimeout  = 10 * time.Second
	maxLocalLine       = remote.MaxLine
)

type Service struct {
	host          Host
	exec          *async.Executor
	mu            sync.Mutex
	peers         map[*Peer]bool
	Dirty         chan struct{}
	Quit          chan struct{}
	quitOnce      sync.Once
	exe           string
	exeTime       time.Time
	Updates       UpdateBackend
	updateWorking bool
	awake         *keepAwake

	// Owned by the executor.
	IdleSince    time.Time
	QuitWhenIdle bool
	IdleTimeout  time.Duration
	Persistent   bool
}

// svcPeer is a connected window.
type Peer struct {
	ctx      context.Context
	conn     net.Conn
	Wire     *remote.Conn
	queue    *peerQueue
	inflight atomic.Int32
	// A paired transport does not receive the window feed until it has
	// identified itself as a regular window, even during the handshake.
	remoteWindow atomic.Bool
	closed       atomic.Bool
	wmu          sync.Mutex

	// Owned by the executor: the subscribed conversation and what the
	// window has of it.
	Sub         int
	sent        map[int]uint64
	order       []int
	extraSubs   map[int]*peerSub
	lastState   []byte
	panelWindow bool
	agentGrant  bool // set by the listener before the first request
	agentOnly   bool
	agentStream *agentStream

	panelReplies sync.Map // delivery ID to chan svcproto.PanelResult
}

type peerSub struct {
	sent  map[int]uint64
	order []int
}

// peerQueue schedules outbound frames for a connected peer:
//   - ordered holds RPC replies and ordered events (messages, drafts, panel
//     requests) in FIFO order, always draining ahead of background state pushes
//     so submit/hello replies are never stuck behind large state snapshots.
//   - state holds only the single latest unsent state snapshot; newer snapshots
//     replace older unsent ones so slow remote links never disconnect on bursts.
type peerQueue struct {
	mu      sync.Mutex
	notify  chan struct{}
	ordered [][]byte
	state   []byte
	queued  int64
	closed  bool
}

func newPeerQueue() *peerQueue {
	return &peerQueue{notify: make(chan struct{}, 1)}
}

func (q *peerQueue) signal() {
	select {
	case q.notify <- struct{}{}:
	default:
	}
}

func (q *peerQueue) pushOrdered(data []byte) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	if len(q.ordered) >= peerOutCapacity || q.queued+int64(len(data)) > peerMaxQueued {
		return false
	}
	q.ordered = append(q.ordered, data)
	q.queued += int64(len(data))
	q.signal()
	return true
}

func (q *peerQueue) pushState(data []byte) bool {
	q.mu.Lock()
	defer q.mu.Unlock()
	if q.closed {
		return false
	}
	delta := int64(len(data)) - int64(len(q.state))
	if q.queued+delta > peerMaxQueued {
		return false
	}
	q.state = data
	q.queued += delta
	q.signal()
	return true
}

func (q *peerQueue) pop() ([]byte, bool) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if len(q.ordered) > 0 {
		data := q.ordered[0]
		q.ordered[0] = nil
		q.ordered = q.ordered[1:]
		if len(q.ordered) == 0 {
			q.ordered = nil
		}
		q.queued -= int64(len(data))
		return data, true
	}
	if q.state != nil {
		data := q.state
		q.state = nil
		q.queued -= int64(len(data))
		return data, true
	}
	return nil, false
}

func (q *peerQueue) len() int {
	q.mu.Lock()
	defer q.mu.Unlock()
	n := len(q.ordered)
	if q.state != nil {
		n++
	}
	return n
}

func (q *peerQueue) close() {
	q.mu.Lock()
	q.closed = true
	q.ordered = nil
	q.state = nil
	q.queued = 0
	q.mu.Unlock()
	q.signal()
}

func (p *Peer) closeTransport() {
	p.closed.Store(true)
	if p.queue != nil {
		p.queue.close()
	}
	if p.Wire != nil {
		_ = p.Wire.Close()
	} else if p.conn != nil {
		_ = p.conn.Close()
	}
}

func (p *Peer) Write(data []byte) error {
	if p.closed.Load() || (p.ctx != nil && p.ctx.Err() != nil) {
		return svcproto.ErrClosed
	}
	if p.Wire != nil || p.queue != nil {
		if p.queue != nil && p.queue.pushOrdered(data) {
			return nil
		}
		p.closeTransport()
		return svcproto.ErrClosed
	}
	return p.writeLocalDirect(data)
}

func (p *Peer) WriteState(data []byte) error {
	if p.closed.Load() || (p.ctx != nil && p.ctx.Err() != nil) {
		return svcproto.ErrClosed
	}
	if p.Wire != nil || p.queue != nil {
		if p.queue != nil && p.queue.pushState(data) {
			return nil
		}
		p.closeTransport()
		return svcproto.ErrClosed
	}
	return p.writeLocalDirect(data)
}

func (p *Peer) writeLocalDirect(data []byte) error {
	line := make([]byte, len(data)+1)
	copy(line, data)
	line[len(data)] = '\n'
	p.wmu.Lock()
	defer p.wmu.Unlock()
	_ = p.conn.SetWriteDeadline(time.Now().Add(localWriteTimeout))
	_, err := p.conn.Write(line)
	if err != nil {
		p.closeTransport()
	}
	return err
}

func readLocalLine(r *bufio.Reader, limit int) ([]byte, error) {
	var line []byte
	for {
		chunk, err := r.ReadSlice('\n')
		if len(line)+len(chunk) > limit {
			return nil, remote.ErrLineTooLong
		}
		if err == nil && len(line) == 0 {
			return chunk, nil
		}
		line = append(line, chunk...)
		if err == nil {
			return line, nil
		}
		if !errors.Is(err, bufio.ErrBufferFull) {
			return line, err
		}
	}
}

func (s *Service) MarkDirty() {
	select {
	case s.Dirty <- struct{}{}:
	default:
	}
}

func (s *Service) Serve(ln net.Listener) {
	for {
		conn, err := ln.Accept()
		if err != nil {
			return
		}
		go s.HandleConn(&Peer{conn: conn})
	}
}

func (s *Service) HandleConn(p *Peer) {
	ctx, cancel := context.WithCancel(context.Background())
	p.ctx = ctx
	if p.queue == nil {
		p.queue = newPeerQueue()
	}
	writerDone := make(chan struct{})
	if p.Wire != nil {
		go func() {
			defer close(writerDone)
			for {
				for {
					data, ok := p.queue.pop()
					if !ok {
						break
					}
					if p.Wire.Context().Err() != nil || ctx.Err() != nil {
						return
					}
					if err := p.Wire.Send(json.RawMessage(data)); err != nil {
						p.closeTransport()
						return
					}
				}
				select {
				case <-p.Wire.Context().Done():
					return
				case <-ctx.Done():
					return
				case <-p.queue.notify:
				}
			}
		}()
	} else {
		go func() {
			defer close(writerDone)
			for {
				for {
					data, ok := p.queue.pop()
					if !ok {
						break
					}
					if ctx.Err() != nil {
						return
					}
					line := make([]byte, len(data)+1)
					copy(line, data)
					line[len(data)] = '\n'
					_ = p.conn.SetWriteDeadline(time.Now().Add(localWriteTimeout))
					if _, err := p.conn.Write(line); err != nil {
						p.closeTransport()
						return
					}
				}
				select {
				case <-ctx.Done():
					return
				case <-p.queue.notify:
				}
			}
		}()
	}
	s.mu.Lock()
	s.peers[p] = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		delete(s.peers, p)
		s.mu.Unlock()
		cancel()
		p.closeTransport()
		<-writerDone
	}()
	var r *bufio.Reader
	if p.Wire == nil {
		r = bufio.NewReaderSize(p.conn, 64<<10)
	}
	for {
		var line []byte
		var err error
		if p.Wire != nil {
			_ = p.Wire.SetReadDeadline(time.Now().Add(time.Minute))
			err = p.Wire.Receive((*json.RawMessage)(&line))
		} else {
			line, err = readLocalLine(r, maxLocalLine)
		}
		if len(bytes.TrimSpace(line)) > 0 {
			var req svcproto.Request
			if json.Unmarshal(line, &req) == nil {
				s.request(p, req)
			}
		}
		if err != nil {
			return
		}
	}
}

func publishAfterRequest(op string) bool {
	switch op {
	case "submit", svcproto.PairedSubmitOp, "dequeue", "splitQueue", "combineQueue", "steerQueued", "drainQueue":
		return true
	}
	return false
}

func (s *Service) request(p *Peer, req svcproto.Request) {
	if req.ID == 0 {
		s.exec.Push(func() {
			_, err := s.Handle(p, req)
			if err == nil && publishAfterRequest(req.Op) {
				s.publishState()
			}
		})
		return
	}
	if p.Wire != nil && p.inflight.Add(1) > 32 {
		p.inflight.Add(-1)
		p.Wire.Close()
		return
	}
	releaseInflight := func() {
		if p.Wire != nil {
			p.inflight.Add(-1)
		}
	}
	s.exec.Push(func() {
		res, err := s.Handle(p, req)
		if d, ok := res.(async.Reply); ok && err == nil {
			// Work that waits on other programs runs off the executor.
			done := make(chan svcproto.Envelope, 1)
			go func() {
				res, err := d()
				done <- svcReply(req, res, err)
			}()
			go func() {
				defer releaseInflight()
				var disconnected <-chan struct{}
				if p.Wire != nil {
					disconnected = p.Wire.Context().Done()
				} else if p.ctx != nil {
					disconnected = p.ctx.Done()
				}
				select {
				case msg := <-done:
					if data, err := json.Marshal(msg); err == nil {
						_ = p.Write(data)
					}
				case <-disconnected:
				case <-s.Quit:
				}
			}()
			return
		}
		defer releaseInflight()
		// Queue the RPC reply ahead of any state broadcast so a remote caller
		// receives its submit/hello acknowledgement immediately instead of
		// waiting behind a large uncompressed state snapshot.
		if data, merr := json.Marshal(svcReply(req, res, err)); merr == nil {
			_ = p.Write(data)
		}
		if err == nil && publishAfterRequest(req.Op) {
			s.publishState()
		}
	})
}

// svcReply is the reply to a request.
func svcReply(req svcproto.Request, res any, err error) svcproto.Envelope {
	msg := svcproto.Envelope{ID: req.ID}
	if err != nil {
		msg.Error = err.Error()
	} else if res != nil {
		msg.Result, _ = json.Marshal(res)
	}
	return msg
}

// handle runs a window's request on the executor.
func (s *Service) peerList() []*Peer {
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Peer, 0, len(s.peers))
	for p := range s.peers {
		out = append(out, p)
	}
	return out
}

// A change publishes publishDelay after it, gathering the changes that
// follow; changes that keep coming, as a streaming reply's, publish at most
// once every publishGap, which still reads as smooth text but costs every
// window (a JSON snapshot, a rebuilt view) far fewer frames.
const (
	publishDelay = 30 * time.Millisecond
	publishGap   = 80 * time.Millisecond
)

// publishLoop sends what changed, as publishDelay and publishGap pace it.
func (s *Service) PublishLoop() {
	var last time.Time
	for {
		select {
		case <-s.Quit:
			return
		case <-s.Dirty:
		}
		wait := publishDelay
		if gap := publishGap - time.Since(last); gap > wait {
			wait = gap
		}
		t := time.NewTimer(wait)
		select {
		case <-s.Quit:
			t.Stop()
			return
		case <-t.C:
		}
		last = time.Now()
		s.exec.Push(s.publish)
	}
}

func (s *Service) publish() {
	s.publishState()
	for _, p := range s.peerList() {
		if p.Wire != nil && !p.remoteWindow.Load() {
			continue
		}
		if p.Sub != 0 {
			s.publishMessages(p)
		}
		for id, sub := range p.extraSubs {
			if id == 0 || id == p.Sub {
				continue
			}
			s.publishExtraMessages(p, id, sub)
		}
	}
}

func (s *Service) publishState() {
	s.updateKeepAwake()
	st := s.host.SnapshotState()
	data, err := json.Marshal(svcproto.Envelope{Event: "state", State: &st})
	if err != nil {
		return
	}
	for _, p := range s.peerList() {
		if p.Wire != nil && !p.remoteWindow.Load() {
			continue
		}
		if !bytes.Equal(p.lastState, data) {
			if p.WriteState(data) == nil {
				p.lastState = data
			}
		}
	}
}

func (s *Service) publishMessages(p *Peer) {
	t := s.host.ConversationThread(p.Sub)
	if t.ID == 0 {
		return
	}
	if update, ok := p.Diff(t); ok {
		if data, err := json.Marshal(svcproto.Envelope{Event: "messages", Messages: &update}); err == nil {
			_ = p.Write(data)
		}
	}
}

func (s *Service) publishExtraMessages(p *Peer, id int, sub *peerSub) {
	t := s.host.ConversationThread(id)
	if t.ID == 0 {
		return
	}
	if update, ok := diffPeerSub(sub, t); ok {
		if data, err := json.Marshal(svcproto.Envelope{Event: "messages", Messages: &update}); err == nil {
			_ = p.Write(data)
		}
	}
}

// diff is the update that brings the window's copy of t up to date, and
// whether there is one; it records the update as sent.
func (p *Peer) Diff(t model.Thread) (svcproto.ThreadMessages, bool) {
	sub := peerSub{sent: p.sent, order: p.order}
	update, ok := diffPeerSub(&sub, t)
	p.sent, p.order = sub.sent, sub.order
	return update, ok
}

func diffPeerSub(sub *peerSub, t model.Thread) (svcproto.ThreadMessages, bool) {
	update := svcproto.ThreadMessages{Thread: t.ID, Reset: sub.sent == nil}
	if update.Reset {
		sub.sent = map[int]uint64{}
	}
	same := len(t.Messages) == len(sub.order)
	update.Order = make([]int, len(t.Messages))
	for i, m := range t.Messages {
		update.Order[i] = m.ID
		if same && sub.order[i] != m.ID {
			same = false
		}
		if fp := svcproto.MessageFingerprint(m); sub.sent[m.ID] != fp {
			sub.sent[m.ID] = fp
			update.Changed = append(update.Changed, m)
		}
	}
	if !update.Reset && same && len(update.Changed) == 0 {
		return svcproto.ThreadMessages{}, false
	}
	sub.order = update.Order
	return update, true
}

// draftReturned gives a message that could not be sent to every window;
// the one showing its conversation puts it back in its composer.
func (s *Service) DraftReturned(id int, text string, attachments []string) {
	data, err := json.Marshal(svcproto.Envelope{Event: "draft", Draft: &svcproto.Draft{Thread: id, Text: text, Attachments: attachments}})
	if err != nil {
		return
	}
	for _, p := range s.peerList() {
		if p.Wire != nil && !p.remoteWindow.Load() {
			continue
		}
		_ = p.Write(data)
	}
}

// watchIdle ends the service once nothing needs it.
func (s *Service) watchIdle(every time.Duration) {
	t := time.NewTicker(every)
	defer t.Stop()
	for {
		select {
		case <-s.Quit:
			return
		case <-t.C:
		}
		s.exec.Push(s.CheckIdle)
	}
}

func (s *Service) CheckIdle() {
	s.updateKeepAwake()
	busy := s.Busy()
	if s.QuitWhenIdle && !busy {
		s.Stop()
		return
	}
	if s.Persistent || busy || len(s.peerList()) > 0 || s.host.ServiceKeepAlive() {
		s.IdleSince = time.Time{}
		return
	}
	if s.IdleSince.IsZero() {
		s.IdleSince = time.Now()
	} else if time.Since(s.IdleSince) >= s.IdleTimeout {
		s.Stop()
	}
}

func (s *Service) updateKeepAwake() {
	if s.awake == nil {
		return
	}
	needed := s.Busy()
	if !needed {
		if ka, ok := s.host.(interface{ ServiceKeepAwake() bool }); ok {
			needed = ka.ServiceKeepAwake()
		}
	}
	s.awake.Set(needed)
}

// snapshotState is the state windows show, without messages.

func New(host Host, ex *async.Executor) *Service {
	return &Service{host: host, exec: ex, peers: map[*Peer]bool{}, Dirty: make(chan struct{}, 1), Quit: make(chan struct{}), IdleTimeout: serviceIdleTimeout, awake: newKeepAwake()}
}
func (s *Service) SetExecutable(path string, at time.Time) { s.exe, s.exeTime = path, at }
func (s *Service) Stop() {
	s.quitOnce.Do(func() {
		s.awake.Release()
		s.host.ServiceStop()
		close(s.Quit)
	})
}
func (s *Service) Busy() bool {
	return s.updateWorking || s.Updates != nil && s.Updates.Busy() || s.host.ServiceBusy()
}
func (s *Service) Handle(p *Peer, req svcproto.Request) (any, error) {
	if p != nil && p.agentOnly {
		return s.handleAgent(p, req)
	}
	if p != nil && p.agentGrant && req.Op != svcproto.AgentHelloOp {
		return nil, fmt.Errorf("%s", svcproto.AgentOnlyMessage)
	}
	// A connectivity check stops after hello. Do not subscribe that probe to
	// snapshots or drafts, even when it holds full workspace permissions.
	if p != nil && p.Wire != nil && req.Op != "hello" && req.Op != svcproto.AgentHelloOp {
		p.remoteWindow.Store(true)
	}
	switch req.Op {
	case svcproto.AgentHelloOp:
		if p == nil || p.Wire == nil || p.ctx == nil || p.remoteWindow.Load() || req.ID == 0 {
			return nil, fmt.Errorf("Agent connection requires a paired device")
		}
		p.agentOnly = true
		return s.handleAgent(p, req)
	case svcproto.AgentTurnOp, svcproto.AgentCatalogOp, svcproto.AgentToolReplyOp:
		return nil, fmt.Errorf("Expected a dedicated agent connection")
	case svcproto.PairedSubmitOp:
		if p == nil || p.Wire != nil || req.ID == 0 {
			return nil, fmt.Errorf("Choose the agent device from the project computer")
		}
		return s.host.ServiceRequest(req)
	case svcproto.PanelRegisterOp:
		p.panelWindow = true
		return nil, nil
	case svcproto.PanelResultOp:
		return nil, p.acceptPanelResult(req.Args)
	case mcpproto.PanelOp, mcpproto.PanelControlOp, mcpproto.LayoutOp, mcpproto.LayoutControlOp:
		if p == nil || p.ctx == nil || req.ID == 0 {
			return nil, fmt.Errorf("Invalid panel tool transport")
		}
		req.Context = p.ctx
		action, err := s.host.ServiceRequest(req)
		if err != nil {
			return nil, err
		}
		panel, ok := action.(svcproto.PanelDispatch)
		if !ok {
			return nil, fmt.Errorf("Invalid panel tool action")
		}
		return s.preparePanel(p, panel)
	case mcpproto.UIOp:
		if p == nil || p.ctx == nil || req.ID == 0 || p.Wire != nil {
			return nil, fmt.Errorf("Invalid transport for UI")
		}
		req.Context = p.ctx
		return s.host.ServiceRequest(req)
	case mcpproto.RemoteWorkOp, svcproto.RemoteWorkRunOp:
		if p == nil || p.ctx == nil || req.ID == 0 || (req.Op == mcpproto.RemoteWorkOp) != (p.Wire == nil) {
			return nil, fmt.Errorf("Invalid transport for remote work")
		}
		req.Context = p.ctx
		if req.Op == svcproto.RemoteWorkRunOp {
			req.Context = p.Wire.Context()
		}
		return s.host.ServiceRequest(req)
	case "hello":
		if p != nil && p.Wire != nil && len(req.Args) > 0 {
			var ci svcproto.ClientIdentity
			if json.Unmarshal(req.Args, &ci) == nil {
				kind := ci.Kind
				if kind == "" {
					kind = "desktop"
				}
				p.Wire.ReportMeta(remote.PeerMeta{
					ClientID: ci.ID,
					Name:     ci.Name,
					Kind:     kind,
					OS:       ci.OS,
					Probe:    ci.Probe,
				})
			}
		}
		return svcproto.Hello{Release: selfupdate.Version(), SelfUpdate: s.Updates != nil, Version: svcproto.Version, Exe: s.exe, ExeTime: s.exeTime, PID: os.Getpid(), Busy: s.Busy(), Remote: s.Persistent}, nil
	case "miyaUpdate":
		return s.handleUpdate(req.Args)
	case "state":
		return s.host.SnapshotState(), nil
	case "subscribe":
		var id int
		_ = json.Unmarshal(req.Args, &id)
		p.Sub, p.sent, p.order = id, nil, nil
		s.MarkDirty()
		return nil, nil
	case "subscribeExtra":
		var ids []int
		_ = json.Unmarshal(req.Args, &ids)
		next := make(map[int]*peerSub, len(ids))
		for _, id := range ids {
			if id <= 0 {
				continue
			}
			if existing := p.extraSubs[id]; existing != nil {
				next[id] = existing
				continue
			}
			next[id] = &peerSub{}
			// Trigger history load for unopened threads placed in split panes.
			if t := s.host.ConversationThread(id); t.ID != 0 && !t.HistoryLoaded && !t.Loading {
				if raw, err := json.Marshal(id); err == nil {
					_, _ = s.host.ServiceRequest(svcproto.Request{Op: "open", Args: raw})
				}
			}
		}
		p.extraSubs = next
		s.MarkDirty()
		return nil, nil
	case "quit":
		if s.updateWorking {
			return nil, fmt.Errorf("Miya is installing an update; wait for installation to finish")
		}
		s.Stop()
		return nil, nil
	case "quitWhenIdle":
		s.QuitWhenIdle = true
		s.host.ServicePause()
		if !s.Busy() {
			s.Stop()
		}
		return nil, nil
	default:
		result, err := s.host.ServiceRequest(req)
		if req.Op == "desktop-read" {
			s.MarkDirty()
		}
		return result, err
	}
}
