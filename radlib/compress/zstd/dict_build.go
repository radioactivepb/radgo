package zstd

import (
	"encoding/binary"
	"errors"
	"io"
	"math/bits"

	"git.radon.win/radon/radgo/radlib/hash/xxhash"
)

// DictOptions configures BuildDict.
type DictOptions struct {
	// Size is the dictionary size in bytes, tables included (default
	// 112640, as zstd --train).
	Size int
	// ID is the dictionary ID; 0 derives one from the content as zstd
	// does (in 32768..2^31-1).
	ID uint32
	// Level is the compression level the tables are tuned for (default 3).
	Level int
	// SegmentSize and DmerSize are the COVER parameters k and d. Zero
	// tries several and keeps the ones that compress held-out samples
	// best.
	SegmentSize, DmerSize int
}

// ErrTooFewSamples reports that the samples are too small to train on.
var ErrTooFewSamples = errors.New("zstd: not enough sample data to train a dictionary")

// BuildDict trains a dictionary on samples with the fastCover algorithm
// (as zstd --train) and returns it in the standard format, readable by
// ParseDict and by libzstd.
func BuildDict(samples [][]byte, opt *DictOptions) ([]byte, error) {
	var o DictOptions
	if opt != nil {
		o = *opt
	}
	if o.Size == 0 {
		o.Size = 112640
	}
	if o.Level == 0 {
		o.Level = 3
	}
	if o.Size < 256 {
		return nil, errors.New("zstd: dictionary size too small")
	}
	total := 0
	for _, s := range samples {
		total += len(s)
	}
	if len(samples) < 5 || total < 256 {
		return nil, ErrTooFewSamples
	}
	if o.SegmentSize != 0 && o.DmerSize != 0 {
		return buildWith(samples, o, o.SegmentSize, o.DmerSize)
	}
	// Choose k and d on a held-out fifth of the samples.
	train, test := samples, samples
	if len(samples) >= 10 {
		train, test = nil, nil
		for i, s := range samples {
			if i%5 == 4 {
				test = append(test, s)
			} else {
				train = append(train, s)
			}
		}
	}
	ds := []int{6, 8}
	if o.DmerSize != 0 {
		ds = []int{o.DmerSize}
	}
	ks := []int{64, 128, 256, 512, 1024, 2048}
	if o.SegmentSize != 0 {
		ks = []int{o.SegmentSize}
	}
	bestK, bestD, bestSize := 0, 0, -1
	for _, d := range ds {
		for _, k := range ks {
			if k < d || k > o.Size {
				continue
			}
			dict, err := buildWith(train, o, k, d)
			if err != nil {
				continue
			}
			pd, err := ParseDict(dict)
			if err != nil {
				continue
			}
			sz := 0
			for _, s := range test {
				c, err := Encode(s, &WriterOptions{Level: o.Level, Dict: pd, NoChecksum: true})
				if err != nil {
					return nil, err
				}
				sz += len(c)
			}
			if bestSize < 0 || sz < bestSize {
				bestK, bestD, bestSize = k, d, sz
			}
		}
	}
	if bestSize < 0 {
		return nil, ErrTooFewSamples
	}
	return buildWith(samples, o, bestK, bestD)
}

const coverFreqLog = 20

func dmerHash(b []byte, i, d int) uint32 {
	var u uint64
	if i+8 <= len(b) {
		u = binary.LittleEndian.Uint64(b[i:])
	} else {
		for j := 0; j < 8 && i+j < len(b); j++ {
			u |= uint64(b[i+j]) << (8 * j)
		}
	}
	if d == 6 {
		return uint32((u << 16 * prime6) >> (64 - coverFreqLog))
	}
	return uint32((u * prime8) >> (64 - coverFreqLog))
}

