// Command fontprobe reports embedded font and cmap features in the PDF fixtures.
package main

import (
	"bytes"
	"context"
	"encoding/binary"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"github.com/adrianliechti/go-extract/internal/pdf/reader"
)

type cmapKey struct{ pid, eid, format uint16 }

var (
	cmapHits  = map[cmapKey]int{}
	postVer   = map[string]int{}
	kindCount = map[string]int{}
	sfntTags  = map[string]int{}
	failures  = map[string]int{}
)

func main() {
	entries, err := os.ReadDir("internal/pdf/testdata/fixtures")
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
	for _, e := range entries {
		if strings.HasSuffix(e.Name(), ".pdf") {
			scan(filepath.Join("internal/pdf/testdata/fixtures", e.Name()))
		}
	}

	report("cmap subtables (platformID, encodingID, format)", func() []string {
		var out []string
		for k, n := range cmapHits {
			out = append(out, fmt.Sprintf("  pid=%-2d eid=%-2d format=%-3d  x%d", k.pid, k.eid, k.format, n))
		}
		return out
	}())
	report("font program kinds", mapLines(kindCount))
	report("post table versions", mapLines(postVer))
	report("sfnt tables present", mapLines(sfntTags))
	report("parse failures", mapLines(failures))
}

func mapLines(m map[string]int) []string {
	var out []string
	for k, n := range m {
		out = append(out, fmt.Sprintf("  %-28s x%d", k, n))
	}
	return out
}

func report(title string, lines []string) {
	sort.Strings(lines)
	fmt.Printf("\n== %s ==\n", title)
	if len(lines) == 0 {
		fmt.Println("  (none)")
		return
	}
	for _, l := range lines {
		fmt.Println(l)
	}
}

func scan(path string) {
	data, err := os.ReadFile(path)
	if err != nil {
		failures[err.Error()]++
		return
	}
	var password string
	if filepath.Base(path) == "encrypted-secret123.pdf" {
		password = "secret123"
	}
	f, err := reader.Open(context.Background(), data, password)
	if err != nil {
		failures[err.Error()]++
		return
	}
	seen := map[string]bool{}
	for _, p := range f.Pages {
		for _, ref := range f.Dict(p.Resources["Font"]) {
			for key, program := range f.FontPrograms(f.Dict(ref)) {
				sig := fmt.Sprintf("%s:%d:%x", key, len(program), program[:min(16, len(program))])
				if !seen[sig] {
					seen[sig] = true
					inspect(key, program)
				}
			}
		}
	}
}

func inspect(key string, b []byte) {
	if len(b) < 4 {
		failures["too short"]++
		return
	}
	tag := binary.BigEndian.Uint32(b)

	switch {
	case tag == 0x00010000 || tag == 0x74727565: // TrueType outlines
		kindCount[key+" sfnt/truetype"]++
		parseSfnt(b)
	case tag == 0x4F54544F: // 'OTTO' — CFF outlines in an sfnt wrapper
		kindCount[key+" sfnt/OTTO(CFF)"]++
		parseSfnt(b)
	case tag == 0x74746366: // 'ttcf'
		kindCount[key+" ttc"]++
	case b[0] == 0x01 && b[1] == 0x00: // bare CFF: major=1 minor=0
		kindCount[key+" bare CFF"]++
	case b[0] == 0x80: // PFB segmented Type1
		kindCount[key+" Type1 PFB"]++
	case bytes.HasPrefix(b, []byte("%!")): // raw Type1
		kindCount[key+" Type1 raw"]++
	default:
		kindCount[fmt.Sprintf("%s unknown(%08x)", key, tag)]++
	}
}

func parseSfnt(b []byte) {
	if len(b) < 12 {
		failures["sfnt header short"]++
		return
	}
	numTables := int(binary.BigEndian.Uint16(b[4:]))
	tables := map[string][]byte{}
	for i := 0; i < numTables; i++ {
		rec := 12 + i*16
		if rec+16 > len(b) {
			failures["sfnt table dir truncated"]++
			return
		}
		name := string(b[rec : rec+4])
		off := int(binary.BigEndian.Uint32(b[rec+8:]))
		ln := int(binary.BigEndian.Uint32(b[rec+12:]))
		if off < 0 || ln < 0 || off+ln > len(b) {
			failures["sfnt table out of range: "+name]++
			continue
		}
		tables[name] = b[off : off+ln]
		sfntTags[name]++
	}

	if c, ok := tables["cmap"]; ok {
		parseCmap(c)
	}
	if p, ok := tables["post"]; ok && len(p) >= 4 {
		postVer[fmt.Sprintf("%d.%d", binary.BigEndian.Uint16(p), binary.BigEndian.Uint16(p[2:]))]++
	}
}

func parseCmap(c []byte) {
	if len(c) < 4 {
		failures["cmap short"]++
		return
	}
	n := int(binary.BigEndian.Uint16(c[2:]))
	for i := 0; i < n; i++ {
		rec := 4 + i*8
		if rec+8 > len(c) {
			failures["cmap record truncated"]++
			return
		}
		pid := binary.BigEndian.Uint16(c[rec:])
		eid := binary.BigEndian.Uint16(c[rec+2:])
		off := int(binary.BigEndian.Uint32(c[rec+4:]))
		if off+2 > len(c) {
			failures["cmap subtable out of range"]++
			continue
		}
		cmapHits[cmapKey{pid, eid, binary.BigEndian.Uint16(c[off:])}]++
	}
}
