package main

import (
	"encoding/binary"
	"errors"
	"hash/adler32"
	"io"
)

// Только профиль проверенных патчей: RFC 3284
// default table, VCD_SOURCE, xdelta Adler-32, no secondary compressor.
type cursor []byte

var badDelta = errors.New("Ошибка в файле изменений Silver Pines.")

func (c *cursor) take(n int) cursor {
	if n < 0 || n > len(*c) {
		panic(badDelta)
	}
	p := (*c)[:n]
	*c = (*c)[n:]
	return p
}

func (c *cursor) number() int {
	n := 0
	for i := 0; i < 5; i++ {
		b := c.take(1)[0]
		n = n*128 + int(b&127)
		if b < 128 {
			return n
		}
	}
	panic(badDelta)
}

func decode(src io.ReaderAt, patch cursor, dst io.Writer, size int64) (err error) {
	// All cursor bounds failures terminate this decode, never a partial install.
	defer func() {
		if failure := recover(); failure != nil {
			if failure != badDelta {
				panic(failure)
			}
			err = badDelta
		}
	}()
	if string(patch.take(5)) != "\xd6\xc3\xc4\x00\x04" {
		return badDelta
	}
	patch.take(patch.number()) // application header
	for len(patch) != 0 {
		if patch.number() != 5 {
			return badDelta
		}
		length, offset := patch.number(), patch.number()
		w := patch.take(patch.number())
		n := w.number()
		if n <= 0 || n > 8<<20 || int64(n) > size || w.number() != 0 {
			return badDelta
		}
		nd, ni, na := w.number(), w.number(), w.number()
		sum := binary.BigEndian.Uint32(w.take(4))
		data, inst, addr := w.take(nd), w.take(ni), w.take(na)
		if len(w) != 0 {
			return badDelta
		}

		target := make([]byte, n)
		out := cursor(target)
		var near [4]int
		var same [3 * 256]int
		next := 0
		add := func(count int) { copy(out.take(count), data.take(count)) }
		move := func(mode, count int) {
			pos := n - len(out)
			var at int
			switch mode {
			case 0:
				at = addr.number()
			case 1:
				at = length + pos - addr.number()
			case 2, 3, 4, 5:
				at = near[mode-2] + addr.number()
			default:
				at = same[(mode-6)*256+int(addr.take(1)[0])]
			}
			if at < 0 || at >= length+pos {
				panic(badDelta)
			}
			near[next], same[at%len(same)] = at, at
			next = (next + 1) % len(near)
			dest := out.take(count)
			if at < length {
				if at+count > length {
					panic(badDelta)
				}
				if _, err := src.ReadAt(dest, int64(offset+at)); err != nil {
					panic(badDelta)
				}
			} else {
				// Overlapping target copies repeat the newly written bytes.
				for i := range dest {
					dest[i] = target[at-length+i]
				}
			}
		}

		// Section 5.6: single RUN/ADD/COPY or two instructions in one opcode.
		for len(inst) > 0 {
			op := int(inst.take(1)[0])
			switch {
			case op == 0:
				b := data.take(1)[0]
				run := out.take(inst.number())
				for i := range run {
					run[i] = b
				}
			case op == 1:
				add(inst.number())
			case op < 19:
				add(op - 1)
			case op < 163:
				k := (op - 19) % 16
				if k == 0 {
					k = inst.number()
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
		if len(out)+len(data)+len(addr) != 0 || adler32.Checksum(target) != sum {
			return badDelta
		}
		if _, err := dst.Write(target); err != nil {
			return err
		}
		size -= int64(n)
	}
	if size != 0 {
		return badDelta
	}
	return nil
}
