package msg

import (
	"bytes"
	"os"
	"testing"
)

func TestInvalidCompoundFiles(t *testing.T) {
	data, err := os.ReadFile("testdata/outlook.msg")
	if err != nil {
		t.Fatal(err)
	}
	for _, length := range []int{0, 256, 512, len(data) - 1} {
		if _, err := readCompound(data[:length]); err == nil {
			t.Errorf("accepted %d-byte truncated file", length)
		}
	}
	for _, tc := range []struct {
		name   string
		mutate func([]byte)
	}{
		{"sector size", func(b []byte) { b[30] = 31 }},
		{"missing FAT", func(b []byte) { little.PutUint32(b[76:], noEntry) }},
		{"directory chain cycle", func(b []byte) {
			sector := little.Uint32(b[48:])
			fat := little.Uint32(b[76:])
			little.PutUint32(b[(fat+1)*512+sector*4:], sector)
		}},
		{"directory child points to root", func(b []byte) {
			sector := little.Uint32(b[48:])
			little.PutUint32(b[(sector+1)*512+76:], 0)
		}},
		{"impossible stream length", func(b []byte) {
			sector := little.Uint32(b[48:])
			little.PutUint32(b[(sector+1)*512+120:], 0xfffffffe)
		}},
	} {
		t.Run(tc.name, func(t *testing.T) {
			b := bytes.Clone(data)
			tc.mutate(b)
			if _, err := readCompound(b); err == nil {
				t.Fatal("accepted malformed compound file")
			}
		})
	}
}

func FuzzCompound(f *testing.F) {
	data, err := os.ReadFile("testdata/outlook.msg")
	if err != nil {
		f.Fatal(err)
	}
	f.Add(data)
	f.Fuzz(func(t *testing.T, data []byte) {
		_, _ = readCompound(data)
	})
}

func TestCompoundDetectionRequiresMessageProperties(t *testing.T) {
	data := make([]byte, 1024)
	copy(data, cfbMagic)
	if Detect(data) != FormatUnknown {
		t.Fatal("classified an unrelated compound file as Outlook mail")
	}
	sample, err := os.ReadFile("testdata/outlook.msg")
	if err != nil {
		t.Fatal(err)
	}
	if Detect(sample) != FormatMSG {
		t.Fatal("did not recognize a message")
	}
}
