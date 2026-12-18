package controller

import (
	"crypto/rand"
	"encoding/hex"
	"sync"
	"time"

	"miya/internal/chat/model"
	phoneproto "miya/internal/phone/protocol"
	phoneserver "miya/internal/phone/server"
	"miya/internal/remote"
)

const (
	phoneSessionResumeTTL   = 5 * time.Minute
	maxParkedPhoneSessions  = 16
	maxSessionReplayFrames  = 128
	maxSessionReplayBytes   = 2 << 20
	phoneResumeGraceWait    = 120 * time.Millisecond
)

func newPhoneSessionID() string {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return ""
	}
	return hex.EncodeToString(b[:])
}

func isSequencedPhoneFrame(typ string) bool {
	switch typ {
	case "state", "state-delta", "thread", "sent", "read", "notice", "responded", "action":
		return true
	default:
		return false
	}
}

type parkedPhoneSession struct {
	sessionID         string
	seq               uint64
	ring              []remote.Frame
	ringBytes         int
	stateDeltaEnabled bool
	hasLastStateVal   bool
	lastState         []byte
	lastStateVal      phoneproto.State
	sync              *phoneserver.ThreadSync
	sub               int
	subscription      remote.Request
	lastRevision      int
	lastTaskRevision  uint64
	read              *model.Thread
	fetched           bool
	deviceID          string
	parkedAt          time.Time
}

type phoneSessionStore struct {
	mu      sync.Mutex
	entries map[string]*parkedPhoneSession
	order   []string
}

func (s *phoneSessionStore) hasParked(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	return len(s.entries) > 0
}

func (s *phoneSessionStore) pruneLocked(now time.Time) {
	if len(s.entries) == 0 {
		return
	}
	kept := s.order[:0]
	for _, id := range s.order {
		e := s.entries[id]
		if e == nil {
			continue
		}
		if now.Sub(e.parkedAt) > phoneSessionResumeTTL {
			delete(s.entries, id)
			continue
		}
		kept = append(kept, id)
	}
	s.order = kept
}

func (s *phoneSessionStore) park(ps *phoneSession, now time.Time) {
	if ps == nil {
		return
	}
	ps.seqMu.Lock()
	sessionID := ps.sessionID
	seq := ps.seq
	ringCopy := append([]remote.Frame(nil), ps.ring...)
	ringBytes := ps.ringBytes
	ps.seqMu.Unlock()
	if sessionID == "" || seq == 0 {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	if s.entries == nil {
		s.entries = make(map[string]*parkedPhoneSession)
	}
	if _, exists := s.entries[sessionID]; !exists {
		if len(s.order) >= maxParkedPhoneSessions {
			evict := s.order[0]
			s.order = s.order[1:]
			delete(s.entries, evict)
		}
		s.order = append(s.order, sessionID)
	}
	s.entries[sessionID] = &parkedPhoneSession{
		sessionID:         sessionID,
		seq:               seq,
		ring:              ringCopy,
		ringBytes:         ringBytes,
		stateDeltaEnabled: ps.stateDeltaEnabled,
		hasLastStateVal:   ps.hasLastStateVal,
		lastState:         append([]byte(nil), ps.lastState...),
		lastStateVal:      ps.lastStateVal,
		sync:              ps.sync,
		sub:               ps.sub,
		subscription:      ps.subscription,
		lastRevision:      ps.lastRevision,
		lastTaskRevision:  ps.lastTaskRevision,
		read:              ps.read,
		fetched:           ps.fetched,
		deviceID:          ps.deviceID,
		parkedAt:          now,
	}
}

func (s *phoneSessionStore) take(sessionID string, now time.Time) (*parkedPhoneSession, bool) {
	if sessionID == "" {
		return nil, false
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	s.pruneLocked(now)
	entry, ok := s.entries[sessionID]
	if !ok || entry == nil {
		return nil, false
	}
	delete(s.entries, sessionID)
	for i, id := range s.order {
		if id == sessionID {
			s.order = append(s.order[:i], s.order[i+1:]...)
			break
		}
	}
	return entry, true
}

func (ps *phoneSession) assignAndRecordSeq(f *remote.Frame) {
	if ps == nil || !isSequencedPhoneFrame(f.Type) {
		return
	}
	ps.seqMu.Lock()
	ps.seq++
	f.Seq = ps.seq
	size := len(f.Data) + 64
	ps.ring = append(ps.ring, *f)
	ps.ringBytes += size
	for len(ps.ring) > maxSessionReplayFrames || (len(ps.ring) > 1 && ps.ringBytes > maxSessionReplayBytes) {
		dropped := ps.ring[0]
		ps.ring[0] = remote.Frame{}
		ps.ring = ps.ring[1:]
		ps.ringBytes -= len(dropped.Data) + 64
	}
	ps.seqMu.Unlock()
}

func (ps *phoneSession) ackReplaySeq(ackSeq uint64) {
	if ps == nil || ackSeq == 0 {
		return
	}
	ps.seqMu.Lock()
	defer ps.seqMu.Unlock()
	if len(ps.ring) == 0 {
		return
	}
	trim := 0
	for trim < len(ps.ring) && ps.ring[trim].Seq <= ackSeq {
		ps.ringBytes -= len(ps.ring[trim].Data) + 64
		ps.ring[trim] = remote.Frame{}
		trim++
	}
	if trim > 0 {
		ps.ring = ps.ring[trim:]
	}
}

func (p *parkedPhoneSession) framesSince(resumeSeq uint64) ([]remote.Frame, bool) {
	if resumeSeq > p.seq {
		return nil, false
	}
	if resumeSeq == p.seq {
		return nil, true
	}
	if len(p.ring) == 0 || p.ring[0].Seq > resumeSeq+1 {
		return nil, false
	}
	for i := range p.ring {
		if p.ring[i].Seq == resumeSeq+1 {
			return append([]remote.Frame(nil), p.ring[i:]...), true
		}
	}
	return nil, false
}
