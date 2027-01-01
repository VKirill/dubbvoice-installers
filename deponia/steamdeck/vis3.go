package main

import (
	"crypto/sha256"
	"encoding/binary"
	"errors"
	"fmt"
	"io"
	"os"
	"strings"
)

type vis3Entry struct {
	Offset     uint32
	CompSize   uint32
	UncompSize uint32
	Flags      uint32
}

type packSlotEntry struct {
	EntryIdx int    `json:"entryIdx"`
	Offset   int64  `json:"offset"`
	Size     int    `json:"size"`
	Sha256   string `json:"sha256"`
}

// readVis3Toc detects both VIS3 XOR layouts used across Visionaire Studio versions:
//   - continuous=true  (Chaos on Deponia, Goodbye Deponia, Deponia Doomsday): key[i % klen] over HDR + TOC + END.
//   - continuous=false (Deponia 1): key[0..2] on HDR, key[j % klen] per 16-byte TOC entry, key[0..2] on END.
func readVis3Toc(f *os.File, keys [][]byte) (entries []vis3Entry, dataBase int64, matchedKey []byte, continuous bool, err error) {
	if _, err = f.Seek(0, io.SeekStart); err != nil {
		return nil, 0, nil, false, err
	}
	var hdr8 [8]byte
	if _, err = io.ReadFull(f, hdr8[:]); err != nil {
		return nil, 0, nil, false, fmt.Errorf("чтение заголовка VIS3: %w", err)
	}
	if string(hdr8[:4]) != "VIS3" {
		return nil, 0, nil, false, errors.New("неверная сигнатура VIS3")
	}
	count := binary.BigEndian.Uint32(hdr8[4:8])
	tocLen := 3 + int(count)*16 + 3
	tocEnc := make([]byte, tocLen)
	if _, err = io.ReadFull(f, tocEnc); err != nil {
		return nil, 0, nil, false, fmt.Errorf("чтение таблицы VIS3: %w", err)
	}
	dataBase, err = f.Seek(0, io.SeekCurrent)
	if err != nil {
		return nil, 0, nil, false, err
	}
	st, err := f.Stat()
	if err != nil {
		return nil, 0, nil, false, err
	}
	dataLen := st.Size() - dataBase

	parseEntries := func(dec []byte) ([]vis3Entry, bool) {
		out := make([]vis3Entry, count)
		for i := 0; i < int(count); i++ {
			pos := 3 + i*16
			eOff := binary.BigEndian.Uint32(dec[pos : pos+4])
			eComp := binary.BigEndian.Uint32(dec[pos+4 : pos+8])
			eUncomp := binary.BigEndian.Uint32(dec[pos+8 : pos+12])
			eFlags := binary.BigEndian.Uint32(dec[pos+12 : pos+16])
			if int64(eOff)+int64(eComp) > dataLen {
				return nil, false
			}
			out[i] = vis3Entry{Offset: eOff, CompSize: eComp, UncompSize: eUncomp, Flags: eFlags}
		}
		return out, true
	}

	// 1. Try continuous XOR across HDR + TOC + END
	for _, k := range keys {
		if len(k) < 3 {
			continue
		}
		klen := len(k)
		if tocEnc[0]^k[0] != 'H' || tocEnc[1]^k[1] != 'D' || tocEnc[2]^k[2] != 'R' {
			continue
		}
		endOff := tocLen - 3
		if tocEnc[endOff]^k[endOff%klen] == 'E' &&
			tocEnc[endOff+1]^k[(endOff+1)%klen] == 'N' &&
			tocEnc[endOff+2]^k[(endOff+2)%klen] == 'D' {
			dec := make([]byte, tocLen)
			for i := 0; i < tocLen; i++ {
				dec[i] = tocEnc[i] ^ k[i%klen]
			}
			if parsed, ok := parseEntries(dec); ok {
				return parsed, dataBase, k, true, nil
			}
		}
	}

	// 2. Try per-segment XOR (Deponia 1)
	for _, k := range keys {
		if len(k) < 3 {
			continue
		}
		klen := len(k)
		if tocEnc[0]^k[0] != 'H' || tocEnc[1]^k[1] != 'D' || tocEnc[2]^k[2] != 'R' {
			continue
		}
		endOff := tocLen - 3
		if tocEnc[endOff]^k[0] == 'E' && tocEnc[endOff+1]^k[1] == 'N' && tocEnc[endOff+2]^k[2] == 'D' {
			dec := make([]byte, tocLen)
			dec[0], dec[1], dec[2] = 'H', 'D', 'R'
			dec[endOff], dec[endOff+1], dec[endOff+2] = 'E', 'N', 'D'
			for i := 0; i < int(count); i++ {
				base := 3 + i*16
				for j := 0; j < 16; j++ {
					dec[base+j] = tocEnc[base+j] ^ k[j%klen]
				}
			}
			if parsed, ok := parseEntries(dec); ok {
				return parsed, dataBase, k, false, nil
			}
		}
	}

	return nil, 0, nil, false, errors.New("неверный XOR-ключ или маркер HDR/END VIS3")
}

