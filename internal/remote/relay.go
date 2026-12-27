package remote

import (
	"context"
	"encoding/binary"
	"errors"
	"strconv"
	"sync"
	"time"

	"github.com/tailscale/tailcat"
	"tailscale.com/envknob"
)

const relayEnvVar = "TS_DEBUG_ALWAYS_USE_DERP"

var relayState struct {
	mu            sync.Mutex
	userRelay     bool
	autoRelayed   bool
	autoRelayedAt time.Time
	applied       bool
	appliedVal    bool
	applyFn       func(bool)
}

func applyRelayEnvLocked(on bool) {
	if relayState.applied && relayState.appliedVal == on {
		return
	}
	relayState.applied = true
	relayState.appliedVal = on
	if relayState.applyFn != nil {
		relayState.applyFn(on)
		return
	}
	envknob.Setenv(relayEnvVar, strconv.FormatBool(on))
}

func updateRelayState(mutate func()) bool {
	relayState.mu.Lock()
	prevEffective := relayState.userRelay || relayState.autoRelayed
	mutate()
	nextEffective := relayState.userRelay || relayState.autoRelayed
	applyRelayEnvLocked(nextEffective)
	relayState.mu.Unlock()
	if prevEffective != nextEffective {
		CloseTunnels()
		return true
	}
	return false
}

// SetRelayOnly controls whether Tailcat connections always use DERP relays
// instead of attempting direct UDP hole-punching. It returns true when the
// effective relay policy changed and cached Tailcat tunnels were evicted.
func SetRelayOnly(on bool) bool {
	return updateRelayState(func() {
		relayState.userRelay = on
		if on {
			relayState.autoRelayed = false
		}
	})
}

// RelayOnly reports whether the user explicitly enabled relay-only mode.
func RelayOnly() bool {
	relayState.mu.Lock()
	defer relayState.mu.Unlock()
	return relayState.userRelay
}

// AutoRelayed reports whether direct-path loss or probe timeouts automatically
// switched Tailcat to DERP relay on the current network.
func AutoRelayed() bool {
	relayState.mu.Lock()
	defer relayState.mu.Unlock()
	return relayState.autoRelayed
}

// EffectiveRelayOnly reports whether new Tailcat tunnels currently force DERP.
func EffectiveRelayOnly() bool {
	relayState.mu.Lock()
	defer relayState.mu.Unlock()
	return relayState.userRelay || relayState.autoRelayed
}

func setAutoRelayed(on bool) bool {
	return updateRelayState(func() {
		relayState.autoRelayed = on
		if on {
			relayState.autoRelayedAt = time.Now()
		} else {
			relayState.autoRelayedAt = time.Time{}
		}
	})
}

func clearExpiredAutoRelay(now time.Time) {
	relayState.mu.Lock()
	expired := relayState.autoRelayed && !relayState.autoRelayedAt.IsZero() && now.Sub(relayState.autoRelayedAt) >= autoRelayTTL
	relayState.mu.Unlock()
	if expired {
		setAutoRelayed(false)
	}
}

func clearAutoRelayedOnNetworkChange() {
	updateRelayState(func() {
		relayState.autoRelayed = false
	})
}

const (
	pathProbeInitialDelay = 2 * time.Second
	pathCheckInterval     = 15 * time.Second
	pathMeasureAgain      = 10 * time.Minute
	pathProbeTimeout      = 3 * time.Second
	pathProbePackets      = 40
	pathProbeSpacing      = 10 * time.Millisecond
	pathProbeWait         = 1500 * time.Millisecond
	// Direct cellular P2P links (e.g. 5G subway/highway handovers) routinely
	// experience 5-30% packet loss while keeping ~40ms RTT; switching them to
	// overseas public DERP TCP relays kills the live session and adds 300ms+
	// TCP-over-TCP head-of-line blocking. Reserve automatic DERP fallback for
	// severely degraded/MTU-blackholed paths (>= 55% sustained full-packet loss
	// across 3 consecutive bursts).
	pathLossyPercent  = 55
	pathConfirmBursts = 3
	pathCleanToTrust  = 3
	pathOutageWindow  = 10 * time.Minute
	pathBusyWindow    = 30 * time.Second
	autoRelayTTL      = 30 * time.Minute
)