func buildWith(samples [][]byte, o DictOptions, k, d int) ([]byte, error) {
	var all []byte
	for _, s := range samples {
		all = append(all, s...)
	}
	// d-mers only start where a whole d-mer fits in one sample
	var starts []int32
	pos := 0
	for _, s := range samples {
		for i := 0; i+d <= len(s); i++ {
			starts = append(starts, int32(pos+i))
		}
		pos += len(s)
	}
	if len(starts) < 2*k {
		return nil, ErrTooFewSamples
	}
	freq := make([]uint32, 1<<coverFreqLog)
	hs := make([]uint32, len(starts))
	for i, p := range starts {
		h := dmerHash(all, int(p), d)
		hs[i] = h
		freq[h]++
	}
	capacity := o.Size
	content := make([]byte, capacity)
	tail := capacity
	// epochs, as COVER_computeEpochs with 4 passes
	nd := len(starts)
	epochs := max(1, capacity/k/4)
	epochSize := nd / epochs
	if minE := k * 10; epochSize < minE {
		epochs = max(1, nd/minE)
		epochSize = nd / epochs
	}
	seg := make([]uint16, 1<<coverFreqLog)
	zeroRun := 0
	for epoch := 0; tail > 0; epoch = (epoch + 1) % epochs {
		lo := epoch * epochSize
		hi := min(lo+epochSize, nd)
		// slide a window of k bytes (by d-mer start) over the epoch
		bestScore, bestB, bestE := uint64(0), 0, 0
		var score uint64
		b := lo
		for e := lo; e < hi; e++ {
			h := hs[e]
			if seg[h] == 0 {
				score += uint64(freq[h])
			}
			seg[h]++
			for int(starts[e])+d-int(starts[b]) > k {
				hb := hs[b]
				seg[hb]--
				if seg[hb] == 0 {
					score -= uint64(freq[hb])
				}
				b++
			}
			if score > bestScore {
				bestScore, bestB, bestE = score, b, e
			}
		}
		for i := b; i < hi; i++ {
			seg[hs[i]] = 0
		}
		if bestScore == 0 {
			zeroRun++
			if zeroRun >= epochs {
				break
			}
			continue
		}
		zeroRun = 0
		// trim d-mers that add nothing from both ends
		for bestB < bestE && freq[hs[bestB]] == 0 {
			bestB++
		}
		for bestE > bestB && freq[hs[bestE]] == 0 {
			bestE--
		}
		for i := bestB; i <= bestE; i++ {
			freq[hs[i]] = 0
		}
		from := int(starts[bestB])
		to := int(starts[bestE]) + d
		n := min(to-from, tail)
		tail -= n
		copy(content[tail:], all[from:from+n])
	}
	content = content[tail:]
	if len(content) < 8 {
		return nil, ErrTooFewSamples
	}
	return finalizeDict(content, samples, o)
}

// finalizeDict computes entropy tables by compressing the samples with
// the content as a raw dictionary, then writes the dictionary, trimming
// the least useful (front) part of the content to fit o.Size.
func finalizeDict(content []byte, samples [][]byte, o DictOptions) ([]byte, error) {
	var litC [256]uint32
	var llC [36]uint32
	var mlC [53]uint32
	var ofC [32]uint32
	for i := range litC {
		litC[i] = 1
	}
	for i := range llC {
		llC[i] = 1
	}
	for i := range mlC {
		mlC[i] = 1
	}
	maxOfc := min(31, 32-bits.LeadingZeros32(uint32(o.Size+maxBlockSize)))
	for i := 0; i <= maxOfc; i++ {
		ofC[i] = 1
	}
	rd := RawDict(content)
	z := &Writer{opt: WriterOptions{Level: o.Level, Dict: rd, NoChecksum: true}}
	z.statHook = func(b *blockState) {
		for _, c := range b.lits {
			litC[c]++
		}
		for _, s := range b.seqs {
			llC[llCode(s.litLen)]++
			mlC[mlCode(s.matchLen-3)]++
			ofC[32-bits.LeadingZeros32(s.offBase)-1]++
		}
	}
	for _, s := range samples {
		z.hasFCS, z.fcs = true, int64(len(s))
		if err := z.setup(); err != nil {
			return nil, err
		}
		z.Reset(io.Discard)
		z.Write(s)
		z.Close()
	}
	var hdr []byte
	hdr = binary.LittleEndian.AppendUint32(hdr, dictMagic)
	hdr = append(hdr, 0, 0, 0, 0)
	var ht huffCTable
	ht.build(&litC)
	tab := ht.writeTable(nil)
	if tab == nil {
		return nil, errors.New("zstd: cannot describe literal table")
	}
	hdr = append(hdr, tab...)
	writeTab := func(count []uint32, maxLog uint) {
		n := 0
		last := 0
		for s, c := range count {
			n += int(c)
			if c != 0 {
				last = s
			}
		}
		log := optimalLog(maxLog, n, last)
		norm := normalize(count[:last+1], n, log, false)
		hdr = writeNCount(hdr, norm, log)
	}
	writeTab(ofC[:], 8)
	writeTab(mlC[:], 9)
	writeTab(llC[:], 9)
	hdr = binary.LittleEndian.AppendUint32(hdr, 1)
	hdr = binary.LittleEndian.AppendUint32(hdr, 4)
	hdr = binary.LittleEndian.AppendUint32(hdr, 8)
	if room := o.Size - len(hdr); len(content) > room {
		content = content[len(content)-room:]
	}
	id := o.ID
	if id == 0 {
		id = uint32(xxhash.Sum64(content, 0)%((1<<31)-32768)) + 32768
	}
	binary.LittleEndian.PutUint32(hdr[4:], id)
	out := append(hdr, content...)
	if _, err := ParseDict(out); err != nil {
		return nil, errors.New("zstd: built an unreadable dictionary")
	}
	return out, nil
}
