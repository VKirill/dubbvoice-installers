package main

import (
	"encoding/binary"
	"errors"
	"hash/adler32"
	"io"
)

// Pure-Go RFC 3284 VCDIFF decoder matching `xdelta3 -e -S none`
// (default code table, VCD_SOURCE, xdelta Adler-32, no secondary compressor).
type cursor []byte

var badDelta = errors.New("Ошибка в файле изменений (VCDIFF).")

func (c *cursor) take(n int) cursor {
	if n < 0 || n > len(*c) {
		panic(badDelta)
	}
	p := (*c)[:n]
	*c = (*c)[n:]
	return p
}

func (c *cursor) number() int64 {
	var n int64
	for i := 0; i < 9; i++ {
		b := c.take(1)[0]
		n = (n << 7) | int64(b&127)
		if b < 128 {
			return n
		}
	}
	panic(badDelta)
}

func decodeVcdiff(src io.ReaderAt, patch cursor, dst io.Writer, expectedSize int64) (err error) {
	defer func() {
		if failure := recover(); failure != nil {
			if failure != badDelta {
				panic(failure)
			}
			err = badDelta
		}
	}()
	hdr := patch.take(5)
	if hdr[0] != 0xd6 || hdr[1] != 0xc3 || hdr[2] != 0xc4 || hdr[3] != 0x00 {
		return badDelta
	}
	hdrInd := hdr[4]
	if hdrInd&0x03 != 0 {
		return badDelta
	}
	if hdrInd&0x04 != 0 {
		patch.take(int(patch.number())) // application header
	}

	sizeLeft := expectedSize
	var near [4]int
	var same [3 * 256]int

	for len(patch) != 0 {
		winInd := patch.take(1)[0]
		hasSource := winInd&0x01 != 0
		hasTarget := winInd&0x02 != 0
		hasAdler := winInd&0x04 != 0
		if hasTarget {
			return badDelta
		}
		var length int
		var offset int64
		if hasSource {
			length = int(patch.number())
			offset = patch.number()
		}
		w := patch.take(int(patch.number()))
		n := int(w.number())
		if n <= 0 || n > 64<<20 || int64(n) > sizeLeft || w.take(1)[0] != 0 {
			return badDelta
		}
		nd, ni, na := int(w.number()), int(w.number()), int(w.number())
		var sum uint32
		if hasAdler {
			sum = binary.BigEndian.Uint32(w.take(4))
		}
		data, inst, addr := w.take(nd), w.take(ni), w.take(na)
		if len(w) != 0 {
			return badDelta
		}

		target := make([]byte, n)
		out := cursor(target)
		near = [4]int{}
		same = [3 * 256]int{}
		next := 0
		add := func(count int) { copy(out.take(count), data.take(count)) }
		move := func(mode, count int) {
			pos := n - len(out)
			var at int
			switch mode {
			case 0:
				at = int(addr.number())
			case 1:
				at = length + pos - int(addr.number())
			case 2, 3, 4, 5:
				at = near[mode-2] + int(addr.number())
			default:
				at = same[(mode-6)*256+int(addr.take(1)[0])]
			}
			if at < 0 || at >= length+pos {
				panic(badDelta)
			}
			near[next], same[at%len(same)] = at, at
			next = (next + 1) & 3
			dest := out.take(count)
			if at < length {
				if at+count > length {
					panic(badDelta)
				}
				if _, err := src.ReadAt(dest, offset+int64(at)); err != nil {
					panic(badDelta)
				}
			} else {
				for i := range dest {
					dest[i] = target[at-length+i]
				}
			}
		}

		for len(inst) > 0 {
			op := int(inst.take(1)[0])
			switch {
			case op == 0:
				count := int(inst.number())
				b := data.take(1)[0]
				run := out.take(count)
				for i := range run {
					run[i] = b
				}
			case op == 1:
				add(int(inst.number()))
			case op < 19:
				add(op - 1)
			case op < 163:
				k := (op - 19) % 16
				if k == 0 {
					k = int(inst.number())
				} else {
					k += 3
				}
				move((op-19)/16, k)
			case op < 235:
				add((op-163)%12/3 + 1)
				move((op-163)/12, (op-163)%3+4)
			case op < 247:
				add((op-235)%4 + 1)
				move(6+(op-235)/4, 4)
			default:
				move(op-247, 4)
				add(1)
			}
		}
		if len(out)+len(data)+len(addr) != 0 {
			return badDelta
		}
		if hasAdler && adler32.Checksum(target) != sum {
			return badDelta
		}
		if _, err := dst.Write(target); err != nil {
			return err
		}
		sizeLeft -= int64(n)
	}
	if sizeLeft != 0 {
		return badDelta
	}
	return nil
}
