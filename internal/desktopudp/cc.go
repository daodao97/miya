package desktopudp

import (
	"math"
	"time"
)

const (
	MinBitrate     = 400_000    // 400 kbps floor (holds 24-30 fps smoothly on weak 5G)
	MaxBitrate     = 24_000_000 // 24 Mbps ceiling
	DefaultBitrate = 6_000_000  // 6 Mbps initial target

	MinReorderHold = 45 * time.Millisecond
	MaxReorderHold = 160 * time.Millisecond
)

// Feedback summarizes one receiver telemetry interval (typically 250 ms).
type Feedback struct {
	EchoSendMicros      uint64
	HoldMicros          uint32
	RecvShards          uint16
	ExpectedShards      uint16
	RecoveredFrames     uint16
	DroppedFrames       uint16
	DelayGradientMicros int32
	DecodeAvgMicros     uint32
}

// CongestionController implements 5G sawtooth-jitter-resistant rate adaptation
// inspired by Roamtty's cellular GCC tuning:
//   - Zero-loss (or FEC-absorbed) 5G HARQ sawtooth delay spikes do NOT trigger
//     bitrate/FPS collapse; instead, FEC parity increases to cover shard loss.
//   - Sustained delay trendline buildup, post-FEC frame loss, or decoder
//     overload smoothly steps down bitrate while keeping responsiveness.
//   - Upward bitrate probing requires sustained clean intervals (hysteresis)
//     to avoid oscillating on marginal cellular links.
type CongestionController struct {
	targetBitrate int
	minBitrate    int
	maxBitrate    int
	srtt          time.Duration
	rttVar        time.Duration
	trendlineMs   float64
	preFECLoss    float64
	postFECLoss   float64
	congestStreak int
	cleanStreak   int
}

func NewCongestionController(initial, minBps, maxBps int) *CongestionController {
	if minBps <= 0 {
		minBps = MinBitrate
	}
	if maxBps < minBps {
		maxBps = max(minBps, MaxBitrate)
	}
	initial = max(minBps, min(maxBps, initial))
	return &CongestionController{
		targetBitrate: initial,
		minBitrate:    minBps,
		maxBitrate:    maxBps,
		srtt:          45 * time.Millisecond,
	}
}

func (c *CongestionController) SetBounds(minBps, maxBps int) {
	if minBps > 0 {
		c.minBitrate = minBps
	}
	if maxBps >= c.minBitrate {
		c.maxBitrate = maxBps
	}
	c.targetBitrate = max(c.minBitrate, min(c.maxBitrate, c.targetBitrate))
}

func (c *CongestionController) TargetBitrate() int   { return c.targetBitrate }
func (c *CongestionController) SRTT() time.Duration  { return c.srtt }
func (c *CongestionController) PreFECLoss() float64  { return c.preFECLoss }
func (c *CongestionController) PostFECLoss() float64 { return c.postFECLoss }

// MaxInFlight returns the RTT-scaled in-flight frame budget (4..10 frames),
// preventing queue bloat on low-RTT LAN links while keeping the pipe full on
// 40-120 ms cross-carrier 5G links.
func (c *CongestionController) MaxInFlight() int {
	switch {
	case c.srtt >= 100*time.Millisecond:
		return 10
	case c.srtt >= 60*time.Millisecond:
		return 8
	case c.srtt >= 30*time.Millisecond:
		return 6
	default:
		return 5
	}
}

// ReorderHoldWindow returns the bounded multi-frame reorder hold duration
// (45-160 ms, adaptive to RTT) for absorbing out-of-order cellular bursts.
func (c *CongestionController) ReorderHoldWindow() time.Duration {
	hold := max(MinReorderHold, c.srtt+2*c.rttVar)
	return min(MaxReorderHold, hold)
}