func patchSingleVis3(origPath, targetPath string, keys [][]byte, packF *os.File, slots []packSlotEntry) error {
	slotMap := make(map[int]packSlotEntry, len(slots))
	for _, s := range slots {
		slotMap[s.EntryIdx] = s
	}

	inF, err := os.Open(origPath)
	if err != nil {
		return err
	}
	defer inF.Close()

	entries, dataBase, xorKey, continuous, err := readVis3Toc(inF, keys)
	if err != nil {
		return err
	}
	count := len(entries)
	newEntries := make([]vis3Entry, count)
	var curOffset uint32
	for i := 0; i < count; i++ {
		orig := entries[i]
		if repl, ok := slotMap[i]; ok {
			newEntries[i] = vis3Entry{
				Offset:     curOffset,
				CompSize:   uint32(repl.Size),
				UncompSize: uint32(repl.Size),
				Flags:      0,
			}
			curOffset += uint32(repl.Size)
		} else {
			newEntries[i] = vis3Entry{
				Offset:     curOffset,
				CompSize:   orig.CompSize,
				UncompSize: orig.UncompSize,
				Flags:      orig.Flags,
			}
			curOffset += orig.CompSize
		}
	}

	outF, err := os.OpenFile(targetPath, os.O_CREATE|os.O_TRUNC|os.O_WRONLY, 0644)
	if err != nil {
		return err
	}
	defer func() {
		if outF != nil {
			outF.Close()
		}
	}()

	var hdr8 [8]byte
	copy(hdr8[:4], "VIS3")
	binary.BigEndian.PutUint32(hdr8[4:8], uint32(count))
	if _, err := outF.Write(hdr8[:]); err != nil {
		return err
	}

	tocLen := 3 + count*16 + 3
	toc := make([]byte, tocLen)
	toc[0], toc[1], toc[2] = 'H', 'D', 'R'
	toc[tocLen-3], toc[tocLen-2], toc[tocLen-1] = 'E', 'N', 'D'
	for i := 0; i < count; i++ {
		ne := newEntries[i]
		pos := 3 + i*16
		binary.BigEndian.PutUint32(toc[pos:pos+4], ne.Offset)
		binary.BigEndian.PutUint32(toc[pos+4:pos+8], ne.CompSize)
		binary.BigEndian.PutUint32(toc[pos+8:pos+12], ne.UncompSize)
		binary.BigEndian.PutUint32(toc[pos+12:pos+16], ne.Flags)
	}

	klen := len(xorKey)
	if continuous {
		for i := 0; i < tocLen; i++ {
			toc[i] ^= xorKey[i%klen]
		}
	} else {
		toc[0] ^= xorKey[0]
		toc[1] ^= xorKey[1]
		toc[2] ^= xorKey[2]
		for i := 0; i < count; i++ {
			base := 3 + i*16
			for j := 0; j < 16; j++ {
				toc[base+j] ^= xorKey[j%klen]
			}
		}
		toc[tocLen-3] ^= xorKey[0]
		toc[tocLen-2] ^= xorKey[1]
		toc[tocLen-1] ^= xorKey[2]
	}

	if _, err := outF.Write(toc); err != nil {
		return err
	}

	buf := make([]byte, 1<<20)
	for i := 0; i < count; i++ {
		if repl, ok := slotMap[i]; ok {
			if _, err := packF.Seek(repl.Offset, io.SeekStart); err != nil {
				return err
			}
			if _, err := io.CopyBuffer(outF, io.LimitReader(packF, int64(repl.Size)), buf); err != nil {
				return err
			}
		} else {
			orig := entries[i]
			if _, err := inF.Seek(dataBase+int64(orig.Offset), io.SeekStart); err != nil {
				return err
			}
			if _, err := io.CopyBuffer(outF, io.LimitReader(inF, int64(orig.CompSize)), buf); err != nil {
				return err
			}
		}
	}

	if err := outF.Sync(); err != nil {
		return err
	}
	err = outF.Close()
	outF = nil
	return err
}

func verifyVis3Readback(path string, keys [][]byte, sample packSlotEntry) error {
	f, err := os.Open(path)
	if err != nil {
		return err
	}
	defer f.Close()

	entries, dataBase, _, _, err := readVis3Toc(f, keys)
	if err != nil {
		return err
	}
	if sample.EntryIdx < 0 || sample.EntryIdx >= len(entries) {
		return fmt.Errorf("read-back: индекс слота %d вне диапазона", sample.EntryIdx)
	}
	e := entries[sample.EntryIdx]
	if e.CompSize != uint32(sample.Size) {
		return fmt.Errorf("read-back: размер слота %d не совпал (%d != %d)", sample.EntryIdx, e.CompSize, sample.Size)
	}
	buf := make([]byte, e.CompSize)
	if _, err := f.ReadAt(buf, dataBase+int64(e.Offset)); err != nil {
		return err
	}
	if len(buf) < 4 || string(buf[:4]) != "OggS" {
		return fmt.Errorf("read-back: отсутствует сигнатура OggS в слоте %d", sample.EntryIdx)
	}
	got := fmt.Sprintf("%x", sha256.Sum256(buf))
	if !strings.EqualFold(got, sample.Sha256) {
		return fmt.Errorf("read-back: SHA-256 не совпал в слоте %d", sample.EntryIdx)
	}
	return nil
}
