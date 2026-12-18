// Package desktopudp implements a low-latency, loss-resilient UDP media and
// input transport for remote desktop sessions, combining systematic GF(2^8)
// Cauchy Reed-Solomon forward error correction, immediate overtaken NACK with
// spare shards, 5G sawtooth-jitter-aware congestion control, and split
// superseding/reliable input lanes.
package desktopudp

import (
	"errors"
	"math"
)

const (
	MaxDataShards   = 64
	MaxParityShards = 32
	MinParityShards = 2
	MaxShardPayload = 1088
)

var (
	errInvalidFECParams = errors.New("desktopudp: invalid FEC parameters")
	errInsufficientData = errors.New("desktopudp: insufficient shards to reconstruct")
)

// GF(2^8) arithmetic over primitive polynomial x^8 + x^4 + x^3 + x^2 + 1 (0x11d).
var (
	gfExp [512]byte
	gfLog [256]int
	gfInv [256]byte
	gfMul [256][256]byte
)

func init() {
	x := 1
	for i := range 255 {
		gfExp[i] = byte(x)
		gfExp[i+255] = byte(x)
		gfLog[x] = i
		x <<= 1
		if x&0x100 != 0 {
			x ^= 0x11d
		}
	}
	gfLog[0] = -1
	for a := 1; a < 256; a++ {
		gfInv[a] = gfExp[255-gfLog[a]]
		la := gfLog[a]
		for b := 1; b < 256; b++ {
			gfMul[a][b] = gfExp[la+gfLog[b]]
		}
	}
}

func gfMulAddSlice(dst, src []byte, coeff byte) {
	if coeff == 0 {
		return
	}
	if coeff == 1 {
		for i, v := range src {
			dst[i] ^= v
		}
		return
	}
	row := &gfMul[coeff]
	for i, v := range src {
		dst[i] ^= row[v]
	}
}

// cauchyCoeff returns the Cauchy parity matrix entry C[parityRow, dataCol] =
// 1 / (parityRow ^ (parityShards + dataCol)) in GF(2^8). Because all X_r and
// Y_c are distinct elements of GF(2^8), every square submatrix is invertible.
func cauchyCoeff(parityShards, parityRow, dataCol int) byte {
	return gfInv[byte(parityRow^(parityShards+dataCol))]
}

// ParityCount computes the adaptive parity shard count for k data shards given
// an observed pre-FEC shard loss rate (0.0 - 1.0), enforcing min_parity = 2 and
// scaling redundancy up to tolerate 25%+ cellular burst loss without waiting
// for retransmissions.
func ParityCount(k int, lossRate float64) int {
	if k <= 0 {
		return 0
	}
	if lossRate < 0 {
		lossRate = 0
	}
	if lossRate > 0.5 {
		lossRate = 0.5
	}
	// Provide headroom above mean loss to cover binomial variance in bursts:
	// 0% loss -> max(2, 8%), 10% -> ~22%, 25% -> ~42% capped at MaxParityShards.
	ratio := math.Min(0.45, math.Max(0.08, lossRate*1.45+0.06))
	m := max(MinParityShards, int(math.Ceil(float64(k)*ratio)))
	return min(MaxParityShards, m)
}

// EncodeFEC computes m = len(parity) Cauchy Reed-Solomon parity shards from
// k = len(data) equal-sized data shards. Each slice in data and parity must
// have identical non-zero length.
func EncodeFEC(data [][]byte, parity [][]byte) error {
	k, m := len(data), len(parity)
	if k < 1 || k > MaxDataShards || m < 1 || m > MaxParityShards || k+m > 255 {
		return errInvalidFECParams
	}
	shardLen := len(data[0])
	if shardLen == 0 {
		return errInvalidFECParams
	}
	for i := range k {
		if len(data[i]) != shardLen {
			return errInvalidFECParams
		}
	}
	for r := range m {
		if len(parity[r]) != shardLen {
			return errInvalidFECParams
		}
		clear(parity[r])
		for c := range k {
			gfMulAddSlice(parity[r], data[c], cauchyCoeff(m, r, c))
		}
	}
	return nil
}

// ReconstructFEC recovers any missing data shards (shards[0:k]) in place from
// an array of k+m shards where missing shards have len == 0. Present shards
// must all have length shardLen > 0.
func ReconstructFEC(shards [][]byte, k, m, shardLen int) error {
	if k < 1 || k > MaxDataShards || m < 0 || m > MaxParityShards || len(shards) != k+m || shardLen <= 0 {
		return errInvalidFECParams
	}
	var missingData []int
	for i := range k {
		if len(shards[i]) != shardLen {
			missingData = append(missingData, i)
		}
	}
	if len(missingData) == 0 {
		return nil
	}
	d := len(missingData)
	// Gather d available parity shards to solve the d x d Cauchy sub-system.
	availParity := make([]int, 0, d)
	for r := range m {
		if len(shards[k+r]) == shardLen {
			availParity = append(availParity, r)
			if len(availParity) == d {
				break
			}
		}
	}
	if len(availParity) < d {
		return errInsufficientData
	}

	// Subtract contributions of already-known data shards from the d chosen
	// parity shards: rhs[p] = parity[r] ^ sum_{known c} C[r,c] * data[c].
	rhs := make([][]byte, d)
	for p, r := range availParity {
		buf := make([]byte, shardLen)
		copy(buf, shards[k+r])
		for c := range k {
			if len(shards[c]) == shardLen {
				gfMulAddSlice(buf, shards[c], cauchyCoeff(m, r, c))
			}
		}
		rhs[p] = buf
	}

	// Build the d x d Cauchy submatrix M[p, q] = C[availParity[p], missingData[q]]
	// and invert it via Gauss-Jordan elimination in GF(2^8). Since d <= 32,
	// inversion takes only a few microseconds.
	mat := make([]byte, d*d)
	inv := make([]byte, d*d)
	for p, r := range availParity {
		inv[p*d+p] = 1
		for q, c := range missingData {
			mat[p*d+q] = cauchyCoeff(m, r, c)
		}
	}

	for col := range d {
		pivot := col
		for pivot < d && mat[pivot*d+col] == 0 {
			pivot++
		}
		if pivot == d {
			return errInsufficientData
		}
		if pivot != col {
			for j := range d {
				mat[col*d+j], mat[pivot*d+j] = mat[pivot*d+j], mat[col*d+j]
				inv[col*d+j], inv[pivot*d+j] = inv[pivot*d+j], inv[col*d+j]
			}
		}
		diag := mat[col*d+col]
		if diag != 1 {
			scale := gfInv[diag]
			rowMul := &gfMul[scale]
			for j := range d {
				mat[col*d+j] = rowMul[mat[col*d+j]]
				inv[col*d+j] = rowMul[inv[col*d+j]]
			}
		}
		for row := range d {
			if row == col {
				continue
			}
			factor := mat[row*d+col]
			if factor == 0 {
				continue
			}
			rowMul := &gfMul[factor]
			for j := range d {
				mat[row*d+j] ^= rowMul[mat[col*d+j]]
				inv[row*d+j] ^= rowMul[inv[col*d+j]]
			}
		}
	}

	// Recover each missing data shard: data[missingData[q]] = sum_p inv[q,p] * rhs[p].
	for q, c := range missingData {
		out := make([]byte, shardLen)
		for p := range d {
			gfMulAddSlice(out, rhs[p], inv[q*d+p])
		}
		shards[c] = out
	}
	return nil
}
