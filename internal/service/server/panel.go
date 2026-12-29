package server

import (
	"encoding/json"
	"errors"
	"time"

	"miya/internal/async"
	svcproto "miya/internal/service/protocol"
	"miya/internal/textutil"
)

// preparePanel runs on the executor, where peer subscriptions are stable.
func (s *Service) preparePanel(caller *Peer, dispatch svcproto.PanelDispatch) (any, error) {
	request := dispatch.Request
	var window *Peer
	for _, peer := range s.peerList() {
		if !peer.panelWindow || peer.Wire != nil {
			continue
		}
		matches := peer.Sub == request.Thread
		if !matches && request.Layout != nil && peer.extraSubs[request.Thread] != nil {
			matches = true
		}
		if !matches {
			continue
		}
		if window != nil {
			return nil, errors.New("More than one Miya window is showing this conversation. Use a single window for panel tools.")
		}
		window = peer
	}
	if window == nil {
		return nil, errors.New("Open this conversation in a Miya desktop window on the service host to use its panels.")
	}
	var approval func() error
	if dispatch.Approval != nil {
		approval = dispatch.Approval()
	}
	return async.Reply(func() (any, error) {
		if approval != nil {
			if err := approval(); err != nil {
				return nil, err
			}
		}
		request.ID = textutil.NewID()
		request.Deadline = time.Now().Add(10 * time.Second)
		data, err := json.Marshal(svcproto.Envelope{Event: "panel", PanelRequest: &request})
		if err != nil {
			return nil, err
		}
		reply := make(chan svcproto.PanelResult, 1)
		window.panelReplies.Store(request.ID, reply)
		defer window.panelReplies.Delete(request.ID)
		if err := window.Write(data); err != nil {
			return nil, err
		}
		timer := time.NewTimer(time.Until(request.Deadline))
		defer timer.Stop()
		select {
		case result := <-reply:
			if result.Error != "" {
				return nil, errors.New(result.Error)
			}
			result.ID = ""
			return result, nil
		case <-window.ctx.Done():
			return nil, errors.New("The desktop window disconnected. Check the panel before retrying.")
		case <-caller.ctx.Done():
			return nil, svcproto.ErrClosed
		case <-timer.C:
			return nil, errors.New("The desktop window timed out. Check the panel before retrying.")
		}
	}), nil
}

func (p *Peer) acceptPanelResult(args json.RawMessage) error {
	var result svcproto.PanelResult
	if len(args) > 256<<10 || json.Unmarshal(args, &result) != nil || result.ID == "" {
		return errors.New("Invalid panel result")
	}
	if reply, ok := p.panelReplies.LoadAndDelete(result.ID); ok {
		reply.(chan svcproto.PanelResult) <- result
	}
	return nil
}