type pathProbeConfig struct {
	initialDelay  time.Duration
	checkInterval time.Duration
	measureAgain  time.Duration
	probeTimeout  time.Duration
	lossyPercent  int
	confirmBursts int
	cleanToTrust  int
	outageWindow  time.Duration
	busyWindow    time.Duration
	echoUDP       bool
	now           func() time.Time
	lastActive    func() time.Time
	ping          func(context.Context) (direct bool, err error)
	measureLoss   func(context.Context) (lossPercent int, err error)
	onSwitchRelay func()
}

// StartPathHealthMonitor starts background direct-path health monitoring for a
// Tailcat connection. When a direct path experiences sustained full-packet UDP
// loss (>= 8% across two consecutive measurements) or repeated probe timeouts
// while idle, Tailcat automatically switches to DERP relay until the next
// network change and invokes onSwitchToRelay so the caller can reconnect.
//
// For non-Tailcat connections (e.g. LAN direct) or when relay-only is already
// active, StartPathHealthMonitor is a no-op.
func (c *Conn) StartPathHealthMonitor(echoUDP bool, onSwitchToRelay func()) {
	if c == nil || c.transport != "tailcat" || c.tailcatClient == nil || EffectiveRelayOnly() {
		return
	}
	client := c.tailcatClient
	cfg := pathProbeConfig{
		initialDelay:  pathProbeInitialDelay,
		checkInterval: pathCheckInterval,
		measureAgain:  pathMeasureAgain,
		probeTimeout:  pathProbeTimeout,
		lossyPercent:  pathLossyPercent,
		confirmBursts: pathConfirmBursts,
		cleanToTrust:  pathCleanToTrust,
		outageWindow:  pathOutageWindow,
		busyWindow:    pathBusyWindow,
		echoUDP:       echoUDP,
		now:           time.Now,
		lastActive: func() time.Time {
			ns := c.lastActive.Load()
			if ns == 0 {
				return time.Time{}
			}
			return time.Unix(0, ns)
		},
		ping: func(ctx context.Context) (bool, error) {
			return discoPingDirect(ctx, client)
		},
		measureLoss: func(ctx context.Context) (int, error) {
			return measureTailcatLoss(ctx, client)
		},
		onSwitchRelay: func() {
			if onSwitchToRelay != nil {
				onSwitchToRelay()
			} else {
				_ = c.Close()
			}
		},
	}
	go runPathHealthMonitor(c.Context(), cfg)
}

func runPathHealthMonitor(ctx context.Context, cfg pathProbeConfig) {
	if cfg.now == nil {
		cfg.now = time.Now
	}
	if cfg.checkInterval <= 0 {
		cfg.checkInterval = pathCheckInterval
	}
	if cfg.probeTimeout <= 0 {
		cfg.probeTimeout = pathProbeTimeout
	}
	if cfg.lossyPercent <= 0 {
		cfg.lossyPercent = pathLossyPercent
	}
	if cfg.confirmBursts <= 1 {
		cfg.confirmBursts = 2
	}
	if cfg.cleanToTrust <= 0 {
		cfg.cleanToTrust = pathCleanToTrust
	}
	if cfg.measureAgain <= 0 {
		cfg.measureAgain = pathMeasureAgain
	}
	if cfg.outageWindow <= 0 {
		cfg.outageWindow = pathOutageWindow
	}
	if cfg.busyWindow <= 0 {
		cfg.busyWindow = pathBusyWindow
	}

	delay := cfg.initialDelay
	if delay > 0 {
		timer := time.NewTimer(delay)
		select {
		case <-ctx.Done():
			timer.Stop()
			return
		case <-timer.C:
		}
	}

	var (
		lastPath    string
		cleanStreak int
		lastMeasure time.Time
		firstOutage time.Time
	)

	triggerRelay := func() {
		setAutoRelayed(true)
		if cfg.onSwitchRelay != nil {
			cfg.onSwitchRelay()
		}
	}

	check := func() bool {
		if EffectiveRelayOnly() || ctx.Err() != nil {
			return false
		}
		pctx, cancel := context.WithTimeout(ctx, cfg.probeTimeout)
		direct, err := cfg.ping(pctx)
		cancel()
		if ctx.Err() != nil {
			return false
		}
		now := cfg.now()
		if err != nil {
			activeRecently := cfg.lastActive != nil && !cfg.lastActive().IsZero() && now.Sub(cfg.lastActive()) < cfg.busyWindow
			if lastPath == "direct" && !activeRecently {
				if !firstOutage.IsZero() && now.Sub(firstOutage) <= cfg.outageWindow {
					triggerRelay()
					return false
				}
				firstOutage = now
			}
			return true
		}
		if !direct {
			lastPath = "relay"
			cleanStreak = 0
			return true
		}
		lastPath = "direct"
		if !cfg.echoUDP || cfg.measureLoss == nil {
			return true
		}
		needMeasure := cleanStreak < cfg.cleanToTrust || lastMeasure.IsZero() || now.Sub(lastMeasure) >= cfg.measureAgain
		if !needMeasure {
			return true
		}
		loss, err := cfg.measureLoss(ctx)
		if err != nil || ctx.Err() != nil {
			return ctx.Err() == nil
		}
		if loss >= cfg.lossyPercent {
			confirmed := true
			for attempt := 1; attempt < cfg.confirmBursts; attempt++ {
				lossNext, errNext := cfg.measureLoss(ctx)
				if errNext != nil || ctx.Err() != nil {
					return ctx.Err() == nil
				}
				if lossNext < cfg.lossyPercent {
					confirmed = false
					break
				}
			}
			if confirmed {
				triggerRelay()
				return false
			}
		}
		cleanStreak++
		lastMeasure = cfg.now()
		return true
	}

	if !check() {
		return
	}
	ticker := time.NewTicker(cfg.checkInterval)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			if !check() {
				return
			}
		}
	}
}

