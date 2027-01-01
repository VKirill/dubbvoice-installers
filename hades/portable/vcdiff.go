package main

import (
	"bufio"
	"encoding/binary"
	"errors"
	"hash/adler32"
	"io"
)

// Streaming pure-Go RFC 3284 VCDIFF decoder (xdelta3 -e -S none profile:
// default code table, VCD_SOURCE, optional Adler-32, no secondary compressor).
// Streams window-by-window so even 900 MB deltas (VO.fsb.vcdiff) use minimal RAM.
var errBadDelta = errors.New("Ошибка в файле изменений (VCDIFF).")

type byteCursor []byte

func (c *byteCursor) take(n int) byteCursor {
	if n < 0 || n > len(*c) {
		panic(errBadDelta)
	}
	p := (*c)[:n]
	*c = (*c)[n:]
	return p
}

func (c *byteCursor) number() int64 {
	var n int64
	for i := 0; i < 9; i++ {
		b := c.take(1)[0]
		n = (n << 7) | int64(b&127)
		if b < 128 {
			return n
		}
	}
	panic(errBadDelta)
}

func readVarInt(br *bufio.Reader) (int64, error) {
	var n int64
	for i := 0; i < 9; i++ {
		b, err := br.ReadByte()
		if err != nil {
			return 0, errBadDelta
		}
		n = (n << 7) | int64(b&127)
		if b < 128 {
			return n, nil
		}
	}
	return 0, errBadDelta
}

func decodeVcdiffStream(src io.ReaderAt, r io.Reader, dst io.Writer, expectedSize int64) (err error) {
	defer func() {
		if failure := recover(); failure != nil {
			if failure != errBadDelta {
				panic(failure)
			}
			err = errBadDelta
		}
	}()

	br := bufio.NewReaderSize(r, 1<<20)
	var hdr [5]byte
	if _, err := io.ReadFull(br, hdr[:]); err != nil {
		return errBadDelta
	}
	if hdr[0] != 0xd6 || hdr[1] != 0xc3 || hdr[2] != 0xc4 || hdr[3] != 0x00 {
		return errBadDelta
	}
	hdrInd := hdr[4]
	if hdrInd&0x03 != 0 {
		return errBadDelta
	}
	if hdrInd&0x04 != 0 {
		appLen, err := readVarInt(br)
		if err != nil || appLen < 0 || appLen > 1<<20 {
			return errBadDelta
		}
		if _, err := io.CopyN(io.Discard, br, appLen); err != nil {
			return errBadDelta
		}
	}

	sizeLeft := expectedSize
	var near [4]int
	var same [3 * 256]int
	var winBuf []byte
	var targetBuf []byte

	for {
		winInd, err := br.ReadByte()
		if err == io.EOF {
			break
		}
		if err != nil {
			return errBadDelta
		}
		hasSource := winInd&0x01 != 0
		hasTarget := winInd&0x02 != 0
		hasAdler := winInd&0x04 != 0
		if hasTarget {
			return errBadDelta
		}
		var length int
		var offset int64
		if hasSource {
			l, err := readVarInt(br)
			if err != nil || l < 0 || l > 512<<20 {
				return errBadDelta
			}
			o, err := readVarInt(br)
			if err != nil || o < 0 {
				return errBadDelta
			}
			length = int(l)
			offset = o
		}
		encLen, err := readVarInt(br)
		if err != nil || encLen <= 0 || encLen > 64<<20 {
			return errBadDelta
		}
		if cap(winBuf) < int(encLen) {
			winBuf = make([]byte, int(encLen))
		} else {
			winBuf = winBuf[:int(encLen)]
		}
		if _, err := io.ReadFull(br, winBuf); err != nil {
			return errBadDelta
		}

		w := byteCursor(winBuf)
		n := int(w.number())
		if n <= 0 || n > 64<<20 || int64(n) > sizeLeft || w.take(1)[0] != 0 {
			return errBadDelta
		}
		nd, ni, na := int(w.number()), int(w.number()), int(w.number())
		var sum uint32
		if hasAdler {
			sum = binary.BigEndian.Uint32(w.take(4))
		}
		data, inst, addr := w.take(nd), w.take(ni), w.take(na)
		if len(w) != 0 {
			return errBadDelta
		}

		if cap(targetBuf) < n {
			targetBuf = make([]byte, n)
		} else {
			targetBuf = targetBuf[:n]
		}
		out := byteCursor(targetBuf)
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
				panic(errBadDelta)
			}
			near[next], same[at%len(same)] = at, at
			next = (next + 1) & 3
			dest := out.take(count)
			if at < length {
				if at+count > length {
					panic(errBadDelta)
				}
				if _, err := src.ReadAt(dest, offset+int64(at)); err != nil {
					panic(errBadDelta)
				}
			} else {
				for i := range dest {
					dest[i] = targetBuf[at-length+i]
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
			return errBadDelta
		}
		if hasAdler && adler32.Checksum(targetBuf) != sum {
			return errBadDelta
		}
		if _, err := dst.Write(targetBuf); err != nil {
			return err
		}
		sizeLeft -= int64(n)
	}
	if sizeLeft != 0 {
		return errBadDelta
	}
	return nil
}
