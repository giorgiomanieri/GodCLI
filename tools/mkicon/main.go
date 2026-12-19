// Command mkicon writes a Windows resource object (.syso) holding an icon,
// so "go build" puts it in godcli.exe: Explorer, the taskbar and the window
// show it. Usage: go run ./tools/mkicon <icon.ico> <out.syso>
// The icon group is resource #1, which the window loads (WindowOptions.IconId).
package main

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"os"
	"sort"
)

type image struct {
	w, h byte
	bits uint16
	data []byte
}

func readICO(path string) ([]image, error) {
	b, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	if len(b) < 6 || binary.LittleEndian.Uint16(b[2:]) != 1 {
		return nil, fmt.Errorf("%s is not an icon", path)
	}
	n := int(binary.LittleEndian.Uint16(b[4:]))
	var out []image
	for i := 0; i < n; i++ {
		e := b[6+16*i:]
		size := binary.LittleEndian.Uint32(e[8:])
		off := binary.LittleEndian.Uint32(e[12:])
		if int(off)+int(size) > len(b) {
			return nil, fmt.Errorf("broken icon entry %d", i)
		}
		out = append(out, image{w: e[0], h: e[1], bits: binary.LittleEndian.Uint16(e[6:]), data: b[off : off+size]})
	}
	return out, nil
}

// entry is one leaf of the resource tree: type, id, language and its bytes.
type entry struct {
	typ, id, lang uint32
	data          []byte
}

func le(v any) []byte {
	var buf bytes.Buffer
	_ = binary.Write(&buf, binary.LittleEndian, v)
	return buf.Bytes()
}

func main() {
	if len(os.Args) != 3 {
		fmt.Fprintln(os.Stderr, "usage: mkicon <icon.ico> <out.syso>")
		os.Exit(2)
	}
	imgs, err := readICO(os.Args[1])
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	const rtIcon, rtGroupIcon, lang = 3, 14, 0x0409
	var entries []entry
	group := le([3]uint16{0, 1, uint16(len(imgs))})
	for i, im := range imgs {
		id := uint32(i + 1)
		entries = append(entries, entry{rtIcon, id, lang, im.data})
		group = append(group, im.w, im.h, 0, 0)
		group = append(group, le(uint16(1))...)
		group = append(group, le(im.bits)...)
		group = append(group, le(uint32(len(im.data)))...)
		group = append(group, le(uint16(id))...)
	}
	entries = append(entries, entry{rtGroupIcon, 1, lang, group})
	sort.Slice(entries, func(a, b int) bool {
		if entries[a].typ != entries[b].typ {
			return entries[a].typ < entries[b].typ
		}
		return entries[a].id < entries[b].id
	})

	// Layout: root dir, type dirs, id dirs (one language each), data entries, then the data.
	types := []uint32{}
	byType := map[uint32][]int{}
	for i, e := range entries {
		if len(byType[e.typ]) == 0 {
			types = append(types, e.typ)
		}
		byType[e.typ] = append(byType[e.typ], i)
	}
	dirSize := func(n int) int { return 16 + 8*n }
	off := dirSize(len(types))
	typeOff := map[uint32]int{}
	for _, t := range types {
		typeOff[t] = off
		off += dirSize(len(byType[t]))
	}
	idOff := make([]int, len(entries))
	for i := range entries {
		idOff[i] = off
		off += dirSize(1)
	}
	dataEntryOff := make([]int, len(entries))
	for i := range entries {
		dataEntryOff[i] = off
		off += 16
	}
	dataOff := make([]int, len(entries))
	for i, e := range entries {
		off = (off + 7) &^ 7
		dataOff[i] = off
		off += len(e.data)
	}
	raw := make([]byte, (off+7)&^7)
	putDir := func(at int, ids []uint32, targets []int, sub bool) {
		copy(raw[at+12:], le(uint16(0)))
		copy(raw[at+14:], le(uint16(len(ids))))
		for k, id := range ids {
			t := uint32(targets[k])
			if sub {
				t |= 0x80000000
			}
			copy(raw[at+16+8*k:], le(id))
			copy(raw[at+20+8*k:], le(t))
		}
	}
	var tTargets []int
	for _, t := range types {
		tTargets = append(tTargets, typeOff[t])
	}
	putDir(0, types, tTargets, true)
	for _, t := range types {
		var ids []uint32
		var targets []int
		for _, i := range byType[t] {
			ids = append(ids, entries[i].id)
			targets = append(targets, idOff[i])
		}
		putDir(typeOff[t], ids, targets, true)
	}
	var relocs []uint32
	for i, e := range entries {
		putDir(idOff[i], []uint32{e.lang}, []int{dataEntryOff[i]}, false)
		at := dataEntryOff[i]
		copy(raw[at:], le(uint32(dataOff[i]))) // an RVA: relocated against the section
		copy(raw[at+4:], le(uint32(len(e.data))))
		relocs = append(relocs, uint32(at))
		copy(raw[dataOff[i]:], e.data)
	}

	// COFF object: header, one .rsrc section, its data, relocations, one symbol.
	const headerSize, sectionSize = 20, 40
	rawPtr := headerSize + sectionSize
	relocPtr := rawPtr + len(raw)
	symPtr := relocPtr + 10*len(relocs)
	var out bytes.Buffer
	out.Write(le(uint16(0x8664))) // AMD64
	out.Write(le(uint16(1)))      // sections
	out.Write(le(uint32(0)))      // time stamp
	out.Write(le(uint32(symPtr))) // symbol table
	out.Write(le(uint32(1)))      // symbols
	out.Write(le(uint16(0)))      // optional header
	out.Write(le(uint16(0)))      // characteristics
	out.Write([]byte(".rsrc\x00\x00\x00"))
	out.Write(le(uint32(0))) // virtual size
	out.Write(le(uint32(0))) // virtual address
	out.Write(le(uint32(len(raw))))
	out.Write(le(uint32(rawPtr)))
	out.Write(le(uint32(relocPtr)))
	out.Write(le(uint32(0))) // line numbers
	out.Write(le(uint16(len(relocs))))
	out.Write(le(uint16(0)))
	out.Write(le(uint32(0x40000040))) // initialized data, readable
	out.Write(raw)
	for _, r := range relocs {
		out.Write(le(r))
		out.Write(le(uint32(0))) // symbol 0: the section
		out.Write(le(uint16(3))) // IMAGE_REL_AMD64_ADDR32NB
	}
	out.Write([]byte(".rsrc\x00\x00\x00"))
	out.Write(le(uint32(0)))
	out.Write(le(uint16(1))) // section 1
	out.Write(le(uint16(0)))
	out.Write([]byte{3, 0})  // static, no aux
	out.Write(le(uint32(4))) // empty string table
	if err := os.WriteFile(os.Args[2], out.Bytes(), 0o644); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