func discoPingDirect(ctx context.Context, client *tailcat.Client) (bool, error) {
	if client == nil {
		return false, errors.New("remote: tailcat client unavailable")
	}
	res, err := client.DiscoPing(ctx)
	if err != nil {
		return false, err
	}
	if res == nil {
		return false, errors.New("remote: empty disco ping result")
	}
	if res.Err != "" {
		return false, errors.New(res.Err)
	}
	return res.Endpoint != "" && res.DERPRegionID == 0, nil
}

// measureTailcatLoss sends a burst of full-size UDP datagrams to EchoPort and
// returns the observed packet loss percentage (0-100).
func measureTailcatLoss(ctx context.Context, client *tailcat.Client) (int, error) {
	if client == nil {
		return 0, errors.New("remote: tailcat client unavailable")
	}
	dctx, cancel := context.WithTimeout(ctx, pathProbeTimeout)
	pc, err := client.DialUDPPort(dctx, EchoPort)
	cancel()
	if err != nil {
		return 0, err
	}
	defer pc.Close()

	var (
		mu       sync.Mutex
		received = make(map[uint32]struct{}, pathProbePackets)
		readDone = make(chan struct{})
	)
	go func() {
		defer close(readDone)
		buf := make([]byte, tailcat.MaxUDPPayload)
		for {
			n, err := pc.Read(buf)
			if err != nil {
				return
			}
			if n < 4 {
				continue
			}
			seq := binary.BigEndian.Uint32(buf[:4])
			if seq < pathProbePackets {
				mu.Lock()
				received[seq] = struct{}{}
				done := len(received) == pathProbePackets
				mu.Unlock()
				if done {
					return
				}
			}
		}
	}()

	payload := make([]byte, tailcat.MaxUDPPayload)
	for seq := uint32(0); seq < pathProbePackets; seq++ {
		if ctx.Err() != nil {
			_ = pc.Close()
			<-readDone
			return 0, ctx.Err()
		}
		binary.BigEndian.PutUint32(payload[:4], seq)
		if _, err := pc.Write(payload); err != nil {
			_ = pc.Close()
			<-readDone
			return 0, err
		}
		if seq+1 < pathProbePackets {
			timer := time.NewTimer(pathProbeSpacing)
			select {
			case <-ctx.Done():
				timer.Stop()
				_ = pc.Close()
				<-readDone
				return 0, ctx.Err()
			case <-timer.C:
			}
		}
	}

	_ = pc.SetReadDeadline(time.Now().Add(pathProbeWait))
	select {
	case <-readDone:
	case <-ctx.Done():
		_ = pc.Close()
		<-readDone
		return 0, ctx.Err()
	}

	mu.Lock()
	got := len(received)
	mu.Unlock()
	lost := pathProbePackets - got
	if lost < 0 {
		lost = 0
	}
	return (lost * 100) / pathProbePackets, nil
}
