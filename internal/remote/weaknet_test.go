package remote

import (
	"bytes"
	"context"
	"crypto/tls"
	"errors"
	"net"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
)

func TestPriorityMutexStrictLaneOrdering(t *testing.T) {
	var pm priorityMutex
	pm.Lock(LaneBulk) // Hold lock while queuing contended writers.

	var mu sync.Mutex
	var order []string
	ready := make(chan struct{}, 5)
	var wg sync.WaitGroup

	enqueue := func(name string, lane WriteLane) {
		wg.Add(1)
		go func() {
			// Signal just before blocking on Lock.
			ready <- struct{}{}
			pm.Lock(lane)
			mu.Lock()
			order = append(order, name)
			mu.Unlock()
			pm.Unlock()
			wg.Done()
		}()
	}

	enqueue("bulk-1", LaneBulk)
	<-ready
	time.Sleep(5 * time.Millisecond)
	enqueue("interactive-1", LaneInteractive)
	<-ready
	time.Sleep(5 * time.Millisecond)
	enqueue("bulk-2", LaneBulk)
	<-ready
	time.Sleep(5 * time.Millisecond)
	enqueue("urgent-1", LaneUrgent)
	<-ready
	time.Sleep(5 * time.Millisecond)
	enqueue("urgent-2", LaneUrgent)
	<-ready
	time.Sleep(5 * time.Millisecond)

	pm.Unlock()
	wg.Wait()

	got := strings.Join(order, ",")
	want := "urgent-1,urgent-2,interactive-1,bulk-1,bulk-2"
	if got != want {
		t.Fatalf("priority wake order = %s, want %s", got, want)
	}
}

func TestReplayWindow1024SlidingAndAntiReplay(t *testing.T) {
	var w replayWindow
	if w.accept(0) {
		t.Fatal("accepted seq 0")
	}
	if !w.accept(1) || w.accept(1) {
		t.Fatal("failed basic accept/replay on seq 1")
	}
	if !w.accept(1000) || w.accept(1000) {
		t.Fatal("failed jump to 1000")
	}
	// Out-of-order within 1024 window is accepted once, then rejected on replay.
	if !w.accept(500) || w.accept(500) {
		t.Fatal("failed out-of-order within window")
	}
	// Advance past 1024 window; seq 2 must now be too old.
	if !w.accept(2050) {
		t.Fatal("failed advance to 2050")
	}
	if w.accept(2) || w.accept(1026) {
		t.Fatal("accepted sequence outside 1024 replay window")
	}
	if !w.accept(1027) || w.accept(1027) {
		t.Fatal("rejected valid boundary sequence 1027 inside 1024 window")
	}
}

func TestLANUDPEncryptedDatagramAndRoaming(t *testing.T) {
	addr, link := testPairLink(t)
	serverPub, psk, err := lanCredentials(addr)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := generateLANCertificate()
	if err != nil {
		t.Fatal(err)
	}

	serverFlows := make(chan net.Conn, 2)
	hub := startLANUDPHub(0, func(c net.Conn) {
		serverFlows <- c
	})
	if hub == nil {
		t.Fatal("startLANUDPHub returned nil")
	}
	defer hub.close()

	ln, err := net.Listen("tcp4", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer ln.Close()

	tlsCfg := &tls.Config{
		MinVersion:   tls.VersionTLS13,
		MaxVersion:   tls.VersionTLS13,
		Certificates: []tls.Certificate{cert},
	}
	go func() {
		for {
			raw, err := ln.Accept()
			if err != nil {
				return
			}
			go func(c net.Conn) {
				nc, stream, ekm, err := acceptLANWithEKM(c, tlsCfg, serverPub, psk, lanUDPAuthLabel, 64)
				if err != nil {
					return
				}
				switch stream {
				case lanStreamPhone:
					conn := newConn(nc, nil)
					conn.transport = "lan"
					_ = conn.Send(Frame{Type: "hello", Version: ProtocolVersion, DesktopUDP: true})
				case lanStreamUDP:
					serveLANUDPBootstrap(nc, ekm, hub)
				default:
					nc.Close()
				}
			}(raw)
		}
	}()

	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	conn, err := ConnectWithOptions(ctx, link, ConnectOptions{LANAddrs: []string{ln.Addr().String()}})
	if err != nil {
		t.Fatalf("ConnectWithOptions: %v", err)
	}
	defer conn.Close()

	clientUDP, err := conn.DialDesktopUDP(ctx)
	if err != nil {
		t.Fatalf("DialDesktopUDP: %v", err)
	}
	defer clientUDP.Close()

	var serverUDP net.Conn
	select {
	case serverUDP = <-serverFlows:
	case <-ctx.Done():
		t.Fatal("server did not receive LAN UDP flow")
	}
	defer serverUDP.Close()

	// Inject garbage unauthenticated UDP packets to the hub port; they must be ignored.
	rogue, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(hub.port)})
	if err == nil {
		_, _ = rogue.Write(bytes.Repeat([]byte{0xde, 0xad}, 40))
		rogue.Close()
	}

	payload := []byte("encrypted-video-fec-shard-1120B")
	if _, err := clientUDP.Write(payload); err != nil {
		t.Fatalf("clientUDP.Write: %v", err)
	}
	buf := make([]byte, 1500)
	_ = serverUDP.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err := serverUDP.Read(buf)
	if err != nil || !bytes.Equal(buf[:n], payload) {
		t.Fatalf("serverUDP.Read = (%q, %v), want %q", buf[:n], err, payload)
	}

	reply := []byte("server-to-client-frame-shard")
	if _, err := serverUDP.Write(reply); err != nil {
		t.Fatalf("serverUDP.Write: %v", err)
	}
	_ = clientUDP.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err = clientUDP.Read(buf)
	if err != nil || !bytes.Equal(buf[:n], reply) {
		t.Fatalf("clientUDP.Read = (%q, %v), want %q", buf[:n], err, reply)
	}

	// Simulate NAT port rebind (0-RTT roaming): send next authenticated packet from a brand new UDP socket.
	cu := clientUDP.(*lanClientUDPConn)
	rebound, err := net.DialUDP("udp", nil, &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1), Port: int(hub.port)})
	if err != nil {
		t.Fatal(err)
	}
	defer rebound.Close()
	roamMsg := []byte("roamed-packet-from-new-port")
	roamWire := sealUDPDatagram(nil, cu.sendAEAD, cu.flowID, cu.sendSeq.Add(1), roamMsg)
	if _, err := rebound.Write(roamWire); err != nil {
		t.Fatal(err)
	}
	_ = serverUDP.SetReadDeadline(time.Now().Add(2 * time.Second))
	n, err = serverUDP.Read(buf)
	if err != nil || !bytes.Equal(buf[:n], roamMsg) {
		t.Fatalf("server did not accept roamed packet: %v", err)
	}
	// Server reply must now automatically route to the rebound UDP socket!
	afterRoam := []byte("reply-to-new-roamed-port")
	if _, err := serverUDP.Write(afterRoam); err != nil {
		t.Fatal(err)
	}
	_ = rebound.SetReadDeadline(time.Now().Add(2 * time.Second))
	rn, err := rebound.Read(buf)
	if err != nil {
		t.Fatalf("rebound socket did not receive reply: %v", err)
	}
	_, _, plain, ok := openUDPDatagram(nil, cu.recvAEAD, buf[:rn])
	if !ok || !bytes.Equal(plain, afterRoam) {
		t.Fatalf("rebound reply = (%q, %v), want %q", plain, ok, afterRoam)
	}
}

