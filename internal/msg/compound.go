package msg

import (
	"bytes"
	"encoding/binary"
	"fmt"
	"strings"
)

// Read only the MS-CFB structures needed by Outlook: the directory tree,
// normal streams and the mini stream. Sector IDs are relative to the first
// sector after the header. Directory IDs are indexes into 128-byte records.
const (
	noEntry    = 0xffffffff
	endOfChain = 0xfffffffe
)

// Legacy Office files share the CFB signature with MSG. Look for a
// MAPI property stream in a 128-byte directory record before claiming a
// compound file. The full reader verifies sector ownership and reachability.
func hasMessageStream(data []byte) bool {
	for off := 512; off <= len(data)-128; off += 128 {
		entry := data[off : off+128]
		if entry[66] != 2 || entry[0] != '_' {
			continue
		}
		n := little.Uint16(entry[64:])
		if n >= 2 && n <= 64 && n%2 == 0 {
			name := decodeUTF16LE(entry[:n])
			if _, ok := streamPropertyTag(name); ok || strings.EqualFold(name, "__properties_version1.0") {
				return true
			}
		}
	}
	return false
}

type storage struct {
	name       string
	children   []*storage
	properties []byte
	streams    map[uint32][]byte
}

type sectors struct {
	data []byte
	size int
	fat  []byte
	used []bool
}

func newSectors(data []byte, size int) *sectors {
	return &sectors{data: data, size: size, used: make([]bool, len(data)/size)}
}

var little = binary.LittleEndian

// A sector can belong to only one chain. Checking ownership also bounds
// cycles and prevents repeated reads of the same large stream.
func (s *sectors) take(id uint32) ([]byte, error) {
	if uint64(id) >= uint64(len(s.used)) || s.used[id] {
		return nil, fmt.Errorf("invalid or reused CFB sector %d", id)
	}
	s.used[id] = true
	off := int(id) * s.size
	return s.data[off : off+s.size], nil
}

// A negative size is used for the directory, whose chain determines its size.
func (s *sectors) chain(id uint32, size int64) ([]byte, error) {
	if size == 0 {
		return nil, nil
	}
	if size > int64(len(s.data)) {
		return nil, fmt.Errorf("CFB stream exceeds container")
	}
	var data []byte
	for id != endOfChain {
		if uint64(id) >= uint64(len(s.fat)/4) {
			return nil, fmt.Errorf("invalid CFB allocation index %d", id)
		}
		block, err := s.take(id)
		if err != nil {
			return nil, err
		}
		if size >= 0 {
			if size <= int64(len(data)) {
				return nil, fmt.Errorf("overlong CFB stream")
			}
			block = block[:min(int64(len(block)), size-int64(len(data)))]
		}
		data = append(data, block...)
		id = little.Uint32(s.fat[int(id)*4:])
	}
	if size >= 0 && int64(len(data)) != size {
		return nil, fmt.Errorf("short CFB stream")
	}
	return data, nil
}

// The header contains the first 109 FAT sector IDs. Any further IDs are
// stored in DIFAT sectors, each ending in a pointer to the next one.
func (s *sectors) readFAT(header []byte) error {
	remaining := little.Uint32(header[44:])
	next := little.Uint32(header[68:])
	ids := header[76:512]
	for remaining > 0 {
		if len(ids) == 0 {
			block, err := s.take(next)
			if err != nil {
				return err
			}
			next = little.Uint32(block[s.size-4:])
			ids = block[:s.size-4]
		}
		block, err := s.take(little.Uint32(ids))
		if err != nil {
			return err
		}
		s.fat = append(s.fat, block...)
		ids = ids[4:]
		remaining--
	}
	return nil
}

func readCompound(data []byte) (*storage, error) {
	if len(data) < 512 || !bytes.HasPrefix(data, cfbMagic) {
		return nil, ErrNotMSG
	}
	version, shift := little.Uint16(data[26:]), little.Uint16(data[30:])
	if !(version == 3 && shift == 9 || version == 4 && shift == 12) ||
		little.Uint16(data[28:]) != 0xfffe || little.Uint16(data[32:]) != 6 ||
		little.Uint32(data[56:]) != 4096 || len(data) < 1<<shift {
		return nil, fmt.Errorf("invalid CFB header")
	}
	normal := newSectors(data[1<<shift:], 1<<shift)
	if err := normal.readFAT(data); err != nil {
		return nil, err
	}
	directory, err := normal.chain(little.Uint32(data[48:]), -1)
	if err != nil {
		return nil, err
	}
	if len(directory) < 128 || directory[66] != 5 {
		return nil, fmt.Errorf("missing CFB root")
	}
	streamSize := func(entry []byte) (int64, error) {
		size := little.Uint64(entry[120:])
		if version == 3 {
			size &= 0xffffffff
		}
		if size > uint64(len(data)) {
			return 0, fmt.Errorf("CFB stream too large")
		}
		return int64(size), nil
	}
	rootSize, err := streamSize(directory)
	if err != nil {
		return nil, err
	}
	miniData, err := normal.chain(little.Uint32(directory[116:]), rootSize)
	if err != nil {
		return nil, err
	}
	mini := newSectors(miniData, 64)
	mini.fat, err = normal.chain(little.Uint32(data[60:]), int64(little.Uint32(data[64:]))*int64(normal.size))
	if err != nil {
		return nil, err
	}

	seen := make([]bool, len(directory)/128)
	seen[0] = true
	var visit func(*storage, uint32, int) error
	visit = func(parent *storage, id uint32, depth int) error {
		if id == noEntry {
			return nil
		}
		if depth > 256 || uint64(id) >= uint64(len(seen)) || seen[id] {
			return fmt.Errorf("invalid CFB directory tree")
		}
		seen[id] = true
		entry := directory[int(id)*128:][:128]
		n := little.Uint16(entry[64:])
		if n < 2 || n > 64 || n%2 != 0 {
			return fmt.Errorf("invalid CFB entry name length")
		}
		name := decodeUTF16LE(entry[:n])
		if err := visit(parent, little.Uint32(entry[68:]), depth+1); err != nil {
			return err
		}
		switch entry[66] {
		case 1: // storage
			child := &storage{name: name}
			parent.children = append(parent.children, child)
			if err := visit(child, little.Uint32(entry[76:]), depth+1); err != nil {
				return err
			}
		case 2: // stream
			if tag, ok := streamPropertyTag(name); ok || strings.EqualFold(name, "__properties_version1.0") {
				size, err := streamSize(entry)
				if err != nil {
					return err
				}
				pool := normal
				if size < 4096 {
					pool = mini
				}
				value, err := pool.chain(little.Uint32(entry[116:]), size)
				if err != nil {
					return fmt.Errorf("stream %q: %w", name, err)
				}
				if ok {
					if parent.streams == nil {
						parent.streams = make(map[uint32][]byte)
					}
					parent.streams[tag] = value
				} else {
					parent.properties = value
				}
			}
		default:
			return fmt.Errorf("unexpected CFB directory entry type %d", entry[66])
		}
		return visit(parent, little.Uint32(entry[72:]), depth+1)
	}
	root := &storage{}
	if err := visit(root, little.Uint32(directory[76:]), 0); err != nil {
		return nil, err
	}
	if len(root.streams) == 0 && len(root.properties) == 0 {
		return nil, ErrNotMSG
	}
	return root, nil
}