// Observe updates RTT, FEC loss estimates, delay trendline, and target bitrate
// from a receiver feedback report. nowMicros is the sender's current monotonic
// microsecond clock matching EchoSendMicros.
func (c *CongestionController) Observe(fb Feedback, nowMicros uint64, fps int) int {
	if fb.EchoSendMicros > 0 && nowMicros > fb.EchoSendMicros {
		rawMicros := int64(nowMicros - fb.EchoSendMicros)
		rawMicros -= int64(fb.HoldMicros)
		if rawMicros > 500 && rawMicros < 5_000_000 {
			sample := time.Duration(rawMicros) * time.Microsecond
			if c.srtt == 0 {
				c.srtt = sample
				c.rttVar = sample / 2
			} else {
				diff := sample - c.srtt
				if diff < 0 {
					diff = -diff
				}
				c.rttVar = (3*c.rttVar + diff) / 4
				c.srtt = (7*c.srtt + sample) / 8
			}
		}
	}

	if fb.ExpectedShards > 0 {
		lost := int(fb.ExpectedShards) - int(fb.RecvShards)
		if lost < 0 {
			lost = 0
		}
		sampleLoss := float64(lost) / float64(fb.ExpectedShards)
		// Fast attack on onset of cellular packet loss so RS-FEC parity ramps up
		// to protective levels within a single 250ms feedback interval.
		if sampleLoss > c.preFECLoss {
			if c.preFECLoss < 0.02 {
				c.preFECLoss = sampleLoss
			} else {
				c.preFECLoss = 0.25*c.preFECLoss + 0.75*sampleLoss
			}
		} else {
			c.preFECLoss = 0.8*c.preFECLoss + 0.2*sampleLoss
		}
	}

	totalFrames := int(fb.RecoveredFrames) + int(fb.DroppedFrames)
	samplePostLoss := 0.0
	if totalFrames > 0 {
		samplePostLoss = float64(fb.DroppedFrames) / float64(totalFrames)
		c.postFECLoss = 0.6*c.postFECLoss + 0.4*samplePostLoss
	} else {
		c.postFECLoss *= 0.85
	}

	// Filter one-way delay gradient: 5G HARQ sawtooth produces alternating
	// positive and negative gradients that cancel in the EWMA trendline,
	// whereas real queue buildup accumulates monotonically.
	gradMs := float64(fb.DelayGradientMicros) / 1000.0
	c.trendlineMs = 0.72*c.trendlineMs + 0.28*gradMs
	if math.Abs(c.trendlineMs) < 0.5 {
		c.trendlineMs = 0
	}

	if fps <= 0 {
		fps = 30
	}
	frameBudgetMicros := uint32(1_000_000 / fps)
	decoderOverloaded := fb.DecodeAvgMicros > frameBudgetMicros*5/4

	srttMs := float64(c.srtt.Milliseconds())
	queueThresholdMs := math.Max(85.0, srttMs*0.95)
	queueBuilding := c.trendlineMs >= queueThresholdMs

	switch {
	case samplePostLoss >= 0.08 || c.preFECLoss >= 0.34 || decoderOverloaded:
		// Unrecovered frame drops, extreme shard loss, or slow hardware decode:
		// reduce bitrate promptly so smaller frames need fewer shards.
		c.cleanStreak = 0
		c.congestStreak = 0
		factor := 0.74
		if samplePostLoss >= 0.20 {
			factor = 0.60
		}
		c.targetBitrate = max(c.minBitrate, int(float64(c.targetBitrate)*factor))

	case queueBuilding:
		c.cleanStreak = 0
		c.congestStreak++
		// Require 2 consecutive elevated trendline reports to distinguish true
		// bufferbloat from a single 5G HARQ/handover sawtooth spike.
		if c.congestStreak >= 2 {
			c.targetBitrate = max(c.minBitrate, int(float64(c.targetBitrate)*0.80))
			c.congestStreak = 0
			c.trendlineMs *= 0.25
		}

	case samplePostLoss == 0 && c.trendlineMs < 25.0 && c.preFECLoss < 0.12 && !decoderOverloaded:
		c.congestStreak = 0
		c.cleanStreak++
		// Upward hysteresis: wait 6 clean intervals (~1.5s) before probing up.
		if c.cleanStreak >= 6 {
			next := int(float64(c.targetBitrate)*1.14) + 150_000
			c.targetBitrate = min(c.maxBitrate, next)
			c.cleanStreak = 0
		}

	default:
		// Zero-loss 5G sawtooth jitter or moderate FEC-absorbed loss (<28%):
		// hold current bitrate steady and let adaptive RS-FEC absorb packet loss!
		c.congestStreak = 0
		c.cleanStreak = 0
	}

	return c.targetBitrate
}