func TestCustomDERPParsingPersistenceAndRelayURL(t *testing.T) {
	dir := t.TempDir()
	hash := strings.Repeat("ab", 32)
	cfg := CustomDERP{
		URL: "https://203.0.113.10:8443?stun=3479&certSha256=" + hash,
	}
	if err := SaveCustomDERP(dir, cfg); err != nil {
		t.Fatalf("SaveCustomDERP: %v", err)
	}
	region, err := LoadCustomDERP(dir)
	if err != nil || region == nil {
		t.Fatalf("LoadCustomDERP = (%+v, %v)", region, err)
	}
	if region.RegionID != customDERPRegionID || len(region.Nodes) != 1 {
		t.Fatalf("unexpected region: %+v", region)
	}
	node := region.Nodes[0]
	if node.HostName != "203.0.113.10" || node.IPv4 != "203.0.113.10" || node.DERPPort != 8443 || node.STUNPort != 3479 || node.CertName != "sha256-raw:"+hash {
		t.Fatalf("unexpected node: %+v", node)
	}
	if err := SaveCustomDERP(dir, CustomDERP{}); err != nil {
		t.Fatalf("clear SaveCustomDERP: %v", err)
	}
	if cleared, err := LoadCustomDERP(dir); err != nil || cleared != nil {
		t.Fatalf("expected cleared DERP, got (%+v, %v)", cleared, err)
	}
}

func TestDefaultCellularLossPreservesDirectPathUntilSevereBlackhole(t *testing.T) {
	resetRelayTestState(t)
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()

	var step atomic.Int32
	switched := make(chan struct{}, 1)
	go runPathHealthMonitor(ctx, pathProbeConfig{
		initialDelay:  0,
		checkInterval: 5 * time.Millisecond,
		measureAgain:  5 * time.Millisecond,
		lossyPercent:  pathLossyPercent,
		confirmBursts: pathConfirmBursts,
		cleanToTrust:  1,
		echoUDP:       true,
		ping:          func(context.Context) (bool, error) { return true, nil },
		measureLoss: func(context.Context) (int, error) {
			switch step.Add(1) {
			case 1, 2, 3:
				return 25, nil // 25% cellular packet loss must NOT force DERP
			default:
				return 75, nil // 75% sustained MTU blackhole across 3 bursts forces DERP
			}
		},
		onSwitchRelay: func() { switched <- struct{}{} },
	})

	select {
	case <-switched:
	case <-time.After(2 * time.Second):
		t.Fatal("did not switch on 75% blackhole loss")
	}
	if got := step.Load(); got < 6 {
		t.Fatalf("switched too early at measure step %d (25%% loss should not have switched)", got)
	}
}

func TestNormalizeLANAddrsSupportsIPv6ULAAndRejectsPublicIPv6(t *testing.T) {
	got := NormalizeLANAddrs([]string{
		"[fd12:3456:789a::1]:42430",
		"[2001:4860:4860::8888]:42430", // public IPv6 rejected
		"[fe80::1]:42430",              // link-local without zone rejected
		"[::1]:42430",                  // loopback accepted
	})
	want := "[fd12:3456:789a::1]:42430,[::1]:42430"
	if strings.Join(got, ",") != want {
		t.Fatalf("NormalizeLANAddrs IPv6 = %v, want %s", got, want)
	}
}

func TestIsBeforeControlWriteClassification(t *testing.T) {
	err := preControlSendError{errors.New("upload interrupted")}
	if !IsBeforeControlWrite(err) {
		t.Fatal("IsBeforeControlWrite = false, want true")
	}
	if IsBeforeControlWrite(errors.New("control socket closed")) {
		t.Fatal("IsBeforeControlWrite = true for non-staging error")
	}
}
