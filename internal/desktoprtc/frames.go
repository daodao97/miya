package desktoprtc

import (
	"context"
	"encoding/binary"
	"errors"
	"io"
)

const (
	maxFrame  = 2 << 20
	chunkSize = 16 << 10
)

var errFrame = errors.New("desktoprtc: invalid frame")

// The ordered data channel is one-way. The first message carries the total
// size followed by payload; subsequent messages consist of payload only.
// Blocking SCTP writes apply backpressure. Any interruption after starting a
// frame aborts this Peer so neither side can resume mid-frame.
func (p *Peer) Send(ctx context.Context, data []byte) error {
	if p.viewer || len(data) == 0 || len(data) > maxFrame {
		return errFrame
	}
	if err := p.begin(ctx); err != nil {
		return err
	}
	defer p.busy.Store(false)
	stop := context.AfterFunc(ctx, func() { p.cancel(ctx.Err()) })
	defer stop()
	first := make([]byte, 4+min(len(data), chunkSize-4))
	binary.BigEndian.PutUint32(first, uint32(len(data)))
	n := copy(first[4:], data)
	data = data[n:]
	for part := first; ; {
		n, err := p.dc.Write(part)
		if err != nil {
			return p.abort(ctx, err)
		}
		if n != len(part) {
			return p.abort(ctx, io.ErrShortWrite)
		}
		if len(data) == 0 {
			return nil
		}
		size := min(len(data), chunkSize)
		part, data = data[:size], data[size:]
	}
}

func (p *Peer) Receive(ctx context.Context) ([]byte, error) {
	if !p.viewer {
		return nil, errFrame
	}
	if err := p.begin(ctx); err != nil {
		return nil, err
	}
	defer p.busy.Store(false)
	stop := context.AfterFunc(ctx, func() { p.cancel(ctx.Err()) })
	defer stop()
	buf := make([]byte, chunkSize)
	var data []byte
	offset := 0
	for {
		n, text, err := p.dc.ReadDataChannel(buf)
		if err != nil {
			return nil, p.abort(ctx, err)
		}
		if text || n == 0 {
			return nil, p.abort(ctx, errFrame)
		}
		part := buf[:n]
		if data == nil {
			if n <= 4 {
				return nil, p.abort(ctx, errFrame)
			}
			size := binary.BigEndian.Uint32(part)
			if size == 0 || size > maxFrame {
				return nil, p.abort(ctx, errFrame)
			}
			data = make([]byte, size)
			part = part[4:]
		}
		if len(part) > len(data)-offset || (n < chunkSize && len(part) != len(data)-offset) {
			return nil, p.abort(ctx, errFrame)
		}
		offset += copy(data[offset:], part)
		if offset == len(data) {
			return data, nil
		}
	}
}

func (p *Peer) begin(ctx context.Context) error {
	if err := p.Wait(ctx); err != nil {
		return err
	}
	if !p.busy.CompareAndSwap(false, true) {
		return errors.New("desktoprtc: concurrent frame operation")
	}
	return nil
}

func (p *Peer) abort(ctx context.Context, err error) error {
	if ctx.Err() != nil {
		err = ctx.Err()
	}
	p.cancel(err)
	return err
}
