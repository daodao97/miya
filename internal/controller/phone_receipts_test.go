package controller

import (
	"fmt"
	"testing"

	"miya/internal/remote"
)

func TestPhoneReceiptAcrossConnections(t *testing.T) {
	c := new(Controller)
	var reply remote.Frame
	session := func() *phoneSession {
		return &phoneSession{c: c, send: func(f remote.Frame) bool { reply = f; return true }}
	}
	req := remote.Request{Op: "send", RequestID: "first", Project: "/demo", Text: "hello"}
	a, b := session(), session()
	if !a.onSend(req) || a.pending == nil {
		t.Fatal("not reserved")
	}
	if !b.onSend(req) || b.pending != nil || reply.Error == "" {
		t.Fatal("concurrent duplicate accepted")
	}
	c.phoneReceipts.finish(req.RequestID, 42)
	c.phoneReceipts.finish(req.RequestID, 0) // late disconnect
	if !b.onSendReceipt(remote.Request{RequestID: "first"}) || reply.Thread != 42 || reply.RequestID != "first" {
		t.Fatal(reply)
	}
	if !b.onSend(req) || reply.Thread != 42 || b.pending != nil {
		t.Fatal("retried a confirmed send")
	}
	req.ProfileID = "other"
	if !b.onSend(req) || reply.Error == "" || reply.Thread != 0 || b.pending != nil {
		t.Fatal("same ID rebound to another profile")
	}
	if !b.onSendReceipt(remote.Request{RequestID: "missing"}) || reply.Thread != 0 {
		t.Fatal("fabricated receipt")
	}
}

func TestReceiptBoundAndUploadIdentity(t *testing.T) {
	var book phoneReceipts
	req := remote.Request{Images: []remote.Image{{Name: "one.png", Data: []byte("a")}}}
	d := phoneSendDigest(req)
	req.Images[0].ID = "fresh-transfer"
	if phoneSendDigest(req) != d {
		t.Fatal("transport ID changed identity")
	}
	req.Images[0].Data = []byte("b")
	if phoneSendDigest(req) == d {
		t.Fatal("attachment not bound")
	}
	book.reserve("active", d)
	for i := 1; i <= maxPhoneReceipts; i++ {
		id := fmt.Sprint(i)
		if ok, _ := book.reserve(id, d); !ok {
			t.Fatal(i)
		}
		book.finish(id, i)
	}
	if _, ok := book.lookup("1"); ok {
		t.Fatal("old receipt not evicted")
	}
	if _, ok := book.lookup("active"); !ok {
		t.Fatal("in-flight reservation evicted")
	}
	book.finish("active", 0)
	if ok, _ := book.reserve("active", d); !ok {
		t.Fatal("could not retry refused message")
	}
}
